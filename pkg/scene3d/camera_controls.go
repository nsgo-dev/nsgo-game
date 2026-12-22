package scene3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func quatIsFinite(q math3d.Quat) bool {
	return finite32(q.X) && finite32(q.Y) && finite32(q.Z) && finite32(q.W)
}

func sanitizeQuat(q math3d.Quat) math3d.Quat {
	if !quatIsFinite(q) || q.LenSq() <= 1e-12 {
		return math3d.QuatIdentity()
	}
	return q.Norm()
}

// ArcballController provides gimbal-free, quaternion-based 3D trackball /
// arcball rotation around Target with no vertical pitch clamp, virtual-sphere
// projection from viewport coordinates, screen-plane panning, perspective and
// orthographic zooming, and optional exponential damping.
type ArcballController struct {
	Target      math3d.Vec3
	Rot         math3d.Quat // Current camera orientation (identity places camera at Target + (0, 0, Distance) looking down -Z)
	Distance    float32     // Distance from Target (clamped to [MinDistance, MaxDistance])
	MinDistance float32     // Minimum zoom distance (clamped >= 0.001)
	MaxDistance float32     // Maximum zoom distance (<= 0 means unbounded)
	Damping     float32     // Exponential damping rate in 1/s (<= 0 disables damping)
	Radius      float32     // Virtual trackball sphere radius in normalized coordinates (defaults to 0.8 when <= 0)

	initialized      bool
	desiredTarget    math3d.Vec3
	desiredRot       math3d.Quat
	desiredDistance  float32
	orthoRefDistance float32
	orthoRatio       float32
	orthoSynced      bool
	lastOrthoHeight  float32
	lastOrthoDist    float32
}

// NewArcballController creates a gimbal-free [ArcballController] orbiting
// target at distance with default zoom limits [0.1, 1000] and sphere radius 0.8.
func NewArcballController(target math3d.Vec3, distance float32) *ArcballController {
	c := &ArcballController{
		Target:      target,
		Rot:         math3d.QuatIdentity(),
		Distance:    distance,
		MinDistance: 0.1,
		MaxDistance: 1000,
		Radius:      0.8,
	}
	c.ensureInit()
	return c
}

func (c *ArcballController) ensureInit() {
	if c.initialized {
		return
	}
	if !c.Target.IsFinite() {
		c.Target = math3d.Vec3Zero()
	}
	c.Rot = sanitizeQuat(c.Rot)
	if !finite32(c.Distance) {
		c.Distance = 1
	}
	c.Distance = c.clampDistance(c.Distance)
	c.desiredTarget = c.Target
	c.desiredRot = c.Rot
	c.desiredDistance = c.Distance
	c.orthoRefDistance = c.Distance
	c.initialized = true
}

func (c *ArcballController) clampDistance(d float32) float32 {
	minD := c.MinDistance
	if !finite32(minD) || minD < 1e-3 {
		minD = 1e-3
	}
	if !finite32(d) || d < minD {
		d = minD
	}
	if finite32(c.MaxDistance) && c.MaxDistance > 0 && d > c.MaxDistance {
		if c.MaxDistance < minD {
			return minD
		}
		d = c.MaxDistance
	}
	return d
}

func (c *ArcballController) sphereRadius() float32 {
	if isFinitePos32(c.Radius) {
		return c.Radius
	}
	return 0.8
}

// ProjectToSphere maps normalized trackball coordinates (nx, ny) (center (0, 0),
// +X right, +Y up) onto Holroyd's continuous sphere-plus-hyperbolic-sheet
// virtual trackball surface, returning a unit vector in camera space.
func (c *ArcballController) ProjectToSphere(nx, ny float32) math3d.Vec3 {
	if !finite32(nx) || !finite32(ny) {
		return math3d.Vec3UnitZ()
	}
	r := float64(0.8)
	if c != nil {
		r = float64(c.sphereRadius())
	}
	x, y := float64(nx), float64(ny)
	d2 := x*x + y*y
	r2 := r * r
	var z float64
	if d2 <= 0.5*r2 {
		z = math.Sqrt(r2 - d2)
	} else {
		z = (0.5 * r2) / math.Sqrt(d2)
	}
	n := math.Hypot(math.Hypot(x, y), z)
	if n == 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return math3d.Vec3UnitZ()
	}
	inv := 1 / n
	return math3d.Vec3{X: float32(x * inv), Y: float32(y * inv), Z: float32(z * inv)}
}

