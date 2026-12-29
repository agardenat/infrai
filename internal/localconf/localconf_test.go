package localconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const testModel = `env:
  vars:
    - {name: APP_KEY, description: clé du fournisseur}
    - {name: STORE_MAIN, from: [STORE]}
    - {name: STORE_SSH, from: [STORE_REMOTE], optional: true}
  obsolete: [OLD_KEY]
config:
  # Limite de la clé personnelle
  providers:
    - name: hub
      max_requests_per_minute: 30
  # Compte personnel
  secrets:
    - name: store
      enabled: true
      params:
        # Identifiant de connexion
        user:
        proxy_user:
clients:
  acme:
    params:
      ssh_user:
moves:
  - {from: "secrets[*].params.login", to: "secrets[*].params.user"}
  - {from: "secrets[vault-a]", to: "secrets[store]"}
  - {from: limits_rpm, to: "providers[hub].max_requests_per_minute"}
  - {from: old_section}
  - {file: "clients/*.yaml", from: "instances[*].params.addr", to: "instances[*].params.url"}
`

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	base := map[string]string{
		"config.yaml":       "providers:\n  - {name: hub, api_key_env: APP_KEY}\nmcp:\n  - name: tools\n    args: [\"${HOME}\"]\n    headers: {Authorization: \"Bearer ${TOOLS_TOKEN}\"}\n",
		"clients/acme.yaml": "name: acme\ninstances:\n  - name: vm-acme\n    params: {password_vault: \"store:${STORE_MAIN}\", user_env: ACME_USER}\n",
		ModelFile:           testModel,
	}
	for k, v := range files {
		base[k] = v
	}
	for k, v := range base {
		if v == "" {
			continue
		}
		p := filepath.Join(dir, k)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "config.yaml")
}

func update(t *testing.T, path string) *Report {
	t.Helper()
	rep, err := Update(path, false, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func read(t *testing.T, path, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func withEnvFile(t *testing.T) {
	t.Helper()
	saved := hasEnvFile
	hasEnvFile = true
	t.Cleanup(func() { hasEnvFile = saved })
}

func TestFirstInstall(t *testing.T) {
	withEnvFile(t)
	path := tree(t, nil)
	rep := update(t, path)
	env := read(t, path, "secrets.env")
	for _, want := range []string{"\n# clé du fournisseur\n# export APP_KEY=\n", "\n# export STORE_MAIN=\n", "tools\n# export TOOLS_TOKEN=\n", "vm-acme\n# export ACME_USER=\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("%q absent de :\n%s", want, env)
		}
	}
	if strings.Contains(env, "HOME") || strings.Contains(env, "OLD_KEY") || len(envNames(env, true)) != 0 {
		t.Errorf("variables inattendues :\n%s", env)
	}
	if len(rep.Unset) != 4 {
		t.Errorf("variables sans valeur : %v", rep.Unset)
	}
	got := strings.SplitN(read(t, path, "local/config.yaml"), "\n", 2)[1]
	want := `
# Limite de la clé personnelle
providers:
  - name: hub
    max_requests_per_minute: 30

# Compte personnel
# secrets:
#   - name: store
#     enabled: true
#     params:
#       # Identifiant de connexion
#       user:
#       proxy_user:
`
	if got != want {
		t.Errorf("local/config.yaml :\n%s\nattendu :\n%s", got, want)
	}
	if c := read(t, path, "local/clients/acme.yaml"); !strings.HasSuffix(c, "\n# params:\n#   ssh_user:\n") {
		t.Errorf("client :\n%s", c)
	}
	if rep := update(t, path); len(rep.Changes) != 0 {
		t.Errorf("seconde exécution non neutre : %+v", rep.Changes)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	withEnvFile(t)
	path := tree(t, nil)
	rep, err := Update(path, true, time.Now())
	if err != nil || len(rep.Changes) != 3 {
		t.Fatalf("%v %+v", err, rep)
	}
	for _, p := range []string{"local", "secrets.env"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), p)); !os.IsNotExist(err) {
			t.Errorf("%s écrit", p)
		}
	}
}

