package sceneformat

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3dgltf"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// ModelResolver may optionally be implemented by an AssetResolver (such as *scenemodel.Assets)
// to load glTF models referenced by convex or trimesh 3D colliders.
// If the resolver instead implements FileResolver (such as *project.Resolver or FSAssets),
// BuildPhysics loads models from it automatically via gltf.LoadFS.
type ModelResolver interface {
	Model(path string) (*gltf.Document, error)
}

// TerrainResolver may optionally be implemented by an AssetResolver to load
// *world3d.Heightmap assets referenced by heightfield 3D colliders.
// If the resolver instead implements FileResolver (such as *project.Resolver or FSAssets),
// BuildPhysics loads *.terrain.yaml files from it automatically via world3d.LoadTerrainFS.
type TerrainResolver interface {
	Terrain(path string) (*world3d.Heightmap, error)
}

type physics3DAssetCache struct {
	resolver any
	models   map[string]*gltf.Document
	terrains map[string]*world3d.Heightmap
	gridMaps map[string]*physicsGridMap
}

func newPhysics3DAssetCache(resolver any) *physics3DAssetCache {
	return &physics3DAssetCache{resolver: resolver}
}

func newPhysics3DAssetCacheAny(resolver any) *physics3DAssetCache {
	return &physics3DAssetCache{resolver: resolver}
}

// loadsModels reports whether the cache's resolver can load models.
func (c *physics3DAssetCache) loadsModels() bool {
	if c == nil || c.resolver == nil {
		return false
	}
	_, mr := c.resolver.(ModelResolver)
	_, fr := c.resolver.(FileResolver)
	return mr || fr
}

func (c *physics3DAssetCache) model(p string) (*gltf.Document, error) {
	if c == nil || c.resolver == nil {
		return nil, fmt.Errorf("model %q requires a ModelResolver or FileResolver", p)
	}
	if doc, ok := c.models[p]; ok {
		return doc, nil
	}
	var doc *gltf.Document
	var err error
	if mr, ok := c.resolver.(ModelResolver); ok {
		doc, err = mr.Model(p)
	} else if fr, ok := c.resolver.(FileResolver); ok {
		doc, err = gltf.LoadModelFS(fileResolverFS{fr: fr}, p)
	} else {
		return nil, fmt.Errorf("model %q requires a ModelResolver or FileResolver", p)
	}
	if err != nil {
		return nil, fmt.Errorf("load model %q: %w", p, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("resolver returned nil model for %q", p)
	}
	if c.models == nil {
		c.models = make(map[string]*gltf.Document)
	}
	c.models[p] = doc
	return doc, nil
}

func (c *physics3DAssetCache) terrain(p string) (*world3d.Heightmap, error) {
	if c == nil || c.resolver == nil {
		return nil, fmt.Errorf("terrain %q requires a TerrainResolver or FileResolver", p)
	}
	if hm, ok := c.terrains[p]; ok {
		return hm, nil
	}
	var hm *world3d.Heightmap
	var err error
	if tr, ok := c.resolver.(TerrainResolver); ok {
		hm, err = tr.Terrain(p)
	} else if fr, ok := c.resolver.(FileResolver); ok {
		hm, _, err = world3d.LoadTerrainFS(fileResolverFS{fr: fr}, p)
	} else {
		return nil, fmt.Errorf("terrain %q requires a TerrainResolver or FileResolver", p)
	}
	if err != nil {
		return nil, fmt.Errorf("load terrain %q: %w", p, err)
	}
	if hm == nil {
		return nil, fmt.Errorf("resolver returned nil terrain for %q", p)
	}
	if c.terrains == nil {
		c.terrains = make(map[string]*world3d.Heightmap)
	}
	c.terrains[p] = hm
	return hm, nil
}

// fileResolverFS adapts a sceneformat.FileResolver to an fs.FS so gltf.LoadFS and
// world3d.LoadTerrainFS can read project files through project.Resolver or FSAssets.
type fileResolverFS struct {
	fr FileResolver
}

func (f fileResolverFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	data, err := f.fr.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return &memFSFile{name: path.Base(name), r: bytes.NewReader(data), size: int64(len(data))}, nil
}

type memFSFile struct {
	name string
	r    *bytes.Reader
	size int64
}

func (f *memFSFile) Stat() (fs.FileInfo, error) {
	return memFSFileInfo{name: f.name, size: f.size}, nil
}
func (f *memFSFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *memFSFile) Close() error               { return nil }

type memFSFileInfo struct {
	name string
	size int64
}

func (fi memFSFileInfo) Name() string       { return fi.name }
func (fi memFSFileInfo) Size() int64        { return fi.size }
func (fi memFSFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi memFSFileInfo) ModTime() time.Time { return time.Time{} }
func (fi memFSFileInfo) IsDir() bool        { return false }
func (fi memFSFileInfo) Sys() any           { return nil }

// eulerXYZToQuat3D converts Euler angles (rx, ry, rz) in radians into a unit physics3d.Quat
// using the Rz * Ry * Rx order shared by ObjectLocalTransform3D and quatToEulerXYZ.
func eulerXYZToQuat3D(rx, ry, rz float32) physics3d.Quat {
	if rx == 0 && ry == 0 && rz == 0 {
		return physics3d.Quat{}
	}
	qx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rx)
	qy := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, ry)
	qz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rz)
	q := qz.Mul(qy).Mul(qx).Norm()
	return physics3d.Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W}
}

func colliderLocalRot3D(resolved map[string]any) physics3d.Quat {
	rx, _ := resolved["rotX"].(float64)
	ry, _ := resolved["rotY"].(float64)
	rz, _ := resolved["rotZ"].(float64)
	return eulerXYZToQuat3D(float32(rx), float32(ry), float32(rz))
}

func rotateLocalVec3D(q physics3d.Quat, v physics3d.Vec3) physics3d.Vec3 {
	if q.IsIdentity() {
		return v
	}
	return q.RotateVec(v)
}

