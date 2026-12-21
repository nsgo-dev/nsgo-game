package physics3dgltf

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func vec3FromMath3d(v math3d.Vec3) physics3d.Vec3 {
	return physics3d.Vec3{X: v.X, Y: v.Y, Z: v.Z}
}

func quatFromMath3d(q math3d.Quat) physics3d.Quat {
	return physics3d.Quat{X: q.X, Y: q.Y, Z: q.Z, W: q.W}
}

func effectiveWorldMat4(m math3d.Mat4) math3d.Mat4 {
	if m == (math3d.Mat4{}) {
		return math3d.Mat4Identity()
	}
	return m
}

// mat4Det3x3 and mat4AxisScales use physics3d.Vec3, whose products are contraction-free, so collider shapes built from a glTF scene match on amd64 and arm64.
func mat4Det3x3(m math3d.Mat4) float32 {
	c0 := physics3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := physics3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := physics3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Dot(c1.Cross(c2))
}

func mat4AxisScales(m math3d.Mat4) (sx, sy, sz float32) {
	c0 := physics3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := physics3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := physics3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Len(), c1.Len(), c2.Len()
}

// appendGLTFPrimitiveTriangles appends world-transformed vertices and triangle
// indices for a single glTF primitive (indexed or non-indexed, supporting
// ModeTriangles, ModeTriangleStrip, and ModeTriangleFan). When flipWinding is
// true (negative determinant transform), triangle winding is reversed so face
// normals remain outward-pointing.
func appendGLTFPrimitiveTriangles(
	prim gltf.Primitive,
	world math3d.Mat4,
	flipWinding bool,
	verts []physics3d.Vec3,
	indices []uint32,
) ([]physics3d.Vec3, []uint32) {
	if len(prim.Positions) == 0 {
		return verts, indices
	}
	mode := prim.Mode
	if mode != gltf.ModeTriangles && mode != gltf.ModeTriangleStrip && mode != gltf.ModeTriangleFan {
		return verts, indices
	}

	baseVert := uint32(len(verts))
	for _, p := range prim.Positions {
		verts = append(verts, vec3FromMath3d(world.TransformPoint(p)))
	}

	numPos := uint32(len(prim.Positions))
	indexed := len(prim.Indices) > 0
	count := len(prim.Positions)
	if indexed {
		count = len(prim.Indices)
	}
	indexAt := func(k int) (uint32, bool) {
		if indexed {
			idx := prim.Indices[k]
			if idx >= numPos {
				return 0, false
			}
			return baseVert + idx, true
		}
		return baseVert + uint32(k), true
	}
	emitTri := func(a, b, c uint32) {
		if flipWinding {
			b, c = c, b
		}
		indices = append(indices, a, b, c)
	}

	switch mode {
	case gltf.ModeTriangles:
		for i := 0; i+2 < count; i += 3 {
			ia, okA := indexAt(i)
			ib, okB := indexAt(i + 1)
			ic, okC := indexAt(i + 2)
			if okA && okB && okC {
				emitTri(ia, ib, ic)
			}
		}
	case gltf.ModeTriangleStrip:
		for i := 0; i+2 < count; i++ {
			ia, okA := indexAt(i)
			ib, okB := indexAt(i + 1)
			ic, okC := indexAt(i + 2)
			if !okA || !okB || !okC {
				continue
			}
			if i%2 == 0 {
				emitTri(ia, ib, ic)
			} else {
				emitTri(ib, ia, ic)
			}
		}
	case gltf.ModeTriangleFan:
		if count < 3 {
			break
		}
		i0, ok0 := indexAt(0)
		if !ok0 {
			break
		}
		for i := 1; i+1 < count; i++ {
			ib, okB := indexAt(i)
			ic, okC := indexAt(i + 1)
			if okB && okC {
				emitTri(i0, ib, ic)
			}
		}
	}
	return verts, indices
}

// NewTriMeshFromPrimitive builds a static TriMeshCollider from a single
// glTF primitive (indexed or non-indexed, supporting Triangles, TriangleStrip,
// and TriangleFan modes), transforming vertices by worldTransform (an all-zero
// matrix is treated as identity).
func NewTriMeshFromPrimitive(prim gltf.Primitive, worldTransform math3d.Mat4) *physics3d.TriMeshCollider {
	world := effectiveWorldMat4(worldTransform)
	flip := mat4Det3x3(world) < 0
	verts, indices := appendGLTFPrimitiveTriangles(prim, world, flip, nil, nil)
	return physics3d.NewTriMeshCollider(verts, indices)
}

