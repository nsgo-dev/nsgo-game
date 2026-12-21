package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// DataLayerState is the runtime activation state of a scene data layer.
type DataLayerState string

const (
	// DataLayerUnloaded means objects belonging to the layer are not instanced in the running scene.
	DataLayerUnloaded DataLayerState = "unloaded"
	// DataLayerLoaded means objects belonging to the layer are instanced in memory but neither simulated nor drawn.
	DataLayerLoaded DataLayerState = "loaded"
	// DataLayerActive means objects belonging to the layer are instanced, simulated, and drawn.
	DataLayerActive DataLayerState = "active"
)

func (s DataLayerState) valid() bool {
	return s == DataLayerUnloaded || s == DataLayerLoaded || s == DataLayerActive
}

func (s DataLayerState) rank() int {
	switch s {
	case DataLayerUnloaded:
		return 0
	case DataLayerLoaded:
		return 1
	case DataLayerActive:
		return 2
	default:
		return 2
	}
}

func minDataLayerState(a, b DataLayerState) DataLayerState {
	if a.rank() <= b.rank() {
		return a
	}
	return b
}

// DataLayerDoc declares a named data layer in SceneDoc.DataLayers that groups
// objects to load, pause, and activate together at run time (for example night
// props, a quest stage, or a destroyed town), optionally backed by an external
// peer sub-level file (File) composed in shared world space without ID
// prefixing, or marks editor-only layers that are excluded from partitioned
// build output.
type DataLayerDoc struct {
	// Name uniquely identifies the data layer within the scene.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// State is the layer's initial runtime state: "unloaded", "loaded", or "active". Empty defaults to "active".
	State DataLayerState `yaml:"state,omitempty" schema:"enum=unloaded|loaded|active"`
	// Parent optionally names another data layer in this scene; the layer's effective state is the lower of its own state and its parent's effective state.
	Parent string `yaml:"parent,omitempty"`
	// EditorOnly marks objects belonging to this layer as editor-only; PartitionScene omits them from build output.
	EditorOnly bool `yaml:"editorOnly,omitempty"`
	// File optionally names a peer sub-level scene file (such as "levels/level_lighting.scene.yaml" or "levels/level_geo.layer.yaml") by its slash-separated path relative to the project root. Resolve loads it and composes its layers, objects (assigned to this data layer in shared world space without ID prefixing), and connections into the parent scene.
	File string `yaml:"file,omitempty"`
}

// EffectiveState returns State, defaulting to DataLayerActive when empty.
func (d *DataLayerDoc) EffectiveState() DataLayerState {
	if d == nil || d.State == "" {
		return DataLayerActive
	}
	return d.State
}

func cloneDataLayers(dls []DataLayerDoc) []DataLayerDoc {
	if dls == nil {
		return nil
	}
	return slices.Clone(dls)
}

func mergeInheritedDataLayers(base, own []DataLayerDoc) []DataLayerDoc {
	out := cloneDataLayers(base)
	for _, dl := range own {
		idx := slices.IndexFunc(out, func(existing DataLayerDoc) bool { return existing.Name == dl.Name })
		if idx >= 0 {
			out[idx] = dl
		} else {
			out = append(out, dl)
		}
	}
	return out
}

func validatePartitionDoc(p *Partition) error {
	if p == nil {
		return nil
	}
	base := []string{"partition"}
	if !(p.CellSize > 0) || math.IsInf(p.CellSize, 0) {
		return fieldErr(at(base, "cellSize"), "sceneformat: partition cellSize must be a positive finite number, got %v", p.CellSize)
	}
	if p.LoadRadius <= 0 {
		return fieldErr(at(base, "loadRadius"), "sceneformat: partition loadRadius must be positive, got %d", p.LoadRadius)
	}
	if p.UnloadRadius < p.LoadRadius {
		return fieldErr(at(base, "unloadRadius"), "sceneformat: partition unloadRadius %d is smaller than loadRadius %d", p.UnloadRadius, p.LoadRadius)
	}
	if p.Plane != "" && p.Plane != PartitionPlaneXY && p.Plane != PartitionPlaneXZ {
		return fieldErr(at(base, "plane"), "sceneformat: partition plane %q must be %q or %q", p.Plane, PartitionPlaneXY, PartitionPlaneXZ)
	}
	if p.MaxObjectsPerCell < 0 {
		return fieldErr(at(base, "maxObjectsPerCell"), "sceneformat: partition maxObjectsPerCell must not be negative, got %d", p.MaxObjectsPerCell)
	}
	seen := make(map[string]struct{}, len(p.Grids))
	for i, g := range p.Grids {
		gp := at(base, "grids", strconv.Itoa(i))
		if g.Name == "" {
			return fieldErr(at(gp, "name"), "sceneformat: partition grid %d has an empty name", i)
		}
		if g.Name == "default" {
			return fieldErr(at(gp, "name"), "sceneformat: partition grid name %q is reserved for the primary grid", g.Name)
		}
		if !validPartitionGridName(g.Name) {
			return fieldErr(at(gp, "name"), "sceneformat: partition grid name %q must be a single path-safe segment without separators or whitespace", g.Name)
		}
		if _, dup := seen[g.Name]; dup {
			return fieldErr(at(gp, "name"), "sceneformat: duplicate partition grid name %q", g.Name)
		}
		seen[g.Name] = struct{}{}
		if !(g.CellSize > 0) || math.IsInf(g.CellSize, 0) {
			return fieldErr(at(gp, "cellSize"), "sceneformat: partition grid %q cellSize must be a positive finite number, got %v", g.Name, g.CellSize)
		}
		if g.LoadRadius <= 0 {
			return fieldErr(at(gp, "loadRadius"), "sceneformat: partition grid %q loadRadius must be positive, got %d", g.Name, g.LoadRadius)
		}
		if g.UnloadRadius < g.LoadRadius {
			return fieldErr(at(gp, "unloadRadius"), "sceneformat: partition grid %q unloadRadius %d is smaller than loadRadius %d", g.Name, g.UnloadRadius, g.LoadRadius)
		}
		if g.MaxObjectsPerCell < 0 {
			return fieldErr(at(gp, "maxObjectsPerCell"), "sceneformat: partition grid %q maxObjectsPerCell must not be negative, got %d", g.Name, g.MaxObjectsPerCell)
		}
	}
	return nil
}

func partitionGridNames(p *Partition) map[string]struct{} {
	if p == nil || len(p.Grids) == 0 {
		return nil
	}
	names := make(map[string]struct{}, len(p.Grids))
	for _, g := range p.Grids {
		names[g.Name] = struct{}{}
	}
	return names
}

