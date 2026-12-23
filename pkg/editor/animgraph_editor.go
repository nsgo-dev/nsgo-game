package editor

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// ErrNoAnimGraph is returned by 3D animation graph edits when no *.animgraph.yaml document is open.
var ErrNoAnimGraph = errors.New("editor: no 3D animgraph is open")

type animGraphMeta struct {
	path    string
	relPath string
}

type animGraphBlendDrag struct {
	active       bool
	targetNodeID string
	sampleIdx    int
	before       *resource.AnimGraph
	changed      bool
	minX, maxX   float32
	minY, maxY   float32
}

type animGraphEditorState struct {
	doc           *resource.AnimGraph
	meta          animGraphMeta
	saved         []byte
	dirty         bool
	positions     map[string]GraphPos
	canvas        *NodeGraphCanvas
	blendDrag     animGraphBlendDrag
	blendPlotSize core.Size
}

func isAnimGraphFile(relPath string) bool {
	lower := strings.ToLower(relPath)
	return strings.HasSuffix(lower, ".animgraph.yaml") || strings.HasSuffix(lower, ".animgraph.yml")
}

func (e *Editor) ensureAnimGraphCanvas() *NodeGraphCanvas {
	if e.animGraph.canvas == nil {
		e.animGraph.canvas = NewNodeGraphCanvas()
	}
	return e.animGraph.canvas
}

func animGraphLayoutKeyFor(filePath, relPath string) string {
	if relPath != "" {
		return normalizeGraphLayoutKey(relPath)
	}
	if filePath != "" {
		return normalizeGraphLayoutKey(filePath)
	}
	return ""
}

func (e *Editor) animGraphLayoutKey() string {
	return animGraphLayoutKeyFor(e.animGraph.meta.path, e.animGraph.meta.relPath)
}

// AnimGraphOpen reports whether a *.animgraph.yaml document is open in the visual editor.
func (e *Editor) AnimGraphOpen() bool {
	return e != nil && e.animGraph.doc != nil
}

// AnimGraph returns a deep clone of the open 3D animation graph document, or nil.
func (e *Editor) AnimGraph() *resource.AnimGraph {
	if e == nil || e.animGraph.doc == nil {
		return nil
	}
	return cloneAnimGraph(e.animGraph.doc)
}

// AnimGraphPath returns the OS file path of the open 3D animation graph, or "".
func (e *Editor) AnimGraphPath() string {
	if e == nil {
		return ""
	}
	return e.animGraph.meta.path
}

// AnimGraphDirty reports whether the open 3D animation graph differs from its last opened or saved YAML.
func (e *Editor) AnimGraphDirty() bool {
	return e != nil && e.animGraph.doc != nil && e.animGraph.dirty
}

// AnimGraphCanvas returns the reusable NodeGraphCanvas backing the 3D AnimGraph editor.
func (e *Editor) AnimGraphCanvas() *NodeGraphCanvas {
	if e == nil {
		return nil
	}
	return e.ensureAnimGraphCanvas()
}

func (e *Editor) updateAnimGraphDirty() {
	if e == nil || e.animGraph.doc == nil {
		if e != nil {
			e.animGraph.dirty = false
		}
		return
	}
	data, err := resource.Encode(e.animGraph.doc)
	e.animGraph.dirty = err != nil || !bytes.Equal(data, e.animGraph.saved)
}

// OpenAnimGraphYAML parses data as a *.animgraph.yaml document and opens it in the visual node-graph editor.
func (e *Editor) OpenAnimGraphYAML(data []byte) error {
	return e.openAnimGraph(data, "", "")
}

// OpenAnimGraphFile reads a *.animgraph.yaml file from disk and opens it in the visual node-graph editor.
func (e *Editor) OpenAnimGraphFile(filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	rel, _ := e.projectRel(filePath)
	return e.openAnimGraph(data, filePath, rel)
}

// OpenAnimGraphProjectFile opens a project-relative *.animgraph.yaml file in the visual node-graph editor,
// refusing traversal or symlink escapes outside the project root.
func (e *Editor) OpenAnimGraphProjectFile(relPath string) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	abs, err := e.projectFile(relPath)
	if err != nil {
		return err
	}
	if err := verifyFileWithinProjectRoot(filepath.Dir(e.ProjectPath), abs); err != nil {
		return err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return err
	}
	return e.openAnimGraph(data, abs, relPath)
}

func verifyFileWithinProjectRoot(projectRoot, absPath string) error {
	rootReal, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		rootReal = filepath.Clean(projectRoot)
	}
	targetReal, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootReal, targetReal)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("editor: refusing path escaping project root: %s", absPath)
	}
	return nil
}

func (e *Editor) openAnimGraph(data []byte, filePath, relPath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	doc, err := resource.ParseAs[*resource.AnimGraph](data)
	if err != nil {
		if filePath != "" {
			return fmt.Errorf("%s: %w", filePath, err)
		}
		return err
	}
	canonical, err := resource.Encode(doc)
	if err != nil {
		return err
	}
	label := "Open 3D AnimGraph"
	if relPath != "" {
		label += " " + relPath
	} else if filePath != "" {
		label += " " + filepath.Base(filePath)
	}
	beforeMeta := e.animGraph.meta
	afterMeta := animGraphMeta{path: filePath, relPath: relPath}
	layoutKey := animGraphLayoutKeyFor(filePath, relPath)
	loadedPos := e.LoadGraphLayout(layoutKey)
	e.History.Execute(&animGraphCmd{
		ed:          e,
		label:       label,
		before:      cloneAnimGraph(e.animGraph.doc),
		after:       cloneAnimGraph(doc),
		beforeMeta:  &beforeMeta,
		afterMeta:   &afterMeta,
		beforeSaved: slices.Clone(e.animGraph.saved),
		afterSaved:  canonical,
		beforePos:   cloneGraphPositions(e.animGraph.positions),
		afterPos:    cloneGraphPositions(loadedPos),
	})
	c := e.ensureAnimGraphCanvas()
	c.fittedOnce = false
	c.ClearSelection()
	e.revealPanelIfHiddenOrInactive(PanelAnimGraph)
	e.notify()
	return nil
}

// CloseAnimGraph closes the open 3D animation graph editor as an undoable command.
func (e *Editor) CloseAnimGraph() error {
	if e == nil || e.animGraph.doc == nil {
		return nil
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	beforeMeta := e.animGraph.meta
	e.History.Execute(&animGraphCmd{
		ed:          e,
		label:       "Close 3D AnimGraph",
		before:      cloneAnimGraph(e.animGraph.doc),
		after:       nil,
		beforeMeta:  &beforeMeta,
		afterMeta:   &animGraphMeta{},
		beforeSaved: slices.Clone(e.animGraph.saved),
		afterSaved:  nil,
		beforePos:   cloneGraphPositions(e.animGraph.positions),
		afterPos:    nil,
	})
	return nil
}

// SaveAnimGraphYAML validates (including transition conditions) and encodes the open 3D animation graph as canonical deterministic YAML.
func (e *Editor) SaveAnimGraphYAML() ([]byte, error) {
	if e == nil || e.animGraph.doc == nil {
		return nil, ErrNoAnimGraph
	}
	paramTypes := make(map[string]animclip.ParamType, len(e.animGraph.doc.Params))
	for _, p := range e.animGraph.doc.Params {
		switch p.Type {
		case "float":
			paramTypes[p.Name] = animclip.ParamFloat
		case "bool":
			paramTypes[p.Name] = animclip.ParamBool
		case "trigger":
			paramTypes[p.Name] = animclip.ParamTrigger
		}
	}
	for _, l := range e.animGraph.doc.Root.Layers {
		if l.Machine == nil {
			continue
		}
		for ti, tr := range l.Machine.Transitions {
			if strings.TrimSpace(tr.When) != "" {
				if _, err := animclip.CompileCondition(tr.When, paramTypes); err != nil {
					return nil, fmt.Errorf("editor: animgraph layer %q transition %d invalid condition %q: %w", l.Name, ti, tr.When, err)
				}
			}
		}
	}
	return resource.Encode(e.animGraph.doc)
}

// SaveAnimGraphFile validates and writes the open 3D animation graph atomically to path and persists its layout sidecar.
func (e *Editor) SaveAnimGraphFile(filePath string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	data, err := e.SaveAnimGraphYAML()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filePath, data); err != nil {
		return err
	}
	e.animGraph.meta.path = filePath
	if rel, ok := e.projectRel(filePath); ok {
		e.animGraph.meta.relPath = rel
	}
	e.animGraph.saved = data
	e.animGraph.dirty = false
	if k := e.animGraphLayoutKey(); k != "" && len(e.animGraph.positions) > 0 {
		_ = e.SaveGraphLayout(k, e.animGraph.positions)
	}
	e.filesRev++
	e.invalidateProjectIndex()
	e.Status = "Saved 3D AnimGraph " + filePath
	e.notify()
	e.CheckProblems()
	return nil
}

// SaveAnimGraph saves the open 3D animation graph through OnSaveAnimGraph or AnimGraphPath.
func (e *Editor) SaveAnimGraph() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelNodeGraphInteractions()
	if e.OnSaveAnimGraph != nil {
		data, err := e.SaveAnimGraphYAML()
		if err != nil {
			return err
		}
		if err := e.OnSaveAnimGraph(data); err != nil {
			return err
		}
		e.animGraph.saved = data
		e.animGraph.dirty = false
		if k := e.animGraphLayoutKey(); k != "" && len(e.animGraph.positions) > 0 {
			_ = e.SaveGraphLayout(k, e.animGraph.positions)
		}
		e.Status = "Saved 3D AnimGraph"
		e.notify()
		return nil
	}
	if e.animGraph.meta.path == "" {
		return errors.New("editor: no 3D animgraph path; open a *.animgraph.yaml file or set OnSaveAnimGraph")
	}
	return e.SaveAnimGraphFile(e.animGraph.meta.path)
}

func (e *Editor) editAnimGraph(label string, mutate func(d *resource.AnimGraph) error) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.animGraph.doc == nil {
		return ErrNoAnimGraph
	}
	e.CancelAnimGraphBlendDrag()
	next := cloneAnimGraph(e.animGraph.doc)
	if err := mutate(next); err != nil {
		return err
	}
	if reflect.DeepEqual(next, e.animGraph.doc) {
		return nil
	}
	e.History.Execute(&animGraphCmd{
		ed:     e,
		label:  label,
		before: cloneAnimGraph(e.animGraph.doc),
		after:  next,
	})
	return nil
}

// AddAnimGraphParam adds a parameter declaration ("float", "bool", or "trigger") as an undoable command.
func (e *Editor) AddAnimGraphParam(p resource.AnimGraphParam) error {
	return e.editAnimGraph("Add AnimGraph param "+p.Name, func(d *resource.AnimGraph) error {
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			return errors.New("editor: parameter name must not be empty")
		}
		for _, existing := range d.Params {
			if existing.Name == p.Name {
				return fmt.Errorf("editor: parameter %q already exists", p.Name)
			}
		}
		switch p.Type {
		case "float", "bool", "trigger":
		default:
			return fmt.Errorf("editor: invalid parameter type %q", p.Type)
		}
		d.Params = append(d.Params, p)
		return nil
	})
}

// RemoveAnimGraphParam removes parameter name as an undoable command.
func (e *Editor) RemoveAnimGraphParam(name string) error {
	return e.editAnimGraph("Remove AnimGraph param "+name, func(d *resource.AnimGraph) error {
		idx := slices.IndexFunc(d.Params, func(p resource.AnimGraphParam) bool { return p.Name == name })
		if idx < 0 {
			return fmt.Errorf("editor: parameter %q not found", name)
		}
		d.Params = slices.Delete(d.Params, idx, idx+1)
		return nil
	})
}