// NewTriMeshFromMesh builds a single static TriMeshCollider combining all
// triangle primitives of mesh, transformed by worldTransform (an all-zero
// matrix is treated as identity).
func NewTriMeshFromMesh(mesh gltf.Mesh, worldTransform math3d.Mat4) *physics3d.TriMeshCollider {
	world := effectiveWorldMat4(worldTransform)
	flip := mat4Det3x3(world) < 0
	var verts []physics3d.Vec3
	var indices []uint32
	for _, prim := range mesh.Primitives {
		verts, indices = appendGLTFPrimitiveTriangles(prim, world, flip, verts, indices)
	}
	return physics3d.NewTriMeshCollider(verts, indices)
}

// NewTriMeshFromNode builds a static TriMeshCollider from doc.Nodes[nodeIndex]
// using the node's full WorldMatrix transform. Returns nil if doc is nil,
// nodeIndex is out of range, or the node references no valid mesh.
func NewTriMeshFromNode(doc *gltf.Document, nodeIndex int) *physics3d.TriMeshCollider {
	if doc == nil || nodeIndex < 0 || nodeIndex >= len(doc.Nodes) {
		return nil
	}
	node := doc.Nodes[nodeIndex]
	if node.Mesh < 0 || node.Mesh >= len(doc.Meshes) {
		return nil
	}
	tm := NewTriMeshFromMesh(doc.Meshes[node.Mesh], node.WorldMatrix)
	tm.Tag = node.Name
	return tm
}

func gltfMeshLocalBounds(mesh gltf.Mesh) (math3d.AABB, bool) {
	bounds := math3d.AABBEmpty()
	hasPos := false
	for _, prim := range mesh.Primitives {
		for _, p := range prim.Positions {
			bounds = bounds.ExpandPoint(p)
			hasPos = true
		}
		if !hasPos && !prim.Bounds.Empty() {
			bounds = bounds.Union(prim.Bounds)
			hasPos = true
		}
	}
	return bounds, hasPos && !bounds.Empty()
}

// ColliderOptions configures how colliders are built from a glTF document.
type ColliderOptions struct {
	// UseScene selects doc.Scenes[Scene] when true. When false, the document's
	// default scene (doc.Scene, falling back to scene 0 or all nodes) is used.
	UseScene bool
	// Scene is the scene index inspected when UseScene is true.
	Scene int

	// IncludeUnmarked builds static TriMeshColliders for ordinary mesh nodes
	// that carry neither a collider name suffix nor extras.collider metadata.
	// When false (default), only annotated collider nodes produce colliders.
	IncludeUnmarked bool

	// Friction is the default Coulomb friction coefficient for generated
	// colliders when not overridden by extras.collider (<= 0 defaults to 0.5).
	Friction float32
	// Restitution is the default bounciness in [0, 1] when not overridden.
	Restitution float32
	// Layer is the default collision layer mask when not overridden (0 -> LayerAll).
	Layer physics3d.LayerMask
	// Mask is the default collision filter mask when not overridden (0 -> LayerAll).
	Mask physics3d.LayerMask
	// TagPrefix is optionally prepended to generated collider tags.
	TagPrefix string
	// MaxHullVertices caps the vertices of each convex node's hull as physics3d.NewConvexHull's maxVertices does (<= 0 uses physics3d.DefaultHullVertices).
	MaxHullVertices int
}

// Colliders holds the static primitive bodies and triangle-mesh colliders
// extracted from a glTF document.
type Colliders struct {
	Bodies    []*physics3d.Body
	TriMeshes []*physics3d.TriMeshCollider
}

// AddToWorld registers every body and triangle-mesh collider in c into w,
// updating c.Bodies to reference the stored *Body pointers returned by w.AddBody.
func (c *Colliders) AddToWorld(w *physics3d.World) {
	if c == nil || w == nil {
		return
	}
	for i, b := range c.Bodies {
		if b == nil {
			continue
		}
		c.Bodies[i] = w.AddBody(*b)
	}
	for _, tm := range c.TriMeshes {
		if tm == nil {
			continue
		}
		w.AddTriMesh(tm)
	}
}

// RemoveFromWorld removes every registered body and triangle-mesh collider in c from w.
func (c *Colliders) RemoveFromWorld(w *physics3d.World) {
	if c == nil || w == nil {
		return
	}
	for _, b := range c.Bodies {
		if b != nil && b.ID > 0 {
			w.RemoveBody(b.ID)
		}
	}
	for _, tm := range c.TriMeshes {
		if tm != nil && tm.ID > 0 {
			w.RemoveTriMesh(tm.ID)
		}
	}
}

