package localconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const stateModel = `env:
  vars:
    - name: LLM_KEY
      description: Clé du modèle
    - name: STORE_ID
      optional: true
` + askModel

func stateDir(t *testing.T, env string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{ModelFile: stateModel, mainFile: "providers: []\n", DefaultEnvFile: env} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, mainFile)
}

func TestStates(t *testing.T) {
	asLogin(t, "jdoe")
	path := stateDir(t, "export LLM_KEY=abc\n# export STORE_ID=\n")
	st, err := States(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Env) != 2 || !st.Env[0].Set || st.Env[0].Description != "Clé du modèle" || st.Env[1].Set || !st.Env[1].Optional {
		t.Fatalf("%+v", st.Env)
	}
	if len(st.Ask) != 1 || st.Ask[0].Set || st.Ask[0].Default != "jdoe" || st.Ask[0].Label != "Compte" {
		t.Fatalf("%+v", st.Ask)
	}
	fillAs(t, path, "jdoe")
	if st, err = States(path); err != nil || !st.Ask[0].Set {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestSetEnv(t *testing.T) {
	path := stateDir(t, "# en-tête\nexport LLM_KEY=ancienne\n# Magasin\n# export STORE_ID=\nexport AUTRE=1\n")
	env := filepath.Join(filepath.Dir(path), DefaultEnvFile)
	hard := `a'b $(touch /tmp/x) "c" \ #d`
	if _, err := SetEnv(path, map[string]string{"LLM_KEY": "sk-1/2=", "STORE_ID": hard}, time.Now()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(env)
	if !strings.HasPrefix(string(data), "# en-tête\nexport LLM_KEY=sk-1/2=\n# Magasin\nexport STORE_ID='") || !strings.HasSuffix(string(data), "\nexport AUTRE=1\n") {
		t.Fatalf("%s", data)
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		out, err := exec.Command(sh, "-c", `. "$1"; printf %s "$STORE_ID"`, "sh", env).Output()
		if err != nil || string(out) != hard {
			t.Fatalf("%q %v", out, err)
		}
	}
	if _, err := SetEnv(path, map[string]string{"LLM_KEY": ""}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if data, _ = os.ReadFile(env); !strings.Contains(string(data), "\n# export LLM_KEY=\n") {
		t.Fatalf("%s", data)
	}
	for _, bad := range []map[string]string{{"PATH": "/x"}, {"LLM_KEY": "a\nexport PATH=/x"}} {
		if _, err := SetEnv(path, bad, time.Now()); err == nil {
			t.Fatalf("%v accepté", bad)
		}
	}
	if after, _ := os.ReadFile(env); string(after) != string(data) {
		t.Fatalf("%s", after)
	}
}
