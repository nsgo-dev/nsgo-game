package scenemodel

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// dataLayers is the run-time state of the data layers a Built's scene declares (SceneDoc.DataLayers), following the rules sceneformat.BuiltScene applies to the same document: an object's effective state is the lowest effective state of the layers it and its ancestors list, and a layer's effective state is the lower of its own and its parent layer's.
type dataLayers struct {
	// doc is the document Build was given; object nodes keep pointers into it as their UserData.
	doc   *sceneformat.SceneDoc
	decls map[string]sceneformat.DataLayerDoc
	// states holds each declared layer's configured state.
	states map[string]sceneformat.DataLayerState
	// editorOnly holds the layers that are editor-only themselves or through a parent layer; their objects are never built.
	editorOnly map[string]bool
	// ordinal is each object's position in a depth-first walk of doc's layers, the order Built's lists keep their entries in.
	ordinal map[string]int
	// blueprints are the objects that list data layers, in depth-first document order: each one is built when its layers allow and removed when they leave it unloaded.
	blueprints []dataLayerBlueprint
	// inactive holds the IDs of the built objects whose layers leave them loaded but not active; their nodes are disabled.
	inactive map[string]bool
	// builder builds the objects SetDataLayer loads, sharing Build's caches and MeshID and MaterialID numbering. It is nil when no object lists a data layer.
	builder *builder
	opts    BuildOptions
	// segments are the objects SetDataLayer loaded and that are still built, one per blueprint root, which every Renderer drawing the Built adds as a handle of its own.
	segments []*dataLayerSegment
	// revision counts the changes to segments, so a Renderer notices them.
	revision uint64
}

// dataLayerBlueprint is an object that lists data layers, with what SetDataLayer needs to build it on its own.
type dataLayerBlueprint struct {
	layer string
	// parent is the object's parent object, or nil for a top-level object of layer.
	parent *sceneformat.ObjectDoc
	obj    *sceneformat.ObjectDoc
	// layers holds the data layers obj and every ancestor list, which decide obj's effective state.
	layers []string
	// path is obj's document path, such as ["layers", "1", "objects", "0"], so a build failure carries a *sceneformat.FieldError.
	path []string
}

// dataLayerSegment is the part of a Built that SetDataLayer built for one blueprint: view holds its drawables, emitters, furs, lines, point clouds, billboards and occluders, which a Renderer created before the load registers through Renderer.Add.
type dataLayerSegment struct {
	root *scene3d.Node
	view *Built
	live bool
}

func newDataLayers(doc *sceneformat.SceneDoc, opts BuildOptions) *dataLayers {
	dl := &dataLayers{
		doc:        doc,
		decls:      make(map[string]sceneformat.DataLayerDoc, len(doc.DataLayers)),
		states:     make(map[string]sceneformat.DataLayerState, len(doc.DataLayers)),
		editorOnly: make(map[string]bool),
		ordinal:    make(map[string]int),
		inactive:   make(map[string]bool),
		opts:       opts,
	}
	for _, d := range doc.DataLayers {
		dl.decls[d.Name] = d
		dl.states[d.Name] = d.EffectiveState()
	}
	for _, d := range doc.DataLayers {
		cur := d
		for steps := 0; steps <= len(doc.DataLayers); steps++ {
			if cur.EditorOnly {
				dl.editorOnly[d.Name] = true
				break
			}
			parent, ok := dl.decls[cur.Parent]
			if cur.Parent == "" || !ok {
				break
			}
			cur = parent
		}
	}
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			dl.ordinal[o.ID] = len(dl.ordinal)
			return true
		})
	}
	return dl
}

func validDataLayerState(s sceneformat.DataLayerState) bool {
	return s == sceneformat.DataLayerUnloaded || s == sceneformat.DataLayerLoaded || s == sceneformat.DataLayerActive
}

func dataLayerRank(s sceneformat.DataLayerState) int {
	switch s {
	case sceneformat.DataLayerUnloaded:
		return 0
	case sceneformat.DataLayerLoaded:
		return 1
	default:
		return 2
	}
}

func minDataLayerState(a, b sceneformat.DataLayerState) sceneformat.DataLayerState {
	if dataLayerRank(a) <= dataLayerRank(b) {
		return a
	}
	return b
}

