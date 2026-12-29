package scene3d

import (
	"errors"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Layer bitmask constants for node filtering in raycasts and picking.
const (
	// LayerDefault is the default layer assigned to nodes created by NewNode.
	LayerDefault uint32 = 1 << 0
	// LayerAll matches every non-zero layer bit.
	LayerAll uint32 = ^uint32(0)
)

// Hierarchy errors returned by Node tree mutations.
var (
	// ErrNilNode is returned when a nil node is passed to AddChild or Attach.
	ErrNilNode = errors.New("scene3d: nil node")
	// ErrCycle is returned when parenting a node would introduce a cycle.
	ErrCycle = errors.New("scene3d: hierarchy cycle detected")
	// ErrNotDecomposable is returned by a keep-world reparent whose new parent is singular or whose exact local transform needs shear, which a Transform cannot hold.
	ErrNotDecomposable = errors.New("scene3d: local transform is not decomposable to TRS")
)

// Node is a transformable element in a 3D scene hierarchy.
//
// Always construct nodes with [NewNode] so Local defaults to TransformIdentity,
// Visible and Enabled default to true, Layer defaults to LayerDefault, and
// LocalBounds defaults to AABBEmpty.
//
// World transforms, matrices, and bounds are cached and recomputed lazily when
// dirty. Prefer the setter methods (SetLocal, SetPosition, SetRotation,
// SetScale, SetLocalBounds) or call MarkDirty after mutating Local directly so
// dirty flags propagate immediately to descendants.
type Node struct {
	Name        string
	Local       math3d.Transform
	Visible     bool
	Enabled     bool
	Layer       uint32
	LocalBounds math3d.AABB
	Tags        []string
	UserData    any
	Attachments map[string]any
	Collider    Collider
	// SkipFrustumCull, when true, keeps this node in Scene frustum queries and
	// render3d queues even when its world bounds are empty or lie outside the
	// camera frustum (for sky domes, vertex-displaced meshes, or procedural
	// geometry). Visibility, Enabled, and layer masks still apply. Prefer
	// [Node.SetSkipFrustumCull] or call [Scene.UpdateTransforms] after mutating
	// this field on a node already attached to a Scene.
	SkipFrustumCull bool
	// OnBeforeRender is an optional callback invoked by renderers (such as
	// scenemodel.Renderer) before rendering a visible node for cam, allowing
	// camera-dependent updates such as billboards, mirrors, or portals.
	OnBeforeRender func(cam *Camera)
	// RenderOrder sets an explicit ascending draw-order tier (0 by default)
	// propagated to render3d.DrawItem.RenderOrder. Lower values draw before
	// higher values in both opaque and transparent queues.
	RenderOrder int

	parent       *Node
	children     []*Node
	sockets      map[string]*Node
	scene        *Scene
	id           uint64
	skipCullSlot int

	initialized         bool
	dirty               bool
	subtreeDirty        bool
	worldTransformDirty bool
	boundsDirty         bool
	hadCollider         bool
	hasBVH              bool
	bvhQueued           bool
	bvhHandle           BVHHandle
	dirtyUpdates        uint64
	cachedLocal         math3d.Transform
	cachedLocalBounds   math3d.AABB
	worldTransform      math3d.Transform
	worldMat            math3d.Mat4
	worldBounds         math3d.AABB
	// visGen and visOK memoize Scene.activeVisible for one scene query (Scene.visGen), so hits under a deep chain do not each walk every ancestor (#546).
	visGen uint64
	visOK  bool
}

// NewNode returns a new visible, enabled Node with an identity local transform,
// LayerDefault, and an empty local bounding box.
func NewNode(name string) *Node {
	return &Node{
		Name:                name,
		Local:               math3d.TransformIdentity(),
		Visible:             true,
		Enabled:             true,
		Layer:               LayerDefault,
		LocalBounds:         math3d.AABBEmpty(),
		dirty:               true,
		worldTransformDirty: true,
		boundsDirty:         true,
	}
}

// ID returns n's scene-assigned unique identifier, or 0 if n is nil or not attached to a Scene.
func (n *Node) ID() uint64 {
	if n == nil {
		return 0
	}
	return n.id
}

// Parent returns n's parent node, or nil if n is a root.
func (n *Node) Parent() *Node {
	if n == nil {
		return nil
	}
	return n.parent
}

// Children returns a shallow copy of n's direct children slice.
func (n *Node) Children() []*Node {
	if n == nil || len(n.children) == 0 {
		return nil
	}
	return slices.Clone(n.children)
}

// IsDescendantOf reports whether ancestor is an ancestor of n in the hierarchy.
func (n *Node) IsDescendantOf(ancestor *Node) bool {
	if n == nil || ancestor == nil {
		return false
	}
	for p := n.parent; p != nil; p = p.parent {
		if p == ancestor {
			return true
		}
	}
	return false
}

// AddChild attaches child as a direct child of n, detaching it from any
// previous parent. It returns ErrNilNode if child is nil and ErrCycle if child
// is n or an ancestor of n.
func (n *Node) AddChild(child *Node) error {
	if n == nil || child == nil {
		return ErrNilNode
	}
	if child == n || n.IsDescendantOf(child) {
		return ErrCycle
	}
	if child.parent == n {
		return nil
	}
	if child.parent != nil {
		child.parent.RemoveChild(child)
	}
	n.children = append(n.children, child)
	child.parent = n
	if n.scene != nil {
		child.attachToScene(n.scene)
	}
	child.MarkDirty()
	return nil
}

// RemoveChild detaches child from n and returns true if child was a direct
// child of n.
func (n *Node) RemoveChild(child *Node) bool {
	if n == nil || child == nil || child.parent != n {
		return false
	}
	idx := slices.Index(n.children, child)
	if idx < 0 {
		return false
	}
	n.children = slices.Delete(n.children, idx, idx+1)
	child.parent = nil
	for name, sock := range n.sockets {
		if sock == child {
			delete(n.sockets, name)
		}
	}
	if child.scene != nil {
		child.detachFromScene()
	}
	child.MarkDirty()
	return true
}

func (n *Node) attachToScene(s *Scene) {
	if n.scene == s {
		return
	}
	if n.scene != nil {
		n.detachFromScene()
	}
	n.scene = s
	if n.id == 0 {
		s.nextNodeID++
		n.id = s.nextNodeID
	}
	s.syncSkipCull(n)
	s.queueBVH(n)
	for _, c := range n.children {
		c.attachToScene(s)
	}
}

func (n *Node) detachFromScene() {
	s := n.scene
	if s == nil {
		return
	}
	s.removeSkipCull(n)
	if n.hasBVH {
		if s.bvh != nil {
			s.bvh.Remove(n.bvhHandle)
		}
		n.bvhHandle = BVHHandle{}
		n.hasBVH = false
	}
	n.bvhQueued = false
	n.scene = nil
	for _, c := range n.children {
		c.detachFromScene()
	}
}

// setParent moves n under newParent while keeping n's Local transform
// unchanged. Passing nil detaches n from its current parent.
func (n *Node) setParent(newParent *Node) error {
	if n == nil {
		return ErrNilNode
	}
	if newParent == nil {
		if n.parent != nil {
			n.parent.RemoveChild(n)
		}
		return nil
	}
	return newParent.AddChild(n)
}

// setParentKeepWorld moves n under newParent while adjusting n.Local so n
// remains at its current world matrix. Passing nil detaches n to root.
//
// It returns ErrNotDecomposable and changes nothing when newParent's world
// matrix is singular or the exact local transform needs shear, which a
// Transform cannot hold (a rotated child under a non-uniformly scaled parent).
func (n *Node) setParentKeepWorld(newParent *Node) error {
	if n == nil {
		return ErrNilNode
	}
	if newParent == n || (newParent != nil && newParent.IsDescendantOf(n)) {
		return ErrCycle
	}
	if newParent == nil {
		world := n.WorldTransform()
		if err := n.setParent(nil); err != nil {
			return err
		}
		n.SetLocal(world)
		return nil
	}
	// Rendering uses the composed matrix, so solve local = parent⁻¹ · world on matrices. Transform.Inverse().Mul is not exact for a non-uniformly scaled, rotated parent and moved the child (#546).
	parentInv, ok := newParent.WorldMatrix().Inverse()
	if !ok {
		return ErrNotDecomposable
	}
	pos, rot, scale, ok := parentInv.Mul(n.WorldMatrix()).Decompose()
	if !ok {
		return ErrNotDecomposable
	}
	if err := n.setParent(newParent); err != nil {
		return err
	}
	n.SetLocal(math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
	return nil
}

// SetParent moves n under newParent (or detaches it to root when newParent is
// nil). When keepWorld is true, n.Local is adjusted so n preserves its current
// world transform; when false, n.Local is left unchanged.
func (n *Node) SetParent(newParent *Node, keepWorld bool) error {
	if keepWorld {
		return n.setParentKeepWorld(newParent)
	}
	return n.setParent(newParent)
}

// Detach removes n from its current parent. When keepWorld is true, n.Local is
// updated to n's prior world transform so its world pose is preserved exactly.
// Returns true if n had a parent and was detached.
func (n *Node) Detach(keepWorld bool) bool {
	if n == nil || n.parent == nil {
		return false
	}
	if keepWorld {
		world := n.WorldTransform()
		if !n.parent.RemoveChild(n) {
			return false
		}
		n.SetLocal(world)
		return true
	}
	return n.parent.RemoveChild(n)
}

// FindByName searches n and its descendants in pre-order for the first node
// whose Name equals name, or nil if none matches.
func (n *Node) FindByName(name string) *Node {
	if n == nil {
		return nil
	}
	if n.Name == name {
		return n
	}
	for _, c := range n.children {
		if found := c.FindByName(name); found != nil {
			return found
		}
	}
	return nil
}

// Walk traverses n and its descendants in pre-order depth-first order, calling
// fn on each node. If fn returns false, traversal stops immediately.
func (n *Node) Walk(fn func(*Node) bool) {
	if n == nil || fn == nil {
		return
	}
	n.walk(fn)
}

func (n *Node) walk(fn func(*Node) bool) bool {
	if !fn(n) {
		return false
	}
	for _, c := range n.children {
		if !c.walk(fn) {
			return false
		}
	}
	return true
}

// WalkVisible traverses n and its descendants in pre-order depth-first order,
// skipping any node (and its entire subtree) where Visible or Enabled is false.
// If fn returns false, traversal stops immediately.
func (n *Node) WalkVisible(fn func(*Node) bool) {
	if n == nil || fn == nil {
		return
	}
	n.walkVisible(fn)
}

func (n *Node) walkVisible(fn func(*Node) bool) bool {
	if !n.Visible || !n.Enabled {
		return true
	}
	if !fn(n) {
		return false
	}
	for _, c := range n.children {
		if !c.walkVisible(fn) {
			return false
		}
	}
	return true
}

// Clone returns a detached copy of n with fresh dirty flags and no parent,
// Scene, or BVH membership. Tags and Attachments maps are cloned independently;
// UserData, Collider, and OnBeforeRender are copied by value. When recursive is
// true, all descendants and defined socket bindings are cloned recursively into
// an independent subtree. Returns nil when n is nil.
func (n *Node) Clone(recursive bool) *Node {
	if n == nil {
		return nil
	}
	clone := &Node{
		Name:                n.Name,
		Local:               n.Local,
		Visible:             n.Visible,
		Enabled:             n.Enabled,
		Layer:               n.Layer,
		LocalBounds:         n.LocalBounds,
		Tags:                slices.Clone(n.Tags),
		UserData:            n.UserData,
		Attachments:         maps.Clone(n.Attachments),
		Collider:            n.Collider,
		SkipFrustumCull:     n.SkipFrustumCull,
		OnBeforeRender:      n.OnBeforeRender,
		RenderOrder:         n.RenderOrder,
		dirty:               true,
		worldTransformDirty: true,
		boundsDirty:         true,
	}
	if !recursive || len(n.children) == 0 {
		return clone
	}
	clone.children = make([]*Node, len(n.children))
	var childMap map[*Node]*Node
	if len(n.sockets) > 0 {
		childMap = make(map[*Node]*Node, len(n.children))
	}
	for i, c := range n.children {
		cc := c.Clone(true)
		cc.parent = clone
		clone.children[i] = cc
		if childMap != nil {
			childMap[c] = cc
		}
	}
	if len(n.sockets) > 0 {
		clone.sockets = make(map[string]*Node, len(n.sockets))
		for name, sock := range n.sockets {
			if mapped, ok := childMap[sock]; ok {
				clone.sockets[name] = mapped
			}
		}
	}
	return clone
}

func finiteMat4(m math3d.Mat4) bool {
	for _, v := range m {
		if !finite32(v) {
			return false
		}
	}
	return true
}

func finiteQuat(q math3d.Quat) bool {
	return finite32(q.X) && finite32(q.Y) && finite32(q.Z) && finite32(q.W)
}

func normDir64(x, y, z float64) (math3d.Vec3, bool) {
	lenSq := x*x + y*y + z*z
	if math.IsNaN(lenSq) || math.IsInf(lenSq, 0) || lenSq <= 1e-24 {
		return math3d.Vec3{}, false
	}
	inv := 1 / math.Sqrt(lenSq)
	v := math3d.Vec3{X: float32(x * inv), Y: float32(y * inv), Z: float32(z * inv)}
	if !v.IsFinite() {
		return math3d.Vec3{}, false
	}
	return v, true
}

// LookAt rotates n so its local -Z forward axis points from n's current world
// position toward world-space target, with world-space up guiding the roll
// orientation (matching [Camera.LookAt]). It works accurately under rotated,
// translated, non-uniformly scaled, and mirrored parent hierarchies.
//
// Degenerate or non-finite inputs (nil receiver, non-finite target/up,
// target coincident with n's world position, or a singular/non-finite parent
// world matrix) leave n's rotation unchanged without producing NaN.
func (n *Node) LookAt(target, up math3d.Vec3) {
	if n == nil || !target.IsFinite() || !up.IsFinite() || !n.Local.Pos.IsFinite() {
		return
	}
	var (
		worldPos  math3d.Vec3
		parentInv math3d.Mat4
		hasParent bool
	)
	if n.parent != nil {
		parentMat := n.parent.WorldMatrix()
		if !finiteMat4(parentMat) {
			return
		}
		var invOK bool
		parentInv, invOK = parentMat.Inverse()
		if !invOK || !finiteMat4(parentInv) {
			return
		}
		worldPos = parentMat.TransformPoint(n.Local.Pos)
		hasParent = true
	} else {
		worldPos = n.Local.Pos
	}
	if !worldPos.IsFinite() {
		return
	}
	fwdWorld, ok := normDir64(
		float64(target.X)-float64(worldPos.X),
		float64(target.Y)-float64(worldPos.Y),
		float64(target.Z)-float64(worldPos.Z),
	)
	if !ok {
		return
	}
	upWorld, okUp := normDir64(float64(up.X), float64(up.Y), float64(up.Z))
	if !okUp {
		upWorld = math3d.Vec3Up()
	}

	localFwd := fwdWorld
	localUp := upWorld
	if hasParent {
		lf := parentInv.TransformDir(fwdWorld)
		localFwd, ok = normDir64(float64(lf.X), float64(lf.Y), float64(lf.Z))
		if !ok {
			return
		}
		lu := parentInv.TransformDir(upWorld)
		if u, ok := normDir64(float64(lu.X), float64(lu.Y), float64(lu.Z)); ok {
			localUp = u
		} else {
			localUp = math3d.Vec3Up()
		}
	}
	q := math3d.LookRotation(localFwd, localUp).Norm()
	if !finiteQuat(q) {
		return
	}
	n.SetRotation(q)
}

// LocalToWorld transforms a point p from n's local space into world space
// (applying scale, rotation, and translation). Returns p unchanged when n is
// nil, or the zero vector if the result is non-finite.
func (n *Node) LocalToWorld(p math3d.Vec3) math3d.Vec3 {
	if n == nil {
		return p
	}
	if !p.IsFinite() {
		return math3d.Vec3Zero()
	}
	out := n.WorldMatrix().TransformPoint(p)
	if !out.IsFinite() {
		return math3d.Vec3Zero()
	}
	return out
}

// WorldToLocal transforms a world-space point p into n's local space using the
// inverse of n's world matrix. Returns p unchanged when n is nil, or the zero
// vector if p is non-finite or n's world matrix is singular or non-finite.
func (n *Node) WorldToLocal(p math3d.Vec3) math3d.Vec3 {
	if n == nil {
		return p
	}
	if !p.IsFinite() {
		return math3d.Vec3Zero()
	}
	wm := n.WorldMatrix()
	if !finiteMat4(wm) {
		return math3d.Vec3Zero()
	}
	inv, ok := wm.Inverse()
	if !ok || !finiteMat4(inv) {
		return math3d.Vec3Zero()
	}
	out := inv.TransformPoint(p)
	if !out.IsFinite() {
		return math3d.Vec3Zero()
	}
	return out
}

// LocalDirToWorld transforms a direction vector d from n's local space into
// world space (applying rotation and scale, ignoring translation). Returns d
// unchanged when n is nil, or the zero vector if the result is non-finite.
func (n *Node) LocalDirToWorld(d math3d.Vec3) math3d.Vec3 {
	if n == nil {
		return d
	}
	if !d.IsFinite() {
		return math3d.Vec3Zero()
	}
	out := n.WorldMatrix().TransformDir(d)
	if !out.IsFinite() {
		return math3d.Vec3Zero()
	}
	return out
}

// WorldDirToLocal transforms a world-space direction vector d into n's local
// space using the inverse of n's world matrix (ignoring translation). Returns d
// unchanged when n is nil, or the zero vector if d is non-finite or n's world
// matrix is singular or non-finite.
func (n *Node) WorldDirToLocal(d math3d.Vec3) math3d.Vec3 {
	if n == nil {
		return d
	}
	if !d.IsFinite() {
		return math3d.Vec3Zero()
	}
	wm := n.WorldMatrix()
	if !finiteMat4(wm) {
		return math3d.Vec3Zero()
	}
	inv, ok := wm.Inverse()
	if !ok || !finiteMat4(inv) {
		return math3d.Vec3Zero()
	}
	out := inv.TransformDir(d)
	if !out.IsFinite() {
		return math3d.Vec3Zero()
	}
	return out
}

// EffectiveVisible reports whether n and every ancestor up to the root have Visible == true.
func (n *Node) EffectiveVisible() bool {
	for p := n; p != nil; p = p.parent {
		if !p.Visible {
			return false
		}
	}
	return n != nil
}

// EffectiveEnabled reports whether n and every ancestor up to the root have Enabled == true.
func (n *Node) EffectiveEnabled() bool {
	for p := n; p != nil; p = p.parent {
		if !p.Enabled {
			return false
		}
	}
	return n != nil
}

// SetVisible sets n.Visible.
func (n *Node) SetVisible(visible bool) {
	if n == nil {
		return
	}
	n.Visible = visible
}

// SetEnabled sets n.Enabled.
func (n *Node) SetEnabled(enabled bool) {
	if n == nil {
		return
	}
	n.Enabled = enabled
}

// SetSkipFrustumCull sets n.SkipFrustumCull and immediately updates n's
// registration in its owning Scene (if attached).
func (n *Node) SetSkipFrustumCull(skip bool) {
	if n == nil {
		return
	}
	n.SkipFrustumCull = skip
	if n.scene != nil {
		n.scene.syncSkipCull(n)
	}
}

// SetLocal replaces n.Local and marks n and all descendants dirty. When t equals the transform n already has, the cached world transforms of the subtree stay valid and only n itself is checked again for bounds, Collider and SkipFrustumCull written directly; call MarkDirty to force a recomputation.
func (n *Node) SetLocal(t math3d.Transform) {
	// A Local written directly since the last propagation differs from cachedLocal and still has to reach the descendants.
	unchanged := n.Local == t && (!n.initialized || n.dirty || n.Local == n.cachedLocal)
	n.Local = t
	if !unchanged {
		if n.dirty && n.boundsDirty && n.subtreeDirty {
			n.worldTransformDirty = true
			if s := n.scene; s != nil {
				if n.SkipFrustumCull != (n.skipCullSlot != 0) {
					s.syncSkipCull(n)
				}
				if !n.bvhQueued && (n.hasBVH || !n.LocalBounds.Empty() || n.Collider != nil) {
					s.queueBVH(n)
				}
			}
			return
		}
		n.MarkDirty()
		return
	}
	if s := n.scene; s != nil {
		if n.SkipFrustumCull != (n.skipCullSlot != 0) {
			s.syncSkipCull(n)
		}
		if !n.bvhQueued && (n.boundsDirty || n.LocalBounds != n.cachedLocalBounds || n.Collider != nil || n.hadCollider || (n.hasBVH != !n.LocalBounds.Empty())) {
			s.queueBVH(n)
		}
	}
}

// SetPosition updates n.Local.Pos as [Node.SetLocal] does.
func (n *Node) SetPosition(pos math3d.Vec3) {
	t := n.Local
	t.Pos = pos
	n.SetLocal(t)
}

// SetRotation updates n.Local.Rot as [Node.SetLocal] does.
func (n *Node) SetRotation(rot math3d.Quat) {
	t := n.Local
	t.Rot = rot
	n.SetLocal(t)
}

// SetScale updates n.Local.Scale as [Node.SetLocal] does.
func (n *Node) SetScale(scale math3d.Vec3) {
	t := n.Local
	t.Scale = scale
	n.SetLocal(t)
}

// SetLocalBounds updates n.LocalBounds and invalidates n's cached world bounds.
func (n *Node) SetLocalBounds(bounds math3d.AABB) {
	n.LocalBounds = bounds
	n.boundsDirty = true
	if n.scene != nil {
		n.scene.queueBVH(n)
	}
}

// SetCollider assigns a narrow-phase Collider to n and invalidates cached world bounds.
func (n *Node) SetCollider(c Collider) {
	n.Collider = c
	n.boundsDirty = true
	if n.scene != nil {
		n.scene.queueBVH(n)
	}
}

// FitBoundsToCollider copies n.Collider.LocalBounds() into n.LocalBounds when
// n.Collider is non-nil.
func (n *Node) FitBoundsToCollider() {
	if n.Collider == nil {
		return
	}
	n.SetLocalBounds(n.Collider.LocalBounds())
}

// MarkDirty invalidates cached world transforms and bounds for n and every
// descendant in its subtree.
func (n *Node) MarkDirty() {
	if n == nil {
		return
	}
	n.dirty = true
	n.worldTransformDirty = true
	n.boundsDirty = true
	if s := n.scene; s != nil {
		if n.SkipFrustumCull != (n.skipCullSlot != 0) {
			s.syncSkipCull(n)
		}
		if !n.bvhQueued && (n.hasBVH || !n.LocalBounds.Empty() || n.Collider != nil) {
			s.queueBVH(n)
		}
	}
	for _, c := range n.children {
		needQueue := c.scene != nil && !c.bvhQueued && (c.hasBVH || !c.LocalBounds.Empty() || c.Collider != nil)
		if !c.dirty || !c.boundsDirty || !c.subtreeDirty || needQueue {
			c.MarkDirty()
		}
	}
	n.subtreeDirty = true
}

// IsDirty reports whether n's cached world transform needs recomputation.
func (n *Node) IsDirty() bool {
	if n == nil {
		return false
	}
	return n.dirty || !n.initialized || n.Local != n.cachedLocal
}

// DirtyUpdates returns the cumulative number of times n's cached world
// transform and matrix have been recomputed.
func (n *Node) DirtyUpdates() uint64 {
	if n == nil {
		return 0
	}
	return n.dirtyUpdates
}

// syncDirtyAncestors detects direct field mutations to Local on n or any
// ancestor and propagates dirty flags downward before recomputing.
func (n *Node) syncDirtyAncestors() {
	var topMutated *Node
	for p := n; p != nil; p = p.parent {
		if !p.initialized || (!p.dirty && p.Local != p.cachedLocal) {
			topMutated = p
		}
	}
	if topMutated != nil {
		topMutated.MarkDirty()
	}
}

// localToMat4Fast computes t.ToMat4() with an identity-rotation fast path.
func localToMat4Fast(t math3d.Transform) math3d.Mat4 {
	q := t.Rot
	if q.X == 0 && q.Y == 0 && q.Z == 0 && (q.W == 1 || q.W == -1 || q.W == 0) {
		return math3d.Mat4{
			t.Scale.X, 0, 0, 0,
			0, t.Scale.Y, 0, 0,
			0, 0, t.Scale.Z, 0,
			t.Pos.X, t.Pos.Y, t.Pos.Z, 1,
		}
	}
	return t.ToMat4()
}

// mulAffineMat4 multiplies two column-major 4x4 affine matrices whose bottom
// row is (0, 0, 0, 1), performing 36 multiplies instead of 64.
func mulAffineMat4(a, b math3d.Mat4) math3d.Mat4 {
	a0, a1, a2 := a[0], a[1], a[2]
	a4, a5, a6 := a[4], a[5], a[6]
	a8, a9, a10 := a[8], a[9], a[10]
	a12, a13, a14 := a[12], a[13], a[14]

	b0, b1, b2 := b[0], b[1], b[2]
	b4, b5, b6 := b[4], b[5], b[6]
	b8, b9, b10 := b[8], b[9], b[10]
	b12, b13, b14 := b[12], b[13], b[14]

	return math3d.Mat4{
		a0*b0 + a4*b1 + a8*b2,
		a1*b0 + a5*b1 + a9*b2,
		a2*b0 + a6*b1 + a10*b2,
		0,

		a0*b4 + a4*b5 + a8*b6,
		a1*b4 + a5*b5 + a9*b6,
		a2*b4 + a6*b5 + a10*b6,
		0,

		a0*b8 + a4*b9 + a8*b10,
		a1*b8 + a5*b9 + a9*b10,
		a2*b8 + a6*b9 + a10*b10,
		0,

		a0*b12 + a4*b13 + a8*b14 + a12,
		a1*b12 + a5*b13 + a9*b14 + a13,
		a2*b12 + a6*b13 + a10*b14 + a14,
		1,
	}
}

// localToMat4FastInto writes t's column-major 4x4 TRS matrix directly into dst
// with identity-rotation, already-unit-quaternion, and unit-scale fast paths.
func localToMat4FastInto(dst *math3d.Mat4, t *math3d.Transform) {
	q := t.Rot
	x, y, z, w := q.X, q.Y, q.Z, q.W
	if x == 0 && y == 0 && z == 0 && (w == 1 || w == -1 || w == 0) {
		dst[0], dst[1], dst[2], dst[3] = t.Scale.X, 0, 0, 0
		dst[4], dst[5], dst[6], dst[7] = 0, t.Scale.Y, 0, 0
		dst[8], dst[9], dst[10], dst[11] = 0, 0, t.Scale.Z, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	lenSq := x*x + y*y + z*z + w*w
	if lenSq == 0 {
		dst[0], dst[1], dst[2], dst[3] = t.Scale.X, 0, 0, 0
		dst[4], dst[5], dst[6], dst[7] = 0, t.Scale.Y, 0, 0
		dst[8], dst[9], dst[10], dst[11] = 0, 0, t.Scale.Z, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	diff := lenSq - 1
	if diff < -1e-5 || diff > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(lenSq)))
		x *= inv
		y *= inv
		z *= inv
		w *= inv
	}
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z

	r00, r10, r20 := 1-2*(yy+zz), 2*(xy+wz), 2*(xz-wy)
	r01, r11, r21 := 2*(xy-wz), 1-2*(xx+zz), 2*(yz+wx)
	r02, r12, r22 := 2*(xz+wy), 2*(yz-wx), 1-2*(xx+yy)

	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	if sx == 1 && sy == 1 && sz == 1 {
		dst[0], dst[1], dst[2], dst[3] = r00, r10, r20, 0
		dst[4], dst[5], dst[6], dst[7] = r01, r11, r21, 0
		dst[8], dst[9], dst[10], dst[11] = r02, r12, r22, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	dst[0], dst[1], dst[2], dst[3] = r00*sx, r10*sx, r20*sx, 0
	dst[4], dst[5], dst[6], dst[7] = r01*sy, r11*sy, r21*sy, 0
	dst[8], dst[9], dst[10], dst[11] = r02*sz, r12*sz, r22*sz, 0
	dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
}

// mulAffineTRSInto computes dst = parent * TRS(t) directly without staging an
// intermediate 4x4 matrix, using fast paths for identity rotation (9 muls for
// translation-only children, 18 muls for scaled) and already-unit quaternions.
// dst must not alias parent.
func mulAffineTRSInto(dst, parent *math3d.Mat4, t *math3d.Transform) {
	a0, a1, a2 := parent[0], parent[1], parent[2]
	a4, a5, a6 := parent[4], parent[5], parent[6]
	a8, a9, a10 := parent[8], parent[9], parent[10]
	px, py, pz := t.Pos.X, t.Pos.Y, t.Pos.Z

	q := t.Rot
	x, y, z, w := q.X, q.Y, q.Z, q.W
	if x == 0 && y == 0 && z == 0 && (w == 1 || w == -1 || w == 0) {
		sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
		if sx == 1 && sy == 1 && sz == 1 {
			dst[0], dst[1], dst[2], dst[3] = a0, a1, a2, 0
			dst[4], dst[5], dst[6], dst[7] = a4, a5, a6, 0
			dst[8], dst[9], dst[10], dst[11] = a8, a9, a10, 0
		} else {
			dst[0], dst[1], dst[2], dst[3] = a0*sx, a1*sx, a2*sx, 0
			dst[4], dst[5], dst[6], dst[7] = a4*sy, a5*sy, a6*sy, 0
			dst[8], dst[9], dst[10], dst[11] = a8*sz, a9*sz, a10*sz, 0
		}
		dst[12] = a0*px + a4*py + a8*pz + parent[12]
		dst[13] = a1*px + a5*py + a9*pz + parent[13]
		dst[14] = a2*px + a6*py + a10*pz + parent[14]
		dst[15] = 1
		return
	}

	lenSq := x*x + y*y + z*z + w*w
	if lenSq == 0 {
		sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
		dst[0], dst[1], dst[2], dst[3] = a0*sx, a1*sx, a2*sx, 0
		dst[4], dst[5], dst[6], dst[7] = a4*sy, a5*sy, a6*sy, 0
		dst[8], dst[9], dst[10], dst[11] = a8*sz, a9*sz, a10*sz, 0
		dst[12] = a0*px + a4*py + a8*pz + parent[12]
		dst[13] = a1*px + a5*py + a9*pz + parent[13]
		dst[14] = a2*px + a6*py + a10*pz + parent[14]
		dst[15] = 1
		return
	}
	diff := lenSq - 1
	if diff < -1e-5 || diff > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(lenSq)))
		x *= inv
		y *= inv
		z *= inv
		w *= inv
	}
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z

	b0, b1, b2 := 1-2*(yy+zz), 2*(xy+wz), 2*(xz-wy)
	b4, b5, b6 := 2*(xy-wz), 1-2*(xx+zz), 2*(yz+wx)
	b8, b9, b10 := 2*(xz+wy), 2*(yz-wx), 1-2*(xx+yy)

	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	if sx != 1 || sy != 1 || sz != 1 {
		b0 *= sx
		b1 *= sx
		b2 *= sx
		b4 *= sy
		b5 *= sy
		b6 *= sy
		b8 *= sz
		b9 *= sz
		b10 *= sz
	}

	dst[0] = a0*b0 + a4*b1 + a8*b2
	dst[1] = a1*b0 + a5*b1 + a9*b2
	dst[2] = a2*b0 + a6*b1 + a10*b2
	dst[3] = 0

	dst[4] = a0*b4 + a4*b5 + a8*b6
	dst[5] = a1*b4 + a5*b5 + a9*b6
	dst[6] = a2*b4 + a6*b5 + a10*b6
	dst[7] = 0

	dst[8] = a0*b8 + a4*b9 + a8*b10
	dst[9] = a1*b8 + a5*b9 + a9*b10
	dst[10] = a2*b8 + a6*b9 + a10*b10
	dst[11] = 0

	dst[12] = a0*px + a4*py + a8*pz + parent[12]
	dst[13] = a1*px + a5*py + a9*pz + parent[13]
	dst[14] = a2*px + a6*py + a10*pz + parent[14]
	dst[15] = 1
}

