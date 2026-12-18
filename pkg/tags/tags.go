// Package tags is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package tags holds gameplay tags: dotted hierarchical names such as status.debuff.stun
// that abilities, AI, items, cards and UI share as one vocabulary.
//
// A Registry declares the tags a game uses in a versioned YAML file (typically tags.yaml)
// read with Parse and written with Encode; parent prefixes of declared tags are implied
// automatically. Each tag resolves once at load into a small interned Tag ID. A Container
// holds an entity's active tags in a sorted set with per-tag reference counts, and a Query
// evaluates nestable all/any/none rules with parent matching and zero heap allocations.
package tags

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/tagmatch"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Version is the version of the tag registry file schema this package reads and writes.
const Version = 1

// FileName is the default tag registry file name at a project root.
const FileName = "tags.yaml"

const (
	// MaxTags is the maximum number of declared tags a Registry may hold.
	MaxTags = 65535
	// MaxNameLength is the maximum byte length of a gameplay tag name.
	MaxNameLength = tagmatch.MaxNameLength
	// MaxDepth is the maximum number of dot-separated segments in a gameplay tag name.
	MaxDepth = tagmatch.MaxDepth
)

const (
	fixRegistry = "write the tag registry as version: 1 YAML with a tags list of names"
	fixVersion  = "set version: 1"
	fixName     = "write each tag once as dot-separated segments that start with a letter, such as status.debuff.stun"
)

// ValidName reports whether name is a valid dotted gameplay tag: 1 to MaxDepth
// dot-separated segments (at most MaxNameLength bytes total), each starting with
// an ASCII letter followed by ASCII letters, digits, '_' or '-'.
func ValidName(name string) bool {
	return tagmatch.ValidName(name)
}

// MatchesName reports whether held matches query under gameplay-tag hierarchy:
// held equals query, or held is a descendant of query (starts with query
// followed by '.'). Both held and query must be non-empty.
func MatchesName(held, query string) bool {
	return tagmatch.Matches(held, query)
}

// ParentName returns the immediate parent of name (everything before the last '.'),
// or "" when name has no '.'.
func ParentName(name string) string {
	return tagmatch.Parent(name)
}

// Definition declares one tag of a registry.
type Definition struct {
	// Name is the tag: dot-separated segments, each a letter followed by letters, digits, '_' or '-'. Each segment names a child of the tag before it.
	Name string `yaml:"name"`
	// Description, optional, says what the tag means.
	Description string `yaml:"description,omitempty"`
}

// tagNode stores metadata for one interned Tag in a compiled Registry.
// Index 0 is unused so Tag ID 0 represents the zero/invalid Tag.
type tagNode struct {
	name        string
	description string
	parentID    uint32
	endID       uint32
	declared    bool
}

// Tag is a small interned gameplay tag ID resolved from a Registry at load time.
//
// Two Tag values from the same Registry are equal if and only if they name the
// same tag. A zero Tag is invalid (Valid reports false). Parent/descendant checks
// compare two integer bounds in O(1) time with zero allocations.
type Tag struct {
	reg *Registry
	id  uint32
	end uint32
}

// Valid reports whether t is a resolved tag belonging to a Registry.
func (t Tag) Valid() bool {
	return t.reg != nil && t.id != 0 && int(t.id) < len(t.reg.nodes)
}

// ID returns t's compact 1-based interned ID within its Registry, or 0 for an invalid Tag.
func (t Tag) ID() uint32 {
	if !t.Valid() {
		return 0
	}
	return t.id
}

// Name returns t's dotted tag name, or "" for an invalid Tag.
func (t Tag) Name() string {
	if !t.Valid() {
		return ""
	}
	return t.reg.nodes[t.id].name
}

// String returns t's dotted tag name, or "" for an invalid Tag.
func (t Tag) String() string {
	return t.Name()
}