// extractObjectMesh3D collects triangle vertices and indices in object local space
// from o.Model (honoring o.ModelMesh and o.ModelNode identically to scenemodel.Build)
// or o.Mesh (matching scenemodel.PrimitiveMesh dimensions).
func extractObjectMesh3D(o *ObjectDoc, cache *physics3DAssetCache) ([]math3d.Vec3, []uint32, error) {
	if o == nil {
		return nil, nil, errors.New("nil object")
	}
	if o.Model != "" {
		doc, err := cache.model(o.Model)
		if err != nil {
			return nil, nil, err
		}
		return extractGLTFObjectMesh(doc, o.Model, o.ModelNode, o.ModelMesh)
	}
	if o.Mesh != "" {
		return primitiveCollisionMesh(o.Mesh)
	}
	return nil, nil, errors.New("requires the object to set model or mesh")
}

func extractGLTFObjectMesh(doc *gltf.Document, modelPath, modelNode, modelMesh string) ([]math3d.Vec3, []uint32, error) {
	var verts []math3d.Vec3
	var indices []uint32

	appendMesh := func(mi int, weights []float32, xform math3d.Mat4) {
		verts, indices = appendGLTFMeshTriangles(verts, indices, doc, mi, weights, xform)
	}

	visitMeshNode := func(ni int, m math3d.Mat4) {
		gn := &doc.Nodes[ni]
		if gn.Mesh >= 0 && gn.Mesh < len(doc.Meshes) {
			appendMesh(gn.Mesh, gn.Weights, m)
		}
	}
	switch {
	case modelMesh != "":
		mi := -1
		for i := range doc.Meshes {
			if doc.Meshes[i].Name == modelMesh {
				mi = i
				break
			}
		}
		if mi < 0 {
			return nil, nil, fmt.Errorf("model %q has no mesh %q", modelPath, modelMesh)
		}
		appendMesh(mi, nil, math3d.Mat4Identity())
	case modelNode == "" && len(gltfSceneRoots(doc)) == 0 && len(doc.Nodes) == 0:
		for mi := range doc.Meshes {
			appendMesh(mi, nil, math3d.Mat4Identity())
		}
	default:
		if err := walkGLTFObjectNodes(doc, modelPath, modelNode, visitMeshNode); err != nil {
			return nil, nil, err
		}
	}

	if len(verts) == 0 || len(indices) < 3 {
		return nil, nil, fmt.Errorf("model %q contains no triangle geometry", modelPath)
	}
	return verts, indices, nil
}

// appendGLTFMeshTriangles appends the triangles of mesh mi of doc, posed by weights (the mesh's own default weights when empty) and placed by xform, to verts and indices and returns them. Triangle strips and fans are split into triangles, and the corners of every triangle are swapped when xform mirrors, so the winding stays outward. An index out of range is skipped.
func appendGLTFMeshTriangles(verts []math3d.Vec3, indices []uint32, doc *gltf.Document, mi int, weights []float32, xform math3d.Mat4) ([]math3d.Vec3, []uint32) {
	if mi < 0 || mi >= len(doc.Meshes) {
		return verts, indices
	}
	gm := &doc.Meshes[mi]
	if len(weights) == 0 {
		weights = gm.Weights
	}
	flip := mat4Det3x3(xform) < 0
	for pi := range gm.Primitives {
		prim := &gm.Primitives[pi]
		if prim.Mode != gltf.ModeTriangles && prim.Mode != gltf.ModeTriangleStrip && prim.Mode != gltf.ModeTriangleFan {
			continue
		}
		pos := prim.Positions
		if len(prim.Targets) > 0 && hasNonZeroWeight(weights) {
			pos = gltf.EvaluateMorphPositions(*prim, weights, nil)
		}
		if len(pos) == 0 {
			continue
		}
		base := uint32(len(verts))
		for _, p := range pos {
			verts = append(verts, xform.TransformPoint(p))
		}
		numPos := uint32(len(pos))
		indexed := len(prim.Indices) > 0
		count := len(pos)
		if indexed {
			count = len(prim.Indices)
		}
		idxAt := func(k int) (uint32, bool) {
			if indexed {
				ix := prim.Indices[k]
				if ix >= numPos {
					return 0, false
				}
				return base + ix, true
			}
			return base + uint32(k), true
		}
		emit := func(a, b, c uint32) {
			if flip {
				b, c = c, b
			}
			indices = append(indices, a, b, c)
		}
		switch prim.Mode {
		case gltf.ModeTriangles:
			for i := 0; i+2 < count; i += 3 {
				ia, okA := idxAt(i)
				ib, okB := idxAt(i + 1)
				ic, okC := idxAt(i + 2)
				if okA && okB && okC {
					emit(ia, ib, ic)
				}
			}
		case gltf.ModeTriangleStrip:
			for i := 0; i+2 < count; i++ {
				ia, okA := idxAt(i)
				ib, okB := idxAt(i + 1)
				ic, okC := idxAt(i + 2)
				if !okA || !okB || !okC {
					continue
				}
				if i%2 == 0 {
					emit(ia, ib, ic)
				} else {
					emit(ib, ia, ic)
				}
			}
		case gltf.ModeTriangleFan:
			if count < 3 {
				break
			}
			i0, ok0 := idxAt(0)
			if !ok0 {
				break
			}
			for i := 1; i+1 < count; i++ {
				ib, okB := idxAt(i)
				ic, okC := idxAt(i + 1)
				if okB && okC {
					emit(i0, ib, ic)
				}
			}
		}
	}
	return verts, indices
}

