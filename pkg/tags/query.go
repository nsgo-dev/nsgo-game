package tags

import (
	"bytes"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// MaxQueryDepth is the maximum nesting depth allowed for a tag query.
const MaxQueryDepth = 16

const (
	fixQuery      = "write the tag query as a YAML mapping with all, any and/or none lists of tag names or nested queries"
	fixQueryTerm  = "write either a valid dotted tag name or a nested {all, any, none} query mapping"
	maxAliases    = 64
	maxQueryNodes = 4096
)

// QueryTerm is one element of a QueryDoc's All, Any or None list: either a tag name
// string or a nested QueryDoc.
type QueryTerm struct {
	// Tag is a dotted gameplay tag name when Query is nil.
	Tag string
	// Query is a nested tag query when Tag is empty.
	Query *QueryDoc
}

// TagTerm returns a QueryTerm matching the named tag.
func TagTerm(name string) QueryTerm {
	return QueryTerm{Tag: name}
}

// NestedTerm returns a QueryTerm matching the nested query q.
func NestedTerm(q QueryDoc) QueryTerm {
	return QueryTerm{Query: &q}
}

// QueryDoc is the authored YAML representation of a gameplay tag query:
//
//	all:
//	  - status.debuff
//	  - any: [ability.fire, ability.ice]
//	none:
//	  - status.immune.stun
//
// Each element of all, any and none is either a dotted tag name string or a nested
// QueryDoc mapping. Compile a QueryDoc against a Registry with Registry.CompileQuery
// to obtain an allocation-free Query.
type QueryDoc struct {
	// All are tags or nested queries that must all match.
	All []QueryTerm `yaml:"all,omitempty"`
	// Any are tags or nested queries of which at least one must match; empty imposes no condition.
	Any []QueryTerm `yaml:"any,omitempty"`
	// None are tags or nested queries that must none of them match.
	None []QueryTerm `yaml:"none,omitempty"`
}

// ParseQueryDoc decodes a strict YAML tag query document and validates its structure,
// nesting depth and tag name syntax. Unknown fields, duplicate keys, non-string/non-mapping
// terms and trailing YAML documents are refused with a *loaderr.Error.
func ParseQueryDoc(data []byte) (*QueryDoc, error) {
	q, err := parseQueryDoc(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixQuery)
	}
	return q, nil
}

func parseQueryDoc(data []byte) (*QueryDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixQuery, "tags: empty tag query")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("tags: decode query: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the tag query; remove the trailing --- document", "tags: unexpected trailing YAML document in query")
		}
		return nil, fmt.Errorf("tags: decode query: %w", err)
	}
	docNode := &root
	if docNode.Kind == yaml.DocumentNode && len(docNode.Content) == 1 {
		docNode = docNode.Content[0]
	}
	budget := maxQueryNodes
	q, err := decodeQueryNode(docNode, "", 1, &budget)
	if err != nil {
		return nil, err
	}
	if err := q.Validate(); err != nil {
		return nil, err
	}
	return q, nil
}

// UnmarshalYAML decodes a QueryDoc strictly from a YAML mapping node, refusing unknown
// or duplicate keys, non-sequence lists and excessive nesting depth.
func (q *QueryDoc) UnmarshalYAML(value *yaml.Node) error {
	budget := maxQueryNodes
	parsed, err := decodeQueryNode(value, "", 1, &budget)
	if err != nil {
		return err
	}
	*q = *parsed
	return nil
}

// MarshalYAML encodes q deterministically in fixed key order (all, any, none).
func (q QueryDoc) MarshalYAML() (any, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	return encodeQueryNode(&q), nil
}

func derefAlias(n *yaml.Node) (*yaml.Node, error) {
	for range maxAliases {
		if n == nil || n.Kind != yaml.AliasNode {
			return n, nil
		}
		n = n.Alias
	}
	return nil, loaderr.Errorf("", fixQuery, "tags: query YAML alias cycle or nesting limit exceeded")
}