// Description returns the declared description of t, or "" for an implied parent or invalid Tag.
func (t Tag) Description() string {
	if !t.Valid() {
		return ""
	}
	return t.reg.nodes[t.id].description
}

// Parent returns t's immediate parent Tag, or the zero Tag when t is a top-level segment or invalid.
func (t Tag) Parent() Tag {
	if !t.Valid() {
		return Tag{}
	}
	pid := t.reg.nodes[t.id].parentID
	if pid == 0 {
		return Tag{}
	}
	return Tag{reg: t.reg, id: pid, end: t.reg.nodes[pid].endID}
}

// Matches reports whether t equals parent or is a descendant of parent in the same Registry.
// For example, status.debuff.stun matches status.debuff and status, while status.debuff
// does not match status.debuff.stun.
func (t Tag) Matches(parent Tag) bool {
	return t.id != 0 && parent.id != 0 && t.reg != nil && t.reg == parent.reg && parent.id <= t.id && t.id <= parent.end
}

// Registry is the root of a versioned YAML tag registry file: the tags a game declares
// and their implied parent prefixes, indexed into compact interned Tag IDs.
//
// Build a Registry with Parse or NewRegistry. A compiled Registry is immutable and safe
// for concurrent reads.
type Registry struct {
	// Version is the schema version; it must equal Version.
	Version int `yaml:"version"`
	// Tags are the declared tags, each name once. Encode writes them sorted by name.
	Tags []Definition `yaml:"tags"`

	nodes  []tagNode
	byName map[string]Tag
}

// NewRegistry validates defs and returns a compiled version 1 Registry holding copies
// of defs in sorted name order, with all implied parent prefixes interned.
func NewRegistry(defs ...Definition) (*Registry, error) {
	r := &Registry{
		Version: Version,
		Tags:    append([]Definition(nil), defs...),
	}
	sort.Slice(r.Tags, func(i, j int) bool { return r.Tags[i].Name < r.Tags[j].Name })
	if err := validate(r); err != nil {
		return nil, err
	}
	r.compile()
	return r, nil
}

// Parse decodes a YAML tag registry, validates it, and compiles its interned tag index
// (including implied parent prefixes). Unknown fields, trailing YAML documents, a missing
// or unsupported version, and invalid or duplicate tag names are refused with a
// *loaderr.Error that names the line and a fix.
func Parse(data []byte) (*Registry, error) {
	r, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixRegistry)
	}
	return r, nil
}

func parse(data []byte) (*Registry, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixRegistry, "tags: empty tag registry")
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	var r Registry
	if err := d.Decode(&r); err != nil {
		return nil, fmt.Errorf("tags: decode: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the tag registry; remove the trailing --- document", "tags: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("tags: decode: %w", err)
	}
	if err := validate(&r); err != nil {
		return nil, err
	}
	r.compile()
	return &r, nil
}

// validate checks r's version, limits, and that each tag name is valid and given once.
func validate(r *Registry) error {
	if r == nil {
		return loaderr.Errorf("", fixRegistry, "tags: nil registry")
	}
	if r.Version != Version {
		return loaderr.Errorf("version", fixVersion, "tags: unsupported version %d (want %d)", r.Version, Version)
	}
	if len(r.Tags) > MaxTags {
		return loaderr.Errorf("tags", fmt.Sprintf("reduce tags to at most %d entries", MaxTags), "tags: %d tags, more than %d", len(r.Tags), MaxTags)
	}
	seen := make(map[string]bool, len(r.Tags))
	for i, t := range r.Tags {
		if !ValidName(t.Name) || seen[t.Name] {
			return loaderr.Errorf(loaderr.Path("tags", i, "name"), fixName, "tags: invalid or duplicate %q", t.Name)
		}
		seen[t.Name] = true
	}
	return nil
}

// trieNode builds the dotted segment hierarchy so DFS pre-order numbering assigns
// each tag a contiguous interval [id, endID] covering all its descendants.
type trieNode struct {
	name        string
	description string
	declared    bool
	children    map[string]*trieNode
}