// walkGLTFObjectNodes calls visit for each node of doc an object drawing the model shows, depth first, with the node's transform in the object's frame, honoring modelNode as scenemodel.Build does: with modelNode, that node (its own transform left out, since the object's node takes its place) and its descendants; without, every node under the model's scene roots.
func walkGLTFObjectNodes(doc *gltf.Document, modelPath, modelNode string, visit func(ni int, m math3d.Mat4)) error {
	inStack := make([]bool, len(doc.Nodes))
	var walkNode func(ni int, parent math3d.Mat4, applySelf bool)
	walkNode = func(ni int, parent math3d.Mat4, applySelf bool) {
		if ni < 0 || ni >= len(doc.Nodes) || inStack[ni] {
			return
		}
		inStack[ni] = true
		defer func() { inStack[ni] = false }()
		gn := &doc.Nodes[ni]
		cur := parent
		if applySelf {
			if gn.MatrixNotTRS {
				cur = parent.Mul(gn.LocalMatrix)
			} else {
				cur = parent.Mul(gn.Transform().ToMat4())
			}
		}
		visit(ni, cur)
		for _, child := range gn.Children {
			walkNode(child, cur, true)
		}
	}
	if modelNode != "" {
		ni := -1
		for i := range doc.Nodes {
			if doc.Nodes[i].Name == modelNode {
				ni = i
				break
			}
		}
		if ni < 0 {
			return fmt.Errorf("model %q has no node %q", modelPath, modelNode)
		}
		walkNode(ni, math3d.Mat4Identity(), false)
		return nil
	}
	for _, root := range gltfSceneRoots(doc) {
		walkNode(root, math3d.Mat4Identity(), true)
	}
	return nil
}

// modelColliderNodes returns the glTF collider nodes (gltf.ParseNodeCollider) among the nodes an object drawing doc shows, in walkGLTFObjectNodes order, each with its WorldMatrix set to its transform in the object's frame.
func modelColliderNodes(doc *gltf.Document, modelPath, modelNode string) ([]gltf.NodeCollider, error) {
	nodes, _, err := modelColliderNodesByJoint(doc, modelPath, modelNode, false)
	return nodes, err
}

// jointColliders are the collider nodes whose nearest ancestor among the nodes an object draws is skin joint Joint: Rest is the joint's rest transform in the object's frame, and each node's WorldMatrix is its transform in the joint's frame.
type jointColliders struct {
	Joint int
	Rest  math3d.Mat4
	Nodes []gltf.NodeCollider
}

// modelColliderNodesByJoint is modelColliderNodes that, when byJoint is set, returns the collider nodes under a skin joint apart, grouped by their nearest joint ancestor in the order the joints are first met, instead of among the others.
func modelColliderNodesByJoint(doc *gltf.Document, modelPath, modelNode string, byJoint bool) ([]gltf.NodeCollider, []jointColliders, error) {
	var out []gltf.NodeCollider
	var groups []jointColliders
	var parseErr error
	var isJoint map[int]bool
	if byJoint {
		isJoint = make(map[int]bool)
		for _, sk := range doc.Skins {
			for _, j := range sk.Joints {
				isJoint[j] = true
			}
		}
	}
	walked := make(map[int]math3d.Mat4)
	group := make(map[int]int)
	// A modelNode selection's root is drawn on the object's own node, with no node of its own an animation can move apart from the object, so it is never a hitbox joint: the nodes under it and no deeper joint stay on the object's body.
	root := -1
	if byJoint && modelNode != "" {
		root = selectedModelNode(doc, modelNode)
	}
	err := walkGLTFObjectNodes(doc, modelPath, modelNode, func(ni int, m math3d.Mat4) {
		if byJoint && ni != root {
			walked[ni] = m
		}
		info, ok, err := gltf.ParseNodeCollider(doc.Nodes[ni])
		if err != nil {
			if parseErr == nil {
				parseErr = err
			}
			return
		}
		if !ok {
			return
		}
		info.NodeIndex = ni
		info.WorldMatrix = m
		if len(isJoint) > 0 {
			// The nearest joint ancestor the object draws; walkGLTFObjectNodes visits it before its descendants.
			for a := doc.Nodes[ni].Parent; a >= 0 && a < len(doc.Nodes); a = doc.Nodes[a].Parent {
				rest, drawn := walked[a]
				if !drawn {
					break
				}
				if !isJoint[a] {
					continue
				}
				inv, ok := rest.Inverse()
				if !ok {
					break
				}
				gi, seen := group[a]
				if !seen {
					gi = len(groups)
					group[a] = gi
					groups = append(groups, jointColliders{Joint: a, Rest: rest})
				}
				info.WorldMatrix = inv.Mul(m)
				groups[gi].Nodes = append(groups[gi].Nodes, info)
				return
			}
		}
		out = append(out, info)
	})
	if err != nil {
		return nil, nil, err
	}
	if parseErr != nil {
		return nil, nil, fmt.Errorf("model %q: %w", modelPath, parseErr)
	}
	return out, groups, nil
}

func gltfSceneRoots(doc *gltf.Document) []int {
	si := doc.Scene
	if si < 0 || si >= len(doc.Scenes) {
		si = 0
	}
	if si < len(doc.Scenes) {
		return doc.Scenes[si].Roots
	}
	var roots []int
	for i := range doc.Nodes {
		if doc.Nodes[i].Parent < 0 {
			roots = append(roots, i)
		}
	}
	return roots
}

func hasNonZeroWeight(weights []float32) bool {
	for _, w := range weights {
		if w != 0 {
			return true
		}
	}
	return false
}

func mat4Det3x3(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Dot(c1.Cross(c2))
}

