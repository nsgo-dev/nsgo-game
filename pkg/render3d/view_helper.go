package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// ViewAxis identifies one of the six cardinal axis handles on a [ViewHelper].
type ViewAxis uint8

const (
	ViewAxisNone ViewAxis = iota
	ViewAxisPosX
	ViewAxisNegX
	ViewAxisPosY
	ViewAxisNegY
	ViewAxisPosZ
	ViewAxisNegZ
)

// String returns the canonical label for axis ("+X", "-X", "+Y", "-Y", "+Z", "-Z", or "none").
func (a ViewAxis) String() string {
	switch a {
	case ViewAxisPosX:
		return "+X"
	case ViewAxisNegX:
		return "-X"
	case ViewAxisPosY:
		return "+Y"
	case ViewAxisNegY:
		return "-Y"
	case ViewAxisPosZ:
		return "+Z"
	case ViewAxisNegZ:
		return "-Z"
	default:
		return "none"
	}
}

// ViewHelperCorner selects which corner of the viewport a [ViewHelper] occupies.
type ViewHelperCorner uint8

const (
	ViewHelperTopRight ViewHelperCorner = iota
	ViewHelperTopLeft
	ViewHelperBottomRight
	ViewHelperBottomLeft
)

// ViewHelperConfig configures the corner placement, size, colors, and axis
// labels of a [ViewHelper]. Zero fields take sensible defaults.
type ViewHelperConfig struct {
	// Size is the width and height of the helper square in logical points (default 96).
	Size float32
	// Margin is the inset from the viewport corner edges in logical points (default 12).
	Margin float32
	// Corner selects which viewport corner hosts the helper (default ViewHelperTopRight).
	Corner ViewHelperCorner
	// ColorX, ColorY, ColorZ customize the X/Y/Z axis accent colors.
	ColorX core.Color
	ColorY core.Color
	ColorZ core.Color
	// HoverColor sets the highlight ring color for the hovered axis handle.
	HoverColor core.Color
	// BackgroundColor sets the translucent circular backdrop fill.
	BackgroundColor core.Color
	// LabelX, LabelY, LabelZ customize the single-character labels on positive handles.
	LabelX string
	LabelY string
	LabelZ string
}

// ViewHelperHandle is the projected 2D screen-space state of one cardinal axis handle.
type ViewHelperHandle struct {
	Axis     ViewAxis
	X, Y     float32
	Depth    float32 // view-space Z (larger = closer to viewer)
	Radius   float32
	Color    core.Color
	Positive bool
	Label    string
}

// ViewHelper renders an interactive corner orientation triad/gizmo from a 3D
// camera rotation or view matrix into [*core.Drawing], performs depth-sorted
// pointer hit-testing for all 6 cardinal axes (±X, ±Y, ±Z), computes exact
// right-handed target orientations matching [scene3d.Camera] (-Z forward, +Y up),
// and drives smooth slerp camera snap transitions.
//
// The zero value is ready to use with sensible defaults.
type ViewHelper struct {
	Config  ViewHelperConfig
	Hovered ViewAxis

	bounds  core.Bounds
	centerX float32
	centerY float32
	handles [6]ViewHelperHandle // sorted back-to-front by Depth
	valid   bool

	// Smooth slerp snap animation state.
	animating   bool
	snapStart   math3d.Quat
	snapTarget  math3d.Quat
	snapElapsed float32
	snapDur     float32
}

// NewViewHelper creates a [ViewHelper] with cfg.
func NewViewHelper(cfg ViewHelperConfig) *ViewHelper {
	return &ViewHelper{Config: cfg}
}

func (vh *ViewHelper) effectiveSize() float32 {
	if finite(vh.Config.Size) && vh.Config.Size > 0 {
		return vh.Config.Size
	}
	return 96
}

func (vh *ViewHelper) effectiveMargin() float32 {
	if finite(vh.Config.Margin) && vh.Config.Margin >= 0 {
		return vh.Config.Margin
	}
	return 12
}

