package physics3dgltf

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// PhysicsOptions configures BuildPhysics. The embedded ColliderOptions selects the scene and gives the defaults for colliders without a physics material or collision filter, as BuildColliders does.
type PhysicsOptions struct {
	ColliderOptions
	// Density is the mass per unit volume (kg/m^3) of a motion without an authored mass (<= 0 uses 1000, water's).
	Density float32
	// PlaneExtent is the size in meters of a KHR_implicit_shapes plane along an axis it leaves infinite (<= 0 uses 1000).
	PlaneExtent float32
}

// NodeBody is a body built from Document.Nodes[Node]: the node's motion (a dynamic or kinematic body holding the colliders of the node and its descendants), or the node's own static collider or trigger.
type NodeBody struct {
	Node int
	Body *physics3d.Body
}

// NodeTriMesh is a static triangle-mesh collider built from Document.Nodes[Node].
type NodeTriMesh struct {
	Node    int
	TriMesh *physics3d.TriMeshCollider
}

// NodeJoint is the joint of Document.Nodes[Node]: BodyA carries the node's attachment frame, BodyB the connected node's, and either is nil when it is the world.
type NodeJoint struct {
	Node  int
	Joint *physics3d.SixDOFJoint
}

// Physics holds the bodies, triangle meshes and joints BuildPhysics builds from a glTF document.
type Physics struct {
	Bodies    []NodeBody
	TriMeshes []NodeTriMesh
	Joints    []NodeJoint
	// CollisionSystems lists the collision systems the document's collision filters name, sorted: system i is collision layer physics3d.LayerBit(i).
	CollisionSystems []string
}

// Body returns the body built for Document.Nodes[node], or nil when there is none.
func (p *Physics) Body(node int) *physics3d.Body {
	if p == nil {
		return nil
	}
	for _, nb := range p.Bodies {
		if nb.Node == node {
			return nb.Body
		}
	}
	return nil
}

// AddToWorld adds every body, triangle mesh and joint of p to w, pointing p's bodies and joints at the bodies w stores.
func (p *Physics) AddToWorld(w *physics3d.World) {
	if p == nil || w == nil {
		return
	}
	stored := make(map[*physics3d.Body]*physics3d.Body, len(p.Bodies))
	for i, nb := range p.Bodies {
		s := w.AddBody(*nb.Body)
		stored[nb.Body] = s
		p.Bodies[i].Body = s
	}
	for _, tm := range p.TriMeshes {
		w.AddTriMesh(tm.TriMesh)
	}
	for _, nj := range p.Joints {
		if s, ok := stored[nj.Joint.BodyA]; ok {
			nj.Joint.BodyA = s
		}
		if s, ok := stored[nj.Joint.BodyB]; ok {
			nj.Joint.BodyB = s
		}
		w.AddJoint(nj.Joint)
	}
}

// RemoveFromWorld removes every joint, body and triangle mesh of p from w.
func (p *Physics) RemoveFromWorld(w *physics3d.World) {
	if p == nil || w == nil {
		return
	}
	for _, nj := range p.Joints {
		w.RemoveJoint(nj.Joint)
	}
	for _, nb := range p.Bodies {
		if nb.Body.ID > 0 {
			w.RemoveBody(nb.Body.ID)
		}
	}
	for _, tm := range p.TriMeshes {
		if tm.TriMesh.ID > 0 {
			w.RemoveTriMesh(tm.TriMesh.ID)
		}
	}
}

// AddPhysics builds doc's physics with BuildPhysics and adds it to w.
func AddPhysics(w *physics3d.World, doc *gltf.Document, opts PhysicsOptions) (*Physics, error) {
	p, err := BuildPhysics(doc, opts)
	if err != nil {
		return nil, err
	}
	p.AddToWorld(w)
	return p, nil
}

// maxCollisionSystems keeps layer bit 31 out of the systems, so a filter that collides with none of them still has a nonzero mask (zero means every layer).
const maxCollisionSystems = 31