// primitiveCollisionMesh returns local triangle geometry matching scenemodel.PrimitiveMesh:
// box 1x1x1, sphere diameter 1, plane 1x1 on XZ facing +Y, cylinder diameter 1 height 1,
// capsule diameter 1 total height 2.
func primitiveCollisionMesh(name string) ([]math3d.Vec3, []uint32, error) {
	switch name {
	case MeshBox:
		verts := []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: -0.5},
			{X: 0.5, Y: -0.5, Z: -0.5},
			{X: 0.5, Y: 0.5, Z: -0.5},
			{X: -0.5, Y: 0.5, Z: -0.5},
			{X: -0.5, Y: -0.5, Z: 0.5},
			{X: 0.5, Y: -0.5, Z: 0.5},
			{X: 0.5, Y: 0.5, Z: 0.5},
			{X: -0.5, Y: 0.5, Z: 0.5},
		}
		indices := []uint32{
			4, 5, 6, 4, 6, 7, // +Z
			1, 0, 3, 1, 3, 2, // -Z
			5, 1, 2, 5, 2, 6, // +X
			0, 4, 7, 0, 7, 3, // -X
			7, 6, 2, 7, 2, 3, // +Y
			0, 1, 5, 0, 5, 4, // -Y
		}
		return verts, indices, nil
	case MeshPlane:
		verts := []math3d.Vec3{
			{X: -0.5, Y: 0, Z: -0.5},
			{X: -0.5, Y: 0, Z: 0.5},
			{X: 0.5, Y: 0, Z: 0.5},
			{X: 0.5, Y: 0, Z: -0.5},
		}
		indices := []uint32{0, 1, 2, 0, 2, 3}
		return verts, indices, nil
	case MeshSphere:
		verts, idx := latLongCollisionMesh(12, 16, func(r int) (y, rad float32) {
			phi := math.Pi * float64(r) / 12
			return float32(0.5 * math.Cos(phi)), float32(0.5 * math.Sin(phi))
		})
		return verts, idx, nil
	case MeshCylinder:
		verts, idx := cylinderCollisionMesh(16, 0.5, 0.5)
		return verts, idx, nil
	case MeshCapsule:
		const capRings = 6
		rows := 2*capRings + 1
		verts, idx := latLongCollisionMesh(rows, 16, func(r int) (y, rad float32) {
			if r <= capRings {
				phi := (math.Pi / 2) * float64(r) / capRings
				return float32(0.5 + 0.5*math.Cos(phi)), float32(0.5 * math.Sin(phi))
			}
			k := r - capRings - 1
			phi := math.Pi/2 + (math.Pi/2)*float64(k)/capRings
			return float32(-0.5 + 0.5*math.Cos(phi)), float32(0.5 * math.Sin(phi))
		})
		return verts, idx, nil
	default:
		return nil, nil, fmt.Errorf("unknown primitive mesh %q", name)
	}
}

func latLongCollisionMesh(rows, segs int, row func(r int) (y, rad float32)) ([]math3d.Vec3, []uint32) {
	var verts []math3d.Vec3
	var indices []uint32
	radii := make([]float32, rows+1)
	for r := 0; r <= rows; r++ {
		y, rad := row(r)
		if rad < 1e-6 {
			rad = 0
		}
		radii[r] = rad
		for i := 0; i < segs; i++ {
			a := 2 * math.Pi * float64(i) / float64(segs)
			s, c := float32(math.Sin(a)), float32(math.Cos(a))
			verts = append(verts, math3d.Vec3{X: rad * s, Y: y, Z: rad * c})
		}
	}
	for r := 0; r < rows; r++ {
		for i := 0; i < segs; i++ {
			next := (i + 1) % segs
			a := uint32(r*segs + i)
			d := uint32(r*segs + next)
			c := uint32((r+1)*segs + next)
			bl := uint32((r+1)*segs + i)
			if radii[r] != 0 {
				indices = append(indices, a, bl, d)
			}
			if radii[r+1] != 0 {
				indices = append(indices, d, bl, c)
			}
		}
	}
	return verts, indices
}

func cylinderCollisionMesh(segs int, radius, halfH float32) ([]math3d.Vec3, []uint32) {
	verts, indices := latLongCollisionMesh(1, segs, func(r int) (float32, float32) {
		if r == 0 {
			return halfH, radius
		}
		return -halfH, radius
	})
	topCenter := uint32(len(verts))
	verts = append(verts, math3d.Vec3{Y: halfH})
	botCenter := uint32(len(verts))
	verts = append(verts, math3d.Vec3{Y: -halfH})
	for i := 0; i < segs; i++ {
		next := (i + 1) % segs
		indices = append(indices, topCenter, uint32(i), uint32(next))
		indices = append(indices, botCenter, uint32(segs+next), uint32(segs+i))
	}
	return verts, indices
}

func buildConvexHull3D(o *ObjectDoc, compName string, resolved map[string]any, sx, sy, sz float32, center physics3d.Vec3, qLocal physics3d.Quat, cache *physics3DAssetCache) (physics3d.Shape, error) {
	rawVerts, rawIndices, err := extractObjectMesh3D(o, cache)
	if err != nil {
		return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: convex collider: %w", o.ID, compName, err)
	}
	scaled := make([]math3d.Vec3, len(rawVerts))
	for i, v := range rawVerts {
		scaled[i] = math3d.Vec3{X: v.X * sx, Y: v.Y * sy, Z: v.Z * sz}
	}
	maxVerts, _ := resolved["maxVertices"].(int)
	if decompose, _ := resolved["decompose"].(bool); decompose {
		compound, err := cachedCompoundFromMesh(scaled, rawIndices, decomposeOptionsFromResolved(resolved, maxVerts))
		if err != nil {
			return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: convex collider: %w", o.ID, compName, err)
		}
		if center != (physics3d.Vec3{}) || !qLocal.IsIdentity() {
			compound = compound.Transformed(center, qLocal)
		}
		return compound, nil
	}
	hull, err := physics3d.ConvexHullFromMesh(scaled, rawIndices, maxVerts)
	if err != nil {
		return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: convex collider: %w", o.ID, compName, err)
	}
	hull.Center = center
	return physics3d.Shape{Kind: physics3d.ShapeConvexHull, Hull: hull, Rot: qLocal}, nil
}

// maxDecomposedCompounds bounds decomposedCompounds; the oldest entry is evicted first.
const maxDecomposedCompounds = 64