func resolveColliderProps(nc gltf.NodeCollider, opts ColliderOptions) (tag string, friction, restitution float32, layer, mask physics3d.LayerMask) {
	tag = nc.Tag
	if opts.TagPrefix != "" {
		tag = opts.TagPrefix + tag
	}
	friction = opts.Friction
	if friction <= 0 {
		friction = 0.5
	}
	if nc.HasFriction {
		friction = nc.Friction
	}
	restitution = clamp32(opts.Restitution, 0, 1)
	if nc.HasRestitution {
		restitution = clamp32(nc.Restitution, 0, 1)
	}
	layer = opts.Layer
	if nc.HasLayer {
		layer = physics3d.LayerMask(nc.Layer)
	}
	mask = opts.Mask
	if nc.HasMask {
		mask = physics3d.LayerMask(nc.Mask)
	}
	return tag, friction, restitution, layer, mask
}

func buildBoxColliderBody(nc gltf.NodeCollider, localBounds math3d.AABB, hasBounds bool, mesh *gltf.Mesh, tag string, friction, restitution float32, layer, mask physics3d.LayerMask) (*physics3d.Body, *physics3d.TriMeshCollider) {
	localCenter := math3d.Vec3{}
	localHalf := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	if hasBounds {
		localCenter = localBounds.Center()
		localHalf = localBounds.HalfExtents()
	}
	if nc.HasCenter {
		localCenter = nc.Center
	}
	if nc.HasHalfExtents {
		localHalf = nc.HalfExtents
	}
	if localHalf.X <= 0 && localHalf.Y <= 0 && localHalf.Z <= 0 {
		return nil, nil
	}

	world := effectiveWorldMat4(nc.WorldMatrix)
	worldCenter := world.TransformPoint(localCenter)

	if _, rot, scale, ok := world.Decompose(); ok {
		he := physics3d.Vec3{
			X: abs32(localHalf.X * scale.X),
			Y: abs32(localHalf.Y * scale.Y),
			Z: abs32(localHalf.Z * scale.Z),
		}
		if he.X <= 0 && he.Y <= 0 && he.Z <= 0 {
			return nil, nil
		}
		b := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: he}), vec3FromMath3d(worldCenter))
		b.Rot = quatFromMath3d(rot).Norm()
		b.Tag = tag
		b.Friction = friction
		b.Restitution = restitution
		b.Layer = layer
		b.Mask = mask
		b.IsTrigger = nc.IsTrigger
		return &b, nil
	}

	// Sheared or non-TRS matrix: fall back to a transformed trimesh when mesh
	// geometry is available, otherwise an enclosing world AABB.
	if mesh != nil && !nc.IsTrigger {
		tm := NewTriMeshFromMesh(*mesh, world)
		if len(tm.Triangles) > 0 {
			tm.Tag = tag
			tm.Friction = friction
			tm.Restitution = restitution
			tm.Layer = layer
			tm.Mask = mask
			return nil, tm
		}
	}
	localBox := math3d.AABB{Min: localCenter.Sub(localHalf), Max: localCenter.Add(localHalf)}
	wb := localBox.Transform(world)
	b := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: vec3FromMath3d(wb.HalfExtents())}), vec3FromMath3d(wb.Center()))
	b.Tag = tag
	b.Friction = friction
	b.Restitution = restitution
	b.Layer = layer
	b.Mask = mask
	b.IsTrigger = nc.IsTrigger
	return &b, nil
}

func buildSphereColliderBody(nc gltf.NodeCollider, localBounds math3d.AABB, hasBounds bool, tag string, friction, restitution float32, layer, mask physics3d.LayerMask) *physics3d.Body {
	localCenter := math3d.Vec3{}
	localRadius := float32(0.5)
	if hasBounds {
		localCenter = localBounds.Center()
		he := localBounds.HalfExtents()
		localRadius = max(he.X, max(he.Y, he.Z))
	}
	if nc.HasCenter {
		localCenter = nc.Center
	}
	if nc.HasRadius {
		localRadius = nc.Radius
	}
	if localRadius <= 0 {
		return nil
	}

	world := effectiveWorldMat4(nc.WorldMatrix)
	worldCenter := world.TransformPoint(localCenter)
	sx, sy, sz := mat4AxisScales(world)
	maxScale := max(sx, max(sy, sz))
	if maxScale <= 0 {
		return nil
	}

	b := physics3d.NewStaticBody(physics3d.SphereShape(physics3d.Sphere{Radius: localRadius * maxScale}), vec3FromMath3d(worldCenter))
	b.Tag = tag
	b.Friction = friction
	b.Restitution = restitution
	b.Layer = layer
	b.Mask = mask
	b.IsTrigger = nc.IsTrigger
	return &b
}

