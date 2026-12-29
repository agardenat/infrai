package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agardenat/infrai/internal/config"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

const startupConfig = `providers:
  - {name: p, base_url: http://x}
templates: {dir: %TPL%}
startup:
  - {name: conf, template: sync-conf, params: {url: %URL%}, every: 1h}
`

type startupRepo struct {
	path, conf, cfgText string
	push                func(string) string
}

func newStartupRepo(t *testing.T) startupRepo {
	t.Helper()
	base := t.TempDir()
	t.Setenv("INFRAI_NO_STARTUP", "")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	t.Setenv("LocalAppData", filepath.Join(base, "cache"))
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(base, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.com")
	}

	tpl := filepath.Join(base, "templates")
	writeFile(t, filepath.Join(tpl, "sync-conf.yaml"), "name: sync-conf\nkind: startup\nscript: sync-conf.star\nparams:\n  url: {type: string, required: true}\n")
	writeFile(t, filepath.Join(tpl, "sync-conf.star"), "def startup():\n    git.sync(instance.params[\"url\"], \".\")\n")

	bare, work, conf := filepath.Join(base, "conf.git"), filepath.Join(base, "work"), filepath.Join(base, "conf")
	git(t, base, "init", "-q", "--bare", "-b", "main", bare)
	git(t, base, "clone", "-q", bare, work)
	cfgText := strings.NewReplacer("%TPL%", filepath.ToSlash(tpl), "%URL%", filepath.ToSlash(bare)).Replace(startupConfig)
	writeFile(t, filepath.Join(work, "config.yaml"), cfgText)
	git(t, work, "add", ".")
	git(t, work, "commit", "-q", "-m", "init")
	git(t, work, "push", "-q", "origin", "HEAD:main")
	git(t, base, "clone", "-q", filepath.ToSlash(bare), conf)
	path := filepath.Join(conf, "config.yaml")

	push := func(content string) string {
		writeFile(t, filepath.Join(work, "config.yaml"), content)
		git(t, work, "commit", "-q", "-am", "change")
		git(t, work, "push", "-q", "origin", "HEAD:main")
		return git(t, work, "rev-parse", "HEAD")
	}

	return startupRepo{path: path, conf: conf, cfgText: cfgText, push: push}
}

func TestStartupSyncAndRollback(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git absent")
	}
	r := newStartupRepo(t)
	path, conf, cfgText, push := r.path, r.conf, r.cfgText, r.push
	head := push(cfgText + "language: fr\n")
	var out strings.Builder
	cfg, err := loadConfig(&options{config: path, ctx: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Language != "fr" || git(t, conf, "rev-parse", "HEAD") != head {
		t.Fatalf("configuration non mise à jour au démarrage (language %q)", cfg.Language)
	}
	once := &options{config: path, ctx: context.Background()}
	for range 2 {
		if _, err := loadConfig(once); err != nil {
			t.Fatal(err)
		}
	}
	if !once.startupDone {
		t.Fatal("étape de démarrage non marquée comme faite")
	}

	push(cfgText + "language: en\n")
	cfg, _ = runStartup(context.Background(), path, cfg, false, false, &out)
	if cfg.Language != "fr" {
		t.Fatal("every ignoré : synchronisation relancée avant l'intervalle")
	}
	if !strings.Contains(out.String(), "configuration (conf): up to date, last checked just now") {
		t.Fatalf("état de la dernière vérification non affiché :\n%s", out.String())
	}
	out.Reset()
	if runStartup(context.Background(), path, cfg, false, true, &out); out.Len() != 0 {
		t.Fatalf("--quiet : %q", out.String())
	}
	cfg, rep := runStartup(context.Background(), path, cfg, true, false, &out)
	if cfg.Language != "en" || rep.failed != 0 || rep.rolledBack {
		t.Fatalf("synchronisation forcée : language %q, %+v\n%s", cfg.Language, rep, out.String())
	}
	out.Reset()
	runStartup(context.Background(), path, cfg, true, false, &out)
	if !strings.Contains(out.String(), "configuration (conf): up to date — ") {
		t.Fatalf("« à jour » non affiché :\n%s", out.String())
	}

	good := git(t, conf, "rev-parse", "HEAD")
	push(cfgText + "language: en\nunknown_key: 1\n")
	out.Reset()
	cfg, rep = runStartup(context.Background(), path, cfg, true, false, &out)
	if !rep.rolledBack || git(t, conf, "rev-parse", "HEAD") != good {
		t.Fatalf("pas de retour arrière : %+v\n%s", rep, out.String())
	}
	if cfg == nil || cfg.Language != "en" || !strings.Contains(out.String(), "unknown_key") {
		t.Fatalf("après retour arrière : %v\n%s", cfg, out.String())
	}
	if line, alert := recentLine("conf", time.Now()); !alert || !strings.Contains(line, "last check failed") || !strings.Contains(line, "update undone") {
		t.Fatalf("échec non mémorisé : %q", line)
	}
	if err := cmdSync(context.Background(), &options{config: path}, &out); err == nil {
		t.Fatal("infrai sync sans erreur après retour arrière")
	}

	writeFile(t, path, cfgText+"language: en\n# local\n")
	out.Reset()
	if _, rep = runStartup(context.Background(), path, cfg, true, false, &out); rep.failed != 0 || !strings.Contains(out.String(), "conf") {
		t.Fatalf("modification locale : %+v\n%s", rep, out.String())
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "# local") {
		t.Fatal("modification locale écrasée")
	}
}

func TestStartupDisabled(t *testing.T) {
	t.Setenv("INFRAI_NO_STARTUP", "")
	if startupDisabled(&options{}) || !startupDisabled(&options{noStartup: true}) {
		t.Fatal("--no-startup")
	}
	t.Setenv("INFRAI_NO_STARTUP", "1")
	if !startupDisabled(&options{}) {
		t.Fatal("INFRAI_NO_STARTUP")
	}
}

func TestStartupSyncWithInvalidOverlay(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git absent")
	}
	r := newStartupRepo(t)
	writeFile(t, filepath.Join(r.conf, "local", "config.yaml"), "secrets:\n  - name: store\n    params: {url: https://x}\n")
	if _, err := loadConfig(&options{config: r.path, ctx: context.Background(), noStartup: true}); err == nil || !strings.Contains(err.Error(), "secrets[0].template") {
		t.Fatalf("surcharge invalide sans la conf partagée à jour : %v", err)
	}
	head := r.push(r.cfgText + "secrets:\n  - {name: store, template: secret-store, enabled: false}\n")
	cfg, err := loadConfig(&options{config: r.path, ctx: context.Background()})
	if err != nil {
		t.Fatalf("synchro avec la conf partagée seule : %v", err)
	}
	if git(t, r.conf, "rev-parse", "HEAD") != head || len(cfg.Secrets) != 1 || cfg.Secrets[0].Template != "secret-store" || cfg.Secrets[0].Params["url"] != "https://x" {
		t.Fatalf("conf non mise à jour ou surcharge non appliquée : %+v", cfg.Secrets)
	}

	writeFile(t, filepath.Join(r.conf, "local", "config.yaml"), "secrets:\n  - name: other\n")
	r.push(r.cfgText + "secrets:\n  - {name: store, template: secret-store, enabled: false}\nlanguage: fr\n")
	var out strings.Builder
	err = cmdSync(context.Background(), &options{config: r.path}, &out)
	if err == nil || !strings.Contains(err.Error(), "secrets[1].template") || !strings.Contains(err.Error(), "à corriger") && !strings.Contains(err.Error(), "to fix") {
		t.Fatalf("surcharge toujours invalide après la synchro : %v\n%s", err, out.String())
	}
	if shared, err := config.LoadShared(r.path); err != nil || shared.Language != "fr" {
		t.Fatalf("conf partagée non mise à jour par infrai sync : %v", err)
	}
}

func TestStartupUpdatesLocalFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git absent")
	}
	r := newStartupRepo(t)
	work := filepath.Join(filepath.Dir(r.conf), "work")
	store := "secrets:\n  - {name: store, template: secret-store, enabled: false}\n"
	r.push(r.cfgText + store)
	git(t, r.conf, "pull", "-q")
	local := filepath.Join(r.conf, "local", "config.yaml")
	const before = "secrets:\n  - name: store\n    params: {login: me}\n"
	writeFile(t, local, before)

	writeFile(t, filepath.Join(work, "local.model.yaml"), "moves:\n  - {from: \"secrets[store]\", to: \"secrets[main]\"}\n")
	git(t, work, "add", ".")
	r.push(r.cfgText + store + "unknown_key: 1\n")
	var out strings.Builder
	if err := cmdSync(context.Background(), &options{config: r.path}, &out); err == nil {
		t.Fatalf("conf partagée invalide acceptée\n%s", out.String())
	}
	if b, _ := os.ReadFile(local); string(b) != before {
		t.Fatalf("surcharge convertie malgré le retour arrière :\n%s", b)
	}

	r.push(r.cfgText + strings.Replace(store, "store,", "main,", 1))
	out.Reset()
	if err := cmdSync(context.Background(), &options{config: r.path}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	cfg, err := config.Load(r.path)
	if err != nil || len(cfg.Secrets) != 1 || cfg.Secrets[0].Name != "main" || cfg.Secrets[0].Params["login"] != "me" {
		t.Fatalf("surcharge non convertie : %v %+v\n%s", err, cfg, out.String())
	}
	if !strings.Contains(out.String(), "secrets[store] → secrets[main]") {
		t.Fatalf("conversion non signalée :\n%s", out.String())
	}

	writeFile(t, filepath.Join(work, "local.model.yaml"), "moves:\n  - {from: \"secrets[main].params\", to: \"secrets[main].bad\"}\n")
	git(t, work, "add", ".")
	r.push(r.cfgText + strings.Replace(store, "store,", "main,", 1) + "language: fr\n")
	kept, _ := os.ReadFile(local)
	out.Reset()
	_ = cmdSync(context.Background(), &options{config: r.path}, &out)
	if b, _ := os.ReadFile(local); string(b) != string(kept) {
		t.Fatalf("conversion invalide conservée :\n%s", b)
	}
	if _, err := config.Load(r.path); err != nil {
		t.Fatal(err)
	}
}

func TestInitWithoutModel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, "providers:\n  - {name: p, base_url: http://x, api_key_env: INFRAI_TEST_KEY}\n")
	var out strings.Builder
	for range 2 {
		out.Reset()
		if err := cmdInit(context.Background(), &options{config: path}, false, &out); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(out.String(), "INFRAI_TEST_KEY") {
		t.Fatalf("variable à renseigner non signalée :\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "local", "config.yaml")); !os.IsNotExist(err) {
		t.Fatal("local/config.yaml créé sans modèle")
	}
}
