package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/agardenat/infrai/internal/config"
	"github.com/agardenat/infrai/internal/creds"
	"github.com/agardenat/infrai/internal/i18n"
	"github.com/agardenat/infrai/internal/localconf"
)

func initCmd(o *options) *cobra.Command {
	var dry, state bool
	var from string
	cmd := &cobra.Command{
		Use:   "init",
		Short: i18n.T("cli.init.short"),
		Long:  i18n.T("cli.init.long"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case state && (dry || from != "") || dry && from != "":
				return i18n.E("cli.err.init_modes")
			case state:
				return cmdInitState(o, cmd.OutOrStdout())
			case from != "":
				return cmdInitFrom(o, from, cmd.InOrStdin(), cmd.OutOrStdout())
			}
			return cmdInit(cmd.Context(), o, dry, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, i18n.T("cli.flag.init_dry_run"))
	cmd.Flags().BoolVar(&state, "json", false, i18n.T("cli.flag.init_json"))
	cmd.Flags().StringVar(&from, "from", "", i18n.T("cli.flag.init_from"))
	return cmd
}

func cmdInitState(o *options, w io.Writer) error {
	path, err := config.Resolve(o.config)
	if err != nil {
		return err
	}
	st, err := localconf.States(path)
	if err != nil {
		return err
	}
	return encodeJSON(w, st)
}

func cmdInitFrom(o *options, from string, in io.Reader, w io.Writer) error {
	if from == "-" && o.uiJSON {
		return i18n.E("cli.err.ui_json_stdin")
	}
	if from != "-" {
		f, err := os.Open(from)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	var v localconf.Values
	dec := json.NewDecoder(io.LimitReader(in, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return i18n.E("cli.err.init_from", err)
	}
	path, err := config.Resolve(o.config)
	if err != nil {
		return err
	}
	if _, err := config.LoadShared(path); err != nil {
		return err
	}
	rep, err := applyLocal(path, false)
	if err != nil {
		return err
	}
	printLocal(rep, false, w)
	for _, change := range []func() (*localconf.Report, error){
		func() (*localconf.Report, error) { return localconf.SetEnv(path, v.Env, time.Now()) },
		func() (*localconf.Report, error) { return localconf.Fill(path, v.Ask, time.Now()) },
	} {
		if rep, err = guardLocal(path, false, change); err != nil {
			return err
		}
		printLocal(rep, false, w)
	}
	return nil
}

func cmdInit(ctx context.Context, o *options, dry bool, w io.Writer) error {
	path, err := config.Resolve(o.config)
	if err != nil {
		return err
	}
	if _, err := config.LoadShared(path); err != nil {
		return err
	}
	rep, err := applyLocal(path, dry)
	if err != nil {
		return err
	}
	printLocal(rep, dry, w)
	filled := false
	if !dry {
		if filled, err = askLocal(ctx, path, true, w); err != nil {
			return err
		}
	}
	if len(rep.Changes) == 0 && !filled {
		fmt.Fprintln(w, i18n.T("cli.init.current"))
	}
	if len(rep.Unset) > 0 {
		fmt.Fprintln(w, i18n.T("cli.init.unset", strings.Join(rep.Unset, ", ")))
	}
	for _, c := range rep.Changes {
		if c.Created && !dry && c.Path == rep.EnvPath && runtime.GOOS != "windows" {
			fmt.Fprintln(w, i18n.T("cli.init.source", rep.EnvPath))
		}
	}
	return nil
}

func askLocal(ctx context.Context, path string, again bool, w io.Writer) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pending, err := localconf.Pending(path)
	if err != nil {
		return false, err
	}
	if !again {
		pending = slices.DeleteFunc(pending, func(q localconf.Question) bool { return q.Skipped })
	}
	if len(pending) == 0 {
		return false, nil
	}
	if creds.CanPrompt() != nil {
		var labels []string
		for _, q := range pending {
			labels = append(labels, q.Label)
		}
		fmt.Fprintln(w, i18n.T("cli.init.pending", strings.Join(labels, ", ")))
		return false, nil
	}
	answers := map[string]string{}
	for _, q := range pending {
		question := i18n.T("cli.init.ask", q.Label, q.Default)
		if q.Default == "" {
			question = i18n.T("cli.init.ask_plain", q.Label)
		}
		v, err := creds.Ask(ctx, question)
		if err != nil {
			return false, err
		}
		switch v = strings.TrimSpace(v); v {
		case "":
			v = q.Default
		case "-":
			v = ""
		}
		answers[q.Name] = v
	}
	rep, err := guardLocal(path, false, func() (*localconf.Report, error) { return localconf.Fill(path, answers, time.Now()) })
	if err != nil {
		return false, err
	}
	printLocal(rep, false, w)
	return len(rep.Changes) > 0, nil
}

func applyLocal(path string, dry bool) (*localconf.Report, error) {
	return guardLocal(path, dry, func() (*localconf.Report, error) { return localconf.Update(path, dry, time.Now()) })
}

func guardLocal(path string, dry bool, change func() (*localconf.Report, error)) (*localconf.Report, error) {
	_, before := config.Load(path)
	rep, err := change()
	if err != nil {
		return nil, i18n.E("cli.err.local_update", err)
	}
	if dry || before != nil || len(rep.Changes) == 0 {
		return rep, nil
	}
	if _, after := config.Load(path); after != nil {
		if err := rep.Restore(); err != nil {
			return nil, i18n.E("cli.err.local_restore", after, err)
		}
		return nil, i18n.E("cli.err.local_undone", after)
	}
	return rep, nil
}

func updateLocal(path string, w io.Writer) {
	if _, err := config.LoadShared(path); err != nil {
		return
	}
	rep, err := applyLocal(path, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.T("cli.warning"), err)
		return
	}
	printLocal(rep, false, w)
}

func printLocal(rep *localconf.Report, dry bool, w io.Writer) {
	prefix := ""
	if dry {
		prefix = i18n.T("cli.init.dry")
	}
	for _, c := range rep.Changes {
		p := displayPath(c.Path)
		if len(c.Filled) > 0 {
			fmt.Fprintln(w, i18n.T("cli.init.filled", p, strings.Join(c.Filled, ", ")))
			continue
		}
		if c.Created {
			fmt.Fprintln(w, prefix+i18n.T("cli.init.created", p))
			continue
		}
		if len(c.Migrated) > 0 {
			line := prefix + i18n.T("cli.init.migrated", p, strings.Join(c.Migrated, ", "))
			if c.Backup != "" {
				line += i18n.T("cli.init.backup", displayPath(c.Backup))
			}
			fmt.Fprintln(w, line)
		}
		if len(c.Added) > 0 {
			fmt.Fprintln(w, prefix+i18n.T("cli.init.added", p, strings.Join(c.Added, ", ")))
		}
	}
}