func validateDataLayersDoc(dls []DataLayerDoc, checkParents bool) (map[string]struct{}, error) {
	if len(dls) == 0 {
		return nil, nil
	}
	names := make(map[string]struct{}, len(dls))
	parentOf := make(map[string]string, len(dls))
	indexOf := make(map[string]int, len(dls))
	seenFiles := make(map[string]string, len(dls))
	for i := range dls {
		dl := &dls[i]
		dp := []string{"dataLayers", strconv.Itoa(i)}
		if dl.Name == "" {
			return nil, fieldErr(at(dp, "name"), "sceneformat: dataLayers[%d] has an empty name", i)
		}
		if _, dup := names[dl.Name]; dup {
			return nil, fieldErr(at(dp, "name"), "sceneformat: duplicate data layer name %q", dl.Name)
		}
		names[dl.Name] = struct{}{}
		indexOf[dl.Name] = i
		if dl.State != "" && !dl.State.valid() {
			return nil, fieldErr(at(dp, "state"), "sceneformat: data layer %q has invalid state %q (want %q, %q or %q)", dl.Name, dl.State, DataLayerUnloaded, DataLayerLoaded, DataLayerActive)
		}
		if dl.Parent != "" {
			if dl.Parent == dl.Name {
				return nil, fieldErr(at(dp, "parent"), "sceneformat: data layer %q cannot be its own parent", dl.Name)
			}
			parentOf[dl.Name] = dl.Parent
		}
		if dl.File != "" {
			if !validFilePath(dl.File) {
				return nil, fieldErr(at(dp, "file"), "sceneformat: data layer %q file %q must be a slash-separated path relative to the project root", dl.Name, dl.File)
			}
			if prev, dup := seenFiles[dl.File]; dup {
				return nil, fieldErr(at(dp, "file"), "sceneformat: data layer %q references file %q already used by data layer %q", dl.Name, dl.File, prev)
			}
			seenFiles[dl.File] = dl.Name
		}
	}
	if checkParents {
		for i := range dls {
			dl := &dls[i]
			if dl.Parent == "" {
				continue
			}
			dp := []string{"dataLayers", strconv.Itoa(i), "parent"}
			if _, ok := names[dl.Parent]; !ok {
				return nil, fieldErr(dp, "sceneformat: data layer %q references unknown parent layer %q", dl.Name, dl.Parent)
			}
		}
	}
	// Cycle detection (even on scenes with inherits, a local cycle is always invalid).
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(dls))
	for i := range dls {
		start := dls[i].Name
		if state[start] != unvisited {
			continue
		}
		cur := start
		var path []string
		for cur != "" {
			if state[cur] == visited {
				break
			}
			if state[cur] == visiting {
				idx := indexOf[start]
				return nil, fieldErr([]string{"dataLayers", strconv.Itoa(idx), "parent"}, "sceneformat: data layer %q has a cyclic parent chain", start)
			}
			state[cur] = visiting
			path = append(path, cur)
			cur = parentOf[cur]
		}
		for _, n := range path {
			state[n] = visited
		}
	}
	return names, nil
}

func validateObjectPartitionFields(path []string, where string, o *ObjectDoc) error {
	if o.AlwaysLoaded && o.Grid != "" {
		return fieldErr(at(path, "grid"), "sceneformat: %s cannot set both alwaysLoaded and grid %q", where, o.Grid)
	}
	if len(o.DataLayers) > 0 {
		seen := make(map[string]struct{}, len(o.DataLayers))
		for i, name := range o.DataLayers {
			if name == "" {
				return fieldErr(at(path, "dataLayers", strconv.Itoa(i)), "sceneformat: %s dataLayers[%d] must not be empty", where, i)
			}
			if _, dup := seen[name]; dup {
				return fieldErr(at(path, "dataLayers", strconv.Itoa(i)), "sceneformat: %s lists data layer %q twice", where, name)
			}
			seen[name] = struct{}{}
		}
	}
	return nil
}

func validateObjectPartitionRefs(path []string, where string, o *ObjectDoc, hasPartition bool, gridNames, dataLayerNames map[string]struct{}) error {
	if o.Grid != "" {
		if !hasPartition {
			return fieldErr(at(path, "grid"), "sceneformat: %s sets grid %q but the scene declares no partition section", where, o.Grid)
		}
		if _, ok := gridNames[o.Grid]; !ok {
			return fieldErr(at(path, "grid"), "sceneformat: %s references unknown partition grid %q", where, o.Grid)
		}
	}
	for i, name := range o.DataLayers {
		if _, ok := dataLayerNames[name]; !ok {
			return fieldErr(at(path, "dataLayers", strconv.Itoa(i)), "sceneformat: %s references undeclared data layer %q", where, name)
		}
	}
	return nil
}

// Active reports whether bo is live and active (neither freed nor paused in a
// data layer whose effective state is DataLayerLoaded).
func (bo *BuiltObject) Active() bool {
	return !bo.isDead() && !bo.inactive
}

func (dr layerDrawable) owner() *BuiltObject {
	if dr.sprite != nil {
		return dr.sprite
	}
	if dr.emitter != nil {
		return dr.emitter
	}
	if dr.effect != nil {
		return dr.effect
	}
	if dr.skel != nil {
		return dr.skel
	}
	if dr.line != nil {
		return dr.line
	}
	if dr.poly != nil {
		return dr.poly
	}
	if dr.tiling != nil {
		return dr.tiling
	}
	if dr.nineSlice != nil {
		return dr.nineSlice
	}
	if dr.graphics != nil {
		return dr.graphics
	}
	if dr.clipChildren != nil {
		return dr.clipChildren
	}
	if dr.canvasGroup != nil {
		return dr.canvasGroup
	}
	if dr.backBuffer != nil {
		return dr.backBuffer
	}
	return dr.customDraw
}

// dataLayerBlueprint records a scene object managed by BuiltScene's standalone
// data-layer lifecycle (when not owned by a Streamer cell), so unloading and
// reloading a data layer preserves its original layer, parent, and source doc.
type dataLayerBlueprint struct {
	layer    string
	parentID string
	doc      ObjectDoc
	// path is the document path of doc in the scene Build was given, such as ["layers", "1", "objects", "0"], so a failure to build it later carries a *FieldError.
	path []string
}

// objectPath returns the document path of the object with the given ID in the blueprint's subtree, counting children as the scene lists them, or nil when the subtree has no such object.
func (bp *dataLayerBlueprint) objectPath(id string) []string {
	if bp.doc.ID == id {
		return bp.path
	}
	return objectsPath(at(bp.path, "children"), bp.doc.Children, id)
}

// initDataLayers initializes BuiltScene's declared data layer runtime states
// from doc.DataLayers.
func (s *BuiltScene) initDataLayers(doc *SceneDoc, resolver AssetResolver) {
	s.resolver = resolver
	if doc == nil || len(doc.DataLayers) == 0 {
		return
	}
	s.dataLayerDecls = make(map[string]DataLayerDoc, len(doc.DataLayers))
	s.dataLayerStates = make(map[string]DataLayerState, len(doc.DataLayers))
	s.dataLayerOrder = make([]string, len(doc.DataLayers))
	for i, dl := range doc.DataLayers {
		s.dataLayerDecls[dl.Name] = dl
		s.dataLayerStates[dl.Name] = dl.EffectiveState()
		s.dataLayerOrder[i] = dl.Name
	}
}