func buildCapsuleColliderBody(nc gltf.NodeCollider, localBounds math3d.AABB, hasBounds bool, tag string, friction, restitution float32, layer, mask physics3d.LayerMask) *physics3d.Body {
	localCenter := math3d.Vec3{}
	if hasBounds {
		localCenter = localBounds.Center()
	}
	if nc.HasCenter {
		localCenter = nc.Center
	}

	world := effectiveWorldMat4(nc.WorldMatrix)
	worldCenter := world.TransformPoint(localCenter)
	sx, sy, sz := mat4AxisScales(world)
	rot := physics3d.QuatIdentity()
	if _, q, _, ok := world.Decompose(); ok {
		rot = quatFromMath3d(q).Norm()
	}

	var capShape physics3d.Capsule
	if nc.HasRadius || nc.HasHeight {
		// Explicit extras capsule is Y-aligned in node local space.
		localR := float32(0.5)
		localH := float32(2.0)
		if hasBounds {
			he := localBounds.HalfExtents()
			localR = max(he.X, he.Z)
			localH = he.Y * 2
		}
		if nc.HasRadius {
			localR = nc.Radius
		}
		if nc.HasHeight {
			localH = nc.Height
		}
		r := float32(localR * max(sx, sz))
		h := float32(localH * sy)
		if r <= 0 {
			return nil
		}
		capShape = physics3d.VerticalCapsule(physics3d.Vec3{}, r, h)
	} else {
		// Mesh-derived capsule aligns along the longest scaled local axis
		// (preferring Y on ties).
		localHalf := math3d.Vec3{X: 0.5, Y: 1.0, Z: 0.5}
		if hasBounds {
			localHalf = localBounds.HalfExtents()
		}
		seX := float32(localHalf.X * sx)
		seY := float32(localHalf.Y * sy)
		seZ := float32(localHalf.Z * sz)

		axis := 1 // Y default
		if seX > seY && seX >= seZ {
			axis = 0
		} else if seZ > seY && seZ > seX {
			axis = 2
		}

		var halfLen, rad float32
		var dir physics3d.Vec3
		switch axis {
		case 0:
			halfLen = seX
			rad = max(seY, seZ)
			dir = physics3d.Vec3{X: 1}
		case 2:
			halfLen = seZ
			rad = max(seX, seY)
			dir = physics3d.Vec3{Z: 1}
		default:
			halfLen = seY
			rad = max(seX, seZ)
			dir = physics3d.Vec3{Y: 1}
		}
		if rad <= 0 {
			return nil
		}
		halfSeg := halfLen - rad
		if halfSeg < 0 {
			halfSeg = 0
		}
		capShape = physics3d.Capsule{
			A:      dir.Scale(-halfSeg),
			B:      dir.Scale(halfSeg),
			Radius: rad,
		}
	}

	b := physics3d.NewStaticBody(physics3d.CapsuleShape(capShape), vec3FromMath3d(worldCenter))
	b.Rot = rot
	b.Tag = tag
	b.Friction = friction
	b.Restitution = restitution
	b.Layer = layer
	b.Mask = mask
	b.IsTrigger = nc.IsTrigger
	return &b
}