// layerState returns name's effective state: the lowest configured state along its parent chain, or active for an undeclared layer.
func (dl *dataLayers) layerState(name string) sceneformat.DataLayerState {
	d, ok := dl.decls[name]
	if !ok {
		return sceneformat.DataLayerActive
	}
	eff := dl.states[name]
	for steps := 0; d.Parent != "" && steps < len(dl.decls); steps++ {
		parent, ok := dl.decls[d.Parent]
		if !ok {
			break
		}
		eff = minDataLayerState(eff, dl.states[parent.Name])
		d = parent
	}
	return eff
}

// objectState returns the effective state of an object whose own and ancestors' data layers are layers.
func (dl *dataLayers) objectState(layers []string) sceneformat.DataLayerState {
	eff := sceneformat.DataLayerActive
	for _, name := range layers {
		eff = minDataLayerState(eff, dl.layerState(name))
		if eff == sceneformat.DataLayerUnloaded {
			break
		}
	}
	return eff
}

// skipped reports whether o is never built because it lists an editor-only layer.
func (dl *dataLayers) skipped(o *sceneformat.ObjectDoc) bool {
	return slices.ContainsFunc(o.DataLayers, func(name string) bool { return dl.editorOnly[name] })
}

// prune records the blueprints of doc's objects and removes from nodes, which BuildNodes3D built for the whole document, every object the data layers leave unloaded and every editor-only one, children included, so Build gives them no geometry.
func (dl *dataLayers) prune(nodes *sceneformat.Nodes3D) {
	var idxBuf [16]int
	for li := range dl.doc.Layers {
		l := &dl.doc.Layers[li]
		dl.pruneObjects(nodes, l.Name, li, idxBuf[:0], l.Objects, nil, nil, true)
	}
}

// pruneObjects walks objs in layer layerIdx under parent, whose ancestors list the data layers inherited. When built is false, the objects are under an unloaded ancestor, so pruneObjects only records the blueprints of those that list layers of their own.
func (dl *dataLayers) pruneObjects(nodes *sceneformat.Nodes3D, layer string, layerIdx int, indices []int, objs []sceneformat.ObjectDoc, parent *sceneformat.ObjectDoc, inherited []string, built bool) {
	for i := range objs {
		o := &objs[i]
		next := append(indices, i)
		if dl.skipped(o) {
			if built {
				dropObjectNodes(nodes, o)
			}
			continue
		}
		layers := inherited
		if len(o.DataLayers) > 0 {
			layers = slices.Concat(inherited, o.DataLayers)
			dl.blueprints = append(dl.blueprints, dataLayerBlueprint{layer: layer, parent: parent, obj: o, layers: layers, path: layerObjectDocPath(layerIdx, next)})
		}
		keep := built && dl.objectState(layers) != sceneformat.DataLayerUnloaded
		if built && !keep {
			dropObjectNodes(nodes, o)
		}
		if len(o.Children) > 0 {
			dl.pruneObjects(nodes, layer, layerIdx, next, o.Children, o, layers, keep)
		}
	}
}

// dropObjectNodes detaches o's node and forgets the nodes of o and its descendants.
func dropObjectNodes(nodes *sceneformat.Nodes3D, o *sceneformat.ObjectDoc) {
	if n := nodes.Objects[o.ID]; n != nil {
		if p := n.Parent(); p != nil {
			p.RemoveChild(n)
		}
	}
	sceneformat.WalkObjects([]sceneformat.ObjectDoc{*o}, func(c, _ *sceneformat.ObjectDoc) bool {
		delete(nodes.Objects, c.ID)
		return true
	})
}

// builtNode returns the node b built for o, or nil when o is not built.
func (b *Built) builtNode(o *sceneformat.ObjectDoc) *scene3d.Node {
	n := b.Objects[o.ID]
	if n == nil || n.UserData != o {
		return nil
	}
	return n
}