func (vh *ViewHelper) colorFor(axis ViewAxis) core.Color {
	switch axis {
	case ViewAxisPosX, ViewAxisNegX:
		if vh.Config.ColorX != 0 {
			return vh.Config.ColorX
		}
		return gizmoColorX
	case ViewAxisPosY, ViewAxisNegY:
		if vh.Config.ColorY != 0 {
			return vh.Config.ColorY
		}
		return gizmoColorY
	case ViewAxisPosZ, ViewAxisNegZ:
		if vh.Config.ColorZ != 0 {
			return vh.Config.ColorZ
		}
		return gizmoColorZ
	default:
		return gizmoColorAll
	}
}

func (vh *ViewHelper) hoverColor() core.Color {
	if vh.Config.HoverColor != 0 {
		return vh.Config.HoverColor
	}
	return gizmoColorActive
}

func (vh *ViewHelper) backgroundColor() core.Color {
	if vh.Config.BackgroundColor != 0 {
		return vh.Config.BackgroundColor
	}
	return core.RGBA(0x0f172a, 0.55)
}

func (vh *ViewHelper) labelFor(axis ViewAxis) string {
	switch axis {
	case ViewAxisPosX:
		if vh.Config.LabelX != "" {
			return vh.Config.LabelX
		}
		return "X"
	case ViewAxisPosY:
		if vh.Config.LabelY != "" {
			return vh.Config.LabelY
		}
		return "Y"
	case ViewAxisPosZ:
		if vh.Config.LabelZ != "" {
			return vh.Config.LabelZ
		}
		return "Z"
	default:
		return ""
	}
}

func validViewHelperViewport(vp core.Bounds) bool {
	return finite(float32(vp.Origin.X)) &&
		finite(float32(vp.Origin.Y)) &&
		finite(float32(vp.Size.Width)) &&
		finite(float32(vp.Size.Height)) &&
		vp.Size.Width > 0 &&
		vp.Size.Height > 0
}

// Bounds returns the helper's corner rectangle in logical points within viewport.
// Returns a zero [core.Bounds] when vh is nil or viewport is empty or non-finite.
func (vh *ViewHelper) Bounds(viewport core.Bounds) core.Bounds {
	if vh == nil || !validViewHelperViewport(viewport) {
		return core.Bounds{}
	}
	size := vh.effectiveSize()
	margin := vh.effectiveMargin()
	vx := float32(viewport.Origin.X)
	vy := float32(viewport.Origin.Y)
	vw := float32(viewport.Size.Width)
	vhH := float32(viewport.Size.Height)

	var x, y float32
	switch vh.Config.Corner {
	case ViewHelperTopLeft:
		x = vx + margin
		y = vy + margin
	case ViewHelperBottomLeft:
		x = vx + margin
		y = vy + vhH - margin - size
	case ViewHelperBottomRight:
		x = vx + vw - margin - size
		y = vy + vhH - margin - size
	default: // ViewHelperTopRight
		x = vx + vw - margin - size
		y = vy + margin
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(size), Height: core.Points(size)},
	}
}

// SetCameraRotation projects all six axis handles for camRot inside viewport
// and sorts them back-to-front by view-space depth.
func (vh *ViewHelper) SetCameraRotation(camRot math3d.Quat, viewport core.Bounds) {
	if vh == nil || !validViewHelperViewport(viewport) {
		if vh != nil {
			vh.valid = false
		}
		return
	}
	q := math3d.QuatIdentity()
	if finiteQuat(camRot) && camRot.LenSq() > 1e-12 {
		q = camRot.Norm()
	}
	invQ := q.Conj()
	vh.projectWith(viewport, func(dir math3d.Vec3) math3d.Vec3 {
		return invQ.RotateVec3(dir)
	})
}