// DragArcball rotates the controller by projecting a pointer drag from
// (fromX, fromY) to (toX, toY) in a viewport of size (viewW, viewH) (top-left
// origin) onto the virtual arcball sphere. Rotation is free across all poles
// with no gimbal lock. Non-finite or degenerate inputs are ignored.
func (c *ArcballController) DragArcball(fromX, fromY, toX, toY, viewW, viewH float32) {
	if c == nil || !validViewportSize(viewW) || !validViewportSize(viewH) ||
		!finite32(fromX) || !finite32(fromY) || !finite32(toX) || !finite32(toY) {
		return
	}
	c.ensureInit()
	scale := min(viewW, viewH)
	nx0 := (2*fromX - viewW) / scale
	ny0 := (viewH - 2*fromY) / scale
	nx1 := (2*toX - viewW) / scale
	ny1 := (viewH - 2*toY) / scale
	p0 := c.ProjectToSphere(nx0, ny0)
	p1 := c.ProjectToSphere(nx1, ny1)
	if p0.DistSq(p1) <= 1e-12 {
		return
	}
	// Rotating the virtual sphere from p0 to p1 corresponds to rotating the
	// camera in the opposite direction around the target.
	dq := math3d.QuatFromUnitVectors(p1, p0)
	c.desiredRot = c.desiredRot.Mul(dq).Norm()
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Rotate applies incremental free-axis yaw (around local +Y) and pitch (around
// local +X) in radians with no pole clamp or gimbal lock. Non-finite deltas
// are ignored.
func (c *ArcballController) Rotate(deltaYaw, deltaPitch float32) {
	if c == nil || !finite32(deltaYaw) || !finite32(deltaPitch) {
		return
	}
	c.ensureInit()
	dq := math3d.QuatFromAxisAngle(math3d.Vec3Up(), deltaYaw).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3Right(), deltaPitch))
	c.desiredRot = c.desiredRot.Mul(dq).Norm()
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Roll rotates around the camera's local +Z viewing axis by deltaRoll radians.
// Non-finite deltas are ignored.
func (c *ArcballController) Roll(deltaRoll float32) {
	if c == nil || !finite32(deltaRoll) {
		return
	}
	c.ensureInit()
	dq := math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), deltaRoll)
	c.desiredRot = c.desiredRot.Mul(dq).Norm()
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Zoom adjusts the desired orbit distance by delta (positive zooms out,
// negative zooms in), clamped to [MinDistance, MaxDistance].
func (c *ArcballController) Zoom(delta float32) {
	if c == nil || !finite32(delta) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(c.desiredDistance + delta)
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Distance = c.desiredDistance
	}
}

// ZoomBy scales the desired distance by 1/factor (factor > 1 zooms in,
// 0 < factor < 1 zooms out). Non-finite or non-positive factors are ignored.
func (c *ArcballController) ZoomBy(factor float32) {
	if c == nil || !isFinitePos32(factor) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(c.desiredDistance / factor)
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Distance = c.desiredDistance
	}
}

// SetDistance sets the desired distance, clamped to [MinDistance, MaxDistance].
func (c *ArcballController) SetDistance(distance float32) {
	if c == nil || !finite32(distance) {
		return
	}
	c.ensureInit()
	c.desiredDistance = c.clampDistance(distance)
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Distance = c.desiredDistance
	}
}

// SetTarget updates the desired orbit target.
func (c *ArcballController) SetTarget(target math3d.Vec3) {
	if c == nil || !target.IsFinite() {
		return
	}
	c.ensureInit()
	c.desiredTarget = target
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Target = c.desiredTarget
	}
}

// SetRotation updates the desired orientation quaternion.
func (c *ArcballController) SetRotation(rot math3d.Quat) {
	if c == nil || !quatIsFinite(rot) || rot.LenSq() <= 1e-12 {
		return
	}
	c.ensureInit()
	c.desiredRot = rot.Norm()
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Pan shifts Target along the controller's current local right and up axes.
func (c *ArcballController) Pan(deltaRight, deltaUp float32) {
	if c == nil || !finite32(deltaRight) || !finite32(deltaUp) {
		return
	}
	c.ensureInit()
	q := c.desiredRot.Norm()
	right := q.RotateVec3(math3d.Vec3Right())
	up := q.RotateVec3(math3d.Vec3Up())
	c.desiredTarget = c.desiredTarget.Add(right.Scale(deltaRight)).Add(up.Scale(deltaUp))
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Target = c.desiredTarget
	}
}

