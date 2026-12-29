package localconf

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/agardenat/infrai/internal/i18n"
)

type VarState struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Optional    bool   `json:"optional,omitempty"`
	Set         bool   `json:"set"`
}

type AskState struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Default string `json:"default,omitempty"`
	Set     bool   `json:"set"`
}

type State struct {
	Env []VarState `json:"env"`
	Ask []AskState `json:"ask"`
}

type Values struct {
	Env map[string]string `json:"env"`
	Ask map[string]string `json:"ask"`
}

func States(configPath string) (*State, error) {
	dir := filepath.Dir(configPath)
	m, err := Read(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = &Model{}
	}
	used, err := usedVars(dir)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, m.envFile()))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	set := envNames(string(data), true)
	st := &State{Env: []VarState{}, Ask: []AskState{}}
	for _, v := range m.allVars(used) {
		st.Env = append(st.Env, VarState{Name: v.Name, Description: strings.TrimSpace(v.Description), Optional: v.Optional, Set: set[v.Name]})
	}
	pending, err := Pending(configPath)
	if err != nil {
		return nil, err
	}
	for _, a := range m.Ask {
		s := AskState{Name: a.Name, Label: a.Description, Set: true}
		if s.Label == "" {
			s.Label = a.Name
		}
		if i := slices.IndexFunc(pending, func(q Question) bool { return q.Name == a.Name }); i >= 0 {
			s.Set, s.Default = false, pending[i].Default
		}
		st.Ask = append(st.Ask, s)
	}
	return st, nil
}

func SetEnv(configPath string, values map[string]string, now time.Time) (*Report, error) {
	dir := filepath.Dir(configPath)
	m, err := Read(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = &Model{}
	}
	used, err := usedVars(dir)
	if err != nil {
		return nil, err
	}
	known := m.allVars(used)
	for name, v := range values {
		if !slices.ContainsFunc(known, func(k Var) bool { return k.Name == name }) {
			return nil, i18n.E("localconf.env_unknown", name)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return nil, i18n.E("localconf.env_value", name)
		}
	}
	unlock, err := lockLocal(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	rep := newReport(dir, m)
	data, err := os.ReadFile(rep.EnvPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	c := Change{Path: rep.EnvPath, Created: err != nil, before: data, after: string(data)}
	if c.Created {
		c.after = "# " + i18n.T("localconf.env_header") + "\n"
	}
	for _, k := range known {
		if v, ok := values[k.Name]; ok {
			c.after = putEnv(c.after, k.Name, v)
			c.Filled = append(c.Filled, k.Name)
		}
	}
	if len(c.Filled) == 0 || c.after == string(c.before) {
		return rep, nil
	}
	rep.keep(c)
	return rep, rep.Changes[0].write(now)
}

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_.,:/@%+=#-]*$`)

func quoteEnv(v string) string {
	if plainValue.MatchString(v) && !strings.HasPrefix(v, "#") {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

func putEnv(text, name, value string) string {
	line := "export " + name + "=" + quoteEnv(value)
	if value == "" {
		line = "# export " + name + "="
	}
	lines := strings.Split(text, "\n")
	at := -1
	for i, l := range lines {
		e, ok := parseEnvLine(l)
		if !ok || e.name != name {
			continue
		}
		if e.comment == "" {
			at = i
			break
		}
		if at < 0 {
			at = i
		}
	}
	if at >= 0 {
		lines[at] = line
		return strings.Join(lines, "\n")
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + line + "\n"
}
