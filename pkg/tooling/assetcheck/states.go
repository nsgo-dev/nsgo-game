package assetcheck

import (
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"go.yaml.in/yaml/v3"
)

// checkStates validates a *.states.yaml sprite state machine file:
// - strict YAML schema, valid entry/from/to states and compiled parameter conditions (reported at exact YAML lines),
// - every state's clip file exists and parses as a valid *resource.Animation,
// - every declared parameter is read by at least one transition.
func (c *checker) checkStates(p string) *animclip.StateMachineDoc {
	if doc, seen := c.statesDocs[p]; seen {
		return doc
	}
	c.report.States++
	c.statesDocs[p] = nil
	data, ok := c.readFile(p)
	if !ok {
		return nil
	}
	var root yaml.Node
	hasRoot := yaml.Unmarshal(data, &root) == nil
	lines := yamlLineCount(data)

	doc, err := animclip.ParseStateMachine(data)
	if err != nil {
		if sme, ok := errors.AsType[*animclip.StateMachineError](err); ok {
			line := 0
			if hasRoot {
				line = min(yamlLine(&root, sme.Path), lines)
			}
			c.problem(p, line, "%s", sme.Message)
			return nil
		}
		c.yamlError(p, data, err)
		return nil
	}
	c.statesDocs[p] = doc
	projRoot := c.projectRoot(path.Dir(p))

	// Check every state's animation clip reference.
	for i, st := range doc.States {
		line := 0
		if hasRoot {
			line = min(yamlLine(&root, []string{"states", strconv.Itoa(i), "clip"}), lines)
		}
		clipPath, ok := c.fileRef(p, line, projRoot, st.Clip, "clip")
		if !ok {
			continue
		}
		c.checkClipFile(clipPath)
	}

	// Refuse declared parameters that no transition condition can read.
	for _, idx := range doc.UnusedParameters() {
		param := doc.Parameters[idx]
		line := 0
		if hasRoot {
			line = min(yamlLine(&root, []string{"parameters", strconv.Itoa(idx), "name"}), lines)
		}
		c.problem(p, line, "parameter %q is not read by any transition", param.Name)
	}

	return doc
}

type clipCacheEntry struct {
	clip        *resource.Animation
	data        []byte
	checkedRefs bool
	hasHeight   bool
	maxSubDepth int
}

func (c *checker) checkClipFile(p string) {
	c.checkClipFileWalk(p, map[string]bool{}, nil, 0)
}

func (c *checker) checkClipFileWalk(p string, visiting map[string]bool, stack []string, depth int) (int, bool) {
	clip, data, ok := c.loadClipFile(p)
	if !ok {
		return 0, false
	}
	ent := c.clips[p]
	if ent.hasHeight {
		return ent.maxSubDepth, false
	}
	if ent.checkedRefs && len(visiting) == 0 {
		return 0, true
	}
	firstVisit := !ent.checkedRefs
	ent.checkedRefs = true

	var root yaml.Node
	hasRoot := yaml.Unmarshal(data, &root) == nil
	lines := yamlLineCount(data)
	projRoot := c.projectRoot(path.Dir(p))

	if firstVisit {
		for i, sk := range clip.Sounds {
			line := 0
			if hasRoot {
				line = min(yamlLine(&root, []string{"sounds", strconv.Itoa(i), "sound"}), lines)
			}
			c.fileRef(p, line, projRoot, sk.Sound, "sound")
		}
	}

	visiting[p] = true
	stack = append(stack, p)
	subMax := 0
	incomplete := false
	for i, ck := range clip.Clips {
		line := 0
		if hasRoot {
			line = min(yamlLine(&root, []string{"clips", strconv.Itoa(i), "clip"}), lines)
		}
		var targetPath string
		var ok bool
		if firstVisit {
			targetPath, ok = c.fileRef(p, line, projRoot, ck.Clip, "clip")
		} else {
			if resolved, err := resolve(projRoot, ck.Clip); err == nil {
				targetPath = resolved
				_, ok = c.clips[targetPath]
			}
		}
		if !ok {
			continue
		}
		if visiting[targetPath] {
			chain := append(slices.Clone(stack), targetPath)
			c.problem(p, line, "nested clip cycle: %s", strings.Join(chain, " -> "))
			incomplete = true
			continue
		}
		if depth+1 > animclip.MaxNestedClipDepth {
			c.problem(p, line, "nested clip depth exceeds maximum %d", animclip.MaxNestedClipDepth)
			incomplete = true
			continue
		}
		if child, seen := c.clips[targetPath]; seen && child != nil && child.hasHeight {
			if depth+1+child.maxSubDepth > animclip.MaxNestedClipDepth {
				c.problem(p, line, "nested clip depth exceeds maximum %d", animclip.MaxNestedClipDepth)
				incomplete = true
			}
			if child.maxSubDepth+1 > subMax {
				subMax = child.maxSubDepth + 1
			}
			continue
		}
		h, childIncomplete := c.checkClipFileWalk(targetPath, visiting, stack, depth+1)
		if childIncomplete {
			incomplete = true
		}
		if h+1 > subMax {
			subMax = h + 1
		}
	}
	delete(visiting, p)
	if !incomplete {
		ent.hasHeight = true
		ent.maxSubDepth = subMax
	}
	return subMax, incomplete
}

