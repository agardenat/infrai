package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/agardenat/infrai/internal/config"
	"github.com/agardenat/infrai/internal/creds"
	"github.com/agardenat/infrai/internal/i18n"
	"github.com/agardenat/infrai/internal/template"
	"github.com/agardenat/infrai/internal/tools/mcp"
	"github.com/agardenat/infrai/internal/vault"
)

const (
	loginFor      = 10 * time.Hour
	loginAttempts = 3
	cubbyhole     = "cubbyhole/"
)

func loginCmd(o *options) *cobra.Command {
	var lasting time.Duration
	cmd := &cobra.Command{
		Use:   "login",
		Short: i18n.T("cli.login.short"),
		Long:  i18n.T("cli.login.long"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return cmdLogin(c.Context(), o, lasting, c.OutOrStdout())
		},
	}
	cmd.Flags().DurationVar(&lasting, "for", loginFor, i18n.T("cli.flag.login_for"))
	return cmd
}

type personalSecret struct {
	path, field, user string
}

func personalSecrets(s config.SecretSource) []personalSecret {
	var out []personalSecret
	for _, k := range slices.Sorted(maps.Keys(s.Params)) {
		ref, _ := s.Params[k].(string)
		if !strings.HasSuffix(k, "_vault") || !strings.HasPrefix(ref, cubbyhole) {
			continue
		}
		path, field, _ := strings.Cut(ref, "#")
		p := personalSecret{path: strings.Trim(path, "/"), field: field}
		if p.field == "" {
			p.field = "password"
		}
		if prefix, ok := strings.CutSuffix(k, "password_vault"); ok {
			p.user, _ = s.Params[prefix+"user"].(string)
		}
		if !slices.ContainsFunc(out, func(q personalSecret) bool { return q.path == p.path && q.field == p.field }) {
			out = append(out, p)
		}
	}
	return out
}

func (p personalSecret) ask(ctx context.Context, w io.Writer) error {
	label := p.path + "#" + p.field
	if p.user != "" {
		label += " (" + p.user + ")"
	}
	v, err := creds.AskSecret(ctx, i18n.T("cli.login.ask", label))
	if err != nil {
		return err
	}
	if v == "" {
		return i18n.E("cli.login.empty", label)
	}
	fields := map[string]string{p.field: v}
	if p.user != "" && p.field == "password" {
		fields["username"] = p.user
	}
	if err := creds.MergeVault(ctx, p.path, fields); err != nil {
		return err
	}
	fmt.Fprintln(w, i18n.T("cli.login.saved", p.path))
	return nil
}

func loginSource(ctx context.Context, cfg *config.Config, set *template.Set, loadErr error, s config.SecretSource, w io.Writer) (bool, error) {
	personal := personalSecrets(s)
	for _, p := range personal {
		if v, err := creds.ReadVault(ctx, p.path+"#"+p.field); err == nil && v != "" {
			continue
		}
		if err := p.ask(ctx, w); err != nil {
			return false, err
		}
	}
	for attempt := 1; ; attempt++ {
		in, err := secretInstance(cfg, set, loadErr, s)
		if err != nil {
			return false, err
		}
		checked, err := in.SecretCheck(creds.WithSource(ctx, s.Name))
		in.Close()
		if err == nil || len(personal) == 0 || attempt == loginAttempts || ctx.Err() != nil {
			return checked, err
		}
		again, aerr := creds.Confirm(i18n.T("cli.login.again", s.Name, err))
		if aerr != nil || !again {
			return checked, err
		}
		for _, p := range personal {
			if aerr := p.ask(ctx, w); aerr != nil {
				return checked, aerr
			}
		}
	}
}

func cmdLogin(ctx context.Context, o *options, lasting time.Duration, w io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := loadConfig(o)
	if err != nil {
		return err
	}
	path, err := config.Resolve(o.config)
	if err != nil {
		return err
	}
	filled, err := askLocal(ctx, path, false, w)
	if err != nil {
		return err
	}
	if filled {
		again := *o
		again.startupDone = true
		if cfg, err = loadConfig(&again); err != nil {
			return err
		}
	}
	failed, done := 0, 0
	report := func(what string, err error) bool {
		done++
		if err != nil {
			failed++
			fmt.Fprintln(w, i18n.T("cli.secrets.check.ko", what, err))
			return false
		}
		fmt.Fprintln(w, i18n.T("cli.secrets.check.ok", what))
		return true
	}
	if l := cfg.Vault.Login; l != nil {
		opts := vaultLogin(l, creds.CanPrompt())
		opts.MinTTL, opts.Capped = max(opts.MinTTL, lasting), true
		err := vault.EnsureLogin(ctx, opts)
		what := "Vault"
		if err == nil {
			var ttl time.Duration
			if ttl, err = vault.TokenTTL(ctx); err == nil && ttl > 0 {
				what = i18n.T("cli.login.vault", time.Now().Add(ttl).Format("02/01 15:04"))
			}
		}
		if !report(what, err) {
			return i18n.E("cli.login.failed", failed)
		}
	}
	var set *template.Set
	var loadErr error
	for _, s := range cfg.Secrets {
		if !s.IsEnabled() {
			fmt.Fprintln(w, i18n.T("cli.login.disabled", i18n.T("cli.secrets.check.source", s.Name)))
			continue
		}
		if set == nil && loadErr == nil {
			set, loadErr = template.Load(cfg.Templates.Dir)
		}
		what := i18n.T("cli.secrets.check.source", s.Name)
		checked, err := loginSource(ctx, cfg, set, loadErr, s, w)
		if err == nil && !checked {
			what = i18n.T("cli.login.unchecked", what)
		}
		report(what, err)
	}
	headless := creds.CanPrompt() != nil
	warn := func(msg string) { fmt.Fprintln(w, i18n.T("cli.warning"), msg) }
	for _, m := range cfg.MCP {
		if m.Auth != config.MCPAuthOAuth || !m.IsEnabled() || !mcpAttended(m, headless, warn) {
			continue
		}
		report("MCP "+m.Name, mcp.Login(ctx, m, version))
	}
	switch {
	case failed > 0:
		return i18n.E("cli.login.failed", failed)
	case done == 0:
		fmt.Fprintln(w, i18n.T("cli.login.none"))
	}
	return nil
}