// AddAnimGraphLayer appends a layer to the open 3D AnimGraph as an undoable command.
func (e *Editor) AddAnimGraphLayer(layer resource.AnimGraphLayer) error {
	return e.editAnimGraph("Add AnimGraph layer "+layer.Name, func(d *resource.AnimGraph) error {
		layer.Name = strings.TrimSpace(layer.Name)
		if layer.Name == "" {
			return errors.New("editor: layer name must not be empty")
		}
		for _, l := range d.Root.Layers {
			if l.Name == layer.Name {
				return fmt.Errorf("editor: layer %q already exists", layer.Name)
			}
		}
		d.Root.Layers = append(d.Root.Layers, layer)
		return nil
	})
}

// RemoveAnimGraphLayer deletes layer name from the open 3D AnimGraph as an undoable command.
func (e *Editor) RemoveAnimGraphLayer(name string) error {
	return e.editAnimGraph("Remove AnimGraph layer "+name, func(d *resource.AnimGraph) error {
		idx := slices.IndexFunc(d.Root.Layers, func(l resource.AnimGraphLayer) bool { return l.Name == name })
		if idx < 0 {
			return fmt.Errorf("editor: layer %q not found", name)
		}
		if len(d.Root.Layers) <= 1 {
			return errors.New("editor: cannot remove the last layer")
		}
		d.Root.Layers = slices.Delete(d.Root.Layers, idx, idx+1)
		return nil
	})
}

// UpdateAnimGraphLayer applies fn to layer name as an undoable command.
func (e *Editor) UpdateAnimGraphLayer(name string, fn func(*resource.AnimGraphLayer)) error {
	return e.editAnimGraph("Edit AnimGraph layer "+name, func(d *resource.AnimGraph) error {
		for i := range d.Root.Layers {
			if d.Root.Layers[i].Name == name {
				fn(&d.Root.Layers[i])
				return nil
			}
		}
		return fmt.Errorf("editor: layer %q not found", name)
	})
}

// AddAnimGraphState adds a state to the named state-machine layer as an undoable command.
func (e *Editor) AddAnimGraphState(layerName string, st resource.AnimGraphState) error {
	return e.editAnimGraph("Add AnimGraph state "+st.Name, func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		st.Name = strings.TrimSpace(st.Name)
		if st.Name == "" {
			return errors.New("editor: state name must not be empty")
		}
		for _, existing := range l.Machine.States {
			if existing.Name == st.Name {
				return fmt.Errorf("editor: state %q already exists in layer %q", st.Name, layerName)
			}
		}
		l.Machine.States = append(l.Machine.States, st)
		if l.Machine.Entry == "" {
			l.Machine.Entry = st.Name
		}
		return nil
	})
}

// RemoveAnimGraphState deletes stateName (and transitions referencing it) from layerName as an undoable command.
func (e *Editor) RemoveAnimGraphState(layerName, stateName string) error {
	return e.editAnimGraph("Remove AnimGraph state "+stateName, func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		idx := slices.IndexFunc(l.Machine.States, func(s resource.AnimGraphState) bool { return s.Name == stateName })
		if idx < 0 {
			return fmt.Errorf("editor: state %q not found in layer %q", stateName, layerName)
		}
		if len(l.Machine.States) <= 1 {
			return errors.New("editor: cannot remove the last state")
		}
		l.Machine.States = slices.Delete(l.Machine.States, idx, idx+1)
		if l.Machine.Entry == stateName {
			l.Machine.Entry = l.Machine.States[0].Name
		}
		l.Machine.Transitions = slices.DeleteFunc(l.Machine.Transitions, func(tr resource.AnimGraphTransition) bool {
			return tr.From == stateName || tr.To == stateName
		})
		return nil
	})
}

// RenameAnimGraphState renames a state, migrates its saved layout position, and updates Entry and transitions referencing it as one undoable command.
func (e *Editor) RenameAnimGraphState(layerName, oldName, newName string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.animGraph.doc == nil {
		return ErrNoAnimGraph
	}
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return errors.New("editor: state name must not be empty")
	}
	if oldName == newName {
		return nil
	}
	e.CancelAnimGraphBlendDrag()
	next := cloneAnimGraph(e.animGraph.doc)
	l := findAnimGraphLayer(next, layerName)
	if l == nil || l.Machine == nil {
		return fmt.Errorf("editor: state machine layer %q not found", layerName)
	}
	idx := -1
	for i, st := range l.Machine.States {
		if st.Name == newName && st.Name != oldName {
			return fmt.Errorf("editor: state %q already exists", newName)
		}
		if st.Name == oldName {
			idx = i
		}
	}
	if idx < 0 {
		return fmt.Errorf("editor: state %q not found", oldName)
	}
	l.Machine.States[idx].Name = newName
	if l.Machine.Entry == oldName {
		l.Machine.Entry = newName
	}
	for i := range l.Machine.Transitions {
		if l.Machine.Transitions[i].From == oldName {
			l.Machine.Transitions[i].From = newName
		}
		if l.Machine.Transitions[i].To == oldName {
			l.Machine.Transitions[i].To = newName
		}
	}
	nextPos := cloneGraphPositions(e.animGraph.positions)
	oldID := animGraphStateNodeID(layerName, oldName)
	newID := animGraphStateNodeID(layerName, newName)
	if pos, ok := nextPos[oldID]; ok {
		delete(nextPos, oldID)
		nextPos[newID] = pos
	}
	e.History.Execute(&animGraphCmd{
		ed:        e,
		label:     "Rename AnimGraph state " + oldName + " to " + newName,
		before:    cloneAnimGraph(e.animGraph.doc),
		after:     next,
		beforePos: cloneGraphPositions(e.animGraph.positions),
		afterPos:  nextPos,
	})
	return nil
}

// SetAnimGraphEntryState sets the entry state of layerName's machine as an undoable command.
func (e *Editor) SetAnimGraphEntryState(layerName, stateName string) error {
	return e.editAnimGraph("Set AnimGraph entry "+stateName, func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		l.Machine.Entry = stateName
		return nil
	})
}

// UpdateAnimGraphState applies fn to stateName in layerName as an undoable command.
func (e *Editor) UpdateAnimGraphState(layerName, stateName string, fn func(*resource.AnimGraphState)) error {
	return e.editAnimGraph("Edit AnimGraph state "+stateName, func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		for i := range l.Machine.States {
			if l.Machine.States[i].Name == stateName {
				fn(&l.Machine.States[i])
				return nil
			}
		}
		return fmt.Errorf("editor: state %q not found", stateName)
	})
}

// AddAnimGraphTransition appends a transition to layerName's machine as an undoable command.
func (e *Editor) AddAnimGraphTransition(layerName string, tr resource.AnimGraphTransition) error {
	return e.editAnimGraph("Add AnimGraph transition "+tr.From+" -> "+tr.To, func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		l.Machine.Transitions = append(l.Machine.Transitions, tr)
		return nil
	})
}

// RemoveAnimGraphTransition removes transition index from layerName's machine as an undoable command.
func (e *Editor) RemoveAnimGraphTransition(layerName string, index int) error {
	return e.editAnimGraph("Remove AnimGraph transition", func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		if index < 0 || index >= len(l.Machine.Transitions) {
			return fmt.Errorf("editor: transition index %d out of range", index)
		}
		l.Machine.Transitions = slices.Delete(l.Machine.Transitions, index, index+1)
		return nil
	})
}

// UpdateAnimGraphTransition replaces transition index in layerName's machine as an undoable command.
func (e *Editor) UpdateAnimGraphTransition(layerName string, index int, tr resource.AnimGraphTransition) error {
	return e.editAnimGraph("Edit AnimGraph transition", func(d *resource.AnimGraph) error {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return fmt.Errorf("editor: state machine layer %q not found", layerName)
		}
		if index < 0 || index >= len(l.Machine.Transitions) {
			return fmt.Errorf("editor: transition index %d out of range", index)
		}
		l.Machine.Transitions[index] = tr
		return nil
	})
}

// AddAnimGraphModifier appends a post-animation skeleton modifier as an undoable command.
func (e *Editor) AddAnimGraphModifier(mod resource.AnimGraphModifier) error {
	return e.editAnimGraph("Add AnimGraph modifier", func(d *resource.AnimGraph) error {
		d.Modifiers = append(d.Modifiers, mod)
		return nil
	})
}

// RemoveAnimGraphModifier removes modifier index as an undoable command.
func (e *Editor) RemoveAnimGraphModifier(index int) error {
	return e.editAnimGraph("Remove AnimGraph modifier", func(d *resource.AnimGraph) error {
		if index < 0 || index >= len(d.Modifiers) {
			return fmt.Errorf("editor: modifier index %d out of range", index)
		}
		d.Modifiers = slices.Delete(d.Modifiers, index, index+1)
		return nil
	})
}

// UpdateAnimGraphModifier applies fn to modifier index as an undoable command.
func (e *Editor) UpdateAnimGraphModifier(index int, fn func(*resource.AnimGraphModifier)) error {
	return e.editAnimGraph("Edit AnimGraph modifier", func(d *resource.AnimGraph) error {
		if index < 0 || index >= len(d.Modifiers) {
			return fmt.Errorf("editor: modifier index %d out of range", index)
		}
		fn(&d.Modifiers[index])
		return nil
	})
}

// AddAnimGraphBlend1DSample adds a sample to the Blend1D owned by nodeID (layer:<name> or state:<layer>:<state>), keeping samples sorted by At.
func (e *Editor) AddAnimGraphBlend1DSample(nodeID string, sample resource.AnimGraphSample) error {
	if !isFiniteFloat32(sample.At) || !isFiniteFloat32(sample.FootPhaseOffset) {
		return errors.New("editor: blend1d sample coordinates must be finite")
	}
	return e.editAnimGraph("Add Blend1D sample", func(d *resource.AnimGraph) error {
		b1, _ := resolveAnimGraphBlendTarget(d, nodeID)
		if b1 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace1D", nodeID)
		}
		b1.Samples = append(b1.Samples, sample)
		sortBlend1DSamples(b1.Samples)
		return nil
	})
}

// RemoveAnimGraphBlend1DSample removes sample idx from the Blend1D owned by nodeID.
func (e *Editor) RemoveAnimGraphBlend1DSample(nodeID string, idx int) error {
	return e.editAnimGraph("Remove Blend1D sample", func(d *resource.AnimGraph) error {
		b1, _ := resolveAnimGraphBlendTarget(d, nodeID)
		if b1 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace1D", nodeID)
		}
		if idx < 0 || idx >= len(b1.Samples) {
			return fmt.Errorf("editor: blend1d sample index %d out of range", idx)
		}
		b1.Samples = slices.Delete(b1.Samples, idx, idx+1)
		return nil
	})
}

// SetAnimGraphBlend1DSample updates sample idx on nodeID's Blend1D and keeps samples ordered by At.
func (e *Editor) SetAnimGraphBlend1DSample(nodeID string, idx int, sample resource.AnimGraphSample) error {
	if !isFiniteFloat32(sample.At) || !isFiniteFloat32(sample.FootPhaseOffset) {
		return errors.New("editor: blend1d sample coordinates must be finite")
	}
	return e.editAnimGraph("Edit Blend1D sample", func(d *resource.AnimGraph) error {
		b1, _ := resolveAnimGraphBlendTarget(d, nodeID)
		if b1 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace1D", nodeID)
		}
		if idx < 0 || idx >= len(b1.Samples) {
			return fmt.Errorf("editor: blend1d sample index %d out of range", idx)
		}
		b1.Samples[idx] = sample
		sortBlend1DSamples(b1.Samples)
		return nil
	})
}