// syncActive disables the node of every built object whose data layers leave it loaded but not active, and enables again those they made active, so neither the Renderer nor scene3d picking sees an inactive object.
func (dl *dataLayers) syncActive(b *Built) {
	var walk func(objs []sceneformat.ObjectDoc, parent sceneformat.DataLayerState)
	walk = func(objs []sceneformat.ObjectDoc, parent sceneformat.DataLayerState) {
		for i := range objs {
			o := &objs[i]
			n := b.builtNode(o)
			if n == nil {
				continue
			}
			eff := parent
			for _, name := range o.DataLayers {
				eff = minDataLayerState(eff, dl.layerState(name))
			}
			inactive := eff != sceneformat.DataLayerActive
			if dl.inactive[o.ID] != inactive {
				if inactive {
					dl.inactive[o.ID] = true
				} else {
					delete(dl.inactive, o.ID)
				}
				n.SetEnabled(!inactive)
			}
			walk(o.Children, eff)
		}
	}
	for li := range dl.doc.Layers {
		walk(dl.doc.Layers[li].Objects, sceneformat.DataLayerActive)
	}
}

// activeDoc returns a copy of the document holding only the objects b built and its data layers leave active, sharing everything else with the original, for the colliders a cloth collides with.
func (dl *dataLayers) activeDoc(b *Built) *sceneformat.SceneDoc {
	out := *dl.doc
	out.Layers = make([]sceneformat.LayerDoc, len(dl.doc.Layers))
	var filter func(objs []sceneformat.ObjectDoc) []sceneformat.ObjectDoc
	filter = func(objs []sceneformat.ObjectDoc) []sceneformat.ObjectDoc {
		var kept []sceneformat.ObjectDoc
		for i := range objs {
			o := &objs[i]
			if b.builtNode(o) == nil || dl.inactive[o.ID] {
				continue
			}
			c := *o
			c.Children = filter(o.Children)
			kept = append(kept, c)
		}
		return kept
	}
	for li := range dl.doc.Layers {
		out.Layers[li] = dl.doc.Layers[li]
		out.Layers[li].Objects = filter(dl.doc.Layers[li].Objects)
	}
	return &out
}

// DataLayerState returns the configured state of the data layer name, as sceneformat.BuiltScene.DataLayerState does: its initial state from SceneDoc.DataLayers until SetDataLayer changes it, and sceneformat.DataLayerActive when b is nil or its scene declares no such layer.
func (b *Built) DataLayerState(name string) sceneformat.DataLayerState {
	if b == nil || b.dataLayers == nil {
		return sceneformat.DataLayerActive
	}
	if st, ok := b.dataLayers.states[name]; ok {
		return st
	}
	return sceneformat.DataLayerActive
}

// SetDataLayer sets the state of the declared data layer name, as sceneformat.BuiltScene.SetDataLayer does, and updates the objects whose effective state changes, including those of the layers name is a parent of:
//
//   - An object that becomes loaded or active and was unloaded is built under its parent object's node, or its layer's node for a top-level object, with its children whose layers allow it, its geometry, lights, cameras, colliders (CSG colliders and, with BuildOptions.PickColliders, pick colliders) and the other entries Build would give it, each list keeping depth-first document order. A Renderer drawing b draws its drawables, particles, furs, lines, point clouds, labels and sprites from its next PrepareScene or Prepare, but not its decals, reflection probes, terrains or smoke domains, which a Renderer takes from b when it is created.
//   - An object that becomes unloaded is removed with its children: its node is detached from the tree and disabled, and its entries leave b.Objects, b's lists and maps, including CSGColliders and Cloths.
//   - An object that becomes loaded stays built with its node disabled (scene3d.Node.Enabled false), so nothing draws, picks or lights it, and becomes active again with its node enabled.
//
// A Physics from BuildPhysics keeps the bodies it was built with, from the objects active at that time: build it again after SetDataLayer. Lightmaps from the scene's sidecar apply only to the objects Build built.
//
// SetDataLayer returns an error, changing nothing, when name is not a declared layer, state is not a valid state, or an object fails to build; that failure is an *ObjectError carrying a *sceneformat.FieldError at the object's path in the scene, as Build reports it.
func (b *Built) SetDataLayer(name string, state sceneformat.DataLayerState) error {
	if b == nil {
		return errors.New("scenemodel: SetDataLayer on a nil Built")
	}
	dl := b.dataLayers
	if dl == nil {
		return fmt.Errorf("scenemodel: unknown data layer %q", name)
	}
	if _, ok := dl.decls[name]; !ok {
		return fmt.Errorf("scenemodel: unknown data layer %q", name)
	}
	if !validDataLayerState(state) {
		return fmt.Errorf("scenemodel: data layer %q has invalid state %q", name, state)
	}
	prev := dl.states[name]
	if prev == state {
		return nil
	}
	dl.states[name] = state
	// A single layer's state only rises or falls, so one call either loads objects or unloads them.
	if dataLayerRank(state) > dataLayerRank(prev) {
		if err := b.loadDataLayerObjects(); err != nil {
			dl.states[name] = prev
			// The load disabled and enabled nodes by the new state before it failed.
			dl.syncActive(b)
			return err
		}
	} else {
		b.unloadDataLayerObjects()
	}
	dl.syncActive(b)
	return nil
}