// BuildColliders extracts static collider bodies and TriMeshColliders from
// doc according to glTF collider naming conventions (-col, -colonly, -boxcol,
// -boxcolonly, -spherecol, -spherecolonly, -capsulecol, -capsulecolonly,
// -convcol, -convcolonly) and node extras.collider metadata.
//
// Triangle-mesh nodes become TriMeshColliders; box, sphere, capsule and convex
// nodes become static bodies, a convex node's shape being the ConvexHull of its
// mesh (or a TriMeshCollider when the mesh spans no volume). Each node is its
// own body; BuildBodyShape gathers nodes onto one body instead.
//
// Node transforms are read from Node.WorldMatrix (computed automatically by
// gltf.Load / gltf.LoadFS and refreshed by doc.ComputeWorldMatrices).
//
// It ignores KHR_physics_rigid_bodies; BuildPhysics builds those bodies, colliders and joints along with everything this builds.
func BuildColliders(doc *gltf.Document, opts ColliderOptions) (*Colliders, error) {
	out := &Colliders{}
	if doc == nil {
		return out, nil
	}

	var annotated []gltf.NodeCollider
	var err error
	if opts.UseScene {
		if opts.Scene < 0 || opts.Scene >= len(doc.Scenes) {
			return nil, fmt.Errorf("physics3dgltf: scene index %d out of range for %d scenes", opts.Scene, len(doc.Scenes))
		}
		annotated, err = doc.SceneColliderNodes(opts.Scene)
	} else {
		annotated, err = doc.ColliderNodes()
	}
	if err != nil {
		return nil, err
	}

	annotatedSet := make(map[int]struct{}, len(annotated))
	for _, nc := range annotated {
		annotatedSet[nc.NodeIndex] = struct{}{}
		appendNodeCollider(out, doc, nc, opts)
	}

	if opts.IncludeUnmarked {
		var drawNodes []int
		if opts.UseScene {
			drawNodes = doc.SceneDrawableNodes(opts.Scene)
		} else {
			drawNodes = doc.DrawableNodes()
		}
		for _, ni := range drawNodes {
			if _, already := annotatedSet[ni]; already {
				continue
			}
			node := doc.Nodes[ni]
			if node.Mesh < 0 || node.Mesh >= len(doc.Meshes) {
				continue
			}
			tm := NewTriMeshFromMesh(doc.Meshes[node.Mesh], node.WorldMatrix)
			if len(tm.Triangles) == 0 {
				continue
			}
			tag := node.Name
			if opts.TagPrefix != "" {
				tag = opts.TagPrefix + tag
			}
			friction := opts.Friction
			if friction <= 0 {
				friction = 0.5
			}
			tm.Tag = tag
			tm.Friction = friction
			tm.Restitution = clamp32(opts.Restitution, 0, 1)
			tm.Layer = opts.Layer
			tm.Mask = opts.Mask
			out.TriMeshes = append(out.TriMeshes, tm)
		}
	}

	return out, nil
}

// appendNodeCollider appends to out the static collider BuildColliders builds for the annotated node nc: a body, a TriMeshCollider, or nothing when the node lacks the mesh its shape needs.
func appendNodeCollider(out *Colliders, doc *gltf.Document, nc gltf.NodeCollider, opts ColliderOptions) {
	tag, friction, restitution, layer, mask := resolveColliderProps(nc, opts)

	var mesh *gltf.Mesh
	var localBounds math3d.AABB
	hasBounds := false
	if nc.MeshIndex >= 0 && nc.MeshIndex < len(doc.Meshes) {
		mesh = &doc.Meshes[nc.MeshIndex]
		localBounds, hasBounds = gltfMeshLocalBounds(*mesh)
	}

	switch nc.Kind {
	case gltf.ColliderTriMesh, gltf.ColliderConvex:
		if mesh == nil {
			return
		}
		if nc.Kind == gltf.ColliderConvex {
			// A convex node becomes a ConvexHull body; one whose mesh spans no volume keeps the triangle mesh it was before native hulls.
			if hull, center, err := newGLTFHull(*mesh, effectiveWorldMat4(nc.WorldMatrix), opts.MaxHullVertices); err == nil {
				b := physics3d.NewStaticBody(physics3d.ConvexHullShape(hull), center)
				b.Tag = tag
				b.Friction = friction
				b.Restitution = restitution
				b.Layer = layer
				b.Mask = mask
				b.IsTrigger = nc.IsTrigger
				out.Bodies = append(out.Bodies, &b)
				return
			}
		}
		tm := NewTriMeshFromMesh(*mesh, nc.WorldMatrix)
		if len(tm.Triangles) == 0 {
			return
		}
		tm.Tag = tag
		tm.Friction = friction
		tm.Restitution = restitution
		tm.Layer = layer
		tm.Mask = mask
		out.TriMeshes = append(out.TriMeshes, tm)

	case gltf.ColliderBox:
		b, tm := buildBoxColliderBody(nc, localBounds, hasBounds, mesh, tag, friction, restitution, layer, mask)
		if b != nil {
			out.Bodies = append(out.Bodies, b)
		} else if tm != nil {
			out.TriMeshes = append(out.TriMeshes, tm)
		}

	case gltf.ColliderSphere:
		if b := buildSphereColliderBody(nc, localBounds, hasBounds, tag, friction, restitution, layer, mask); b != nil {
			out.Bodies = append(out.Bodies, b)
		}

	case gltf.ColliderCapsule:
		if b := buildCapsuleColliderBody(nc, localBounds, hasBounds, tag, friction, restitution, layer, mask); b != nil {
			out.Bodies = append(out.Bodies, b)
		}
	}
}

// AddColliders builds static colliders from doc and adds them to w.
func AddColliders(w *physics3d.World, doc *gltf.Document, opts ColliderOptions) (*Colliders, error) {
	col, err := BuildColliders(doc, opts)
	if err != nil {
		return nil, err
	}
	col.AddToWorld(w)
	return col, nil
}

