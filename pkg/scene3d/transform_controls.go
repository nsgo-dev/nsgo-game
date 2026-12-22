package scene3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TransformMode selects the manipulation tool used by [TransformControls].
type TransformMode uint8

const (
	TransformTranslate TransformMode = iota
	TransformRotate
	TransformScale
)

// TransformSpace selects whether [TransformControls] aligns handles to world
// axes or to the attached node's local orientation.
type TransformSpace uint8

const (
	TransformSpaceWorld TransformSpace = iota
	TransformSpaceLocal
)

// TransformAxis identifies a picked or active handle in [TransformControls].
type TransformAxis uint8

const (
	TransformAxisNone TransformAxis = iota
	TransformAxisX
	TransformAxisY
	TransformAxisZ
	TransformAxisXY
	TransformAxisXZ
	TransformAxisYZ
	TransformAxisAll
	TransformAxisScreen
)

const (
	tcPlanarMin          = 0.05
	tcPlanarMax          = 0.32
	tcScreenRotateRadius = 1.2
	tcDefaultSize        = 0.15
	tcDefaultPickThresh  = 0.12
	tcDefaultMinScale    = 1e-4
	tcMinPlaneCos        = 0.02
)

// TransformControls is a stateful, headless 3D transform gizmo controller that
// attaches to a [*Node], picks translate/rotate/scale handles (including planar
// translate/scale handles and the view-aligned outer rotate ring), updates the
// node's local transform across arbitrary parent hierarchies in World or Local
// space with optional snapping, and rolls back cleanly on [TransformControls.Cancel].
type TransformControls struct {
	Node          *Node
	Mode          TransformMode
	Space         TransformSpace
	Size          float32 // Desired viewport-height fraction for camera-distance auto-scaling (default 0.15)
	FixedScale    float32 // When > 0, uses this fixed world-space handle radius instead of camera-distance scaling
	PickThreshold float32 // Ray pick tolerance as a fraction of gizmo scale (default 0.12)
	TranslateSnap float32 // Translation snap step (<= 0 disables)
	RotateSnap    float32 // Rotation snap step in radians (<= 0 disables)
	ScaleSnap     float32 // Scale snap step (<= 0 disables)
	MinScale      float32 // Minimum scale magnitude when shrinking (default 1e-4; < 0 disables)

	dragging         bool
	startMode        TransformMode
	activeAxis       TransformAxis
	hoverAxis        TransformAxis
	startRay         math3d.Ray
	prevRotateRay    math3d.Ray
	accumRotateAngle float32
	startOrigin      math3d.Vec3
	startOrient      math3d.Quat
	startViewDir     math3d.Vec3
	startLocal       math3d.Transform
	startWorldPos    math3d.Vec3
	startWorldRot    math3d.Quat
}

// NewTransformControls returns a [TransformControls] initialized with default
// translate mode, world space, size fraction 0.15, and pick threshold 0.12.
func NewTransformControls() *TransformControls {
	return &TransformControls{
		Mode:          TransformTranslate,
		Space:         TransformSpaceWorld,
		Size:          tcDefaultSize,
		PickThreshold: tcDefaultPickThresh,
		MinScale:      tcDefaultMinScale,
	}
}

// Attach binds c to node, cancelling any in-progress drag first.
func (c *TransformControls) Attach(node *Node) {
	if c == nil {
		return
	}
	if c.dragging {
		c.Cancel()
	}
	c.Node = node
	c.hoverAxis = TransformAxisNone
}

// Detach unbinds c from its current node, cancelling any in-progress drag first.
func (c *TransformControls) Detach() {
	c.Attach(nil)
}

// Dragging reports whether a handle drag is currently active.
func (c *TransformControls) Dragging() bool {
	return c != nil && c.dragging
}

// ActiveAxis returns the handle currently being dragged, or [TransformAxisNone].
func (c *TransformControls) ActiveAxis() TransformAxis {
	if c == nil {
		return TransformAxisNone
	}
	return c.activeAxis
}

// HoverAxis returns the handle most recently hovered while idle, or [TransformAxisNone].
func (c *TransformControls) HoverAxis() TransformAxis {
	if c == nil {
		return TransformAxisNone
	}
	return c.hoverAxis
}

