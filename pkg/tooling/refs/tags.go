package refs

import (
	"cmp"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

// TagRef is one occurrence of a gameplay tag in a project file: either a tag definition
// in a tag registry or a tag reference in a gameplay YAML format (inventory catalog, card
// board, cue set, stats file or tag query).
type TagRef struct {
	// File is the slash-separated path of the file that holds the tag.
	File string
	// Line and Column are where the tag is written in File (both 1-based).
	Line, Column int
	// Field says what the occurrence is (FieldTagDef, FieldItemTag, FieldCardSlotAccept,
	// FieldCueTag, FieldEffectGrantTag, FieldEffectImmuneTag or FieldTagQuery).
	Field string
	// Tag is the gameplay tag string (for example "status.debuff.stun").
	Tag string

	span span
}

// TagUsages returns every occurrence of tag (exact match or descendant under tag) in the
// scanned project across tag registries and gameplay YAML files, in file and line order.
func (p *Project) TagUsages(tag string) []TagRef {
	var out []TagRef
	for _, r := range p.Tags {
		if tags.MatchesName(r.Tag, tag) {
			out = append(out, r)
		}
	}
	return out
}

func (p *Project) scanTags(yamls []string) {
	// Collect tag registry paths explicitly referenced by game.yaml tags.file.
	explicitRegistries := make(map[string]bool)
	for _, r := range p.Refs {
		if r.Field == project.FieldTagsFile && r.Target != "" {
			explicitRegistries[path.Clean(r.Target)] = true
		}
	}

	for _, name := range yamls {
		base := strings.ToLower(path.Base(name))
		if base == project.FileName || base == project.NSGoFileName || base == IndexFileName {
			continue
		}
		// Skip files already parsed as scenes, prefabs, materials, screens, etc.,
		// but still inspect KindDataTable files because inventory catalogs with icon
		// paths and cue files with sound/particle paths are classified as data tables.
		if f, known := p.files[name]; known && f.Kind != KindDataTable {
			continue
		}
		data, err := fs.ReadFile(p.fsys, name)
		if err != nil {
			continue
		}
		var root yaml.Node
		if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
			continue
		}
		doc := root.Content[0]
		if doc.Kind != yaml.MappingNode || len(doc.Content) == 0 {
			continue
		}

		keys := yamlMappingKeys(doc)
		starts := lineStarts(data)
		before := len(p.Tags)

		isRegName := base == "tags.yaml" || base == "tags.yml" ||
			strings.HasSuffix(base, ".tags.yaml") || strings.HasSuffix(base, ".tags.yml") ||
			explicitRegistries[path.Clean(name)]

		switch {
		case isRegName && keys["version"] && keys["tags"] && yamlKeysSubset(keys, "version", "tags"):
			for _, entry := range items(field(doc, "tags")) {
				p.recordTagRef(name, data, starts, field(entry, "name"), FieldTagDef)
			}

		case keys["version"] && keys["items"] && yamlKeysSubset(keys, "version", "renamed", "retired", "items"):
			for _, item := range items(field(doc, "items")) {
				for _, tn := range items(field(item, "tags")) {
					p.recordTagRef(name, data, starts, tn, FieldItemTag)
				}
			}

		case keys["version"] && keys["card_size"] && yamlKeysSubset(keys, "version", "card_size", "slots"):
			for _, slot := range items(field(doc, "slots")) {
				for _, tn := range items(field(slot, "accepts")) {
					p.recordTagRef(name, data, starts, tn, FieldCardSlotAccept)
				}
			}

		case keys["version"] && keys["cues"] && yamlKeysSubset(keys, "version", "cues"):
			for _, cue := range items(field(doc, "cues")) {
				p.recordTagRef(name, data, starts, field(cue, "tag"), FieldCueTag)
			}

		case keys["version"] && keys["stats"] && yamlKeysSubset(keys, "version", "stats", "effects"):
			for _, eff := range items(field(doc, "effects")) {
				p.recordTagRef(name, data, starts, field(eff, "cue"), FieldEffectCue)
				for _, tn := range items(field(eff, "tags")) {
					p.recordTagRef(name, data, starts, tn, FieldEffectTag)
				}
				for _, tn := range items(field(eff, "grantTags")) {
					p.recordTagRef(name, data, starts, tn, FieldEffectGrantTag)
				}
				if qn := derefQueryAlias(field(eff, "require")); qn != nil {
					budget := maxQueryScanNodes
					p.scanQueryNodeTags(name, data, starts, qn, 1, &budget)
				}
				if qn := derefQueryAlias(field(eff, "ongoing")); qn != nil {
					budget := maxQueryScanNodes
					p.scanQueryNodeTags(name, data, starts, qn, 1, &budget)
				}
				if imm := derefQueryAlias(field(eff, "immuneTo")); imm != nil {
					switch imm.Kind {
					case yaml.SequenceNode:
						for _, tn := range items(imm) {
							p.recordTagRef(name, data, starts, tn, FieldEffectImmuneTag)
						}
					case yaml.MappingNode:
						budget := maxQueryScanNodes
						p.scanQueryNodeTags(name, data, starts, imm, 1, &budget)
					}
				}
			}

		case keys["version"] && keys["abilities"] && yamlKeysSubset(keys, "version", "abilities"):
			for _, ab := range items(field(doc, "abilities")) {
				for _, tn := range items(field(ab, "tags")) {
					p.recordTagRef(name, data, starts, tn, FieldAbilityTag)
				}
				for _, tn := range items(field(ab, "cues")) {
					p.recordTagRef(name, data, starts, tn, FieldAbilityCue)
				}
				for _, qKey := range []string{"requires", "blockedBy", "cancels"} {
					if qn := derefQueryAlias(field(ab, qKey)); qn != nil {
						budget := maxQueryScanNodes
						p.scanQueryNodeTags(name, data, starts, qn, 1, &budget)
					}
				}
			}

		case yamlKeysSubset(keys, "all", "any", "none"):
			budget := maxQueryScanNodes
			p.scanQueryNodeTags(name, data, starts, doc, 1, &budget)
		}

		if len(p.Tags) > before {
			if p.tagFileData == nil {
				p.tagFileData = make(map[string][]byte)
			}
			p.tagFileData[name] = data
		}
	}
}

