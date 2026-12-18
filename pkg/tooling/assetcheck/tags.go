package assetcheck

import (
	"io/fs"
	"path"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/cards"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

// projectTags holds the compiled gameplay tag registry discovered under one project root.
type projectTags struct {
	files    []string
	declared map[string]string // tag name -> file that declared it
	defs     []tags.Definition
	registry *tags.Registry
}

func (pt *projectTags) sourceFile() string {
	if pt == nil || len(pt.files) == 0 {
		return tags.FileName
	}
	if len(pt.files) == 1 {
		return pt.files[0]
	}
	sorted := slices.Clone(pt.files)
	slices.Sort(sorted)
	return sorted[0]
}

// checkTags parses and validates tag registries (from game.yaml tags.file and tags.yaml /
// *.tags.yaml files) and then checks every gameplay YAML file under each root that has a
// registry, reporting undeclared tags with their loaderr field path, file/line, and
// nearest-name suggestion.
func (c *checker) checkTags(tagsFiles, gameYAMLs, otherYAMLs, scenes []string) {
	isRegistryFile := make(map[string]bool, len(tagsFiles))
	var regFiles []string

	// First discover tag registries explicitly referenced by game.yaml tags.file.
	for _, gp := range gameYAMLs {
		data, err := fs.ReadFile(c.fsys, gp)
		if err != nil {
			continue
		}
		pf, err := project.Parse(data)
		if err != nil || pf.Tags == nil || pf.Tags.File == "" {
			continue
		}
		root := path.Dir(gp)
		target := path.Clean(path.Join(root, pf.Tags.File))
		if !isRegistryFile[target] {
			isRegistryFile[target] = true
			if _, statErr := fs.Stat(c.fsys, target); statErr == nil {
				regFiles = append(regFiles, target)
			}
		}
		// Missing tags.file is already reported by checkRefs() via project.FieldTagsFile.
	}

	for _, p := range tagsFiles {
		clean := path.Clean(p)
		if !isRegistryFile[clean] {
			isRegistryFile[clean] = true
			regFiles = append(regFiles, clean)
		}
	}

	for _, p := range regFiles {
		c.loadTagRegistryFile(p)
	}

	// Build a merged compiled *tags.Registry per project root.
	for _, pt := range c.tagsByRoot {
		reg, err := tags.NewRegistry(pt.defs...)
		if err != nil {
			c.problem(pt.sourceFile(), 0, "%v", err)
			continue
		}
		pt.registry = reg
	}

	if len(c.tagsByRoot) == 0 {
		return
	}

	for _, p := range otherYAMLs {
		if isRegistryFile[path.Clean(p)] {
			continue
		}
		root := c.projectRoot(path.Dir(p))
		pt := c.tagsByRoot[root]
		if pt == nil || pt.registry == nil {
			continue
		}
		c.checkYAMLFileTags(p, pt)
	}

	for _, p := range scenes {
		root := c.projectRoot(path.Dir(p))
		pt := c.tagsByRoot[root]
		if pt == nil || pt.registry == nil {
			continue
		}
		c.checkSceneSmartObjectTags(p, pt)
	}
}

func (c *checker) checkSceneSmartObjectTags(p string, pt *projectTags) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		return
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		return
	}
	checkTag := func(fieldPath, tagName string) {
		if pt.registry.Has(tagName) {
			return
		}
		line, col := loaderr.FindField(data, fieldPath)
		if sug, ok := pt.registry.Nearest(tagName); ok {
			c.problemAt(p, line, col, "%s: undeclared tag %q (not declared in %s); did you mean %q?", fieldPath, tagName, pt.sourceFile(), sug)
		} else {
			c.problemAt(p, line, col, "%s: undeclared tag %q (not declared in %s)", fieldPath, tagName, pt.sourceFile())
		}
	}
	var walk func(objs []sceneformat.ObjectDoc, basePath string)
	walk = func(objs []sceneformat.ObjectDoc, basePath string) {
		for oi := range objs {
			obj := &objs[oi]
			objPath := loaderr.Join(basePath, oi)
			if dbg, ok, err := sceneformat.ExtractSmartObject(obj, nil); err == nil && ok {
				compPath := loaderr.Join(objPath, "components", sceneformat.SmartObjectComponentName)
				for ti, tag := range dbg.Tags {
					checkTag(loaderr.Join(compPath, "tags", ti), tag)
				}
				for si, sl := range dbg.Slots {
					for ti, tag := range sl.Tags {
						checkTag(loaderr.Join(compPath, "slots", si, "tags", ti), tag)
					}
				}
			}
			if len(obj.Children) > 0 {
				walk(obj.Children, loaderr.Join(objPath, "children"))
			}
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, loaderr.Path("layers", li, "objects"))
	}
}

func (c *checker) loadTagRegistryFile(p string) {
	c.report.Tags++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	reg, err := tags.Parse(data)
	if err != nil {
		if le, ok := loaderr.As(err); ok {
			msg := le.Problem
			if le.Field != "" {
				msg = le.Field + ": " + msg
			}
			c.problemAt(p, le.Line, le.Column, "%s", msg)
			return
		}
		c.yamlError(p, data, err)
		return
	}

	root := c.projectRoot(path.Dir(p))
	pt := c.tagsByRoot[root]
	if pt == nil {
		pt = &projectTags{declared: make(map[string]string, len(reg.Tags))}
		c.tagsByRoot[root] = pt
	}
	pt.files = append(pt.files, p)
	for i, def := range reg.Tags {
		if prev, dup := pt.declared[def.Name]; dup {
			line, col := loaderr.FindField(data, loaderr.Path("tags", i, "name"))
			c.problemAt(p, line, col, "tags[%d].name: tag %q already declared in %s", i, def.Name, prev)
			continue
		}
		pt.declared[def.Name] = p
		pt.defs = append(pt.defs, def)
	}
}