// Snap immediately sets current Target, Rot, and Distance to their desired
// values with no damping lag.
func (c *ArcballController) Snap() {
	if c == nil {
		return
	}
	c.ensureInit()
	c.desiredRot = sanitizeQuat(c.desiredRot)
	c.desiredDistance = c.clampDistance(c.desiredDistance)
	c.Target = c.desiredTarget
	c.Rot = c.desiredRot
	c.Distance = c.desiredDistance
}

// Step advances arcball damping by dt.
func (c *ArcballController) Step(dt time.Duration) {
	if c == nil {
		return
	}
	c.ensureInit()
	c.desiredRot = sanitizeQuat(c.desiredRot)
	c.desiredDistance = c.clampDistance(c.desiredDistance)
	if !finite32(c.Damping) || c.Damping <= 0 {
		c.Snap()
		return
	}
	if dt <= 0 {
		return
	}
	alpha := dampingAlpha(c.Damping, dt)
	c.Target = c.Target.Lerp(c.desiredTarget, alpha)
	c.Rot = c.Rot.Slerp(c.desiredRot, alpha).Norm()
	c.Distance = c.clampDistance(math3d.Lerp(c.Distance, c.desiredDistance, alpha))
}

func (c *ArcballController) applyOrthoHeight(cam *Camera, dist float32) {
	if cam.Projection.Kind != ProjectionOrthographic {
		return
	}
	curH := cam.Projection.effective().OrthoHeight
	if !c.orthoSynced {
		refDist := c.orthoRefDistance
		if !isFinitePos32(refDist) {
			refDist = dist
		}
		c.orthoRatio = curH / refDist
		c.orthoSynced = true
	} else if math.Abs(float64(curH-c.lastOrthoHeight)) > 1e-4 && isFinitePos32(c.lastOrthoDist) {
		c.orthoRatio = curH / c.lastOrthoDist
	}
	newH := max(dist*c.orthoRatio, 1e-4)
	cam.Projection.OrthoHeight = newH
	c.lastOrthoHeight = newH
	c.lastOrthoDist = dist
}

// Apply writes the controller's current pose into cam. For orthographic
// cameras, cam.Projection.OrthoHeight scales proportionally with Distance.
func (c *ArcballController) Apply(cam *Camera) {
	if c == nil || cam == nil {
		return
	}
	c.ensureInit()
	q := sanitizeQuat(c.Rot)
	dist := c.clampDistance(c.Distance)
	cam.Pos = c.Target.Add(q.RotateVec3(math3d.Vec3{Z: dist}))
	cam.Rot = q
	c.applyOrthoHeight(cam, dist)
}

// Update advances damping by dt and applies the resulting pose to cam.
func (c *ArcballController) Update(cam *Camera, dt time.Duration) {
	if c == nil {
		return
	}
	c.Step(dt)
	c.Apply(cam)
}

// FlyMoveInput holds boolean directional and boost key states for
// [FlyController.MoveKeys].
type FlyMoveInput struct {
	Forward  bool
	Backward bool
	Left     bool
	Right    bool
	Up       bool
	Down     bool
	Boost    bool
}

// FlyController implements a full 6-DOF quaternion camera controller with
// unclamped local-axis yaw, pitch, and roll, WASD/QE/Shift movement, and
// optional exponential look and movement damping.
type FlyController struct {
	Pos             math3d.Vec3
	Rot             math3d.Quat // Full 6-DOF unit orientation quaternion (identity looks down -Z)
	MoveSpeed       float32     // Base movement speed in world units/second (defaults to 5 when <= 0)
	BoostMultiplier float32     // Speed multiplier when boost/Shift is held (defaults to 3 when <= 0)
	MoveDamping     float32     // Exponential damping rate in 1/s for Pos (<= 0 disables damping)
	LookDamping     float32     // Exponential damping rate in 1/s for Rot (<= 0 disables damping)
	// MaxLookDelta, when positive, drops any single Look/Roll/Rotate call whose
	// angle magnitude exceeds it (in radians), guarding against pointer spikes.
	MaxLookDelta float32

	initialized bool
	desiredPos  math3d.Vec3
	desiredRot  math3d.Quat
}

