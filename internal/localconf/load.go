package localconf

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type wordState int

const (
	wordDone wordState = iota
	wordOpen
	wordUnsupported
)

var varRef = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})`)

func LoadEnv(dir string, m *Model) {
	if m == nil {
		m = &Model{}
	}
	m.AliasEnv()
	data, err := os.ReadFile(filepath.Join(dir, m.envFile()))
	if err != nil {
		return
	}
	for name, value := range envValues(string(data), os.LookupEnv) {
		if _, set := os.LookupEnv(name); !set && value != "" {
			_ = os.Setenv(name, value)
		}
	}
	m.AliasEnv()
}

func envValues(text string, lookup func(string) (string, bool)) map[string]string {
	out := map[string]string{}
	get := func(name string) string {
		if v, ok := lookup(name); ok {
			return v
		}
		return out[name]
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		e, ok := parseEnvLine(lines[i])
		if !ok || e.comment != "" {
			continue
		}
		raw, last := e.value, i
		value, state := shellWord(raw, get)
		for state == wordOpen && last+1 < len(lines) {
			last++
			raw += "\n" + lines[last]
			value, state = shellWord(raw, get)
		}
		if state != wordOpen {
			i = last
		}
		if state != wordDone || strings.ContainsRune(value, 0) {
			delete(out, e.name)
			continue
		}
		out[e.name] = value
	}
	return out
}

func shellWord(s string, get func(string) string) (string, wordState) {
	var b strings.Builder
	quoted := false
	if strings.HasPrefix(s, "~") {
		return "", wordUnsupported
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 == len(s) {
				return "", wordOpen
			}
			i++
			switch {
			case s[i] == '\n':
			case quoted && !strings.ContainsRune("\\\"$`", rune(s[i])):
				b.WriteByte('\\')
				b.WriteByte(s[i])
			default:
				b.WriteByte(s[i])
			}
		case c == '"':
			quoted = !quoted
		case c == '$':
			m := varRef.FindStringSubmatch(s[i:])
			if m == nil {
				return "", wordUnsupported
			}
			v := get(m[1] + m[2])
			if !quoted && strings.ContainsAny(v, " \t\n*?[") {
				return "", wordUnsupported
			}
			b.WriteString(v)
			i += len(m[0]) - 1
		case c == '`':
			return "", wordUnsupported
		case quoted:
			b.WriteByte(c)
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return "", wordOpen
			}
			b.WriteString(s[i+1 : i+1+end])
			i += end + 1
		case c == ' ' || c == '\t' || c == '\n':
			rest := strings.TrimLeft(s[i:], " \t")
			if rest == "" || rest[0] == '#' || rest[0] == '\n' {
				return b.String(), wordDone
			}
			return "", wordUnsupported
		case strings.IndexByte(";&|<>()", c) >= 0:
			return "", wordUnsupported
		default:
			b.WriteByte(c)
		}
	}
	if quoted {
		return "", wordOpen
	}
	return b.String(), wordDone
}
