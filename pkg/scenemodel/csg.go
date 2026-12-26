package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"golang.org/x/image/font/sfnt"
)

const maxCSGCacheEntries = 128

// csgError is an error found while evaluating a CSG subtree, at the field rel leads to from the subtree's root object, such as ["children", "0", "csg"]. Build and BakeCSG turn it into a *sceneformat.FieldError at the field's document path with locateCSGError.
type csgError struct {
	rel        []string
	skipLevels int
	err        error
}

func (e *csgError) Error() string { return e.err.Error() }
func (e *csgError) Unwrap() error { return e.err }

// prependCSGErrorChild prepends ["children", strconv.Itoa(childIdx)] to a *csgError while unwinding a CSG subtree, skipping levels above an inherited field's declaration.
func prependCSGErrorChild(err error, childIdx int) error {
	var ce *csgError
	if !errors.As(err, &ce) {
		return err
	}
	if ce.skipLevels > 0 {
		ce.skipLevels--
		return err
	}
	rel := make([]string, 0, len(ce.rel)+2)
	rel = append(rel, "children", strconv.Itoa(childIdx))
	rel = append(rel, ce.rel...)
	ce.rel = rel
	return err
}

// locateCSGError returns err with a *csgError in it replaced by a *sceneformat.FieldError at the CSG root object's document path root followed by the error's relative path, so a tool can point at the field. A nil root (the object is not in the document) drops the path and keeps the message.
func locateCSGError(err error, root []string) error {
	var ce *csgError
	if !errors.As(err, &ce) {
		return err
	}
	if root == nil {
		return ce.err
	}
	path := make([]string, 0, len(root)+len(ce.rel))
	path = append(path, root...)
	path = append(path, ce.rel...)
	return &sceneformat.FieldError{Path: path, Err: ce.err}
}

// objectDocPath returns the document path of target among objs, the sequence at base (such as ["layers", "0", "objects"]), or nil when target is not one of objs or their descendants.
func objectDocPath(base []string, objs []sceneformat.ObjectDoc, target *sceneformat.ObjectDoc) []string {
	var stackBuf [16]int
	indices, ok := findObjectIndices(objs, target, stackBuf[:0])
	if !ok {
		return nil
	}
	return appendObjectIndices(base, indices)
}

func findObjectIndices(objs []sceneformat.ObjectDoc, target *sceneformat.ObjectDoc, stack []int) ([]int, bool) {
	for i := range objs {
		next := append(stack, i)
		if &objs[i] == target {
			return next, true
		}
		if len(objs[i].Children) > 0 {
			if found, ok := findObjectIndices(objs[i].Children, target, next); ok {
				return found, true
			}
		}
	}
	return nil, false
}

func appendObjectIndices(base []string, indices []int) []string {
	if len(indices) == 0 {
		return slices.Clone(base)
	}
	out := make([]string, 0, len(base)+2*len(indices)-1)
	out = append(out, base...)
	for i, idx := range indices {
		if i > 0 {
			out = append(out, "children")
		}
		out = append(out, strconv.Itoa(idx))
	}
	return out
}

func layerObjectDocPath(layerIdx int, indices []int) []string {
	extra := 0
	if len(indices) > 0 {
		extra = 2*len(indices) - 1
	}
	out := make([]string, 0, 3+extra)
	out = append(out, "layers", strconv.Itoa(layerIdx), "objects")
	for i, idx := range indices {
		if i > 0 {
			out = append(out, "children")
		}
		out = append(out, strconv.Itoa(idx))
	}
	return out
}

func walkObjectIndices(objs []sceneformat.ObjectDoc, parent *sceneformat.ObjectDoc, indices []int, fn func(o, parent *sceneformat.ObjectDoc, indices []int) bool) bool {
	for i := range objs {
		o := &objs[i]
		next := append(indices, i)
		if !fn(o, parent, next) {
			return false
		}
		if len(o.Children) > 0 && !walkObjectIndices(o.Children, o, next, fn) {
			return false
		}
	}
	return true
}

type csgCacheEntry struct {
	// result is the drawn mesh: the CSG result, Loop-subdivided when the root object sets subdivide.
	result csg.Result
	// collider is the unsubdivided CSG mesh, which a generated TriMeshCollider uses.
	collider  render3d.Mesh
	submeshes []csg.SubMesh
	materials []string
}

var csgCache = struct {
	mu      sync.RWMutex
	entries map[[32]byte]csgCacheEntry
	hits    atomic.Uint64
	misses  atomic.Uint64
}{
	entries: make(map[[32]byte]csgCacheEntry),
}

// ClearCSGCache removes all cached CSG evaluation results.
func ClearCSGCache() {
	csgCache.mu.Lock()
	defer csgCache.mu.Unlock()
	clear(csgCache.entries)
	csgCache.hits.Store(0)
	csgCache.misses.Store(0)
}

// csgCacheStats returns cumulative cache hits and misses for tests.
func csgCacheStats() (hits, misses uint64) {
	return csgCache.hits.Load(), csgCache.misses.Load()
}

type pendingCSGCollider struct {
	id    string
	node  *scene3d.Node
	mesh  render3d.Mesh
	layer uint32
	mask  uint32
}

// csgColliderSource is what a Built keeps to rebake one CSG collider: its node, its collision mesh in the node's local space, and the world matrix the current Built.CSGColliders entry was baked with.
type csgColliderSource struct {
	id    string
	node  *scene3d.Node
	mesh  render3d.Mesh
	world math3d.Mat4
}