// BuildPhysics builds the rigid bodies, colliders, triggers and joints a glTF document's KHR_physics_rigid_bodies extension declares (with KHR_implicit_shapes shapes), together with the colliders BuildColliders builds from collider name suffixes and extras.collider. A document without the extension gives exactly what BuildColliders gives.
//
// A node with a motion becomes a dynamic body (kinematic when isKinematic is set or its mass is 0, the draft's infinite mass) placed at the node's world position and rotation, so a game writes Body.Pos and Body.Rot back to that node after a step. Its shape holds the colliders and triggers of the node and of every descendant without a motion of its own, each kept in its node's place. An authored mass, center of mass, inertia (diagonal and orientation), initial velocities and gravity factor are used as given; otherwise mass is Density times the colliders' volume and inertia follows from the shapes. A collider or trigger under no motion becomes a static body, or a static TriMeshCollider for a mesh or node geometry without convexHull; a static compound trigger becomes one trigger body. Triangle meshes on a moving body or a trigger become their convex hulls.
//
// A node with a collider name suffix or extras.collider keeps that collider and ignores its KHR_physics_rigid_bodies collider. Physics materials give a collider its dynamic friction and restitution (a moving body takes the first of its colliders that has one; combine modes are left to the engine). Collision filters map each named system to a layer bit, at most 31 systems, a collider matching another when each one's systems overlap what the other collides with.
//
// Each node joint becomes a physics3d.SixDOFJoint between the bodies of the joint node and its connected node, with frames from the two nodes' transforms; a node under no motion is held by the static collider body of itself or its nearest ancestor with one, so the two objects do not collide unless enableCollision is set, or by the world (nil). Limits on one axis map directly; limits on two or three axes keep their [-max, max] range per axis (a zero range locks the axes exactly); a limit with a stiffness is a soft limit with that stiffness and damping. Drives become position drives (with stiffness) or velocity drives (with only damping); acceleration drives are scaled by the axis's effective mass at build time. Skinned and morphed geometry uses the mesh's rest positions.
func BuildPhysics(doc *gltf.Document, opts PhysicsOptions) (*Physics, error) {
	out := &Physics{}
	if doc == nil {
		return out, nil
	}
	nodes, err := sceneNodes(doc, opts.ColliderOptions)
	if err != nil {
		return nil, err
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil {
		return nil, err
	}
	b := &physicsBuilder{doc: doc, phys: phys, opts: opts, out: out}
	if opts.Density <= 0 {
		b.opts.Density = 1000
	}
	if opts.PlaneExtent <= 0 {
		b.opts.PlaneExtent = 1000
	}
	if err := b.collectSystems(); err != nil {
		return nil, err
	}
	b.owner = make([]int, len(doc.Nodes))
	for i := range doc.Nodes {
		b.owner[i] = b.findOwner(i)
	}
	annotated := make(map[int]gltf.NodeCollider)
	for _, ni := range nodes {
		nc, ok, err := gltf.ParseNodeCollider(doc.Nodes[ni])
		if err != nil {
			return nil, err
		}
		if ok {
			nc.NodeIndex = ni
			annotated[ni] = nc
		}
	}
	b.annotated = annotated

	// Static colliders from name suffixes and extras.collider, in the order BuildColliders builds them.
	for _, ni := range nodes {
		nc, ok := annotated[ni]
		if !ok || b.owner[ni] >= 0 {
			continue
		}
		var cols Colliders
		appendNodeCollider(&cols, doc, nc, opts.ColliderOptions)
		b.appendColliders(ni, cols)
	}
	if opts.IncludeUnmarked {
		b.buildUnmarked()
	}
	if phys != nil {
		b.buildStatic(nodes)
		for _, ni := range nodes {
			if np := phys.Node(ni); np != nil && np.Motion != nil {
				b.buildMotion(ni, *np.Motion, nodes)
			}
		}
		for _, ni := range nodes {
			if np := phys.Node(ni); np != nil && np.Joint != nil {
				b.buildJoint(ni, *np.Joint)
			}
		}
	}
	return out, nil
}

type physicsBuilder struct {
	doc       *gltf.Document
	phys      *gltf.PhysicsRigidBodies
	opts      PhysicsOptions
	out       *Physics
	systems   map[string]int
	owner     []int
	annotated map[int]gltf.NodeCollider
}

// sceneNodes returns the nodes of the scene opts selects (the default scene, or every node when the document has no scenes), parents before children.
func sceneNodes(doc *gltf.Document, opts ColliderOptions) ([]int, error) {
	scene := -1
	if opts.UseScene {
		if opts.Scene < 0 || opts.Scene >= len(doc.Scenes) {
			return nil, fmt.Errorf("physics3dgltf: scene index %d out of range for %d scenes", opts.Scene, len(doc.Scenes))
		}
		scene = opts.Scene
	} else if len(doc.Scenes) > 0 {
		scene = 0
		if doc.Scene >= 0 && doc.Scene < len(doc.Scenes) {
			scene = doc.Scene
		}
	}
	if scene < 0 {
		out := make([]int, len(doc.Nodes))
		for i := range out {
			out[i] = i
		}
		return out, nil
	}
	visited := make([]bool, len(doc.Nodes))
	var out []int
	var walk func(int)
	walk = func(ni int) {
		if ni < 0 || ni >= len(doc.Nodes) || visited[ni] {
			return
		}
		visited[ni] = true
		out = append(out, ni)
		for _, c := range doc.Nodes[ni].Children {
			walk(c)
		}
	}
	for _, r := range doc.Scenes[scene].Roots {
		walk(r)
	}
	return out, nil
}

func (b *physicsBuilder) collectSystems() error {
	if b.phys == nil {
		return nil
	}
	var names []string
	for _, f := range b.phys.CollisionFilters {
		names = append(names, f.CollisionSystems...)
		names = append(names, f.CollideWithSystems...)
		names = append(names, f.NotCollideWithSystems...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) > maxCollisionSystems {
		return fmt.Errorf("physics3dgltf: collision filters name %d collision systems; at most %d fit in collision layers", len(names), maxCollisionSystems)
	}
	b.systems = make(map[string]int, len(names))
	for i, n := range names {
		b.systems[n] = i
	}
	b.out.CollisionSystems = names
	return nil
}

// findOwner returns the nearest node at or above ni with a motion, or -1.
func (b *physicsBuilder) findOwner(ni int) int {
	if b.phys == nil {
		return -1
	}
	for steps := 0; ni >= 0 && ni < len(b.doc.Nodes) && steps <= len(b.doc.Nodes); steps++ {
		if np := b.phys.Node(ni); np != nil && np.Motion != nil {
			return ni
		}
		ni = b.doc.Nodes[ni].Parent
	}
	return -1
}

func (b *physicsBuilder) world(ni int) math3d.Mat4 {
	return effectiveWorldMat4(b.doc.Nodes[ni].WorldMatrix)
}

// rigidFrame returns the position and rotation of m without its scale, and m's per-axis scale (X negative for a reflection). A sheared m gets the rotation of its orthonormalized axes.
func rigidFrame(m math3d.Mat4) (physics3d.Vec3, physics3d.Quat, math3d.Vec3) {
	if p, r, s, ok := m.Decompose(); ok {
		return vec3FromMath3d(p), quatFromMath3d(r).Norm(), s
	}
	pos := physics3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
	c0 := physics3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := physics3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := physics3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	scale := math3d.Vec3{X: c0.Len(), Y: c1.Len(), Z: c2.Len()}
	if c0.LenSq() < 1e-24 || c1.LenSq() < 1e-24 {
		return pos, physics3d.QuatIdentity(), scale
	}
	x := c0.Norm()
	y := c1.Sub(x.Scale(x.Dot(c1)))
	if y.LenSq() < 1e-24 {
		return pos, physics3d.QuatIdentity(), scale
	}
	y = y.Norm()
	z := x.Cross(y)
	r := math3d.QuatFromMat3(math3d.Mat3FromCols(math3d.Vec3{X: x.X, Y: x.Y, Z: x.Z}, math3d.Vec3{X: y.X, Y: y.Y, Z: y.Z}, math3d.Vec3{X: z.X, Y: z.Y, Z: z.Z}))
	return pos, quatFromMath3d(r).Norm(), scale
}

// frameInverse returns the matrix taking world space into the frame at pos and rot.
func frameInverse(pos physics3d.Vec3, rot physics3d.Quat) math3d.Mat4 {
	m := math3d.TRS(math3d.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z}, math3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W}, math3d.Vec3One())
	inv, ok := m.Inverse()
	if !ok {
		return math3d.Mat4Identity()
	}
	return inv
}

