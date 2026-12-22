package scene3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PointerButton identifies a pointer/mouse button independently of any windowing backend.
type PointerButton uint8

const (
	PointerButtonNone PointerButton = iota
	PointerButtonPrimary
	PointerButtonMiddle
	PointerButtonSecondary
)

// InputModifiers holds keyboard modifier flags accompanying a pointer or wheel event.
type InputModifiers struct {
	Shift bool
	Ctrl  bool
	Alt   bool
	Meta  bool
}

// PointerInput carries a platform-neutral pointer position and button state in
// viewport coordinates (top-left origin).
type PointerInput struct {
	X, Y      float32
	ViewW     float32
	ViewH     float32
	Button    PointerButton
	Modifiers InputModifiers
}

// WheelInput carries a platform-neutral scroll wheel event in viewport
// coordinates. Positive DeltaY zooms out by default (set InvertWheel to reverse).
type WheelInput struct {
	X, Y      float32
	ViewW     float32
	ViewH     float32
	DeltaX    float32
	DeltaY    float32
	Modifiers InputModifiers
}

// TouchPoint describes one active touch contact in viewport coordinates.
type TouchPoint struct {
	ID   int64
	X, Y float32
}

// TouchInput carries a snapshot of currently active touch contacts.
type TouchInput struct {
	Points []TouchPoint
	ViewW  float32
	ViewH  float32
}

// CameraGesture identifies the camera manipulation mapped to a pointer drag.
type CameraGesture uint8

const (
	CameraGestureNone CameraGesture = iota
	// CameraGestureOrbit orbits OrbitController, tumbles ArcballController, or looks FlyController.
	CameraGestureOrbit
	// CameraGesturePan translates Target (Orbit/Arcball) or strafes/elevates FlyController.
	CameraGesturePan
	// CameraGestureDolly zooms Orbit/Arcball or moves FlyController forward/backward.
	CameraGestureDolly
	// CameraGestureRoll rolls ArcballController or FlyController around local +Z.
	CameraGestureRoll
)

// CameraInputConfig tunes sensitivity and gesture bindings for [CameraInputAdapter].
// The zero value uses sensible defaults.
type CameraInputConfig struct {
	// OrbitSensitivity is radians per pixel for orbit/look drags (default 0.005).
	OrbitSensitivity float32
	// PanSensitivity multiplies pixel-to-world pan motion (default 1.0).
	PanSensitivity float32
	// ZoomSensitivity scales wheel and dolly zoom exponentially: factor = exp(-delta * ZoomSensitivity) (default 0.002).
	ZoomSensitivity float32
	// RollSensitivity is radians per pixel for CameraGestureRoll drags (default 0.005).
	RollSensitivity float32
	// ZoomToCursor anchors the world point under the cursor/pinch midpoint when driving OrbitController with a Camera.
	ZoomToCursor bool
	// InvertWheel reverses scroll wheel zoom direction.
	InvertWheel bool
	// InvertOrbitX reverses horizontal orbit/look direction.
	InvertOrbitX bool
	// InvertOrbitY reverses vertical orbit/look direction.
	InvertOrbitY bool
	// Bind maps a pointer button and modifier state to a CameraGesture. When nil, DefaultCameraBinding is used.
	Bind func(button PointerButton, mods InputModifiers) CameraGesture
}

// DefaultCameraBinding maps primary drag to orbit, Shift+primary / middle /
// secondary drag to pan, and Alt+secondary drag to dolly.
func DefaultCameraBinding(button PointerButton, mods InputModifiers) CameraGesture {
	switch button {
	case PointerButtonPrimary:
		if mods.Shift {
			return CameraGesturePan
		}
		if mods.Alt {
			return CameraGestureRoll
		}
		return CameraGestureOrbit
	case PointerButtonMiddle:
		return CameraGesturePan
	case PointerButtonSecondary:
		if mods.Alt {
			return CameraGestureDolly
		}
		return CameraGesturePan
	default:
		return CameraGestureNone
	}
}