func TestMigrateEnv(t *testing.T) {
	withEnvFile(t)
	path := tree(t, map[string]string{"secrets.env": "export APP_KEY='k=1'\nexport STORE=12#pw\n# export STORE_REMOTE=\nexport OLD_KEY=zz\nexport MINE=1\n"})
	rep := update(t, path)
	env := read(t, path, "secrets.env")
	if !strings.HasPrefix(env, "export APP_KEY='k=1'\nexport STORE_MAIN=12#pw\n# export STORE_SSH=\n# export OLD_KEY=zz\nexport MINE=1\n") {
		t.Fatalf("secrets.env :\n%s", env)
	}
	if strings.Count(env, "STORE_MAIN") != 1 || strings.Count(env, "STORE_SSH") != 1 || !strings.Contains(env, "# export TOOLS_TOKEN=") {
		t.Fatalf("ajouts :\n%s", env)
	}
	var backup string
	for _, c := range rep.Changes {
		if c.Path == rep.EnvPath {
			backup = c.Backup
		}
	}
	if !strings.HasSuffix(backup, "secrets.env.bak-20260102-030405") || !strings.Contains(read(t, path, filepath.Base(backup)), "export STORE=12#pw") {
		t.Fatalf("sauvegarde %q", backup)
	}
	trimmed := strings.Split(env, "\n# ")[0] + "\n"
	if err := os.WriteFile(rep.EnvPath, []byte(trimmed), 0o600); err != nil {
		t.Fatal(err)
	}
	if update(t, path); read(t, path, "secrets.env") != trimmed {
		t.Fatal("entrées supprimées par l'utilisateur proposées de nouveau")
	}
}

func TestMigrateEnvCases(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"déjà renseignée": {"export A=1\nexport N=2\n", "# export A=1\nexport N=2\n"},
		"valeur vide":     {"export N=\nA=1\n", "export N=\nN=1\n"},
		"multiligne":      {"export A=\"x\ny\"\n", "export N=\"x\ny\"\n"},
		"deux cibles":     {"export B=1\n", "export N1=1\nexport N2=1\n"},
		"obsolète multi":  {"export O='x\ny'\n", "export O='x\ny'\n"},
		"prose":           {"# A est une clé\n", "# A est une clé\n"},
	} {
		if got, _ := migrateEnv(c.in, map[string][]string{"A": {"N"}, "B": {"N1", "N2"}}, []string{"O"}); got != c.want {
			t.Errorf("%s : %q, attendu %q", name, got, c.want)
		}
	}
}

func TestMigrateYAML(t *testing.T) {
	path := tree(t, map[string]string{
		"local/config.yaml": `# en-tête

limits_rpm: 12

secrets:
  - name: vault-a   # le mien
    params:
      login: me
      password_vault: "store:${STORE}"
old_section: {a: 1}
`,
		"local/clients/acme.yaml": "instances:\n  - name: vm-acme\n    params:\n      addr: \"https://x\"   # adresse\n\n  - name: other\n    params: {addr: y}\n",
	})
	update(t, path)
	text := read(t, path, "local/config.yaml")
	var got struct {
		Providers []struct {
			Name string
			RPM  int `yaml:"max_requests_per_minute"`
		}
		Secrets []struct {
			Name   string
			Params map[string]string
		}
		Old any `yaml:"old_section"`
		RPM any `yaml:"limits_rpm"`
	}
	if err := yaml.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Providers) != 1 || got.Providers[0].Name != "hub" || got.Providers[0].RPM != 12 || got.Old != nil || got.RPM != nil {
		t.Fatalf("%+v\n%s", got, text)
	}
	if s := got.Secrets; len(s) != 1 || s[0].Name != "store" || s[0].Params["user"] != "me" || s[0].Params["password_vault"] != "store:${STORE_MAIN}" {
		t.Fatalf("%+v\n%s", got, text)
	}
	for _, want := range []string{"# en-tête", "# le mien", "      # proxy_user:", "    # enabled: true"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q absent de :\n%s", want, text)
		}
	}
	if c := read(t, path, "local/clients/acme.yaml"); !strings.HasPrefix(c, "instances:\n  - name: vm-acme\n    params:\n      url: \"https://x\"   # adresse\n\n  - name: other\n    params: {url: y}\n") {
		t.Errorf("mise en forme perdue :\n%s", c)
	}
}