func (b *physicsBuilder) tag(ni int) string {
	return b.opts.TagPrefix + b.doc.Nodes[ni].Name
}

func (b *physicsBuilder) defaultSurface() (friction, restitution float32) {
	friction = b.opts.Friction
	if friction <= 0 {
		friction = 0.5
	}
	return friction, clamp32(b.opts.Restitution, 0, 1)
}

// surface returns the dynamic friction and restitution of physics material mi; ok is false for -1.
func (b *physicsBuilder) surface(mi int) (friction, restitution float32, ok bool) {
	if mi < 0 {
		return 0, 0, false
	}
	m := b.phys.Materials[mi]
	return m.DynamicFriction, clamp32(m.Restitution, 0, 1), true
}

// filterMasks returns the layer and mask of collision filter fi, or the options' defaults for -1.
func (b *physicsBuilder) filterMasks(fi int) (layer, mask physics3d.LayerMask) {
	if fi < 0 {
		return b.opts.Layer, b.opts.Mask
	}
	f := b.phys.CollisionFilters[fi]
	bits := func(names []string) physics3d.LayerMask {
		var m physics3d.LayerMask
		for _, n := range names {
			m |= physics3d.LayerBit(uint(b.systems[n]))
		}
		return m
	}
	layer = bits(f.CollisionSystems)
	switch {
	case f.CollideWithSystems != nil:
		mask = bits(f.CollideWithSystems)
		if mask == 0 {
			mask = physics3d.LayerBit(maxCollisionSystems)
		}
	case f.NotCollideWithSystems != nil:
		mask = physics3d.LayerAll &^ bits(f.NotCollideWithSystems)
	}
	return layer, mask
}

func (b *physicsBuilder) appendColliders(ni int, cols Colliders) {
	for _, body := range cols.Bodies {
		b.out.Bodies = append(b.out.Bodies, NodeBody{Node: ni, Body: body})
	}
	for _, tm := range cols.TriMeshes {
		b.out.TriMeshes = append(b.out.TriMeshes, NodeTriMesh{Node: ni, TriMesh: tm})
	}
}

// buildUnmarked adds the triangle meshes ColliderOptions.IncludeUnmarked asks for, leaving out nodes with KHR_physics_rigid_bodies colliders or triggers, nodes on a moving body, and nodes whose meshes are part of another collider's node geometry.
func (b *physicsBuilder) buildUnmarked() {
	geometryNodes := make(map[int]bool)
	if b.phys != nil {
		for _, np := range b.phys.Nodes {
			if np.Collider != nil {
				b.markGeometryNodes(np.Collider.Geometry, geometryNodes)
			}
			if np.Trigger != nil && np.Trigger.HasGeometry {
				b.markGeometryNodes(np.Trigger.Geometry, geometryNodes)
			}
		}
	}
	var drawn []int
	if b.opts.UseScene {
		drawn = b.doc.SceneDrawableNodes(b.opts.Scene)
	} else {
		drawn = b.doc.DrawableNodes()
	}
	friction, restitution := b.defaultSurface()
	for _, ni := range drawn {
		if _, ok := b.annotated[ni]; ok || b.owner[ni] >= 0 || geometryNodes[ni] {
			continue
		}
		if np := b.phys.Node(ni); np != nil && (np.Collider != nil || np.Trigger != nil) {
			continue
		}
		node := b.doc.Nodes[ni]
		if node.Mesh < 0 || node.Mesh >= len(b.doc.Meshes) {
			continue
		}
		tm := NewTriMeshFromMesh(b.doc.Meshes[node.Mesh], node.WorldMatrix)
		if len(tm.Triangles) == 0 {
			continue
		}
		tm.Tag = b.tag(ni)
		tm.Friction = friction
		tm.Restitution = restitution
		tm.Layer = b.opts.Layer
		tm.Mask = b.opts.Mask
		b.out.TriMeshes = append(b.out.TriMeshes, NodeTriMesh{Node: ni, TriMesh: tm})
	}
}

