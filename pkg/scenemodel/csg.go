package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/importsettings"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/physics3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/world3d"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
	"golang.org/x/image/font/sfnt"
)

const maxCSGCacheEntries = 128

// csgError is an error found while evaluating a CSG subtree, at the field rel leads to from the subtree's root object, such as ["children", "0", "csg"]. Build and BakeCSG turn it into a *sceneformat.FieldError at the field's document path with locateCSGError.
type csgError struct {
	rel []string
	err error
}

func (e *csgError) Error() string { return e.err.Error() }
func (e *csgError) Unwrap() error { return e.err }

// csgAt returns rel followed by steps, in a slice of its own.
func csgAt(rel []string, steps ...string) []string {
	return append(slices.Clone(rel), steps...)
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
	return &sceneformat.FieldError{Path: append(slices.Clone(root), ce.rel...), Err: ce.err}
}

// objectDocPath returns the document path of target among objs, the sequence at base (such as ["layers", "0", "objects"]), or nil when target is not one of objs or their descendants.
func objectDocPath(base []string, objs []sceneformat.ObjectDoc, target *sceneformat.ObjectDoc) []string {
	for i := range objs {
		p := csgAt(base, strconv.Itoa(i))
		if &objs[i] == target {
			return p
		}
		if found := objectDocPath(csgAt(p, "children"), objs[i].Children, target); found != nil {
			return found
		}
	}
	return nil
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
// A rebaked entry is a new *physics3d.TriMeshCollider in the map; the one it replaces is left untouched, so a world that already holds it keeps colliding where it was. The new collider keeps the old one's Tag, Layer, Mask, Friction and Restitution. Entries a caller removed from the map, or set to nil, stay that way. BuildPhysics, AddCSGCollidersToWorld and the cutscene ragdoll track call it before they read the map.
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
	var walk func(*sceneformat.ObjectDoc, string, []string) []string
	walk = func(o *sceneformat.ObjectDoc, inherited string, rel []string) []string {
		current := o.Material
		if current == "" {
			current = inherited
		}
		if current == path && o.Material != "" {
			return append(slices.Clone(rel), "material")
		}
		for i := range o.Children {
			if o.Children[i].CSG == nil {
				continue
			}
			if found := walk(&o.Children[i], current, csgAt(rel, "children", strconv.Itoa(i))); found != nil {
				return found
			}
		}
		return nil
	}
	return walk(root, "", nil)
}

// csgEvalPrep holds pre-resolved external dependencies (curves, meshes and fonts) and
// the deterministic material table collected before hashing and evaluating a
// CSG subtree.
type csgEvalPrep struct {
	matIDs    map[string]int
	materials []string
	curves    map[*sceneformat.ObjectDoc]*bezierPath3D
	meshes    map[*sceneformat.ObjectDoc]csgMesh
	fonts     map[*sceneformat.ObjectDoc]*sfnt.Font
}

// csgMesh is a csg.mesh file as loadCSGMesh reads it: its triangles in one mesh, and, when only some of its primitives have TEXCOORD_0, which vertices have UVs (nil when all or none do).
type csgMesh struct {
	mesh  render3d.Mesh
	hasUV []bool
}

func (p *csgEvalPrep) materialID(path string) int {
	if id, ok := p.matIDs[path]; ok {
		return id
	}
	id := len(p.materials)
	p.matIDs[path] = id
	p.materials = append(p.materials, path)
	return id
}

func (b *builder) evaluateCSG(o *sceneformat.ObjectDoc, n *scene3d.Node) ([32]byte, csgCacheEntry, error) {
	prep := &csgEvalPrep{
		matIDs: make(map[string]int),
		curves: make(map[*sceneformat.ObjectDoc]*bezierPath3D),
		meshes: make(map[*sceneformat.ObjectDoc]csgMesh),
		fonts:  make(map[*sceneformat.ObjectDoc]*sfnt.Font),
	}
	h := sha256.New()
	if err := b.hashCSGSubtree(h, o, nil, n, "", nil, prep); err != nil {
		return [32]byte{}, csgCacheEntry{}, err
	}
	levels := subdivideLevels(o)
	if levels > 0 {
		// Appended after the whole subtree, so a scene without subdivide keeps the key it had.
		writeStringHash(h, "subdivide")
		writeUint32Hash(h, uint32(levels))
	}
	var key [32]byte
	copy(key[:], h.Sum(nil))

	csgCache.mu.RLock()
	cached, ok := csgCache.entries[key]
	csgCache.mu.RUnlock()
	if ok {
		csgCache.hits.Add(1)
		return key, cached, nil
	}

	solid, err := b.evalCSGNode(o, nil, "", prep)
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
		materials: prep.materials,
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

func writeStringHash(h interface{ Write([]byte) (int, error) }, s string) {
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

func writeFloat32Hash(h interface{ Write([]byte) (int, error) }, f float32) {
	if f == 0 {
		f = 0 // normalize -0
	}
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], math.Float32bits(f))
	_, _ = h.Write(buf[:])
}

