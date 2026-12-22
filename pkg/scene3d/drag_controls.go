package scene3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// DragPlaneMode selects the world-space plane on which [DragControls] moves
// the dragged node.
type DragPlaneMode uint8

const (
	// DragPlaneCamera drags on the camera-facing plane passing through the initial hit point (default).
	DragPlaneCamera DragPlaneMode = iota
	// DragPlaneCustom drags on [DragControls.CustomPlane].
	DragPlaneCustom
)

// DragControls provides stateful ray-plane dragging for [*Node] objects on
// either a camera-facing plane through the hit point or a user-specified
// [math3d.Plane], with optional snapping, parent-hierarchy-aware world-to-local
// positioning, and clean rollback on [DragControls.Cancel].
type DragControls struct {
	// Scene is used to pick draggable nodes on PointerDown when Objects is empty.
	Scene *Scene
	// Objects optionally restricts picking on PointerDown to this explicit node slice.
	Objects []*Node
	// LayerMask filters pickable nodes (0 defaults to LayerAll).
	LayerMask uint32
	// PlaneMode selects camera-facing (default) or CustomPlane dragging.
	PlaneMode DragPlaneMode
	// CustomPlane defines the drag plane when PlaneMode == DragPlaneCustom.
	CustomPlane math3d.Plane
	// Snap snaps in-plane drag displacement to multiples of Snap (<= 0 disables).
	Snap float32

	OnDragStart func(node *Node)
	OnDrag      func(node *Node, worldPos math3d.Vec3)
	OnDragEnd   func(node *Node)
	OnCancel    func(node *Node)

	dragging      bool
	activeNode    *Node
	dragPlane     math3d.Plane
	planeU        math3d.Vec3
	planeV        math3d.Vec3
	startPlanePt  math3d.Vec3
	grabOffset    math3d.Vec3
	startLocal    math3d.Transform
	startWorldPos math3d.Vec3
	parentInv     math3d.Mat4
	hasParent     bool
}

// NewDragControls creates a [DragControls] targeting scene and optional
// explicit draggable objects.
func NewDragControls(scene *Scene, objects ...*Node) *DragControls {
	return &DragControls{
		Scene:     scene,
		Objects:   objects,
		LayerMask: LayerAll,
		PlaneMode: DragPlaneCamera,
	}
}

// Dragging reports whether a node drag is currently active.
func (c *DragControls) Dragging() bool {
	return c != nil && c.dragging
}

// ActiveNode returns the node currently being dragged, or nil when idle.
func (c *DragControls) ActiveNode() *Node {
	if c == nil || !c.dragging {
		return nil
	}
	return c.activeNode
}

// PointerDown casts a screen ray through cam to pick a node from Objects (or
// Scene when Objects is empty) and begins dragging it on the configured plane.
// Returns the grabbed node and true on success.
func (c *DragControls) PointerDown(cam *Camera, screenX, screenY, viewW, viewH float32) (*Node, bool) {
	if c == nil || cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return nil, false
	}
	if c.dragging {
		c.Cancel()
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	if ray.Dir.LenSq() == 0 || !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
		return nil, false
	}
	mask := c.LayerMask
	if mask == 0 {
		mask = LayerAll
	}
	hit, ok := c.pickNode(ray, mask)
	if !ok || hit.Node == nil {
		return nil, false
	}
	if !c.startDrag(hit.Node, hit.Point, ray, cam) {
		return nil, false
	}
	return hit.Node, true
}

// BeginDrag starts dragging an already-selected node directly from screen
// position (screenX, screenY) without requiring node bounds or a scene raycast.
func (c *DragControls) BeginDrag(node *Node, cam *Camera, screenX, screenY, viewW, viewH float32) bool {
	if c == nil || node == nil || cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return false
	}
	if c.dragging {
		c.Cancel()
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	if ray.Dir.LenSq() == 0 || !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
		return false
	}
	wm := node.WorldMatrix()
	worldPos := math3d.Vec3{X: wm[12], Y: wm[13], Z: wm[14]}
	return c.startDrag(node, worldPos, ray, cam)
}

func (c *DragControls) pickNode(ray math3d.Ray, mask uint32) (RayHit, bool) {
	if len(c.Objects) > 0 {
		var best RayHit
		found := false
		for _, n := range c.Objects {
			if n == nil || !n.EffectiveVisible() || !n.EffectiveEnabled() || n.Layer&mask == 0 {
				continue
			}
			hit, ok := intersectNode(n, ray)
			if !ok {
				continue
			}
			if !found || hit.T < best.T {
				best = hit
				found = true
			}
		}
		return best, found
	}
	if c.Scene != nil {
		return c.Scene.RaycastFirst(ray, mask)
	}
	return RayHit{}, false
}