// AddCSGCollidersToWorld registers every CSG TriMeshCollider built in b with w in deterministic object-ID order and returns the added colliders. It calls RefreshCSGColliders first, so the colliders sit at their nodes' current pose.
func (b *Built) AddCSGCollidersToWorld(w *physics3d.World) []*physics3d.TriMeshCollider {
	if b == nil || w == nil || len(b.CSGColliders) == 0 {
		return nil
	}
	b.RefreshCSGColliders()
	ids := slices.Sorted(maps.Keys(b.CSGColliders))
	added := make([]*physics3d.TriMeshCollider, 0, len(ids))
	for _, id := range ids {
		tm := b.CSGColliders[id]
		if tm == nil {
			continue
		}
		w.AddTriMesh(tm)
		added = append(added, tm)
	}
	return added
}

// RefreshCSGColliders rebakes each Built.CSGColliders entry whose node's world transform (including any moved ancestor) has changed since the entry was baked, so the collider sits at the node's current pose, and returns the IDs it rebaked in sorted order, or nil when nothing moved.
//
// A rebaked entry is a new *physics3d.TriMeshCollider in the map; the one it replaces is left untouched, so a world that already holds it keeps colliding where it was. The new collider keeps the old one's Tag, Layer, Mask, Friction, Restitution, StaticFriction and combine modes. Entries a caller removed from the map, or set to nil, stay that way. BuildPhysics, AddCSGCollidersToWorld and the cutscene ragdoll track call it before they read the map.
func (b *Built) RefreshCSGColliders() []string {
	if b == nil {
		return nil
	}
	var changed []string
	for i := range b.csgColliders {
		src := &b.csgColliders[i]
		old := b.CSGColliders[src.id]
		if old == nil {
			continue
		}
		world := src.node.WorldTransform().ToMat4()
		if world == src.world {
			continue
		}
		tm := csg.ColliderFromMesh(src.mesh, world)
		tm.Tag = old.Tag
		tm.Layer = old.Layer
		tm.Mask = old.Mask
		tm.Friction = old.Friction
		tm.Restitution = old.Restitution
		tm.StaticFriction = old.StaticFriction
		tm.FrictionCombine = old.FrictionCombine
		tm.RestitutionCombine = old.RestitutionCombine
		b.CSGColliders[src.id] = tm
		src.world = world
		changed = append(changed, src.id)
	}
	slices.Sort(changed)
	return changed
}

// initCSGIndex collects every Path3D object in doc so polygon path extrusions
// can resolve their target Path3D by object ID.
func (b *builder) initCSGIndex(doc *sceneformat.SceneDoc) {
	b.path3Ds = make(map[string]*sceneformat.ObjectDoc)
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Path3D != nil {
				b.path3Ds[o.ID] = o
			}
			return true
		})
	}
}

// finalizeCSGColliders builds world-space physics3d.TriMeshCollider entries once all scene nodes have been attached under the caller's parent node, and keeps each local-space mesh so Built.RefreshCSGColliders can rebake it at a later pose.
func (b *builder) finalizeCSGColliders() {
	if len(b.pendingCSGColliders) == 0 {
		return
	}
	if b.built.CSGColliders == nil {
		b.built.CSGColliders = make(map[string]*physics3d.TriMeshCollider, len(b.pendingCSGColliders))
	}
	b.built.csgColliders = slices.Grow(b.built.csgColliders, len(b.pendingCSGColliders))
	for _, p := range b.pendingCSGColliders {
		world := p.node.WorldTransform().ToMat4()
		tm := csg.ColliderFromMesh(p.mesh, world)
		tm.Tag = p.id
		tm.Layer = physics3d.LayerMask(p.layer)
		tm.Mask = physics3d.LayerMask(p.mask)
		b.built.CSGColliders[p.id] = tm
		b.built.csgColliders = append(b.built.csgColliders, csgColliderSource{id: p.id, node: p.node, mesh: p.mesh, world: world})
	}
	b.pendingCSGColliders = nil
}

// csgObject evaluates a root CSG object (combiner or standalone primitive) at
// node n, attaches its per-material Parts, and queues a TriMeshCollider when
// collision: true is set.
func (b *builder) csgObject(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	key, entry, err := b.evaluateCSG(o, n)
	if err != nil {
		return err
	}
	if len(entry.submeshes) > 0 {
		parts := make([]Part, 0, len(entry.submeshes))
		for _, sm := range entry.submeshes {
			matPath := ""
			if sm.MaterialID >= 0 && sm.MaterialID < len(entry.materials) {
				matPath = entry.materials[sm.MaterialID]
			}
			var (
				mat    Material
				matID  uint32
				matKey materialKey
				err    error
			)
			if o.LocalMaterial && matPath != "" && matPath == o.Material {
				mat, matID, matKey, err = b.fileMaterialLocal(matPath)
			} else {
				mat, matID, matKey, err = b.primitiveMaterial(matPath)
			}
			if err != nil {
				if rel := csgMaterialPath(o, matPath); rel != nil {
					return &csgError{rel: rel, err: err}
				}
				return err
			}
			mk := meshKey{csgHash: key, prim: sm.MaterialID, uvFrom: -1, valid: true}
			subMesh := sm.Mesh
			var colors []math3d.Vec4
			if mat.VertexColors && len(subMesh.LinearColors) == len(subMesh.Positions) {
				colors, mk.colors = subMesh.LinearColors, true
			} else {
				// Colors a csg.mesh operand brought in draw only when the material asks for them.
				subMesh.LinearColors = nil
			}
			mesh, tangents, err := withNormalMapTangents(subMesh, &mat, nil)
			if err != nil {
				return err
			}
			mk.tangents = tangents
			parts = append(parts, Part{
				Mesh:         mesh,
				VertexColors: colors,
				MeshID:       b.meshID(mk),
				Material:     mat,
				MaterialID:   matID,
				meshKey:      mk,
				materialKey:  matKey,
			})
		}
		b.attach(o.ID, n, parts)
	}
	if o.CSG.Collision && len(entry.collider.Indices) > 0 {
		b.pendingCSGColliders = append(b.pendingCSGColliders, pendingCSGCollider{
			id:    o.ID,
			node:  n,
			mesh:  entry.collider,
			layer: o.CSG.CollisionLayer,
			mask:  o.CSG.CollisionMask,
		})
	}
	return nil
}