// MapCameraBinding maps primary drag to pan (ground plane), secondary or
// Shift+primary drag to orbit, and middle drag to pan — matching typical map /
// strategy camera controls.
func MapCameraBinding(button PointerButton, mods InputModifiers) CameraGesture {
	switch button {
	case PointerButtonPrimary:
		if mods.Shift || mods.Ctrl {
			return CameraGestureOrbit
		}
		return CameraGesturePan
	case PointerButtonSecondary:
		return CameraGestureOrbit
	case PointerButtonMiddle:
		return CameraGesturePan
	default:
		return CameraGestureNone
	}
}

// FlyCameraBinding maps primary or secondary drag to 6-DOF look, Shift+primary
// or middle drag to pan, and Alt+primary or Alt+secondary drag to roll.
func FlyCameraBinding(button PointerButton, mods InputModifiers) CameraGesture {
	switch button {
	case PointerButtonPrimary, PointerButtonSecondary:
		if mods.Alt {
			return CameraGestureRoll
		}
		if mods.Shift && button == PointerButtonPrimary {
			return CameraGesturePan
		}
		return CameraGestureOrbit
	case PointerButtonMiddle:
		return CameraGesturePan
	default:
		return CameraGestureNone
	}
}

func (cfg CameraInputConfig) orbitSens() float32 {
	if isFinitePos32(cfg.OrbitSensitivity) {
		return cfg.OrbitSensitivity
	}
	return 0.005
}

func (cfg CameraInputConfig) panSens() float32 {
	if isFinitePos32(cfg.PanSensitivity) {
		return cfg.PanSensitivity
	}
	return 1.0
}

func (cfg CameraInputConfig) zoomSens() float32 {
	if isFinitePos32(cfg.ZoomSensitivity) {
		return cfg.ZoomSensitivity
	}
	return 0.002
}

func (cfg CameraInputConfig) rollSens() float32 {
	if isFinitePos32(cfg.RollSensitivity) {
		return cfg.RollSensitivity
	}
	return 0.005
}

func (cfg CameraInputConfig) bind(button PointerButton, mods InputModifiers) CameraGesture {
	if cfg.Bind != nil {
		return cfg.Bind(button, mods)
	}
	return DefaultCameraBinding(button, mods)
}

// CameraInputAdapter is a pure-Go, platform-neutral pointer, wheel, and
// multi-touch state machine that routes viewport gestures to an
// [OrbitController], [ArcballController], or [FlyController].
type CameraInputAdapter struct {
	Orbit   *OrbitController
	Arcball *ArcballController
	Fly     *FlyController
	Camera  *Camera // Optional camera used for exact pixel-to-world pan scaling and ZoomToCursor
	Config  CameraInputConfig

	activeGesture CameraGesture
	activeButton  PointerButton
	lastX         float32
	lastY         float32

	touchCount int
	touchID0   int64
	touchID1   int64
	touchX     float32
	touchY     float32
	pinchDist  float32
}

// NewOrbitInputAdapter returns a [CameraInputAdapter] wired to orbit and cam.
func NewOrbitInputAdapter(orbit *OrbitController, cam *Camera) *CameraInputAdapter {
	cfg := CameraInputConfig{Bind: DefaultCameraBinding}
	if orbit != nil && orbit.PanMode == PanGroundPlane {
		cfg.Bind = MapCameraBinding
		cfg.ZoomToCursor = true
	}
	return &CameraInputAdapter{
		Orbit:  orbit,
		Camera: cam,
		Config: cfg,
	}
}

// NewArcballInputAdapter returns a [CameraInputAdapter] wired to arcball and cam.
func NewArcballInputAdapter(arcball *ArcballController, cam *Camera) *CameraInputAdapter {
	return &CameraInputAdapter{
		Arcball: arcball,
		Camera:  cam,
		Config:  CameraInputConfig{Bind: DefaultCameraBinding},
	}
}

// NewFlyInputAdapter returns a [CameraInputAdapter] wired to fly and cam.
func NewFlyInputAdapter(fly *FlyController, cam *Camera) *CameraInputAdapter {
	return &CameraInputAdapter{
		Fly:    fly,
		Camera: cam,
		Config: CameraInputConfig{Bind: FlyCameraBinding},
	}
}