// meshItem is a mesh of a geometry with its transform relative to the node the geometry belongs to.
type meshItem struct {
	mesh int
	rel  math3d.Mat4
}

// meshItems returns the meshes of geom: its mesh, or the meshes of its node and that node's descendants, placed relative to the node.
func (b *physicsBuilder) meshItems(geom gltf.PhysicsGeometry) []meshItem {
	if geom.Mesh >= 0 {
		return []meshItem{{mesh: geom.Mesh, rel: math3d.Mat4Identity()}}
	}
	var out []meshItem
	b.walkGeometryNode(geom.Node, func(ni int, rel math3d.Mat4) {
		if n := &b.doc.Nodes[ni]; n.Mesh >= 0 && n.Mesh < len(b.doc.Meshes) {
			out = append(out, meshItem{mesh: n.Mesh, rel: rel})
		}
	})
	return out
}

// walkGeometryNode calls visit for root and each of its descendants with the node's transform relative to root.
func (b *physicsBuilder) walkGeometryNode(root int, visit func(ni int, rel math3d.Mat4)) {
	visited := make(map[int]bool)
	var walk func(ni int, rel math3d.Mat4)
	walk = func(ni int, rel math3d.Mat4) {
		if ni < 0 || ni >= len(b.doc.Nodes) || visited[ni] {
			return
		}
		visited[ni] = true
		visit(ni, rel)
		for _, c := range b.doc.Nodes[ni].Children {
			if c >= 0 && c < len(b.doc.Nodes) {
				walk(c, rel.Mul(effectiveWorldMat4(b.doc.Nodes[c].LocalMatrix)))
			}
		}
	}
	walk(root, math3d.Mat4Identity())
}

// markGeometryNodes sets set[n] for the node of a node geometry and each of its descendants.
func (b *physicsBuilder) markGeometryNodes(geom gltf.PhysicsGeometry, set map[int]bool) {
	if geom.Node < 0 {
		return
	}
	b.walkGeometryNode(geom.Node, func(ni int, _ math3d.Mat4) { set[ni] = true })
}

// geometryChild builds geom, given in the space m maps into the body's frame, as one convex child: a primitive for an implicit shape, the convex hull of a mesh geometry's vertices otherwise. ok is false for a disabled, degenerate or unknown shape and a geometry without meshes.
func (b *physicsBuilder) geometryChild(geom gltf.PhysicsGeometry, m math3d.Mat4) (physics3d.CompoundChild, bool) {
	if geom.Shape >= 0 {
		return b.implicitChild(b.phys.Shapes[geom.Shape], m)
	}
	var pts []physics3d.Vec3
	for _, it := range b.meshItems(geom) {
		pts = append(pts, gltfHullPoints(b.doc.Meshes[it.mesh], m.Mul(it.rel))...)
	}
	hull, center, err := newCenteredHull(pts, b.opts.MaxHullVertices)
	if err != nil {
		return physics3d.CompoundChild{}, false
	}
	return physics3d.CompoundChild{Shape: physics3d.ConvexHullShape(hull), Offset: center}, true
}

// geometryTriangles returns the triangles of a mesh geometry transformed by m.
func (b *physicsBuilder) geometryTriangles(geom gltf.PhysicsGeometry, m math3d.Mat4) ([]physics3d.Vec3, []uint32) {
	var verts []physics3d.Vec3
	var indices []uint32
	for _, it := range b.meshItems(geom) {
		world := m.Mul(it.rel)
		flip := mat4Det3x3(world) < 0
		for _, prim := range b.doc.Meshes[it.mesh].Primitives {
			verts, indices = appendGLTFPrimitiveTriangles(prim, world, flip, verts, indices)
		}
	}
	return verts, indices
}

func approxEqual32(a, b float32) bool {
	return abs32(a-b) <= 1e-5*max(abs32(a), abs32(b), 1)
}

