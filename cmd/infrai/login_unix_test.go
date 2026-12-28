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
	"testing"

	"github.com/creack/pty"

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