// csgMaterialPath finds the document-relative field whose material value
// supplies path to a CSG shape. Material values inherit from ancestors.
func csgMaterialPath(root *sceneformat.ObjectDoc, path string) []string {
	var stackBuf [16]int
	indices, ok := findCSGMaterialIndices(root, "", path, stackBuf[:0])
	if !ok {
		return nil
	}
	out := make([]string, 0, 2*len(indices)+1)
	for _, idx := range indices {
		out = append(out, "children", strconv.Itoa(idx))
	}
	return append(out, "material")
}

func findCSGMaterialIndices(o *sceneformat.ObjectDoc, inherited, target string, stack []int) ([]int, bool) {
	current := o.Material
	if current == "" {
		current = inherited
	}
	if current == target && o.Material != "" {
		return stack, true
	}
	for i := range o.Children {
		if o.Children[i].CSG == nil {
			continue
		}
		if found, ok := findCSGMaterialIndices(&o.Children[i], current, target, append(stack, i)); ok {
			return found, true
		}
	}
	return nil, false
}

// csgEvalPrep holds pre-resolved external dependencies (curves, meshes and fonts) and
// the deterministic material table collected before hashing and evaluating a
// CSG subtree.
type csgEvalPrep struct {
	matIDs    map[string]int
	materials []string
	curves    map[*sceneformat.ObjectDoc]csgPath
	meshes    map[*sceneformat.ObjectDoc]csgMesh
	fonts     map[*sceneformat.ObjectDoc]*sfnt.Font
}

// csgMesh is a csg.mesh file as loadCSGMesh reads it: its triangles in one mesh, and, when only some of its primitives have TEXCOORD_0, which vertices have UVs (nil when all or none do).
type csgMesh struct {
	mesh  render3d.Mesh
	hasUV []bool
}

func (p *csgEvalPrep) materialID(path string) int {
	if p.matIDs != nil {
		if id, ok := p.matIDs[path]; ok {
			return id
		}
		id := len(p.materials)
		p.matIDs[path] = id
		p.materials = append(p.materials, path)
		return id
	}
	if id := slices.Index(p.materials, path); id >= 0 {
		return id
	}
	id := len(p.materials)
	p.materials = append(p.materials, path)
	if len(p.materials) >= 8 {
		p.matIDs = make(map[string]int, len(p.materials))
		for i, m := range p.materials {
			p.matIDs[m] = i
		}
	}
	return id
}

// csgHasher buffers writes to a SHA-256 hash so hashing primitives and strings
// does not allocate per field.
type csgHasher struct {
	h   hash.Hash
	buf [256]byte
	n   int
}

func (c *csgHasher) reset() {
	if c.h == nil {
		c.h = sha256.New()
	} else {
		c.h.Reset()
	}
	c.n = 0
}

func (c *csgHasher) flush() {
	if c.n > 0 {
		_, _ = c.h.Write(c.buf[:c.n])
		c.n = 0
	}
}

func (c *csgHasher) writeUint32(v uint32) {
	if c.n+4 > len(c.buf) {
		c.flush()
	}
	binary.LittleEndian.PutUint32(c.buf[c.n:], v)
	c.n += 4
}

func (c *csgHasher) writeFloat32(f float32) {
	if f == 0 {
		f = 0 // normalize -0
	}
	c.writeUint32(math.Float32bits(f))
}

func (c *csgHasher) writeBool(v bool) {
	if c.n >= len(c.buf) {
		c.flush()
	}
	if v {
		c.buf[c.n] = 1
	} else {
		c.buf[c.n] = 0
	}
	c.n++
}

func (c *csgHasher) writeString(s string) {
	c.writeUint32(uint32(len(s)))
	for len(s) > 0 {
		if c.n == len(c.buf) {
			c.flush()
		}
		copied := copy(c.buf[c.n:], s)
		c.n += copied
		s = s[copied:]
	}
}

func (c *csgHasher) writeBytes(p []byte) {
	if len(p) >= len(c.buf) {
		c.flush()
		_, _ = c.h.Write(p)
		return
	}
	if c.n+len(p) > len(c.buf) {
		c.flush()
	}
	c.n += copy(c.buf[c.n:], p)
}

func (c *csgHasher) sum() [32]byte {
	c.flush()
	var key [32]byte
	c.h.Sum(key[:0])
	return key
}

