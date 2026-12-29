package localconf

import (
	"os"
	"os/user"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const askModel = `config:
  # Compte personnel
  secrets:
    - name: store
      enabled: true
      params:
        user:
        password_vault: cubbyhole/mine
        proxy_user:
  # Voix
  voice:
    name:
ask:
  - name: account
    description: Compte
    default: "${USER}"
    to: ["secrets[store].params.user", "secrets[store].params.proxy_user"]
`

const askFilled = `secrets:
  - name: store
    enabled: true
    params:
      user: jdoe
      password_vault: cubbyhole/mine
      proxy_user: jdoe
`

func asLogin(t *testing.T, name string) {
	t.Helper()
	saved := currentUser
	currentUser = func() (*user.User, error) { return &user.User{Username: name}, nil }
	t.Cleanup(func() { currentUser = saved })
}

func pending(t *testing.T, path string) []Question {
	t.Helper()
	q, err := Pending(path)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func fillAs(t *testing.T, path, value string) *Report {
	t.Helper()
	rep, err := Fill(path, map[string]string{"account": value}, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestAskFirstInstall(t *testing.T) {
	asLogin(t, `CORP\jdoe`)
	path := tree(t, map[string]string{ModelFile: askModel})
	update(t, path)
	q := pending(t, path)
	if len(q) != 1 || q[0].Default != "jdoe" || q[0].Label != "Compte" || q[0].Skipped {
		t.Fatalf("questions : %+v", q)
	}
	fillAs(t, path, "jdoe")
	got := strings.SplitN(read(t, path, "local/config.yaml"), "\n", 2)[1]
	want := "\n# Compte personnel\n" + askFilled + "\n# Voix\n# voice:\n#   name:\n"
	if got != want {
		t.Fatalf("local/config.yaml :\n%s\nattendu :\n%s", got, want)
	}
	if q := pending(t, path); len(q) != 0 {
		t.Fatalf("question reposée : %+v", q)
	}
	if rep := update(t, path); len(rep.Changes) != 0 {
		t.Fatalf("mise à jour non neutre : %+v", rep.Changes)
	}
}

func TestAskExistingFiles(t *testing.T) {
	for name, tc := range map[string]struct{ have, want string }{
		"empty":     {"", askFilled},
		"other":     {"# note\nlanguage: fr\n", "# note\nlanguage: fr\n\n# Compte personnel\n" + askFilled},
		"old head":  {"# Ancien texte\n# secrets:\n#   - name: store\n#     params:\n#       user:\n", "# Ancien texte\n" + askFilled},
		"custom":    {"# secrets:\n#   - name: store\n#     params:\n#       url: http://mine\n", "# secrets:\n#   - name: store\n#     params:\n#       url: http://mine\n\n# Compte personnel\n" + askFilled},
		"sibling":   {"secrets:\n  - name: b # gardé\n    enabled: true\n  # - name: store\n  #   enabled: true\n  #   params:\n  #     user:\nlanguage: fr\n", "secrets:\n  - name: b # gardé\n    enabled: true\n  - name: store\n    enabled: true\n    params:\n      user: jdoe\n      password_vault: cubbyhole/mine\n      proxy_user: jdoe\nlanguage: fr\n"},
		"no value":  {"secrets:\n  - name: store\n    enabled: true\n    params:\n      user: # à moi\n      password_vault: cubbyhole/autre\n", ""},
		"blank":     {"\nsecrets:\n  - name: store\n    enabled: true\n\n    params:\n      user:\n      password_vault: cubbyhole/autre\n", "\nsecrets:\n  - name: store\n    enabled: true\n\n    params:\n      user: jdoe\n      password_vault: cubbyhole/autre\n      proxy_user: jdoe\n"},
		"flow":      {"secrets: [{name: store, params: {user: }}]\n", ""},
		"commented": {"language: fr\n# fin\n", "language: fr\n# fin\n\n# Compte personnel\n" + askFilled},
	} {
		t.Run(name, func(t *testing.T) {
			path := tree(t, map[string]string{ModelFile: askModel, "local/config.yaml": tc.have + "\n"})
			if len(pending(t, path)) != 1 {
				t.Fatal("aucune question")
			}
			fillAs(t, path, "jdoe")
			got := read(t, path, "local/config.yaml")
			if tc.want != "" && strings.TrimSpace(strings.ReplaceAll(got, "# Compte personnel\n", "")) != strings.TrimSpace(strings.ReplaceAll(tc.want, "# Compte personnel\n", "")) {
				t.Errorf("obtenu :\n%s\nattendu :\n%s", got, tc.want)
			}
			var v struct {
				Secrets []struct {
					Name   string
					Params map[string]string
				}
			}
			if err := yaml.Unmarshal([]byte(got), &v); err != nil {
				t.Fatal(err)
			}
			if s := v.Secrets[len(v.Secrets)-1]; s.Name != "store" || s.Params["user"] != "jdoe" || s.Params["proxy_user"] != "jdoe" {
				t.Errorf("valeurs : %+v\n%s", v, got)
			}
			if len(pending(t, path)) != 0 {
				t.Error("question reposée")
			}
		})
	}
}

func TestAskNotPending(t *testing.T) {
	for _, have := range []string{
		"secrets:\n  - {name: store, params: {user: me}}\n",
		"secrets:\n  - {name: store, enabled: false}\n",
		"secrets:\n  - !remove {name: store}\n",
	} {
		path := tree(t, map[string]string{ModelFile: askModel, "local/config.yaml": have})
		if q := pending(t, path); len(q) != 0 {
			t.Errorf("%s : %+v", have, q)
		}
	}
}

func TestAskSkipped(t *testing.T) {
	path := tree(t, map[string]string{ModelFile: askModel, "local/config.yaml": "language: fr\n"})
	if rep := fillAs(t, path, ""); len(rep.Changes) != 0 {
		t.Fatalf("fichier modifié : %+v", rep.Changes)
	}
	if q := pending(t, path); len(q) != 1 || !q[0].Skipped {
		t.Fatalf("questions : %+v", q)
	}
	if got := read(t, path, "local/config.yaml"); got != "language: fr\n" {
		t.Fatalf("fichier modifié :\n%s", got)
	}
	rep := fillAs(t, path, "123")
	if got := read(t, path, "local/config.yaml"); !strings.Contains(got, `user: "123"`) {
		t.Fatalf("valeur non échappée :\n%s", got)
	}
	if err := rep.Restore(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path, "local/config.yaml"); got != "language: fr\n" {
		t.Fatalf("restauration :\n%s", got)
	}
}

func TestAccount(t *testing.T) {
	t.Setenv("SUDO_USER", "jdoe")
	for in, want := range map[string]string{"me": "me", `CORP\me`: "me", "root": "jdoe"} {
		asLogin(t, in)
		if got := account(); got != want {
			t.Errorf("%s : %q", in, got)
		}
	}
	currentUser = func() (*user.User, error) { return nil, os.ErrNotExist }
	path := tree(t, map[string]string{ModelFile: askModel})
	if q := pending(t, path); q[0].Default != "" {
		t.Errorf("défaut sans compte : %q", q[0].Default)
	}
}