// Origin returns the world-space origin of the gizmo (the attached node's world
// position, or zero when detached).
func (c *TransformControls) Origin() math3d.Vec3 {
	if c == nil || c.Node == nil {
		return math3d.Vec3Zero()
	}
	wm := c.Node.WorldMatrix()
	return math3d.Vec3{X: wm[12], Y: wm[13], Z: wm[14]}
}

// Orientation returns the gizmo's current world-space orientation quaternion:
// [math3d.QuatIdentity] in [TransformSpaceWorld], or the attached node's
// orthonormalized world rotation in [TransformSpaceLocal].
func (c *TransformControls) Orientation() math3d.Quat {
	if c == nil || c.Node == nil || c.Space != TransformSpaceLocal {
		return math3d.QuatIdentity()
	}
	return nodeWorldRotation(c.Node)
}

// GizmoScale returns the world-space handle radius for the attached node as
// viewed by cam. When FixedScale > 0, FixedScale is returned directly.
func (c *TransformControls) GizmoScale(cam *Camera) float32 {
	if c == nil {
		return 1
	}
	if isFinitePos32(c.FixedScale) {
		return c.FixedScale
	}
	frac := c.Size
	if !isFinitePos32(frac) {
		frac = tcDefaultSize
	}
	return cameraScaleForPoint(cam, c.Origin(), frac)
}

func (c *TransformControls) pickThreshold() float32 {
	if isFinitePos32(c.PickThreshold) {
		return c.PickThreshold
	}
	return tcDefaultPickThresh
}

// Pick tests the screen ray at (screenX, screenY) in a (viewW, viewH) viewport
// against the current gizmo handles and returns the hit [TransformAxis] (or
// [TransformAxisNone]). When idle, HoverAxis is updated to the result.
func (c *TransformControls) Pick(cam *Camera, screenX, screenY, viewW, viewH float32) TransformAxis {
	if c == nil || c.Node == nil || cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return TransformAxisNone
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	axis := c.pickRay(ray, cam)
	if !c.dragging {
		c.hoverAxis = axis
	}
	return axis
}

func (c *TransformControls) pickRay(ray math3d.Ray, cam *Camera) TransformAxis {
	if ray.Dir.LenSq() == 0 || !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
		return TransformAxisNone
	}
	origin := c.Origin()
	orient := c.Orientation()
	scale := c.GizmoScale(cam)
	tol := c.pickThreshold() * scale
	nRay := math3d.Ray{Origin: ray.Origin, Dir: ray.Dir.Norm()}

	invQ := orient.Conj()
	localRay := math3d.Ray{
		Origin: invQ.RotateVec3(nRay.Origin.Sub(origin)),
		Dir:    invQ.RotateVec3(nRay.Dir),
	}

	switch c.Mode {
	case TransformRotate:
		return pickRotateHandles(nRay, localRay, origin, cam.Forward().Neg(), scale, tol)
	case TransformScale:
		return pickScaleHandles(localRay, scale, tol)
	default:
		return pickTranslateHandles(localRay, scale, tol)
	}
}

// PointerDown picks a handle under (screenX, screenY) and, if hit, snapshots
// the attached node and parent transforms and starts an interactive drag.
// Returns true if a handle was grabbed.
func (c *TransformControls) PointerDown(cam *Camera, screenX, screenY, viewW, viewH float32) bool {
	if c == nil || c.Node == nil || cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return false
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	axis := c.pickRay(ray, cam)
	if axis == TransformAxisNone {
		c.hoverAxis = TransformAxisNone
		return false
	}
	return c.beginDrag(axis, ray, cam)
}

func (c *TransformControls) beginDrag(axis TransformAxis, ray math3d.Ray, cam *Camera) bool {
	if c == nil || c.Node == nil || axis == TransformAxisNone || ray.Dir.LenSq() == 0 {
		return false
	}
	wm := c.Node.WorldMatrix()
	worldPos := math3d.Vec3{X: wm[12], Y: wm[13], Z: wm[14]}
	worldRot := nodeWorldRotation(c.Node)

	if p := c.Node.Parent(); p != nil {
		if _, ok := p.WorldMatrix().Inverse(); !ok {
			return false
		}
	}

	viewDir := math3d.Vec3UnitZ()
	if cam != nil {
		viewDir = cam.Forward().Neg()
		if viewDir.LenSq() <= 1e-12 {
			viewDir = math3d.Vec3UnitZ()
		} else {
			viewDir = viewDir.Norm()
		}
	}

	nRay := math3d.Ray{Origin: ray.Origin, Dir: ray.Dir.Norm()}
	c.dragging = true
	c.startMode = c.Mode
	c.activeAxis = axis
	c.hoverAxis = axis
	c.startRay = nRay
	c.prevRotateRay = nRay
	c.accumRotateAngle = 0
	c.startOrigin = worldPos
	c.startOrient = c.Orientation()
	c.startViewDir = viewDir
	c.startLocal = c.Node.Local
	c.startWorldPos = worldPos
	c.startWorldRot = worldRot
	return true
}