func (b *builder) evaluateCSG(o *sceneformat.ObjectDoc, n *scene3d.Node) ([32]byte, csgCacheEntry, error) {
	var matBuf [4]string
	prep := csgEvalPrep{
		materials: matBuf[:0],
	}
	b.csgHash.reset()
	h := &b.csgHash
	if err := b.hashCSGSubtree(h, o, true, n, "", 0, &prep); err != nil {
		return [32]byte{}, csgCacheEntry{}, err
	}
	levels := subdivideLevels(o)
	if levels > 0 {
		// Appended after the whole subtree, so a scene without subdivide keeps the key it had.
		h.writeString("subdivide")
		h.writeUint32(uint32(levels))
	}
	key := h.sum()

	csgCache.mu.RLock()
	cached, ok := csgCache.entries[key]
	csgCache.mu.RUnlock()
	if ok {
		csgCache.hits.Add(1)
		return key, cached, nil
	}

	solid, err := b.evalCSGNode(o, "", &prep)
	if err != nil {
		return [32]byte{}, csgCacheEntry{}, err
	}
	res := solid.ToMesh()
	shadingMode, err := csg.ParseShadingMode(o.CSG.Shading)
	if err != nil {
		return [32]byte{}, csgCacheEntry{}, &csgError{rel: []string{"csg", "shading"}, err: err}
	}
	entry := csgCacheEntry{
		result:    res,
		collider:  res.Mesh,
		materials: slices.Clone(prep.materials),
	}
	if levels > 0 && len(res.Mesh.Indices) > 0 {
		sub, err := res.Mesh.Subdivide(levels)
		if err != nil {
			return [32]byte{}, csgCacheEntry{}, &csgError{rel: []string{"subdivide"}, err: fmt.Errorf("csg object %q subdivide: %w", o.ID, err)}
		}
		// Subdivide keeps triangle order, 4^levels children per parent triangle, so each child keeps its parent's material.
		ids := make([]int, len(sub.Indices)/3)
		for i := range ids {
			ids[i] = res.MaterialIDs[i>>(2*levels)]
		}
		entry.result = csg.Result{Mesh: sub, MaterialIDs: ids}
	}
	if shadingMode != csg.ShadingAuto {
		entry.result = entry.result.Shade(shadingMode, o.CSG.EffectiveSmoothAngle())
	}
	entry.submeshes = entry.result.SubMeshes()

	csgCache.mu.Lock()
	if len(csgCache.entries) >= maxCSGCacheEntries {
		clear(csgCache.entries)
	}
	csgCache.entries[key] = entry
	csgCache.mu.Unlock()
	csgCache.misses.Add(1)
	return key, entry, nil
}