// prepareLayerDataLayerObjects records a blueprint for each object of objs, found at base in the document, that a data layer manages, and returns objs without the objects whose data layers leave them unloaded.
func (s *BuiltScene) prepareLayerDataLayerObjects(layerName, parentID string, base []string, objs []ObjectDoc, parentState DataLayerState) []ObjectDoc {
	if len(objs) == 0 {
		return objs
	}
	kept := make([]ObjectDoc, 0, len(objs))
	for i := range objs {
		o := objs[i]
		p := at(base, smallItoa(i))
		eff := s.effectiveObjectState(o.DataLayers, parentState)
		if len(o.DataLayers) > 0 || eff != DataLayerActive {
			s.dataLayerBlueprints = append(s.dataLayerBlueprints, dataLayerBlueprint{
				layer:    layerName,
				parentID: parentID,
				doc:      o.Clone(),
				path:     p,
			})
		}
		if eff == DataLayerUnloaded {
			// Still register descendant blueprints so children with their own dataLayers
			// can toggle independently once this parent loads later.
			s.recordDescendantDataLayerBlueprints(layerName, o.ID, at(p, "children"), o.Children)
			continue
		}
		if len(o.Children) > 0 {
			o.Children = s.prepareLayerDataLayerObjects(layerName, o.ID, at(p, "children"), o.Children, eff)
		}
		kept = append(kept, o)
	}
	return kept
}

func (s *BuiltScene) recordDescendantDataLayerBlueprints(layerName, parentID string, base []string, objs []ObjectDoc) {
	for i := range objs {
		o := objs[i]
		p := at(base, smallItoa(i))
		if len(o.DataLayers) > 0 {
			s.dataLayerBlueprints = append(s.dataLayerBlueprints, dataLayerBlueprint{
				layer:    layerName,
				parentID: parentID,
				doc:      o.Clone(),
				path:     p,
			})
		}
		if len(o.Children) > 0 {
			s.recordDescendantDataLayerBlueprints(layerName, o.ID, at(p, "children"), o.Children)
		}
	}
}

// prepareDataLayerConnections separates connections touching data-layer
// blueprint objects: connections whose endpoints are not both initially live
// are removed from doc.Connections (so Connect(built.Doc, ...) validates
// cleanly while a sub-level or data layer starts unloaded) and tracked in
// s.dataLayerConnections so SetDataLayer rebinds them when endpoints load.
func (s *BuiltScene) prepareDataLayerConnections(doc *SceneDoc) {
	if s == nil || doc == nil || len(doc.Connections) == 0 || len(s.dataLayerBlueprints) == 0 {
		return
	}
	liveIDs := make(map[string]struct{})
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			liveIDs[o.ID] = struct{}{}
			return true
		})
	}
	bpIDs := make(map[string]struct{})
	for i := range s.dataLayerBlueprints {
		WalkObjects([]ObjectDoc{s.dataLayerBlueprints[i].doc}, func(o, _ *ObjectDoc) bool {
			bpIDs[o.ID] = struct{}{}
			return true
		})
	}
	_, hasGameObj := liveIDs[GameTargetID]
	if !hasGameObj {
		_, hasGameObj = bpIDs[GameTargetID]
	}

	kept := make([]ConnectionDoc, 0, len(doc.Connections))
	for _, c := range doc.Connections {
		_, fromLive := liveIDs[c.From]
		_, toLive := liveIDs[c.To]
		builtinGame := !hasGameObj && c.To == GameTargetID
		_, fromBP := bpIDs[c.From]
		_, toBP := bpIDs[c.To]
		if fromBP || toBP || !fromLive || (!toLive && !builtinGame) {
			s.dataLayerConnections = append(s.dataLayerConnections, cloneConnection(c))
		}
		if fromLive && (toLive || builtinGame) {
			kept = append(kept, c)
		}
	}
	doc.Connections = kept
}

// rebindDataLayerConnections registers newly committed data-layer blueprint
// objects and any dataLayerConnections whose endpoints are now both live onto
// every Signals bound to s.
func (s *BuiltScene) rebindDataLayerConnections(batch []*stagedObject, committedIDs []string) error {
	if s == nil || len(batch) == 0 || len(committedIDs) == 0 {
		return nil
	}
	var targets []*Signals
	addTarget := func(sig *Signals) {
		if sig == nil || sig.reg == nil || slices.Contains(targets, sig) {
			return
		}
		targets = append(targets, sig)
	}
	addTarget(s.Signals)
	addTarget(s.ScreenSignals)
	for _, sig := range s.boundSignals {
		addTarget(sig)
	}
	if len(targets) == 0 {
		return nil
	}

	newIDs := make(map[string]struct{}, len(committedIDs))
	for _, id := range committedIDs {
		newIDs[id] = struct{}{}
	}
	_, hasGameObj := s.Objects[GameTargetID]
	if hasGameObj && s.Objects[GameTargetID].isDead() {
		hasGameObj = false
	}

	for _, sig := range targets {
		s.trackSignals(sig)
		var rootDocs []*ObjectDoc
		for _, st := range batch {
			if bo := s.Objects[st.doc.ID]; !bo.isDead() && bo.Doc != nil {
				if _, exists := sig.objects[bo.ID]; !exists {
					rootDocs = append(rootDocs, bo.Doc)
				}
			}
		}
		var conns []ConnectionDoc
		for _, c := range s.dataLayerConnections {
			_, newF := newIDs[c.From]
			_, newT := newIDs[c.To]
			if !newF && !newT {
				continue
			}
			fromBO := s.Objects[c.From]
			if fromBO.isDead() {
				continue
			}
			builtinGame := !hasGameObj && c.To == GameTargetID
			if !builtinGame {
				toBO := s.Objects[c.To]
				if toBO.isDead() {
					continue
				}
				if _, ok := sig.objects[c.To]; !ok && !newT {
					continue
				}
			}
			if _, ok := sig.objects[c.From]; !ok && !newF {
				continue
			}
			conns = append(conns, cloneConnection(c))
		}
		if len(rootDocs) == 0 && len(conns) == 0 {
			continue
		}
		if err := sig.Add(rootDocs, conns); err != nil {
			return err
		}
	}
	return nil
}

// syncDocDataLayerConnections updates s.Doc.Connections so every tracked
// data-layer connection is present if and only if both of its endpoints are
// currently live in s.Objects.
func (s *BuiltScene) syncDocDataLayerConnections() {
	if s == nil || s.Doc == nil || len(s.dataLayerConnections) == 0 {
		return
	}
	_, hasGameObj := s.Objects[GameTargetID]
	if hasGameObj && s.Objects[GameTargetID].isDead() {
		hasGameObj = false
	}
	isLive := func(c ConnectionDoc) bool {
		if s.Objects[c.From].isDead() {
			return false
		}
		if !hasGameObj && c.To == GameTargetID {
			return true
		}
		return !s.Objects[c.To].isDead()
	}
	for _, c := range s.dataLayerConnections {
		if isLive(c) {
			found := false
			for i := range s.Doc.Connections {
				if reflect.DeepEqual(s.Doc.Connections[i], c) {
					found = true
					break
				}
			}
			if !found {
				s.Doc.Connections = append(s.Doc.Connections, cloneConnection(c))
			}
		} else {
			s.Doc.Connections = slices.DeleteFunc(s.Doc.Connections, func(existing ConnectionDoc) bool {
				return reflect.DeepEqual(existing, c)
			})
		}
	}
}