// loadRoot is a blueprint SetDataLayer builds, with the node it is built under.
type loadRoot struct {
	bp    *dataLayerBlueprint
	node  *scene3d.Node
	under *scene3d.Node
}

// loadDataLayerObjects builds every blueprint the data layers no longer leave unloaded and that is not built yet, attaches it, and merges what it built into b's lists in document order. On failure it puts b back as it was.
func (b *Built) loadDataLayerObjects() error {
	dl := b.dataLayers
	if dl.builder == nil {
		return nil
	}
	var roots []loadRoot
	var added []string
	for i := range dl.blueprints {
		bp := &dl.blueprints[i]
		if dl.objectState(bp.layers) == sceneformat.DataLayerUnloaded || b.Objects[bp.obj.ID] != nil {
			continue
		}
		under := b.Layers[bp.layer]
		if bp.parent != nil {
			// A parent that is not built leaves bp unloaded with it.
			under = b.builtNode(bp.parent)
		}
		if under == nil {
			continue
		}
		roots = append(roots, loadRoot{bp: bp, node: b.newDataLayerNodes(bp.obj, bp.layers, &added), under: under})
	}
	if len(roots) == 0 {
		return nil
	}
	mark := b.markLists()
	clothMap, clothList := b.Cloths, b.ClothList
	fail := func(err error) error {
		b.rollbackLoad(roots, added, mark, clothMap)
		return err
	}
	bld := dl.builder
	// GeometryChanged and BuildSoftBodies give out MeshIDs by raising b.Meshes, so the builder continues above them rather than handing their IDs to other geometry.
	bld.nextMeshID = max(bld.nextMeshID, uint32(b.Meshes))
	for _, r := range roots {
		if err := b.buildDataLayerObject(r.bp.obj, r.bp.parent, r.bp.layer, r.bp.path); err != nil {
			return fail(err)
		}
	}
	for _, r := range roots {
		if err := r.under.AddChild(r.node); err != nil {
			return fail(fmt.Errorf("scenemodel: object %q: %w", r.bp.obj.ID, err))
		}
	}
	if err := bld.finalizeEnvelopeSkins(); err != nil {
		return fail(err)
	}
	bld.finalizeCSGColliders()
	if len(bld.pendingCloths) > 0 {
		// A cloth collides only with the objects the data layers leave active, the ones just loaded included.
		dl.syncActive(b)
		// finalizeCloths makes the maps anew for the cloths it finalizes, so the earlier cloths are put back beside them.
		err := bld.finalizeCloths(dl.activeDoc(b))
		newMap, newList := b.Cloths, b.ClothList
		b.Cloths, b.ClothList = clothMap, clothList
		if err != nil {
			return fail(err)
		}
		if b.Cloths == nil {
			b.Cloths = make(map[string]*Cloth, len(newMap))
		}
		for id, c := range newMap {
			b.Cloths[id] = c
		}
		b.ClothList = append(b.ClothList, newList...)
	}
	for _, em := range b.Emitters3D[mark.lists[emittersList]:] {
		em.applyTransform()
	}
	b.Meshes, b.Materials = int(bld.nextMeshID), int(bld.nextMatID)
	if dl.opts.PickColliders {
		attachMeshColliders(b.Drawables[mark.lists[drawablesList]:])
	}
	if len(b.GLTFAnimations) > mark.lists[gltfAnimationsList] {
		b.UpdateSkinBounds()
	}
	for _, r := range roots {
		dl.segments = append(dl.segments, b.newSegment(r.node, mark))
	}
	b.mergeLoaded(mark)
	dl.revision++
	return nil
}