// NewFreeFlyController creates a 6-DOF [FlyController] positioned at pos
// looking down -Z with default MoveSpeed 5 and BoostMultiplier 3.
func NewFreeFlyController(pos math3d.Vec3) *FlyController {
	c := &FlyController{
		Pos:             pos,
		Rot:             math3d.QuatIdentity(),
		MoveSpeed:       5,
		BoostMultiplier: 3,
	}
	c.ensureInit()
	return c
}

func (c *FlyController) ensureInit() {
	if c.initialized {
		return
	}
	if !c.Pos.IsFinite() {
		c.Pos = math3d.Vec3Zero()
	}
	c.Rot = sanitizeQuat(c.Rot)
	c.desiredPos = c.Pos
	c.desiredRot = c.Rot
	c.initialized = true
}

func (c *FlyController) effectiveSpeed(boost bool) float32 {
	speed := c.MoveSpeed
	if !isFinitePos32(speed) {
		speed = 5
	}
	if boost {
		mult := c.BoostMultiplier
		if !isFinitePos32(mult) {
			mult = 3
		}
		speed *= mult
	}
	return speed
}

// Look applies incremental local-axis yaw (around local +Y) and pitch (around
// local +X) in radians with no vertical pitch clamp. Non-finite deltas (or
// deltas exceeding MaxLookDelta when positive) are ignored.
func (c *FlyController) Look(deltaYaw, deltaPitch float32) {
	c.Rotate(deltaYaw, deltaPitch, 0)
}

// Roll rotates around the controller's local +Z axis by deltaRoll radians.
// Non-finite deltas (or deltas exceeding MaxLookDelta when positive) are
// ignored.
func (c *FlyController) Roll(deltaRoll float32) {
	c.Rotate(0, 0, deltaRoll)
}

// Rotate applies incremental 6-DOF local-axis yaw (+Y), pitch (+X), and roll
// (+Z) in radians with no clamp or gimbal lock.
func (c *FlyController) Rotate(deltaYaw, deltaPitch, deltaRoll float32) {
	if c == nil || !finite32(deltaYaw) || !finite32(deltaPitch) || !finite32(deltaRoll) {
		return
	}
	if isFinitePos32(c.MaxLookDelta) {
		lim := float64(c.MaxLookDelta)
		if math.Abs(float64(deltaYaw)) > lim || math.Abs(float64(deltaPitch)) > lim || math.Abs(float64(deltaRoll)) > lim {
			return
		}
	}
	c.ensureInit()
	dq := math3d.QuatFromAxisAngle(math3d.Vec3Up(), deltaYaw).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3Right(), deltaPitch)).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3UnitZ(), deltaRoll))
	c.desiredRot = c.desiredRot.Mul(dq).Norm()
	if !finite32(c.LookDamping) || c.LookDamping <= 0 {
		c.Rot = c.desiredRot
	}
}

