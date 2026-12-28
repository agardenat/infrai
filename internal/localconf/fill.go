package localconf

import (
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type addition struct {
	path   string
	trail  []segment
	parent *yaml.Node
	node   *yaml.Node
}

func missing(model, have *yaml.Node, trail []segment, path string) []addition {
	var out []addition
	for i := 0; i+1 < len(model.Content); i += 2 {
		key, want := model.Content[i], model.Content[i+1]
		at := path + key.Value
		j := mapIndex(have, key.Value)
		if j < 0 {
			out = append(out, addition{path: at, trail: trail, parent: have, node: &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{key, want}}})
			continue
		}
		got := have.Content[j+1]
		step := append(slices.Clone(trail), segment{key: key.Value})
		switch {
		case want.Kind == yaml.MappingNode && got.Kind == yaml.MappingNode:
			out = append(out, missing(want, got, step, at+".")...)
		case want.Kind == yaml.SequenceNode && got.Kind == yaml.SequenceNode:
			for _, item := range want.Content {
				node := identityNode(item, "")
				if node == nil {
					continue
				}
				id := node.Value
				here := at + "[" + id + "]"
				k := slices.IndexFunc(got.Content, func(n *yaml.Node) bool { return identityNode(n, id) != nil })
				if k < 0 {
					out = append(out, addition{path: here, trail: step, parent: got, node: &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{item}}})
					continue
				}
				if got.Content[k].Tag == "!remove" {
					continue
				}
				in := slices.Clone(step)
				in[len(in)-1].item = id
				out = append(out, missing(item, got.Content[k], in, here+".")...)
			}
		}
	}
	return out
}

func wrap(trail []segment, node *yaml.Node) *yaml.Node {
	for i := len(trail) - 1; i >= 0; i-- {
		s := trail[i]
		if s.item != "" {
			item := named(s)
			item.Content = append(item.Content, node.Content...)
			node = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{item}}
		}
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str(s.key), node}}
	}
	return node
}

func render(n *yaml.Node, indent int, active bool) ([]string, error) {
	text, err := encode(n)
	if err != nil {
		return nil, err
	}
	pad := strings.Repeat(" ", indent)
	var out []string
	started := false
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		switch trimmed := strings.TrimLeft(l, " "); {
		case active && l == "":
			out = append(out, "")
		case active:
			out = append(out, pad+l)
		case trimmed == "":
			out = append(out, pad+"#")
		case !started && strings.HasPrefix(trimmed, "#"):
			out = append(out, pad+trimmed)
		default:
			started = true
			out = append(out, pad+"# "+l)
		}
	}
	return out, nil
}

func containerEnd(lines []string, n *yaml.Node) int {
	indent, seq := n.Column-1, n.Kind == yaml.SequenceNode
	end := n.Line
	for i := n.Line; i < len(lines); i++ {
		t := strings.TrimLeft(lines[i], " ")
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if at := len(lines[i]) - len(t); at < indent || seq && at == indent && !strings.HasPrefix(t, "-") {
			break
		}
		end = i + 1
	}
	return end
}

func insertBlock(lines []string, at int, block []string) []string {
	return slices.Insert(slices.Clone(lines), at, block...)
}

func contains(lines, block []string) bool {
	for i := 0; i+len(block) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(block)], block) {
			return true
		}
	}
	return false
}

func sameData(a, b string) bool {
	var x, y any
	if yaml.Unmarshal([]byte(a), &x) != nil || yaml.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func addCommented(text string, add []addition) (string, []string, error) {
	var done []string
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	type spot struct {
		addition
		at int
	}
	var spots []spot
	for _, a := range add {
		at := len(lines)
		if len(a.trail) > 0 {
			at = containerEnd(lines, a.parent)
		}
		spots = append(spots, spot{a, at})
	}
	slices.Reverse(spots)
	slices.SortStableFunc(spots, func(a, b spot) int { return b.at - a.at })
	var loose []addition
	for _, s := range spots {
		block, err := render(s.node, max(s.parent.Column-1, 0), false)
		if err != nil {
			return "", nil, err
		}
		if len(s.trail) == 0 && len(lines) > 0 {
			block = append([]string{""}, block...)
		}
		if contains(lines, block) {
			continue
		}
		next := insertBlock(lines, s.at, block)
		if s.parent.Style&yaml.FlowStyle != 0 || !sameData(text, strings.Join(next, "\n")) {
			loose = append(loose, s.addition)
			continue
		}
		lines = next
		done = append(done, s.path)
	}
	for _, a := range slices.Backward(loose) {
		block, err := render(wrap(a.trail, a.node), 0, false)
		if err != nil {
			return "", nil, err
		}
		if contains(lines, block) {
			continue
		}
		lines = append(append(lines, ""), block...)
		done = append(done, a.path)
	}
	if len(done) == 0 {
		return text, nil, nil
	}
	slices.Reverse(done)
	return strings.TrimLeft(strings.Join(lines, "\n"), "\n") + "\n", done, nil
}

func complete(n *yaml.Node) bool {
	return !isNull(n) && !slices.ContainsFunc(n.Content, func(c *yaml.Node) bool { return !complete(c) })
}

func newFile(header string, model *yaml.Node) (string, []string, error) {
	lines := []string{"# " + header}
	var empty []string
	for i := 0; i+1 < len(model.Content); i += 2 {
		pair := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: model.Content[i : i+2]}
		active := complete(model.Content[i+1])
		if !active {
			empty = append(empty, model.Content[i].Value)
		}
		block, err := render(pair, 0, active)
		if err != nil {
			return "", nil, err
		}
		lines = append(append(lines, ""), block...)
	}
	return strings.Join(lines, "\n") + "\n", empty, nil
}

func emptyMap() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
}
