package assetcheck

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"go.yaml.in/yaml/v3"
)

type soundProjectAudio struct {
	loaded bool
	has    bool
	groups map[string]struct{}
}

func (c *checker) projectAudio(root string) *soundProjectAudio {
	if c.audioByRoot == nil {
		c.audioByRoot = make(map[string]*soundProjectAudio)
	}
	if info, ok := c.audioByRoot[root]; ok {
		return info
	}
	info := &soundProjectAudio{loaded: true, groups: map[string]struct{}{}}
	c.audioByRoot[root] = info
	p := project.FileName
	if root != "." {
		p = path.Join(root, project.FileName)
	}
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		return info
	}
	f, err := project.Parse(data)
	if err != nil {
		// game.yaml parse errors are already reported by checkRefs.
		return info
	}
	info.has = true
	if f.Audio != nil {
		for _, g := range f.Audio.Concurrency {
			info.groups[g.Name] = struct{}{}
		}
	}
	return info
}

// checkSoundFile checks *.sound.yaml / *.sound.yml files: concurrency group references against
// game.yaml audio.concurrency, and full resource.Sound schema and variant audio paths when the
// file uses the versioned resource format (kind: sound).
func (c *checker) checkSoundFile(p string) {
	c.report.Sounds++
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		c.problem(p, 0, "sound: decode: %v", err)
		return
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return
	}
	var concNode, typeNode, variantsNode *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Kind != yaml.ScalarNode {
			continue
		}
		switch root.Content[i].Value {
		case "concurrency":
			concNode = root.Content[i+1]
		case "type":
			typeNode = root.Content[i+1]
		case "variants":
			variantsNode = root.Content[i+1]
		}
	}
	if concNode != nil && concNode.Kind == yaml.ScalarNode && concNode.Value != "" {
		proj := c.projectAudio(c.projectRoot(path.Dir(p)))
		if proj.has {
			if _, ok := proj.groups[concNode.Value]; !ok {
				c.problemAt(p, concNode.Line, concNode.Column, "sound concurrency group %q is not declared in %s audio.concurrency", concNode.Value, project.FileName)
			}
		}
	}
	if typeNode != nil && typeNode.Kind == yaml.ScalarNode && typeNode.Value == string(resource.KindSound) && variantsNode != nil {
		c.loadSoundResourceData(p, data, &doc)
	}
}

func isSoundYAMLPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".sound.yaml") || strings.HasSuffix(lower, ".sound.yml")
}

func (c *checker) loadSoundResource(p string) *resource.Sound {
	if doc, ok := c.soundDocs[p]; ok {
		return doc
	}
	data, ok := c.readFile(p)
	if !ok {
		c.soundDocs[p] = nil
		return nil
	}
	var root yaml.Node
	_ = yaml.Unmarshal(data, &root)
	return c.loadSoundResourceData(p, data, &root)
}

func (c *checker) loadSoundResourceData(p string, data []byte, root *yaml.Node) *resource.Sound {
	if doc, ok := c.soundDocs[p]; ok {
		return doc
	}
	c.soundDocs[p] = nil
	snd, err := resource.ParseAs[*resource.Sound](data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil
	}
	c.soundDocs[p] = snd
	projRoot := c.projectRoot(path.Dir(p))
	for i, v := range snd.Variants {
		line := yamlLine(root, []string{"variants", strconv.Itoa(i), "source"})
		c.fileRef(p, line, projRoot, v.Source, "sound variant")
	}
	return snd
}

// soundEmitter checks an object's sound emitter (ObjectDoc.Sound or components.sound):
// validates component fields, verifies the referenced sound path exists, and parses .sound.yaml files.
func (s *sceneCheck) soundEmitter(o *sceneformat.ObjectDoc, steps ...string) {
	if o == nil {
		return
	}
	_, hasComp := o.Components[sceneformat.SoundComponentName]
	spec, has, err := sceneformat.ExtractSoundEmitter(o)
	if err != nil {
		if ce, ok := errors.AsType[*sceneformat.ComponentError](err); ok {
			st := append(slices.Clip(steps), "components", sceneformat.SoundComponentName)
			if ce.Field != "" {
				st = append(st, ce.Field)
			}
			line, col := s.pos(st...)
			s.problemOnObject(s.path, line, col, o.ID, "%s", ce.Msg)
			return
		}
		line, col := s.pos(append(slices.Clip(steps), "sound")...)
		s.problemOnObject(s.path, line, col, o.ID, "%v", err)
		return
	}
	if !has {
		return
	}
	var refSteps []string
	if hasComp {
		refSteps = append(slices.Clip(steps), "components", sceneformat.SoundComponentName, "sound")
	} else {
		refSteps = append(slices.Clip(steps), "sound", "sound")
	}
	soundLine := s.line(refSteps...)
	target, ok := s.fileRef(s.path, soundLine, s.project, spec.Sound, "sound")
	if !ok {
		return
	}
	if isSoundYAMLPath(target) {
		s.loadSoundResource(target)
	}
}