// SetViewMatrix projects all six axis handles using the upper-3x3 rotation of
// viewMat inside viewport and sorts them back-to-front by view-space depth.
func (vh *ViewHelper) SetViewMatrix(viewMat math3d.Mat4, viewport core.Bounds) {
	if vh == nil || !validViewHelperViewport(viewport) {
		if vh != nil {
			vh.valid = false
		}
		return
	}
	if !finiteMat4(viewMat) {
		vh.SetCameraRotation(math3d.QuatIdentity(), viewport)
		return
	}
	m3 := viewMat.Mat3()
	vh.projectWith(viewport, func(dir math3d.Vec3) math3d.Vec3 {
		v := m3.MulVec3(dir)
		if v.LenSq() > 1e-12 && finite3(v) {
			return v.Norm()
		}
		return dir
	})
}

func (vh *ViewHelper) projectWith(viewport core.Bounds, toView func(math3d.Vec3) math3d.Vec3) {
	rect := vh.Bounds(viewport)
	size := float32(rect.Size.Width)
	cx := float32(rect.Origin.X) + size*0.5
	cy := float32(rect.Origin.Y) + size*0.5
	arm := size * 0.34
	posR := max(size*0.115, 7)
	negR := max(size*0.085, 5.5)

	defs := [6]struct {
		axis     ViewAxis
		dir      math3d.Vec3
		positive bool
	}{
		{ViewAxisPosX, math3d.Vec3{X: 1}, true},
		{ViewAxisNegX, math3d.Vec3{X: -1}, false},
		{ViewAxisPosY, math3d.Vec3{Y: 1}, true},
		{ViewAxisNegY, math3d.Vec3{Y: -1}, false},
		{ViewAxisPosZ, math3d.Vec3{Z: 1}, true},
		{ViewAxisNegZ, math3d.Vec3{Z: -1}, false},
	}

	for i, def := range defs {
		vd := toView(def.dir)
		r := negR
		if def.positive {
			r = posR
		}
		vh.handles[i] = ViewHelperHandle{
			Axis:     def.axis,
			X:        cx + vd.X*arm,
			Y:        cy - vd.Y*arm, // screen +Y points down
			Depth:    vd.Z,          // right-handed view space: +Z points toward viewer
			Radius:   r,
			Color:    vh.colorFor(def.axis),
			Positive: def.positive,
			Label:    vh.labelFor(def.axis),
		}
	}

	// Insertion sort 6 handles ascending by Depth (back-to-front) without allocating.
	for i := 1; i < len(vh.handles); i++ {
		h := vh.handles[i]
		j := i - 1
		for j >= 0 && vh.handles[j].Depth > h.Depth {
			vh.handles[j+1] = vh.handles[j]
			j--
		}
		vh.handles[j+1] = h
	}

	vh.bounds = rect
	vh.centerX = cx
	vh.centerY = cy
	vh.valid = true
}

// Handles returns a copy of the six projected handles sorted back-to-front by
// view-space depth (index 5 is closest to the viewer).
func (vh *ViewHelper) Handles() [6]ViewHelperHandle {
	if vh == nil {
		return [6]ViewHelperHandle{}
	}
	return vh.handles
}

// HitTest returns the frontmost [ViewAxis] handle containing pointer coordinate
// (x, y) in logical points, or [ViewAxisNone] if no handle is hit. Call
// [ViewHelper.SetCameraRotation], [ViewHelper.SetViewMatrix], or
// [ViewHelper.Draw] first to update the projected layout.
func (vh *ViewHelper) HitTest(x, y float32) ViewAxis {
	if vh == nil || !vh.valid || !finite(x) || !finite(y) {
		return ViewAxisNone
	}
	// Scan front-to-back (highest Depth first) so front handles win overlap.
	for i := len(vh.handles) - 1; i >= 0; i-- {
		h := vh.handles[i]
		dx := x - h.X
		dy := y - h.Y
		if dx*dx+dy*dy <= h.Radius*h.Radius {
			return h.Axis
		}
	}
	return ViewAxisNone
}

// Draw projects the orientation triad for camRot inside viewport and draws it
// into d. It updates the cached handle layout for subsequent [ViewHelper.HitTest] calls.
func (vh *ViewHelper) Draw(d *core.Drawing, camRot math3d.Quat, viewport core.Bounds) {
	if vh == nil || !validViewHelperViewport(viewport) {
		if vh != nil {
			vh.valid = false
		}
		return
	}
	vh.SetCameraRotation(camRot, viewport)
	vh.drawProjected(d)
}