// ActiveGesture returns the pointer drag gesture currently in progress, or
// [CameraGestureNone] when idle.
func (a *CameraInputAdapter) ActiveGesture() CameraGesture {
	if a == nil {
		return CameraGestureNone
	}
	return a.activeGesture
}

// Cancel terminates any active pointer or touch gesture.
func (a *CameraInputAdapter) Cancel() {
	if a == nil {
		return
	}
	a.activeGesture = CameraGestureNone
	a.activeButton = PointerButtonNone
	a.touchCount = 0
	a.touchID0 = 0
	a.touchID1 = 0
	a.pinchDist = 0
}

// PointerDown begins a camera drag gesture according to Config.Bind and
// returns the activated [CameraGesture].
func (a *CameraInputAdapter) PointerDown(ev PointerInput) CameraGesture {
	if a == nil || !finite32(ev.X) || !finite32(ev.Y) {
		return CameraGestureNone
	}
	g := a.Config.bind(ev.Button, ev.Modifiers)
	if g == CameraGestureNone {
		return CameraGestureNone
	}
	a.activeGesture = g
	a.activeButton = ev.Button
	a.lastX = ev.X
	a.lastY = ev.Y
	return g
}

// PointerMove applies the pointer delta since the previous event to the active
// controller and returns true if a gesture was handled.
func (a *CameraInputAdapter) PointerMove(ev PointerInput) bool {
	if a == nil || a.activeGesture == CameraGestureNone || !finite32(ev.X) || !finite32(ev.Y) {
		return false
	}
	prevX, prevY := a.lastX, a.lastY
	dx := ev.X - prevX
	dy := ev.Y - prevY
	a.lastX = ev.X
	a.lastY = ev.Y
	if dx == 0 && dy == 0 {
		return true
	}

	switch a.activeGesture {
	case CameraGestureOrbit:
		a.applyOrbitDrag(prevX, prevY, ev.X, ev.Y, ev.ViewW, ev.ViewH)
	case CameraGesturePan:
		a.applyPanDelta(dx, dy, ev.ViewH)
	case CameraGestureDolly:
		a.applyDollyDelta(dy, ev.X, ev.Y, ev.ViewW, ev.ViewH)
	case CameraGestureRoll:
		a.applyRollDelta(dx)
	default:
		return false
	}
	return true
}

// PointerUp ends the active pointer drag when button matches (or button is
// PointerButtonNone).
func (a *CameraInputAdapter) PointerUp(ev PointerInput) {
	if a == nil {
		return
	}
	if ev.Button == PointerButtonNone || ev.Button == a.activeButton {
		a.activeGesture = CameraGestureNone
		a.activeButton = PointerButtonNone
	}
}

// Wheel routes scroll-wheel zoom (with optional ZoomToCursor on
// OrbitController) to the attached controller and returns true when handled.
func (a *CameraInputAdapter) Wheel(ev WheelInput) bool {
	if a == nil || !finite32(ev.DeltaY) || ev.DeltaY == 0 {
		return false
	}
	delta := ev.DeltaY
	if a.Config.InvertWheel {
		delta = -delta
	}
	factor := float32(math.Exp(float64(-delta * a.Config.zoomSens())))
	if !isFinitePos32(factor) {
		return false
	}
	return a.applyZoomFactor(factor, ev.X, ev.Y, ev.ViewW, ev.ViewH)
}

// TouchStart initializes or updates touch gesture tracking from the active
// touch snapshot (1 finger = orbit/arcball/look, 2+ fingers = pinch-zoom + pan).
func (a *CameraInputAdapter) TouchStart(ev TouchInput) {
	a.syncTouchAnchor(ev.Points)
}