func (c *DragControls) startDrag(node *Node, hitPoint math3d.Vec3, ray math3d.Ray, cam *Camera) bool {
	var plane math3d.Plane
	var planeStart math3d.Vec3

	if c.PlaneMode == DragPlaneCustom {
		if !c.CustomPlane.Normal.IsFinite() || !finite32(c.CustomPlane.D) || c.CustomPlane.Normal.LenSq() <= 1e-12 {
			return false
		}
		plane = c.CustomPlane.Normalized()
		if math.Abs(float64(ray.Dir.Dot(plane.Normal))) < tcMinPlaneCos {
			return false
		}
		t, hit := ray.IntersectPlane(plane)
		if !hit || !finite32(t) {
			return false
		}
		planeStart = ray.At(t)
	} else {
		normal := cam.Forward().Neg()
		if normal.LenSq() <= 1e-12 {
			normal = ray.Dir.Neg().Norm()
		} else {
			normal = normal.Norm()
		}
		plane = math3d.PlaneFromPointNormal(hitPoint, normal)
		if math.Abs(float64(ray.Dir.Dot(plane.Normal))) < tcMinPlaneCos {
			return false
		}
		t, hit := ray.IntersectPlane(plane)
		if !hit || !finite32(t) {
			return false
		}
		planeStart = ray.At(t)
	}

	wm := node.WorldMatrix()
	worldPos := math3d.Vec3{X: wm[12], Y: wm[13], Z: wm[14]}
	hasParent := false
	var parentInv math3d.Mat4
	if p := node.Parent(); p != nil {
		inv, ok := p.WorldMatrix().Inverse()
		if !ok {
			return false
		}
		parentInv = inv
		hasParent = true
	}

	u, v := planeBasis(plane.Normal)
	c.dragging = true
	c.activeNode = node
	c.dragPlane = plane
	c.planeU = u
	c.planeV = v
	c.startPlanePt = planeStart
	c.grabOffset = worldPos.Sub(planeStart)
	c.startLocal = node.Local
	c.startWorldPos = worldPos
	c.parentInv = parentInv
	c.hasParent = hasParent

	if c.OnDragStart != nil {
		c.OnDragStart(node)
	}
	return true
}

// PointerMove projects the current pointer ray onto the active drag plane and
// updates the dragged node's position. Returns true while dragging.
func (c *DragControls) PointerMove(cam *Camera, screenX, screenY, viewW, viewH float32) bool {
	if c == nil || !c.dragging || c.activeNode == nil || cam == nil ||
		!validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return false
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	if ray.Dir.LenSq() == 0 || !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
		return true
	}
	if math.Abs(float64(ray.Dir.Dot(c.dragPlane.Normal))) < tcMinPlaneCos {
		return true
	}
	t, hit := ray.IntersectPlane(c.dragPlane)
	if !hit || !finite32(t) {
		return true
	}
	planePt := ray.At(t)
	delta := planePt.Sub(c.startPlanePt)
	if isFinitePos32(c.Snap) {
		du := snapStep(delta.Dot(c.planeU), c.Snap)
		dv := snapStep(delta.Dot(c.planeV), c.Snap)
		delta = c.planeU.Scale(du).Add(c.planeV.Scale(dv))
	}
	worldPos := c.startWorldPos.Add(delta)
	if !worldPos.IsFinite() {
		return true
	}
	localPos := worldPos
	if c.hasParent {
		localPos = c.parentInv.TransformPoint(worldPos)
	}
	if localPos.IsFinite() {
		c.activeNode.SetPosition(localPos)
		if c.OnDrag != nil {
			c.OnDrag(c.activeNode, worldPos)
		}
	}
	return true
}

// PointerUp commits the dragged node's current position and ends the drag.
// Returns true if a drag was active.
func (c *DragControls) PointerUp() bool {
	if c == nil || !c.dragging {
		return false
	}
	node := c.activeNode
	c.dragging = false
	c.activeNode = nil
	if c.OnDragEnd != nil && node != nil {
		c.OnDragEnd(node)
	}
	return true
}

// Cancel aborts the active drag and restores the dragged node's exact local
// transform from before the drag started. Returns true if a drag was cancelled.
func (c *DragControls) Cancel() bool {
	if c == nil || !c.dragging {
		return false
	}
	node := c.activeNode
	if node != nil {
		node.SetLocal(c.startLocal)
	}
	c.dragging = false
	c.activeNode = nil
	if c.OnCancel != nil && node != nil {
		c.OnCancel(node)
	}
	return true
}

// planeBasis returns an orthonormal basis (u, v) spanning the plane with unit
// normal n, preferring world axes when n is axis-aligned so snapping aligns
// with world X/Y/Z.
func planeBasis(n math3d.Vec3) (u, v math3d.Vec3) {
	if math.Abs(float64(n.Y)) > 0.999 {
		return math3d.Vec3UnitX(), math3d.Vec3UnitZ()
	}
	if math.Abs(float64(n.Z)) > 0.999 {
		return math3d.Vec3UnitX(), math3d.Vec3UnitY()
	}
	if math.Abs(float64(n.X)) > 0.999 {
		return math3d.Vec3UnitY(), math3d.Vec3UnitZ()
	}
	ref := math3d.Vec3Up()
	if math.Abs(float64(n.Dot(ref))) > 0.95 {
		ref = math3d.Vec3UnitX()
	}
	u = ref.Cross(n).Norm()
	v = n.Cross(u).Norm()
	return u, v
}