// PointerMove updates the attached node's transform while dragging, or updates
// HoverAxis when idle. Returns true while a drag is active.
func (c *TransformControls) PointerMove(cam *Camera, screenX, screenY, viewW, viewH float32) bool {
	if c == nil || c.Node == nil || cam == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(screenX) || !finite32(screenY) {
		return false
	}
	if !c.dragging {
		c.Pick(cam, screenX, screenY, viewW, viewH)
		return false
	}
	ray := cam.ScreenRay(screenX, screenY, viewW, viewH)
	if ray.Dir.LenSq() == 0 || !ray.Origin.IsFinite() || !ray.Dir.IsFinite() {
		return true
	}
	curRay := math3d.Ray{Origin: ray.Origin, Dir: ray.Dir.Norm()}

	switch c.startMode {
	case TransformTranslate:
		c.applyTranslate(curRay)
	case TransformRotate:
		c.applyRotate(curRay)
	case TransformScale:
		c.applyScale(curRay)
	}
	return true
}

// PointerUp commits the current transform and ends the active drag. Returns
// true if a drag was active.
func (c *TransformControls) PointerUp() bool {
	if c == nil || !c.dragging {
		return false
	}
	c.dragging = false
	c.activeAxis = TransformAxisNone
	return true
}

// Cancel aborts the active drag and restores the attached node's exact local
// transform from before [TransformControls.PointerDown]. Returns true if a
// drag was cancelled.
func (c *TransformControls) Cancel() bool {
	if c == nil || !c.dragging {
		return false
	}
	if c.Node != nil {
		c.Node.SetLocal(c.startLocal)
	}
	c.dragging = false
	c.activeAxis = TransformAxisNone
	return true
}

func (c *TransformControls) applyTranslate(curRay math3d.Ray) {
	deltaWorld := dragTranslateOriented(c.startOrigin, c.startOrient, c.activeAxis, c.startRay, curRay, c.TranslateSnap)
	if !deltaWorld.IsFinite() {
		return
	}
	newWorldPos := c.startWorldPos.Add(deltaWorld)
	newLocalPos := newWorldPos
	if p := c.Node.Parent(); p != nil {
		parentInv, ok := p.WorldMatrix().Inverse()
		if !ok {
			return
		}
		newLocalPos = parentInv.TransformPoint(newWorldPos)
	}
	if newLocalPos.IsFinite() {
		c.Node.SetPosition(newLocalPos)
	}
}

func (c *TransformControls) applyRotate(curRay math3d.Ray) {
	axisWorld := rotateAxisWorld(c.startOrient, c.startViewDir, c.activeAxis)
	if axisWorld.LenSq() <= 1e-12 {
		return
	}
	stepAngle, ok := dragRotateAngle(c.startOrigin, axisWorld, c.prevRotateRay, curRay)
	if !ok || !finite32(stepAngle) {
		return
	}
	c.prevRotateRay = curRay
	c.accumRotateAngle += stepAngle
	angle := snapStep(c.accumRotateAngle, c.RotateSnap)
	if !finite32(angle) {
		return
	}

	var newLocalRot math3d.Quat
	if p := c.Node.Parent(); p != nil {
		localAxis, ok := worldAxisToParentLocalPseudovector(p, axisWorld)
		if !ok {
			return
		}
		deltaLocalQ := math3d.QuatFromAxisAngle(localAxis, angle)
		newLocalRot = deltaLocalQ.Mul(sanitizeQuat(c.startLocal.Rot)).Norm()
	} else {
		deltaWorldQ := math3d.QuatFromAxisAngle(axisWorld, angle)
		newLocalRot = deltaWorldQ.Mul(sanitizeQuat(c.startLocal.Rot)).Norm()
	}
	if quatIsFinite(newLocalRot) {
		c.Node.SetRotation(newLocalRot)
	}
}