// compile builds the DFS pre-order tree index for r.Tags and all implied parent prefixes.
func (r *Registry) compile() {
	root := &trieNode{}
	for _, def := range r.Tags {
		cur := root
		name := def.Name
		pos := 0
		for {
			dot := strings.IndexByte(name[pos:], '.')
			var seg, full string
			if dot < 0 {
				seg = name[pos:]
				full = name
			} else {
				seg = name[pos : pos+dot]
				full = name[:pos+dot]
			}
			if cur.children == nil {
				cur.children = make(map[string]*trieNode)
			}
			next := cur.children[seg]
			if next == nil {
				next = &trieNode{name: full}
				cur.children[seg] = next
			}
			cur = next
			if dot < 0 {
				cur.declared = true
				cur.description = def.Description
				break
			}
			pos += dot + 1
		}
	}

	r.nodes = []tagNode{{}} // index 0 reserved for invalid/zero Tag
	r.byName = make(map[string]Tag, len(r.Tags)*2)

	var dfs func(n *trieNode, parentID uint32)
	dfs = func(n *trieNode, parentID uint32) {
		var keys []string
		if len(n.children) > 0 {
			keys = make([]string, 0, len(n.children))
			for k := range n.children {
				keys = append(keys, k)
			}
			slices.Sort(keys)
		}
		for _, k := range keys {
			ch := n.children[k]
			id := uint32(len(r.nodes))
			r.nodes = append(r.nodes, tagNode{
				name:        ch.name,
				description: ch.description,
				parentID:    parentID,
				declared:    ch.declared,
			})
			dfs(ch, id)
			endID := uint32(len(r.nodes) - 1)
			r.nodes[id].endID = endID
			r.byName[ch.name] = Tag{reg: r, id: id, end: endID}
		}
	}
	dfs(root, 0)
}

