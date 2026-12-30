package loaderr

import (
	"bytes"
	"slices"

	"go.yaml.in/yaml/v3"
)

// Document is a parsed YAML or JSON document that answers any number of FindField calls. It is safe for concurrent use.
type Document struct {
	// json holds the values walked as JSON: all of them for a JSON document, those before the error for text that only looks like one, and none for YAML.
	json *docNode
	// yaml is the root value of a document that is not JSON, or nil when it does not parse.
	yaml  *yaml.Node
	lines int
}

// docNode is a value of a JSON document with the position FindField gives it.
type docNode struct {
	line, column int
	children     map[segment]*docNode
}

// Parse parses data, a YAML or JSON document, for FindField. Text that parses as neither gives a Document that finds what FindField finds in it.
func Parse(data []byte) *Document {
	d := &Document{lines: lineCount(data)}
	if t := bytes.TrimLeft(data, " \t\r\n\ufeff"); len(t) > 0 && (t[0] == '{' || t[0] == '[') {
		whole := walkJSON(data, func(path []segment, line, column int) bool {
			if len(path) == 0 {
				d.json = &docNode{line: line, column: column}
				return true
			}
			n := d.json
			for _, s := range path[:len(path)-1] {
				n = n.children[s]
			}
			last := path[len(path)-1]
			// A repeated key keeps its first position, and its values join the first one's.
			if n.children[last] == nil {
				if n.children == nil {
					n.children = map[segment]*docNode{}
				}
				n.children[last] = &docNode{line: line, column: column}
			}
			return true
		})
		if whole {
			return d
		}
	}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) == nil && doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		d.yaml = doc.Content[0]
	}
	return d
}

// FindField returns what the function FindField returns for the document's text and field.
func (d *Document) FindField(field string) (line, column int) {
	segs, ok := parsePath(field)
	if !ok {
		return 0, 0
	}
	best := -1
	for n, depth := d.json, 0; n != nil; depth++ {
		best, line, column = depth, n.line, n.column
		if depth == len(segs) {
			break
		}
		n = n.children[segs[depth]]
	}
	if d.yaml != nil && best < len(segs) {
		findYAML(d.yaml, d.yaml.Line, d.yaml.Column, segs, nil, func(depth, l, c int) {
			if depth > best {
				best, line, column = depth, l, c
			}
		})
	}
	// YAML places an empty document's implicit value after a final line break, on a line the text does not have.
	if line > d.lines {
		line, column = d.lines, 1
	}
	return line, column
}

// findYAML calls visit with the depth and position of n and of the values below it on the way to segs, in document order, and reports whether it reached the end of segs. Above holds the nodes n lies in: an alias may point at a node that holds it, whose children are not walked again.
func findYAML(n *yaml.Node, line, column int, segs []segment, above []*yaml.Node, visit func(depth, line, column int)) bool {
	depth := len(above)
	visit(depth, line, column)
	if depth == len(segs) {
		return true
	}
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if slices.Contains(above, n) {
		return false
	}
	above = append(above, n)
	switch s := segs[depth]; {
	case n.Kind == yaml.SequenceNode && s.isIndex && s.index >= 0 && s.index < len(n.Content):
		v := n.Content[s.index]
		return findYAML(v, v.Line, v.Column, segs, above, visit)
	case n.Kind == yaml.MappingNode && !s.isIndex:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Value == s.key && findYAML(n.Content[i+1], k.Line, k.Column, segs, above, visit) {
				return true
			}
		}
	}
	return false
}