// worldAxisToParentLocalPseudovector maps a world-space rotation axis into
// parent-local coordinates as an axial vector (pseudovector). For positive-det
// parents this equals parentRot^-1 * axisWorld (exact regardless of non-uniform
// scale); for mirrored parents (det < 0) it transforms through the normalized
// parent basis inverse scaled by -1 so drags preserve visual handedness.
func worldAxisToParentLocalPseudovector(parent *Node, axisWorld math3d.Vec3) (math3d.Vec3, bool) {
	pw := parent.WorldMatrix()
	m3 := pw.Mat3()
	det := m3.Det()
	if !finite32(det) || math.Abs(float64(det)) <= 1e-12 {
		return math3d.Vec3Zero(), false
	}
	if det > 0 {
		parentRot := nodeWorldRotation(parent)
		return parentRot.Conj().RotateVec3(axisWorld).Norm(), true
	}
	c0, c1, c2 := m3.Col(0), m3.Col(1), m3.Col(2)
	l0, l1, l2 := c0.Len(), c1.Len(), c2.Len()
	if l0 <= 1e-6 || l1 <= 1e-6 || l2 <= 1e-6 {
		return math3d.Vec3Zero(), false
	}
	unitM := math3d.Mat3FromCols(c0.Scale(1/l0), c1.Scale(1/l1), c2.Scale(1/l2))
	invM, ok := unitM.Inverse()
	if !ok {
		return math3d.Vec3Zero(), false
	}
	// Pseudovector rule: a_local = sgn(det(M)) * M_unit^-1 * a_world.
	mapped := invM.MulVec3(axisWorld).Scale(-1)
	if !mapped.IsFinite() || mapped.LenSq() <= 1e-12 {
		return math3d.Vec3Zero(), false
	}
	return mapped.Norm(), true
}

func (c *TransformControls) applyScale(curRay math3d.Ray) {
	var localDelta math3d.Vec3
	switch c.activeAxis {
	case TransformAxisX, TransformAxisY, TransformAxisZ:
		u := c.startOrient.RotateVec3(tcAxisUnit(c.activeAxis))
		s0, ok0 := closestParamOnLine(c.startOrigin, u, c.startRay)
		s1, ok1 := closestParamOnLine(c.startOrigin, u, curRay)
		if !ok0 || !ok1 {
			return
		}
		ds := snapStep(s1-s0, c.ScaleSnap)
		localDelta = c.distributeScaleAxis(u, ds)

	case TransformAxisXY, TransformAxisXZ, TransformAxisYZ:
		u0, v0, n0 := tcPlaneAxes(c.activeAxis)
		u := c.startOrient.RotateVec3(u0)
		v := c.startOrient.RotateVec3(v0)
		n := c.startOrient.RotateVec3(n0)
		if math.Abs(float64(c.startRay.Dir.Dot(n))) < tcMinPlaneCos || math.Abs(float64(curRay.Dir.Dot(n))) < tcMinPlaneCos {
			return
		}
		pl := math3d.PlaneFromPointNormal(c.startOrigin, n)
		t0, ok0 := c.startRay.IntersectPlane(pl)
		t1, ok1 := curRay.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return
		}
		diff := curRay.At(t1).Sub(c.startRay.At(t0))
		du := snapStep(diff.Dot(u), c.ScaleSnap)
		dv := snapStep(diff.Dot(v), c.ScaleSnap)
		localDelta = c.distributeScaleAxis(u, du).Add(c.distributeScaleAxis(v, dv))

	case TransformAxisAll:
		normal := c.startRay.Dir.Neg()
		if math.Abs(float64(curRay.Dir.Dot(normal))) < tcMinPlaneCos {
			return
		}
		pl := math3d.PlaneFromPointNormal(c.startOrigin, normal)
		t0, ok0 := c.startRay.IntersectPlane(pl)
		t1, ok1 := curRay.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return
		}
		p0 := c.startRay.At(t0)
		p1 := curRay.At(t1)
		d0 := p0.Dist(c.startOrigin)
		var uniform float32
		if d0 > 1e-4 {
			uniform = p1.Dist(c.startOrigin) - d0
		} else {
			up := math3d.Vec3Up()
			if math.Abs(float64(normal.Dot(up))) > 0.95 {
				up = math3d.Vec3UnitZ()
			}
			right := up.Cross(normal).Norm()
			uniform = p1.Sub(p0).Dot(right)
		}
		uniform = snapStep(uniform, c.ScaleSnap)
		localDelta = math3d.Vec3{X: uniform, Y: uniform, Z: uniform}
	default:
		return
	}

	if !localDelta.IsFinite() {
		return
	}
	next := c.startLocal.Scale.Add(localDelta)
	minS := c.MinScale
	if minS == 0 {
		minS = tcDefaultMinScale
	}
	if minS > 0 {
		if localDelta.X != 0 {
			next.X = clampScaleComponent(c.startLocal.Scale.X, next.X, minS)
		}
		if localDelta.Y != 0 {
			next.Y = clampScaleComponent(c.startLocal.Scale.Y, next.Y, minS)
		}
		if localDelta.Z != 0 {
			next.Z = clampScaleComponent(c.startLocal.Scale.Z, next.Z, minS)
		}
	}
	if next.IsFinite() {
		c.Node.SetScale(next)
	}
}

