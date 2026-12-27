package brand

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const Default = "infrai"

var (
	valid = regexp.MustCompile(`^[a-z][a-z0-9]{1,31}$`)
	word  = regexp.MustCompile(`\b(?:([Dd]|[Qq]u)'infrai\b|infrai\b|INFRAI_)`)
	name  = fromPath(first(os.Args))
)

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func fromPath(path string) string {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
		base = strings.ToLower(strings.TrimSuffix(base, ext))
	}
	if !valid.MatchString(base) {
		return Default
	}
	return base
}

func Name() string { return name }

func Env(key string) string { return strings.ToUpper(name) + "_" + key }

func Text(s string) string { return rename(s, name) }

func rename(s, to string) string {
	if to == Default {
		return s
	}
	return word.ReplaceAllStringFunc(s, func(m string) string {
		if m == "INFRAI_" {
			return strings.ToUpper(to) + "_"
		}
		elided, _, found := strings.Cut(m, "'")
		switch {
		case !found:
			return to
		case strings.ContainsRune("aeiouy", rune(to[0])):
			return elided + "'" + to
		}
		return elided + "e " + to
	})
}