func (s *BuiltScene) applyInitialDataLayerActivity(bo *BuiltObject, parentState DataLayerState) {
	if bo == nil || bo.Doc == nil {
		return
	}
	eff := s.effectiveObjectState(bo.Doc.DataLayers, parentState)
	bo.inactive = eff != DataLayerActive
	for _, c := range bo.Children {
		s.applyInitialDataLayerActivity(c, eff)
	}
}

// DataLayerState returns the configured runtime state of the named data layer,
// or DataLayerActive when s is nil or name is not declared.
func (s *BuiltScene) DataLayerState(name string) DataLayerState {
	if s == nil || s.dataLayerStates == nil {
		return DataLayerActive
	}
	if st, ok := s.dataLayerStates[name]; ok {
		return st
	}
	return DataLayerActive
}

// EffectiveDataLayerState returns the effective runtime state of name: the
// minimum of its own state and every ancestor layer's state. Unknown layers
// return DataLayerActive.
func (s *BuiltScene) EffectiveDataLayerState(name string) DataLayerState {
	if s == nil || s.dataLayerDecls == nil {
		return DataLayerActive
	}
	decl, ok := s.dataLayerDecls[name]
	if !ok {
		return DataLayerActive
	}
	eff := s.DataLayerState(name)
	seen := 0
	for decl.Parent != "" && seen < len(s.dataLayerDecls) {
		seen++
		pDecl, ok := s.dataLayerDecls[decl.Parent]
		if !ok {
			break
		}
		eff = minDataLayerState(eff, s.DataLayerState(pDecl.Name))
		decl = pDecl
	}
	return eff
}

// effectiveObjectState returns the effective runtime state for an object with
// dataLayers under parentState: the minimum of parentState and the effective
// state of every layer listed in dataLayers.
func (s *BuiltScene) effectiveObjectState(dataLayers []string, parentState DataLayerState) DataLayerState {
	eff := parentState
	for _, name := range dataLayers {
		eff = minDataLayerState(eff, s.EffectiveDataLayerState(name))
		if eff == DataLayerUnloaded {
			return DataLayerUnloaded
		}
	}
	return eff
}

// DataLayerStates returns a snapshot map of all declared data layers and their
// current configured states (suitable for saving with game state).
func (s *BuiltScene) DataLayerStates() map[string]DataLayerState {
	if s == nil || len(s.dataLayerStates) == 0 {
		return nil
	}
	out := make(map[string]DataLayerState, len(s.dataLayerStates))
	maps.Copy(out, s.dataLayerStates)
	return out
}

// ApplyDataLayerStates restores a map of saved data layer states onto s in
// deterministic sorted order, returning an error if any layer name or state is
// invalid.
func (s *BuiltScene) ApplyDataLayerStates(states map[string]DataLayerState) error {
	if s == nil {
		return errors.New("sceneformat: apply data layer states on nil BuiltScene")
	}
	if len(states) == 0 {
		return nil
	}
	names := slices.Sorted(maps.Keys(states))
	for _, name := range names {
		if _, ok := s.dataLayerDecls[name]; !ok {
			return fmt.Errorf("sceneformat: unknown data layer %q", name)
		}
		st := states[name]
		if !st.valid() {
			return fmt.Errorf("sceneformat: data layer %q has invalid state %q", name, st)
		}
	}
	for _, name := range names {
		s.dataLayerStates[name] = states[name]
	}
	return s.reconcileDataLayers()
}

// SetDataLayer sets the runtime state of declared data layer name to state
// ("unloaded", "loaded", or "active") and updates all affected objects in the
// scene (including any child layers whose effective state depends on name and
// any cells currently loaded by an attached Streamer).
//
// Objects whose effective state transitions to "unloaded" have their changed
// state captured and are removed from BuiltScene; objects transitioning to
// "loaded" are instanced in BuiltScene.Objects without being drawn or simulated;
// objects transitioning to "active" become live, drawn, and simulated.
func (s *BuiltScene) SetDataLayer(name string, state DataLayerState) error {
	if s == nil {
		return errors.New("sceneformat: set data layer on nil BuiltScene")
	}
	if _, ok := s.dataLayerDecls[name]; !ok {
		return fmt.Errorf("sceneformat: unknown data layer %q", name)
	}
	if !state.valid() {
		return fmt.Errorf("sceneformat: data layer %q has invalid state %q", name, state)
	}
	if s.dataLayerStates[name] == state {
		return nil
	}
	s.dataLayerStates[name] = state
	return s.reconcileDataLayers()
}

// reconcileDataLayers reconciles all standalone blueprints, existing object
// active/inactive flags, and attached Streamer cell objects against the current
// effective data-layer states.
func (s *BuiltScene) reconcileDataLayers() error {
	// 1. Handle standalone dataLayerBlueprints (built via Build, not owned by Streamer cells).
	// Unload objects whose effective state became DataLayerUnloaded (children before parents by reverse order).
	for i := len(s.dataLayerBlueprints) - 1; i >= 0; i-- {
		bp := &s.dataLayerBlueprints[i]
		eff := s.blueprintEffectiveState(bp)
		if eff == DataLayerUnloaded {
			if bo := s.Objects[bp.doc.ID]; !bo.isDead() {
				s.captureBlueprintOverride(bp, bo)
				s.Free(bp.doc.ID)
			}
		}
	}

	// Instance objects whose effective state is now DataLayerLoaded or DataLayerActive and are not yet present.
	// Stage and commit ready blueprints in batches so forward references between sibling objects (such as
	// joint2d/joint3d ordered before bodyA/bodyB) resolve across the batch.
	for {
		var batch []*stagedObject
		for i := range s.dataLayerBlueprints {
			bp := &s.dataLayerBlueprints[i]
			eff := s.blueprintEffectiveState(bp)
			if eff == DataLayerUnloaded {
				continue
			}
			if bo := s.Objects[bp.doc.ID]; !bo.isDead() {
				continue
			}
			if bp.parentID != "" {
				if parent := s.Objects[bp.parentID]; parent.isDead() {
					continue
				}
			}
			objDoc := bp.doc.Clone()
			if s.dataLayerOverrides != nil {
				if st, ok := s.dataLayerOverrides[objDoc.ID]; ok {
					if st.Destroyed {
						continue
					}
					applyObjectStateToDoc(&objDoc, st)
				}
			}
			// Filter any children whose own effective state is DataLayerUnloaded and apply saved overrides.
			objDoc.Children = s.filterActiveChildrenWithOverrides(objDoc.Children, eff, func(id string) (save.ObjectState, bool) {
				if s.dataLayerOverrides == nil {
					return save.ObjectState{}, false
				}
				st, ok := s.dataLayerOverrides[id]
				return st, ok
			})
			st, err := s.stageUnprefixedObject(bp.layer, bp.parentID, objDoc, eff == DataLayerActive, s.resolver, nil, nil, nil, bp.objectPath)
			if err != nil {
				return err
			}
			batch = append(batch, st)
		}
		if len(batch) == 0 {
			break
		}
		committedIDs, err := s.commitStagedObjects(batch, nil, s.resolver, nil, nil, nil)
		if err != nil {
			return err
		}
		if err := s.rebindDataLayerConnections(batch, committedIDs); err != nil {
			return err
		}
	}

	// 2. Keep s.Doc.Connections in sync with live data-layer endpoints so
	// Connect(built.Doc, ...) binds them even when SetDataLayer ran before Connect.
	s.syncDocDataLayerConnections()

	// 3. Reconcile active/inactive (loaded vs active) across all live objects.
	if err := s.syncActiveStates(); err != nil {
		return err
	}

	// 4. Notify attached Streamers so loaded cells also spawn/unload/toggle data-layer objects.
	for _, hook := range s.dataLayerHooks {
		if err := hook(); err != nil {
			return err
		}
	}
	return nil
}

