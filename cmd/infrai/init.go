package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/agardenat/infrai/internal/config"
	"github.com/agardenat/infrai/internal/i18n"
	"github.com/agardenat/infrai/internal/localconf"
)

func initCmd(o *options) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: i18n.T("cli.init.short"),
		Long:  i18n.T("cli.init.long"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmdInit(o, dry, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, i18n.T("cli.flag.init_dry_run"))
	return cmd
}

func cmdInit(o *options, dry bool, w io.Writer) error {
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
	if len(rep.Changes) == 0 {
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

func applyLocal(path string, dry bool) (*localconf.Report, error) {
	_, before := config.Load(path)
	rep, err := localconf.Update(path, dry, time.Now())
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