// distributeScaleAxis maps a signed displacement ds along world unit vector u
// into node-local scale deltas. In local space u aligns with a single local
// axis (producing exact single-axis delta); in world space squared projections
// onto the node's local axes preserve sign and avoid shear.
func (c *TransformControls) distributeScaleAxis(u math3d.Vec3, ds float32) math3d.Vec3 {
	lx := c.startWorldRot.RotateVec3(math3d.Vec3UnitX())
	ly := c.startWorldRot.RotateVec3(math3d.Vec3UnitY())
	lz := c.startWorldRot.RotateVec3(math3d.Vec3UnitZ())
	wx := u.Dot(lx)
	wy := u.Dot(ly)
	wz := u.Dot(lz)
	return math3d.Vec3{
		X: ds * wx * wx,
		Y: ds * wy * wy,
		Z: ds * wz * wz,
	}
}

func clampScaleComponent(start, val, minMag float32) float32 {
	if start >= 0 {
		if val < minMag {
			return minMag
		}
		return val
	}
	if val > -minMag {
		return -minMag
	}
	return val
}

func nodeWorldRotation(n *Node) math3d.Quat {
	if n == nil {
		return math3d.QuatIdentity()
	}
	return sanitizeQuat(n.WorldTransform().Rot)
}

func cameraScaleForPoint(cam *Camera, pos math3d.Vec3, desiredScreenFraction float32) float32 {
	if cam == nil || !pos.IsFinite() {
		return 1
	}
	frac := desiredScreenFraction
	if !isFinitePos32(frac) {
		frac = tcDefaultSize
	}
	e := cam.Projection.effective()
	if e.Kind == ProjectionOrthographic {
		return max(e.OrthoHeight*frac, 1e-3)
	}
	depth := pos.Sub(cam.Pos).Dot(cam.Forward())
	if !finite32(depth) || depth <= 1e-4 {
		depth = pos.Dist(cam.Pos)
	}
	if !finite32(depth) || depth <= 1e-4 {
		depth = 1
	}
	var visH float32
	if e.Asymmetric && e.validAsymmetricTangents() {
		visH = depth * (e.TanTop - e.TanBottom)
	} else {
		visH = 2 * depth * float32(math.Tan(float64(e.FOVY)*0.5))
	}
	s := visH * frac
	if !isFinitePos32(s) {
		return 1
	}
	return max(s, 1e-3)
}

func tcAxisUnit(axis TransformAxis) math3d.Vec3 {
	switch axis {
	case TransformAxisX:
		return math3d.Vec3UnitX()
	case TransformAxisY:
		return math3d.Vec3UnitY()
	case TransformAxisZ:
		return math3d.Vec3UnitZ()
	default:
		return math3d.Vec3Zero()
	}
}