// AddAnimGraphBlend2DSample adds a 2D sample to the Blend2D owned by nodeID.
func (e *Editor) AddAnimGraphBlend2DSample(nodeID string, sample resource.AnimGraphSample2D) error {
	if !isFiniteFloat32(sample.X) || !isFiniteFloat32(sample.Y) || !isFiniteFloat32(sample.FootPhaseOffset) {
		return errors.New("editor: blend2d sample coordinates must be finite")
	}
	return e.editAnimGraph("Add Blend2D sample", func(d *resource.AnimGraph) error {
		_, b2 := resolveAnimGraphBlendTarget(d, nodeID)
		if b2 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace2D", nodeID)
		}
		b2.Samples = append(b2.Samples, sample)
		return nil
	})
}

// RemoveAnimGraphBlend2DSample removes sample idx from the Blend2D owned by nodeID.
func (e *Editor) RemoveAnimGraphBlend2DSample(nodeID string, idx int) error {
	return e.editAnimGraph("Remove Blend2D sample", func(d *resource.AnimGraph) error {
		_, b2 := resolveAnimGraphBlendTarget(d, nodeID)
		if b2 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace2D", nodeID)
		}
		if idx < 0 || idx >= len(b2.Samples) {
			return fmt.Errorf("editor: blend2d sample index %d out of range", idx)
		}
		b2.Samples = slices.Delete(b2.Samples, idx, idx+1)
		return nil
	})
}

// SetAnimGraphBlend2DSample updates sample idx on nodeID's Blend2D.
func (e *Editor) SetAnimGraphBlend2DSample(nodeID string, idx int, sample resource.AnimGraphSample2D) error {
	if !isFiniteFloat32(sample.X) || !isFiniteFloat32(sample.Y) || !isFiniteFloat32(sample.FootPhaseOffset) {
		return errors.New("editor: blend2d sample coordinates must be finite")
	}
	return e.editAnimGraph("Edit Blend2D sample", func(d *resource.AnimGraph) error {
		_, b2 := resolveAnimGraphBlendTarget(d, nodeID)
		if b2 == nil {
			return fmt.Errorf("editor: node %q has no BlendSpace2D", nodeID)
		}
		if idx < 0 || idx >= len(b2.Samples) {
			return fmt.Errorf("editor: blend2d sample index %d out of range", idx)
		}
		b2.Samples[idx] = sample
		return nil
	})
}

// BeginAnimGraphBlendDrag begins dragging sample sampleIdx on a BlendSpace1D or BlendSpace2D scatter plot,
// snapshotting axis bounds so dragging outward or inward does not rescale the plot underneath the cursor.
func (e *Editor) BeginAnimGraphBlendDrag(nodeID string, sampleIdx int) error {
	if e == nil || e.animGraph.doc == nil {
		return ErrNoAnimGraph
	}
	if e.playing {
		return ErrPlaying
	}
	b1, b2 := resolveAnimGraphBlendTarget(e.animGraph.doc, nodeID)
	var minX, maxX, minY, maxY float32
	switch {
	case b1 != nil:
		if sampleIdx < 0 || sampleIdx >= len(b1.Samples) {
			return fmt.Errorf("editor: blend1d sample index %d out of range", sampleIdx)
		}
		minX, maxX = blend1DRange(b1)
	case b2 != nil:
		if sampleIdx < 0 || sampleIdx >= len(b2.Samples) {
			return fmt.Errorf("editor: blend2d sample index %d out of range", sampleIdx)
		}
		minX, maxX, minY, maxY = blend2DRange(b2)
	default:
		return fmt.Errorf("editor: node %q has no blend space", nodeID)
	}
	e.animGraph.blendDrag = animGraphBlendDrag{
		active:       true,
		targetNodeID: nodeID,
		sampleIdx:    sampleIdx,
		before:       cloneAnimGraph(e.animGraph.doc),
		minX:         minX,
		maxX:         maxX,
		minY:         minY,
		maxY:         maxY,
	}
	return nil
}

// UpdateAnimGraphBlendDrag updates the dragged blend-space sample point live without recording history until EndAnimGraphBlendDrag.
func (e *Editor) UpdateAnimGraphBlendDrag(x, y float32) error {
	if e == nil || !e.animGraph.blendDrag.active || e.animGraph.doc == nil {
		return nil
	}
	if !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return errors.New("editor: blend sample coordinate must be finite")
	}
	rx := float32(math.Round(float64(x)*100) / 100)
	ry := float32(math.Round(float64(y)*100) / 100)
	b1, b2 := resolveAnimGraphBlendTarget(e.animGraph.doc, e.animGraph.blendDrag.targetNodeID)
	switch {
	case b1 != nil && e.animGraph.blendDrag.sampleIdx < len(b1.Samples):
		if b1.Samples[e.animGraph.blendDrag.sampleIdx].At != rx {
			b1.Samples[e.animGraph.blendDrag.sampleIdx].At = rx
			e.animGraph.blendDrag.changed = true
		}
	case b2 != nil && e.animGraph.blendDrag.sampleIdx < len(b2.Samples):
		s := &b2.Samples[e.animGraph.blendDrag.sampleIdx]
		if s.X != rx || s.Y != ry {
			s.X, s.Y = rx, ry
			e.animGraph.blendDrag.changed = true
		}
	}
	e.updateAnimGraphDirty()
	e.notify()
	return nil
}

// EndAnimGraphBlendDrag commits an active blend-space sample drag as one coalesced undoable command (with zero-delta early-out).
func (e *Editor) EndAnimGraphBlendDrag() error {
	if e == nil || !e.animGraph.blendDrag.active {
		return nil
	}
	st := e.animGraph.blendDrag
	e.animGraph.blendDrag = animGraphBlendDrag{}
	if !st.changed || e.animGraph.doc == nil {
		e.animGraph.doc = st.before
		e.updateAnimGraphDirty()
		e.notify()
		return nil
	}
	// Ensure Blend1D samples remain sorted by At on commit.
	if b1, _ := resolveAnimGraphBlendTarget(e.animGraph.doc, st.targetNodeID); b1 != nil {
		sortBlend1DSamples(b1.Samples)
	}
	after := cloneAnimGraph(e.animGraph.doc)
	if reflect.DeepEqual(st.before, after) {
		e.animGraph.doc = st.before
		e.updateAnimGraphDirty()
		return nil
	}
	e.animGraph.doc = st.before
	e.History.Execute(&animGraphCmd{
		ed:     e,
		label:  "Move blend space sample",
		before: st.before,
		after:  after,
	})
	return nil
}

// CancelAnimGraphBlendDrag aborts an active blend-space sample drag and restores the pre-drag document without recording history.
func (e *Editor) CancelAnimGraphBlendDrag() bool {
	if e == nil || !e.animGraph.blendDrag.active {
		return false
	}
	before := e.animGraph.blendDrag.before
	e.animGraph.blendDrag = animGraphBlendDrag{}
	if before != nil {
		e.animGraph.doc = before
		e.updateAnimGraphDirty()
	}
	return true
}

func sortBlend1DSamples(samples []resource.AnimGraphSample) {
	slices.SortStableFunc(samples, func(a, b resource.AnimGraphSample) int {
		if a.At < b.At {
			return -1
		}
		if a.At > b.At {
			return 1
		}
		return 0
	})
}

func findAnimGraphLayer(d *resource.AnimGraph, name string) *resource.AnimGraphLayer {
	if d == nil {
		return nil
	}
	for i := range d.Root.Layers {
		if d.Root.Layers[i].Name == name {
			return &d.Root.Layers[i]
		}
	}
	return nil
}

func animGraphLayerNodeID(layerName string) string {
	return "layer:" + layerName
}

func animGraphStateNodeID(layerName, stateName string) string {
	return "state:" + layerName + ":" + stateName
}

func animGraphAnyNodeID(layerName string) string {
	return "any:" + layerName
}

func animGraphModifierNodeID(idx int) string {
	return fmt.Sprintf("mod:%d", idx)
}