// LookAt orients the controller from its desired position toward target with
// reference up vector up. Degenerate or non-finite inputs are ignored.
func (c *FlyController) LookAt(target, up math3d.Vec3) {
	if c == nil || !target.IsFinite() || !up.IsFinite() {
		return
	}
	c.ensureInit()
	dir := target.Sub(c.desiredPos)
	if dir.LenSq() <= 1e-12 {
		return
	}
	if up.LenSq() <= 1e-12 {
		up = math3d.Vec3Up()
	}
	c.desiredRot = math3d.LookRotation(dir, up).Norm()
	if !finite32(c.LookDamping) || c.LookDamping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Move translates the controller along its local forward (-Z), right (+X), and
// up (+Y) axes scaled by MoveSpeed (and BoostMultiplier when boost is true)
// and dt. Non-finite inputs or non-positive dt are ignored.
func (c *FlyController) Move(forward, right, up float32, boost bool, dt time.Duration) {
	if c == nil || dt <= 0 || !finite32(forward) || !finite32(right) || !finite32(up) {
		return
	}
	c.ensureInit()
	q := c.desiredRot.Norm()
	fwdAxis := q.RotateVec3(math3d.Vec3Forward())
	rightAxis := q.RotateVec3(math3d.Vec3Right())
	upAxis := q.RotateVec3(math3d.Vec3Up())
	delta := fwdAxis.Scale(forward).Add(rightAxis.Scale(right)).Add(upAxis.Scale(up))
	step := c.effectiveSpeed(boost) * float32(dt.Seconds())
	c.desiredPos = c.desiredPos.Add(delta.Scale(step))
	if !finite32(c.MoveDamping) || c.MoveDamping <= 0 {
		c.Pos = c.desiredPos
	}
}

// MoveKeys translates the controller according to boolean WASD/QE/Shift key
// states, normalizing diagonal combinations so diagonal motion does not exceed
// MoveSpeed.
func (c *FlyController) MoveKeys(in FlyMoveInput, dt time.Duration) {
	if c == nil || dt <= 0 {
		return
	}
	var f, r, u float32
	if in.Forward {
		f += 1
	}
	if in.Backward {
		f -= 1
	}
	if in.Right {
		r += 1
	}
	if in.Left {
		r -= 1
	}
	if in.Up {
		u += 1
	}
	if in.Down {
		u -= 1
	}
	v := math3d.Vec3{X: r, Y: u, Z: f}
	l := v.Len()
	if l == 0 {
		return
	}
	c.Move(f/l, r/l, u/l, in.Boost, dt)
}

// Forward returns the controller's current unit local forward direction (-Z).
func (c *FlyController) Forward() math3d.Vec3 {
	if c == nil {
		return math3d.Vec3Forward()
	}
	c.ensureInit()
	return c.Rot.Norm().RotateVec3(math3d.Vec3Forward())
}

// Right returns the controller's current unit local right direction (+X).
func (c *FlyController) Right() math3d.Vec3 {
	if c == nil {
		return math3d.Vec3Right()
	}
	c.ensureInit()
	return c.Rot.Norm().RotateVec3(math3d.Vec3Right())
}

// Up returns the controller's current unit local up direction (+Y).
func (c *FlyController) Up() math3d.Vec3 {
	if c == nil {
		return math3d.Vec3Up()
	}
	c.ensureInit()
	return c.Rot.Norm().RotateVec3(math3d.Vec3Up())
}

// SetPosition updates the controller's desired position.
func (c *FlyController) SetPosition(pos math3d.Vec3) {
	if c == nil || !pos.IsFinite() {
		return
	}
	c.ensureInit()
	c.desiredPos = pos
	if !finite32(c.MoveDamping) || c.MoveDamping <= 0 {
		c.Pos = c.desiredPos
	}
}

// SetRotation updates the controller's desired orientation quaternion.
func (c *FlyController) SetRotation(rot math3d.Quat) {
	if c == nil || !quatIsFinite(rot) || rot.LenSq() <= 1e-12 {
		return
	}
	c.ensureInit()
	c.desiredRot = rot.Norm()
	if !finite32(c.LookDamping) || c.LookDamping <= 0 {
		c.Rot = c.desiredRot
	}
}

// Snap immediately sets Pos and Rot to their desired values with no damping lag.
func (c *FlyController) Snap() {
	if c == nil {
		return
	}
	c.ensureInit()
	c.desiredRot = sanitizeQuat(c.desiredRot)
	c.Pos = c.desiredPos
	c.Rot = c.desiredRot
}

// Step advances movement and look damping by dt.
func (c *FlyController) Step(dt time.Duration) {
	if c == nil {
		return
	}
	c.ensureInit()
	c.desiredRot = sanitizeQuat(c.desiredRot)
	if !finite32(c.MoveDamping) || c.MoveDamping <= 0 {
		c.Pos = c.desiredPos
	} else if dt > 0 {
		c.Pos = c.Pos.Lerp(c.desiredPos, dampingAlpha(c.MoveDamping, dt))
	}
	if !finite32(c.LookDamping) || c.LookDamping <= 0 {
		c.Rot = c.desiredRot
	} else if dt > 0 {
		c.Rot = c.Rot.Slerp(c.desiredRot, dampingAlpha(c.LookDamping, dt)).Norm()
	}
}

// Apply writes Pos and Rot into cam.
func (c *FlyController) Apply(cam *Camera) {
	if c == nil || cam == nil {
		return
	}
	c.ensureInit()
	cam.Pos = c.Pos
	cam.Rot = sanitizeQuat(c.Rot)
}

// Update advances damping by dt and applies the resulting pose to cam.
func (c *FlyController) Update(cam *Camera, dt time.Duration) {
	if c == nil {
		return
	}
	c.Step(dt)
	c.Apply(cam)
}