// decomposedCompounds memoizes physics3d.CompoundFromMesh by mesh content and options. Decomposition takes hundreds of milliseconds to seconds, and the editor rebuilds every collider shape for its physics overlay each frame, as does every scene rebuild.
var decomposedCompounds struct {
	mu     sync.Mutex
	order  [][sha256.Size]byte
	shapes map[[sha256.Size]byte]physics3d.Shape
}

// cachedCompoundFromMesh returns physics3d.CompoundFromMesh(verts, indices, opts), reusing an earlier result for identical input. Errors are not cached.
func cachedCompoundFromMesh(verts []math3d.Vec3, indices []uint32, opts physics3d.DecomposeOptions) (physics3d.Shape, error) {
	key := decomposeCacheKey(verts, indices, opts)
	decomposedCompounds.mu.Lock()
	cached, ok := decomposedCompounds.shapes[key]
	decomposedCompounds.mu.Unlock()
	if ok {
		return physics3d.CompoundShape(cached.Children...), nil
	}
	compound, err := physics3d.CompoundFromMesh(verts, indices, opts)
	if err != nil {
		return physics3d.Shape{}, err
	}
	decomposedCompounds.mu.Lock()
	if decomposedCompounds.shapes == nil {
		decomposedCompounds.shapes = make(map[[sha256.Size]byte]physics3d.Shape)
	}
	if _, dup := decomposedCompounds.shapes[key]; !dup {
		if len(decomposedCompounds.order) >= maxDecomposedCompounds {
			delete(decomposedCompounds.shapes, decomposedCompounds.order[0])
			decomposedCompounds.order = decomposedCompounds.order[1:]
		}
		decomposedCompounds.order = append(decomposedCompounds.order, key)
		decomposedCompounds.shapes[key] = compound
	}
	decomposedCompounds.mu.Unlock()
	return physics3d.CompoundShape(compound.Children...), nil
}

func decomposeCacheKey(verts []math3d.Vec3, indices []uint32, opts physics3d.DecomposeOptions) [sha256.Size]byte {
	h := sha256.New()
	buf := make([]byte, 0, 4096)
	put := func(v uint32) {
		if len(buf)+4 > cap(buf) {
			h.Write(buf)
			buf = buf[:0]
		}
		buf = binary.LittleEndian.AppendUint32(buf, v)
	}
	put(uint32(opts.MaxHulls))
	put(uint32(opts.MaxVerticesPerHull))
	put(uint32(opts.Resolution))
	put(math.Float32bits(opts.Concavity))
	put(math.Float32bits(opts.MinVolumeRatio))
	put(uint32(len(verts)))
	for _, v := range verts {
		put(math.Float32bits(v.X))
		put(math.Float32bits(v.Y))
		put(math.Float32bits(v.Z))
	}
	put(uint32(len(indices)))
	for _, i := range indices {
		put(i)
	}
	h.Write(buf)
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

func decomposeOptionsFromResolved(resolved map[string]any, maxVerts int) physics3d.DecomposeOptions {
	maxHulls, _ := resolved["maxHulls"].(int)
	concavity, _ := resolved["concavity"].(float64)
	resolution, _ := resolved["resolution"].(int)
	return physics3d.DecomposeOptions{
		MaxHulls:           maxHulls,
		MaxVerticesPerHull: maxVerts,
		Resolution:         resolution,
		Concavity:          float32(concavity),
	}
}

// buildConvexNodeHull3D builds a convex hull of the mesh of the glTF node named node in o's model, placed where the model places it in o's frame, scaled by sx, sy and sz, then offset by center and turned by qLocal.
func buildConvexNodeHull3D(o *ObjectDoc, compName, node string, resolved map[string]any, sx, sy, sz float32, center physics3d.Vec3, qLocal physics3d.Quat, cache *physics3DAssetCache) (physics3d.Shape, error) {
	fail := func(err error) (physics3d.Shape, error) {
		return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: convex collider: %w", o.ID, compName, err)
	}
	if o.Model == "" || o.ModelMesh != "" {
		return fail(fmt.Errorf("node %q requires the object to set model without modelMesh", node))
	}
	doc, err := cache.model(o.Model)
	if err != nil {
		return fail(err)
	}
	var rawVerts []math3d.Vec3
	var rawIndices []uint32
	found := false
	scale := math3d.TRS(math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3{X: sx, Y: sy, Z: sz})
	if err := walkGLTFObjectNodes(doc, o.Model, o.ModelNode, func(ni int, m math3d.Mat4) {
		gn := &doc.Nodes[ni]
		if found || gn.Name != node || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
			return
		}
		found = true
		m = scale.Mul(m)
		for _, prim := range doc.Meshes[gn.Mesh].Primitives {
			base := uint32(len(rawVerts))
			for _, p := range prim.Positions {
				rawVerts = append(rawVerts, m.TransformPoint(p))
			}
			if len(prim.Indices) == 0 {
				for i := range prim.Positions {
					rawIndices = append(rawIndices, base+uint32(i))
				}
			}
			for _, ix := range prim.Indices {
				rawIndices = append(rawIndices, base+ix)
			}
		}
	}); err != nil {
		return fail(err)
	}
	if !found {
		return fail(fmt.Errorf("model %q shows no node %q with a mesh", o.Model, node))
	}
	maxVerts, _ := resolved["maxVertices"].(int)
	if decompose, _ := resolved["decompose"].(bool); decompose {
		compound, err := cachedCompoundFromMesh(rawVerts, rawIndices, decomposeOptionsFromResolved(resolved, maxVerts))
		if err != nil {
			return fail(fmt.Errorf("node %q: %w", node, err))
		}
		if center != (physics3d.Vec3{}) || !qLocal.IsIdentity() {
			compound = compound.Transformed(center, qLocal)
		}
		return compound, nil
	}
	hull, err := physics3d.ConvexHullFromMesh(rawVerts, rawIndices, maxVerts)
	if err != nil {
		return fail(fmt.Errorf("node %q: %w", node, err))
	}
	hull.Center = center
	return physics3d.Shape{Kind: physics3d.ShapeConvexHull, Hull: hull, Rot: qLocal}, nil
}