func parseAnimGraphStateNodeID(nodeID string) (layerName, stateName string, ok bool) {
	rest, ok := strings.CutPrefix(nodeID, "state:")
	if !ok {
		return "", "", false
	}
	idx := strings.LastIndexByte(rest, ':')
	if idx <= 0 || idx >= len(rest)-1 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

func resolveAnimGraphBlendTarget(d *resource.AnimGraph, nodeID string) (*resource.AnimGraphBlend1D, *resource.AnimGraphBlend2D) {
	if d == nil {
		return nil, nil
	}
	if layerName, ok := strings.CutPrefix(nodeID, "layer:"); ok {
		l := findAnimGraphLayer(d, layerName)
		if l == nil {
			return nil, nil
		}
		return l.Blend1D, l.Blend2D
	}
	if layerName, stateName, ok := parseAnimGraphStateNodeID(nodeID); ok {
		l := findAnimGraphLayer(d, layerName)
		if l == nil || l.Machine == nil {
			return nil, nil
		}
		for i := range l.Machine.States {
			if l.Machine.States[i].Name == stateName {
				return l.Machine.States[i].Blend1D, l.Machine.States[i].Blend2D
			}
		}
	}
	return nil, nil
}

// AnimGraphDiagnostics validates the open 3D AnimGraph and returns node- and edge-attached diagnostics.
func (e *Editor) AnimGraphDiagnostics() []GraphDiagnostic {
	if e == nil || e.animGraph.doc == nil {
		return nil
	}
	return validateAnimGraphDiagnostics(e.animGraph.doc)
}

func validateAnimGraphDiagnostics(ag *resource.AnimGraph) []GraphDiagnostic {
	var diags []GraphDiagnostic
	if ag == nil {
		return nil
	}
	params := make(map[string]string, len(ag.Params))
	paramTypes := make(map[string]animclip.ParamType, len(ag.Params))
	for i, p := range ag.Params {
		if p.Name == "" {
			diags = append(diags, GraphDiagnostic{
				Field:    fmt.Sprintf("params[%d].name", i),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("parameter %d has an empty name", i),
			})
			continue
		}
		if _, dup := params[p.Name]; dup {
			diags = append(diags, GraphDiagnostic{
				Field:    fmt.Sprintf("params[%d].name", i),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("duplicate parameter %q", p.Name),
			})
		}
		params[p.Name] = p.Type
		switch p.Type {
		case "float":
			paramTypes[p.Name] = animclip.ParamFloat
		case "bool":
			paramTypes[p.Name] = animclip.ParamBool
		case "trigger":
			paramTypes[p.Name] = animclip.ParamTrigger
		default:
			diags = append(diags, GraphDiagnostic{
				Field:    fmt.Sprintf("params[%d].type", i),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("parameter %q has unsupported type %q", p.Name, p.Type),
			})
		}
	}
	if strings.TrimSpace(ag.Model) == "" {
		diags = append(diags, GraphDiagnostic{
			Field:    "model",
			Severity: GraphDiagError,
			Message:  "animgraph model path is empty",
		})
	}
	if len(ag.Root.Layers) == 0 {
		diags = append(diags, GraphDiagnostic{
			Field:    "root.layers",
			Severity: GraphDiagError,
			Message:  "animgraph has no layers",
		})
	}
	seenLayers := map[string]bool{}
	for li, l := range ag.Root.Layers {
		lNodeID := animGraphLayerNodeID(l.Name)
		if l.Name == "" || seenLayers[l.Name] {
			diags = append(diags, GraphDiagnostic{
				NodeID:   lNodeID,
				Field:    fmt.Sprintf("root.layers[%d].name", li),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("layer %d has empty or duplicate name %q", li, l.Name),
			})
		}
		seenLayers[l.Name] = true
		if l.WeightParam != "" && params[l.WeightParam] != "float" {
			diags = append(diags, GraphDiagnostic{
				NodeID:   lNodeID,
				Field:    fmt.Sprintf("root.layers[%d].weightParam", li),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("weightParam %q is not a declared float parameter", l.WeightParam),
			})
		}
		sources := 0
		if l.Machine != nil {
			sources++
		}
		if l.OneShot != nil {
			sources++
		}
		if l.Clip != "" {
			sources++
		}
		if l.Blend1D != nil {
			sources++
		}
		if l.Blend2D != nil {
			sources++
		}
		if l.Blend != nil {
			sources++
		}
		if l.Add != nil {
			sources++
		}
		if sources != 1 {
			diags = append(diags, GraphDiagnostic{
				NodeID:   lNodeID,
				Field:    fmt.Sprintf("root.layers[%d]", li),
				Severity: GraphDiagError,
				Message:  fmt.Sprintf("layer %q must declare exactly one pose source", l.Name),
			})
		}
		if l.OneShot != nil {
			if l.OneShot.Clip == "" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "oneShot.clip", Severity: GraphDiagError, Message: "oneShot is missing clip"})
			}
			if params[l.OneShot.Fire] != "trigger" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "oneShot.fire", Severity: GraphDiagError, Message: fmt.Sprintf("oneShot fire %q is not a trigger parameter", l.OneShot.Fire)})
			}
		}
		if l.Blend1D != nil {
			validateBlend1DDiags(lNodeID, l.Blend1D, params, &diags)
		}
		if l.Blend2D != nil {
			validateBlend2DDiags(lNodeID, l.Blend2D, params, &diags)
		}
		if l.Blend != nil {
			if l.Blend.A == "" || l.Blend.B == "" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "blend", Severity: GraphDiagError, Message: "blend requires both clip a and clip b"})
			}
			if l.Blend.Param != "" && params[l.Blend.Param] != "float" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "blend.param", Severity: GraphDiagError, Message: fmt.Sprintf("blend param %q is not a float parameter", l.Blend.Param)})
			}
		}
		if l.Add != nil {
			if l.Add.Clip == "" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "add.clip", Severity: GraphDiagError, Message: "add layer is missing clip"})
			}
			if l.Add.Param != "" && params[l.Add.Param] != "float" {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "add.param", Severity: GraphDiagError, Message: fmt.Sprintf("add param %q is not a float parameter", l.Add.Param)})
			}
		}
		if l.TimeScale != nil && l.TimeScale.Param != "" && params[l.TimeScale.Param] != "float" {
			diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "timeScale.param", Severity: GraphDiagError, Message: fmt.Sprintf("timeScale param %q is not a float parameter", l.TimeScale.Param)})
		}
		if l.TimeSeek != nil && l.TimeSeek.Param != "" && params[l.TimeSeek.Param] != "float" {
			diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "timeSeek.param", Severity: GraphDiagError, Message: fmt.Sprintf("timeSeek param %q is not a float parameter", l.TimeSeek.Param)})
		}

		if m := l.Machine; m != nil {
			if len(m.States) == 0 {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "machine.states", Severity: GraphDiagError, Message: "state machine has no states"})
			}
			stateSet := map[string]bool{}
			for si, st := range m.States {
				sNodeID := animGraphStateNodeID(l.Name, st.Name)
				if st.Name == "" || stateSet[st.Name] {
					diags = append(diags, GraphDiagnostic{NodeID: sNodeID, Field: fmt.Sprintf("states[%d].name", si), Severity: GraphDiagError, Message: fmt.Sprintf("state %d has empty or duplicate name %q", si, st.Name)})
				}
				stateSet[st.Name] = true
				stSources := 0
				if st.Clip != "" {
					stSources++
				}
				if st.Blend1D != nil {
					stSources++
				}
				if st.Blend2D != nil {
					stSources++
				}
				if stSources != 1 {
					diags = append(diags, GraphDiagnostic{NodeID: sNodeID, Field: fmt.Sprintf("states[%d]", si), Severity: GraphDiagError, Message: fmt.Sprintf("state %q must set exactly one of clip, blend1d, or blend2d", st.Name)})
				}
				if st.Blend1D != nil {
					validateBlend1DDiags(sNodeID, st.Blend1D, params, &diags)
				}
				if st.Blend2D != nil {
					validateBlend2DDiags(sNodeID, st.Blend2D, params, &diags)
				}
				if st.TimeScale != nil && st.TimeScale.Param != "" && params[st.TimeScale.Param] != "float" {
					diags = append(diags, GraphDiagnostic{NodeID: sNodeID, Field: "timeScale.param", Severity: GraphDiagError, Message: fmt.Sprintf("timeScale param %q is not a float parameter", st.TimeScale.Param)})
				}
				if st.TimeSeek != nil && st.TimeSeek.Param != "" && params[st.TimeSeek.Param] != "float" {
					diags = append(diags, GraphDiagnostic{NodeID: sNodeID, Field: "timeSeek.param", Severity: GraphDiagError, Message: fmt.Sprintf("timeSeek param %q is not a float parameter", st.TimeSeek.Param)})
				}
			}
			if !stateSet[m.Entry] {
				diags = append(diags, GraphDiagnostic{NodeID: lNodeID, Field: "machine.entry", Severity: GraphDiagError, Message: fmt.Sprintf("entry state %q does not exist", m.Entry)})
			}
			for ti, tr := range m.Transitions {
				edgeID := fmt.Sprintf("tr:%s:%d", l.Name, ti)
				srcNodeID := animGraphStateNodeID(l.Name, tr.From)
				if tr.From == "*" {
					srcNodeID = animGraphAnyNodeID(l.Name)
				} else if !stateSet[tr.From] {
					diags = append(diags, GraphDiagnostic{NodeID: lNodeID, EdgeID: edgeID, Field: "transition.from", Severity: GraphDiagError, Message: fmt.Sprintf("transition %d references unknown source state %q", ti, tr.From)})
				}
				if !stateSet[tr.To] {
					diags = append(diags, GraphDiagnostic{NodeID: srcNodeID, EdgeID: edgeID, Field: "transition.to", Severity: GraphDiagError, Message: fmt.Sprintf("transition %d references unknown target state %q", ti, tr.To)})
				}
				if tr.XFade < 0 || !isFiniteFloat32(tr.XFade) {
					diags = append(diags, GraphDiagnostic{NodeID: srcNodeID, EdgeID: edgeID, Field: "transition.xfade", Severity: GraphDiagError, Message: "transition xfade must be non-negative"})
				}
				if tr.ExitTime < 0 || !isFiniteFloat32(tr.ExitTime) {
					diags = append(diags, GraphDiagnostic{NodeID: srcNodeID, EdgeID: edgeID, Field: "transition.exitTime", Severity: GraphDiagError, Message: "transition exitTime must be finite and non-negative"})
				}
				if strings.TrimSpace(tr.When) != "" {
					if _, err := animclip.CompileCondition(tr.When, paramTypes); err != nil {
						diags = append(diags, GraphDiagnostic{NodeID: srcNodeID, EdgeID: edgeID, Field: "transition.when", Severity: GraphDiagError, Message: fmt.Sprintf("invalid condition %q: %v", tr.When, err)})
					}
				}
			}
		}
	}

	modNames := map[string]bool{}
	for mi, mod := range ag.Modifiers {
		mNodeID := animGraphModifierNodeID(mi)
		if mod.Name != "" {
			if modNames[mod.Name] {
				diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "name", Severity: GraphDiagError, Message: fmt.Sprintf("duplicate modifier name %q", mod.Name)})
			}
			modNames[mod.Name] = true
		}
		if mod.InfluenceParam != "" && params[mod.InfluenceParam] != "float" {
			diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "influenceParam", Severity: GraphDiagError, Message: fmt.Sprintf("influenceParam %q is not a float parameter", mod.InfluenceParam)})
		}
		if mod.LookAt != nil && mod.LookAt.Bone == "" {
			diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "lookAt.bone", Severity: GraphDiagError, Message: "lookAt modifier requires a bone"})
		}
		if mod.TwoBoneIK != nil && (mod.TwoBoneIK.Root == "" || mod.TwoBoneIK.Mid == "" || mod.TwoBoneIK.Tip == "") {
			diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "twoBoneIK", Severity: GraphDiagError, Message: "twoBoneIK requires root, mid, and tip bones"})
		}
		if mod.ChainIK != nil && (mod.ChainIK.Root == "" || mod.ChainIK.Tip == "") {
			diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "chainIK", Severity: GraphDiagError, Message: "chainIK requires root and tip bones"})
		}
		if mod.FootPlacement != nil && mod.FootPlacement.Foot == "" && len(mod.FootPlacement.Feet) == 0 {
			diags = append(diags, GraphDiagnostic{NodeID: mNodeID, Field: "footPlacement", Severity: GraphDiagError, Message: "footPlacement requires foot or feet"})
		}
	}
	if len(diags) == 0 {
		if err := ag.Validate(); err != nil {
			diags = append(diags, GraphDiagnostic{
				Severity: GraphDiagError,
				Message:  err.Error(),
			})
		}
	}
	return diags
}

func validateBlend1DDiags(nodeID string, b1 *resource.AnimGraphBlend1D, params map[string]string, diags *[]GraphDiagnostic) {
	if params[b1.Param] != "float" {
		*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: "blend1d.param", Severity: GraphDiagError, Message: fmt.Sprintf("blend1d param %q is not a float parameter", b1.Param)})
	}
	if len(b1.Samples) == 0 {
		*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: "blend1d.samples", Severity: GraphDiagError, Message: "blend1d has no samples"})
	}
	for i, s := range b1.Samples {
		if s.Clip == "" {
			*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: fmt.Sprintf("blend1d.samples[%d].clip", i), Severity: GraphDiagError, Message: fmt.Sprintf("blend1d sample %d has no clip", i)})
		}
		if i > 0 && s.At <= b1.Samples[i-1].At {
			*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: fmt.Sprintf("blend1d.samples[%d].at", i), Severity: GraphDiagError, Message: "blend1d samples must have strictly increasing positions"})
		}
	}
}

func validateBlend2DDiags(nodeID string, b2 *resource.AnimGraphBlend2D, params map[string]string, diags *[]GraphDiagnostic) {
	if params[b2.ParamX] != "float" {
		*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: "blend2d.paramX", Severity: GraphDiagError, Message: fmt.Sprintf("blend2d paramX %q is not a float parameter", b2.ParamX)})
	}
	if params[b2.ParamY] != "float" {
		*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: "blend2d.paramY", Severity: GraphDiagError, Message: fmt.Sprintf("blend2d paramY %q is not a float parameter", b2.ParamY)})
	}
	if len(b2.Samples) == 0 {
		*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: "blend2d.samples", Severity: GraphDiagError, Message: "blend2d has no samples"})
	}
	for i, s := range b2.Samples {
		if s.Clip == "" {
			*diags = append(*diags, GraphDiagnostic{NodeID: nodeID, Field: fmt.Sprintf("blend2d.samples[%d].clip", i), Severity: GraphDiagError, Message: fmt.Sprintf("blend2d sample %d has no clip", i)})
		}
	}
}