func (c *checker) checkYAMLFileTags(p string, pt *projectTags) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		return
	}
	keys := yamlTopKeys(data)
	if len(keys) == 0 {
		return
	}

	checkTag := func(fieldPath, tagName string) {
		if pt.registry.Has(tagName) {
			return
		}
		line, col := loaderr.FindField(data, fieldPath)
		if sug, ok := pt.registry.Nearest(tagName); ok {
			c.problemAt(p, line, col, "%s: undeclared tag %q (not declared in %s); did you mean %q?", fieldPath, tagName, pt.sourceFile(), sug)
		} else {
			c.problemAt(p, line, col, "%s: undeclared tag %q (not declared in %s)", fieldPath, tagName, pt.sourceFile())
		}
	}

	switch {
	case keys["version"] && keys["items"] && keysSubsetOf(keys, "version", "renamed", "retired", "items"):
		cat, err := inventory.Parse(data)
		if err != nil {
			return
		}
		for i, item := range cat.Items() {
			for j, tag := range item.Tags {
				checkTag(loaderr.Path("items", i, "tags", j), tag)
			}
		}

	case keys["version"] && keys["card_size"] && keysSubsetOf(keys, "version", "card_size", "slots"):
		doc, err := cards.ParseBoardDoc(data)
		if err != nil {
			return
		}
		for i, slot := range doc.Slots {
			for j, tag := range slot.Accepts {
				checkTag(loaderr.Path("slots", i, "accepts", j), tag)
			}
		}

	case keys["version"] && keys["cues"] && keysSubsetOf(keys, "version", "cues"):
		set, err := cues.Parse(data)
		if err != nil {
			return
		}
		for i, cue := range set.Cues {
			checkTag(loaderr.Path("cues", i, "tag"), cue.Tag)
		}

	case keys["version"] && keys["stats"] && keysSubsetOf(keys, "version", "stats", "effects"):
		sf, err := stats.Parse(data)
		if err != nil {
			return
		}
		for i, eff := range sf.Effects {
			ePath := loaderr.Path("effects", i)
			if eff.Cue != "" {
				checkTag(loaderr.Join(ePath, "cue"), eff.Cue)
			}
			for j, tag := range eff.Tags {
				checkTag(loaderr.Join(ePath, "tags", j), tag)
			}
			for j, tag := range eff.GrantTags {
				checkTag(loaderr.Join(ePath, "grantTags", j), tag)
			}
			if eff.Require != nil {
				eff.Require.WalkTags(func(sub, tag string) {
					checkTag(loaderr.Join(ePath, "require", sub), tag)
				})
			}
			if eff.Ongoing != nil {
				eff.Ongoing.WalkTags(func(sub, tag string) {
					checkTag(loaderr.Join(ePath, "ongoing", sub), tag)
				})
			}
			if eff.ImmuneTo != nil {
				if sf.Version == stats.MinVersion {
					for j, term := range eff.ImmuneTo.Any {
						checkTag(loaderr.Join(ePath, "immuneTo", j), term.Tag)
					}
				} else {
					eff.ImmuneTo.WalkTags(func(sub, tag string) {
						checkTag(loaderr.Join(ePath, "immuneTo", sub), tag)
					})
				}
			}
		}

	case keys["version"] && keys["abilities"] && keysSubsetOf(keys, "version", "abilities"):
		as, err := ability.Parse(data)
		if err != nil {
			return
		}
		for i, ab := range as.Abilities {
			aPath := loaderr.Path("abilities", i)
			for j, tag := range ab.Tags {
				checkTag(loaderr.Join(aPath, "tags", j), tag)
			}
			for j, tag := range ab.Cues {
				checkTag(loaderr.Join(aPath, "cues", j), tag)
			}
			if ab.Requires != nil {
				ab.Requires.WalkTags(func(sub, tag string) {
					checkTag(loaderr.Join(aPath, "requires", sub), tag)
				})
			}
			if ab.BlockedBy != nil {
				ab.BlockedBy.WalkTags(func(sub, tag string) {
					checkTag(loaderr.Join(aPath, "blockedBy", sub), tag)
				})
			}
			if ab.Cancels != nil {
				ab.Cancels.WalkTags(func(sub, tag string) {
					checkTag(loaderr.Join(aPath, "cancels", sub), tag)
				})
			}
		}

	case keysSubsetOf(keys, "all", "any", "none"):
		qdoc, err := tags.ParseQueryDoc(data)
		if err != nil {
			return
		}
		qdoc.WalkTags(checkTag)
	}
}

func yamlTopKeys(data []byte) map[string]bool {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode || len(root.Content) == 0 {
		return nil
	}
	out := make(map[string]bool, len(root.Content)/2)
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Kind == yaml.ScalarNode {
			out[root.Content[i].Value] = true
		}
	}
	return out
}

func keysSubsetOf(keys map[string]bool, allowed ...string) bool {
	for k := range keys {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}