const (
	maxQueryScanAliases = 64
	maxQueryScanNodes   = 4096
)

func derefQueryAlias(n *yaml.Node) *yaml.Node {
	for range maxQueryScanAliases {
		if n == nil || n.Kind != yaml.AliasNode {
			return n
		}
		n = n.Alias
	}
	return nil
}

func (p *Project) scanQueryNodeTags(file string, data []byte, starts []int, n *yaml.Node, depth int, budget *int) {
	if n == nil || depth > tags.MaxQueryDepth || *budget <= 0 {
		return
	}
	*budget--
	n = derefQueryAlias(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return
	}
	for _, key := range []string{"all", "any", "none"} {
		list := derefQueryAlias(field(n, key))
		for _, item := range items(list) {
			if *budget <= 0 {
				return
			}
			item = derefQueryAlias(item)
			if item == nil {
				continue
			}
			switch item.Kind {
			case yaml.ScalarNode:
				*budget--
				p.recordTagRef(file, data, starts, item, FieldTagQuery)
			case yaml.MappingNode:
				p.scanQueryNodeTags(file, data, starts, item, depth+1, budget)
			}
		}
	}
}

func (p *Project) recordTagRef(file string, data []byte, starts []int, n *yaml.Node, what string) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
		return
	}
	r := TagRef{File: file, Line: n.Line, Column: n.Column, Field: what, Tag: n.Value}
	if s, err := yamlSpan(data, starts, n); err == nil {
		r.span = s
	} else {
		r.span = span{start: -1}
	}
	p.Tags = append(p.Tags, r)
}