// implicitChild builds shape s, in the space m maps into the body's frame, as one child. A scale the primitive cannot take (non-uniform on a sphere, across a capsule's or cylinder's radius, sheared) and a capsule or cylinder with two radii become the convex hull of points on the shape.
func (b *physicsBuilder) implicitChild(s gltf.ImplicitShape, m math3d.Mat4) (physics3d.CompoundChild, bool) {
	pos, rot, scale, ok := m.Decompose()
	if !ok {
		return b.implicitHull(s, m)
	}
	a := math3d.Vec3{X: abs32(scale.X), Y: abs32(scale.Y), Z: abs32(scale.Z)}
	child := physics3d.CompoundChild{Offset: vec3FromMath3d(pos), Rot: quatFromMath3d(rot).Norm()}
	uniformXZ := approxEqual32(a.X, a.Z)
	switch s.Type {
	case gltf.ImplicitSphere:
		if !uniformXZ || !approxEqual32(a.X, a.Y) {
			return b.implicitHull(s, m)
		}
		child.Shape = physics3d.SphereShape(physics3d.Sphere{Radius: s.Radius * a.X})
		child.Rot = physics3d.Quat{}
	case gltf.ImplicitBox:
		child.Shape = physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: s.Size.X * 0.5 * a.X, Y: s.Size.Y * 0.5 * a.Y, Z: s.Size.Z * 0.5 * a.Z}})
	case gltf.ImplicitCapsule:
		if !uniformXZ || s.RadiusTop != s.RadiusBottom {
			return b.implicitHull(s, m)
		}
		half := s.Height * 0.5 * a.Y
		child.Shape = physics3d.CapsuleShape(physics3d.Capsule{A: physics3d.Vec3{Y: -half}, B: physics3d.Vec3{Y: half}, Radius: s.RadiusTop * a.X})
	case gltf.ImplicitCylinder:
		if !uniformXZ || s.RadiusTop != s.RadiusBottom {
			return b.implicitHull(s, m)
		}
		half := s.Height * 0.5 * a.Y
		child.Shape = physics3d.CylinderShape(physics3d.Cylinder{A: physics3d.Vec3{Y: -half}, B: physics3d.Vec3{Y: half}, Radius: s.RadiusTop * a.X})
	case gltf.ImplicitPlane:
		// A plane is a slab under its +Y side (centered on it when double-sided), PlaneExtent wide along an infinite axis.
		hx, hz := s.SizeX*0.5*a.X, s.SizeZ*0.5*a.Z
		if s.SizeX <= 0 {
			hx = b.opts.PlaneExtent * 0.5
		}
		if s.SizeZ <= 0 {
			hz = b.opts.PlaneExtent * 0.5
		}
		const halfThickness = 0.5
		if s.DoubleSided {
			child.Shape = physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: hx, Y: planeDoubleSidedHalfThickness, Z: hz}})
			break
		}
		// Decompose keeps a reflection out of rot's Y axis, so rot's +Y is the plane's normal.
		child.Shape = physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: hx, Y: halfThickness, Z: hz}})
		child.Offset = child.Offset.Add(child.Rot.RotateVec(physics3d.Vec3{Y: -halfThickness}))
	default:
		return physics3d.CompoundChild{}, false
	}
	return child, true
}

// planeDoubleSidedHalfThickness is half the thickness of the slab a double-sided plane becomes.
const planeDoubleSidedHalfThickness = 0.05

func (b *physicsBuilder) implicitHull(s gltf.ImplicitShape, m math3d.Mat4) (physics3d.CompoundChild, bool) {
	local := implicitShapePoints(s, b.opts.PlaneExtent)
	if len(local) == 0 {
		return physics3d.CompoundChild{}, false
	}
	pts := make([]physics3d.Vec3, len(local))
	for i, p := range local {
		pts[i] = vec3FromMath3d(m.TransformPoint(p))
	}
	hull, center, err := newCenteredHull(pts, b.opts.MaxHullVertices)
	if err != nil {
		return physics3d.CompoundChild{}, false
	}
	return physics3d.CompoundChild{Shape: physics3d.ConvexHullShape(hull), Offset: center}, true
}

// implicitShapePoints returns points on s whose convex hull approximates it, in the shape's own space.
func implicitShapePoints(s gltf.ImplicitShape, planeExtent float32) []math3d.Vec3 {
	switch s.Type {
	case gltf.ImplicitSphere:
		return spherePoints(nil, math3d.Vec3{}, s.Radius)
	case gltf.ImplicitBox:
		h := s.Size.Scale(0.5)
		return implicitBoxCorners(nil, math3d.Vec3{}, h)
	case gltf.ImplicitCapsule:
		pts := spherePoints(nil, math3d.Vec3{Y: -s.Height * 0.5}, s.RadiusBottom)
		return spherePoints(pts, math3d.Vec3{Y: s.Height * 0.5}, s.RadiusTop)
	case gltf.ImplicitCylinder:
		pts := circlePoints(nil, -s.Height*0.5, s.RadiusBottom)
		return circlePoints(pts, s.Height*0.5, s.RadiusTop)
	case gltf.ImplicitPlane:
		hx, hz := s.SizeX*0.5, s.SizeZ*0.5
		if s.SizeX <= 0 {
			hx = planeExtent * 0.5
		}
		if s.SizeZ <= 0 {
			hz = planeExtent * 0.5
		}
		if s.DoubleSided {
			return implicitBoxCorners(nil, math3d.Vec3{}, math3d.Vec3{X: hx, Y: planeDoubleSidedHalfThickness, Z: hz})
		}
		return implicitBoxCorners(nil, math3d.Vec3{Y: -0.5}, math3d.Vec3{X: hx, Y: 0.5, Z: hz})
	}
	return nil
}

const (
	hullRings    = 8
	hullSegments = 16
)

// spherePoints appends points on the sphere at c with radius r (c itself when r is 0).
func spherePoints(pts []math3d.Vec3, c math3d.Vec3, r float32) []math3d.Vec3 {
	if r <= 0 {
		return append(pts, c)
	}
	pts = append(pts, c.Add(math3d.Vec3{Y: r}), c.Add(math3d.Vec3{Y: -r}))
	for i := 1; i < hullRings; i++ {
		lat := math.Pi * float64(i) / hullRings
		y, ring := float32(detmath.Cos(lat))*r, float32(detmath.Sin(lat))*r
		for j := range hullSegments {
			lon := 2 * math.Pi * float64(j) / hullSegments
			pts = append(pts, c.Add(math3d.Vec3{X: float32(detmath.Cos(lon)) * ring, Y: y, Z: float32(detmath.Sin(lon)) * ring}))
		}
	}
	return pts
}

// circlePoints appends points on the circle of radius r in the XZ plane at height y (the center when r is 0).
func circlePoints(pts []math3d.Vec3, y, r float32) []math3d.Vec3 {
	if r <= 0 {
		return append(pts, math3d.Vec3{Y: y})
	}
	for j := range hullSegments * 2 {
		lon := math.Pi * float64(j) / hullSegments
		pts = append(pts, math3d.Vec3{X: float32(detmath.Cos(lon)) * r, Y: y, Z: float32(detmath.Sin(lon)) * r})
	}
	return pts
}