func TestAddCommentedKeepsData(t *testing.T) {
	model := "secrets:\n  - name: store\n    params:\n      user:\n      extra: 1\n  - name: two\n    params: {a: }\nvoice:\n  name:\n"
	for name, in := range map[string]string{
		"liste non indentée": "secrets:\n- name: store\n  params:\n    user: me\nlanguage: fr\n",
		"bloc littéral":      "secrets:\n  - name: store\n    params:\n      user: |\n        a\n        # b\nlanguage: fr\n",
		"notation en ligne":  "secrets: [{name: store, params: {user: me}}]\n",
		"sans fin de ligne":  "secrets:\n  - name: store\n    params:\n      user: me",
		"section vide":       "secrets:\nlanguage: fr\n",
		"commentaires seuls": "# rien\n",
		"fichier vide":       "",
	} {
		doc, err := parseDoc(in)
		if err != nil {
			t.Fatal(err)
		}
		m, err := parseDoc(model)
		if err != nil {
			t.Fatal(err)
		}
		out, added, err := addCommented(in, missing(m.Content[0], doc.Content[0], nil, ""))
		if err != nil || len(added) == 0 || !sameData(in, out) {
			t.Errorf("%s : %v %v\n%s", name, err, added, out)
		}
		if again, added, _ := addCommented(out, missing(m.Content[0], doc.Content[0], nil, "")); name == "section vide" && (again != out || len(added) != 0) {
			t.Errorf("%s : bloc ajouté deux fois\n%s", name, again)
		}
		t.Logf("%s\n%s", name, out)
	}
}

func TestRestore(t *testing.T) {
	withEnvFile(t)
	const env = "export STORE=1\n"
	path := tree(t, map[string]string{"secrets.env": env})
	rep := update(t, path)
	if err := rep.Restore(); err != nil {
		t.Fatal(err)
	}
	if read(t, path, "secrets.env") != env {
		t.Fatal("secrets.env non restauré")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.bak-*"))
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "local", "config.yaml")); !os.IsNotExist(err) || len(left) > 0 {
		t.Fatalf("fichiers restants : %v %v", err, left)
	}
}

func TestAliasEnv(t *testing.T) {
	m, err := parseModel([]byte(testModel))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORE_MAIN", "")
	t.Setenv("STORE", "12")
	m.AliasEnv()
	if os.Getenv("STORE_MAIN") != "12" {
		t.Fatal("ancien nom non repris")
	}
}

func TestInvalidModel(t *testing.T) {
	for _, bad := range []string{
		"unknown: 1\n",
		"env: {file: ../x}\n",
		"env: {vars: [{name: 1A}]}\n",
		"env: {vars: [{name: A}, {name: B, from: [A]}]}\n",
		"env: {vars: [{name: A}], obsolete: [A]}\n",
		"config: [a]\n",
		"moves: [{from: \"a..b\"}]\n",
		"moves: [{from: a, to: a.b}]\n",
		"moves: [{from: \"a[*].b\", to: c}]\n",
		"moves: [{file: ../x.yaml, from: a}]\n",
		"config: {a: 1}\nask: [{to: [a]}]\n",
		"config: {a: 1}\nask: [{name: x}]\n",
		"config: {a: 1}\nask: [{name: x, to: [b]}]\n",
		"config: {a: {b: 1}}\nask: [{name: x, to: [a]}]\n",
		"config: {a: [{name: n, b: }]}\nask: [{name: x, to: [\"a[*].b\"]}]\n",
	} {
		if _, err := parseModel([]byte(bad)); err == nil {
			t.Errorf("accepté : %s", bad)
		}
	}
	if _, err := parseModel(nil); err != nil {
		t.Error(err)
	}
}

func TestExampleModel(t *testing.T) {
	data, err := os.ReadFile("../../local.model.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := parseModel(data); err != nil || len(m.Moves) == 0 || len(m.Ask) != 1 || len(m.sections()) != 2 {
		t.Fatalf("%v %+v", err, m)
	}
}
