//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/creack/pty"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agardenat/infrai/internal/creds"
)

func TestLogin(t *testing.T) {
	stored := map[string]map[string]string{}
	refused := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch p := strings.TrimPrefix(r.URL.Path, "/v1/"); {
		case p == "auth/token/lookup-self":
			reply(map[string]any{"data": map[string]any{"ttl": 50000, "creation_ttl": 57600}})
		case strings.HasPrefix(p, "cubbyhole/") && r.Method == http.MethodPost:
			var d map[string]string
			_ = json.NewDecoder(r.Body).Decode(&d)
			stored[p] = d
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(p, "cubbyhole/") && stored[p] != nil:
			reply(map[string]any{"data": stored[p]})
		case p == "/token" || r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("password") != "good" {
				refused = true
				w.WriteHeader(http.StatusBadRequest)
				reply(map[string]string{"error": "invalid_grant"})
				return
			}
			reply(map[string]any{"access_token": "tok", "expires_in": 3600})
		case r.URL.Path == "/me" && r.Header.Get("Authorization") == "Bearer tok":
			reply(map[string]string{"name": "me"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("VAULT_TOKEN", "")
	t.Setenv("VAULT_ADDR", srv.URL)
	writeFile(t, filepath.Join(dir, ".vault-token"), "tok")
	writeFile(t, filepath.Join(dir, "store.yaml"), `name: store
kind: secrets
script: store.star
params:
  url: {type: url}
  user: {type: string}
  password_vault: {type: string}
connectors:
  api:
    driver: http
    base_url: "{{.url}}"
    auth: {oauth2: {grant: password, token_url: "{{.url}}/token", username: "{{.user}}", password_vault: "{{.password_vault}}"}}
`)
	writeFile(t, filepath.Join(dir, "store.star"), "def check():\n    r = http.request(\"api\", \"GET\", \"/me\")\n    if r.status != 200:\n        fail(\"HTTP %d\" % r.status)\n\ndef read(ref):\n    return ref\n")
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, "providers:\n  - {name: p, base_url: http://x}\ntemplates: {dir: "+dir+"}\nvault: {addr: \""+srv.URL+"\", login: {method: oidc, path: sso}}\nsecrets:\n  - {name: personal, template: store, params: {url: \""+srv.URL+"\", user: me, password_vault: cubbyhole/mine}}\n")
	creds.ResetSecretSources()
	t.Cleanup(creds.ResetSecretSources)

	saved, prompter := creds.OpenTTY, creds.Prompter
	t.Cleanup(func() { creds.OpenTTY, creds.Prompter = saved, prompter })
	creds.OpenTTY = func() (*creds.Console, error) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { ptmx.Close() })
		_, _ = ptmx.WriteString("y\n")
		return &creds.Console{In: tty, Out: tty}, nil
	}
	answers := []string{"bad", "good"}
	asked := 0
	creds.Prompter = func(_ context.Context, _ *os.File, q string, secret bool) (string, error) {
		if !secret || !strings.Contains(q, "cubbyhole/mine#password (me)") || asked >= len(answers) {
			t.Fatalf("question inattendue : %q", q)
		}
		asked++
		return answers[asked-1], nil
	}
	o := &options{config: path, noStartup: true}
	var out strings.Builder
	if err := cmdLogin(context.Background(), o, loginFor, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if got := stored["cubbyhole/mine"]; asked != 2 || !refused || got["password"] != "good" || got["username"] != "me" {
		t.Fatalf("questions %d, refus %v, secret %v\n%s", asked, refused, got, out.String())
	}
	if strings.Contains(out.String(), "good") || !strings.Contains(out.String(), "ok  Vault") || !strings.Contains(out.String(), "personal") {
		t.Fatalf("sortie :\n%s", out.String())
	}
	out.Reset()
	if err := cmdLogin(context.Background(), o, loginFor, &out); err != nil || asked != 2 {
		t.Fatalf("seconde exécution : %v, %d questions\n%s", err, asked, out.String())
	}
}

func TestLoginAsksAccountAndSignsInToMCP(t *testing.T) {
	var calls atomic.Int32
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		return sdk.NewServer(&sdk.Implementation{Name: "hub", Version: "1"}, &sdk.ServerOptions{HasTools: true})
	}, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		calls.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	writeFile(t, filepath.Join(dir, "tpl", "store.yaml"), "name: store\nkind: secrets\nscript: store.star\nparams:\n  user: {type: string, required: true}\nconnectors:\n  api: {driver: http, base_url: \""+srv.URL+"\"}\n")
	writeFile(t, filepath.Join(dir, "tpl", "store.star"), "def check():\n    if instance.params[\"user\"] != \"jdoe\":\n        fail(\"compte\")\n\ndef read(ref):\n    return ref\n")
	path := filepath.Join(dir, "config.yaml")
	shared := "providers:\n  - {name: p, base_url: http://x}\ntemplates: {dir: " + filepath.Join(dir, "tpl") + "}\nsecrets:\n  - {name: main, template: store, enabled: false}\n  - {name: spare, template: store, enabled: false}\nmcp:\n  - {name: hub, url: \"" + srv.URL + "\", auth: oauth}\n  - {name: off, url: \"" + srv.URL + "/down\", auth: oauth, enabled: false}\n  - {name: plain, url: \"" + srv.URL + "/down\"}\n"
	writeFile(t, path, shared)
	writeFile(t, filepath.Join(dir, "local.model.yaml"), "config:\n  secrets:\n    - name: main\n      enabled: true\n      params:\n        user:\nask:\n  - {name: account, description: Compte, to: [\"secrets[main].params.user\"]}\n")
	creds.ResetSecretSources()
	t.Cleanup(creds.ResetSecretSources)

	saved, prompter := creds.OpenTTY, creds.Prompter
	t.Cleanup(func() { creds.OpenTTY, creds.Prompter = saved, prompter })
	creds.OpenTTY = func() (*creds.Console, error) { return nil, os.ErrNotExist }
	var out strings.Builder
	if err := cmdInit(context.Background(), &options{config: path}, false, &out); err != nil || !strings.Contains(out.String(), "Compte") {
		t.Fatalf("init sans terminal : %v\n%s", err, out.String())
	}
	creds.OpenTTY = func() (*creds.Console, error) {
		ptmx, tty, err := pty.Open()
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { ptmx.Close() })
		return &creds.Console{In: tty, Out: tty}, nil
	}
	asked := 0
	creds.Prompter = func(_ context.Context, _ *os.File, q string, secret bool) (string, error) {
		if asked++; secret || !strings.HasPrefix(q, "Compte") {
			t.Fatalf("question inattendue : %q", q)
		}
		return " jdoe\n", nil
	}
	for range 2 {
		out.Reset()
		if err := cmdLogin(context.Background(), &options{config: path}, loginFor, &out); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		for _, want := range []string{"ok  MCP hub", "ok  secret source main", "--  secret source spare"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("%q absent :\n%s", want, out.String())
			}
		}
	}
	if strings.Contains(out.String(), "MCP off") || strings.Contains(out.String(), "plain") || asked != 1 || calls.Load() == 0 {
		t.Fatalf("%d questions, %d appels\n%s", asked, calls.Load(), out.String())
	}

	writeFile(t, path, strings.Replace(shared, "enabled: false}\n  - {name: plain", "enabled: true}\n  - {name: plain", 1))
	out.Reset()
	if err := cmdLogin(context.Background(), &options{config: path}, loginFor, &out); err == nil || !strings.Contains(out.String(), "KO  MCP off") || !strings.Contains(out.String(), "ok  MCP hub") {
		t.Fatalf("échec MCP : %v\n%s", err, out.String())
	}
}