// hashCSGSubtree hashes the CSG subtree at o and resolves its Path3D curves and mesh files into prep.
func (b *builder) hashCSGSubtree(h *csgHasher, o *sceneformat.ObjectDoc, isRoot bool, n *scene3d.Node, inheritedMat string, inheritedMatUp int, prep *csgEvalPrep) error {
	if o.CSG == nil {
		return nil
	}
	c := o.CSG
	matPath := o.Material
	matUp := 0
	if matPath == "" {
		matPath = inheritedMat
		matUp = inheritedMatUp
	}
	if c.Shape != "" {
		if matPath != "" {
			if _, _, _, err := b.fileMaterial(matPath); err != nil {
				return &csgError{rel: []string{"material"}, skipLevels: matUp, err: err}
			}
		}
		prep.materialID(matPath)
	}
	h.writeString(matPath)
	h.writeString(c.Op)
	h.writeString(c.Shape)
	for _, v := range c.Size {
		h.writeFloat32(v)
	}
	h.writeFloat32(c.Radius)
	h.writeFloat32(c.TubeRadius)
	h.writeFloat32(c.TopRadius)
	h.writeFloat32(c.Height)
	h.writeUint32(uint32(c.Segments))
	h.writeUint32(uint32(c.Rings))
	h.writeUint32(uint32(len(c.Points)))
	for _, pt := range c.Points {
		h.writeFloat32(pt[0])
		h.writeFloat32(pt[1])
	}
	h.writeString(c.Mode)
	h.writeFloat32(c.Depth)
	h.writeFloat32(c.SpinDegrees)
	h.writeUint32(uint32(c.SpinSides))
	h.writeString(c.Path)
	h.writeFloat32(c.Interval)
	h.writeString(c.Rotation)
	h.writeBool(c.Joined)
	h.writeString(c.Mesh)
	// Bevel and BevelSegments are hashed only when set so that the hash of every box without them stays the same.
	if c.Bevel != 0 || c.BevelSegments != 0 {
		h.writeString("bevel")
		h.writeFloat32(c.Bevel)
		h.writeUint32(uint32(c.BevelSegments))
	}
	// Holes are hashed only when set so that the hash of every polygon without them stays the same.
	if len(c.Holes) > 0 {
		h.writeString("holes")
		h.writeUint32(uint32(len(c.Holes)))
		for _, hole := range c.Holes {
			h.writeUint32(uint32(len(hole)))
			for _, pt := range hole {
				h.writeFloat32(pt[0])
				h.writeFloat32(pt[1])
			}
		}
	}
	h.writeBool(c.Shell != nil)
	if c.Shell != nil {
		h.writeFloat32(c.Shell.Thickness)
		h.writeBool(slices.Contains(c.Shell.Open, "top"))
		h.writeBool(slices.Contains(c.Shell.Open, "bottom"))
	}
	h.writeString(c.Text)
	h.writeString(c.Font)
	h.writeFloat32(c.FontSize)
	h.writeString(c.Align)
	h.writeFloat32(c.LineSpacing)
	// Hash root shading settings only when non-auto so scenes that omit shading keep identical cache keys.
	if isRoot {
		if shading := c.EffectiveShading(); shading != "auto" {
			h.writeString("shading")
			h.writeString(shading)
			if shading == "smooth" {
				h.writeFloat32(c.EffectiveSmoothAngle())
			}
		}
	}

	// Resolve and hash external Path3D curve in the shape's local space.
	if (c.Shape == "polygon" && c.Mode == "path") || c.Shape == "tube" {
		path, err := b.resolveCSGPath(o, n, c.Path)
		if err != nil {
			return &csgError{rel: []string{"csg", "path"}, err: err}
		}
		if prep.curves == nil {
			prep.curves = make(map[*sceneformat.ObjectDoc]csgPath)
		}
		prep.curves[o] = path
		h.writeBool(path.curve.Closed())
		h.writeUint32(uint32(len(path.ctrlPts)))
		for _, cp := range path.ctrlPts {
			for _, v := range [4]math3d.Vec3{cp.p0, cp.p1, cp.p2, cp.p3} {
				h.writeFloat32(v.X)
				h.writeFloat32(v.Y)
				h.writeFloat32(v.Z)
			}
		}
	}

	// Resolve and hash external glTF mesh geometry.
	if c.Shape == "mesh" {
		cm, err := b.loadCSGMesh(c.Mesh)
		if err != nil {
			return &csgError{rel: []string{"csg", "mesh"}, err: err}
		}
		if prep.meshes == nil {
			prep.meshes = make(map[*sceneformat.ObjectDoc]csgMesh)
		}
		prep.meshes[o] = cm
		m := cm.mesh
		h.writeUint32(uint32(len(m.Positions)))
		for _, p := range m.Positions {
			h.writeFloat32(p.X)
			h.writeFloat32(p.Y)
			h.writeFloat32(p.Z)
		}
		h.writeUint32(uint32(len(m.Indices)))
		for _, idx := range m.Indices {
			h.writeUint32(idx)
		}
		// COLOR_0 travels through the booleans, so repainting the file must rebuild; a mesh without colors writes nothing here and keeps the key it had before colors were hashed.
		if len(m.LinearColors) > 0 {
			h.writeString("colors")
			h.writeUint32(uint32(len(m.LinearColors)))
			for _, c := range m.LinearColors {
				h.writeFloat32(c.X)
				h.writeFloat32(c.Y)
				h.writeFloat32(c.Z)
				h.writeFloat32(c.W)
			}
		}
		// NORMAL and TEXCOORD_0 travel through the booleans too, so editing them must rebuild. loadCSGMesh fills a missing NORMAL with zeros, which csg.FromMesh replaces with the face normal as it would a missing one, so all-zero normals write nothing and a mesh without normals keeps the key it had before they were hashed.
		if slices.ContainsFunc(m.Normals, func(n math3d.Vec3) bool { return n != math3d.Vec3{} }) {
			h.writeString("normals")
			h.writeUint32(uint32(len(m.Normals)))
			for _, n := range m.Normals {
				h.writeFloat32(n.X)
				h.writeFloat32(n.Y)
				h.writeFloat32(n.Z)
			}
		}
		// loadCSGMesh keeps UVs only when the file has TEXCOORD_0 and otherwise leaves them empty for csg.FromMesh to box-project, so a mesh without UVs writes nothing and keeps its key, while all-zero UVs, which no longer give the same result, write theirs.
		if len(m.UVs) > 0 {
			h.writeString("uvs")
			h.writeUint32(uint32(len(m.UVs)))
			for _, uv := range m.UVs {
				h.writeFloat32(uv.X)
				h.writeFloat32(uv.Y)
			}
		}
		// A file with TEXCOORD_0 on only some primitives box-projects the vertices of the others, whose UVs are zero placeholders, so which vertices have UVs decides the result; a file with UVs on all primitives or none writes nothing here and keeps its key.
		if cm.hasUV != nil {
			h.writeString("uvmask")
			h.writeUint32(uint32(len(cm.hasUV)))
			for _, has := range cm.hasUV {
				h.writeBool(has)
			}
		}
	}

	// Load and hash a text shape's font file, so editing the file rebuilds the text; the built-in font is fixed and its path, empty, is already in the hash.
	if c.Shape == "text" {
		f, data, err := b.loadCSGFont(c.Font)
		if err != nil {
			return &csgError{rel: []string{"csg", "font"}, err: err}
		}
		if prep.fonts == nil {
			prep.fonts = make(map[*sceneformat.ObjectDoc]*sfnt.Font)
		}
		prep.fonts[o] = f
		h.writeUint32(uint32(len(data)))
		h.writeBytes(data)
	}

	// Hash CSG children together with their relative local transforms.
	csgChildCount := 0
	for i := range o.Children {
		if o.Children[i].CSG != nil {
			csgChildCount++
		}
	}
	h.writeUint32(uint32(csgChildCount))
	for i := range o.Children {
		ch := &o.Children[i]
		if ch.CSG == nil {
			continue
		}
		tr := sceneformat.ObjectLocalTransform3D(ch)
		for _, v := range [10]float32{tr.Pos.X, tr.Pos.Y, tr.Pos.Z, tr.Rot.X, tr.Rot.Y, tr.Rot.Z, tr.Rot.W, tr.Scale.X, tr.Scale.Y, tr.Scale.Z} {
			h.writeFloat32(v)
		}
		if err := b.hashCSGSubtree(h, ch, false, b.built.Objects[ch.ID], matPath, matUp+1, prep); err != nil {
			return prependCSGErrorChild(err, i)
		}
	}
	return nil
}