// newDataLayerNodes makes the nodes of o and of its descendants that their data layers do not leave unloaded, under the node it returns for o, and records them in b.Objects and their IDs in added. Their ancestors list the data layers inherited.
func (b *Built) newDataLayerNodes(o *sceneformat.ObjectDoc, inherited []string, added *[]string) *scene3d.Node {
	n := sceneformat.NewObjectNode3D(o)
	b.Objects[o.ID] = n
	*added = append(*added, o.ID)
	for i := range o.Children {
		c := &o.Children[i]
		if b.dataLayers.skipped(c) {
			continue
		}
		layers := inherited
		if len(c.DataLayers) > 0 {
			layers = slices.Concat(inherited, c.DataLayers)
		}
		if b.dataLayers.objectState(layers) == sceneformat.DataLayerUnloaded {
			continue
		}
		// AddChild cannot fail on a node made just now.
		_ = n.AddChild(b.newDataLayerNodes(c, layers, added))
	}
	return n
}

// buildDataLayerObject gives o, at path in the document, and its descendants that newDataLayerNodes made nodes for their geometry, lights and the rest, as Build does.
func (b *Built) buildDataLayerObject(o, parent *sceneformat.ObjectDoc, layer string, path []string) error {
	var pathBuf [16]string
	scratch := append(pathBuf[:0], path...)
	return b.buildDataLayerObjectWalk(o, parent, layer, scratch)
}

func (b *Built) buildDataLayerObjectWalk(o, parent *sceneformat.ObjectDoc, layer string, path []string) error {
	n := b.builtNode(o)
	b.objectOrder = append(b.objectOrder, o.ID)
	docPath := path
	if o.Skin != nil {
		docPath = slices.Clone(path)
	}
	if err := b.dataLayers.builder.object(o, parent, n, layer, docPath); err != nil {
		return &ObjectError{Layer: layer, Object: o.ID, Err: locateBuildError(err, path)}
	}
	for i := range o.Children {
		c := &o.Children[i]
		if b.builtNode(c) == nil {
			continue
		}
		if err := b.buildDataLayerObjectWalk(c, o, layer, append(path, "children", strconv.Itoa(i))); err != nil {
			return err
		}
	}
	return nil
}

// rollbackLoad undoes a failed loadDataLayerObjects.
func (b *Built) rollbackLoad(roots []loadRoot, added []string, mark listMark, clothMap map[string]*Cloth) {
	for _, r := range roots {
		if p := r.node.Parent(); p != nil {
			p.RemoveChild(r.node)
		}
	}
	for _, id := range added {
		b.forgetObject(id)
	}
	b.Cloths = clothMap
	b.truncateLists(mark)
	bld := b.dataLayers.builder
	bld.pendingCSGColliders = nil
	bld.pendingCloths = nil
	bld.pendingEnvelopeSkins = nil
	b.Meshes, b.Materials = int(bld.nextMeshID), int(bld.nextMatID)
}

// forgetObject removes object id from b.Objects and from the maps b keys by object ID.
func (b *Built) forgetObject(id string) {
	delete(b.Objects, id)
	delete(b.Models, id)
	delete(b.GridMaps, id)
	delete(b.Terrains, id)
	delete(b.CSGColliders, id)
	delete(b.Cloths, id)
	delete(b.dataLayers.inactive, id)
}

// unloadDataLayerObjects removes every built blueprint the data layers now leave unloaded.
func (b *Built) unloadDataLayerObjects() {
	dl := b.dataLayers
	for i := range dl.blueprints {
		bp := &dl.blueprints[i]
		if n := b.builtNode(bp.obj); n != nil && dl.objectState(bp.layers) == sceneformat.DataLayerUnloaded {
			b.removeObjectSubtree(n)
		}
	}
}