func (s *BuiltScene) blueprintEffectiveState(bp *dataLayerBlueprint) DataLayerState {
	parentState := DataLayerActive
	if bp.parentID != "" {
		// Walk parent chain via live objects or blueprints.
		if pbo := s.Objects[bp.parentID]; !pbo.isDead() {
			if pbo.inactive {
				parentState = DataLayerLoaded
			}
		} else {
			for i := range s.dataLayerBlueprints {
				if s.dataLayerBlueprints[i].doc.ID == bp.parentID {
					parentState = s.blueprintEffectiveState(&s.dataLayerBlueprints[i])
					break
				}
			}
		}
	}
	return s.effectiveObjectState(bp.doc.DataLayers, parentState)
}

func (s *BuiltScene) filterActiveChildren(children []ObjectDoc, parentState DataLayerState) []ObjectDoc {
	return s.filterActiveChildrenWithOverrides(children, parentState, nil)
}

func (s *BuiltScene) filterActiveChildrenWithOverrides(children []ObjectDoc, parentState DataLayerState, lookup func(id string) (save.ObjectState, bool)) []ObjectDoc {
	if len(children) == 0 {
		return nil
	}
	var out []ObjectDoc
	for i := range children {
		c := children[i]
		eff := s.effectiveObjectState(c.DataLayers, parentState)
		if eff == DataLayerUnloaded {
			continue
		}
		if lookup != nil {
			if st, ok := lookup(c.ID); ok {
				if st.Destroyed {
					continue
				}
				applyObjectStateToDoc(&c, st)
			}
		}
		c.Children = s.filterActiveChildrenWithOverrides(c.Children, eff, lookup)
		out = append(out, c)
	}
	return out
}

func (s *BuiltScene) captureBlueprintOverride(bp *dataLayerBlueprint, bo *BuiltObject) {
	if bo == nil || bo.Doc == nil {
		return
	}
	var existing save.ObjectState
	if s.dataLayerOverrides != nil {
		existing = s.dataLayerOverrides[bp.doc.ID]
	}
	st, changed := diffObjectDocState(&bp.doc, bo.Doc, existing)
	if !changed {
		return
	}
	if s.dataLayerOverrides == nil {
		s.dataLayerOverrides = make(map[string]save.ObjectState)
	}
	s.dataLayerOverrides[bp.doc.ID] = st
}

// syncActiveStates updates BuiltObject.inactive for every live object according
// to its effective data layer state and refreshes draw batches, Lights2D, and
// Physics for any object whose active status changed.
func (s *BuiltScene) syncActiveStates() error {
	if s == nil || len(s.dataLayerDecls) == 0 {
		return nil
	}
	lightsDirty := false
	navObsDirty := false
	for _, bl := range s.Layers {
		layerDirty := false
		var walk func(bo *BuiltObject, parentState DataLayerState) error
		walk = func(bo *BuiltObject, parentState DataLayerState) error {
			if bo.isDead() || bo.Doc == nil {
				return nil
			}
			eff := s.effectiveObjectState(bo.Doc.DataLayers, parentState)
			wantInactive := eff != DataLayerActive
			if bo.inactive != wantInactive {
				bo.inactive = wantInactive
				layerDirty = true
				if _, hasL := bo.Doc.Components[Light2DComponentName]; hasL {
					lightsDirty = true
				}
				if _, hasO := bo.Doc.Components[Occluder2DComponentName]; hasO {
					lightsDirty = true
				}
				if _, hasObs := bo.Doc.Components[NavObstacle2DComponentName]; hasObs {
					navObsDirty = true
				}
				if oc := s.controllerByID[bo.ID]; oc != nil && oc.hasPathAgent {
					if !wantInactive && (s.TiledNavMesh2D != nil || s.NavMesh2D != nil) {
						oc.pathAgent.ensureAgent(s, bo)
					} else {
						s.syncPathAgentCrowdMembership(bo, &oc.pathAgent)
					}
				}
				if s.Physics != nil {
					if wantInactive {
						s.Physics.removeObject2D(bo.ID)
						s.Physics.removeObject3D(bo.ID)
					} else {
						parentW3D := math3d.TransformIdentity()
						if bo.Parent != nil {
							parentW3D = builtObjectWorldTransform3D(bo.Parent)
						}
						if err := s.Physics.addSingleObject(bo, parentW3D, s.resolver); err != nil {
							return err
						}
					}
				}
			}
			for _, c := range bo.Children {
				if err := walk(c, eff); err != nil {
					return err
				}
			}
			return nil
		}
		for _, bo := range bl.Objects {
			if err := walk(bo, DataLayerActive); err != nil {
				return err
			}
		}
		if layerDirty {
			bl.rebuildDrawablesFromSlice()
			bl.rebuildCanvasGroupDrawItems()
			bl.InvalidateCache()
		}
	}
	if s.Physics != nil {
		s.syncOnScreenPhysics()
	}
	if lightsDirty {
		if err := s.rebuildLights2DFromLive(); err != nil {
			return err
		}
	}
	if navObsDirty {
		if err := s.SyncNavObstacles2D(); err != nil {
			return err
		}
	}
	return nil
}

func (s *BuiltScene) rebuildLights2DFromLive() error {
	return s.SyncLights2D()
}

// stagedObject holds a fully built (but not yet committed) unprefixed object
// tree ready to be attached to BuiltScene atomically.
type stagedObject struct {
	layer            *BuiltLayer
	parent           *BuiltObject
	parentID         string
	doc              ObjectDoc
	rootBO           *BuiltObject
	localObjs        map[string]*BuiltObject
	drawables        []layerDrawable
	emitters         []*BuiltObject
	effects          []*BuiltObject
	materialed       []*BuiltObject
	stagedLights     []stagedLightEntry
	stagedOccs       []stagedOccEntry
	stagedNavObs     []stagedNavObstacle2D
	hasNav           bool
	notifiers        []*ScreenNotifier
	remoteTransforms []*BuiltRemoteTransform2D
	behaviors        []*objectBehaviors
	compPlan         map[string][]resolvedSpawn
	active           bool
}

type stagedLightEntry struct {
	id       string
	light    *lights2d.Light
	dirLight *lights2d.DirectionalLight
}

type stagedOccEntry struct {
	id   string
	occs []lights2d.Occluder
}