// TouchMove processes a 1-finger orbit/look drag or 2-finger pinch-zoom + pan
// gesture and returns true if movement was applied. Re-anchors without jumping
// whenever the active contact ID set changes (e.g., 3->2 finger lift or
// 1-finger ID swap).
func (a *CameraInputAdapter) TouchMove(ev TouchInput) bool {
	if a == nil {
		return false
	}
	pts := validTouchPoints(ev.Points)
	n := len(pts)
	if n == 0 {
		a.touchCount = 0
		a.touchID0 = 0
		a.touchID1 = 0
		a.pinchDist = 0
		return false
	}
	if n == 1 {
		p := pts[0]
		if a.touchCount != 1 || a.touchID0 != p.ID {
			a.touchCount = 1
			a.touchID0 = p.ID
			a.touchID1 = 0
			a.touchX, a.touchY = p.X, p.Y
			a.pinchDist = 0
			return false
		}
		prevX, prevY := a.touchX, a.touchY
		a.touchX, a.touchY = p.X, p.Y
		if p.X == prevX && p.Y == prevY {
			return true
		}
		a.applyOrbitDrag(prevX, prevY, p.X, p.Y, ev.ViewW, ev.ViewH)
		return true
	}

	// Two or more distinct touches: track the first two unique contacts by ID (unordered).
	p0, p1 := pts[0], pts[1]
	midX := (p0.X + p1.X) * 0.5
	midY := (p0.Y + p1.Y) * 0.5
	dist := float32(math.Hypot(float64(p1.X-p0.X), float64(p1.Y-p0.Y)))
	samePair := a.touchCount == 2 &&
		((p0.ID == a.touchID0 && p1.ID == a.touchID1) || (p0.ID == a.touchID1 && p1.ID == a.touchID0))
	if !samePair {
		a.touchCount = 2
		a.touchID0 = p0.ID
		a.touchID1 = p1.ID
		a.touchX, a.touchY = midX, midY
		a.pinchDist = dist
		return false
	}
	dx := midX - a.touchX
	dy := midY - a.touchY
	prevDist := a.pinchDist
	a.touchX, a.touchY = midX, midY
	a.pinchDist = dist

	handled := false
	if dx != 0 || dy != 0 {
		a.applyPanDelta(dx, dy, ev.ViewH)
		handled = true
	}
	if prevDist > 1 && dist > 1 && dist != prevDist {
		factor := dist / prevDist
		if a.applyZoomFactor(factor, midX, midY, ev.ViewW, ev.ViewH) {
			handled = true
		}
	}
	return handled
}

// TouchEnd updates touch tracking after contacts are lifted, re-anchoring
// remaining contacts smoothly without jumping.
func (a *CameraInputAdapter) TouchEnd(ev TouchInput) {
	a.syncTouchAnchor(ev.Points)
}

func (a *CameraInputAdapter) syncTouchAnchor(raw []TouchPoint) {
	if a == nil {
		return
	}
	pts := validTouchPoints(raw)
	switch len(pts) {
	case 0:
		a.touchCount = 0
		a.touchID0 = 0
		a.touchID1 = 0
		a.pinchDist = 0
	case 1:
		a.touchCount = 1
		a.touchID0 = pts[0].ID
		a.touchID1 = 0
		a.touchX, a.touchY = pts[0].X, pts[0].Y
		a.pinchDist = 0
	default:
		p0, p1 := pts[0], pts[1]
		a.touchCount = 2
		a.touchID0 = p0.ID
		a.touchID1 = p1.ID
		a.touchX = (p0.X + p1.X) * 0.5
		a.touchY = (p0.Y + p1.Y) * 0.5
		a.pinchDist = float32(math.Hypot(float64(p1.X-p0.X), float64(p1.Y-p0.Y)))
	}
}

func validTouchPoints(pts []TouchPoint) []TouchPoint {
	var out [2]TouchPoint
	n := 0
	for _, p := range pts {
		if !finite32(p.X) || !finite32(p.Y) {
			continue
		}
		if n == 1 && out[0].ID == p.ID {
			continue
		}
		out[n] = p
		n++
		if n == 2 {
			break
		}
	}
	return out[:n]
}

func (a *CameraInputAdapter) applyOrbitDrag(prevX, prevY, curX, curY, viewW, viewH float32) {
	dx := curX - prevX
	dy := curY - prevY
	if a.Config.InvertOrbitX {
		dx = -dx
	}
	if a.Config.InvertOrbitY {
		dy = -dy
	}
	sens := a.Config.orbitSens()

	if a.Arcball != nil {
		if validViewportSize(viewW) && validViewportSize(viewH) && !a.Config.InvertOrbitX && !a.Config.InvertOrbitY {
			a.Arcball.DragArcball(prevX, prevY, curX, curY, viewW, viewH)
		} else {
			a.Arcball.Rotate(-dx*sens, -dy*sens)
		}
		return
	}
	if a.Orbit != nil {
		a.Orbit.Orbit(-dx*sens, dy*sens)
		return
	}
	if a.Fly != nil {
		a.Fly.Look(-dx*sens, -dy*sens)
	}
}