// DrawWithViewMatrix projects the orientation triad for viewMat inside viewport
// and draws it into d. It updates the cached handle layout for subsequent
// [ViewHelper.HitTest] calls.
func (vh *ViewHelper) DrawWithViewMatrix(d *core.Drawing, viewMat math3d.Mat4, viewport core.Bounds) {
	if vh == nil || !validViewHelperViewport(viewport) {
		if vh != nil {
			vh.valid = false
		}
		return
	}
	vh.SetViewMatrix(viewMat, viewport)
	vh.drawProjected(d)
}

func (vh *ViewHelper) drawProjected(d *core.Drawing) {
	if d == nil || !vh.valid {
		return
	}
	size := float32(vh.bounds.Size.Width)
	cx, cy := vh.centerX, vh.centerY

	d.Save()
	d.SetLineCap(core.CapRound).SetLineJoin(core.JoinRound)

	// Subtle circular backdrop.
	d.SetFillColor(vh.backgroundColor()).
		BeginPath().
		Arc(cx, cy, size*0.48, 0, 2*math.Pi, false).
		Fill()

	labelFont := core.Font{
		Size:   core.Points(max(size*0.125, 9)),
		Weight: core.FontWeightBold,
	}
	d.SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle)

	const twoPi = float32(2 * math.Pi)
	for _, h := range vh.handles {
		depthFade := float32(1.0)
		if h.Depth < -0.05 {
			depthFade = 0.55
		}
		axisCol := h.Color.Faded(depthFade)

		// Draw positive axis stems from center to handle.
		if h.Positive {
			d.SetStrokeColor(axisCol).
				SetLineWidth(max(size*0.025, 1.5)).
				BeginPath().
				MoveTo(cx, cy).
				LineTo(h.X, h.Y).
				Stroke()
		}

		// Handle disc: solid + label for positive axes, dark hollow ring for negative axes.
		if h.Positive {
			d.SetFillColor(axisCol).
				BeginPath().
				Arc(h.X, h.Y, h.Radius, 0, twoPi, false).
				Fill()
			if h.Label != "" {
				d.SetFillColor(core.RGB(0x0b1120)).
					FillText(h.Label, h.X, h.Y, labelFont)
			}
		} else {
			d.SetFillColor(core.RGBA(0x0f172a, 0.75*depthFade)).
				BeginPath().
				Arc(h.X, h.Y, h.Radius, 0, twoPi, false).
				Fill()
			d.SetStrokeColor(axisCol).
				SetLineWidth(max(size*0.02, 1.25)).
				BeginPath().
				Arc(h.X, h.Y, h.Radius, 0, twoPi, false).
				Stroke()
		}

		// Hover highlight ring.
		if h.Axis == vh.Hovered && vh.Hovered != ViewAxisNone {
			d.SetStrokeColor(vh.hoverColor()).
				SetLineWidth(max(size*0.028, 2)).
				BeginPath().
				Arc(h.X, h.Y, h.Radius+2, 0, twoPi, false).
				Stroke()
		}
	}

	d.Restore()
}

// TargetForwardUp returns the exact right-handed unit forward and up vectors
// for viewing the origin from cardinal axis (matching [scene3d.Camera]'s -Z
// forward, +Y up convention):
//
//   - +X (Right view):  forward = (-1, 0, 0), up = (0, 1, 0)
//   - -X (Left view):   forward = ( 1, 0, 0), up = (0, 1, 0)
//   - +Y (Top view):    forward = ( 0,-1, 0), up = (0, 0,-1)
//   - -Y (Bottom view): forward = ( 0, 1, 0), up = (0, 0, 1)
//   - +Z (Front view):  forward = ( 0, 0,-1), up = (0, 1, 0)
//   - -Z (Back view):   forward = ( 0, 0, 1), up = (0, 1, 0)
func TargetForwardUp(axis ViewAxis) (forward, up math3d.Vec3) {
	switch axis {
	case ViewAxisPosX:
		return math3d.Vec3{X: -1}, math3d.Vec3{Y: 1}
	case ViewAxisNegX:
		return math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}
	case ViewAxisPosY:
		return math3d.Vec3{Y: -1}, math3d.Vec3{Z: -1}
	case ViewAxisNegY:
		return math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}
	case ViewAxisPosZ:
		return math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}
	case ViewAxisNegZ:
		return math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1}
	default:
		return math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}
	}
}

