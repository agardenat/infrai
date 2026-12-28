package template

import (
	"context"

	"go.starlark.net/starlark"

	"github.com/agardenat/infrai/internal/i18n"
)

func (in *Instance) SecretRead(ctx context.Context, ref string) (string, error) {
	if !in.T.Secrets() || in.script == nil {
		return "", i18n.E("tpl.secrets.not", in.T.Name)
	}
	fn, ok := in.script.globals["read"].(starlark.Callable)
	if !ok {
		return "", i18n.E("tpl.star.secrets", in.T.Script)
	}
	if err := in.Prepare(ctx); err != nil {
		return "", err
	}
	v, err := in.call(ctx, "read", fn, starlark.String(ref))
	if err != nil {
		return "", scriptErr(err)
	}
	s, ok := starlark.AsString(v)
	if !ok {
		return "", i18n.E("tpl.secrets.result", ref, v.Type())
	}
	return s, nil
}

func (in *Instance) SecretCheck(ctx context.Context) (bool, error) {
	if !in.T.Secrets() || in.script == nil {
		return false, i18n.E("tpl.secrets.not", in.T.Name)
	}
	fn, ok := in.script.globals["check"].(starlark.Callable)
	if !ok {
		return false, nil
	}
	if err := in.Prepare(ctx); err != nil {
		return true, err
	}
	if _, err := in.call(ctx, "check", fn); err != nil {
		return true, scriptErr(err)
	}
	return true, nil
}
