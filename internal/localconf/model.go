package localconf

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agardenat/infrai/internal/brand"
	"github.com/agardenat/infrai/internal/i18n"
	"github.com/agardenat/infrai/internal/integrity"
)

const (
	ModelFile      = "local.model.yaml"
	DefaultEnvFile = "secrets.env"
	localDir       = "local"
	mainFile       = "config.yaml"
)

type Model struct {
	Env     Env                  `yaml:"env"`
	Config  yaml.Node            `yaml:"config"`
	Ask     []Ask                `yaml:"ask"`
	Clients map[string]yaml.Node `yaml:"clients"`
	Moves   []Move               `yaml:"moves"`
}

type Env struct {
	File     string   `yaml:"file"`
	Vars     []Var    `yaml:"vars"`
	Obsolete []string `yaml:"obsolete"`
}

type Var struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	From        []string `yaml:"from"`
	Optional    bool     `yaml:"optional"`
}

type Move struct {
	File string `yaml:"file"`
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

var builtinMoves []Move

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func Read(dir string) (*Model, error) {
	path := filepath.Join(dir, ModelFile)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	data, err := integrity.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := parseModel(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func parseModel(data []byte) (*Model, error) {
	var m Model
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return &m, m.validate()
}

func (m *Model) validate() error {
	if f := m.Env.File; f != "" && filepath.Base(f) != f {
		return i18n.E("localconf.env_file", f)
	}
	names := map[string]bool{}
	for _, v := range m.Env.Vars {
		if !envName.MatchString(v.Name) || names[v.Name] {
			return i18n.E("localconf.env_name", v.Name)
		}
		names[v.Name] = true
	}
	for _, v := range m.Env.Vars {
		for _, old := range v.From {
			if !envName.MatchString(old) || names[old] {
				return i18n.E("localconf.env_from", v.Name, old)
			}
		}
	}
	for _, o := range m.Env.Obsolete {
		if !envName.MatchString(o) || names[o] {
			return i18n.E("localconf.env_obsolete", o)
		}
	}
	for what, n := range m.sections() {
		if n.Kind != yaml.MappingNode {
			return i18n.E("localconf.section", what)
		}
	}
	for _, mv := range m.Moves {
		if err := mv.validate(); err != nil {
			return err
		}
	}
	return m.validateAsk()
}

func (m *Model) sections() map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	if !m.Config.IsZero() && !isNull(&m.Config) {
		out[mainFile] = &m.Config
	}
	for name, n := range m.Clients {
		if isNull(&n) {
			continue
		}
		out[filepath.Join("clients", name+".yaml")] = &n
	}
	return out
}

func (m *Model) envFile() string {
	if m.Env.File != "" {
		return m.Env.File
	}
	return DefaultEnvFile
}

func (m *Model) renames() map[string][]string {
	out := map[string][]string{}
	for _, v := range m.Env.Vars {
		for _, old := range v.From {
			out[old] = append(out[old], v.Name)
		}
	}
	return out
}

func (m *Model) AliasEnv() {
	if m == nil {
		return
	}
	for _, v := range m.Env.Vars {
		if os.Getenv(v.Name) != "" {
			continue
		}
		for _, old := range v.From {
			if value := os.Getenv(old); value != "" {
				_ = os.Setenv(v.Name, value)
				break
			}
		}
	}
}

var (
	refRe    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	systemRe = regexp.MustCompile(`^(HOME|USER|LOGNAME|USERNAME|USERPROFILE|APPDATA|LOCALAPPDATA|PATH|PWD|SHELL|TMPDIR|TEMP|TMP|LANG|LC_.*|XDG_.*)$`)
)

type usage struct {
	name   string
	owners []string
}

func usedVars(dir string) ([]usage, error) {
	files, err := filepath.Glob(filepath.Join(dir, "clients", "*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []usage
	for _, f := range append([]string{filepath.Join(dir, mainFile)}, files...) {
		data, err := integrity.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		collectVars(&doc, "", "", &out)
	}
	return out, nil
}

func collectVars(n *yaml.Node, key, owner string, out *[]usage) {
	switch n.Kind {
	case yaml.ScalarNode:
		if strings.HasSuffix(key, "_env") && envName.MatchString(n.Value) {
			addUsage(out, n.Value, owner)
		}
		for _, m := range refRe.FindAllStringSubmatch(n.Value, -1) {
			addUsage(out, m[1], owner)
		}
	case yaml.MappingNode:
		if name := scalar(n, "name"); name != "" {
			owner = name
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i].Value; k != "command" && k != "context" {
				collectVars(n.Content[i+1], k, owner, out)
			}
		}
	default:
		for _, c := range n.Content {
			collectVars(c, key, owner, out)
		}
	}
}

func addUsage(out *[]usage, name, owner string) {
	if systemRe.MatchString(name) || strings.HasPrefix(name, brand.Env("CONFIG")) {
		return
	}
	i := slices.IndexFunc(*out, func(u usage) bool { return u.name == name })
	if i < 0 {
		*out = append(*out, usage{name: name})
		i = len(*out) - 1
	}
	if u := &(*out)[i]; owner != "" && !slices.Contains(u.owners, owner) {
		u.owners = append(u.owners, owner)
	}
}

func (m *Model) allVars(used []usage) []Var {
	out := slices.Clone(m.Env.Vars)
	old := m.renames()
	for _, u := range used {
		if len(old[u.name]) > 0 || slices.Contains(m.Env.Obsolete, u.name) {
			continue
		}
		i := slices.IndexFunc(out, func(v Var) bool { return v.Name == u.name })
		if i < 0 {
			out = append(out, Var{Name: u.name})
			i = len(out) - 1
		}
		if out[i].Description == "" && len(u.owners) > 0 {
			out[i].Description = i18n.T("localconf.used_by", strings.Join(u.owners, ", "))
		}
	}
	return out
}
