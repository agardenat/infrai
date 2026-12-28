package localconf

import (
	"regexp"
	"slices"
	"strings"
)

var envLine = regexp.MustCompile(`^(\s*)(#[#\s]*)?((?:export\s+)?)([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

type envEntry struct {
	indent, comment, export, name, value string
}

func parseEnvLine(line string) (envEntry, bool) {
	m := envLine.FindStringSubmatch(strings.TrimRight(line, "\r"))
	if m == nil {
		return envEntry{}, false
	}
	return envEntry{m[1], m[2], m[3], m[4], m[5]}, true
}

func (e envEntry) String() string {
	return e.indent + e.comment + e.export + e.name + "=" + e.value
}

func (e envEntry) set() bool {
	return e.comment == "" && strings.Trim(strings.TrimSpace(e.value), `"'`) != ""
}

func (e envEntry) multiline() bool {
	v := strings.NewReplacer(`\\`, "", `\"`, "", `\'`, "").Replace(e.value)
	return strings.Count(v, `"`)%2 == 1 || strings.Count(v, `'`)%2 == 1 || strings.HasSuffix(v, `\`)
}

func envNames(text string, setOnly bool) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		if e, ok := parseEnvLine(l); ok && (e.set() || !setOnly) {
			out[e.name] = true
		}
	}
	return out
}

func migrateEnv(text string, renames map[string][]string, obsolete []string) (string, []string) {
	var out, done []string
	set, present := envNames(text, true), envNames(text, false)
	for _, line := range strings.Split(text, "\n") {
		e, ok := parseEnvLine(line)
		if !ok {
			out = append(out, line)
			continue
		}
		if slices.Contains(obsolete, e.name) && e.comment == "" && !e.multiline() {
			done = append(done, e.name+" → #")
			e.comment = "# "
			out = append(out, e.String())
			continue
		}
		news := renames[e.name]
		if len(news) == 0 {
			out = append(out, line)
			continue
		}
		var free []string
		for _, n := range news {
			if e.set() && !set[n] || !e.set() && !present[n] {
				free = append(free, n)
			}
		}
		switch {
		case len(free) > 0 && e.multiline() && len(free) > 1:
			free = free[:1]
		case len(free) == 0 && e.set() && !e.multiline():
			done = append(done, e.name+" → #")
			e.comment = "# "
			out = append(out, e.String())
			continue
		case len(free) == 0:
			out = append(out, line)
			continue
		}
		done = append(done, e.name+" → "+strings.Join(free, ", "))
		for _, n := range free {
			c := e
			c.name = n
			out = append(out, c.String())
			present[n] = true
			if e.set() {
				set[n] = true
			}
		}
	}
	return strings.Join(out, "\n"), done
}

func appendEnv(text string, vars []Var) string {
	var b strings.Builder
	b.WriteString(text)
	if text != "" && !strings.HasSuffix(text, "\n") {
		b.WriteString("\n")
	}
	for _, v := range vars {
		b.WriteString("\n")
		for _, l := range strings.Split(strings.TrimSpace(v.Description), "\n") {
			if l != "" {
				b.WriteString("# " + strings.TrimSpace(l) + "\n")
			}
		}
		b.WriteString("# export " + v.Name + "=\n")
	}
	return b.String()
}