// stageUnprefixedObject prepares a top-level or child ObjectDoc (preserving its
// exact IDs without prefixing) for atomic insertion into s. Nothing in s is
// mutated until commitStagedObjects runs.
func (s *BuiltScene) stageUnprefixedObject(
	layerName string,
	parentID string,
	od ObjectDoc,
	active bool,
	resolver AssetResolver,
	world *entities.World,
	compReg *ComponentRegistry,
	getters *assetGetters,
	objectPath func(id string) []string,
) (*stagedObject, error) {
	bl := s.Layer(layerName)
	if bl == nil {
		return nil, fmt.Errorf("sceneformat: layer %q not found", layerName)
	}
	var parent *BuiltObject
	if parentID != "" {
		parent = s.Objects[parentID]
		if parent.isDead() {
			return nil, fmt.Errorf("sceneformat: parent object %q not found", parentID)
		}
	}
	if getters == nil {
		g := makeAssetGetters(resolver)
		getters = &g
	}
	localObjs := make(map[string]*BuiltObject)
	var drawables []layerDrawable
	var emitters []*BuiltObject
	var effects []*BuiltObject
	var materialed []*BuiltObject

	rootBO, err := buildSubtreeObject(s, s.visTable, bl, parent, &od, resolver, *getters, localObjs, &drawables, &emitters, &effects, &materialed)
	if err != nil {
		// objectPath locates a data-layer object in the scene Build was given; a Streamer cell's object has no document path to report.
		if objectPath == nil {
			objectPath = func(string) []string { return nil }
		}
		return nil, locateObjectField(err, objectPath)
	}
	// Apply effective data-layer active/inactive flags to every object in the subtree.
	var markActive func(bo *BuiltObject, parentState DataLayerState)
	markActive = func(bo *BuiltObject, parentState DataLayerState) {
		eff := s.effectiveObjectState(bo.Doc.DataLayers, parentState)
		bo.inactive = eff != DataLayerActive
		for _, c := range bo.Children {
			markActive(c, eff)
		}
	}
	baseState := DataLayerActive
	if !active {
		baseState = DataLayerLoaded
	}
	markActive(rootBO, baseState)

	var stagedLights []stagedLightEntry
	var stagedOccs []stagedOccEntry
	var stagedNavObs []stagedNavObstacle2D
	hasNav := false
	if bl.Visible && bl.Space == SpaceWorld {
		var checkVis func(bo *BuiltObject) error
		checkVis = func(bo *BuiltObject) error {
			if _, hasLight := bo.Doc.Components[Light2DComponentName]; hasLight {
				ir, _ := s.lightResolver.(ImageResolver)
				l, dl, _, err := ExtractLight2DWithResolver(bo.Doc, &bo.World, ir)
				if err != nil {
					return err
				}
				if (l != nil || dl != nil) && bo.Active() {
					stagedLights = append(stagedLights, stagedLightEntry{id: bo.ID, light: l, dirLight: dl})
				}
			}
			if _, hasOcc := bo.Doc.Components[Occluder2DComponentName]; hasOcc {
				occ, ok, err := ExtractOccluder2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok && occ.Enabled && occ.LightMask != 0 && bo.Active() {
					if occs := occludersFromDebug(occ, s, bl); len(occs) > 0 {
						stagedOccs = append(stagedOccs, stagedOccEntry{id: bo.ID, occs: occs})
					}
				}
			}
			if _, hasNavReg := bo.Doc.Components[NavRegion2DComponentName]; hasNavReg {
				if _, ok, err := ExtractNavRegion2D(bo.Doc, &bo.World); err != nil {
					return err
				} else if ok {
					hasNav = true
				}
			}
			if rawLink, hasLink := bo.Doc.Components[NavLinkComponentName]; hasLink {
				if _, err := decodeNavLink(bo.ID, rawLink); err != nil {
					return err
				}
				hasNav = true
			}
			if _, hasObs := bo.Doc.Components[NavObstacle2DComponentName]; hasObs {
				obsDbg, ok, err := ExtractNavObstacle2D(bo.Doc, &bo.World)
				if err != nil {
					return err
				}
				if ok && obsDbg.Enabled && bo.Active() && obsDbg.ValidObstacle {
					stagedNavObs = append(stagedNavObs, stagedNavObstacle2D{id: bo.ID, obs: obsDbg.Obstacle})
				}
			}
			for _, c := range bo.Children {
				if err := checkVis(c); err != nil {
					return err
				}
			}
			return nil
		}
		if err := checkVis(rootBO); err != nil {
			return nil, err
		}
	}

	var notifiers []*ScreenNotifier
	var buildNotifiers func(bo *BuiltObject) error
	buildNotifiers = func(bo *BuiltObject) error {
		if raw, has := bo.Doc.Components[OnScreenComponentName]; has {
			d, err := decodeOnScreen(bo.ID, raw)
			if err != nil {
				return err
			}
			notifiers = append(notifiers, newScreenNotifier(s, bo, d))
		}
		for _, c := range bo.Children {
			if err := buildNotifiers(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildNotifiers(rootBO); err != nil {
		return nil, err
	}

	remoteTransforms, err := extractSubtreeRemoteTransforms2D(rootBO)
	if err != nil {
		return nil, err
	}

	var behaviors []*objectBehaviors
	var buildBehaviors func(bo *BuiltObject) error
	buildBehaviors = func(bo *BuiltObject) error {
		ob, err := extractObjectBehaviors(bo)
		if err != nil {
			return err
		}
		if ob != nil {
			behaviors = append(behaviors, ob)
		}
		for _, c := range bo.Children {
			if err := buildBehaviors(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := buildBehaviors(rootBO); err != nil {
		return nil, err
	}

	var compPlan map[string][]resolvedSpawn
	if world != nil && compReg != nil {
		compPlan, err = planObjectComponentSpawns(&od, compReg, nil)
		if err != nil {
			return nil, err
		}
	}

	return &stagedObject{
		layer:            bl,
		parent:           parent,
		parentID:         parentID,
		doc:              od,
		rootBO:           rootBO,
		localObjs:        localObjs,
		drawables:        drawables,
		emitters:         emitters,
		effects:          effects,
		materialed:       materialed,
		stagedLights:     stagedLights,
		stagedOccs:       stagedOccs,
		stagedNavObs:     stagedNavObs,
		hasNav:           hasNav,
		notifiers:        notifiers,
		remoteTransforms: remoteTransforms,
		behaviors:        behaviors,
		compPlan:         compPlan,
		active:           active,
	}, nil
}

// commitStagedObjects atomically attaches a batch of stagedObject values and
// optional intra-batch connections to s, updating every runtime subsystem.
// When world and scripts are non-nil, it binds each spawned object's gameplay
// script after the batch's components spawn.
func (s *BuiltScene) commitStagedObjects(
	staged []*stagedObject,
	conns []ConnectionDoc,
	resolver AssetResolver,
	world *entities.World,
	signals *Signals,
	scripts ScriptBinder,
) ([]string, error) {
	if len(staged) == 0 {
		return nil, nil
	}
	// Check for ID collisions before mutating anything.
	batchIDs := make(map[string]struct{}, len(staged))
	var rootDocs []*ObjectDoc
	for _, st := range staged {
		for id := range st.localObjs {
			if existing := s.Objects[id]; !existing.isDead() {
				return nil, fmt.Errorf("sceneformat: object %q already exists in scene", id)
			}
			if _, dup := batchIDs[id]; dup {
				return nil, fmt.Errorf("sceneformat: duplicate object %q in staged batch", id)
			}
			batchIDs[id] = struct{}{}
		}
		rootDocs = append(rootDocs, &st.doc)
	}

	// Pre-plan Signals additions before mutating anything.
	var sigPlan *signalsAddPlan
	if signals != nil {
		var err error
		sigPlan, err = signals.planAdd(rootDocs, conns)
		if err != nil {
			return nil, err
		}
	}

	// Register active physics bodies/triggers with rollback on failure.
	var addedPhysics []string
	rollbackPhysics := func() {
		if s.Physics == nil {
			return
		}
		for _, id := range addedPhysics {
			s.Physics.removeObject2D(id)
			s.Physics.removeObject3D(id)
		}
	}
	if s.Physics != nil {
		type activePhysItem struct {
			bo      *BuiltObject
			world3D math3d.Transform
		}
		var activeBatch []activePhysItem
		for _, st := range staged {
			parentW3D := math3d.TransformIdentity()
			if st.parent != nil {
				parentW3D = builtObjectWorldTransform3D(st.parent)
			}
			var addActivePhys func(bo *BuiltObject, pw math3d.Transform) error
			addActivePhys = func(bo *BuiltObject, pw math3d.Transform) error {
				myW := pw.Mul(ObjectLocalTransform3D(bo.Doc))
				if bo.Active() {
					world3D, err := s.Physics.addSingleObjectBodies(bo, pw, resolver)
					if err != nil {
						return err
					}
					addedPhysics = append(addedPhysics, bo.ID)
					activeBatch = append(activeBatch, activePhysItem{bo: bo, world3D: world3D})
				}
				for _, c := range bo.Children {
					if err := addActivePhys(c, myW); err != nil {
						return err
					}
				}
				return nil
			}
			if err := addActivePhys(st.rootBO, parentW3D); err != nil {
				rollbackPhysics()
				return nil, err
			}
		}
		for _, item := range activeBatch {
			if _, hasJoint2D := item.bo.Doc.Components[Joint2DComponentName]; hasJoint2D {
				if err := s.Physics.registerSingleJoint2D(item.bo); err != nil {
					rollbackPhysics()
					return nil, err
				}
			}
			if _, hasJoint3D := item.bo.Doc.Components[Joint3DComponentName]; hasJoint3D {
				if err := s.Physics.registerSingleJoint3D(item.bo, item.world3D); err != nil {
					rollbackPhysics()
					return nil, err
				}
			}
			if _, hasIgnore := item.bo.Doc.Components[CollisionIgnore3DComponentName]; hasIgnore {
				if err := s.Physics.registerSingleCollisionIgnore3D(item.bo); err != nil {
					rollbackPhysics()
					return nil, err
				}
			}
		}
		for _, item := range activeBatch {
			if s.Physics.RigidBodies2D[item.bo.ID] != nil {
				if err := s.Physics.rebuildDetachedJoints2D(item.bo.ID); err != nil {
					rollbackPhysics()
					return nil, err
				}
			}
			if s.Physics.jointTargets().has(item.bo.ID) {
				if err := s.Physics.rebuildDetachedJoints3D(item.bo.ID); err != nil {
					rollbackPhysics()
					return nil, err
				}
				s.Physics.reapplyCollisionIgnores3D(item.bo.ID)
			}
		}
	}

	// Spawn ECS entities with two passes across the whole staged batch so FieldObject forward references between sibling objects in the same batch resolve before ComponentType.Spawn runs, with full rollback on failure.
	allSpawned := make(map[string]entities.Entity)
	if world != nil {
		allLayers := make(map[string]string)
		var created []entities.Entity
		var boundScripts []boundScript
		rollbackEntities := func() {
			unbindSubtreeScripts(scripts, world, boundScripts)
			for i := len(created) - 1; i >= 0; i-- {
				world.Destroy(created[i])
			}
			rollbackPhysics()
		}
		for _, st := range staged {
			parentEntity := entities.Zero
			if st.parent != nil {
				if pe, ok := allSpawned[st.parent.ID]; ok {
					parentEntity = pe
				} else {
					parentEntity = s.findEntity(st.parent.ID, world, signals)
				}
			}
			if err := createSubtreeEntities(st.rootBO, st.layer, world, parentEntity, allSpawned, allLayers, &created); err != nil {
				rollbackEntities()
				return nil, err
			}
		}
		// A FieldObject naming an object outside this batch binds to that object's entity when the scene has already spawned it.
		fallback := func(id string) (entities.Entity, string) {
			e := s.findEntity(id, world, signals)
			if e == entities.Zero {
				return entities.Zero, ""
			}
			layer := ""
			if bo := s.Objects[id]; bo != nil {
				layer = bo.Layer
			}
			return e, layer
		}
		for _, st := range staged {
			if err := runSubtreeComponentSpawns(st.rootBO, st.layer, world, st.compPlan, allSpawned, allLayers, fallback); err != nil {
				rollbackEntities()
				return nil, err
			}
		}
		for _, st := range staged {
			if err := bindSubtreeScripts(st.rootBO, st.layer, world, allSpawned, scripts, &boundScripts); err != nil {
				rollbackEntities()
				return nil, err
			}
		}
	}

	// Commit everything to BuiltScene.
	if signals != nil {
		s.trackSignals(signals)
	}
	var committedIDs []string
	var allNavObs []stagedNavObstacle2D
	anyNav := false
	for _, st := range staged {
		bl := st.layer
		if st.parent != nil {
			st.parent.Doc.Children = append(st.parent.Doc.Children, st.doc)
			st.parent.Children = append(st.parent.Children, st.rootBO)
			s.rebindSliceDocs(st.parent.Children, st.parent.Doc.Children)
		} else {
			bl.Doc.Objects = append(bl.Doc.Objects, st.doc)
			bl.Objects = append(bl.Objects, st.rootBO)
			s.rebindSliceDocs(bl.Objects, bl.Doc.Objects)
		}
		var addGroupsWalk func(bo *BuiltObject)
		addGroupsWalk = func(bo *BuiltObject) {
			s.addObjectGroups(bo)
			for _, ch := range bo.Children {
				addGroupsWalk(ch)
			}
		}
		addGroupsWalk(st.rootBO)
		for id, bo := range st.localObjs {
			s.Objects[id] = bo
			committedIDs = append(committedIDs, id)
			if world != nil {
				e := allSpawned[id]
				bo.world = world
				bo.entity = e
				if s.entityByObj == nil {
					s.entityByObj = make(map[string]entities.Entity)
				}
				s.entityByObj[id] = e
			}
			if signals != nil {
				bo.signals = signals
			}
		}
		if len(st.emitters) > 0 {
			bl.Emitters = append(bl.Emitters, st.emitters...)
		}
		s.registerEffects(bl, st.effects)
		if len(st.materialed) > 0 {
			s.materialed = append(s.materialed, st.materialed...)
		}
		if clipOwner := st.parent.enclosingClipChildren(); clipOwner != nil {
			for _, dr := range st.drawables {
				clipOwner.insertClipChildDrawable(dr)
			}
			if cgOwner := st.parent.enclosingCanvasGroup(); cgOwner != nil {
				cgOwner.InvalidateCache()
			}
			bl.InvalidateCache()
		} else if cgOwner := st.parent.enclosingCanvasGroup(); cgOwner != nil {
			for _, dr := range st.drawables {
				cgOwner.insertCanvasGroupDrawable(dr)
			}
			cgOwner.InvalidateCache()
		} else {
			for _, dr := range st.drawables {
				bl.insertDrawable(dr)
			}
			bl.InvalidateCache()
		}
		bl.appendSubtreeSkeletons(st.rootBO)
		if len(st.notifiers) > 0 {
			if s.notifierByObject == nil {
				s.notifierByObject = make(map[*BuiltObject]*ScreenNotifier, len(st.notifiers))
			}
			for _, n := range st.notifiers {
				s.Notifiers = append(s.Notifiers, n)
				s.notifierByObject[n.Object] = n
			}
		}
		if len(st.remoteTransforms) > 0 {
			if s.remoteTransformByObject == nil {
				s.remoteTransformByObject = make(map[*BuiltObject]*BuiltRemoteTransform2D, len(st.remoteTransforms))
			}
			for _, rt := range st.remoteTransforms {
				s.RemoteTransforms2D = append(s.RemoteTransforms2D, rt)
				s.remoteTransformByObject[rt.Object] = rt
			}
			if st.active {
				s.syncSubtreeRemoteTransforms2D(st.rootBO)
			}
		}
		if len(st.behaviors) > 0 {
			if s.behaviorByID == nil {
				s.behaviorByID = make(map[string]*objectBehaviors, len(st.behaviors))
			}
			for _, ob := range st.behaviors {
				s.behaviors = append(s.behaviors, ob)
				s.behaviorByID[ob.bo.ID] = ob
			}
		}
		if len(st.stagedLights) > 0 || len(st.stagedOccs) > 0 {
			for _, sl := range st.stagedLights {
				s.registerLight2D(sl.id, sl.light)
				s.registerDirectionalLight2D(sl.id, sl.dirLight)
			}
			for _, so := range st.stagedOccs {
				s.registerOccluders2D(so.id, so.occs)
			}
		}
		if st.hasNav {
			anyNav = true
		}
		if len(st.stagedNavObs) > 0 {
			allNavObs = append(allNavObs, st.stagedNavObs...)
		}
	}
	if len(conns) > 0 {
		s.Doc.Connections = append(s.Doc.Connections, conns...)
	}
	if sigPlan != nil {
		// Rebind sigPlan object pointers to live *ObjectDoc pointers inside s.Doc.
		for i, o := range sigPlan.objects {
			if bo := s.Objects[o.ID]; bo != nil && bo.Doc != nil {
				sigPlan.objects[i] = bo.Doc
			}
		}
		for _, b := range sigPlan.bindings {
			if bo := s.Objects[b.source.ID]; bo != nil && bo.Doc != nil {
				b.source = bo.Doc
			}
			if b.target == nil {
				continue // The built-in game target has no object.
			}
			if bo := s.Objects[b.target.ID]; bo != nil && bo.Doc != nil {
				b.target = bo.Doc
			}
		}
		signals.commitAdd(sigPlan, allSpawned)
	}
	if anyNav {
		_ = s.SyncNavMesh2D()
	} else if len(allNavObs) > 0 {
		s.registerNavObstacles2D(allNavObs)
	}
	slices.Sort(committedIDs)
	return committedIDs, nil
}

func (s *BuiltScene) insertUnprefixedObject(
	layerName string,
	parentID string,
	od ObjectDoc,
	active bool,
	resolver AssetResolver,
	world *entities.World,
	signals *Signals,
	compReg *ComponentRegistry,
	objectPath func(id string) []string,
) ([]string, error) {
	st, err := s.stageUnprefixedObject(layerName, parentID, od, active, resolver, world, compReg, nil, objectPath)
	if err != nil {
		return nil, err
	}
	return s.commitStagedObjects([]*stagedObject{st}, nil, resolver, world, signals, nil)
}

func applyObjectStateToDoc(o *ObjectDoc, st save.ObjectState) {
	if st.X != nil {
		o.X = *st.X
	}
	if st.Y != nil {
		o.Y = *st.Y
	}
	if st.PosZ != nil {
		o.PosZ = *st.PosZ
	}
	if st.Rotation != nil {
		o.Rotation = *st.Rotation
	}
	if len(st.Components) > 0 {
		if o.Components == nil {
			o.Components = make(map[string]any, len(st.Components))
		}
		for comp, fields := range st.Components {
			if len(fields) == 0 {
				continue
			}
			existing, _ := o.Components[comp].(map[string]any)
			merged := make(map[string]any, len(existing)+len(fields))
			maps.Copy(merged, existing)
			maps.Copy(merged, fields)
			o.Components[comp] = merged
		}
	}
}

// diffObjectDocState compares live against orig (the cell/scene template doc)
// and updates existing with any changed transform or component field overrides.
func diffObjectDocState(orig, live *ObjectDoc, existing save.ObjectState) (save.ObjectState, bool) {
	if orig == nil || live == nil {
		return existing, false
	}
	st := existing
	if len(existing.Components) > 0 {
		st.Components = make(map[string]map[string]any, len(existing.Components))
		for compName, fields := range existing.Components {
			cp := make(map[string]any, len(fields))
			for k, v := range fields {
				cp[k] = cloneAny(v)
			}
			st.Components[compName] = cp
		}
	}
	changed := false
	if live.X != orig.X || live.Y != orig.Y {
		x, y := live.X, live.Y
		st.X, st.Y = &x, &y
		changed = true
	} else if st.X != nil || st.Y != nil {
		st.X, st.Y = nil, nil
		changed = true
	}
	if live.PosZ != orig.PosZ {
		z := live.PosZ
		st.PosZ = &z
		changed = true
	} else if st.PosZ != nil {
		st.PosZ = nil
		changed = true
	}
	if live.Rotation != orig.Rotation {
		rot := live.Rotation
		st.Rotation = &rot
		changed = true
	} else if st.Rotation != nil {
		st.Rotation = nil
		changed = true
	}
	for compName, liveRaw := range live.Components {
		liveMap, ok := liveRaw.(map[string]any)
		if !ok {
			continue
		}
		origMap, _ := orig.Components[compName].(map[string]any)
		for k, v := range liveMap {
			if origVal, exists := origMap[k]; !exists || !anyEqual(origVal, v) {
				if st.Components == nil {
					st.Components = make(map[string]map[string]any)
				}
				if st.Components[compName] == nil {
					st.Components[compName] = make(map[string]any)
				}
				if prev, had := st.Components[compName][k]; !had || !anyEqual(prev, v) {
					st.Components[compName][k] = cloneAny(v)
					changed = true
				}
			} else if st.Components != nil && st.Components[compName] != nil {
				if _, had := st.Components[compName][k]; had {
					delete(st.Components[compName], k)
					if len(st.Components[compName]) == 0 {
						delete(st.Components, compName)
					}
					if len(st.Components) == 0 {
						st.Components = nil
					}
					changed = true
				}
			}
		}
	}
	return st, changed
}