func tcPlaneAxes(axis TransformAxis) (u, v, n math3d.Vec3) {
	switch axis {
	case TransformAxisXY:
		return math3d.Vec3UnitX(), math3d.Vec3UnitY(), math3d.Vec3UnitZ()
	case TransformAxisXZ:
		return math3d.Vec3UnitX(), math3d.Vec3UnitZ(), math3d.Vec3UnitY()
	case TransformAxisYZ:
		return math3d.Vec3UnitY(), math3d.Vec3UnitZ(), math3d.Vec3UnitX()
	default:
		return math3d.Vec3Zero(), math3d.Vec3Zero(), math3d.Vec3Zero()
	}
}

func rotateAxisWorld(orient math3d.Quat, viewDir math3d.Vec3, axis TransformAxis) math3d.Vec3 {
	if axis == TransformAxisScreen {
		if viewDir.LenSq() <= 1e-12 {
			return math3d.Vec3UnitZ()
		}
		return viewDir.Norm()
	}
	u := tcAxisUnit(axis)
	if u.LenSq() == 0 {
		return math3d.Vec3Zero()
	}
	return orient.RotateVec3(u).Norm()
}

func dragTranslateOriented(origin math3d.Vec3, orient math3d.Quat, axis TransformAxis, r0, r1 math3d.Ray, snap float32) math3d.Vec3 {
	switch axis {
	case TransformAxisX, TransformAxisY, TransformAxisZ:
		u := orient.RotateVec3(tcAxisUnit(axis))
		s0, ok0 := closestParamOnLine(origin, u, r0)
		s1, ok1 := closestParamOnLine(origin, u, r1)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		return u.Scale(snapStep(s1-s0, snap))

	case TransformAxisXY, TransformAxisXZ, TransformAxisYZ:
		u0, v0, n0 := tcPlaneAxes(axis)
		u := orient.RotateVec3(u0)
		v := orient.RotateVec3(v0)
		n := orient.RotateVec3(n0)
		if math.Abs(float64(r0.Dir.Dot(n))) < tcMinPlaneCos || math.Abs(float64(r1.Dir.Dot(n))) < tcMinPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, n)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		diff := r1.At(t1).Sub(r0.At(t0))
		du := snapStep(diff.Dot(u), snap)
		dv := snapStep(diff.Dot(v), snap)
		return u.Scale(du).Add(v.Scale(dv))

	case TransformAxisAll:
		n := r0.Dir.Neg()
		if math.Abs(float64(r1.Dir.Dot(n))) < tcMinPlaneCos {
			return math3d.Vec3Zero()
		}
		pl := math3d.PlaneFromPointNormal(origin, n)
		t0, ok0 := r0.IntersectPlane(pl)
		t1, ok1 := r1.IntersectPlane(pl)
		if !ok0 || !ok1 {
			return math3d.Vec3Zero()
		}
		delta := r1.At(t1).Sub(r0.At(t0))
		return math3d.Vec3{
			X: snapStep(delta.X, snap),
			Y: snapStep(delta.Y, snap),
			Z: snapStep(delta.Z, snap),
		}
	default:
		return math3d.Vec3Zero()
	}
}

func dragRotateAngle(origin, axisWorld math3d.Vec3, r0, r1 math3d.Ray) (float32, bool) {
	if math.Abs(float64(r0.Dir.Dot(axisWorld))) < tcMinPlaneCos || math.Abs(float64(r1.Dir.Dot(axisWorld))) < tcMinPlaneCos {
		return 0, false
	}
	pl := math3d.PlaneFromPointNormal(origin, axisWorld)
	t0, ok0 := r0.IntersectPlane(pl)
	t1, ok1 := r1.IntersectPlane(pl)
	if !ok0 || !ok1 {
		return 0, false
	}
	v0 := r0.At(t0).Sub(origin)
	v1 := r1.At(t1).Sub(origin)
	if v0.LenSq() < 1e-8 || v1.LenSq() < 1e-8 {
		return 0, false
	}
	v0 = v0.Norm()
	v1 = v1.Norm()
	sinA := axisWorld.Dot(v0.Cross(v1))
	cosA := v0.Dot(v1)
	return float32(math.Atan2(float64(sinA), float64(cosA))), true
}