func implicitBoxCorners(pts []math3d.Vec3, c, h math3d.Vec3) []math3d.Vec3 {
	for _, sx := range [2]float32{-1, 1} {
		for _, sy := range [2]float32{-1, 1} {
			for _, sz := range [2]float32{-1, 1} {
				pts = append(pts, c.Add(math3d.Vec3{X: sx * h.X, Y: sy * h.Y, Z: sz * h.Z}))
			}
		}
	}
	return pts
}

// buildStatic adds the static bodies and triangle meshes of the KHR_physics_rigid_bodies colliders and triggers under no motion.
func (b *physicsBuilder) buildStatic(nodes []int) {
	inCompound := make(map[int]bool)
	for _, ni := range nodes {
		if np := b.phys.Node(ni); np != nil && np.Trigger != nil && !np.Trigger.HasGeometry && b.owner[ni] < 0 {
			for _, c := range np.Trigger.Nodes {
				inCompound[c] = true
			}
		}
	}
	for _, ni := range nodes {
		np := b.phys.Node(ni)
		if np == nil || b.owner[ni] >= 0 {
			continue
		}
		pos, rot, _ := rigidFrame(b.world(ni))
		toBody := frameInverse(pos, rot).Mul(b.world(ni))
		if c := np.Collider; c != nil {
			if _, legacy := b.annotated[ni]; !legacy {
				friction, restitution, ok := b.surface(c.PhysicsMaterial)
				if !ok {
					friction, restitution = b.defaultSurface()
				}
				layer, mask := b.filterMasks(c.CollisionFilter)
				if c.Geometry.Shape < 0 && !c.Geometry.ConvexHull {
					verts, indices := b.geometryTriangles(c.Geometry, b.world(ni))
					if tm := physics3d.NewTriMeshCollider(verts, indices); len(tm.Triangles) > 0 {
						tm.Tag = b.tag(ni)
						tm.Friction, tm.Restitution = friction, restitution
						tm.Layer, tm.Mask = layer, mask
						b.out.TriMeshes = append(b.out.TriMeshes, NodeTriMesh{Node: ni, TriMesh: tm})
					}
				} else if child, ok := b.geometryChild(c.Geometry, toBody); ok {
					body := physics3d.NewStaticBody(child.LocalShape(), pos)
					body.Rot = rot
					body.Tag = b.tag(ni)
					body.Friction, body.Restitution = friction, restitution
					body.Layer, body.Mask = layer, mask
					b.out.Bodies = append(b.out.Bodies, NodeBody{Node: ni, Body: &body})
				}
			}
		}
		t := np.Trigger
		if t == nil || inCompound[ni] {
			continue
		}
		var children []physics3d.CompoundChild
		if t.HasGeometry {
			child, ok := b.geometryChild(t.Geometry, toBody)
			if !ok {
				continue
			}
			child.Layer, child.Mask = b.filterMasks(t.CollisionFilter)
			children = append(children, child)
		} else {
			inv := frameInverse(pos, rot)
			for _, ci := range t.Nodes {
				ct := b.phys.Node(ci).Trigger
				child, ok := b.geometryChild(ct.Geometry, inv.Mul(b.world(ci)))
				if !ok {
					continue
				}
				child.Layer, child.Mask = b.filterMasks(ct.CollisionFilter)
				children = append(children, child)
			}
		}
		if len(children) == 0 {
			continue
		}
		body := physics3d.NewStaticBody(physics3d.Shape{}, pos)
		if len(children) == 1 {
			body.Shape = children[0].LocalShape()
			body.Layer, body.Mask = children[0].Layer, children[0].Mask
		} else {
			body.Shape = physics3d.CompoundShape(children...)
		}
		body.Rot = rot
		body.Tag = b.tag(ni)
		body.IsTrigger = true
		b.out.Bodies = append(b.out.Bodies, NodeBody{Node: ni, Body: &body})
	}
}