func (a *CameraInputAdapter) applyPanDelta(dx, dy, viewH float32) {
	wpp := a.worldPerPixel(viewH) * a.Config.panSens()
	if !finite32(wpp) || wpp == 0 {
		return
	}
	// Dragging pointer right (+dx) moves the scene right, i.e. shifts target left (-dx).
	// Dragging pointer down (+dy) moves the scene down, i.e. shifts target up (+dy).
	if a.Orbit != nil {
		a.Orbit.Pan(-dx*wpp, dy*wpp)
		return
	}
	if a.Arcball != nil {
		a.Arcball.Pan(-dx*wpp, dy*wpp)
		return
	}
	if a.Fly != nil {
		a.Fly.ensureInit()
		// Move camera opposite to pointer drag so scene follows pointer.
		q := a.Fly.desiredRot.Norm()
		delta := q.RotateVec3(math3d.Vec3Right()).Scale(-dx * wpp).
			Add(q.RotateVec3(math3d.Vec3Up()).Scale(dy * wpp))
		a.Fly.SetPosition(a.Fly.desiredPos.Add(delta))
	}
}

func (a *CameraInputAdapter) applyDollyDelta(dy, curX, curY, viewW, viewH float32) {
	factor := float32(math.Exp(float64(-dy * a.Config.zoomSens())))
	if !isFinitePos32(factor) {
		return
	}
	a.applyZoomFactor(factor, curX, curY, viewW, viewH)
}

func (a *CameraInputAdapter) applyRollDelta(dx float32) {
	delta := -dx * a.Config.rollSens()
	if !finite32(delta) {
		return
	}
	if a.Arcball != nil {
		a.Arcball.Roll(delta)
		return
	}
	if a.Fly != nil {
		a.Fly.Roll(delta)
	}
}

func (a *CameraInputAdapter) applyZoomFactor(factor, cursorX, cursorY, viewW, viewH float32) bool {
	if !isFinitePos32(factor) {
		return false
	}
	if a.Orbit != nil {
		if a.Config.ZoomToCursor && a.Camera != nil && validViewportSize(viewW) && validViewportSize(viewH) &&
			finite32(cursorX) && finite32(cursorY) {
			a.Orbit.ZoomToCursor(a.Camera, cursorX, cursorY, viewW, viewH, factor)
		} else {
			a.Orbit.ZoomBy(factor)
		}
		return true
	}
	if a.Arcball != nil {
		a.Arcball.ZoomBy(factor)
		return true
	}
	if a.Fly != nil {
		// Zooming in moves the fly camera forward along its viewing direction
		// (Move already scales by MoveSpeed).
		step := float32(math.Log(float64(factor)))
		if finite32(step) {
			a.Fly.Move(step, 0, 0, false, time.Second)
		}
		return true
	}
	return false
}

func (a *CameraInputAdapter) worldPerPixel(viewH float32) float32 {
	dist := float32(5)
	if a.Orbit != nil {
		a.Orbit.ensureInit()
		dist = a.Orbit.desiredDistance
	} else if a.Arcball != nil {
		a.Arcball.ensureInit()
		dist = a.Arcball.desiredDistance
	} else if a.Fly != nil {
		a.Fly.ensureInit()
		dist = a.Fly.effectiveSpeed(false)
	}
	if a.Camera != nil && validViewportSize(viewH) {
		e := a.Camera.Projection.effective()
		if e.Kind == ProjectionOrthographic {
			return e.OrthoHeight / viewH
		}
		var visH float32
		if e.Asymmetric && e.validAsymmetricTangents() {
			visH = dist * (e.TanTop - e.TanBottom)
		} else {
			visH = 2 * dist * float32(math.Tan(float64(e.FOVY)*0.5))
		}
		return visH / viewH
	}
	return dist * 0.002
}
