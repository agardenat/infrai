package brand

import "testing"

func TestFromPath(t *testing.T) {
	for path, want := range map[string]string{
		"infrai":               "infrai",
		"/usr/local/bin/ops":   "ops",
		"./ops.exe":            "ops",
		"Ops.EXE":              "ops",
		"":                     Default,
		"infrai-linux-amd64":   Default,
		"/tmp/brand.test":      Default,
		"-ops":                 Default,
		"..":                   Default,
		"/usr/local/bin/o ps":  Default,
		"/usr/local/bin/..ops": Default,
	} {
		if got := fromPath(path); got != want {
			t.Errorf("%q : %q, attendu %q", path, got, want)
		}
	}
	if Name() != Default || Env("CONFIG") != "INFRAI_CONFIG" {
		t.Fatal(Name(), Env("CONFIG"))
	}
}

func TestRename(t *testing.T) {
	const s = "infrai run : version d'infrai, blocs qu'infrai remplit, $INFRAI_CONFIG, ~/.config/infrai/config.yaml, moninfrai, __infraiQuery"
	if got := rename(s, Default); got != s {
		t.Fatal(got)
	}
	if got, want := rename(s, "ops"), "ops run : version d'ops, blocs qu'ops remplit, $OPS_CONFIG, ~/.config/ops/config.yaml, moninfrai, __infraiQuery"; got != want {
		t.Fatal(got)
	}
	if got, want := rename(s, "tool"), "tool run : version de tool, blocs que tool remplit, $TOOL_CONFIG, ~/.config/tool/config.yaml, moninfrai, __infraiQuery"; got != want {
		t.Fatal(got)
	}
}