// buildMotion adds the body of motion node mi with the colliders and triggers of every node it owns.
func (b *physicsBuilder) buildMotion(mi int, motion gltf.PhysicsMotion, nodes []int) {
	pos, rot, scale := rigidFrame(b.world(mi))
	inv := frameInverse(pos, rot)
	var children []physics3d.CompoundChild
	friction, restitution := b.defaultSurface()
	haveSurface := false
	for _, ni := range nodes {
		if b.owner[ni] != mi {
			continue
		}
		toBody := inv.Mul(b.world(ni))
		np := b.phys.Node(ni)
		if nc, legacy := b.annotated[ni]; legacy {
			nc.WorldMatrix = toBody
			bs := BuildBodyShape(b.doc, []gltf.NodeCollider{nc}, BodyShapeOptions{MaxHullVertices: b.opts.MaxHullVertices, ConcaveAsHull: true})
			children = append(children, bs.Children...)
			if !haveSurface && (nc.HasFriction || nc.HasRestitution) && len(bs.Children) > 0 {
				haveSurface = true
				_, friction, restitution, _, _ = resolveColliderProps(nc, b.opts.ColliderOptions)
			}
		} else if np != nil && np.Collider != nil {
			if child, ok := b.geometryChild(np.Collider.Geometry, toBody); ok {
				child.Layer, child.Mask = b.filterMasks(np.Collider.CollisionFilter)
				children = append(children, child)
				if f, r, ok := b.surface(np.Collider.PhysicsMaterial); ok && !haveSurface {
					haveSurface = true
					friction, restitution = f, r
				}
			}
		}
		if np != nil && np.Trigger != nil && np.Trigger.HasGeometry {
			if child, ok := b.geometryChild(np.Trigger.Geometry, toBody); ok {
				child.Layer, child.Mask = b.filterMasks(np.Trigger.CollisionFilter)
				child.Trigger = true
				children = append(children, child)
			}
		}
	}

	solid := 0
	for i := range children {
		if !children[i].Trigger {
			children[i].Density = b.opts.Density
			solid++
		}
	}
	target := float32(0)
	if motion.HasMass && motion.Mass > 0 {
		target = motion.Mass
	}
	props := physics3d.ComputeCompoundMassProperties(children, target)
	mass := props.Mass
	if mass <= 0 {
		mass = target
	}
	if mass <= 0 {
		mass = 1
	}
	com := props.CenterOfMass
	if motion.HasCenterOfMass {
		c := motion.CenterOfMass
		com = physics3d.Vec3{X: c.X * scale.X, Y: c.Y * scale.Y, Z: c.Z * scale.Z}
	}

	body := physics3d.NewDynamicBody(physics3d.Shape{}, pos, mass)
	switch {
	case len(children) == 0:
		body.Shape = physics3d.CompoundShape()
	case len(children) == 1 && (!children[0].Trigger || solid == 0):
		body.Shape = children[0].LocalShape()
		body.Layer, body.Mask = children[0].Layer, children[0].Mask
		body.IsTrigger = children[0].Trigger
	default:
		body.Shape = physics3d.CompoundShape(children...)
	}
	body.Rot = rot
	body.Tag = b.tag(mi)
	body.Friction, body.Restitution = friction, restitution
	body.GravityScale = motion.GravityFactor
	body.Vel = rot.RotateVec(vec3FromMath3d(motion.LinearVelocity))
	body.AngVel = rot.RotateVec(vec3FromMath3d(motion.AngularVelocity))
	// SetCenterOfMass and SetInertia mark both as authored, so AddBody keeps them instead of deriving them from the shape again.
	body.SetCenterOfMass(com)
	switch {
	case motion.HasInertia:
		// A zero moment is the draft's infinite one: SetInertia locks rotation about that principal axis.
		body.SetInertia(vec3FromMath3d(motion.InertiaDiagonal))
		if q := quatFromMath3d(motion.InertiaOrientation).Norm(); !q.IsIdentity() {
			body.InvInertiaTensor = body.InvInertiaTensor.Rotated(q)
		}
	case props.Mass > 0:
		body.SetInertiaTensor(shiftedInertia(props.Inertia, props.Mass, props.CenterOfMass.Sub(com)))
	default:
		// No solid collider to measure: a unit cube's inertia.
		i := mass / 6
		body.SetInertia(physics3d.Vec3{X: i, Y: i, Z: i})
	}
	if body.InvInertiaTensor.IsZero() {
		body.LockRotation = true
	}
	// Kinematic last: SetCenterOfMass leaves a kinematic body's inertia alone.
	body.Kinematic = motion.IsKinematic || (motion.HasMass && motion.Mass == 0)
	b.out.Bodies = append(b.out.Bodies, NodeBody{Node: mi, Body: &body})
}

// shiftedInertia returns inertia, taken about a mass's own center, about the point d away from that center (the parallel-axis theorem).
func shiftedInertia(inertia physics3d.SymMat3, mass float32, d physics3d.Vec3) physics3d.SymMat3 {
	if d == (physics3d.Vec3{}) {
		return inertia
	}
	m, x, y, z := float64(mass), float64(d.X), float64(d.Y), float64(d.Z)
	return physics3d.SymMat3{
		XX: float32(float64(inertia.XX) + m*(y*y+z*z)),
		YY: float32(float64(inertia.YY) + m*(x*x+z*z)),
		ZZ: float32(float64(inertia.ZZ) + m*(x*x+y*y)),
		XY: float32(float64(inertia.XY) - m*x*y),
		XZ: float32(float64(inertia.XZ) - m*x*z),
		YZ: float32(float64(inertia.YZ) - m*y*z),
	}
}

// jointBody returns the body that carries node ni's attachment frame: its motion's body, or else the static collider body of the nearest node at or above it that has exactly one, so the joint's two objects skip colliding as the draft asks; nil means the world.
func (b *physicsBuilder) jointBody(ni int) *physics3d.Body {
	if o := b.owner[ni]; o >= 0 {
		return b.out.Body(o)
	}
	for steps := 0; ni >= 0 && ni < len(b.doc.Nodes) && steps <= len(b.doc.Nodes); steps++ {
		var found *physics3d.Body
		count := 0
		for _, nb := range b.out.Bodies {
			if nb.Node == ni && !nb.Body.IsTrigger {
				found = nb.Body
				count++
			}
		}
		if count == 1 {
			return found
		}
		ni = b.doc.Nodes[ni].Parent
	}
	return nil
}

// attachFrame returns node ni's transform relative to body (the world for nil) as an anchor and a rotation.
func (b *physicsBuilder) attachFrame(ni int, body *physics3d.Body) (physics3d.Vec3, physics3d.Quat) {
	m := b.world(ni)
	if body != nil {
		m = frameInverse(body.Pos, body.Rot).Mul(m)
	}
	pos, rot, _ := rigidFrame(m)
	return pos, rot
}

func movable(body *physics3d.Body) bool {
	return body != nil && !body.Static
}

