package localconf

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/agardenat/infrai/internal/i18n"
)

const (
	accountRef = "${USER}"
	skippedKey = "ask"
)

type Ask struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Default     string   `yaml:"default"`
	To          []string `yaml:"to"`
}

type Question struct {
	Name    string
	Label   string
	Default string
	Skipped bool
}

var currentUser = user.Current

func account() string {
	name := ""
	if u, err := currentUser(); err == nil {
		name = u.Username
	}
	name = name[strings.LastIndex(name, `\`)+1:]
	if name == "root" {
		return os.Getenv("SUDO_USER")
	}
	return name
}

func (m *Model) validateAsk() error {
	names := map[string]bool{}
	for _, a := range m.Ask {
		if a.Name == "" || names[a.Name] {
			return i18n.E("localconf.ask_name", a.Name)
		}
		names[a.Name] = true
		if len(a.To) == 0 {
			return i18n.E("localconf.ask_to", a.Name, "")
		}
		for _, to := range a.To {
			path, ok := parsePath(to)
			if ok {
				found := find(&m.Config, path)
				ok = len(found) == 1 && found[0].value().Kind == yaml.ScalarNode && !strings.Contains(to, "[*]")
			}
			if !ok {
				return i18n.E("localconf.ask_to", a.Name, to)
			}
		}
	}
	return nil
}

func (a Ask) paths() [][]segment {
	var out [][]segment
	for _, to := range a.To {
		p, _ := parsePath(to)
		out = append(out, p)
	}
	return out
}

func empty(n *yaml.Node) bool {
	return isNull(n) || n.Kind == yaml.ScalarNode && n.Value == ""
}

func (a Ask) answered(root *yaml.Node) bool {
	return slices.ContainsFunc(a.paths(), func(p []segment) bool {
		for i := 1; i < len(p); i++ {
			for _, m := range find(root, p[:i]) {
				if v := m.value(); v.Tag == "!remove" || scalar(v, "enabled") == "false" {
					return true
				}
			}
		}
		return slices.ContainsFunc(find(root, p), func(m match) bool { return !empty(m.value()) })
	})
}

func Pending(configPath string) ([]Question, error) {
	dir := filepath.Dir(configPath)
	m, err := Read(dir)
	if err != nil || m == nil || len(m.Ask) == 0 {
		return nil, err
	}
	path := filepath.Join(dir, localDir, mainFile)
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	doc, err := parseDoc(string(data))
	if err != nil {
		return nil, i18n.E("config.local", path, err)
	}
	rep := newReport(dir, m)
	var out []Question
	for _, a := range m.Ask {
		if a.answered(doc.Content[0]) {
			continue
		}
		q := Question{Name: a.Name, Label: a.Description, Default: a.Default, Skipped: slices.Contains(rep.offered[skippedKey], a.Name)}
		if q.Label == "" {
			q.Label = a.Name
		}
		if strings.Contains(q.Default, accountRef) {
			if name := account(); name == "" {
				q.Default = ""
			} else {
				q.Default = strings.ReplaceAll(q.Default, accountRef, name)
			}
		}
		out = append(out, q)
	}
	return out, nil
}

func Fill(configPath string, answers map[string]string, now time.Time) (*Report, error) {
	dir := filepath.Dir(configPath)
	m, err := Read(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return &Report{}, nil
	}
	unlock, err := lockLocal(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	rep := newReport(dir, m)
	path := filepath.Join(dir, localDir, mainFile)
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	c := Change{Path: path, Created: err != nil, before: data, after: string(data)}
	if c.Created {
		c.after = "# " + i18n.T("localconf.file_header") + "\n"
	}
	skipped := false
	for _, a := range m.Ask {
		v, ok := answers[a.Name]
		switch {
		case !ok:
		case v == "":
			skipped = len(rep.offer(skippedKey, []string{a.Name})) > 0 || skipped
		default:
			if c.after, err = m.fill(c.after, a, v); err != nil {
				return nil, i18n.E("config.local", path, err)
			}
			c.Filled = append(c.Filled, a.To...)
		}
	}
	if len(c.Filled) > 0 {
		rep.keep(c)
	}
	for i := range rep.Changes {
		if err := rep.Changes[i].write(now); err != nil {
			return nil, errors.Join(err, rep.Restore())
		}
	}
	if skipped {
		return rep, rep.saveState(rep.offered)
	}
	return rep, nil
}

func (m *Model) fill(text string, a Ask, value string) (string, error) {
	want, err := m.filled(a, value)
	if err != nil {
		return "", err
	}
	if text, err = fillEmpty(text, a, value); err != nil {
		return "", err
	}
	for {
		doc, err := parseDoc(text)
		if err != nil {
			return "", err
		}
		add := missing(want, doc.Content[0], nil, "")
		if len(add) == 0 {
			for i, p := range a.paths() {
				if found := find(doc.Content[0], p); len(found) != 1 || empty(found[0].value()) {
					return "", i18n.E("localconf.ask_fill", a.To[i])
				}
			}
			return text, nil
		}
		next, err := activate(text, add[0])
		if err != nil {
			return "", err
		}
		add[0].parent.Content = append(add[0].parent.Content, add[0].node.Content...)
		whole, err := encode(doc)
		if err != nil {
			return "", err
		}
		if !sameData(next, whole) {
			next = whole
		}
		text = next
	}
}

func (m *Model) filled(a Ask, value string) (*yaml.Node, error) {
	text, err := encode(&m.Config)
	if err != nil {
		return nil, err
	}
	doc, err := parseDoc(text)
	if err != nil {
		return nil, err
	}
	root, paths := doc.Content[0], a.paths()
	for _, p := range paths {
		for _, f := range find(root, p) {
			f.value().SetString(value)
		}
	}
	out := emptyMap()
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, v := root.Content[i], root.Content[i+1]
		uses := func(it *yaml.Node) bool {
			return slices.ContainsFunc(paths, func(p []segment) bool {
				return p[0].key == key.Value && (it == nil || identityNode(it, p[0].item) != nil)
			})
		}
		if !uses(nil) {
			continue
		}
		if v.Kind == yaml.SequenceNode {
			v.Content = slices.DeleteFunc(v.Content, func(it *yaml.Node) bool { return !uses(it) })
		}
		out.Content = append(out.Content, key, v)
	}
	dropNull(out)
	return out, nil
}

func dropNull(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for i := len(n.Content) - 2; i >= 0; i -= 2 {
			if isNull(n.Content[i+1]) {
				n.Content = slices.Delete(n.Content, i, i+2)
			}
		}
	}
	for _, c := range n.Content {
		dropNull(c)
	}
}

func fillEmpty(text string, a Ask, value string) (string, error) {
	for _, p := range a.paths() {
		doc, err := parseDoc(text)
		if err != nil {
			return "", err
		}
		for _, f := range find(doc.Content[0], p) {
			if !empty(f.value()) || f.seq != nil {
				continue
			}
			key := f.parent.Content[f.index]
			f.value().SetString(value)
			whole, err := encode(doc)
			if err != nil {
				return "", err
			}
			scalarText, err := encode(str(value))
			if err != nil {
				return "", err
			}
			lines := strings.Split(text, "\n")
			if i := key.Line - 1; i >= 0 && i < len(lines) && strings.HasSuffix(strings.TrimRight(lines[i], " "), key.Value+":") {
				lines[i] = strings.TrimRight(lines[i], " ") + " " + strings.TrimSpace(scalarText)
			}
			if text = strings.Join(lines, "\n"); !sameData(text, whole) {
				text = whole
			}
		}
	}
	return text, nil
}

func activate(text string, a addition) (string, error) {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	indent := max(a.parent.Column-1, 0)
	block, err := render(a.node, indent, true)
	if err != nil {
		return "", err
	}
	head := 0
	for head < len(block) && strings.HasPrefix(strings.TrimSpace(block[head]), "#") {
		head++
	}
	pad := strings.Repeat(" ", indent)
	if at, n := proposal(lines, pad, strings.TrimPrefix(block[head], pad), a.node); n > 0 {
		if at > 0 && strings.HasPrefix(lines[at-1], pad+"#") {
			block = block[head:]
		}
		return strings.Join(slices.Replace(lines, at, at+n, block...), "\n") + "\n", nil
	}
	at := len(lines)
	if len(a.trail) > 0 {
		at = containerEnd(lines, a.parent)
	} else {
		block = append([]string{""}, block...)
	}
	return strings.TrimLeft(strings.Join(insertBlock(lines, at, block), "\n"), "\n") + "\n", nil
}

func proposal(lines []string, pad, first string, node *yaml.Node) (at, n int) {
	for i, l := range lines {
		if strings.TrimRight(l, " ") != pad+"# "+first {
			continue
		}
		end := i + 1
		for end < len(lines) && (strings.HasPrefix(lines[end], pad+"#  ") || strings.HasPrefix(lines[end], pad+"# - ") && !strings.HasPrefix(first, "-")) {
			end++
		}
		var plain []string
		for _, b := range lines[i:end] {
			plain = append(plain, strings.TrimPrefix(b, pad+"# "))
		}
		var doc yaml.Node
		if yaml.Unmarshal([]byte(strings.Join(plain, "\n")), &doc) == nil && len(doc.Content) == 1 && within(doc.Content[0], node) {
			return i, end - i
		}
	}
	return 0, 0
}

func within(have, model *yaml.Node) bool {
	if isNull(have) {
		return true
	}
	if have.Kind != model.Kind {
		return false
	}
	switch have.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(have.Content); i += 2 {
			if isNull(have.Content[i+1]) {
				continue
			}
			j := mapIndex(model, have.Content[i].Value)
			if j < 0 || !within(have.Content[i+1], model.Content[j+1]) {
				return false
			}
		}
		return true
	case yaml.SequenceNode:
		return !slices.ContainsFunc(have.Content, func(h *yaml.Node) bool {
			return !slices.ContainsFunc(model.Content, func(m *yaml.Node) bool {
				id := identityNode(h, "")
				return (id == nil || identityNode(m, id.Value) != nil) && within(h, m)
			})
		})
	}
	return have.Value == model.Value
}