// TargetRotation returns the exact unit camera rotation quaternion for viewing
// the origin from axis, such that q.RotateVec3((0, 0, -1)) equals forward and
// q.RotateVec3((0, 1, 0)) equals up from [TargetForwardUp].
func TargetRotation(axis ViewAxis) math3d.Quat {
	forward, up := TargetForwardUp(axis)
	return math3d.LookRotation(forward, up)
}

// TargetForwardUp delegates to [TargetForwardUp].
func (vh *ViewHelper) TargetForwardUp(axis ViewAxis) (forward, up math3d.Vec3) {
	return TargetForwardUp(axis)
}

// TargetRotation delegates to [TargetRotation].
func (vh *ViewHelper) TargetRotation(axis ViewAxis) math3d.Quat {
	return TargetRotation(axis)
}

// StartSnap begins a smooth shortest-path slerp transition from currentQuat to
// [TargetRotation](axis) over duration seconds. Passing [ViewAxisNone] or an
// out-of-range axis is a no-op; a non-positive or non-finite duration snaps
// immediately on the next [ViewHelper.Update] call.
func (vh *ViewHelper) StartSnap(currentQuat math3d.Quat, axis ViewAxis, duration float32) {
	if vh == nil || axis <= ViewAxisNone || axis > ViewAxisNegZ {
		return
	}
	start := math3d.QuatIdentity()
	if finiteQuat(currentQuat) && currentQuat.LenSq() > 1e-12 {
		start = currentQuat.Norm()
	}
	if !finite(duration) || duration < 0 {
		duration = 0
	}
	vh.snapStart = start
	vh.snapTarget = TargetRotation(axis)
	vh.snapElapsed = 0
	vh.snapDur = duration
	vh.animating = true
}

// Animating reports whether a camera snap transition is currently in progress.
func (vh *ViewHelper) Animating() bool {
	return vh != nil && vh.animating
}

// CancelSnap aborts any in-progress camera snap transition.
func (vh *ViewHelper) CancelSnap() {
	if vh == nil {
		return
	}
	vh.animating = false
}

// Update advances an active camera snap transition by dt seconds and returns
// the interpolated unit camera rotation and whether the animation is still
// running.
//
// On the completion frame (when elapsed time reaches duration, or immediately
// when duration <= 0), Update returns (snapTarget, false) and clears Animating.
// Gate camera updates on [ViewHelper.Animating] before calling Update so the
// final exact target rotation is applied:
//
//	if vh.Animating() {
//		cam.Rot, _ = vh.Update(dt)
//	}
//
// When no snap is active, it returns (snapTarget or identity, false).
func (vh *ViewHelper) Update(dt float32) (math3d.Quat, bool) {
	if vh == nil || !vh.animating {
		if vh != nil && finiteQuat(vh.snapTarget) && vh.snapTarget.LenSq() > 1e-12 {
			return vh.snapTarget, false
		}
		return math3d.QuatIdentity(), false
	}
	if vh.snapDur <= 0 {
		vh.animating = false
		return vh.snapTarget, false
	}
	if finite(dt) && dt > 0 {
		vh.snapElapsed += dt
	}
	if vh.snapElapsed >= vh.snapDur {
		vh.animating = false
		return vh.snapTarget, false
	}
	t := math3d.Clamp(vh.snapElapsed/vh.snapDur, 0, 1)
	// Smooth cubic ease-out: 1 - (1 - t)^3.
	inv := 1 - t
	ease := 1 - inv*inv*inv
	return vh.snapStart.Slerp(vh.snapTarget, ease), true
}