func (n *Node) ensureWorld() {
	p := n.parent
	if p == nil {
		if !n.dirty && n.initialized && n.Local == n.cachedLocal {
			return
		}
		if !n.dirty && n.initialized {
			n.MarkDirty()
		}
		n.ensureWorldChecked()
		return
	}
	if p.parent == nil &&
		!n.dirty && n.initialized && n.Local == n.cachedLocal &&
		!p.dirty && p.initialized && p.Local == p.cachedLocal {
		return
	}
	n.syncDirtyAncestors()
	if !n.dirty && n.initialized {
		return
	}
	n.ensureWorldChecked()
}

func (n *Node) ensureWorldChecked() {
	if !n.dirty && n.initialized {
		return
	}
	if n.parent != nil {
		n.parent.ensureWorldChecked()
		mulAffineTRSInto(&n.worldMat, &n.parent.worldMat, &n.Local)
	} else {
		localToMat4FastInto(&n.worldMat, &n.Local)
	}
	n.cachedLocal = n.Local
	n.initialized = true
	n.dirty = false
	n.subtreeDirty = false
	n.worldTransformDirty = true
	n.boundsDirty = true
	n.dirtyUpdates++
}

func (n *Node) ensureWorldTransform() {
	if !n.worldTransformDirty {
		return
	}
	if n.parent != nil {
		n.parent.ensureWorldTransform()
		n.worldTransform = n.parent.worldTransform.Mul(n.Local)
	} else {
		n.worldTransform = n.Local
	}
	n.worldTransformDirty = false
}