// removeObjectSubtree detaches and disables root, the node of a built object, and removes it, its descendants and everything built on their nodes from b. Disabling the node keeps a Renderer that registered its parts from drawing them.
func (b *Built) removeObjectSubtree(root *scene3d.Node) {
	dl := b.dataLayers
	gone := make(map[*scene3d.Node]bool)
	ids := make(map[string]bool)
	var walk func(n *scene3d.Node)
	walk = func(n *scene3d.Node) {
		gone[n] = true
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil && b.Objects[o.ID] == n {
			ids[o.ID] = true
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(root)
	if p := root.Parent(); p != nil {
		p.RemoveChild(root)
	}
	root.SetEnabled(false)
	for id := range ids {
		b.forgetObject(id)
	}
	if len(b.Cloths) == 0 {
		b.Cloths = nil
	}
	for _, l := range b.lists() {
		l.removeNodes(gone)
	}
	b.objectOrder = slices.DeleteFunc(b.objectOrder, func(id string) bool { return ids[id] })
	if len(b.ClothList) == 0 {
		b.ClothList = nil
	}
	dl.segments = slices.DeleteFunc(dl.segments, func(s *dataLayerSegment) bool {
		if gone[s.root] {
			s.live = false
			return true
		}
		return false
	})
	dl.revision++
}

// newSegment returns the segment of the objects loaded under root: its share of the entries b's lists gained since mark, in a Built a Renderer can add.
func (b *Built) newSegment(root *scene3d.Node, mark listMark) *dataLayerSegment {
	in := make(map[*scene3d.Node]bool)
	var walk func(n *scene3d.Node)
	walk = func(n *scene3d.Node) {
		in[n] = true
		for _, c := range n.Children() {
			walk(c)
		}
	}
	walk(root)
	view := &Built{
		Drawables:   entriesUnder(b.Drawables, mark.lists[drawablesList], drawableNode, in),
		Emitters3D:  entriesUnder(b.Emitters3D, mark.lists[emittersList], emitterNode, in),
		Effects3D:   entriesUnder(b.Effects3D, mark.lists[effectsList], effectNode, in),
		Furs:        entriesUnder(b.Furs, mark.lists[fursList], furNode, in),
		Lines:       entriesUnder(b.Lines, mark.lists[linesList], lineNode, in),
		PointClouds: entriesUnder(b.PointClouds, mark.lists[pointCloudsList], pointCloudNode, in),
		Labels3D:    entriesUnder(b.Labels3D, mark.lists[labelsList], labelNode, in),
		Sprites3D:   entriesUnder(b.Sprites3D, mark.lists[spritesList], spriteNode, in),
		Occluders:   entriesUnder(b.Occluders, mark.lists[occludersList], occluderNode, in),
		Meshes:      b.Meshes,
		Materials:   b.Materials,
		models:      b.models,
	}
	return &dataLayerSegment{root: root, view: view, live: true}
}

func entriesUnder[T any](s []T, mark int, node func(T) *scene3d.Node, in map[*scene3d.Node]bool) []T {
	var out []T
	for _, e := range s[mark:] {
		if in[node(e)] {
			out = append(out, e)
		}
	}
	return out
}

// nodeOrdinal returns the document position of the object that owns n: the nearest object node at or above n.
func (b *Built) nodeOrdinal(n *scene3d.Node) int {
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil && b.Objects[o.ID] == n {
			if ord, ok := b.dataLayers.ordinal[o.ID]; ok {
				return ord
			}
			return -1
		}
	}
	return -1
}

// mergeLoaded moves the entries b's lists gained since mark among the earlier ones, so every list keeps depth-first document order.
func (b *Built) mergeLoaded(mark listMark) {
	for _, l := range b.lists() {
		l.mergeTail(mark.lists[l.kind()], b.nodeOrdinal)
	}
	ord := b.dataLayers.ordinal
	b.objectOrder = mergeTail(b.objectOrder, mark.order, func(id string) int { return ord[id] })
}

// mergeTail moves s[mark:] among s[:mark] by ord, keeping the relative order of the earlier entries and placing each later one after every earlier entry whose ord is not greater.
func mergeTail[T any](s []T, mark int, ord func(T) int) []T {
	if mark <= 0 || mark >= len(s) {
		return s
	}
	old := slices.Clone(s[:mark])
	oldOrd := make([]int, len(old))
	for i, e := range old {
		oldOrd[i] = ord(e)
	}
	type tagged struct {
		e   T
		ord int
	}
	added := make([]tagged, 0, len(s)-mark)
	for _, e := range s[mark:] {
		added = append(added, tagged{e: e, ord: ord(e)})
	}
	slices.SortStableFunc(added, func(a, b tagged) int { return a.ord - b.ord })
	out := s[:0]
	i := 0
	for _, a := range added {
		for i < len(old) && oldOrd[i] <= a.ord {
			out = append(out, old[i])
			i++
		}
		out = append(out, a.e)
	}
	return append(out, old[i:]...)
}

// The lists of a Built that data layers add entries to and remove them from, indexing listMark.lists. Every list of Built whose entries are built on a node belongs here, which TestDataLayerListsCoverBuilt checks.
const (
	drawablesList = iota
	skinsList
	terrainsList
	clothsList
	occludersList
	lightsList
	camerasList
	reflectionProbesList
	planarReflectionProbesList
	lightProbeGridsList
	fogVolumesList
	smokeDomainsList
	decalsList
	emittersList
	effectsList
	labelsList
	spritesList
	fursList
	linesList
	pointCloudsList
	socketsList
	csgCollidersList
	gltfAnimationsList
	listCount
)

// listMark holds the lengths of a Built's lists before a load.
type listMark struct {
	lists [listCount]int
	order int
}

// builtList is one of a Built's lists, each entry built on a node.
type builtList interface {
	kind() int
	length() int
	truncate(n int)
	removeNodes(gone map[*scene3d.Node]bool)
	mergeTail(mark int, ord func(*scene3d.Node) int)
}

type nodeList[T any] struct {
	k    int
	s    *[]T
	node func(T) *scene3d.Node
}

func (l nodeList[T]) kind() int   { return l.k }
func (l nodeList[T]) length() int { return len(*l.s) }

func (l nodeList[T]) truncate(n int) {
	clear((*l.s)[n:])
	*l.s = (*l.s)[:n]
}

func (l nodeList[T]) removeNodes(gone map[*scene3d.Node]bool) {
	*l.s = slices.DeleteFunc(*l.s, func(e T) bool { return gone[l.node(e)] })
}

func (l nodeList[T]) mergeTail(mark int, ord func(*scene3d.Node) int) {
	*l.s = mergeTail(*l.s, mark, func(e T) int { return ord(l.node(e)) })
}

func drawableNode(d *Drawable) *scene3d.Node {
	if d == nil {
		return nil
	}
	return d.Node
}

func emitterNode(e *Emitter3D) *scene3d.Node {
	if e == nil {
		return nil
	}
	return e.Node
}

func effectNode(e *Effect3D) *scene3d.Node {
	if e == nil {
		return nil
	}
	return e.Node
}

func furNode(f *Fur) *scene3d.Node {
	if f == nil {
		return nil
	}
	return f.Node
}

func labelNode(l *Label3D) *scene3d.Node {
	if l == nil {
		return nil
	}
	return l.Node
}

func spriteNode(s *Sprite3D) *scene3d.Node {
	if s == nil {
		return nil
	}
	return s.Node
}

func lineNode(l *LineDrawable) *scene3d.Node {
	if l == nil {
		return nil
	}
	return l.Node
}

func pointCloudNode(p *PointCloudDrawable) *scene3d.Node {
	if p == nil {
		return nil
	}
	return p.Node
}

func occluderNode(o Occluder) *scene3d.Node { return o.Node }

func (b *Built) lists() [listCount]builtList {
	return [listCount]builtList{
		nodeList[*Drawable]{drawablesList, &b.Drawables, drawableNode},
		nodeList[*Skin]{skinsList, &b.Skins, func(s *Skin) *scene3d.Node {
			if s == nil {
				return nil
			}
			return s.Node
		}},
		nodeList[*Terrain]{terrainsList, &b.TerrainList, func(t *Terrain) *scene3d.Node {
			if t == nil {
				return nil
			}
			return t.Node
		}},
		nodeList[*Cloth]{clothsList, &b.ClothList, func(c *Cloth) *scene3d.Node {
			if c == nil {
				return nil
			}
			return c.Node
		}},
		nodeList[Occluder]{occludersList, &b.Occluders, occluderNode},
		nodeList[*Light]{lightsList, &b.Lights, func(l *Light) *scene3d.Node {
			if l == nil {
				return nil
			}
			return l.Node
		}},
		nodeList[*Camera]{camerasList, &b.Cameras, func(c *Camera) *scene3d.Node {
			if c == nil {
				return nil
			}
			return c.Node
		}},
		nodeList[*ReflectionProbe]{reflectionProbesList, &b.ReflectionProbes, func(p *ReflectionProbe) *scene3d.Node {
			if p == nil {
				return nil
			}
			return p.Node
		}},
		nodeList[*PlanarReflectionProbe]{planarReflectionProbesList, &b.PlanarReflectionProbes, func(p *PlanarReflectionProbe) *scene3d.Node {
			if p == nil {
				return nil
			}
			return p.Node
		}},
		nodeList[*LightProbeGrid]{lightProbeGridsList, &b.LightProbeGrids, func(g *LightProbeGrid) *scene3d.Node {
			if g == nil {
				return nil
			}
			return g.Node
		}},
		nodeList[*FogVolume]{fogVolumesList, &b.FogVolumes, func(f *FogVolume) *scene3d.Node {
			if f == nil {
				return nil
			}
			return f.Node
		}},
		nodeList[*SmokeDomain]{smokeDomainsList, &b.SmokeDomains, func(s *SmokeDomain) *scene3d.Node {
			if s == nil {
				return nil
			}
			return s.Node
		}},
		nodeList[*Decal]{decalsList, &b.Decals, func(d *Decal) *scene3d.Node {
			if d == nil {
				return nil
			}
			return d.Node
		}},
		nodeList[*Emitter3D]{emittersList, &b.Emitters3D, emitterNode},
		nodeList[*Effect3D]{effectsList, &b.Effects3D, effectNode},
		nodeList[*Label3D]{labelsList, &b.Labels3D, labelNode},
		nodeList[*Sprite3D]{spritesList, &b.Sprites3D, spriteNode},
		nodeList[*Fur]{fursList, &b.Furs, furNode},
		nodeList[*LineDrawable]{linesList, &b.Lines, lineNode},
		nodeList[*PointCloudDrawable]{pointCloudsList, &b.PointClouds, pointCloudNode},
		nodeList[Socket]{socketsList, &b.Sockets, func(s Socket) *scene3d.Node { return s.ModelNode }},
		nodeList[csgColliderSource]{csgCollidersList, &b.csgColliders, func(c csgColliderSource) *scene3d.Node { return c.node }},
		nodeList[*GLTFAnimation]{gltfAnimationsList, &b.GLTFAnimations, func(a *GLTFAnimation) *scene3d.Node {
			if a == nil {
				return nil
			}
			return a.Node
		}},
	}
}

func (b *Built) markLists() listMark {
	var m listMark
	for _, l := range b.lists() {
		m.lists[l.kind()] = l.length()
	}
	m.order = len(b.objectOrder)
	return m
}

func (b *Built) truncateLists(m listMark) {
	for _, l := range b.lists() {
		l.truncate(m.lists[l.kind()])
	}
	clear(b.objectOrder[m.order:])
	b.objectOrder = b.objectOrder[:m.order]
}

// syncDataLayers adds a handle for every segment of objects Built.SetDataLayer loaded since the last call, and removes the handles of the segments it unloaded.
func (r *Renderer) syncDataLayers() error {
	dl := r.built.dataLayers
	if dl == nil || dl.revision == r.dataLayerRevision {
		return nil
	}
	for s, h := range r.dataLayerHandles {
		if !s.live {
			r.Remove(h)
			delete(r.dataLayerHandles, s)
		}
	}
	for _, s := range dl.segments {
		if _, ok := r.dataLayerHandles[s]; ok {
			continue
		}
		h, err := r.Add(s.view)
		if err != nil {
			return fmt.Errorf("scenemodel: data layer objects under %q: %w", s.root.Name, err)
		}
		r.dataLayerHandles[s] = h
	}
	r.dataLayerRevision = dl.revision
	return nil
}