const gltfUnbounded = math.MaxFloat32

func (b *physicsBuilder) buildJoint(ni int, nj gltf.PhysicsNodeJoint) {
	a, c := b.jointBody(ni), b.jointBody(nj.ConnectedNode)
	if a == c || (!movable(a) && !movable(c)) {
		return
	}
	anchorA, frameA := b.attachFrame(ni, a)
	anchorB, frameB := b.attachFrame(nj.ConnectedNode, c)
	j := physics3d.NewSixDOFJoint(a, c, anchorA, anchorB)
	j.LocalFrameA, j.LocalFrameB = frameA, frameB
	j.CollideConnected = nj.EnableCollision
	def := b.phys.Joints[nj.Joint]
	for _, l := range def.Limits {
		applyGLTFJointLimit(j, l)
	}
	for _, d := range def.Drives {
		b.applyGLTFJointDrive(j, d)
	}
	b.out.Joints = append(b.out.Joints, NodeJoint{Node: ni, Joint: j})
}

// applyGLTFJointLimit narrows j's axes by limit l.
func applyGLTFJointLimit(j *physics3d.SixDOFJoint, l gltf.PhysicsJointLimit) {
	axes, cfgs := l.LinearAxes, &j.Linear
	if axes == nil {
		axes, cfgs = l.AngularAxes, &j.Angular
	}
	lo, hi := float32(-gltfUnbounded), float32(gltfUnbounded)
	if len(axes) == 1 {
		if l.HasMin {
			lo = l.Min
		}
		if l.HasMax {
			hi = l.Max
		}
	} else if l.HasMax {
		// A 2D or 3D limit bounds a distance or angle that is never negative; per axis it keeps [-max, max].
		lo, hi = -l.Max, l.Max
	}
	if lo == -gltfUnbounded && hi == gltfUnbounded {
		return
	}
	// A finite stiffness makes the limit a spring that pushes back past the range; without one it is hard.
	soft := l.HasStiffness && l.Stiffness > 0
	for _, ax := range axes {
		cfg := &cfgs[ax]
		axLo, axHi := lo, hi
		switch cfg.Mode {
		case physics3d.AxisLocked:
			continue
		case physics3d.AxisLimited:
			axLo, axHi = max(axLo, cfg.Min), min(axHi, cfg.Max)
		}
		switch {
		case soft:
			cfg.LimitStiffness, cfg.LimitDamping = l.Stiffness, l.Damping
		case axLo == 0 && axHi == 0:
			cfg.Mode, cfg.LimitStiffness, cfg.LimitDamping = physics3d.AxisLocked, 0, 0
			continue
		default:
			cfg.LimitStiffness, cfg.LimitDamping = 0, 0
		}
		cfg.Mode, cfg.Min, cfg.Max = physics3d.AxisLimited, axLo, axHi
	}
}

// applyGLTFJointDrive sets the drive of d's axis on j.
func (b *physicsBuilder) applyGLTFJointDrive(j *physics3d.SixDOFJoint, d gltf.PhysicsJointDrive) {
	var cfg *physics3d.AxisConfig
	switch d.Type {
	case gltf.PhysicsDriveLinear:
		cfg = &j.Linear[d.Axis]
	case gltf.PhysicsDriveAngular:
		cfg = &j.Angular[d.Axis]
	default:
		return
	}
	stiffness, damping := d.Stiffness, d.Damping
	switch d.Mode {
	case gltf.PhysicsDriveForce:
	case gltf.PhysicsDriveAcceleration:
		m := gltfAxisEffectiveMass(j, d.Type == gltf.PhysicsDriveAngular, d.Axis)
		if m <= 0 {
			return
		}
		stiffness *= m
		damping *= m
	default:
		return
	}
	if d.HasMaxForce && d.MaxForce == 0 {
		return
	}
	switch {
	case stiffness > 0:
		cfg.Drive, cfg.TargetPos = physics3d.DrivePosition, d.PositionTarget
	case damping > 0:
		cfg.Drive = physics3d.DriveVelocity
	default:
		return
	}
	cfg.Stiffness, cfg.Damping, cfg.TargetVel = stiffness, damping, d.VelocityTarget
	if d.HasMaxForce {
		cfg.MaxForce = d.MaxForce
	}
}

// gltfAxisEffectiveMass returns the mass (linear) or moment of inertia (angular) that axis of j moves, from the bodies' current mass properties, or 0 when neither body can move along it.
func gltfAxisEffectiveMass(j *physics3d.SixDOFJoint, angular bool, axis int) float32 {
	invMass := func(body *physics3d.Body) float32 {
		if body == nil || body.Static || body.Kinematic {
			return 0
		}
		return body.InvMass
	}
	if !angular {
		k := invMass(j.BodyA) + invMass(j.BodyB)
		if k <= 0 {
			return 0
		}
		return 1 / k
	}
	frame := j.LocalFrameA
	if j.BodyA != nil {
		frame = j.BodyA.Rot.Mul(frame)
	}
	var unit physics3d.Vec3
	switch axis {
	case 0:
		unit.X = 1
	case 1:
		unit.Y = 1
	default:
		unit.Z = 1
	}
	dir := frame.Norm().RotateVec(unit)
	var k float32
	for _, body := range [2]*physics3d.Body{j.BodyA, j.BodyB} {
		if invMass(body) > 0 {
			k += body.WorldInvInertiaTensor().QuadForm(dir)
		}
	}
	if k <= 0 {
		return 0
	}
	return 1 / k
}