// AnimGraphGraphModel builds the data-driven NodeGraphModel for the open 3D AnimGraph.
func (e *Editor) AnimGraphGraphModel() *NodeGraphModel {
	if e == nil || e.animGraph.doc == nil {
		return nil
	}
	ag := e.animGraph.doc
	m := &NodeGraphModel{
		LayoutDir:        GraphLayoutLeftToRight,
		AllowCycles:      true,
		AllowDuplicates:  true,
		AllowSelfLoops:   false,
		Diagnostics:      validateAnimGraphDiagnostics(ag),
		ValidateWireFunc: validateAnimGraphWire,
	}

	const finalPoseID = "output:pose"
	for _, l := range ag.Root.Layers {
		lID := animGraphLayerNodeID(l.Name)
		var badges []GraphNodeBadge
		mode := l.Mode
		if mode == "" {
			mode = "override"
			if l.Add != nil {
				mode = "additive"
			}
		}
		badges = append(badges, GraphNodeBadge{Text: strings.ToUpper(mode), Tone: GraphToneNeutral})
		if l.TimeScale != nil {
			badges = append(badges, GraphNodeBadge{Text: "SCALE", Tone: GraphToneChanged})
		}
		if l.TimeSeek != nil {
			badges = append(badges, GraphNodeBadge{Text: "SEEK", Tone: GraphToneChanged})
		}
		if l.Mask != nil {
			badges = append(badges, GraphNodeBadge{Text: "MASK", Tone: GraphToneAgent})
		}

		sub := ""
		tone := GraphToneAccent
		switch {
		case l.Machine != nil:
			sub = fmt.Sprintf("Machine · %d states", len(l.Machine.States))
			tone = GraphToneAccent
		case l.OneShot != nil:
			sub = fmt.Sprintf("OneShot · %s (%s)", l.OneShot.Clip, l.OneShot.Fire)
			tone = GraphToneChanged
		case l.Clip != "":
			sub = "Clip · " + l.Clip
			tone = GraphToneAdded
		case l.Blend1D != nil:
			sub = fmt.Sprintf("Blend1D(%s) · %d", l.Blend1D.Param, len(l.Blend1D.Samples))
			tone = GraphToneAdded
		case l.Blend2D != nil:
			sub = fmt.Sprintf("Blend2D(%s,%s) · %d", l.Blend2D.ParamX, l.Blend2D.ParamY, len(l.Blend2D.Samples))
			tone = GraphToneAdded
		case l.Blend != nil:
			sub = fmt.Sprintf("Blend · %s / %s", l.Blend.A, l.Blend.B)
			tone = GraphToneAdded
		case l.Add != nil:
			sub = "Add · " + l.Add.Clip
			tone = GraphToneChanged
		}

		layerIn := []GraphPort{}
		if l.Machine != nil {
			layerIn = append(layerIn, GraphPort{ID: "states", Label: "States", Dir: GraphPortIn, Kind: "machine:" + l.Name, Multi: true})
		}
		m.Nodes = append(m.Nodes, GraphNode{
			ID:       lID,
			Title:    l.Name,
			Subtitle: sub,
			Category: "layer",
			Tone:     tone,
			W:        204,
			H:        84,
			Inputs:   layerIn,
			Outputs:  []GraphPort{{ID: "pose", Label: "Pose", Dir: GraphPortOut, Kind: "pose", Multi: true}},
			Badges:   badges,
			Entry:    l.Machine == nil,
		})

		if l.Machine != nil {
			hasAny := false
			for _, tr := range l.Machine.Transitions {
				if tr.From == "*" {
					hasAny = true
					break
				}
			}
			if hasAny {
				anyID := animGraphAnyNodeID(l.Name)
				m.Nodes = append(m.Nodes, GraphNode{
					ID:       anyID,
					Title:    "Any State",
					Subtitle: l.Name,
					Category: "any",
					Tone:     GraphToneWarning,
					W:        136,
					H:        58,
					Outputs:  []GraphPort{{ID: "out", Label: "Out", Dir: GraphPortOut, Kind: "state:" + l.Name, Multi: true}},
				})
			}

			for _, st := range l.Machine.States {
				sID := animGraphStateNodeID(l.Name, st.Name)
				var sBadges []GraphNodeBadge
				if st.Name == l.Machine.Entry {
					sBadges = append(sBadges, GraphNodeBadge{Text: "ENTRY", Tone: GraphToneAdded})
				}
				sSub := ""
				sTone := GraphToneAccent
				switch {
				case st.Clip != "":
					sSub = st.Clip
				case st.Blend1D != nil:
					sSub = fmt.Sprintf("Blend1D(%s) · %d", st.Blend1D.Param, len(st.Blend1D.Samples))
					sBadges = append(sBadges, GraphNodeBadge{Text: "1D", Tone: GraphToneChanged})
					sTone = GraphToneAdded
				case st.Blend2D != nil:
					sSub = fmt.Sprintf("Blend2D(%s,%s) · %d", st.Blend2D.ParamX, st.Blend2D.ParamY, len(st.Blend2D.Samples))
					sBadges = append(sBadges, GraphNodeBadge{Text: "2D", Tone: GraphToneChanged})
					sTone = GraphToneAdded
				}
				if st.TimeScale != nil {
					sBadges = append(sBadges, GraphNodeBadge{Text: "SCALE", Tone: GraphToneChanged})
				}
				if st.TimeSeek != nil {
					sBadges = append(sBadges, GraphNodeBadge{Text: "SEEK", Tone: GraphToneChanged})
				}
				m.Nodes = append(m.Nodes, GraphNode{
					ID:       sID,
					Title:    st.Name,
					Subtitle: sSub,
					Category: "state",
					Tone:     sTone,
					W:        188,
					H:        76,
					Inputs:   []GraphPort{{ID: "in", Label: "In", Dir: GraphPortIn, Kind: "state:" + l.Name, Multi: true}},
					Outputs:  []GraphPort{{ID: "out", Label: "Out", Dir: GraphPortOut, Kind: "state:" + l.Name, Multi: true}},
					Badges:   sBadges,
					Entry:    st.Name == l.Machine.Entry,
				})
			}

			for ti, tr := range l.Machine.Transitions {
				fromID := animGraphStateNodeID(l.Name, tr.From)
				if tr.From == "*" {
					fromID = animGraphAnyNodeID(l.Name)
				}
				toID := animGraphStateNodeID(l.Name, tr.To)
				lbl := tr.When
				if tr.ExitTime > 0 {
					et := fmt.Sprintf("exit %.2f", tr.ExitTime)
					if lbl != "" {
						lbl += " · " + et
					} else {
						lbl = et
					}
				}
				if tr.XFade > 0 {
					xf := fmt.Sprintf("%.2fs", tr.XFade)
					if lbl != "" {
						lbl += " · " + xf
					} else {
						lbl = xf
					}
				}
				invalid := m.Node(fromID) == nil || m.Node(toID) == nil
				m.Edges = append(m.Edges, GraphEdge{
					ID:       fmt.Sprintf("tr:%s:%d", l.Name, ti),
					FromNode: fromID,
					FromPort: "out",
					ToNode:   toID,
					ToPort:   "in",
					Label:    lbl,
					Dashed:   tr.From == "*",
					Invalid:  invalid,
				})
			}
			// Connect entry state (or first state) conceptually to the layer node.
			entryID := animGraphStateNodeID(l.Name, l.Machine.Entry)
			if m.Node(entryID) != nil {
				m.Edges = append(m.Edges, GraphEdge{
					ID:       "layer-entry:" + l.Name,
					FromNode: entryID,
					FromPort: "out",
					ToNode:   lID,
					ToPort:   "states",
					Dashed:   true,
					Tone:     GraphToneAdded,
				})
			}
		}
	}

	// Post-animation modifiers chain -> Final Pose output.
	prevPoseSource := ""
	for mi, mod := range ag.Modifiers {
		mID := animGraphModifierNodeID(mi)
		kind, detail := animGraphModifierSummary(mod)
		title := mod.Name
		if title == "" {
			title = kind
		}
		m.Nodes = append(m.Nodes, GraphNode{
			ID:       mID,
			Title:    title,
			Subtitle: detail,
			Category: "modifier",
			Tone:     GraphToneAgent,
			W:        192,
			H:        74,
			Inputs:   []GraphPort{{ID: "pose", Label: "Pose", Dir: GraphPortIn, Kind: "pose", Multi: true}},
			Outputs:  []GraphPort{{ID: "pose", Label: "Pose", Dir: GraphPortOut, Kind: "pose", Multi: true}},
			Badges:   []GraphNodeBadge{{Text: kind, Tone: GraphToneAgent}},
		})
		if mi == 0 {
			for _, l := range ag.Root.Layers {
				m.Edges = append(m.Edges, GraphEdge{
					ID:       "pose:" + l.Name + "->" + mID,
					FromNode: animGraphLayerNodeID(l.Name),
					FromPort: "pose",
					ToNode:   mID,
					ToPort:   "pose",
				})
			}
		} else {
			m.Edges = append(m.Edges, GraphEdge{
				ID:       "pose:" + prevPoseSource + "->" + mID,
				FromNode: prevPoseSource,
				FromPort: "pose",
				ToNode:   mID,
				ToPort:   "pose",
			})
		}
		prevPoseSource = mID
	}

	m.Nodes = append(m.Nodes, GraphNode{
		ID:       finalPoseID,
		Title:    "Final Pose",
		Subtitle: path.Base(ag.Model),
		Category: "output",
		Tone:     GraphToneAdded,
		W:        158,
		H:        64,
		Inputs:   []GraphPort{{ID: "pose", Label: "Pose", Dir: GraphPortIn, Kind: "pose", Multi: true}},
	})
	if prevPoseSource != "" {
		m.Edges = append(m.Edges, GraphEdge{
			ID:       "pose:" + prevPoseSource + "->final",
			FromNode: prevPoseSource,
			FromPort: "pose",
			ToNode:   finalPoseID,
			ToPort:   "pose",
		})
	} else {
		for _, l := range ag.Root.Layers {
			m.Edges = append(m.Edges, GraphEdge{
				ID:       "pose:" + l.Name + "->final",
				FromNode: animGraphLayerNodeID(l.Name),
				FromPort: "pose",
				ToNode:   finalPoseID,
				ToPort:   "pose",
			})
		}
	}

	ApplyGraphPositions(m, e.animGraph.positions)
	return m
}

func animGraphModifierSummary(mod resource.AnimGraphModifier) (kind, detail string) {
	switch {
	case mod.LookAt != nil:
		return "LookAt", mod.LookAt.Bone
	case mod.TwoBoneIK != nil:
		return "TwoBoneIK", mod.TwoBoneIK.Root + " → " + mod.TwoBoneIK.Tip
	case mod.ChainIK != nil:
		return "ChainIK", mod.ChainIK.Root + " → " + mod.ChainIK.Tip
	case mod.FootPlacement != nil:
		if mod.FootPlacement.Foot != "" {
			return "FootIK", mod.FootPlacement.Foot
		}
		return "FootIK", fmt.Sprintf("%d feet", len(mod.FootPlacement.Feet))
	case mod.SpringBones != nil:
		return "Spring", fmt.Sprintf("%d chains", len(mod.SpringBones.Chains))
	default:
		return "Modifier", ""
	}
}