func (c *checker) loadClipFile(p string) (*resource.Animation, []byte, bool) {
	if ent, seen := c.clips[p]; seen {
		if ent == nil || ent.clip == nil {
			return nil, nil, false
		}
		return ent.clip, ent.data, true
	}
	ent := &clipCacheEntry{}
	c.clips[p] = ent
	data, ok := c.readFile(p)
	if !ok {
		return nil, nil, false
	}
	clip, err := resource.ParseAs[*resource.Animation](data)
	if err != nil {
		c.yamlError(p, data, err)
		return nil, nil, false
	}
	ent.clip = clip
	ent.data = data
	return clip, data, true
}

// animator checks an object's built-in "animator" component: its fields, states file reference and optional startClip.
func (s *sceneCheck) animator(o *sceneformat.ObjectDoc, steps ...string) {
	if o == nil || o.Components == nil {
		return
	}
	if _, has := o.Components[sceneformat.AnimatorComponentName]; !has {
		return
	}
	cfg, _, err := sceneformat.ResolveAnimatorComponent(o)
	if err != nil {
		if ce, ok := errors.AsType[*sceneformat.ComponentError](err); ok {
			st := append(slices.Clip(steps), "components", sceneformat.AnimatorComponentName)
			if ce.Field != "" {
				st = append(st, ce.Field)
			}
			s.problem(s.path, s.line(st...), "%s", ce.Msg)
			return
		}
		s.problem(s.path, s.line(append(slices.Clip(steps), "components", sceneformat.AnimatorComponentName)...), "%v", err)
		return
	}
	if cfg.States == "" {
		s.problem(s.path, s.line(append(slices.Clip(steps), "components", sceneformat.AnimatorComponentName)...), "animator component must set states")
		return
	}
	statesLine := s.line(append(slices.Clip(steps), "components", sceneformat.AnimatorComponentName, "states")...)
	statesPath, ok := s.fileRef(s.path, statesLine, s.project, cfg.States, "states")
	if !ok {
		return
	}
	doc := s.checkStates(statesPath)
	if doc == nil || cfg.StartClip == "" {
		return
	}
	if doc.State(cfg.StartClip) != nil {
		return
	}
	for _, st := range doc.States {
		if st.Clip == cfg.StartClip {
			return
		}
	}
	startLine := s.line(append(slices.Clip(steps), "components", sceneformat.AnimatorComponentName, "startClip")...)
	s.problem(s.path, startLine, "startClip %q is not a state or clip in %q", cfg.StartClip, cfg.States)
}