func yamlMappingKeys(m *yaml.Node) map[string]bool {
	out := make(map[string]bool, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Kind == yaml.ScalarNode {
			out[m.Content[i].Value] = true
		}
	}
	return out
}

func yamlKeysSubset(keys map[string]bool, allowed ...string) bool {
	for k := range keys {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

// PlanRenameTag plans renaming a gameplay tag (and any descendant tags under it when from
// is a parent prefix) across every tag registry and gameplay YAML file in fsys.
// It rewrites each occurrence in place, preserving comments and formatting, and refuses
// invalid tag names, no-op renames, unknown tags, or a target tag that would collide
// with an existing declaration in the same registry file.
func PlanRenameTag(fsys fs.FS, from, to string) (*Plan, error) {
	if !tags.ValidName(from) {
		return nil, fmt.Errorf("refs: tag %q is not a valid dotted gameplay tag", from)
	}
	if !tags.ValidName(to) {
		return nil, fmt.Errorf("refs: tag %q is not a valid dotted gameplay tag", to)
	}
	if from == to {
		return nil, fmt.Errorf("refs: tag is already %q", to)
	}
	p, err := Scan(fsys)
	if err != nil {
		return nil, err
	}
	if len(p.Problems) > 0 {
		return nil, fmt.Errorf("refs: fix these first:\n%s", problemList(p.Problems))
	}
	usages := p.TagUsages(from)
	if len(usages) == 0 {
		return nil, fmt.Errorf("refs: no tag %q found in tag registries or gameplay YAML files", from)
	}

	// Validate every resulting tag name and build the set of target tag names produced per
	// project root, checking collisions against declarations in the same project that are
	// not themselves being renamed.
	renamedByRoot := make(map[string]map[string]bool)
	for _, u := range usages {
		newTag := to + u.Tag[len(from):]
		if !tags.ValidName(newTag) {
			return nil, fmt.Errorf("refs: %s:%d: renaming %q to %q produces invalid tag %q", u.File, u.Line, u.Tag, to, newTag)
		}
		if u.Field != FieldTagDef {
			continue
		}
		root := p.Root(u.File)
		if renamedByRoot[root] == nil {
			renamedByRoot[root] = make(map[string]bool)
		}
		renamedByRoot[root][newTag] = true
	}
	for _, existing := range p.Tags {
		if existing.Field != FieldTagDef || tags.MatchesName(existing.Tag, from) {
			continue
		}
		if renamedByRoot[p.Root(existing.File)][existing.Tag] {
			return nil, fmt.Errorf("refs: %s:%d: tag %q already exists", existing.File, existing.Line, existing.Tag)
		}
	}

	edits := make(map[string][]edit)
	plan := &Plan{}
	seen := make(map[refKey]bool)
	for _, u := range usages {
		if u.span.start < 0 {
			return nil, fmt.Errorf("refs: %s:%d: %s %q is not written as a plain or quoted scalar on one line, so it cannot be rewritten in place", u.File, u.Line, u.Field, u.Tag)
		}
		rk := refKey{u.File, u.span.start}
		if seen[rk] {
			continue
		}
		seen[rk] = true
		newTag := to + u.Tag[len(from):]
		edits[u.File] = append(edits[u.File], edit{u.span.start, u.span.end, formatValue(u.span.syntax, newTag)})
		plan.UpdatedTags = append(plan.UpdatedTags, u)
	}
	for _, name := range sortedKeys(edits) {
		data := p.tagFileData[name]
		plan.Writes = append(plan.Writes, Write{Path: name, Data: applyEdits(data, edits[name])})
	}
	slices.SortFunc(plan.Writes, func(a, b Write) int { return cmp.Compare(a.Path, b.Path) })
	slices.SortFunc(plan.UpdatedTags, func(a, b TagRef) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
	return plan, nil
}