// WorldTransform returns n's composed world-space TRS transform, recomputing
// lazily if n or any ancestor is dirty.
func (n *Node) WorldTransform() math3d.Transform {
	if n == nil {
		return math3d.TransformIdentity()
	}
	n.ensureWorld()
	n.ensureWorldTransform()
	return n.worldTransform
}

// WorldMatrix returns n's composed world-space 4x4 transformation matrix,
// recomputing lazily if n or any ancestor is dirty.
func (n *Node) WorldMatrix() math3d.Mat4 {
	if n == nil {
		return math3d.Mat4Identity()
	}
	n.ensureWorld()
	return n.worldMat
}

// WorldBounds returns the tight world-space AABB enclosing both n's LocalBounds
// and its Collider's bounds (using [WorldBoundsCollider.WorldBounds] when
// implemented, otherwise transforming LocalBounds), recomputing lazily when
// dirty. A collider that extends past the visual mesh must stay queryable by
// BVH and raycasts. Returns AABBEmpty if n has no bounds.
func (n *Node) WorldBounds() math3d.AABB {
	if n == nil {
		return math3d.AABBEmpty()
	}
	n.ensureWorld()
	bounds := n.LocalBounds
	if wc, ok := n.Collider.(WorldBoundsCollider); ok {
		world := wc.WorldBounds(n.worldMat)
		if !bounds.Empty() {
			world = world.Union(bounds.Transform(n.worldMat))
		}
		if world.Empty() {
			return math3d.AABBEmpty()
		}
		n.worldBounds = world
		n.cachedLocalBounds = bounds
		n.boundsDirty = false
		return n.worldBounds
	}
	if n.Collider != nil {
		if b := n.Collider.LocalBounds(); !b.Empty() {
			bounds = bounds.Union(b)
		}
	}
	if bounds.Empty() {
		return math3d.AABBEmpty()
	}
	if !n.boundsDirty && bounds == n.cachedLocalBounds {
		return n.worldBounds
	}
	n.worldBounds = bounds.Transform(n.worldMat)
	n.cachedLocalBounds = bounds
	n.hadCollider = n.Collider != nil
	n.boundsDirty = false
	return n.worldBounds
}