// gltfHullPoints returns the vertices mesh's triangles use, transformed by m, each once and in the order the triangles first use them.
func gltfHullPoints(mesh gltf.Mesh, m math3d.Mat4) []physics3d.Vec3 {
	var verts []physics3d.Vec3
	var indices []uint32
	for _, prim := range mesh.Primitives {
		verts, indices = appendGLTFPrimitiveTriangles(prim, m, false, verts, indices)
	}
	used := make([]bool, len(verts))
	pts := make([]physics3d.Vec3, 0, len(verts))
	for _, i := range indices {
		if !used[i] {
			used[i] = true
			pts = append(pts, verts[i])
		}
	}
	return pts
}

// newGLTFHull returns the convex hull of mesh's triangles transformed by m, with its local origin moved to the middle of its bounds, and that middle point in m's frame, so the hull sits where the mesh does when placed at it.
func newGLTFHull(mesh gltf.Mesh, m math3d.Mat4, maxVertices int) (physics3d.ConvexHull, physics3d.Vec3, error) {
	return newCenteredHull(gltfHullPoints(mesh, m), maxVertices)
}

// newCenteredHull returns the convex hull of pts with its local origin moved to the middle of their bounds, and that middle point. It shifts pts in place.
func newCenteredHull(pts []physics3d.Vec3, maxVertices int) (physics3d.ConvexHull, physics3d.Vec3, error) {
	if len(pts) == 0 {
		return physics3d.ConvexHull{}, physics3d.Vec3{}, physics3d.ErrDegenerateHull
	}
	lo, hi := pts[0], pts[0]
	for _, p := range pts[1:] {
		lo = physics3d.Vec3{X: min(lo.X, p.X), Y: min(lo.Y, p.Y), Z: min(lo.Z, p.Z)}
		hi = physics3d.Vec3{X: max(hi.X, p.X), Y: max(hi.Y, p.Y), Z: max(hi.Z, p.Z)}
	}
	center := lo.Add(hi).Scale(0.5)
	for i := range pts {
		pts[i] = pts[i].Sub(center)
	}
	hull, err := physics3d.NewConvexHull(pts, maxVertices)
	if err != nil {
		return physics3d.ConvexHull{}, physics3d.Vec3{}, err
	}
	return hull, center, nil
}

// BodyShapeOptions configures BuildBodyShape.
type BodyShapeOptions struct {
	// MaxHullVertices caps the vertices of each convex hull as physics3d.NewConvexHull's maxVertices does (<= 0 uses physics3d.DefaultHullVertices).
	MaxHullVertices int
	// ConcaveAsHull builds triangle-mesh nodes (-col, -colonly) as convex hulls of their meshes, as a dynamic, kinematic or trigger body needs, instead of returning their triangles in ConcaveVertices and ConcaveIndices.
	ConcaveAsHull bool
	// DecomposeConcave splits triangle-mesh nodes (-col, -colonly) into multiple convex hulls via physics3d.DecomposeMesh instead of collapsing each node into a single convex hull. Implies concave-to-hull conversion for triangle-mesh nodes.
	DecomposeConcave bool
	// DecomposeOptions configures physics3d.DecomposeMesh when DecomposeConcave is true. When MaxVerticesPerHull <= 0, MaxHullVertices is used.
	DecomposeOptions physics3d.DecomposeOptions
	// Friction and Restitution are the body's own values, nil for the defaults physics3d.NewDynamicBody and NewStaticBody give (friction 0.5, restitution 0). They fill in whichever of extras.collider.friction and restitution a node with an override leaves unset, since each node's part gets one complete physics3d.PhysicsMaterial. They are pointers so that a body's explicit 0 (such as an ice body's friction) is kept rather than mistaken for unset.
	Friction    *float32
	Restitution *float32
}

// BodyShape is the collision of a set of glTF collider nodes gathered onto one body, in the body's frame.
type BodyShape struct {
	// Children holds a child for each box, sphere, capsule and convex node (and each triangle-mesh node with BodyShapeOptions.ConcaveAsHull), in node order.
	Children []physics3d.CompoundChild
	// ConcaveVertices and ConcaveIndices hold the triangles of the triangle-mesh nodes, for a static TriMeshCollider placed with the body.
	ConcaveVertices []physics3d.Vec3
	ConcaveIndices  []uint32
	// ConcaveMaterials and ConcaveTriangleMaterials carry the triangle-mesh nodes' materials onto their triangles, as physics3d.NewTriMeshColliderWithMaterials takes them with ConcaveVertices and ConcaveIndices: one ConcaveTriangleMaterials entry per triangle of ConcaveIndices, indexing ConcaveMaterials, whose entry 0 is nil for the triangles of nodes without an override. Both are empty when no triangle-mesh node has one.
	ConcaveMaterials         []*physics3d.PhysicsMaterial
	ConcaveTriangleMaterials []uint16
}