// buildCompoundShape3D builds collider3d.shapes as one compound, each entry built as buildShape3D builds a lone collider and the whole placed by the component's own offset (center) and rotation (qLocal).
func buildCompoundShape3D(o *ObjectDoc, compName string, entries []map[string]any, sx, sy, sz float32, center physics3d.Vec3, qLocal physics3d.Quat, cache *physics3DAssetCache) (physics3d.Shape, error) {
	children := make([]physics3d.CompoundChild, 0, len(entries))
	for _, e := range entries {
		var shape physics3d.Shape
		var err error
		if node := e["node"].(string); node != "" {
			ec := physics3d.Vec3{
				X: float32(e["offsetX"].(float64)) * sx,
				Y: float32(e["offsetY"].(float64)) * sy,
				Z: float32(e["offsetZ"].(float64)) * sz,
			}
			shape, err = buildConvexNodeHull3D(o, compName, node, e, sx, sy, sz, ec, colliderLocalRot3D(e), cache)
		} else {
			shape, err = buildShape3D(o, compName, e, sx, sy, sz, cache)
		}
		if err != nil {
			return physics3d.Shape{}, err
		}
		children = append(children, physics3d.CompoundChild{Shape: shape, Offset: center, Rot: qLocal, Trigger: e["isTrigger"].(bool)})
	}
	return physics3d.CompoundShape(children...), nil
}

// modelBodyShape3D builds the shape of a body whose object names a model with glTF collider nodes and no collider3d: the nodes an object drawing the model shows, in the object's frame and scaled by sx, sy and sz. Triangle-mesh nodes stay concave only for a static body. surface is the body's: its friction and restitution fill in what a node's own friction, restitution or surface override leaves unset, and its static friction and combine modes, which collider extras cannot set, apply to those nodes' materials too. With skipJointNodes, the nodes under a skin joint that modelHitboxes3D makes hitboxes of are left out. ok is false, with no error, when the object draws no model nodes (no model, or modelMesh), the resolver cannot load models, or the model has no collider nodes that make a shape.
func modelBodyShape3D(o *ObjectDoc, kind string, sx, sy, sz float32, surface physics3d.PhysicsMaterial, cache *physics3DAssetCache, skipJointNodes bool) (physics3dgltf.BodyShape, bool, error) {
	if o.Model == "" || o.ModelMesh != "" || !cache.loadsModels() {
		return physics3dgltf.BodyShape{}, false, nil
	}
	doc, err := cache.model(o.Model)
	if err != nil {
		return physics3dgltf.BodyShape{}, false, fmt.Errorf("sceneformat: object %q model colliders: %w", o.ID, err)
	}
	nodes, groups, err := modelColliderNodesByJoint(doc, o.Model, o.ModelNode, skipJointNodes)
	if err != nil {
		return physics3dgltf.BodyShape{}, false, fmt.Errorf("sceneformat: object %q model colliders: %w", o.ID, err)
	}
	scale := math3d.TRS(math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3{X: sx, Y: sy, Z: sz})
	for _, g := range groups {
		if _, ok := jointHitboxFrame(scale, g); !ok {
			// A joint whose scaled rest transform shears cannot carry a body; its nodes stay on the object's body as before.
			for _, n := range g.Nodes {
				n.WorldMatrix = g.Rest.Mul(n.WorldMatrix)
				nodes = append(nodes, n)
			}
		}
	}
	if len(nodes) == 0 {
		return physics3dgltf.BodyShape{}, false, nil
	}
	for i := range nodes {
		nodes[i].WorldMatrix = scale.Mul(nodes[i].WorldMatrix)
	}
	bs := physics3dgltf.BuildBodyShape(doc, nodes, physics3dgltf.BodyShapeOptions{ConcaveAsHull: kind != "static", Friction: &surface.Friction, Restitution: &surface.Restitution})
	if len(bs.Children) == 0 && len(bs.ConcaveIndices) == 0 {
		return physics3dgltf.BodyShape{}, false, nil
	}
	// BuildBodyShape makes these materials for this call alone, so setting their fields reaches no other body.
	for _, m := range bs.ConcaveMaterials {
		setNodeSurfaceExtras(m, surface)
	}
	for i := range bs.Children {
		setNodeSurfaceExtras(bs.Children[i].Material, surface)
	}
	return bs, true, nil
}

// setNodeSurfaceExtras gives a model collider node's material the body surface's static friction and combine modes.
func setNodeSurfaceExtras(m *physics3d.PhysicsMaterial, surface physics3d.PhysicsMaterial) {
	if m == nil {
		return
	}
	m.StaticFriction, m.FrictionCombine, m.RestitutionCombine = surface.StaticFriction, surface.FrictionCombine, surface.RestitutionCombine
}

// jointHitboxFrame returns g's joint rest transform, scaled by the object's scale, as position, rotation and scale in the object's frame; ok is false when it shears.
func jointHitboxFrame(scale math3d.Mat4, g jointColliders) (math3d.Transform, bool) {
	pos, rot, s, ok := scale.Mul(g.Rest).Decompose()
	if !ok {
		return math3d.Transform{}, false
	}
	return math3d.Transform{Pos: pos, Rot: rot, Scale: s}, true
}