func decodeQueryNode(n *yaml.Node, fieldPath string, depth int, budget *int) (*QueryDoc, error) {
	var err error
	n, err = derefAlias(n)
	if err != nil {
		return nil, err
	}
	if *budget <= 0 {
		line, col := 0, 0
		if n != nil {
			line, col = n.Line, n.Column
		}
		return nil, &loaderr.Error{
			Line:    line,
			Column:  col,
			Field:   fieldPath,
			Problem: fmt.Sprintf("tags: query exceeds %d terms", maxQueryNodes),
			Fix:     "simplify the tag query or remove recursive YAML aliases",
		}
	}
	*budget--
	if depth > MaxQueryDepth {
		line, col := 0, 0
		if n != nil {
			line, col = n.Line, n.Column
		}
		return nil, &loaderr.Error{
			Line:    line,
			Column:  col,
			Field:   fieldPath,
			Problem: fmt.Sprintf("tags: query nesting depth exceeds %d", MaxQueryDepth),
			Fix:     fmt.Sprintf("flatten the tag query to at most %d levels deep", MaxQueryDepth),
		}
	}
	if n == nil || n.Kind != yaml.MappingNode {
		line, col := 0, 0
		if n != nil {
			line, col = n.Line, n.Column
		}
		return nil, &loaderr.Error{
			Line:    line,
			Column:  col,
			Field:   fieldPath,
			Problem: "tags: tag query must be a YAML mapping",
			Fix:     fixQuery,
		}
	}
	var q QueryDoc
	seen := make(map[string]bool, 3)
	for i := 0; i+1 < len(n.Content); i += 2 {
		kNode, vNode := n.Content[i], n.Content[i+1]
		kNode, err = derefAlias(kNode)
		if err != nil {
			return nil, err
		}
		if kNode == nil || kNode.Kind != yaml.ScalarNode || kNode.ShortTag() != "!!str" {
			line, col := 0, 0
			if kNode != nil {
				line, col = kNode.Line, kNode.Column
			}
			return nil, &loaderr.Error{
				Line:    line,
				Column:  col,
				Field:   fieldPath,
				Problem: "tags: query key must be a string (all, any or none)",
				Fix:     fixQuery,
			}
		}
		key := kNode.Value
		keyPath := loaderr.Join(fieldPath, key)
		if seen[key] {
			return nil, &loaderr.Error{
				Line:    kNode.Line,
				Column:  kNode.Column,
				Field:   keyPath,
				Problem: fmt.Sprintf("tags: duplicate query key %q", key),
				Fix:     "list each of all, any and none at most once per query",
			}
		}
		seen[key] = true
		switch key {
		case "all":
			terms, err := decodeQueryTermList(vNode, keyPath, depth, budget)
			if err != nil {
				return nil, err
			}
			q.All = terms
		case "any":
			terms, err := decodeQueryTermList(vNode, keyPath, depth, budget)
			if err != nil {
				return nil, err
			}
			q.Any = terms
		case "none":
			terms, err := decodeQueryTermList(vNode, keyPath, depth, budget)
			if err != nil {
				return nil, err
			}
			q.None = terms
		default:
			return nil, &loaderr.Error{
				Line:    kNode.Line,
				Column:  kNode.Column,
				Field:   keyPath,
				Problem: fmt.Sprintf("tags: unknown query field %q", key),
				Fix:     "use only all, any and none in a tag query",
			}
		}
	}
	return &q, nil
}

func decodeQueryTermList(n *yaml.Node, fieldPath string, depth int, budget *int) ([]QueryTerm, error) {
	var err error
	n, err = derefAlias(n)
	if err != nil {
		return nil, err
	}
	if n == nil || n.Kind != yaml.SequenceNode {
		line, col := 0, 0
		if n != nil {
			line, col = n.Line, n.Column
		}
		return nil, &loaderr.Error{
			Line:    line,
			Column:  col,
			Field:   fieldPath,
			Problem: fmt.Sprintf("tags: %s must be a YAML sequence", fieldPath),
			Fix:     fixQueryTerm,
		}
	}
	if len(n.Content) == 0 {
		return nil, nil
	}
	out := make([]QueryTerm, 0, len(n.Content))
	for i, item := range n.Content {
		itemPath := loaderr.Join(fieldPath, i)
		item, err = derefAlias(item)
		if err != nil {
			return nil, err
		}
		if item == nil {
			return nil, &loaderr.Error{
				Field:   itemPath,
				Problem: "tags: query term must be a tag name string or a nested query mapping",
				Fix:     fixQueryTerm,
			}
		}
		switch item.Kind {
		case yaml.ScalarNode:
			if *budget <= 0 {
				return nil, &loaderr.Error{
					Line:    item.Line,
					Column:  item.Column,
					Field:   itemPath,
					Problem: fmt.Sprintf("tags: query exceeds %d terms", maxQueryNodes),
					Fix:     "simplify the tag query or remove recursive YAML aliases",
				}
			}
			*budget--
			if item.ShortTag() != "!!str" {
				return nil, &loaderr.Error{
					Line:    item.Line,
					Column:  item.Column,
					Field:   itemPath,
					Problem: fmt.Sprintf("tags: expected tag string or nested query, got %s", item.ShortTag()),
					Fix:     fixQueryTerm,
				}
			}
			if !ValidName(item.Value) {
				return nil, &loaderr.Error{
					Line:    item.Line,
					Column:  item.Column,
					Field:   itemPath,
					Problem: fmt.Sprintf("tags: invalid tag name %q", item.Value),
					Fix:     fixName,
				}
			}
			out = append(out, QueryTerm{Tag: item.Value})
		case yaml.MappingNode:
			sub, err := decodeQueryNode(item, itemPath, depth+1, budget)
			if err != nil {
				return nil, err
			}
			out = append(out, QueryTerm{Query: sub})
		default:
			return nil, &loaderr.Error{
				Line:    item.Line,
				Column:  item.Column,
				Field:   itemPath,
				Problem: "tags: query term must be a tag name string or a nested query mapping",
				Fix:     fixQueryTerm,
			}
		}
	}
	return out, nil
}