// Shape returns the body's shape: the only child's shape placed by its offset and rotation when there is one child with no trigger flag, layer, mask or material of its own, and a ShapeCompound of Children otherwise. ok is false when there are no children.
func (s BodyShape) Shape() (shape physics3d.Shape, ok bool) {
	switch {
	case len(s.Children) == 0:
		return physics3d.Shape{}, false
	case len(s.Children) == 1 && !s.Children[0].Trigger && s.Children[0].Layer == 0 && s.Children[0].Mask == 0 && s.Children[0].Material == nil:
		return s.Children[0].LocalShape(), true
	default:
		return physics3d.CompoundShape(s.Children...), true
	}
}

// BuildBodyShape builds nodes, collider annotations of doc such as gltf.Document.ColliderNodes returns, as the shape of one body: a model's convex decomposition becomes a compound of hulls that moves as one. Each node's WorldMatrix places it in the body's frame rather than the world, so a caller attaching a model to a body passes the nodes' transforms relative to the model's root, multiplied by any scale the body's object carries.
//
// Box, sphere and capsule nodes keep the primitive shapes BuildColliders makes for them (a box under a sheared transform becomes the hull of its mesh), convex nodes become ConvexHull shapes, and each child keeps its node's trigger flag and layer and mask overrides. A node that sets extras.collider.friction, restitution or surface gets a physics3d.PhysicsMaterial with those values, named by surface, and opts.Friction and opts.Restitution (or the body defaults when nil) for what it leaves unset: its children's CompoundChild.Material, or its triangles' ConcaveMaterials entry. Nodes with equal values share one material. A node without a mesh where one is needed, or whose mesh spans no volume, is skipped.
func BuildBodyShape(doc *gltf.Document, nodes []gltf.NodeCollider, opts BodyShapeOptions) BodyShape {
	var out BodyShape
	if doc == nil {
		return out
	}
	bodyFriction, bodyRestitution := float32(0.5), float32(0)
	if opts.Friction != nil {
		bodyFriction = *opts.Friction
	}
	if opts.Restitution != nil {
		bodyRestitution = *opts.Restitution
	}
	shared := make(map[physics3d.PhysicsMaterial]*physics3d.PhysicsMaterial)
	nodeMaterial := func(nc gltf.NodeCollider) *physics3d.PhysicsMaterial {
		if !nc.HasFriction && !nc.HasRestitution && nc.Surface == "" {
			return nil
		}
		m := physics3d.PhysicsMaterial{Friction: bodyFriction, Restitution: bodyRestitution, Name: nc.Surface}
		if nc.HasFriction {
			m.Friction = nc.Friction
		}
		if nc.HasRestitution {
			m.Restitution = clamp32(nc.Restitution, 0, 1)
		}
		if p, ok := shared[m]; ok {
			return p
		}
		p := &m
		shared[m] = p
		return p
	}
	for _, nc := range nodes {
		var mesh *gltf.Mesh
		var localBounds math3d.AABB
		hasBounds := false
		if nc.MeshIndex >= 0 && nc.MeshIndex < len(doc.Meshes) {
			mesh = &doc.Meshes[nc.MeshIndex]
			localBounds, hasBounds = gltfMeshLocalBounds(*mesh)
		}
		world := effectiveWorldMat4(nc.WorldMatrix)
		material := nodeMaterial(nc)
		child := physics3d.CompoundChild{Trigger: nc.IsTrigger, Material: material}
		if nc.HasLayer {
			child.Layer = physics3d.LayerMask(nc.Layer)
		}
		if nc.HasMask {
			child.Mask = physics3d.LayerMask(nc.Mask)
		}
		hullChild := func() bool {
			if mesh == nil {
				return false
			}
			hull, center, err := newGLTFHull(*mesh, world, opts.MaxHullVertices)
			if err != nil {
				return false
			}
			child.Shape = physics3d.ConvexHullShape(hull)
			child.Offset = center
			return true
		}
		bodyChild := func(b *physics3d.Body) bool {
			if b == nil {
				return false
			}
			child.Shape = b.Shape
			child.Offset = b.Pos
			if !b.Rot.IsIdentity() {
				child.Rot = b.Rot
			}
			return true
		}
		ok := false
		switch nc.Kind {
		case gltf.ColliderTriMesh:
			if opts.DecomposeConcave {
				if mesh != nil {
					if decomposed := decomposeGLTFMesh(*mesh, world, opts); len(decomposed) > 0 {
						for _, h := range decomposed {
							ch := child
							off := h.Center
							h.Center = physics3d.Vec3{}
							ch.Shape = physics3d.ConvexHullShape(h)
							ch.Offset = off
							out.Children = append(out.Children, ch)
						}
						break
					}
					ok = hullChild()
				}
				break
			}
			if opts.ConcaveAsHull {
				ok = hullChild()
				break
			}
			if mesh != nil {
				flip := mat4Det3x3(world) < 0
				first := len(out.ConcaveIndices) / 3
				for _, prim := range mesh.Primitives {
					out.ConcaveVertices, out.ConcaveIndices = appendGLTFPrimitiveTriangles(prim, world, flip, out.ConcaveVertices, out.ConcaveIndices)
				}
				if material != nil {
					out.addConcaveMaterial(material, first)
				}
			}
		case gltf.ColliderConvex:
			ok = hullChild()
		case gltf.ColliderBox:
			nc.WorldMatrix = world
			b, tm := buildBoxColliderBody(nc, localBounds, hasBounds, mesh, "", 0, 0, 0, 0)
			if tm != nil {
				ok = hullChild()
			} else {
				ok = bodyChild(b)
			}
		case gltf.ColliderSphere:
			nc.WorldMatrix = world
			ok = bodyChild(buildSphereColliderBody(nc, localBounds, hasBounds, "", 0, 0, 0, 0))
		case gltf.ColliderCapsule:
			nc.WorldMatrix = world
			ok = bodyChild(buildCapsuleColliderBody(nc, localBounds, hasBounds, "", 0, 0, 0, 0))
		}
		if ok {
			out.Children = append(out.Children, child)
		}
	}
	if len(out.ConcaveMaterials) > 0 {
		out.padConcaveTriangleMaterials(len(out.ConcaveIndices)/3, 0)
	}
	return out
}