// Encode validates r as Parse does and writes it as canonical YAML, two-space indented
// with the declared tags sorted by name, which Parse reads back unchanged. Implied
// parent prefixes are not written unless they were explicitly declared.
func Encode(r *Registry) ([]byte, error) {
	if err := validate(r); err != nil {
		return nil, err
	}
	type registryDoc struct {
		Version int          `yaml:"version"`
		Tags    []Definition `yaml:"tags"`
	}
	doc := registryDoc{
		Version: r.Version,
		Tags:    append([]Definition(nil), r.Tags...),
	}
	if doc.Tags == nil {
		doc.Tags = []Definition{}
	}
	sort.Slice(doc.Tags, func(i, j int) bool { return doc.Tags[i].Name < doc.Tags[j].Name })
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("tags: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("tags: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Lookup resolves name to its interned Tag in r. It matches both explicitly declared
// tags and implied parent prefixes (for example, "status.debuff" when "status.debuff.stun"
// is declared). A nil or uncompiled registry resolves nothing.
func (r *Registry) Lookup(name string) (Tag, bool) {
	if r == nil || len(r.byName) == 0 {
		return Tag{}, false
	}
	t, ok := r.byName[name]
	return t, ok
}

// MustLookup resolves name in r and panics if it is not registered.
func (r *Registry) MustLookup(name string) Tag {
	t, ok := r.Lookup(name)
	if !ok {
		panic(fmt.Sprintf("tags: unknown tag %q", name))
	}
	return t
}

// Has reports whether r knows name: either explicitly declared in r.Tags or an implied
// parent prefix of a declared tag. A nil registry knows none.
func (r *Registry) Has(name string) bool {
	if r == nil {
		return false
	}
	if len(r.byName) > 0 {
		_, ok := r.byName[name]
		return ok
	}
	if name == "" {
		return false
	}
	for _, t := range r.Tags {
		if MatchesName(t.Name, name) {
			return true
		}
	}
	return false
}

// HasDeclared reports whether r explicitly declares name in r.Tags (not merely as an
// implied parent prefix). A nil registry declares none.
func (r *Registry) HasDeclared(name string) bool {
	if r == nil {
		return false
	}
	if len(r.byName) > 0 {
		t, ok := r.byName[name]
		return ok && r.nodes[t.id].declared
	}
	for _, t := range r.Tags {
		if t.Name == name {
			return true
		}
	}
	return false
}

// TagByID returns the Tag with the given interned ID, or (Tag{}, false) if out of range.
func (r *Registry) TagByID(id uint32) (Tag, bool) {
	if r == nil || id == 0 || int(id) >= len(r.nodes) {
		return Tag{}, false
	}
	return Tag{reg: r, id: id, end: r.nodes[id].endID}, true
}

// All returns all interned tags in r (declared tags and implied parents) in deterministic
// DFS pre-order.
func (r *Registry) All() []Tag {
	if r == nil || len(r.nodes) <= 1 {
		return nil
	}
	out := make([]Tag, 0, len(r.nodes)-1)
	for id := uint32(1); int(id) < len(r.nodes); id++ {
		out = append(out, Tag{reg: r, id: id, end: r.nodes[id].endID})
	}
	return out
}

// Nearest suggests the closest registered tag name (declared or implied parent) to name,
// returning ("", false) when r is empty or no tag is close enough to be a plausible typo.
func (r *Registry) Nearest(name string) (string, bool) {
	if r == nil || name == "" {
		return "", false
	}
	var candidates []tagNode
	if len(r.nodes) > 1 {
		candidates = r.nodes[1:]
	} else {
		candidates = make([]tagNode, 0, len(r.Tags))
		for _, def := range r.Tags {
			candidates = append(candidates, tagNode{name: def.Name, declared: true})
		}
	}
	if len(candidates) == 0 {
		return "", false
	}

	queryLower := strings.ToLower(name)
	maxDist := max(2, len(queryLower)/3)

	bestName := ""
	bestScore := -1
	bestDeclared := false

	consider := func(cand tagNode, dist int, penalty int) {
		if dist > maxDist {
			return
		}
		score := dist*4 + penalty
		if bestScore < 0 || score < bestScore ||
			(score == bestScore && cand.declared && !bestDeclared) ||
			(score == bestScore && cand.declared == bestDeclared && cand.name < bestName) {
			bestScore = score
			bestName = cand.name
			bestDeclared = cand.declared
		}
	}

	hasDot := strings.IndexByte(queryLower, '.') >= 0
	for _, cand := range candidates {
		candLower := strings.ToLower(cand.name)
		if candLower == queryLower {
			return cand.name, true
		}
		d := levenshtein(queryLower, candLower)
		if d < len(queryLower) || len(queryLower) <= 2 {
			consider(cand, d, 0)
		}
		if !hasDot {
			if dot := strings.LastIndexByte(candLower, '.'); dot >= 0 {
				seg := candLower[dot+1:]
				sd := levenshtein(queryLower, seg)
				if sd < len(queryLower) || len(queryLower) <= 2 {
					consider(cand, sd, 1)
				}
			}
		}
	}
	if bestName == "" {
		return "", false
	}
	return bestName, true
}

func levenshtein(a, b string) int {
	if a == b {
		return 0
	}
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	prev := make([]int, len(a)+1)
	curr := make([]int, len(a)+1)
	for i := range prev {
		prev[i] = i
	}
	for j := 1; j <= len(b); j++ {
		curr[0] = j
		bj := b[j-1]
		for i := 1; i <= len(a); i++ {
			cost := 1
			if a[i-1] == bj {
				cost = 0
			}
			del := prev[i] + 1
			ins := curr[i-1] + 1
			sub := prev[i-1] + cost
			curr[i] = min(del, min(ins, sub))
		}
		prev, curr = curr, prev
	}
	return prev[len(a)]
}