// HierarchyBounds returns the union of WorldBounds for n and all visible,
// enabled descendants in its subtree.
func (n *Node) HierarchyBounds() math3d.AABB {
	if n == nil || !n.Visible || !n.Enabled {
		return math3d.AABBEmpty()
	}
	bounds := n.WorldBounds()
	for _, c := range n.children {
		if c.Visible && c.Enabled {
			bounds = bounds.Union(c.HierarchyBounds())
		}
	}
	return bounds
}

// HasTag reports whether n carries tag.
func (n *Node) HasTag(tag string) bool {
	return n != nil && slices.Contains(n.Tags, tag)
}

// AddTag appends tag to n.Tags if not already present.
func (n *Node) AddTag(tag string) {
	if n == nil || n.HasTag(tag) {
		return
	}
	n.Tags = append(n.Tags, tag)
}

// RemoveTag removes tag from n.Tags if present.
func (n *Node) RemoveTag(tag string) {
	if n == nil {
		return
	}
	if idx := slices.Index(n.Tags, tag); idx >= 0 {
		n.Tags = slices.Delete(n.Tags, idx, idx+1)
	}
}

// FindByTag returns all nodes in n's subtree carrying tag in pre-order.
func (n *Node) FindByTag(tag string) []*Node {
	var out []*Node
	n.Walk(func(cur *Node) bool {
		if cur.HasTag(tag) {
			out = append(out, cur)
		}
		return true
	})
	return out
}