// evalCSGNode evaluates the CSG subtree at o.
func (b *builder) evalCSGNode(o *sceneformat.ObjectDoc, inheritedMat string, prep *csgEvalPrep) (*csg.Solid, error) {
	c := o.CSG
	matPath := o.Material
	if matPath == "" {
		matPath = inheritedMat
	}
	if c.Shape != "" {
		solid, err := b.evalCSGShape(o, prep)
		if err != nil {
			return nil, &csgError{rel: []string{"csg"}, err: fmt.Errorf("csg shape %q: %w", o.ID, err)}
		}
		solid = solid.WithMaterial(prep.materialID(matPath))
		if sh := c.Shell; sh != nil {
			solid, err = solid.ConvexShell(float64(sh.Thickness), slices.Contains(sh.Open, "top"), slices.Contains(sh.Open, "bottom"))
			if err != nil {
				field := []string{"csg", "shell"}
				if errors.Is(err, csg.ErrShellTooThick) {
					field = []string{"csg", "shell", "thickness"}
				}
				return nil, &csgError{rel: field, err: fmt.Errorf("csg shell %q: %w", o.ID, err)}
			}
		}
		return solid, nil
	}
	var acc *csg.Solid
	for i := range o.Children {
		ch := &o.Children[i]
		if ch.CSG == nil {
			continue
		}
		childSolid, err := b.evalCSGNode(ch, matPath, prep)
		if err != nil {
			return nil, prependCSGErrorChild(err, i)
		}
		childSolid = childSolid.Transform(sceneformat.ObjectLocalTransform3D(ch).ToMat4())
		if acc == nil {
			acc = childSolid
			continue
		}
		op := csg.OpUnion
		if ch.CSG.Op != "" {
			parsed, err := csg.ParseOp(ch.CSG.Op)
			if err != nil {
				return nil, &csgError{rel: []string{"children", strconv.Itoa(i), "csg", "op"}, err: err}
			}
			op = parsed
		}
		next, err := csg.Apply(op, acc, childSolid)
		if err != nil {
			return nil, &csgError{rel: []string{"children", strconv.Itoa(i), "csg"}, err: fmt.Errorf("csg combine %q (%s): %w", ch.ID, op, err)}
		}
		acc = next
	}
	if acc == nil {
		return csg.Empty(), nil
	}
	return acc, nil
}

func (b *builder) evalCSGShape(o *sceneformat.ObjectDoc, prep *csgEvalPrep) (*csg.Solid, error) {
	c := o.CSG
	switch c.Shape {
	case "box":
		return csg.RoundedBox(math3d.Vec3{X: c.Size[0], Y: c.Size[1], Z: c.Size[2]}, c.Bevel, c.BevelSegments)
	case "plane":
		return csg.Box(math3d.Vec3{X: c.Size[0], Y: c.Size[1], Z: c.Size[2]})
	case "sphere":
		return csg.Sphere(c.Radius, c.Segments, c.Rings)
	case "cylinder", "cone":
		// Radius is the bottom radius; an unset TopRadius keeps a cylinder straight and closes a cone to a point.
		top := c.TopRadius
		if top == 0 && c.Shape == "cylinder" {
			top = c.Radius
		}
		return csg.CylinderCone(c.Radius, top, c.Height, c.Segments)
	case "capsule":
		return csg.Capsule(c.Radius, c.Height, c.Segments, c.Rings)
	case "torus":
		return csg.Torus(c.Radius, c.TubeRadius, c.Segments, c.Rings)
	case "polygon":
		mode, err := csg.ParsePolygonMode(c.Mode)
		if err != nil {
			return nil, err
		}
		rot, err := csg.ParsePathRotation(c.Rotation)
		if err != nil {
			return nil, err
		}
		pts := make([]math3d.Vec2, len(c.Points))
		for i, pt := range c.Points {
			pts[i] = math3d.Vec2{X: pt[0], Y: pt[1]}
		}
		var holes [][]math3d.Vec2
		if len(c.Holes) > 0 {
			holes = make([][]math3d.Vec2, len(c.Holes))
			for hi, ring := range c.Holes {
				hpts := make([]math3d.Vec2, len(ring))
				for i, pt := range ring {
					hpts[i] = math3d.Vec2{X: pt[0], Y: pt[1]}
				}
				holes[hi] = hpts
			}
		}
		var curve math3d.Curve3D
		if mode == csg.PolygonPath {
			curve = prep.curves[o].curve
		}
		return csg.Polygon{
			Points:      pts,
			Holes:       holes,
			Mode:        mode,
			Depth:       c.Depth,
			SpinDegrees: c.SpinDegrees,
			SpinSides:   c.SpinSides,
			Path:        curve,
			Interval:    c.Interval,
			Rotation:    rot,
			Joined:      c.Joined,
		}.Build()
	case "tube":
		rot, err := csg.ParsePathRotation(c.Rotation)
		if err != nil {
			return nil, err
		}
		return csg.Tube{Path: prep.curves[o].curve, Radius: c.Radius, Segments: c.Segments, Interval: c.Interval, Rotation: rot, Joined: c.Joined}.Build()
	case "text":
		align, err := csg.ParseTextAlign(c.Align)
		if err != nil {
			return nil, err
		}
		return csg.Text{Text: c.Text, Font: prep.fonts[o], Size: c.FontSize, Depth: c.Depth, Segments: c.Segments, Align: align, LineSpacing: c.LineSpacing}.Build()
	case "mesh":
		cm := prep.meshes[o]
		return csg.FromMeshPartialUVs(cm.mesh, cm.hasUV, 0)
	default:
		return nil, fmt.Errorf("unsupported CSG shape %q", c.Shape)
	}
}

