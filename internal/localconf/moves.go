package localconf

import (
	"bytes"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/agardenat/infrai/internal/i18n"
)

var identityKeys = []string{"name", "alias"}

type segment struct {
	key  string
	item string
}

var segmentRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*)(?:\[([^\[\]]+)\])?(?:\.|$)`)

func parsePath(s string) ([]segment, bool) {
	var out []segment
	rest := s
	for rest != "" {
		m := segmentRe.FindStringSubmatch(rest)
		if m == nil {
			return nil, false
		}
		out = append(out, segment{key: m[1], item: m[2]})
		rest = rest[len(m[0]):]
	}
	return out, len(out) > 0 && !strings.HasSuffix(s, ".")
}

func (mv Move) file() string {
	if mv.File == "" {
		return mainFile
	}
	return filepath.FromSlash(mv.File)
}

func (mv Move) validate() error {
	from, ok := parsePath(mv.From)
	if !ok {
		return i18n.E("localconf.move_path", mv.From)
	}
	if ok, err := filepath.Match(mv.file(), mainFile); err != nil || !ok && filepath.Dir(mv.file()) != "clients" {
		return i18n.E("localconf.move_file", mv.File)
	}
	star := func(s segment) bool { return s.item == "*" }
	if star(from[len(from)-1]) {
		return i18n.E("localconf.move_star", mv.From, mv.To)
	}
	if mv.To == "" {
		return nil
	}
	to, ok := parsePath(mv.To)
	if !ok {
		return i18n.E("localconf.move_path", mv.To)
	}
	if len(to) >= len(from) && slices.Equal(from, to[:len(from)]) {
		return i18n.E("localconf.move_self", mv.From, mv.To)
	}
	if (slices.ContainsFunc(from, star) || slices.ContainsFunc(to, star)) && !renameOnly(from, to) {
		return i18n.E("localconf.move_star", mv.From, mv.To)
	}
	return nil
}

func renameOnly(from, to []segment) bool {
	n := len(from) - 1
	if len(to) != len(from) || !slices.Equal(from[:n], to[:n]) {
		return false
	}
	a, b := from[n], to[n]
	return a.item == "" && b.item == "" || a.key == b.key && a.item != "" && b.item != ""
}

type match struct {
	parent *yaml.Node
	index  int
	seq    *yaml.Node
	item   int
}

func (m match) value() *yaml.Node {
	if m.seq != nil {
		return m.seq.Content[m.item]
	}
	return m.parent.Content[m.index+1]
}

func find(n *yaml.Node, path []segment) []match {
	if n.Kind != yaml.MappingNode || len(path) == 0 {
		return nil
	}
	s := path[0]
	i := mapIndex(n, s.key)
	if i < 0 {
		return nil
	}
	var here []match
	if s.item == "" {
		here = []match{{parent: n, index: i}}
	} else if seq := n.Content[i+1]; seq.Kind == yaml.SequenceNode {
		for j, it := range seq.Content {
			if s.item == "*" || identityNode(it, s.item) != nil {
				here = append(here, match{parent: n, index: i, seq: seq, item: j})
			}
		}
	}
	if len(path) == 1 {
		return here
	}
	var out []match
	for _, m := range here {
		out = append(out, find(m.value(), path[1:])...)
	}
	return out
}

func applyMove(text string, mv Move) (string, bool, error) {
	from, _ := parsePath(mv.From)
	to, _ := parsePath(mv.To)
	rename := len(to) > 0 && renameOnly(from, to)
	changed := false
	for {
		doc, err := parseDoc(text)
		if err != nil {
			return "", false, err
		}
		root := doc.Content[0]
		found := find(root, from)
		if len(found) == 0 {
			return text, changed, nil
		}
		changed = true
		m := found[0]
		if rename {
			next := to[len(to)-1]
			target, name, taken := m.parent.Content[m.index], next.key, mapIndex(m.parent, next.key) >= 0
			if m.seq != nil {
				target, name = identityNode(m.value(), from[len(from)-1].item), next.item
				taken = slices.ContainsFunc(m.seq.Content, func(n *yaml.Node) bool { return identityNode(n, name) != nil })
			}
			if !taken {
				if out, ok := replaceScalar(text, target, name); ok {
					text = out
					continue
				}
				target.Value = name
				if text, err = encode(doc); err != nil {
					return "", false, err
				}
				continue
			}
		}
		value := m.value()
		m.remove()
		if len(to) > 0 && !rename {
			place(root, to, value)
		}
		prune(root, from)
		if text, err = encode(doc); err != nil {
			return "", false, err
		}
	}
}

func (m match) remove() {
	if m.seq != nil {
		m.seq.Content = slices.Delete(m.seq.Content, m.item, m.item+1)
		return
	}
	m.parent.Content = slices.Delete(m.parent.Content, m.index, m.index+2)
}

func prune(root *yaml.Node, from []segment) {
	for d := len(from); d >= 1; d-- {
		p := slices.Clone(from[:d])
		p[d-1].item = ""
		for _, m := range find(root, p) {
			if v := m.value(); (v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode) && len(v.Content) == 0 {
				m.remove()
			}
		}
	}
}

func place(n *yaml.Node, path []segment, value *yaml.Node) {
	s := path[0]
	i := mapIndex(n, s.key)
	if i < 0 {
		kind, tag := yaml.MappingNode, "!!map"
		if s.item != "" {
			kind, tag = yaml.SequenceNode, "!!seq"
		} else if len(path) == 1 {
			n.Content = append(n.Content, str(s.key), value)
			return
		}
		n.Content = append(n.Content, str(s.key), &yaml.Node{Kind: kind, Tag: tag})
		i = len(n.Content) - 2
	}
	child := n.Content[i+1]
	if s.item == "" {
		if len(path) > 1 && child.Kind == yaml.MappingNode {
			place(child, path[1:], value)
		}
		return
	}
	if child.Kind != yaml.SequenceNode {
		return
	}
	j := slices.IndexFunc(child.Content, func(it *yaml.Node) bool { return identityNode(it, s.item) != nil })
	if len(path) == 1 {
		if j < 0 {
			if id := identityNode(value, ""); id != nil {
				id.Value = s.item
			}
			child.Content = append(child.Content, value)
		}
		return
	}
	if j < 0 {
		child.Content = append(child.Content, named(s))
		j = len(child.Content) - 1
	}
	place(child.Content[j], path[1:], value)
}

func named(s segment) *yaml.Node {
	key := "name"
	if s.key == "servers" {
		key = "alias"
	}
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str(key), str(s.item)}}
}

func replaceScalar(text string, n *yaml.Node, value string) (string, bool) {
	if n == nil || n.Style != 0 || n.Value == "" {
		return "", false
	}
	lines := strings.Split(text, "\n")
	if n.Line < 1 || n.Line > len(lines) {
		return "", false
	}
	runes := []rune(lines[n.Line-1])
	at := n.Column - 1
	if at < 0 || at > len(runes) || !strings.HasPrefix(string(runes[at:]), n.Value) {
		return "", false
	}
	lines[n.Line-1] = string(runes[:at]) + value + strings.TrimPrefix(string(runes[at:]), n.Value)
	return strings.Join(lines, "\n"), true
}

func parseDoc(text string) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || isNull(doc.Content[0]) {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, i18n.E("localconf.not_mapping")
	}
	return &doc, nil
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func encode(n *yaml.Node) (string, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return b.String(), nil
}

func str(v string) *yaml.Node {
	n := &yaml.Node{}
	n.SetString(v)
	return n
}

func mapIndex(n *yaml.Node, key string) int {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func identityNode(n *yaml.Node, id string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for _, k := range identityKeys {
		if i := mapIndex(n, k); i >= 0 && n.Content[i+1].Kind == yaml.ScalarNode && (id == "" || n.Content[i+1].Value == id) {
			return n.Content[i+1]
		}
	}
	return nil
}

func scalar(n *yaml.Node, key string) string {
	if i := mapIndex(n, key); i >= 0 && n.Content[i+1].Kind == yaml.ScalarNode {
		return n.Content[i+1].Value
	}
	return ""
}