// modelHitboxes3D adds a hitbox for each skin joint of o's model with collider nodes under it, when o has a body3d with modelColliders on: one kinematic trigger body whose shape is those nodes in the joint's frame, scaled as the joint is at rest, placed where the joint rests. The caller moves it with the joint's animated world transform. A hitbox is a trigger so it never pushes the object's own body or anything else; ray casts and overlap queries still report it. Its Tag is "<objectID>/" and the joint's reference from hitboxBoneRef, the node path scenemodel.Built.Node resolves. It makes them whether or not o has a collider3d, which only lends them its layer and mask.
func modelHitboxes3D(col *physics3DCollector, o *ObjectDoc, world math3d.Transform) error {
	rawBody, hasBody := o.Components[Body3DComponentName]
	if !hasBody || o.Model == "" || o.ModelMesh != "" || !col.assetCache.loadsModels() {
		return nil
	}
	bodyResolved, err := resolvePhysicsComponent(o.ID, Body3DComponentName, rawBody)
	if err != nil {
		return err
	}
	if !bodyResolved["modelColliders"].(bool) {
		return nil
	}
	doc, err := col.assetCache.model(o.Model)
	if err != nil {
		return fmt.Errorf("sceneformat: object %q model colliders: %w", o.ID, err)
	}
	_, groups, err := modelColliderNodesByJoint(doc, o.Model, o.ModelNode, true)
	if err != nil || len(groups) == 0 {
		if err != nil {
			return fmt.Errorf("sceneformat: object %q model colliders: %w", o.ID, err)
		}
		return nil
	}
	colResolved, _ := getBuiltinPhysicsReg().Resolve(Collider3DComponentName, nil)
	if rawCol, hasCol := o.Components[Collider3DComponentName]; hasCol {
		if colResolved, err = resolvePhysicsComponent(o.ID, Collider3DComponentName, rawCol); err != nil {
			return err
		}
	}
	layerMask, maskBits, err := resolveBodyAndColliderLayerMask3D(o.ID, colResolved, bodyResolved, col.layers)
	if err != nil {
		return err
	}
	sx, sy, sz := absScale3D(world.Scale)
	scale := math3d.TRS(math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3{X: sx, Y: sy, Z: sz})
	objRot := world.Rot
	if objRot.LenSq() < 1e-12 {
		objRot = math3d.QuatIdentity()
	} else {
		objRot = objRot.Norm()
	}
	names := drawnModelNodeNames(doc, o.Model, o.ModelNode)
	for _, g := range groups {
		frame, ok := jointHitboxFrame(scale, g)
		if !ok {
			continue
		}
		jointScale := math3d.TRS(math3d.Vec3{}, math3d.QuatIdentity(), frame.Scale)
		nodes := make([]gltf.NodeCollider, len(g.Nodes))
		for i, n := range g.Nodes {
			n.WorldMatrix = jointScale.Mul(n.WorldMatrix)
			nodes[i] = n
		}
		shape, ok := physics3dgltf.BuildBodyShape(doc, nodes, physics3dgltf.BodyShapeOptions{ConcaveAsHull: true}).Shape()
		if !ok {
			continue
		}
		bone := hitboxBoneRef(doc, g.Joint, names)
		pos := world.Pos.Add(objRot.RotateVec3(frame.Pos))
		rot := objRot.Mul(frame.Rot).Norm()
		b := physics3d.Body{
			Shape:     shape,
			Pos:       physics3d.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z},
			Rot:       physics3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W},
			Kinematic: true,
			IsTrigger: true,
			Tag:       o.ID + "/" + bone,
			Layer:     layerMask,
			Mask:      maskBits,
		}
		col.onHitbox(Physics3DHitbox{ObjectID: o.ID, Joint: g.Joint, Bone: bone, Body: col.world.AddBody(b)})
	}
	return nil
}

// drawnModelNodeNames counts the trimmed names of the nodes scenemodel.Build makes for an object drawing doc, as walkGLTFObjectNodes visits them less a modelNode selection's root, which is drawn on the object's own node.
func drawnModelNodeNames(doc *gltf.Document, modelPath, modelNode string) map[string]int {
	names := make(map[string]int)
	root := -1
	if modelNode != "" {
		root = selectedModelNode(doc, modelNode)
	}
	_ = walkGLTFObjectNodes(doc, modelPath, modelNode, func(ni int, _ math3d.Mat4) {
		if ni == root {
			return
		}
		if name := strings.TrimSpace(doc.Nodes[ni].Name); name != "" {
			names[name]++
		}
	})
	return names
}

// hitboxBoneRef returns joint's node reference within its object's model under the rules scenemodel.Model.NodeID follows: its trimmed name when that is not empty, does not start with '#', contains no '/' and names no other node the object draws (names, from drawnModelNodeNames), and "#" with its node index otherwise.
func hitboxBoneRef(doc *gltf.Document, joint int, names map[string]int) string {
	name := strings.TrimSpace(doc.Nodes[joint].Name)
	if name != "" && name[0] != '#' && !strings.Contains(name, "/") && names[name] == 1 {
		return name
	}
	return "#" + strconv.Itoa(joint)
}

// selectedModelNode returns the index of the first node of doc named modelNode, the node walkGLTFObjectNodes starts a modelNode selection at, or -1 when there is none.
func selectedModelNode(doc *gltf.Document, modelNode string) int {
	for i := range doc.Nodes {
		if doc.Nodes[i].Name == modelNode {
			return i
		}
	}
	return -1
}