func (b *builder) resolveCSGPath(o *sceneformat.ObjectDoc, shapeNode *scene3d.Node, pathID string) (csgPath, error) {
	pathObj, ok := b.path3Ds[pathID]
	if !ok || pathObj.Path3D == nil {
		return csgPath{}, fmt.Errorf("csg %s %q: path %q does not name a Path3D object", o.CSG.Shape, o.ID, pathID)
	}
	relMat := math3d.Mat4Identity()
	if pathNode := b.built.Objects[pathID]; pathNode != nil && shapeNode != nil {
		if invShape, ok := shapeNode.WorldTransform().ToMat4().Inverse(); ok {
			relMat = invShape.Mul(pathNode.WorldTransform().ToMat4())
		}
	}
	return newCSGPath(pathObj.Path3D, relMat)
}

// errNoFontResolver is why Build cannot load a text shape's font file without a BytesResolver.
var errNoFontResolver = errors.New("a CSG text font file requires a ModelResolver that is also a BytesResolver")

// loadCSGFont returns the font a CSG text shape names, and the bytes of its file to hash: csg.DefaultFont and no bytes when path is empty, or else the .ttf or .otf file at path read through the resolver's BytesResolver and parsed.
func (b *builder) loadCSGFont(path string) (*sfnt.Font, []byte, error) {
	if path == "" {
		return csg.DefaultFont(), nil, nil
	}
	br, ok := b.models.(BytesResolver)
	if !ok {
		return nil, nil, fmt.Errorf("font %q: %w", path, errNoFontResolver)
	}
	data, err := br.Bytes(path)
	if err != nil {
		return nil, nil, fmt.Errorf("font %q: %w", path, err)
	}
	f, err := sfnt.Parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("font %q: %w", path, err)
	}
	return f, data, nil
}

// loadCSGMesh reads the glTF file at path into one mesh of its triangle primitives, in world space. Vertices of a primitive without TEXCOORD_0 get a zero UV, which hasUV marks when other primitives have TEXCOORD_0, and the mesh has no UVs when no primitive has it, so csg.FromMeshPartialUVs box-projects exactly those vertices.
func (b *builder) loadCSGMesh(path string) (csgMesh, error) {
	doc, err := b.loadModel(path)
	if err != nil {
		return csgMesh{}, err
	}
	var out render3d.Mesh
	var hasUV []bool
	colored := false
	textured, untextured := false, false
	visiting := make([]bool, len(doc.Nodes))
	var visitNode func(idx int, parentMat math3d.Mat4)
	visitNode = func(idx int, parentMat math3d.Mat4) {
		if idx < 0 || idx >= len(doc.Nodes) || visiting[idx] {
			return
		}
		visiting[idx] = true
		defer func() { visiting[idx] = false }()
		node := doc.Nodes[idx]
		world := parentMat.Mul(node.LocalMatrix)
		if node.Mesh >= 0 && node.Mesh < len(doc.Meshes) {
			m := doc.Meshes[node.Mesh]
			c0 := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}
			c1 := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}
			c2 := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}
			flip := c0.Dot(c1.Cross(c2)) < 0
			nMat, hasNMat := math3d.NormalMatrix(world)
			for _, prim := range m.Primitives {
				if prim.Mode != gltf.ModeTriangles || len(prim.Positions) == 0 {
					continue
				}
				base := uint32(len(out.Positions))
				for i, p := range prim.Positions {
					out.Positions = append(out.Positions, world.TransformPoint(p))
					var nrm math3d.Vec3
					if i < len(prim.Normals) {
						nrm = prim.Normals[i]
						if hasNMat {
							nrm = nMat.MulVec3(nrm).Norm()
						}
					}
					out.Normals = append(out.Normals, nrm)
					var uv math3d.Vec2
					has := i < len(prim.TexCoords0)
					if has {
						uv = prim.TexCoords0[i]
						textured = true
					} else {
						untextured = true
					}
					out.UVs = append(out.UVs, uv)
					hasUV = append(hasUV, has)
					c := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
					if len(prim.Colors0) == len(prim.Positions) {
						c, colored = prim.Colors0[i], true
					}
					out.LinearColors = append(out.LinearColors, c)
				}
				if len(prim.Indices) > 0 {
					for i := 0; i+2 < len(prim.Indices); i += 3 {
						a, bb, c := base+prim.Indices[i], base+prim.Indices[i+1], base+prim.Indices[i+2]
						if flip {
							bb, c = c, bb
						}
						out.Indices = append(out.Indices, a, bb, c)
					}
				} else {
					for i := 0; i+2 < len(prim.Positions); i += 3 {
						a, bb, c := base+uint32(i), base+uint32(i+1), base+uint32(i+2)
						if flip {
							bb, c = c, bb
						}
						out.Indices = append(out.Indices, a, bb, c)
					}
				}
			}
		}
		for _, ch := range node.Children {
			visitNode(ch, world)
		}
	}
	roots := modelRootNodes(doc)
	for _, r := range roots {
		visitNode(r, math3d.Mat4Identity())
	}
	if len(out.Indices) == 0 {
		return csgMesh{}, fmt.Errorf("csg mesh %q contains no triangles", path)
	}
	if !colored {
		out.LinearColors = nil
	}
	// A file without TEXCOORD_0 gets no UVs, so csg.FromMesh box-projects the whole mesh as it does other operands instead of sampling UV (0, 0). One with TEXCOORD_0 on only some primitives keeps hasUV, so only the vertices of the others are box-projected.
	switch {
	case !textured:
		out.UVs = nil
		hasUV = nil
	case !untextured:
		hasUV = nil
	}
	return csgMesh{mesh: out, hasUV: hasUV}, nil
}