// Validate checks q's structure, nesting depth and tag name syntax.
func (q *QueryDoc) Validate() error {
	if q == nil {
		return loaderr.Errorf("", fixQuery, "tags: nil query")
	}
	return q.validateAt("", 1)
}

func (q *QueryDoc) validateAt(fieldPath string, depth int) error {
	if depth > MaxQueryDepth {
		return loaderr.Errorf(fieldPath, fmt.Sprintf("flatten the tag query to at most %d levels deep", MaxQueryDepth), "tags: query nesting depth exceeds %d", MaxQueryDepth)
	}
	checkList := func(key string, terms []QueryTerm) error {
		listPath := loaderr.Join(fieldPath, key)
		for i, term := range terms {
			itemPath := loaderr.Join(listPath, i)
			switch {
			case term.Tag != "" && term.Query != nil:
				return loaderr.Errorf(itemPath, fixQueryTerm, "tags: query term sets both Tag and Query")
			case term.Query != nil:
				if err := term.Query.validateAt(itemPath, depth+1); err != nil {
					return err
				}
			case term.Tag != "":
				if !ValidName(term.Tag) {
					return loaderr.Errorf(itemPath, fixName, "tags: invalid tag name %q", term.Tag)
				}
			default:
				return loaderr.Errorf(itemPath, fixQueryTerm, "tags: empty query term")
			}
		}
		return nil
	}
	if err := checkList("all", q.All); err != nil {
		return err
	}
	if err := checkList("any", q.Any); err != nil {
		return err
	}
	return checkList("none", q.None)
}

// WalkTags visits every tag name referenced in q (including inside nested queries)
// in deterministic order, passing each tag's loaderr field path (such as "all[1].any[0]").
func (q *QueryDoc) WalkTags(fn func(fieldPath, tag string)) {
	if q == nil || fn == nil {
		return
	}
	q.walkAt("", 1, fn)
}

func (q *QueryDoc) walkAt(fieldPath string, depth int, fn func(fieldPath, tag string)) {
	if depth > MaxQueryDepth {
		return
	}
	walkList := func(key string, terms []QueryTerm) {
		listPath := loaderr.Join(fieldPath, key)
		for i, term := range terms {
			itemPath := loaderr.Join(listPath, i)
			if term.Query != nil {
				term.Query.walkAt(itemPath, depth+1, fn)
			} else if term.Tag != "" {
				fn(itemPath, term.Tag)
			}
		}
	}
	walkList("all", q.All)
	walkList("any", q.Any)
	walkList("none", q.None)
}

// EncodeQueryDoc validates q and writes it as canonical two-space YAML that ParseQueryDoc
// reads back unchanged.
func EncodeQueryDoc(q *QueryDoc) ([]byte, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	node := encodeQueryNode(q)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(node); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("tags: encode query: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("tags: encode query: %w", err)
	}
	return buf.Bytes(), nil
}

func encodeQueryNode(q *QueryDoc) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	addList := func(key string, terms []QueryTerm) {
		if len(terms) == 0 {
			return
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, term := range terms {
			if term.Query != nil {
				seq.Content = append(seq.Content, encodeQueryNode(term.Query))
			} else {
				seq.Content = append(seq.Content, &yaml.Node{
					Kind:  yaml.ScalarNode,
					Tag:   "!!str",
					Value: term.Tag,
				})
			}
		}
		m.Content = append(m.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			seq,
		)
	}
	addList("all", q.All)
	addList("any", q.Any)
	addList("none", q.None)
	return m
}