// DefineSocket creates or updates a named socket attachment point on n with the
// given local transform relative to n and returns the socket node.
//
// Children attached via Attach(name, child) become children of this socket node
// and follow n's transforms automatically.
func (n *Node) DefineSocket(name string, local math3d.Transform) *Node {
	if n == nil {
		return nil
	}
	if n.sockets == nil {
		n.sockets = make(map[string]*Node)
	}
	if sock, ok := n.sockets[name]; ok {
		sock.SetLocal(local)
		return sock
	}
	sock := NewNode(name)
	sock.Local = local
	_ = n.AddChild(sock)
	n.sockets[name] = sock
	return sock
}

// SocketNames returns the sorted names of sockets defined directly on n.
func (n *Node) SocketNames() []string {
	if n == nil || len(n.sockets) == 0 {
		return nil
	}
	names := make([]string, 0, len(n.sockets))
	for name := range n.sockets {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Socket returns the node for a named socket on n, checking sockets defined on
// n first and then searching n's descendants by name (for example, skeleton
// bone nodes). Returns nil if no matching socket exists.
func (n *Node) Socket(name string) *Node {
	if n == nil || name == "" {
		return nil
	}
	if sock, ok := n.sockets[name]; ok {
		return sock
	}
	for _, c := range n.children {
		if found := c.FindByName(name); found != nil {
			return found
		}
	}
	return nil
}

// Attach mounts child onto the named socket point of n.
//
// If socket is empty, child is added directly to n. Otherwise, Attach resolves
// an existing defined socket or descendant node with that name, or creates a
// new identity socket node under n if none exists yet. Cycle checks run before
// creating any implicit socket so failed calls leave n unmodified.
func (n *Node) Attach(socket string, child *Node) error {
	if n == nil || child == nil {
		return ErrNilNode
	}
	if child == n || n.IsDescendantOf(child) {
		return ErrCycle
	}
	if socket == "" {
		return n.AddChild(child)
	}
	sock := n.Socket(socket)
	if sock != nil {
		return sock.AddChild(child)
	}
	sock = n.DefineSocket(socket, math3d.TransformIdentity())
	return sock.AddChild(child)
}

// Attached returns a shallow copy of the nodes currently attached to the named
// socket on n, or nil if the socket does not exist.
func (n *Node) Attached(socket string) []*Node {
	sock := n.Socket(socket)
	if sock == nil {
		return nil
	}
	return sock.Children()
}

// Canonical Node attachment keys for scene-built audio components.
const (
	// AttachmentSoundEmitter is the Node attachment key under which scene builders store a 3D sound emitter.
	AttachmentSoundEmitter = "sound_emitter"
	// AttachmentSoundZone is the Node attachment key under which scene builders store a 3D sound zone.
	AttachmentSoundZone = "sound_zone"
	// AttachmentSoundPortal is the Node attachment key under which scene builders store a 3D acoustic portal.
	AttachmentSoundPortal = "sound_portal"
)

// SetAttachment stores an arbitrary named attachment value (such as a mesh,
// light, audio emitter, or gameplay component) on n.
func (n *Node) SetAttachment(key string, value any) {
	if n == nil {
		return
	}
	if n.Attachments == nil {
		n.Attachments = make(map[string]any)
	}
	n.Attachments[key] = value
}

// Attachment retrieves the named attachment value from n.
func (n *Node) Attachment(key string) (any, bool) {
	if n == nil || n.Attachments == nil {
		return nil, false
	}
	v, ok := n.Attachments[key]
	return v, ok
}

// RemoveAttachment deletes the named attachment key from n.
func (n *Node) RemoveAttachment(key string) {
	if n == nil || n.Attachments == nil {
		return
	}
	delete(n.Attachments, key)
}

// AttachmentAs retrieves the named attachment from n and asserts it to type T.
func AttachmentAs[T any](n *Node, key string) (T, bool) {
	var zero T
	v, ok := n.Attachment(key)
	if !ok {
		return zero, false
	}
	typed, ok := v.(T)
	if !ok {
		return zero, false
	}
	return typed, true
}