// absScale3D returns the absolute value of each axis of s, with a zero axis counted as 1, the scale 3D shapes are built with.
func absScale3D(s math3d.Vec3) (sx, sy, sz float32) {
	sx = float32(math.Abs(float64(s.X)))
	sy = float32(math.Abs(float64(s.Y)))
	sz = float32(math.Abs(float64(s.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	return sx, sy, sz
}

func buildTriMesh3D(o *ObjectDoc, compName string, resolved map[string]any, world math3d.Transform, cache *physics3DAssetCache) (*physics3d.TriMeshCollider, error) {
	rawVerts, rawIndices, err := extractObjectMesh3D(o, cache)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: object %q component %q: trimesh collider: %w", o.ID, compName, err)
	}
	sx := world.Scale.X
	sy := world.Scale.Y
	sz := world.Scale.Z
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	asx := float32(math.Abs(float64(sx)))
	asy := float32(math.Abs(float64(sy)))
	asz := float32(math.Abs(float64(sz)))

	center := physics3d.Vec3{
		X: float32(resolved["offsetX"].(float64)) * asx,
		Y: float32(resolved["offsetY"].(float64)) * asy,
		Z: float32(resolved["offsetZ"].(float64)) * asz,
	}
	qLocal := colliderLocalRot3D(resolved)
	worldPos := physics3d.Vec3{X: world.Pos.X, Y: world.Pos.Y, Z: world.Pos.Z}
	worldRot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}

	verts := make([]physics3d.Vec3, len(rawVerts))
	for i, v := range rawVerts {
		p := physics3d.Vec3{X: v.X * sx, Y: v.Y * sy, Z: v.Z * sz}
		p = rotateLocalVec3D(qLocal, p).Add(center)
		if !worldRot.IsIdentity() {
			p = worldRot.RotateVec(p)
		}
		verts[i] = p.Add(worldPos)
	}

	indices := rawIndices
	if sx*sy*sz < 0 {
		indices = make([]uint32, len(rawIndices))
		copy(indices, rawIndices)
		for i := 0; i+2 < len(indices); i += 3 {
			indices[i+1], indices[i+2] = indices[i+2], indices[i+1]
		}
	}

	tm := physics3d.NewTriMeshCollider(verts, indices)
	if len(tm.Triangles) == 0 {
		return nil, fmt.Errorf("sceneformat: object %q component %q: trimesh collider produced no non-degenerate triangles", o.ID, compName)
	}
	tm.Tag = o.ID
	return tm, nil
}

// buildTriMeshShape3D builds a local-space physics3d.ShapeTriMesh for a
// kinematic or dynamic body3d object, baking scale, local collider offset, and
// local collider rotation into the mesh while leaving world position and
// rotation on the Body.
func buildTriMeshShape3D(o *ObjectDoc, compName string, resolved map[string]any, scale math3d.Vec3, cache *physics3DAssetCache) (physics3d.Shape, error) {
	rawVerts, rawIndices, err := extractObjectMesh3D(o, cache)
	if err != nil {
		return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: trimesh collider: %w", o.ID, compName, err)
	}
	sx := scale.X
	sy := scale.Y
	sz := scale.Z
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	asx := float32(math.Abs(float64(sx)))
	asy := float32(math.Abs(float64(sy)))
	asz := float32(math.Abs(float64(sz)))

	center := physics3d.Vec3{
		X: float32(resolved["offsetX"].(float64)) * asx,
		Y: float32(resolved["offsetY"].(float64)) * asy,
		Z: float32(resolved["offsetZ"].(float64)) * asz,
	}
	qLocal := colliderLocalRot3D(resolved)

	verts := make([]physics3d.Vec3, len(rawVerts))
	for i, v := range rawVerts {
		p := physics3d.Vec3{X: v.X * sx, Y: v.Y * sy, Z: v.Z * sz}
		verts[i] = rotateLocalVec3D(qLocal, p).Add(center)
	}

	indices := rawIndices
	if sx*sy*sz < 0 {
		indices = make([]uint32, len(rawIndices))
		copy(indices, rawIndices)
		for i := 0; i+2 < len(indices); i += 3 {
			indices[i+1], indices[i+2] = indices[i+2], indices[i+1]
		}
	}

	tm, err := physics3d.NewTriMesh(verts, indices)
	if err != nil {
		return physics3d.Shape{}, fmt.Errorf("sceneformat: object %q component %q: trimesh collider: %w", o.ID, compName, err)
	}
	return physics3d.TriMeshShape(tm), nil
}

func buildHeightfield3D(o *ObjectDoc, compName string, resolved map[string]any, world math3d.Transform, cache *physics3DAssetCache) (*physics3d.HeightfieldCollider, error) {
	terrainPath, _ := resolved["terrain"].(string)
	if terrainPath == "" {
		terrainPath = o.Terrain
	}
	if terrainPath == "" {
		return nil, &ComponentError{
			Object:    o.ID,
			Component: compName,
			Field:     "terrain",
			Msg:       "heightfield shape requires a non-empty terrain path",
		}
	}
	hm, err := cache.terrain(terrainPath)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: object %q component %q: heightfield collider: %w", o.ID, compName, err)
	}
	base := hm.Collider()
	if base.Cols < 2 || base.Rows < 2 || base.CellSize <= 0 || len(base.Heights) < base.Cols*base.Rows {
		return nil, fmt.Errorf("sceneformat: object %q component %q: terrain %q produced an invalid heightfield", o.ID, compName, terrainPath)
	}

	sx := float32(math.Abs(float64(world.Scale.X)))
	sy := float32(math.Abs(float64(world.Scale.Y)))
	sz := float32(math.Abs(float64(world.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	xzScale := max(sx, sz)
	cellSize := base.CellSize * xzScale
	heights := make([]float32, len(base.Heights))
	for i, h := range base.Heights {
		heights[i] = h * sy
	}
	off := physics3d.Vec3{
		X: float32(resolved["offsetX"].(float64)) * sx,
		Y: float32(resolved["offsetY"].(float64)) * sy,
		Z: float32(resolved["offsetZ"].(float64)) * sz,
	}
	worldRot := physics3d.Quat{X: world.Rot.X, Y: world.Rot.Y, Z: world.Rot.Z, W: world.Rot.W}
	if !worldRot.IsIdentity() {
		off = worldRot.RotateVec(off)
	}
	origin := physics3d.Vec3{
		X: base.Origin.X*xzScale + world.Pos.X + off.X,
		Y: base.Origin.Y*sy + world.Pos.Y + off.Y,
		Z: base.Origin.Z*xzScale + world.Pos.Z + off.Z,
	}
	hf := physics3d.NewHeightfieldCollider(base.Cols, base.Rows, cellSize, origin, heights)
	hf.Diagonal = base.Diagonal
	if len(base.Holes) > 0 {
		hf.Holes = make([]byte, len(base.Holes))
		copy(hf.Holes, base.Holes)
	}
	hf.Tag = o.ID
	return hf, nil
}

var _ io.Reader = (*memFSFile)(nil)