// Query is a compiled, nestable gameplay tag query holding interned Tag IDs.
//
// Build a Query in Go with Tag values from a Registry or compile YAML with
// Registry.ParseQuery or Registry.CompileQuery. Match evaluates the query against a
// Container with parent matching and zero heap allocations.
type Query struct {
	// All are tags the container must all match (using Container.Has).
	All []Tag
	// Any are tags of which the container must match at least one (together with AnyNested);
	// when both Any and AnyNested are empty, no condition is imposed.
	Any []Tag
	// None are tags the container must match none of.
	None []Tag
	// AllNested are nested queries that must all match.
	AllNested []Query
	// AnyNested are nested queries of which at least one (or one tag in Any) must match.
	AnyNested []Query
	// NoneNested are nested queries that must none of them match.
	NoneNested []Query
}

// Match reports whether c satisfies q (every entry in All and AllNested matches,
// at least one entry in Any or AnyNested matches when either is non-empty, and
// no entry in None or NoneNested matches). Match performs zero heap allocations.
func (q Query) Match(c *Container) bool {
	return q.match(c)
}

func (q *Query) match(c *Container) bool {
	for _, t := range q.All {
		if !c.Has(t) {
			return false
		}
	}
	for i := range q.AllNested {
		if !q.AllNested[i].match(c) {
			return false
		}
	}
	if len(q.Any) > 0 || len(q.AnyNested) > 0 {
		ok := false
		for _, t := range q.Any {
			if c.Has(t) {
				ok = true
				break
			}
		}
		if !ok {
			for i := range q.AnyNested {
				if q.AnyNested[i].match(c) {
					ok = true
					break
				}
			}
		}
		if !ok {
			return false
		}
	}
	for _, t := range q.None {
		if c.Has(t) {
			return false
		}
	}
	for i := range q.NoneNested {
		if q.NoneNested[i].match(c) {
			return false
		}
	}
	return true
}

// CompileQuery resolves every tag in doc against r (accepting both declared tags and
// implied parent prefixes) and returns a compiled Query. Any undeclared tag is refused
// with a *loaderr.Error naming its field path and a nearest-name suggestion when one exists.
func (r *Registry) CompileQuery(doc *QueryDoc) (Query, error) {
	if r == nil {
		return Query{}, loaderr.Errorf("", fixRegistry, "tags: nil registry")
	}
	if err := doc.Validate(); err != nil {
		return Query{}, err
	}
	return r.compileQueryAt(doc, "")
}

func (r *Registry) compileQueryAt(doc *QueryDoc, fieldPath string) (Query, error) {
	var q Query
	resolveList := func(key string, terms []QueryTerm) ([]Tag, []Query, error) {
		var tagList []Tag
		var nestedList []Query
		listPath := loaderr.Join(fieldPath, key)
		for i, term := range terms {
			itemPath := loaderr.Join(listPath, i)
			if term.Query != nil {
				sub, err := r.compileQueryAt(term.Query, itemPath)
				if err != nil {
					return nil, nil, err
				}
				nestedList = append(nestedList, sub)
				continue
			}
			tag, ok := r.Lookup(term.Tag)
			if !ok {
				fix := fmt.Sprintf("declare %q in the tag registry", term.Tag)
				if sug, hasSug := r.Nearest(term.Tag); hasSug {
					fix = fmt.Sprintf("did you mean %q? replace it or declare %q in the tag registry", sug, term.Tag)
				}
				return nil, nil, loaderr.Errorf(itemPath, fix, "tags: undeclared tag %q", term.Tag)
			}
			tagList = append(tagList, tag)
		}
		return tagList, nestedList, nil
	}

	var err error
	if q.All, q.AllNested, err = resolveList("all", doc.All); err != nil {
		return Query{}, err
	}
	if q.Any, q.AnyNested, err = resolveList("any", doc.Any); err != nil {
		return Query{}, err
	}
	if q.None, q.NoneNested, err = resolveList("none", doc.None); err != nil {
		return Query{}, err
	}
	return q, nil
}

// ParseQuery parses YAML as a strict QueryDoc and compiles it against r, returning
// a *loaderr.Error with the offending line, column, field path and suggestion on error.
func (r *Registry) ParseQuery(data []byte) (Query, error) {
	doc, err := ParseQueryDoc(data)
	if err != nil {
		return Query{}, err
	}
	q, err := r.CompileQuery(doc)
	if err != nil {
		return Query{}, loaderr.Locate(err, "", data, fixQuery)
	}
	return q, nil
}