func modelRootNodes(doc *gltf.Document) []int {
	return sceneRoots(doc)
}

// BakeCSG evaluates the CSG object objectID in doc and encodes the resulting
// multi-material mesh (and optional TriMeshCollider extras) to deterministic
// binary glTF 2.0 (.glb). Returns the GLB bytes and total triangle count.
func BakeCSG(doc *sceneformat.SceneDoc, objectID string, models ModelResolver) ([]byte, int, error) {
	if doc == nil {
		return nil, 0, errors.New("scenemodel: nil scene document")
	}
	if objectID == "" {
		return nil, 0, errors.New("scenemodel: empty CSG object ID")
	}
	var target *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID == objectID {
				target = o
				return false
			}
			return true
		})
		if target != nil {
			break
		}
	}
	if target == nil {
		return nil, 0, fmt.Errorf("scenemodel: object %q not found in scene", objectID)
	}
	if target.CSG == nil {
		return nil, 0, fmt.Errorf("scenemodel: object %q has no csg block", objectID)
	}

	root := scene3d.NewNode("")
	nodes, err := sceneformat.BuildNodes3D(doc, root)
	if err != nil {
		return nil, 0, err
	}
	b := &builder{
		built:         &Built{Nodes3D: *nodes, GridMaps: make(map[string]*world3d.GridMap)},
		models:        models,
		docs:          make(map[string]*gltf.Document),
		gridMaps:      make(map[string]*world3d.GridMapDoc),
		sidecars:      make(map[string]*importsettings.File),
		sidecarLoaded: make(map[string]bool),
		meshIDs:       make(map[meshKey]uint32),
		matIDs:        make(map[materialKey]uint32),
		gltfMats:      make(map[materialKey]Material),
		fileMats:      make(map[string]Material),
		textures:      make(map[textureKey]*Texture),
		fileTexts:     make(map[fileTexKey]*Texture),
	}
	b.initCSGIndex(doc)
	_, entry, err := b.evaluateCSG(target, nodes.Objects[target.ID])
	if err != nil {
		for li := range doc.Layers {
			if p := objectDocPath([]string{"layers", strconv.Itoa(li), "objects"}, doc.Layers[li].Objects, target); p != nil {
				return nil, 0, locateCSGError(err, p)
			}
		}
		return nil, 0, locateCSGError(err, nil)
	}
	triCount := len(entry.result.Mesh.Indices) / 3
	if triCount == 0 {
		return nil, 0, fmt.Errorf("scenemodel: CSG object %q produced empty geometry", objectID)
	}

	mats := make([]csg.GLBMaterial, len(entry.materials))
	for i, mp := range entry.materials {
		m, _, _, err := b.primitiveMaterial(mp)
		if err != nil {
			return nil, 0, err
		}
		name := mp
		if name == "" {
			name = fmt.Sprintf("csg_mat_%d", i)
		}
		mats[i] = csg.GLBMaterial{
			Name:         name,
			BaseColor:    m.BaseColor,
			Metallic:     m.Metallic,
			Roughness:    m.Roughness,
			Emissive:     m.Emissive,
			DoubleSided:  m.DoubleSided,
			VertexColors: m.VertexColors,
		}
	}

	glb, err := csg.EncodeGLB(entry.result, csg.GLBOptions{
		Name:      objectID,
		Materials: mats,
		Collider: csg.GLBCollider{
			Enabled: target.CSG.Collision,
			Tag:     objectID,
			Layer:   target.CSG.CollisionLayer,
			Mask:    target.CSG.CollisionMask,
		},
	})
	if err != nil {
		return nil, 0, err
	}
	return glb, triCount, nil
}

// bezierSegCtrl stores transformed cubic Bezier control points for cache hashing.
type bezierSegCtrl struct {
	p0, p1, p2, p3 math3d.Vec3
}

// csgPath holds a resolved math3d.CurvePath3D along with its transformed Bézier
// control points for deterministic CSG cache hashing.
type csgPath struct {
	curve   *math3d.CurvePath3D
	ctrlPts []bezierSegCtrl
}

func newCSGPath(doc *sceneformat.Path3DDoc, xform math3d.Mat4) (csgPath, error) {
	if doc == nil || len(doc.Points) < 2 {
		return csgPath{}, errors.New("scenemodel: Path3D requires at least 2 points")
	}
	n := len(doc.Points)
	segCount := n - 1
	if doc.Closed {
		segCount = n
	}
	segs := make([]math3d.Curve3D, segCount)
	ctrlPts := make([]bezierSegCtrl, segCount)
	toV3 := func(a [3]float32) math3d.Vec3 { return math3d.Vec3{X: a[0], Y: a[1], Z: a[2]} }
	for i := range segCount {
		a := doc.Points[i]
		b := doc.Points[(i+1)%n]
		p0 := xform.TransformPoint(toV3(a.P))
		p1 := xform.TransformPoint(toV3(a.P).Add(toV3(a.Out)))
		p2 := xform.TransformPoint(toV3(b.P).Add(toV3(b.In)))
		p3 := xform.TransformPoint(toV3(b.P))
		segs[i] = math3d.NewCubicBezier3D(p0, p1, p2, p3)
		ctrlPts[i] = bezierSegCtrl{p0: p0, p1: p1, p2: p2, p3: p3}
	}
	return csgPath{
		curve:   math3d.NewCurvePath3D(segs, doc.Closed),
		ctrlPts: ctrlPts,
	}, nil
}