func pickTranslateHandles(localRay math3d.Ray, scale, tol float32) TransformAxis {
	centerHit := false
	centerT := float32(math.Inf(1))
	if t, hit := localRay.IntersectSphere(math3d.Sphere{Radius: 0.08 * scale}); hit {
		centerHit = true
		centerT = t
	}

	shaftAxis, shaftT := pickAxisShafts(localRay, scale, tol)
	planeAxis, planeT := pickPlanarSquares(localRay, scale)

	if centerHit {
		if planeAxis != TransformAxisNone && planeT < centerT-0.02*scale {
			return planeAxis
		}
		return TransformAxisAll
	}
	if shaftAxis != TransformAxisNone && planeAxis != TransformAxisNone {
		if planeT < shaftT-tol {
			return planeAxis
		}
		return shaftAxis
	}
	if shaftAxis != TransformAxisNone {
		return shaftAxis
	}
	return planeAxis
}

func pickScaleHandles(localRay math3d.Ray, scale, tol float32) TransformAxis {
	centerHit := false
	centerT := float32(math.Inf(1))
	if t, hit := localRay.IntersectSphere(math3d.Sphere{Radius: 0.14 * scale}); hit {
		centerHit = true
		centerT = t
	}

	shaftAxis, shaftT := pickAxisShafts(localRay, scale, tol)
	planeAxis, planeT := pickPlanarSquares(localRay, scale)

	if centerHit {
		if planeAxis != TransformAxisNone && planeT < centerT-0.02*scale {
			return planeAxis
		}
		return TransformAxisAll
	}
	if shaftAxis != TransformAxisNone && planeAxis != TransformAxisNone {
		if planeT < shaftT-tol {
			return planeAxis
		}
		return shaftAxis
	}
	if shaftAxis != TransformAxisNone {
		return shaftAxis
	}
	return planeAxis
}

func pickAxisShafts(localRay math3d.Ray, scale, tol float32) (TransformAxis, float32) {
	bestAxis := TransformAxisNone
	bestDist := float32(math.Inf(1))
	bestT := float32(math.Inf(1))
	axes := [3]struct {
		axis TransformAxis
		dir  math3d.Vec3
	}{
		{TransformAxisX, math3d.Vec3UnitX()},
		{TransformAxisY, math3d.Vec3UnitY()},
		{TransformAxisZ, math3d.Vec3UnitZ()},
	}
	for _, a := range axes {
		d, t := raySegDist(localRay, math3d.Vec3Zero(), a.dir.Scale(scale))
		if d <= tol && (d < bestDist-1e-5 || (math3d.ApproxEqual(d, bestDist, 1e-5) && t < bestT)) {
			bestAxis = a.axis
			bestDist = d
			bestT = t
		}
	}
	return bestAxis, bestT
}

func pickPlanarSquares(localRay math3d.Ray, scale float32) (TransformAxis, float32) {
	planeAxis := TransformAxisNone
	planeT := float32(math.Inf(1))
	minP := tcPlanarMin * scale
	maxP := tcPlanarMax * scale
	planes := [3]struct {
		axis   TransformAxis
		normal math3d.Vec3
		u, v   math3d.Vec3
	}{
		{TransformAxisXY, math3d.Vec3UnitZ(), math3d.Vec3UnitX(), math3d.Vec3UnitY()},
		{TransformAxisXZ, math3d.Vec3UnitY(), math3d.Vec3UnitX(), math3d.Vec3UnitZ()},
		{TransformAxisYZ, math3d.Vec3UnitX(), math3d.Vec3UnitY(), math3d.Vec3UnitZ()},
	}
	for _, p := range planes {
		t, hit := localRay.IntersectPlane(math3d.PlaneFromPointNormal(math3d.Vec3Zero(), p.normal))
		if !hit || t >= planeT {
			continue
		}
		pt := localRay.At(t)
		lu, lv := pt.Dot(p.u), pt.Dot(p.v)
		if lu >= minP && lu <= maxP && lv >= minP && lv <= maxP {
			planeAxis = p.axis
			planeT = t
		}
	}
	return planeAxis, planeT
}