// addConcaveMaterial gives material to the triangles of ConcaveIndices from first on, the ones the last triangle-mesh node appended, after the earlier triangles not yet listed in ConcaveTriangleMaterials get entry 0, which is nil.
func (s *BodyShape) addConcaveMaterial(material *physics3d.PhysicsMaterial, first int) {
	if len(s.ConcaveMaterials) == 0 {
		s.ConcaveMaterials = []*physics3d.PhysicsMaterial{nil}
	}
	idx := slices.Index(s.ConcaveMaterials, material)
	if idx < 0 {
		if len(s.ConcaveMaterials) > math.MaxUint16 {
			// TriangleMaterials holds uint16 indices; past 65535 distinct materials the rest keep the body's.
			idx = 0
		} else {
			idx = len(s.ConcaveMaterials)
			s.ConcaveMaterials = append(s.ConcaveMaterials, material)
		}
	}
	s.padConcaveTriangleMaterials(first, 0)
	s.padConcaveTriangleMaterials(len(s.ConcaveIndices)/3, uint16(idx))
}

// padConcaveTriangleMaterials gives the triangles from len(ConcaveTriangleMaterials) up to n the material entry idx.
func (s *BodyShape) padConcaveTriangleMaterials(n int, idx uint16) {
	for len(s.ConcaveTriangleMaterials) < n {
		s.ConcaveTriangleMaterials = append(s.ConcaveTriangleMaterials, idx)
	}
}

func abs32(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}

func clamp32(x, lo, hi float32) float32 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func decomposeGLTFMesh(mesh gltf.Mesh, m math3d.Mat4, opts BodyShapeOptions) []physics3d.ConvexHull {
	flip := mat4Det3x3(m) < 0
	var verts []physics3d.Vec3
	var indices []uint32
	for _, prim := range mesh.Primitives {
		verts, indices = appendGLTFPrimitiveTriangles(prim, m, flip, verts, indices)
	}
	if len(verts) == 0 || len(indices) < 3 {
		return nil
	}
	pos := make([]math3d.Vec3, len(verts))
	for i, v := range verts {
		pos[i] = math3d.Vec3{X: v.X, Y: v.Y, Z: v.Z}
	}
	dopts := opts.DecomposeOptions
	if dopts.MaxVerticesPerHull <= 0 && opts.MaxHullVertices > 0 {
		dopts.MaxVerticesPerHull = opts.MaxHullVertices
	}
	hulls, err := physics3d.DecomposeMesh(pos, indices, dopts)
	if err != nil {
		return nil
	}
	return hulls
}