func writeUint32Hash(h interface{ Write([]byte) (int, error) }, v uint32) {
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], v)
	_, _ = h.Write(buf[:])
}

func writeBoolHash(h interface{ Write([]byte) (int, error) }, v bool) {
	if v {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
}

// hashCSGSubtree hashes the CSG subtree at o, which rel leads to from the root CSG object, and resolves its Path3D curves and mesh files into prep.
func (b *builder) hashCSGSubtree(h interface{ Write([]byte) (int, error) }, o *sceneformat.ObjectDoc, rel []string, n *scene3d.Node, inheritedMat string, inheritedMatRel []string, prep *csgEvalPrep) error {
	if o.CSG == nil {
		return nil
	}
	c := o.CSG
	matPath := o.Material
	matRel := csgAt(rel, "material")
	if matPath == "" {
		matPath = inheritedMat
		matRel = inheritedMatRel
	}
	if c.Shape != "" {
		if matPath != "" {
			if _, _, _, err := b.fileMaterial(matPath); err != nil {
				return &csgError{rel: matRel, err: err}
			}
		}
		prep.materialID(matPath)
	}
	writeStringHash(h, matPath)
	writeStringHash(h, c.Op)
	writeStringHash(h, c.Shape)
	for _, v := range c.Size {
		writeFloat32Hash(h, v)
	}
	writeFloat32Hash(h, c.Radius)
	writeFloat32Hash(h, c.TubeRadius)
	writeFloat32Hash(h, c.TopRadius)
	writeFloat32Hash(h, c.Height)
	writeUint32Hash(h, uint32(c.Segments))
	writeUint32Hash(h, uint32(c.Rings))
	writeUint32Hash(h, uint32(len(c.Points)))
	for _, pt := range c.Points {
		writeFloat32Hash(h, pt[0])
		writeFloat32Hash(h, pt[1])
	}
	writeStringHash(h, c.Mode)
	writeFloat32Hash(h, c.Depth)
	writeFloat32Hash(h, c.SpinDegrees)
	writeUint32Hash(h, uint32(c.SpinSides))
	writeStringHash(h, c.Path)
	writeFloat32Hash(h, c.Interval)
	writeStringHash(h, c.Rotation)
	writeBoolHash(h, c.Joined)
	writeStringHash(h, c.Mesh)
	// Bevel and BevelSegments are hashed only when set so that the hash of every box without them stays the same.
	if c.Bevel != 0 || c.BevelSegments != 0 {
		writeStringHash(h, "bevel")
		writeFloat32Hash(h, c.Bevel)
		writeUint32Hash(h, uint32(c.BevelSegments))
	}
	// Holes are hashed only when set so that the hash of every polygon without them stays the same.
	if len(c.Holes) > 0 {
		writeStringHash(h, "holes")
		writeUint32Hash(h, uint32(len(c.Holes)))
		for _, hole := range c.Holes {
			writeUint32Hash(h, uint32(len(hole)))
			for _, pt := range hole {
				writeFloat32Hash(h, pt[0])
				writeFloat32Hash(h, pt[1])
			}
		}
	}
	writeBoolHash(h, c.Shell != nil)
	if c.Shell != nil {
		writeFloat32Hash(h, c.Shell.Thickness)
		writeBoolHash(h, slices.Contains(c.Shell.Open, "top"))
		writeBoolHash(h, slices.Contains(c.Shell.Open, "bottom"))
	}
	writeStringHash(h, c.Text)
	writeStringHash(h, c.Font)
	writeFloat32Hash(h, c.FontSize)
	writeStringHash(h, c.Align)
	writeFloat32Hash(h, c.LineSpacing)
	// Hash root shading settings only when non-auto so scenes that omit shading keep identical cache keys.
	if len(rel) == 0 {
		if shading := c.EffectiveShading(); shading != "auto" {
			writeStringHash(h, "shading")
			writeStringHash(h, shading)
			if shading == "smooth" {
				writeFloat32Hash(h, c.EffectiveSmoothAngle())
			}
		}
	}

	// Resolve and hash external Path3D curve in the shape's local space.
	if (c.Shape == "polygon" && c.Mode == "path") || c.Shape == "tube" {
		curve, err := b.resolveCSGPath(o, n, c.Path)
		if err != nil {
			return &csgError{rel: csgAt(rel, "csg", "path"), err: err}
		}
		prep.curves[o] = curve
		writeBoolHash(h, curve.closed)
		writeUint32Hash(h, uint32(len(curve.ctrlPts)))
		for _, cp := range curve.ctrlPts {
			for _, v := range []math3d.Vec3{cp.p0, cp.p1, cp.p2, cp.p3} {
				writeFloat32Hash(h, v.X)
				writeFloat32Hash(h, v.Y)
				writeFloat32Hash(h, v.Z)
			}
		}
	}

	// Resolve and hash external glTF mesh geometry.
	if c.Shape == "mesh" {
		cm, err := b.loadCSGMesh(c.Mesh)
		if err != nil {
			return &csgError{rel: csgAt(rel, "csg", "mesh"), err: err}
		}
		prep.meshes[o] = cm
		m := cm.mesh
		writeUint32Hash(h, uint32(len(m.Positions)))
		for _, p := range m.Positions {
			writeFloat32Hash(h, p.X)
			writeFloat32Hash(h, p.Y)
			writeFloat32Hash(h, p.Z)
		}
		writeUint32Hash(h, uint32(len(m.Indices)))
		for _, idx := range m.Indices {
			writeUint32Hash(h, idx)
		}
		// COLOR_0 travels through the booleans, so repainting the file must rebuild; a mesh without colors writes nothing here and keeps the key it had before colors were hashed.
		if len(m.LinearColors) > 0 {
			writeStringHash(h, "colors")
			writeUint32Hash(h, uint32(len(m.LinearColors)))
			for _, c := range m.LinearColors {
				writeFloat32Hash(h, c.X)
				writeFloat32Hash(h, c.Y)
				writeFloat32Hash(h, c.Z)
				writeFloat32Hash(h, c.W)
			}
		}
		// NORMAL and TEXCOORD_0 travel through the booleans too, so editing them must rebuild. loadCSGMesh fills a missing NORMAL with zeros, which csg.FromMesh replaces with the face normal as it would a missing one, so all-zero normals write nothing and a mesh without normals keeps the key it had before they were hashed.
		if slices.ContainsFunc(m.Normals, func(n math3d.Vec3) bool { return n != math3d.Vec3{} }) {
			writeStringHash(h, "normals")
			writeUint32Hash(h, uint32(len(m.Normals)))
			for _, n := range m.Normals {
				writeFloat32Hash(h, n.X)
				writeFloat32Hash(h, n.Y)
				writeFloat32Hash(h, n.Z)
			}
		}
		// loadCSGMesh keeps UVs only when the file has TEXCOORD_0 and otherwise leaves them empty for csg.FromMesh to box-project, so a mesh without UVs writes nothing and keeps its key, while all-zero UVs, which no longer give the same result, write theirs.
		if len(m.UVs) > 0 {
			writeStringHash(h, "uvs")
			writeUint32Hash(h, uint32(len(m.UVs)))
			for _, uv := range m.UVs {
				writeFloat32Hash(h, uv.X)
				writeFloat32Hash(h, uv.Y)
			}
		}
		// A file with TEXCOORD_0 on only some primitives box-projects the vertices of the others, whose UVs are zero placeholders, so which vertices have UVs decides the result; a file with UVs on all primitives or none writes nothing here and keeps its key.
		if cm.hasUV != nil {
			writeStringHash(h, "uvmask")
			writeUint32Hash(h, uint32(len(cm.hasUV)))
			for _, has := range cm.hasUV {
				if has {
					_, _ = h.Write([]byte{1})
				} else {
					_, _ = h.Write([]byte{0})
				}
			}
		}
	}

	// Load and hash a text shape's font file, so editing the file rebuilds the text; the built-in font is fixed and its path, empty, is already in the hash.
	if c.Shape == "text" {
		f, data, err := b.loadCSGFont(c.Font)
		if err != nil {
			return &csgError{rel: csgAt(rel, "csg", "font"), err: err}
		}
		prep.fonts[o] = f
		writeUint32Hash(h, uint32(len(data)))
		_, _ = h.Write(data)
	}

	// Hash CSG children together with their relative local transforms.
	csgChildCount := 0
	for i := range o.Children {
		if o.Children[i].CSG != nil {
			csgChildCount++
		}
	}
	writeUint32Hash(h, uint32(csgChildCount))
	for i := range o.Children {
		ch := &o.Children[i]
		if ch.CSG == nil {
			continue
		}
		tr := sceneformat.ObjectLocalTransform3D(ch)
		for _, v := range []float32{tr.Pos.X, tr.Pos.Y, tr.Pos.Z, tr.Rot.X, tr.Rot.Y, tr.Rot.Z, tr.Rot.W, tr.Scale.X, tr.Scale.Y, tr.Scale.Z} {
			writeFloat32Hash(h, v)
		}
		if err := b.hashCSGSubtree(h, ch, csgAt(rel, "children", strconv.Itoa(i)), b.built.Objects[ch.ID], matPath, matRel, prep); err != nil {
			return err
		}
	}
	return nil
}

// evalCSGNode evaluates the CSG subtree at o, which rel leads to from the root CSG object.
func (b *builder) evalCSGNode(o *sceneformat.ObjectDoc, rel []string, inheritedMat string, prep *csgEvalPrep) (*csg.Solid, error) {
	c := o.CSG
	matPath := o.Material
	if matPath == "" {
		matPath = inheritedMat
	}
	if c.Shape != "" {
		solid, err := b.evalCSGShape(o, prep)
		if err != nil {
			return nil, &csgError{rel: csgAt(rel, "csg"), err: fmt.Errorf("csg shape %q: %w", o.ID, err)}
		}
		solid = solid.WithMaterial(prep.materialID(matPath))
		if sh := c.Shell; sh != nil {
			solid, err = solid.ConvexShell(float64(sh.Thickness), slices.Contains(sh.Open, "top"), slices.Contains(sh.Open, "bottom"))
			if err != nil {
				field := csgAt(rel, "csg", "shell")
				if errors.Is(err, csg.ErrShellTooThick) {
					field = csgAt(field, "thickness")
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
		chRel := csgAt(rel, "children", strconv.Itoa(i))
		childSolid, err := b.evalCSGNode(ch, chRel, matPath, prep)
		if err != nil {
			return nil, err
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
				return nil, &csgError{rel: csgAt(chRel, "csg", "op"), err: err}
			}
			op = parsed
		}
		next, err := csg.Apply(op, acc, childSolid)
		if err != nil {
			return nil, &csgError{rel: csgAt(chRel, "csg"), err: fmt.Errorf("csg combine %q (%s): %w", ch.ID, op, err)}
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
			curve = prep.curves[o]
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
		return csg.Tube{Path: prep.curves[o], Radius: c.Radius, Segments: c.Segments, Interval: c.Interval, Rotation: rot, Joined: c.Joined}.Build()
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

func (b *builder) resolveCSGPath(o *sceneformat.ObjectDoc, shapeNode *scene3d.Node, pathID string) (*bezierPath3D, error) {
	pathObj, ok := b.path3Ds[pathID]
	if !ok || pathObj.Path3D == nil {
		return nil, fmt.Errorf("csg %s %q: path %q does not name a Path3D object", o.CSG.Shape, o.ID, pathID)
	}
	relMat := math3d.Mat4Identity()
	if pathNode := b.built.Objects[pathID]; pathNode != nil && shapeNode != nil {
		if invShape, ok := shapeNode.WorldTransform().ToMat4().Inverse(); ok {
			relMat = invShape.Mul(pathNode.WorldTransform().ToMat4())
		}
	}
	return newBezierPath3D(pathObj.Path3D, relMat)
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

// bezierSegCtrl stores transformed cubic Bezier control points for hashing and curve evaluation.
type bezierSegCtrl struct {
	p0, p1, p2, p3 math3d.Vec3
}

// bezierPath3D adapts a sceneformat.Path3DDoc to math3d.Curve3D with piecewise
// cubic Bezier segments and arc-length parameterization.
type bezierPath3D struct {
	segs    []*math3d.CubicBezier3D
	ctrlPts []bezierSegCtrl
	cumLen  []float32
	total   float32
	closed  bool
}

var _ math3d.Curve3D = (*bezierPath3D)(nil)

func newBezierPath3D(doc *sceneformat.Path3DDoc, xform math3d.Mat4) (*bezierPath3D, error) {
	if doc == nil || len(doc.Points) < 2 {
		return nil, errors.New("scenemodel: Path3D requires at least 2 points")
	}
	n := len(doc.Points)
	segCount := n - 1
	if doc.Closed {
		segCount = n
	}
	p := &bezierPath3D{
		segs:    make([]*math3d.CubicBezier3D, segCount),
		ctrlPts: make([]bezierSegCtrl, segCount),
		cumLen:  make([]float32, segCount+1),
		closed:  doc.Closed,
	}
	toV3 := func(a [3]float32) math3d.Vec3 { return math3d.Vec3{X: a[0], Y: a[1], Z: a[2]} }
	var acc float32
	for i := range segCount {
		a := doc.Points[i]
		b := doc.Points[(i+1)%n]
		p0 := xform.TransformPoint(toV3(a.P))
		p1 := xform.TransformPoint(toV3(a.P).Add(toV3(a.Out)))
		p2 := xform.TransformPoint(toV3(b.P).Add(toV3(b.In)))
		p3 := xform.TransformPoint(toV3(b.P))
		seg := math3d.NewCubicBezier3D(p0, p1, p2, p3)
		p.segs[i] = seg
		p.ctrlPts[i] = bezierSegCtrl{p0: p0, p1: p1, p2: p2, p3: p3}
		acc += seg.Length()
		p.cumLen[i+1] = acc
	}
	p.total = acc
	return p, nil
}

func (p *bezierPath3D) Closed() bool    { return p.closed }
func (p *bezierPath3D) Length() float32 { return p.total }

func (p *bezierPath3D) normalizeDist(dist float32) float32 {
	if p.total <= 0 {
		return 0
	}
	if p.closed {
		d := float32(math.Mod(float64(dist), float64(p.total)))
		if d < 0 {
			d += p.total
		}
		return d
	}
	if dist <= 0 {
		return 0
	}
	if dist >= p.total {
		return p.total
	}
	return dist
}

func (p *bezierPath3D) locateDist(dist float32) (int, float32) {
	d := p.normalizeDist(dist)
	for i := range p.segs {
		if d <= p.cumLen[i+1] || i == len(p.segs)-1 {
			return i, d - p.cumLen[i]
		}
	}
	return 0, 0
}

func (p *bezierPath3D) DistanceToT(dist float32) float32 {
	if p.total <= 0 {
		return 0
	}
	return p.normalizeDist(dist) / p.total
}

func (p *bezierPath3D) Point(t float32) math3d.Vec3 {
	return p.PointAtDistance(t * p.total)
}

func (p *bezierPath3D) Tangent(t float32) math3d.Vec3 {
	return p.TangentAtDistance(t * p.total)
}

func (p *bezierPath3D) PointAtDistance(dist float32) math3d.Vec3 {
	if len(p.segs) == 0 {
		return math3d.Vec3{}
	}
	idx, local := p.locateDist(dist)
	return p.segs[idx].PointAtDistance(local)
}

func (p *bezierPath3D) TangentAtDistance(dist float32) math3d.Vec3 {
	if len(p.segs) == 0 {
		return math3d.Vec3Forward()
	}
	idx, local := p.locateDist(dist)
	return p.segs[idx].TangentAtDistance(local)
}

func (p *bezierPath3D) FrameAt(t float32, worldUp math3d.Vec3) math3d.CurveFrame {
	if len(p.segs) == 0 {
		return math3d.CurveFrame{Tangent: math3d.Vec3Forward(), Up: math3d.Vec3Up(), Right: math3d.Vec3Right()}
	}
	idx, local := p.locateDist(t * p.total)
	segT := p.segs[idx].DistanceToT(local)
	return p.segs[idx].FrameAt(segT, worldUp)
}

func (p *bezierPath3D) FrameAtDistance(dist float32) math3d.CurveFrame {
	if len(p.segs) == 0 {
		return math3d.CurveFrame{Tangent: math3d.Vec3Forward(), Up: math3d.Vec3Up(), Right: math3d.Vec3Right()}
	}
	idx, local := p.locateDist(dist)
	return p.segs[idx].FrameAtDistance(local)
}

// Temporary: measures the Windows selection for a pure change.