func pickRotateHandles(worldRay, localRay math3d.Ray, origin, viewAxis math3d.Vec3, scale, tol float32) TransformAxis {
	bestAxis := TransformAxisNone
	bestDist := float32(math.Inf(1))
	bestT := float32(math.Inf(1))

	rings := [3]struct {
		axis   TransformAxis
		normal math3d.Vec3
	}{
		{TransformAxisX, math3d.Vec3UnitX()},
		{TransformAxisY, math3d.Vec3UnitY()},
		{TransformAxisZ, math3d.Vec3UnitZ()},
	}
	for _, r := range rings {
		t, hit := localRay.IntersectPlane(math3d.PlaneFromPointNormal(math3d.Vec3Zero(), r.normal))
		if !hit {
			continue
		}
		errR := float32(math.Abs(float64(localRay.At(t).Len() - scale)))
		if errR <= tol && (errR < bestDist-1e-5 || (math3d.ApproxEqual(errR, bestDist, 1e-5) && t < bestT)) {
			bestAxis = r.axis
			bestDist = errR
			bestT = t
		}
	}

	// Tessellated ring segment check so edge-on rings stay pickable.
	const ringSegs = 32
	step := (2 * math.Pi) / float64(ringSegs)
	for i := range ringSegs {
		a0 := float64(i) * step
		a1 := float64(i+1) * step
		c0, s0 := float32(math.Cos(a0))*scale, float32(math.Sin(a0))*scale
		c1, s1 := float32(math.Cos(a1))*scale, float32(math.Sin(a1))*scale
		segs := [3]struct {
			axis TransformAxis
			a, b math3d.Vec3
		}{
			{TransformAxisX, math3d.Vec3{Y: c0, Z: s0}, math3d.Vec3{Y: c1, Z: s1}},
			{TransformAxisY, math3d.Vec3{X: c0, Z: s0}, math3d.Vec3{X: c1, Z: s1}},
			{TransformAxisZ, math3d.Vec3{X: c0, Y: s0}, math3d.Vec3{X: c1, Y: s1}},
		}
		for _, seg := range segs {
			d, t := raySegDist(localRay, seg.a, seg.b)
			if d <= tol && (d < bestDist-1e-5 || (math3d.ApproxEqual(d, bestDist, 1e-5) && t < bestT)) {
				bestAxis = seg.axis
				bestDist = d
				bestT = t
			}
		}
	}

	// Outer view-aligned screen rotation ring.
	if viewAxis.LenSq() > 1e-12 {
		vn := viewAxis.Norm()
		outerR := tcScreenRotateRadius * scale
		if t, hit := worldRay.IntersectPlane(math3d.PlaneFromPointNormal(origin, vn)); hit {
			errR := float32(math.Abs(float64(worldRay.At(t).Dist(origin) - outerR)))
			if errR <= tol && (errR < bestDist-1e-5 || (math3d.ApproxEqual(errR, bestDist, 1e-5) && t < bestT)) {
				bestAxis = TransformAxisScreen
				bestDist = errR
				bestT = t
			}
		}
	}

	return bestAxis
}

func snapStep(v, snap float32) float32 {
	if !isFinitePos32(snap) {
		return v
	}
	return float32(math.Round(float64(v)/float64(snap))) * snap
}

func closestParamOnLine(lineOrigin, lineDir math3d.Vec3, ray math3d.Ray) (float32, bool) {
	w := ray.Origin.Sub(lineOrigin)
	b := ray.Dir.Dot(lineDir)
	denom := 1 - b*b
	if denom < tcMinPlaneCos*tcMinPlaneCos {
		return 0, false
	}
	wd := w.Dot(ray.Dir)
	wl := w.Dot(lineDir)
	tRay := (b*wl - wd) / denom
	if !finite32(tRay) || tRay < 0 {
		return 0, false
	}
	s := (wl - b*wd) / denom
	if !finite32(s) {
		return 0, false
	}
	return s, true
}

func raySegDist(ray math3d.Ray, a, b math3d.Vec3) (dist, rayT float32) {
	u := ray.Dir
	v := b.Sub(a)
	w0 := ray.Origin.Sub(a)

	bv := u.Dot(v)
	c := v.LenSq()
	d := u.Dot(w0)
	e := v.Dot(w0)

	var s, t float32
	if c < 1e-10 {
		s = 0
		t = max(0, -d)
	} else {
		denom := c - bv*bv
		if denom < 1e-7 {
			s = math3d.Clamp(-e/c, 0, 1)
			t = max(0, bv*s-d)
		} else {
			s = math3d.Clamp((e-bv*d)/denom, 0, 1)
			t = bv*s - d
			if t < 0 {
				t = 0
				s = math3d.Clamp(-e/c, 0, 1)
			}
		}
	}

	return ray.At(t).Dist(a.Add(v.Scale(s))), t
}
