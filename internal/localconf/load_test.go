package localconf

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func unsetEnv(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		t.Setenv(n, "")
		_ = os.Unsetenv(n)
	}
}

func TestEnvValuesLikeShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh absent")
	}
	for name, value := range map[string]string{
		"nu":                   `sk-1/2=ab#c`,
		"commentaire":          `abc # note`,
		"apostrophes":          `'a b $X "c" \d'`,
		"guillemets":           `"a \"b\" \$X \d 'c'"`,
		"échappé":              `a\ b\$c\&d\'e`,
		"collé":                `a'b c'"d e"\'f`,
		"variable":             `"${BASE}/x-$BASE"`,
		"variable nue":         `$BASE/x`,
		"plusieurs lignes":     "'a\nexport OTHER=no\nb'",
		"suite de ligne":       "ab\\\ncd",
		"espace finale":        "abc  ",
		"apostrophe encadrée":  `'a'\''b'`,
		"vide entre guillemet": `""`,
	} {
		t.Run(name, func(t *testing.T) {
			unsetEnv(t, "BASE", "OTHER", "VAL")
			text := "export BASE=base\nexport VAL=" + value + "\nexport AFTER=ok\n"
			file := filepath.Join(t.TempDir(), "env")
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			want, err := exec.Command(sh, "-c", `. "$1"; printf %s "$VAL"`, "sh", file).Output()
			if err != nil {
				t.Fatal(err)
			}
			got := envValues(text, os.LookupEnv)
			if v, ok := got["VAL"]; !ok || v != string(want) {
				t.Fatalf("%q, attendu %q", v, want)
			}
			if _, leaked := got["OTHER"]; leaked || got["AFTER"] != "ok" {
				t.Fatalf("%q", got)
			}
		})
	}
}

func TestEnvValuesNeverRunsNorGuesses(t *testing.T) {
	none := func(string) (string, bool) { return "", false }
	for _, value := range []string{"$(id)", "\"`id`\"", "~/x", "a; b", "a b", "$'a'", "${X:-y}", `"ouvert`, "'ouvert"} {
		got := envValues("VAL=avant\nexport VAL="+value+"\nexport AFTER=ok\n", none)
		if v, ok := got["VAL"]; ok || got["AFTER"] != "ok" {
			t.Fatalf("%s : %q %q", value, v, got)
		}
	}
	if got := envValues("# export VAL=x\r\nexport CR=y\r\n", none); len(got) != 1 || got["CR"] != "y" {
		t.Fatalf("%q", got)
	}
}

func TestLoadEnv(t *testing.T) {
	unsetEnv(t, "T_FILE", "T_KEPT", "T_EMPTY", "T_OLD", "T_NEW", "T_BLANK")
	t.Setenv("T_KEPT", "shell")
	t.Setenv("T_EMPTY", "")
	dir := t.TempDir()
	LoadEnv(dir, nil)
	text := "export T_FILE=file\nexport T_KEPT=file\nexport T_EMPTY=file\nexport T_OLD=old\nexport T_BLANK=\n"
	if err := os.WriteFile(filepath.Join(dir, "mine.env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadEnv(dir, &Model{Env: Env{File: "mine.env", Vars: []Var{{Name: "T_NEW", From: []string{"T_OLD"}}}}})
	for name, want := range map[string]string{"T_FILE": "file", "T_KEPT": "shell", "T_EMPTY": "", "T_NEW": "old"} {
		if got := os.Getenv(name); got != want {
			t.Fatalf("%s = %q, attendu %q", name, got, want)
		}
	}
	if _, set := os.LookupEnv("T_BLANK"); set {
		t.Fatal("variable vide définie")
	}
}