// CommitAnimGraphNodePositions records a coalesced single-step undoable layout move and persists it to editor layout metadata.
func (e *Editor) CommitAnimGraphNodePositions(moved map[string]GraphPos) {
	if e == nil || e.animGraph.doc == nil || len(moved) == 0 {
		return
	}
	before := cloneGraphPositions(e.animGraph.positions)
	after := cloneGraphPositions(e.animGraph.positions)
	for id, pos := range moved {
		after[id] = pos
	}
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Move AnimGraph nodes",
		target: func() *map[string]GraphPos { return &e.animGraph.positions },
		key:    e.animGraphLayoutKey,
		before: before,
		after:  after,
	})
}

// AutoLayoutAnimGraph resets all node positions to the deterministic hierarchical layout as one undoable command.
func (e *Editor) AutoLayoutAnimGraph() {
	if e == nil || e.animGraph.doc == nil || e.playing {
		return
	}
	m := e.AnimGraphGraphModel()
	if m == nil {
		return
	}
	after := AutoLayoutGraph(m)
	before := cloneGraphPositions(e.animGraph.positions)
	if graphPositionsEqual(before, after) {
		return
	}
	e.History.Execute(&graphLayoutCmd{
		ed:     e,
		label:  "Auto-layout AnimGraph",
		target: func() *map[string]GraphPos { return &e.animGraph.positions },
		key:    e.animGraphLayoutKey,
		before: before,
		after:  after,
	})
}

func validateAnimGraphWire(fromNode, _, toNode, _ string) error {
	fromLayer, _, ok1 := parseAnimGraphStateNodeID(fromNode)
	toLayer, _, ok2 := parseAnimGraphStateNodeID(toNode)
	if ok1 && ok2 {
		if fromLayer != toLayer {
			return errors.New("editor: transitions can only connect states in the same machine layer")
		}
		return nil
	}
	if anyLayer, ok := strings.CutPrefix(fromNode, "any:"); ok && ok2 && anyLayer == toLayer {
		return nil
	}
	return errors.New("editor: unsupported AnimGraph wire connection")
}

func (e *Editor) connectAnimGraphWire(fromNode, _, toNode, _ string) error {
	// Wire state -> state within the same machine layer creates a transition.
	fromLayer, fromState, ok1 := parseAnimGraphStateNodeID(fromNode)
	toLayer, toState, ok2 := parseAnimGraphStateNodeID(toNode)
	if ok1 && ok2 {
		if fromLayer != toLayer {
			return errors.New("editor: transitions can only connect states in the same machine layer")
		}
		return e.AddAnimGraphTransition(fromLayer, resource.AnimGraphTransition{
			From:  fromState,
			To:    toState,
			XFade: 0.15,
		})
	}
	if anyLayer, ok := strings.CutPrefix(fromNode, "any:"); ok && ok2 && anyLayer == toLayer {
		return e.AddAnimGraphTransition(anyLayer, resource.AnimGraphTransition{
			From:  "*",
			To:    toState,
			XFade: 0.15,
		})
	}
	return errors.New("editor: unsupported AnimGraph wire connection")
}

func (e *Editor) deleteAnimGraphSelection(nodeIDs []string, edgeID string) error {
	if edgeID != "" {
		if rest, ok := strings.CutPrefix(edgeID, "tr:"); ok {
			sep := strings.LastIndexByte(rest, ':')
			if sep > 0 {
				layerName := rest[:sep]
				if idx, err := strconv.Atoi(rest[sep+1:]); err == nil {
					return e.RemoveAnimGraphTransition(layerName, idx)
				}
			}
		}
	}
	if len(nodeIDs) == 0 {
		return nil
	}
	return e.editAnimGraph("Remove AnimGraph selection", func(d *resource.AnimGraph) error {
		var (
			modIndices []int
			layerDel   = map[string]bool{}
			statesDel  = map[string]map[string]bool{}
		)
		for _, id := range nodeIDs {
			if layerName, stateName, ok := parseAnimGraphStateNodeID(id); ok {
				if statesDel[layerName] == nil {
					statesDel[layerName] = map[string]bool{}
				}
				statesDel[layerName][stateName] = true
			} else if layerName, ok := strings.CutPrefix(id, "layer:"); ok {
				layerDel[layerName] = true
			} else if idxStr, ok := strings.CutPrefix(id, "mod:"); ok {
				if idx, err := strconv.Atoi(idxStr); err == nil {
					if !slices.Contains(modIndices, idx) {
						modIndices = append(modIndices, idx)
					}
				}
			}
		}
		// Delete modifiers in descending index order.
		slices.Sort(modIndices)
		for i := len(modIndices) - 1; i >= 0; i-- {
			idx := modIndices[i]
			if idx < 0 || idx >= len(d.Modifiers) {
				return fmt.Errorf("editor: modifier index %d out of range", idx)
			}
			d.Modifiers = slices.Delete(d.Modifiers, idx, idx+1)
		}
		// Delete selected states on layers not themselves being removed.
		for layerName, names := range statesDel {
			if layerDel[layerName] {
				continue
			}
			l := findAnimGraphLayer(d, layerName)
			if l == nil || l.Machine == nil {
				continue
			}
			remaining := make([]resource.AnimGraphState, 0, len(l.Machine.States))
			for _, st := range l.Machine.States {
				if !names[st.Name] {
					remaining = append(remaining, st)
				}
			}
			if len(remaining) == 0 {
				return errors.New("editor: cannot remove the last state")
			}
			l.Machine.States = remaining
			if names[l.Machine.Entry] {
				l.Machine.Entry = remaining[0].Name
			}
			l.Machine.Transitions = slices.DeleteFunc(l.Machine.Transitions, func(tr resource.AnimGraphTransition) bool {
				return names[tr.From] || names[tr.To]
			})
		}
		// Delete selected layers while keeping at least one layer.
		if len(layerDel) > 0 {
			remaining := make([]resource.AnimGraphLayer, 0, len(d.Root.Layers))
			for _, l := range d.Root.Layers {
				if !layerDel[l.Name] {
					remaining = append(remaining, l)
				}
			}
			if len(remaining) == 0 {
				return errors.New("editor: cannot remove the last layer")
			}
			d.Root.Layers = remaining
		}
		return nil
	})
}

// AnimGraphPanelView renders the 3D AnimGraph visual editor panel (graph canvas, blend-space scatter plot,
// parameters, properties, and live diagnostics) whenever a *.animgraph.yaml document is open.
func AnimGraphPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.AnimGraphOpen()
		},
		Then: func(cx *core.Scope) core.Node {
			return animGraphPanel(cx, ed, rev)
		},
	}
}

func animGraphPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := ed.Palette(cx)
		header := core.View{
			TestID: "animgraph-header",
			Style: core.Style{
				Height:         core.Pt(40),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(0, 12),
				Gap:            8,
				Background:     p.Panel,
				Borders:        core.Edges{Bottom: 1},
				BorderColor:    p.Line,
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{
							TestID: "animgraph-title",
							ContentFunc: func() string {
								_ = rev.Get()
								if sp := ed.AnimGraphPath(); sp != "" {
									return path.Base(strings.ReplaceAll(sp, `\`, "/"))
								}
								if ed.animGraph.doc != nil && ed.animGraph.doc.Name != "" {
									return ed.animGraph.doc.Name
								}
								return "animgraph.yaml"
							},
							Style: core.Style{FontSize: 13, FontWeight: 600, Color: p.TextPrimary},
						},
						core.Text{
							TestID: "animgraph-meta",
							ContentFunc: func() string {
								_ = rev.Get()
								if ed.animGraph.doc == nil {
									return ""
								}
								return ed.T("animGraph.meta",
									l10n.Param("layers", len(ed.animGraph.doc.Root.Layers)),
									l10n.Param("params", len(ed.animGraph.doc.Params)),
								)
							},
							Style: core.Style{FontSize: 12, Color: p.TextFaint},
						},
						core.Show{
							When: func() bool {
								_ = rev.Get()
								return ed.AnimGraphDirty()
							},
							Then: func(cx *core.Scope) core.Node {
								curPal := ed.Palette(cx)
								return core.View{
									TestID: "animgraph-dirty-dot",
									Style:  core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, Background: curPal.Changed.Fg},
								}
							},
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						specButton(p, "animgraph-add-state", func() string { return ed.T("animGraph.addState") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.animGraphTargetMachineLayer() == nil
						}, func() {
							ed.addDefaultAnimGraphState()
						}),
						specButton(p, "animgraph-add-layer", func() string { return ed.T("animGraph.addLayer") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing() || ed.animGraph.doc == nil
						}, func() {
							ed.addDefaultAnimGraphLayer()
						}),
						specButton(p, "animgraph-save", func() string { return ed.T("nodeGraph.save") }, true, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.SaveAnimGraph())
						}),
						specButton(p, "animgraph-close", func() string { return ed.T("nodeGraph.close") }, false, func() bool {
							_ = rev.Get()
							return ed.Playing()
						}, func() {
							ed.report(ed.CloseAnimGraph())
						}),
					},
				},
			},
		}

		graphPane := nodeGraphCanvasView(cx, ed, rev, nodeGraphViewConfig{
			TestIDPrefix:  "animgraph",
			Canvas:        func() *NodeGraphCanvas { return ed.ensureAnimGraphCanvas() },
			Model:         func() *NodeGraphModel { return ed.AnimGraphGraphModel() },
			OnCommitDrag:  ed.CommitAnimGraphNodePositions,
			OnConnectWire: ed.connectAnimGraphWire,
			OnDelete:      ed.deleteAnimGraphSelection,
			OnAutoLayout:  ed.AutoLayoutAnimGraph,
		})

		sidebar := animGraphSidebar(cx, ed, rev, p)

		return core.View{
			TestID: "animgraph-panel",
			Style: dockedStyle(cx, core.Style{
				Height:      core.Pt(404),
				Background:  p.Bg,
				Borders:     core.Edges{Top: 1},
				BorderColor: p.Line,
			}),
			Children: []core.Node{
				header,
				core.View{
					Style: core.Style{
						Direction: core.Row,
						FlexGrow:  1,
						FlexBasis: core.Pt(0),
						Overflow:  core.Hidden,
					},
					Children: []core.Node{
						graphPane,
						sidebar,
					},
				},
			},
		}
	})
}

func (e *Editor) animGraphTargetMachineLayer() *resource.AnimGraphLayer {
	if e == nil || e.animGraph.doc == nil {
		return nil
	}
	if e.animGraph.canvas != nil {
		selID := e.animGraph.canvas.PrimarySelectedNode()
		if layerName, _, ok := parseAnimGraphStateNodeID(selID); ok {
			if l := findAnimGraphLayer(e.animGraph.doc, layerName); l != nil && l.Machine != nil {
				return l
			}
		} else if layerName, ok := strings.CutPrefix(selID, "layer:"); ok {
			if l := findAnimGraphLayer(e.animGraph.doc, layerName); l != nil && l.Machine != nil {
				return l
			}
		}
	}
	for i := range e.animGraph.doc.Root.Layers {
		if e.animGraph.doc.Root.Layers[i].Machine != nil {
			return &e.animGraph.doc.Root.Layers[i]
		}
	}
	return nil
}

func (e *Editor) addDefaultAnimGraphState() {
	l := e.animGraphTargetMachineLayer()
	if l == nil || l.Machine == nil {
		return
	}
	used := make(map[string]bool, len(l.Machine.States))
	for _, st := range l.Machine.States {
		used[st.Name] = true
	}
	for n := len(l.Machine.States) + 1; ; n++ {
		name := fmt.Sprintf("state_%d", n)
		if !used[name] {
			e.report(e.AddAnimGraphState(l.Name, resource.AnimGraphState{Name: name, Clip: "idle"}))
			return
		}
	}
}

func (e *Editor) addDefaultAnimGraphLayer() {
	if e.animGraph.doc == nil {
		return
	}
	used := make(map[string]bool, len(e.animGraph.doc.Root.Layers))
	for _, l := range e.animGraph.doc.Root.Layers {
		used[l.Name] = true
	}
	for n := len(e.animGraph.doc.Root.Layers) + 1; ; n++ {
		name := fmt.Sprintf("layer_%d", n)
		if !used[name] {
			e.report(e.AddAnimGraphLayer(resource.AnimGraphLayer{Name: name, Clip: "idle"}))
			return
		}
	}
}

func animGraphSidebar(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], p theme.Palette) core.Node {
	// Stable blend-space plot mount keyed only by selected blend target ID and kind so rev updates during drag never remount the view or clear plotSize.
	blendKey := core.NewMemo(cx, func() string {
		_ = rev.Get()
		ag := ed.animGraph.doc
		if ag == nil {
			return ""
		}
		selID := ed.ensureAnimGraphCanvas().PrimarySelectedNode()
		b1, b2 := resolveAnimGraphBlendTarget(ag, selID)
		switch {
		case b1 != nil:
			return "1d:" + selID
		case b2 != nil:
			return "2d:" + selID
		default:
			return ""
		}
	})

	blendSection := core.Dynamic(func(cx *core.Scope) core.Node {
		key := blendKey.Get()
		if key == "" {
			return nil
		}
		is1D := strings.HasPrefix(key, "1d:")
		nodeID := key[3:]
		curPal := ed.Palette(cx)
		return core.View{
			Style: core.Style{Gap: 6},
			Children: []core.Node{
				specSectionLabel(curPal, ed.T("animGraph.blendSpace")),
				animGraphBlendPlotView(cx, ed, rev, nodeID, is1D),
			},
		}
	})

	inspector := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		curPal := ed.Palette(cx)
		ag := ed.animGraph.doc
		if ag == nil {
			return nil
		}
		selID := ed.ensureAnimGraphCanvas().PrimarySelectedNode()
		var sections []core.Node

		// Selected state or layer quick summary & actions.
		if layerName, stateName, ok := parseAnimGraphStateNodeID(selID); ok {
			sections = append(sections,
				specSectionLabel(curPal, ed.T("animGraph.selectedState")),
				core.Text{
					TestID:  "animgraph-selected-name",
					Content: layerName + " / " + stateName,
					Style:   core.Style{FontSize: 12, FontWeight: 600, Color: curPal.TextPrimary},
				},
				specButton(curPal, "animgraph-set-entry", func() string { return ed.T("animGraph.setEntry") }, false, func() bool {
					return ed.Playing()
				}, func() {
					ed.report(ed.SetAnimGraphEntryState(layerName, stateName))
				}),
			)
		} else if layerName, ok := strings.CutPrefix(selID, "layer:"); ok {
			sections = append(sections,
				specSectionLabel(curPal, ed.T("animGraph.selectedLayer")),
				core.Text{
					TestID:  "animgraph-selected-name",
					Content: layerName,
					Style:   core.Style{FontSize: 12, FontWeight: 600, Color: curPal.TextPrimary},
				},
			)
		}

		// Parameters list.
		sections = append(sections, specSectionLabel(curPal, ed.T("animGraph.params")))
		if len(ag.Params) == 0 {
			sections = append(sections, core.Text{
				Content: ed.T("animGraph.noParams"),
				Style:   core.Style{FontSize: 11.5, Color: curPal.TextFaint},
			})
		} else {
			for _, prm := range ag.Params {
				sections = append(sections, core.View{
					Style: core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Padding:      core.Symmetric(4, 6),
						CornerRadius: 6,
						Background:   curPal.Raised,
						Gap:          6,
					},
					Children: []core.Node{
						core.Text{Content: prm.Name, Style: core.Style{FlexGrow: 1, FontSize: 11.5, FontWeight: 600, Color: curPal.TextPrimary}},
						core.Text{Content: prm.Type, Style: core.Style{FontSize: 11, FontFamily: core.FontMonospace, Color: curPal.TextMuted}},
					},
				})
			}
		}

		// Live diagnostics list.
		diags := ed.AnimGraphDiagnostics()
		if len(diags) > 0 {
			sections = append(sections, specSectionLabel(curPal, ed.T("nodeGraph.diagnostics")))
			for i, dg := range diags {
				target := dg.NodeID
				col := curPal.Warning.Fg
				if dg.Severity == GraphDiagError {
					col = curPal.Removed.Fg
				}
				sections = append(sections, core.View{
					TestID: fmt.Sprintf("animgraph-diag-%d", i),
					Role:   core.RoleButton,
					OnPress: func(core.PressEvent) {
						if target != "" {
							ed.ensureAnimGraphCanvas().SelectNode(target)
							ed.notify()
						}
					},
					Style: core.Style{
						Padding:      core.Symmetric(4, 6),
						CornerRadius: 6,
						Background:   curPal.Raised,
					},
					Children: []core.Node{
						core.Text{Content: dg.Message, Style: core.Style{FontSize: 11, Color: col}},
					},
				})
			}
		}

		return core.View{Style: core.Style{Gap: 8}, Children: sections}
	})

	return core.View{
		TestID: "animgraph-sidebar",
		Style: core.Style{
			Width:       core.Pt(300),
			Padding:     core.All(10),
			Background:  p.Panel,
			Borders:     core.Edges{Left: 1},
			BorderColor: p.Line,
		},
		Children: []core.Node{
			ui.ScrollView{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Gap: 8},
						Children: []core.Node{blendSection, inspector},
					},
				},
			},
		},
	}
}

func animGraphBlendPlotView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], nodeID string, is1D bool) core.Node {
	plotRev := core.NewSignal(cx, uint64(0))
	bumpPlot := func() {
		plotRev.Set(plotRev.GetUntracked() + 1)
	}
	return core.View{
		TestID: "animgraph-blend-plot",
		Style: core.Style{
			Height:       core.Pt(124),
			CornerRadius: 8,
			Background:   ed.Palette(cx).Viewport,
			BorderWidth:  1,
			BorderColor:  ed.Palette(cx).LineRaised,
			Overflow:     core.Hidden,
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if ed.Playing() || ev.Button != core.MouseButtonLeft || ed.animGraph.doc == nil {
				return
			}
			b1, b2 := resolveAnimGraphBlendTarget(ed.animGraph.doc, nodeID)
			w, h := float32(ed.animGraph.blendPlotSize.Width), float32(ed.animGraph.blendPlotSize.Height)
			if w <= 16 || h <= 16 {
				return
			}
			mx, my := float32(ev.Position.X), float32(ev.Position.Y)
			if is1D && b1 != nil {
				minV, maxV := blend1DRange(b1)
				for i, s := range b1.Samples {
					if !isFiniteFloat32(s.At) {
						continue
					}
					sx := 14 + (s.At-minV)/max(maxV-minV, 1e-4)*(w-28)
					sy := h / 2
					if math.Hypot(float64(mx-sx), float64(my-sy)) <= 10 {
						if err := ed.BeginAnimGraphBlendDrag(nodeID, i); err == nil {
							bumpPlot()
						}
						return
					}
				}
			} else if b2 != nil {
				minX, maxX, minY, maxY := blend2DRange(b2)
				for i, s := range b2.Samples {
					if !isFiniteFloat32(s.X) || !isFiniteFloat32(s.Y) {
						continue
					}
					sx := 14 + (s.X-minX)/max(maxX-minX, 1e-4)*(w-28)
					sy := h - 14 - (s.Y-minY)/max(maxY-minY, 1e-4)*(h-28)
					if math.Hypot(float64(mx-sx), float64(my-sy)) <= 10 {
						if err := ed.BeginAnimGraphBlendDrag(nodeID, i); err == nil {
							bumpPlot()
						}
						return
					}
				}
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if !ed.animGraph.blendDrag.active || ed.animGraph.doc == nil {
				return
			}
			if ev.PressedButton == core.MouseButtonNone {
				_ = ed.EndAnimGraphBlendDrag()
				bumpPlot()
				return
			}
			w, h := float32(ed.animGraph.blendPlotSize.Width), float32(ed.animGraph.blendPlotSize.Height)
			if w <= 28 || h <= 28 {
				return
			}
			mx, my := float32(ev.Position.X), float32(ev.Position.Y)
			bd := ed.animGraph.blendDrag
			if is1D {
				nx := bd.minX + (mx-14)/(w-28)*(bd.maxX-bd.minX)
				_ = ed.UpdateAnimGraphBlendDrag(nx, 0)
			} else {
				nx := bd.minX + (mx-14)/(w-28)*(bd.maxX-bd.minX)
				ny := bd.minY + (h-14-my)/(h-28)*(bd.maxY-bd.minY)
				_ = ed.UpdateAnimGraphBlendDrag(nx, ny)
			}
			bumpPlot()
		},
		OnMouseUp: func(core.MouseButtonEvent) {
			if ed.animGraph.blendDrag.active {
				_ = ed.EndAnimGraphBlendDrag()
				bumpPlot()
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_ = rev.Get()
					_ = plotRev.Get()
					return ed.animGraph.blendDrag.active
				},
				Then: func(cx *core.Scope) core.Node {
					cx.OnKey("escape", func() {
						if ed.CancelAnimGraphBlendDrag() {
							bumpPlot()
							ed.notify()
						}
					})
					return core.View{PointerEvents: core.PointerEventsNone}
				},
			},
			core.Canvas{
				TestID: "animgraph-blend-plot-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = rev.Get()
					_ = plotRev.Get()
					ed.animGraph.blendPlotSize = size
					drawAnimGraphBlendPlot(d, size, ed.Palette(cx), ed.animGraph.doc, nodeID, ed.animGraph.blendDrag)
				},
			},
		},
	}
}

func blend1DRange(b1 *resource.AnimGraphBlend1D) (float32, float32) {
	minV, maxV := float32(0), float32(1)
	found := false
	for _, s := range b1.Samples {
		if !isFiniteFloat32(s.At) {
			continue
		}
		if !found {
			minV, maxV = s.At, s.At
			found = true
			continue
		}
		minV = min(minV, s.At)
		maxV = max(maxV, s.At)
	}
	if found && maxV-minV < 1e-3 {
		minV -= 1
		maxV += 1
	}
	return minV, maxV
}

func blend2DRange(b2 *resource.AnimGraphBlend2D) (float32, float32, float32, float32) {
	minX, maxX, minY, maxY := float32(-1), float32(1), float32(-1), float32(1)
	found := false
	for _, s := range b2.Samples {
		if !isFiniteFloat32(s.X) || !isFiniteFloat32(s.Y) {
			continue
		}
		if !found {
			minX, maxX = s.X, s.X
			minY, maxY = s.Y, s.Y
			found = true
			continue
		}
		minX = min(minX, s.X)
		maxX = max(maxX, s.X)
		minY = min(minY, s.Y)
		maxY = max(maxY, s.Y)
	}
	if found {
		if maxX-minX < 1e-3 {
			minX -= 1
			maxX += 1
		}
		if maxY-minY < 1e-3 {
			minY -= 1
			maxY += 1
		}
	}
	return minX, maxX, minY, maxY
}

func drawAnimGraphBlendPlot(d *core.Drawing, size core.Size, p theme.Palette, ag *resource.AnimGraph, nodeID string, drag animGraphBlendDrag) {
	w, h := float32(size.Width), float32(size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	d.SetFillColor(p.Viewport).FillRect(0, 0, w, h)
	labelFont := core.Font{Size: 10}
	b1, b2 := resolveAnimGraphBlendTarget(ag, nodeID)
	if b1 != nil {
		midY := h / 2
		d.SetStrokeColor(p.LineRaised).SetLineWidth(1.5).BeginPath().MoveTo(14, midY).LineTo(w-14, midY).Stroke()
		minV, maxV := blend1DRange(b1)
		if drag.active && drag.targetNodeID == nodeID && drag.maxX > drag.minX {
			minV, maxV = drag.minX, drag.maxX
		}
		for _, s := range b1.Samples {
			if !isFiniteFloat32(s.At) {
				continue
			}
			sx := 14 + (s.At-minV)/max(maxV-minV, 1e-4)*(w-28)
			d.SetFillColor(p.Accent.Fg).BeginPath().Arc(sx, midY, 5, 0, float32(2*math.Pi), false).Fill()
			d.SetFillColor(p.TextMuted).FillText(truncateGraphText(s.Clip, 10), sx-12, midY-10, labelFont)
		}
		return
	}
	if b2 != nil {
		// Crosshair axes.
		d.SetStrokeColor(p.Line).SetLineWidth(1).BeginPath().MoveTo(14, h/2).LineTo(w-14, h/2).MoveTo(w/2, 14).LineTo(w/2, h-14).Stroke()
		minX, maxX, minY, maxY := blend2DRange(b2)
		if drag.active && drag.targetNodeID == nodeID && drag.maxX > drag.minX && drag.maxY > drag.minY {
			minX, maxX, minY, maxY = drag.minX, drag.maxX, drag.minY, drag.maxY
		}
		for _, s := range b2.Samples {
			if !isFiniteFloat32(s.X) || !isFiniteFloat32(s.Y) {
				continue
			}
			sx := 14 + (s.X-minX)/max(maxX-minX, 1e-4)*(w-28)
			sy := h - 14 - (s.Y-minY)/max(maxY-minY, 1e-4)*(h-28)
			d.SetFillColor(p.Added.Fg).BeginPath().Arc(sx, sy, 5, 0, float32(2*math.Pi), false).Fill()
			d.SetFillColor(p.TextMuted).FillText(truncateGraphText(s.Clip, 10), sx+7, sy+4, labelFont)
		}
	}
}

// animGraphCmd applies and undoes 3D AnimGraph edits.
type animGraphCmd struct {
	ed                    *Editor
	label                 string
	before, after         *resource.AnimGraph
	beforeMeta, afterMeta *animGraphMeta
	beforeSaved           []byte
	afterSaved            []byte
	beforePos, afterPos   map[string]GraphPos
}

func (c *animGraphCmd) Label() string { return c.label }
func (c *animGraphCmd) Do()           { c.apply(c.after, c.afterMeta, c.afterSaved, c.afterPos) }
func (c *animGraphCmd) Undo()         { c.apply(c.before, c.beforeMeta, c.beforeSaved, c.beforePos) }

func (c *animGraphCmd) apply(doc *resource.AnimGraph, meta *animGraphMeta, saved []byte, pos map[string]GraphPos) {
	e := c.ed
	e.animGraph.doc = cloneAnimGraph(doc)
	if meta != nil {
		e.animGraph.meta = *meta
		e.animGraph.saved = slices.Clone(saved)
	}
	if pos != nil || meta != nil {
		e.animGraph.positions = cloneGraphPositions(pos)
	}
	e.updateAnimGraphDirty()
	if e.animGraph.canvas != nil {
		e.animGraph.canvas.PruneSelection(e.AnimGraphGraphModel())
	}
	e.Status = c.label
}

func cloneAnimGraph(src *resource.AnimGraph) *resource.AnimGraph {
	if src == nil {
		return nil
	}
	out := *src
	if src.Params != nil {
		out.Params = slices.Clone(src.Params)
	}
	if src.Root.Layers != nil {
		out.Root.Layers = make([]resource.AnimGraphLayer, len(src.Root.Layers))
		for i, l := range src.Root.Layers {
			out.Root.Layers[i] = cloneAnimGraphLayer(l)
		}
	}
	if src.Modifiers != nil {
		out.Modifiers = make([]resource.AnimGraphModifier, len(src.Modifiers))
		for i, m := range src.Modifiers {
			out.Modifiers[i] = cloneAnimGraphModifier(m)
		}
	}
	return &out
}

func cloneAnimGraphLayer(src resource.AnimGraphLayer) resource.AnimGraphLayer {
	out := src
	if src.Loop != nil {
		v := *src.Loop
		out.Loop = &v
	}
	if src.Weight != nil {
		v := *src.Weight
		out.Weight = &v
	}
	if src.Machine != nil {
		m := *src.Machine
		if src.Machine.States != nil {
			m.States = make([]resource.AnimGraphState, len(src.Machine.States))
			for i, st := range src.Machine.States {
				m.States[i] = cloneAnimGraphState(st)
			}
		}
		if src.Machine.Transitions != nil {
			m.Transitions = slices.Clone(src.Machine.Transitions)
		}
		out.Machine = &m
	}
	if src.OneShot != nil {
		v := *src.OneShot
		out.OneShot = &v
	}
	if src.Blend1D != nil {
		out.Blend1D = cloneAnimGraphBlend1D(src.Blend1D)
	}
	if src.Blend2D != nil {
		out.Blend2D = cloneAnimGraphBlend2D(src.Blend2D)
	}
	if src.Blend != nil {
		v := *src.Blend
		if src.Blend.Weight != nil {
			w := *src.Blend.Weight
			v.Weight = &w
		}
		if src.Blend.Loop != nil {
			lp := *src.Blend.Loop
			v.Loop = &lp
		}
		out.Blend = &v
	}
	if src.Add != nil {
		v := *src.Add
		if src.Add.Amount != nil {
			a := *src.Add.Amount
			v.Amount = &a
		}
		if src.Add.Loop != nil {
			lp := *src.Add.Loop
			v.Loop = &lp
		}
		out.Add = &v
	}
	if src.TimeScale != nil {
		out.TimeScale = cloneAnimGraphTimeScale(src.TimeScale)
	}
	if src.TimeSeek != nil {
		out.TimeSeek = cloneAnimGraphTimeSeek(src.TimeSeek)
	}
	if src.Mask != nil {
		v := *src.Mask
		if src.Mask.Bones != nil {
			v.Bones = slices.Clone(src.Mask.Bones)
		}
		out.Mask = &v
	}
	return out
}

func cloneAnimGraphState(src resource.AnimGraphState) resource.AnimGraphState {
	out := src
	if src.Loop != nil {
		v := *src.Loop
		out.Loop = &v
	}
	if src.Blend1D != nil {
		out.Blend1D = cloneAnimGraphBlend1D(src.Blend1D)
	}
	if src.Blend2D != nil {
		out.Blend2D = cloneAnimGraphBlend2D(src.Blend2D)
	}
	if src.TimeScale != nil {
		out.TimeScale = cloneAnimGraphTimeScale(src.TimeScale)
	}
	if src.TimeSeek != nil {
		out.TimeSeek = cloneAnimGraphTimeSeek(src.TimeSeek)
	}
	return out
}

func cloneAnimGraphBlend1D(src *resource.AnimGraphBlend1D) *resource.AnimGraphBlend1D {
	if src == nil {
		return nil
	}
	v := *src
	if src.Samples != nil {
		v.Samples = slices.Clone(src.Samples)
	}
	return &v
}

func cloneAnimGraphBlend2D(src *resource.AnimGraphBlend2D) *resource.AnimGraphBlend2D {
	if src == nil {
		return nil
	}
	v := *src
	if src.Samples != nil {
		v.Samples = slices.Clone(src.Samples)
	}
	return &v
}

func cloneAnimGraphTimeScale(src *resource.AnimGraphTimeScale) *resource.AnimGraphTimeScale {
	if src == nil {
		return nil
	}
	v := *src
	if src.Scale != nil {
		s := *src.Scale
		v.Scale = &s
	}
	return &v
}

func cloneAnimGraphTimeSeek(src *resource.AnimGraphTimeSeek) *resource.AnimGraphTimeSeek {
	if src == nil {
		return nil
	}
	v := *src
	if src.Time != nil {
		t := *src.Time
		v.Time = &t
	}
	return &v
}

func cloneAnimGraphModifier(src resource.AnimGraphModifier) resource.AnimGraphModifier {
	out := src
	if src.Influence != nil {
		v := *src.Influence
		out.Influence = &v
	}
	if src.LookAt != nil {
		v := *src.LookAt
		v.Forward = slices.Clone(src.LookAt.Forward)
		v.Up = slices.Clone(src.LookAt.Up)
		out.LookAt = &v
	}
	if src.TwoBoneIK != nil {
		v := *src.TwoBoneIK
		out.TwoBoneIK = &v
	}
	if src.ChainIK != nil {
		v := *src.ChainIK
		if src.ChainIK.Limits != nil {
			v.Limits = make([]resource.AnimGraphJointLimit, len(src.ChainIK.Limits))
			for i, lim := range src.ChainIK.Limits {
				lim.Axis = slices.Clone(lim.Axis)
				v.Limits[i] = lim
			}
		}
		out.ChainIK = &v
	}
	if src.FootPlacement != nil {
		v := *src.FootPlacement
		v.Feet = slices.Clone(src.FootPlacement.Feet)
		v.Up = slices.Clone(src.FootPlacement.Up)
		out.FootPlacement = &v
	}
	if src.SpringBones != nil {
		v := *src.SpringBones
		v.Wind = slices.Clone(src.SpringBones.Wind)
		if src.SpringBones.Chains != nil {
			v.Chains = make([]resource.AnimGraphSpringChain, len(src.SpringBones.Chains))
			for i, ch := range src.SpringBones.Chains {
				ch.Gravity = slices.Clone(ch.Gravity)
				ch.RotationAxis = slices.Clone(ch.RotationAxis)
				ch.ColliderGroups = slices.Clone(ch.ColliderGroups)
				if ch.Joints != nil {
					ch.Joints = make([]resource.AnimGraphSpringJoint, len(ch.Joints))
					for j, jt := range src.SpringBones.Chains[i].Joints {
						if jt.Stiffness != nil {
							s := *jt.Stiffness
							jt.Stiffness = &s
						}
						if jt.Drag != nil {
							d := *jt.Drag
							jt.Drag = &d
						}
						if jt.Radius != nil {
							r := *jt.Radius
							jt.Radius = &r
						}
						jt.Gravity = slices.Clone(jt.Gravity)
						jt.RotationAxis = slices.Clone(jt.RotationAxis)
						ch.Joints[j] = jt
					}
				}
				v.Chains[i] = ch
			}
		}
		if src.SpringBones.Colliders != nil {
			v.Colliders = make([]resource.AnimGraphSpringCollider, len(src.SpringBones.Colliders))
			for i, col := range src.SpringBones.Colliders {
				if col.Sphere != nil {
					s := *col.Sphere
					s.Offset = slices.Clone(s.Offset)
					col.Sphere = &s
				}
				if col.Capsule != nil {
					cp := *col.Capsule
					cp.Offset = slices.Clone(cp.Offset)
					cp.Tail = slices.Clone(cp.Tail)
					col.Capsule = &cp
				}
				if col.Plane != nil {
					pl := *col.Plane
					pl.Offset = slices.Clone(pl.Offset)
					pl.Normal = slices.Clone(pl.Normal)
					col.Plane = &pl
				}
				v.Colliders[i] = col
			}
		}
		out.SpringBones = &v
	}
	return out
}
