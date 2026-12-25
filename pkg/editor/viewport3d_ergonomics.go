package editor

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// CameraBookmark3DCount is the number of 3D camera bookmark slots (1..9).
const CameraBookmark3DCount = 9

// GizmoPivot3D selects the pivot point used by the 3D transform gizmo when multiple objects are selected.
type GizmoPivot3D int

const (
	// GizmoPivotMedian pivots around the bounding-box centroid of the selected objects (default).
	GizmoPivotMedian GizmoPivot3D = iota
	// GizmoPivotIndividual rotates and scales each selected object around its own origin.
	GizmoPivotIndividual
	// GizmoPivotActive pivots around the primary (active) selected object's origin.
	GizmoPivotActive
)

// String returns "Median", "Individual", or "Active".
func (p GizmoPivot3D) String() string {
	switch p {
	case GizmoPivotIndividual:
		return "Individual"
	case GizmoPivotActive:
		return "Active"
	default:
		return "Median"
	}
}

// cancelActive3DInteractions aborts any active 3D gizmo drag, vertex-snap drag, or 3D marquee drag
// and releases temporary V-hold state so scene mutations, saves, play sessions, and tab/mode switches
// never leave stale drags or half-applied transforms.
func (e *Editor) cancelActive3DInteractions() {
	if e == nil {
		return
	}
	e.CancelGizmoDrag3D()
	e.CancelVertexSnapDrag3D()
	e.CancelMarquee3D()
	e.vertexSnapHold = false
}

// resetPanes3D clears per-pane 3D camera initialization and resets activePane3D to 0 while preserving
// mounted GPU readiness and measured pane sizes.
func (e *Editor) resetPanes3D() {
	if e == nil {
		return
	}
	for i := range 4 {
		e.panes3D[i].camera = OrbitCamera3D{}
		e.panes3D[i].lookThroughCamera3D = false
		e.panes3D[i].initialized = false
	}
	e.activePane3D = 0
}

// SetGizmoPivot3D switches the multi-object pivot mode for 3D transform gizmos.
// It cancels any active 3D gizmo drag, is not undoable, and ignores unknown values.
func (e *Editor) SetGizmoPivot3D(pivot GizmoPivot3D) {
	if e == nil || e.playing || e.GizmoPivot3D == pivot || pivot < GizmoPivotMedian || pivot > GizmoPivotActive {
		return
	}
	e.CancelGizmoDrag3D()
	e.GizmoPivot3D = pivot
	e.Status = "Pivot: " + pivot.String()
	e.notify()
}

// CycleGizmoPivot3D advances GizmoPivot3D through Median -> Individual -> Active -> Median.
func (e *Editor) CycleGizmoPivot3D() {
	if e == nil || e.playing {
		return
	}
	switch e.GizmoPivot3D {
	case GizmoPivotMedian:
		e.SetGizmoPivot3D(GizmoPivotIndividual)
	case GizmoPivotIndividual:
		e.SetGizmoPivot3D(GizmoPivotActive)
	default:
		e.SetGizmoPivot3D(GizmoPivotMedian)
	}
}

// Viewport3DLayout selects how many 3D viewport panes are shown simultaneously.
type Viewport3DLayout int

const (
	// Viewport3DLayoutSingle displays one 3D viewport pane (the default).
	Viewport3DLayoutSingle Viewport3DLayout = iota
	// Viewport3DLayoutSplit displays two side-by-side 3D viewport panes (Perspective + Top orthographic).
	Viewport3DLayoutSplit
	// Viewport3DLayoutQuad displays a 2x2 quad-view layout (Perspective, Top, Front, and Right orthographic).
	Viewport3DLayoutQuad
)

// String returns "Single", "2-Pane", or "Quad".
func (l Viewport3DLayout) String() string {
	switch l {
	case Viewport3DLayoutSplit:
		return "2-Pane"
	case Viewport3DLayoutQuad:
		return "Quad"
	default:
		return "Single"
	}
}

// viewport3DPane stores per-pane camera, look-through state, GPU readiness, and layout size for multi-viewport 3D mode.
type viewport3DPane struct {
	camera              OrbitCamera3D
	lookThroughCamera3D bool
	gpu3D               bool
	gpu3DErr            error
	width               float32
	height              float32
	initialized         bool
}

// Viewport3DLayout returns the active 3D multi-pane layout mode.
func (e *Editor) Viewport3DLayout() Viewport3DLayout {
	if e == nil {
		return Viewport3DLayoutSingle
	}
	return e.layout3D
}

// Viewport3DPaneCount returns the number of visible 3D viewport panes for the current layout (1, 2, or 4).
func (e *Editor) Viewport3DPaneCount() int {
	if e == nil {
		return 1
	}
	switch e.layout3D {
	case Viewport3DLayoutSplit:
		return 2
	case Viewport3DLayoutQuad:
		return 4
	default:
		return 1
	}
}

// ActiveViewport3DPane returns the 0-based index of the currently active 3D viewport pane.
func (e *Editor) ActiveViewport3DPane() int {
	if e == nil {
		return 0
	}
	n := e.Viewport3DPaneCount()
	if e.activePane3D < 0 || e.activePane3D >= n {
		return 0
	}
	return e.activePane3D
}

// initPanes3D initializes any uninitialized auxiliary viewport panes (Top, Front, Right orthographic)
// centered on the current perspective camera's target and framing distance.
func (e *Editor) initPanes3D() {
	base := e.Camera3D
	if !e.panes3D[0].initialized {
		e.panes3D[0].camera = base
		e.panes3D[0].lookThroughCamera3D = e.lookThroughCamera3D
		e.panes3D[0].initialized = true
	}
	presets := [4]View3D{View3DIsometric, View3DTop, View3DFront, View3DRight}
	for i := 1; i < 4; i++ {
		if e.panes3D[i].initialized {
			continue
		}
		cam := base
		cam.SetView(presets[i])
		cam.Orthographic = true
		e.panes3D[i].camera = cam
		e.panes3D[i].lookThroughCamera3D = false
		e.panes3D[i].initialized = true
	}
}

// SetViewport3DLayout switches between single-pane (1), split (2), and quad-view (4) 3D viewport layouts.
// It cancels active 3D drags/flights so no gesture mixes pane cameras and keeps pane 0 synced with Camera3D.
func (e *Editor) SetViewport3DLayout(layout Viewport3DLayout) {
	if e == nil || layout < Viewport3DLayoutSingle || layout > Viewport3DLayoutQuad {
		return
	}
	if e.layout3D == layout {
		return
	}
	e.endCameraGestures3D()
	e.initPanes3D()
	// Save the currently active pane camera before changing layout.
	if e.activePane3D >= 0 && e.activePane3D < 4 {
		e.panes3D[e.activePane3D].camera = e.Camera3D
		e.panes3D[e.activePane3D].lookThroughCamera3D = e.lookThroughCamera3D
	}
	e.layout3D = layout
	count := e.Viewport3DPaneCount()
	if e.activePane3D >= count || e.activePane3D < 0 {
		e.activePane3D = 0
		e.Camera3D = e.panes3D[0].camera
		e.lookThroughCamera3D = e.panes3D[0].lookThroughCamera3D
		if e.panes3D[0].width > 0 && e.panes3D[0].height > 0 {
			e.SetCanvasSize(e.panes3D[0].width, e.panes3D[0].height)
		}
	}
	e.Status = "3D Layout: " + layout.String()
	e.notify()
}

// CycleViewport3DLayout cycles 3D viewport layout through Single -> 2-Pane -> Quad -> Single.
func (e *Editor) CycleViewport3DLayout() {
	if e == nil {
		return
	}
	switch e.layout3D {
	case Viewport3DLayoutSingle:
		e.SetViewport3DLayout(Viewport3DLayoutSplit)
	case Viewport3DLayoutSplit:
		e.SetViewport3DLayout(Viewport3DLayoutQuad)
	default:
		e.SetViewport3DLayout(Viewport3DLayoutSingle)
	}
}

// SetActiveViewport3DPane makes pane (0..Viewport3DPaneCount()-1) the active 3D viewport pane,
// swapping Editor.Camera3D to that pane's camera so all camera commands target it seamlessly.
func (e *Editor) SetActiveViewport3DPane(pane int) bool {
	if e == nil {
		return false
	}
	count := e.Viewport3DPaneCount()
	if pane < 0 || pane >= count {
		return false
	}
	e.initPanes3D()
	if e.activePane3D == pane {
		if e.panes3D[pane].width > 0 && e.panes3D[pane].height > 0 {
			e.SetCanvasSize(e.panes3D[pane].width, e.panes3D[pane].height)
		}
		return true
	}
	e.endCameraGestures3D()
	if e.activePane3D >= 0 && e.activePane3D < 4 {
		e.panes3D[e.activePane3D].camera = e.Camera3D
		e.panes3D[e.activePane3D].lookThroughCamera3D = e.lookThroughCamera3D
	}
	e.activePane3D = pane
	e.Camera3D = e.panes3D[pane].camera
	e.lookThroughCamera3D = e.panes3D[pane].lookThroughCamera3D
	if e.panes3D[pane].width > 0 && e.panes3D[pane].height > 0 {
		e.SetCanvasSize(e.panes3D[pane].width, e.panes3D[pane].height)
	}
	e.notify()
	return true
}

// Viewport3DPaneCamera returns the orbit camera for 3D pane index (0..3).
// For the active pane this always reflects Editor.Camera3D.
func (e *Editor) Viewport3DPaneCamera(pane int) OrbitCamera3D {
	if e == nil || pane < 0 || pane >= 4 {
		return DefaultOrbitCamera3D()
	}
	if pane == e.ActiveViewport3DPane() {
		return e.Camera3D
	}
	e.initPanes3D()
	return e.panes3D[pane].camera
}

// SetViewport3DPaneCamera sets the orbit camera for 3D pane index (0..3).
func (e *Editor) SetViewport3DPaneCamera(pane int, cam OrbitCamera3D) {
	if e == nil || pane < 0 || pane >= 4 {
		return
	}
	e.initPanes3D()
	e.panes3D[pane].camera = cam
	e.panes3D[pane].lookThroughCamera3D = false
	if pane == e.ActiveViewport3DPane() {
		e.Camera3D = cam
		e.lookThroughCamera3D = false
	}
	e.notify()
}

// OrbitViewport3DPane orbits pane's 3D camera independently without disturbing other panes.
func (e *Editor) OrbitViewport3DPane(pane int, dyaw, dpitch float32) {
	if e == nil || pane < 0 || pane >= e.Viewport3DPaneCount() || !isFiniteFloat32(dyaw) || !isFiniteFloat32(dpitch) || (dyaw == 0 && dpitch == 0) {
		return
	}
	if pane == e.ActiveViewport3DPane() {
		e.OrbitView3D(dyaw, dpitch)
		return
	}
	e.initPanes3D()
	e.panes3D[pane].lookThroughCamera3D = false
	e.panes3D[pane].camera.Orbit(dyaw, dpitch)
	e.notify()
}

// PanViewport3DPane pans pane's 3D camera independently without disturbing other panes.
func (e *Editor) PanViewport3DPane(pane int, dx, dy, h float32) {
	if e == nil || pane < 0 || pane >= e.Viewport3DPaneCount() || !isFiniteFloat32(dx) || !isFiniteFloat32(dy) || (dx == 0 && dy == 0) {
		return
	}
	if pane == e.ActiveViewport3DPane() {
		e.PanView3D(dx, dy, h)
		return
	}
	e.initPanes3D()
	e.panes3D[pane].lookThroughCamera3D = false
	per := float32(e.panes3D[pane].camera.worldPerPixel(h))
	e.panes3D[pane].camera.Pan(-dx*per, dy*per)
	e.notify()
}

// ZoomViewport3DPane zooms pane's 3D camera independently without disturbing other panes.
func (e *Editor) ZoomViewport3DPane(pane int, factor float32) {
	if e == nil || pane < 0 || pane >= e.Viewport3DPaneCount() || factor == 1 {
		return
	}
	if pane == e.ActiveViewport3DPane() {
		e.ZoomView3D(factor)
		return
	}
	e.initPanes3D()
	e.panes3D[pane].lookThroughCamera3D = false
	e.panes3D[pane].camera.ZoomBy(factor)
	e.notify()
}

// Viewport3DPaneViewName returns the short display name for pane's current view (e.g. "Perspective", "Top · ortho").
func (e *Editor) Viewport3DPaneViewName(pane int) string {
	if e == nil || pane < 0 || pane >= 4 {
		return ""
	}
	var name string
	e.withPaneCamera3D(pane, func() {
		name = e.ViewName3D()
	})
	return name
}

func (e *Editor) paneOnGPU3D(pane int) bool {
	if e == nil || pane < 0 || pane >= 4 {
		return false
	}
	if e.layout3D == Viewport3DLayoutSingle && pane == 0 {
		return e.gpu3D
	}
	return e.panes3D[pane].gpu3D
}

func (e *Editor) setViewport3DPaneGPU(pane int, on bool, err error) {
	if e == nil || pane < 0 || pane >= 4 {
		return
	}
	changed := e.panes3D[pane].gpu3D != on || !sameError(e.panes3D[pane].gpu3DErr, err)
	e.panes3D[pane].gpu3D = on
	e.panes3D[pane].gpu3DErr = err
	if pane == 0 {
		if e.gpu3D != on || !sameError(e.gpu3DErr, err) {
			e.gpu3D = on
			e.gpu3DErr = err
			changed = true
		}
	}
	if changed {
		e.notify()
	}
}

func (e *Editor) setViewport3DPaneSize(pane int, w, h float32) {
	if e == nil || pane < 0 || pane >= 4 || !isFiniteFloat32(w) || !isFiniteFloat32(h) {
		return
	}
	e.panes3D[pane].width = w
	e.panes3D[pane].height = h
	if pane == e.ActiveViewport3DPane() {
		e.SetCanvasSize(w, h)
	}
}

func (e *Editor) viewport3DPaneSize(pane int) (float32, float32) {
	if e != nil && pane >= 0 && pane < 4 && e.panes3D[pane].width > 0 && e.panes3D[pane].height > 0 {
		return e.panes3D[pane].width, e.panes3D[pane].height
	}
	return e.CanvasSize()
}

// withPaneCamera3D temporarily binds pane's camera, look-through state, and GPU flag onto e
// for the duration of fn, restoring e's active-pane fields immediately afterward.
func (e *Editor) withPaneCamera3D(pane int, fn func()) {
	if e == nil {
		return
	}
	active := e.ActiveViewport3DPane()
	if pane == active || pane < 0 || pane >= 4 {
		prevGPU := e.gpu3D
		if e.layout3D != Viewport3DLayoutSingle && pane >= 0 && pane < 4 {
			e.gpu3D = e.panes3D[pane].gpu3D
		}
		fn()
		e.gpu3D = prevGPU
		return
	}
	e.initPanes3D()
	savedCam := e.Camera3D
	savedLook := e.lookThroughCamera3D
	savedGPU := e.gpu3D
	e.Camera3D = e.panes3D[pane].camera
	e.lookThroughCamera3D = e.panes3D[pane].lookThroughCamera3D
	e.gpu3D = e.panes3D[pane].gpu3D
	defer func() {
		e.Camera3D = savedCam
		e.lookThroughCamera3D = savedLook
		e.gpu3D = savedGPU
	}()
	fn()
}

// effectiveCamera3DForPane returns the scene3d.Camera used to render pane on the GPU.
func (e *Editor) effectiveCamera3DForPane(pane int, w, h float32) *scene3d.Camera {
	if e == nil {
		return DefaultOrbitCamera3D().SceneCamera(w, h)
	}
	var cam *scene3d.Camera
	e.withPaneCamera3D(pane, func() {
		cam = e.EffectiveCamera3D(w, h)
	})
	return cam
}

// DrawViewport3DPane renders the 3D scene overlay (or full wireframe view when GPU is inactive)
// for the specified viewport pane (0..3) using that pane's independent camera.
func (e *Editor) DrawViewport3DPane(pane int, d *core.Drawing, size core.Size) {
	if e == nil || d == nil {
		return
	}
	if pane < 0 || pane >= 4 {
		e.DrawViewport3D(d, size)
		return
	}
	prevDrawingPane := e.drawingPane3D
	e.drawingPane3D = pane
	defer func() { e.drawingPane3D = prevDrawingPane }()
	e.withPaneCamera3D(pane, func() {
		e.DrawViewport3D(d, size)
	})
}

// --- 3D Frustum Marquee Box Selection ---

const minMarquee3DDragPx = 4.0

type marquee3DState struct {
	active   bool
	pane     int
	startX   float32
	startY   float32
	curX     float32
	curY     float32
	vpW      float32
	vpH      float32
	add      bool
	toggle   bool
	altTouch bool
	mode     MarqueeMode
}

// Marquee3DActive reports whether a 3D viewport marquee box selection drag is in progress.
func (e *Editor) Marquee3DActive() bool {
	return e != nil && e.marquee3D.active
}

// Marquee3DRect returns the active 3D marquee rectangle in normalized viewport coordinates (X0<=X1, Y0<=Y1)
// and true, or the zero rect and false when no 3D marquee drag is active.
func (e *Editor) Marquee3DRect() (MarqueeRect, bool) {
	if e == nil || !e.marquee3D.active {
		return MarqueeRect{}, false
	}
	return MarqueeRect{
		X0:   min(e.marquee3D.startX, e.marquee3D.curX),
		Y0:   min(e.marquee3D.startY, e.marquee3D.curY),
		X1:   max(e.marquee3D.startX, e.marquee3D.curX),
		Y1:   max(e.marquee3D.startY, e.marquee3D.curY),
		Mode: e.marquee3D.mode,
	}, true
}

// BeginMarquee3D starts a 3D marquee box selection drag at viewport point (x, y) in enclose mode,
// replacing the current selection when the drag ends.
func (e *Editor) BeginMarquee3D(x, y, w, h float32) bool {
	return e.BeginMarquee3DWith(x, y, w, h, false, false, MarqueeEnclose)
}

// BeginMarquee3DWith starts a 3D marquee box selection drag at viewport point (x, y) on a viewport w by h.
// When add is true (Shift), matched objects are added to the existing selection;
// when toggle is true (Ctrl/Cmd), matched objects are toggled in the existing selection;
// otherwise the marquee replaces the selection. mode chooses enclose vs touch matching.
func (e *Editor) BeginMarquee3DWith(x, y, w, h float32, add, toggle bool, mode MarqueeMode) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode3D || e.marquee3D.active ||
		!isFiniteFloat32(x) || !isFiniteFloat32(y) || !(w > 0 && h > 0) || !isFiniteFloat32(w) || !isFiniteFloat32(h) {
		return false
	}
	e.marquee3D = marquee3DState{
		active:   true,
		pane:     e.ActiveViewport3DPane(),
		startX:   x,
		startY:   y,
		curX:     x,
		curY:     y,
		vpW:      w,
		vpH:      h,
		add:      add,
		toggle:   toggle,
		altTouch: mode == MarqueeTouch,
		mode:     mode,
	}
	e.drag3D = drag3DState{
		kind:    drag3DMarquee,
		startSX: x,
		startSY: y,
		lastSX:  x,
		lastSY:  y,
		vpW:     w,
		vpH:     h,
	}
	e.notify()
	return true
}

// UpdateMarquee3D updates the live corner and matching mode of an active 3D marquee drag.
func (e *Editor) UpdateMarquee3D(x, y float32, mode MarqueeMode) {
	if e == nil || !e.marquee3D.active || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return
	}
	e.marquee3D.curX = x
	e.marquee3D.curY = y
	e.marquee3D.mode = mode
	if e.drag3D.kind == drag3DMarquee {
		e.drag3D.lastSX = x
		e.drag3D.lastSY = y
	}
	e.notify()
}

// EndMarquee3D finishes an active 3D marquee drag, applies the selection (falling back to single-object
// picking when the dragged distance is smaller than a tiny click threshold), and returns the resulting
// selected object IDs.
func (e *Editor) EndMarquee3D() []string {
	if e == nil || !e.marquee3D.active {
		return nil
	}
	st := e.marquee3D
	e.marquee3D = marquee3DState{}
	if e.drag3D.kind == drag3DMarquee {
		e.drag3D = drag3DState{}
	}
	revBefore := e.revision
	dist := math.Hypot(float64(st.curX-st.startX), float64(st.curY-st.startY))
	if dist < minMarquee3DDragPx {
		e.Select3DAtWithModifiers(st.curX, st.curY, st.vpW, st.vpH, st.add, st.toggle, false)
		if e.revision == revBefore {
			e.notify()
		}
		return e.SelectedIDs()
	}
	res := e.applyMarqueeSelection3D(st.startX, st.startY, st.curX, st.curY, st.vpW, st.vpH, st.add, st.toggle, st.mode)
	if e.revision == revBefore {
		e.notify()
	}
	return res
}

// CancelMarquee3D aborts an active 3D marquee drag without changing the selection.
func (e *Editor) CancelMarquee3D() bool {
	if e == nil || !e.marquee3D.active {
		return false
	}
	e.marquee3D = marquee3DState{}
	if e.drag3D.kind == drag3DMarquee {
		e.drag3D = drag3DState{}
	}
	e.notify()
	return true
}

// SelectMarquee3D selects visible, unlocked 3D objects matching the viewport rectangle
// from (x0, y0) to (x1, y1) on a viewport w by h (across both perspective and orthographic cameras)
// and returns the resulting selected object IDs.
func (e *Editor) SelectMarquee3D(x0, y0, x1, y1, w, h float32, add, toggle bool, mode MarqueeMode) []string {
	if e == nil || e.playing || e.ViewMode != ViewMode3D ||
		!isFiniteFloat32(x0) || !isFiniteFloat32(y0) || !isFiniteFloat32(x1) || !isFiniteFloat32(y1) ||
		!(w > 0 && h > 0) || !isFiniteFloat32(w) || !isFiniteFloat32(h) {
		return nil
	}
	return e.applyMarqueeSelection3D(x0, y0, x1, y1, w, h, add, toggle, mode)
}

func (e *Editor) applyMarqueeSelection3D(x0, y0, x1, y1, w, h float32, add, toggle bool, mode MarqueeMode) []string {
	hits := e.marqueeHitObjects3D(x0, y0, x1, y1, w, h, mode)
	switch {
	case toggle:
		if len(hits) == 0 {
			e.notify()
			return e.SelectedIDs()
		}
		next := e.SelectedIDs()
		primary := e.SelectedID
		for _, id := range hits {
			if idx := slices.Index(next, id); idx >= 0 {
				next = append(next[:idx], next[idx+1:]...)
			} else {
				next = append(next, id)
				primary = id
			}
		}
		if len(next) == 0 {
			e.ClearSelection()
		} else {
			if !slices.Contains(next, primary) {
				primary = next[len(next)-1]
			}
			e.SelectObjectsWithPrimary(next, primary)
		}
	case add:
		if len(hits) == 0 {
			e.notify()
			return e.SelectedIDs()
		}
		e.AddToSelection(hits...)
	default:
		if len(hits) == 0 {
			e.ClearSelection()
			e.notify()
		} else {
			e.SelectObjectsWithPrimary(hits, hits[0])
		}
	}
	return e.SelectedIDs()
}

// frustumPlane64 represents an inward-facing plane n·p + d >= 0 in camera space.
type frustumPlane64 struct {
	n [3]float64
	d float64
}

type marquee3DFrustum struct {
	vc      view3DCam
	planes  [6]frustumPlane64
	corners [8][3]float64
	minX    float32
	maxX    float32
	minY    float32
	maxY    float32
	w, h    float32
}

func buildMarquee3DFrustum(vc view3DCam, x0, y0, x1, y1, w, h float32) marquee3DFrustum {
	minX, maxX := min(x0, x1), max(x0, x1)
	minY, maxY := min(y0, y1), max(y0, y1)
	ndcXMin := (float64(minX)/float64(w))*2 - 1
	ndcXMax := (float64(maxX)/float64(w))*2 - 1
	ndcYMin := 1 - (float64(maxY)/float64(h))*2
	ndcYMax := 1 - (float64(minY)/float64(h))*2
	aspect := float64(w) / float64(h)

	var f marquee3DFrustum
	f.vc = vc
	f.minX, f.maxX, f.minY, f.maxY = minX, maxX, minY, maxY
	f.w, f.h = w, h

	if vc.ortho {
		halfH := vc.halfH
		halfW := halfH * aspect
		s := 2 * math.Max(halfW, halfH)
		dx, dy := vc.shiftX*s, vc.shiftY*s
		xLo := ndcXMin*halfW + dx
		xHi := ndcXMax*halfW + dx
		yLo := ndcYMin*halfH + dy
		yHi := ndcYMax*halfH + dy
		f.planes = [6]frustumPlane64{
			{n: [3]float64{1, 0, 0}, d: -xLo},
			{n: [3]float64{-1, 0, 0}, d: xHi},
			{n: [3]float64{0, 1, 0}, d: -yLo},
			{n: [3]float64{0, -1, 0}, d: yHi},
			{n: [3]float64{0, 0, 1}, d: -vc.near},
			{n: [3]float64{0, 0, -1}, d: vc.far},
		}
		f.corners = [8][3]float64{
			{xLo, yLo, vc.near}, {xHi, yLo, vc.near}, {xHi, yHi, vc.near}, {xLo, yHi, vc.near},
			{xLo, yLo, vc.far}, {xHi, yLo, vc.far}, {xHi, yHi, vc.far}, {xLo, yHi, vc.far},
		}
		return f
	}

	tanHalf := math.Tan(vc.fov * 0.5)
	maxDim := math.Max(aspect, 1)
	shiftScale := 2 * tanHalf * maxDim
	sxLo := ndcXMin*tanHalf*aspect + vc.shiftX*shiftScale
	sxHi := ndcXMax*tanHalf*aspect + vc.shiftX*shiftScale
	syLo := ndcYMin*tanHalf + vc.shiftY*shiftScale
	syHi := ndcYMax*tanHalf + vc.shiftY*shiftScale
	f.planes = [6]frustumPlane64{
		{n: [3]float64{1, 0, -sxLo}, d: 0},
		{n: [3]float64{-1, 0, sxHi}, d: 0},
		{n: [3]float64{0, 1, -syLo}, d: 0},
		{n: [3]float64{0, -1, syHi}, d: 0},
		{n: [3]float64{0, 0, 1}, d: -vc.near},
		{n: [3]float64{0, 0, -1}, d: vc.far},
	}
	f.corners = [8][3]float64{
		{sxLo * vc.near, syLo * vc.near, vc.near},
		{sxHi * vc.near, syLo * vc.near, vc.near},
		{sxHi * vc.near, syHi * vc.near, vc.near},
		{sxLo * vc.near, syHi * vc.near, vc.near},
		{sxLo * vc.far, syLo * vc.far, vc.far},
		{sxHi * vc.far, syLo * vc.far, vc.far},
		{sxHi * vc.far, syHi * vc.far, vc.far},
		{sxLo * vc.far, syHi * vc.far, vc.far},
	}
	return f
}

func (f *marquee3DFrustum) pointInside(p [3]float64, eps float64) bool {
	if p[2] <= f.vc.near-eps || p[2] >= f.vc.far+eps {
		return false
	}
	for _, pl := range f.planes {
		if dot64(pl.n, p)+pl.d < -eps {
			return false
		}
	}
	return true
}

func (f *marquee3DFrustum) segmentIntersects(a, b [3]float64) bool {
	t0, t1 := 0.0, 1.0
	dir := sub64(b, a)
	for _, pl := range f.planes {
		num := dot64(pl.n, a) + pl.d
		den := dot64(pl.n, dir)
		if math.Abs(den) < 1e-12 {
			if num < -1e-7 {
				return false
			}
			continue
		}
		t := -num / den
		if den > 0 {
			if t > t0 {
				t0 = t
			}
		} else {
			if t < t1 {
				t1 = t
			}
		}
		if t0 > t1+1e-7 {
			return false
		}
	}
	return t0 <= t1+1e-7
}

func (f *marquee3DFrustum) matchBox(worldCorners [8][3]float32, mode MarqueeMode) bool {
	var cc [8][3]float64
	for i := range 8 {
		cc[i] = toCamera64(vec64(worldCorners[i]), f.vc.eye, f.vc.right, f.vc.up, f.vc.forward)
	}
	const eps = 1e-5
	if mode == MarqueeEnclose {
		for i := range 8 {
			if !f.pointInside(cc[i], eps) {
				return false
			}
		}
		return true
	}

	// Touch mode: exact convex OBB vs frustum intersection.
	// 1. Quick reject against all 6 frustum planes (rejects anything behind camera or outside rect).
	for _, pl := range f.planes {
		allOut := true
		for i := range 8 {
			if dot64(pl.n, cc[i])+pl.d >= -eps {
				allOut = false
				break
			}
		}
		if allOut {
			return false
		}
	}

	// 2. Quick accept if any OBB corner lies inside the marquee sub-frustum.
	for i := range 8 {
		if f.pointInside(cc[i], eps) {
			return true
		}
	}

	// 3. Separating-axis reject along the OBB's 3 face normals.
	eX := sub64(cc[1], cc[0])
	eY := sub64(cc[3], cc[0])
	eZ := sub64(cc[4], cc[0])
	axes := [3][3]float64{cross64(eY, eZ), cross64(eZ, eX), cross64(eX, eY)}
	for _, ax := range axes {
		if len64(ax) < 1e-9 {
			continue
		}
		oMin, oMax := dot64(cc[0], ax), dot64(cc[0], ax)
		for i := 1; i < 8; i++ {
			v := dot64(cc[i], ax)
			oMin = min(oMin, v)
			oMax = max(oMax, v)
		}
		fMin, fMax := dot64(f.corners[0], ax), dot64(f.corners[0], ax)
		for i := 1; i < 8; i++ {
			v := dot64(f.corners[i], ax)
			fMin = min(fMin, v)
			fMax = max(fMax, v)
		}
		if fMax < oMin-eps || fMin > oMax+eps {
			return false
		}
	}

	// 4. Accept if any of the 12 OBB edges intersects the frustum.
	for _, edge := range boxEdges3D {
		if f.segmentIntersects(cc[edge[0]], cc[edge[1]]) {
			return true
		}
	}

	// 5. Accept if any frustum corner ray (or center ray) pierces the OBB within [near, far].
	// Use OBB local slabs by intersecting rays against the camera-space OBB face slabs.
	rayPts := [5][2]float32{
		{(f.minX + f.maxX) * 0.5, (f.minY + f.maxY) * 0.5},
		{f.minX, f.minY},
		{f.maxX, f.minY},
		{f.maxX, f.maxY},
		{f.minX, f.maxY},
	}
	for _, rp := range rayPts {
		roW, rdW := f.vc.screenRay(rp[0], rp[1], f.w, f.h)
		ro := toCamera64(vec64(roW), f.vc.eye, f.vc.right, f.vc.up, f.vc.forward)
		rd := [3]float64{
			dot64(vec64(rdW), f.vc.right),
			dot64(vec64(rdW), f.vc.up),
			dot64(vec64(rdW), f.vc.forward),
		}
		tMin, tMax := 0.0, math.Inf(1)
		hit := true
		for _, ax := range axes {
			if len64(ax) < 1e-9 {
				continue
			}
			oMin, oMax := dot64(cc[0], ax), dot64(cc[0], ax)
			for i := 1; i < 8; i++ {
				v := dot64(cc[i], ax)
				oMin = min(oMin, v)
				oMax = max(oMax, v)
			}
			oProj := dot64(ro, ax)
			dProj := dot64(rd, ax)
			if math.Abs(dProj) < 1e-9 {
				if oProj < oMin-eps || oProj > oMax+eps {
					hit = false
					break
				}
				continue
			}
			tA := (oMin - oProj) / dProj
			tB := (oMax - oProj) / dProj
			if tA > tB {
				tA, tB = tB, tA
			}
			tMin = max(tMin, tA)
			tMax = min(tMax, tB)
			if tMax < tMin-eps {
				hit = false
				break
			}
		}
		if hit && tMax >= 0 {
			pEnter := add64(ro, scale64(rd, max(tMin, 0)))
			pExit := add64(ro, scale64(rd, tMax))
			zEnter := min(pEnter[2], pExit[2])
			zExit := max(pEnter[2], pExit[2])
			if zExit >= f.vc.near-eps && zEnter <= f.vc.far+eps {
				return true
			}
		}
	}
	return false
}

// marqueeHitObjects3D returns IDs of all visible, unlocked 3D objects intersecting (or enclosed by)
// the viewport rectangle (x0, y0)-(x1, y1) across perspective and orthographic cameras.
func (e *Editor) marqueeHitObjects3D(x0, y0, x1, y1, w, h float32, mode MarqueeMode) []string {
	doc := e.resolvedDoc()
	if doc == nil {
		return nil
	}
	e.scene3D()
	vc := e.activeView3DCam(w, h)
	frustum := buildMarquee3DFrustum(vc, x0, y0, x1, y1, w, h)

	var hits []string
	for li := range doc.Layers {
		layer := &doc.Layers[li]
		if !layer.IsVisible() || layer.EffectiveSpace() == sceneformat.SpaceScreen || e.layerLocked[layer.Name] {
			continue
		}
		var walk func(objs []sceneformat.ObjectDoc, parent aff3)
		walk = func(objs []sceneformat.ObjectDoc, parent aff3) {
			for oi := range objs {
				o := &objs[oi]
				if e.hidden[o.ID] || e.locked[o.ID] {
					continue
				}
				posed := e.posed3D(o)
				corners := e.objectCorners3DUnder(posed, parent)
				if frustum.matchBox(corners, mode) && !slices.Contains(hits, o.ID) {
					hits = append(hits, o.ID)
				}
				walk(o.Children, parent.mul(local3(posed)))
			}
		}
		walk(layer.Objects, ident3)
	}
	return hits
}

func (e *Editor) drawMarquee3DOverlay(d *core.Drawing) {
	if e == nil || !e.marquee3D.active || e.marquee3D.pane != e.drawingPane3D {
		return
	}
	r, ok := e.Marquee3DRect()
	if !ok {
		return
	}
	w, h := r.X1-r.X0, r.Y1-r.Y0
	if w <= 0 && h <= 0 {
		return
	}
	spec := e.Palette(nil)
	d.Save()
	d.SetFillColor(ui.Alpha(spec.Accent.Fg, 0.14))
	d.FillRect(r.X0, r.Y0, w, h)
	d.SetStrokeColor(spec.Accent.Edge).SetLineWidth(1.5)
	if r.Mode == MarqueeTouch {
		d.SetLineDash(5, 3)
	}
	d.StrokeRect(r.X0, r.Y0, w, h)
	d.Restore()
}

// --- Drop-to-Ground 3D ---

func rawAABBOfCorners3D(corners [8][3]float32) (boxMin, boxMax [3]float32) {
	boxMin = corners[0]
	boxMax = corners[0]
	for i := 1; i < 8; i++ {
		for axis := range 3 {
			boxMin[axis] = min(boxMin[axis], corners[i][axis])
			boxMax[axis] = max(boxMax[axis], corners[i][axis])
		}
	}
	return boxMin, boxMax
}

func mat3MulVec(m mat3, v [3]float64) [3]float64 {
	return [3]float64{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

// shortestArcMat3 returns the rotation matrix rotating unit vector from onto unit vector to
// along the shortest arc.
func shortestArcMat3(from, to [3]float64) mat3 {
	f := normalize64(from)
	t := normalize64(to)
	if len64(f) < 1e-9 || len64(t) < 1e-9 {
		return identMat3
	}
	d := clamp64(dot64(f, t), -1, 1)
	if d >= 1-1e-7 {
		return identMat3
	}
	if d <= -1+1e-7 {
		axis := cross64(f, [3]float64{1, 0, 0})
		if len64(axis) < 1e-6 {
			axis = cross64(f, [3]float64{0, 0, 1})
		}
		return mat3FromAxisAngle(axis, math.Pi)
	}
	axis := normalize64(cross64(f, t))
	return mat3FromAxisAngle(axis, math.Acos(d))
}

func (e *Editor) objectHiddenInScene3D(id string) bool {
	if e == nil || id == "" {
		return true
	}
	_, layerName := e.FindResolvedObject(id)
	if layerName != "" && e.Doc != nil {
		if li := e.layerIndex(layerName); li >= 0 {
			layer := &e.Doc.Layers[li]
			if !layer.IsVisible() || layer.EffectiveSpace() == sceneformat.SpaceScreen {
				return true
			}
		}
	}
	for _, anc := range e.resolvedObjectPath(id) {
		if e.hidden[anc.ID] {
			return true
		}
	}
	return false
}

func (e *Editor) objectInExcludedSet3D(owner string, exclude map[string]bool) bool {
	if exclude[owner] {
		return true
	}
	for _, anc := range e.resolvedObjectPath(owner) {
		if exclude[anc.ID] {
			return true
		}
	}
	return false
}

// rayGround3D casts a ray from orig along dir against visible scene 3D geometry and terrains,
// excluding any object (or descendant) in exclude and any hidden object/layer, while allowing locked
// visible surfaces (such as a locked floor or terrain) to catch dropped objects.
func (e *Editor) rayGround3D(s *scene3DState, orig, dir [3]float64, exclude map[string]bool) (point, normal [3]float64, ok bool) {
	dirNorm := normalize64(dir)
	if len64(dirNorm) < 1e-9 {
		return [3]float64{}, [3]float64{}, false
	}
	bestDist := math.Inf(1)
	var bestPt, bestN [3]float64
	found := false

	if s != nil && s.world != nil {
		ray := math3d.Ray{
			Origin: math3d.Vec3{X: float32(orig[0]), Y: float32(orig[1]), Z: float32(orig[2])},
			Dir:    math3d.Vec3{X: float32(dirNorm[0]), Y: float32(dirNorm[1]), Z: float32(dirNorm[2])},
		}
		for _, hit := range s.world.Raycast(ray, math.MaxUint32) {
			var objID string
			if d, isDraw := scene3d.AttachmentAs[*scenemodel.Drawable](hit.Node, scenemodel.AttachmentKey); isDraw {
				objID = d.Object
			} else if tr, isTerr := scene3d.AttachmentAs[*scenemodel.Terrain](hit.Node, scenemodel.TerrainAttachmentKey); isTerr {
				objID = tr.Object
			} else {
				continue
			}
			owner := e.docObjectFor(objID)
			if owner == "" || e.objectInExcludedSet3D(owner, exclude) || e.objectHiddenInScene3D(owner) {
				continue
			}
			pt := [3]float64{float64(hit.Point.X), float64(hit.Point.Y), float64(hit.Point.Z)}
			dist := dot64(sub64(pt, orig), dirNorm)
			if dist < -1e-5 {
				continue
			}
			n := normalize64([3]float64{float64(hit.Normal.X), float64(hit.Normal.Y), float64(hit.Normal.Z)})
			if len64(n) < 1e-9 {
				n = [3]float64{0, 1, 0}
			}
			if n[1] < 0 {
				n = scale64(n, -1)
			}
			if dist < bestDist {
				bestDist = dist
				bestPt = pt
				bestN = n
				found = true
			}
			break
		}
	}
	if e.terrain != nil && e.terrain.hm != nil {
		terrObjID := e.terrain.objectID
		if terrObjID == "" && s != nil && s.built != nil {
			for _, bt := range s.built.TerrainList {
				if bt != nil && e.terrainStateMatchesSceneTerrain(e.terrain, bt) {
					terrObjID = e.docObjectFor(bt.Object)
					break
				}
			}
		}
		terrExcluded := terrObjID != "" &&
			(e.objectInExcludedSet3D(terrObjID, exclude) || e.objectHiddenInScene3D(terrObjID))
		if !terrExcluded {
			localRay := math3d.Ray{
				Origin: math3d.Vec3{X: float32(orig[0]), Y: float32(orig[1]), Z: float32(orig[2])},
				Dir:    math3d.Vec3{X: float32(dirNorm[0]), Y: float32(dirNorm[1]), Z: float32(dirNorm[2])},
			}
			worldMat := e.activeTerrainWorldMatrix()
			var inv math3d.Mat4
			hasTransform := worldMat != math3d.Mat4Identity()
			canCast := true
			if hasTransform {
				var invOK bool
				inv, invOK = worldMat.Inverse()
				if !invOK {
					canCast = false
				} else {
					lo := inv.TransformPoint(localRay.Origin)
					ld := inv.TransformDir(localRay.Dir)
					l := ld.Len()
					if l <= 1e-12 {
						canCast = false
					} else {
						localRay = math3d.Ray{Origin: lo, Dir: ld.Scale(1 / l)}
					}
				}
			}
			if canCast {
				if hit, hitOK := e.terrain.hm.Raycast(localRay, 50000); hitOK {
					wp := hit.Point
					wn := hit.Normal
					if wn.LenSq() < 1e-9 {
						wn = e.terrain.hm.NormalAt(hit.Point.X, hit.Point.Z)
					}
					if hasTransform {
						wp = worldMat.TransformPoint(wp)
						wn = inv.Transpose().TransformDir(wn)
					}
					pt := [3]float64{float64(wp.X), float64(wp.Y), float64(wp.Z)}
					dist := dot64(sub64(pt, orig), dirNorm)
					if dist >= -1e-5 && dist < bestDist {
						n := normalize64([3]float64{float64(wn.X), float64(wn.Y), float64(wn.Z)})
						if len64(n) < 1e-9 {
							n = [3]float64{0, 1, 0}
						}
						if n[1] < 0 {
							n = scale64(n, -1)
						}
						bestDist = dist
						bestPt = pt
						bestN = n
						found = true
					}
				}
			}
		}
	}
	return bestPt, bestN, found
}

// DropSelectedToGround3D aligns each draggable selected 3D object's bottom bounding box onto the
// surface directly beneath it (terrain, mesh, or floor — excluding all selected objects and their
// descendants from the raycast, falling back to PlaceHeight3D when no surface lies below).
// When alignNormal is true, each object's +Y axis is also aligned to the hit surface normal.
// All changes commit as a single undoable History step.
func (e *Editor) DropSelectedToGround3D(alignNormal bool) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: no scene open")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	draggable := e.draggableSelectedIDs()
	if len(draggable) == 0 {
		return errors.New("editor: no movable 3D object selected")
	}
	for _, id := range draggable {
		if err := e.checkAgentTouchLock(id); err != nil {
			return err
		}
	}
	e.CancelGizmoDrag3D()
	e.CancelVertexSnapDrag3D()

	exclude := make(map[string]bool, len(e.selectedIDs)+len(draggable))
	for _, id := range e.selectedIDs {
		exclude[id] = true
	}
	for _, id := range draggable {
		exclude[id] = true
	}

	s3 := e.scene3D()
	groundHeight := float64(e.PlaceHeight3D)
	if !isFiniteFloat32(e.PlaceHeight3D) {
		groundHeight = 0
	}

	type pendingDrop struct {
		id              string
		before          Transform3D
		after           Transform3D
		overrideInfo    ObjectOverrideInfo
		overrideOld     sceneformat.ObjectOverride
		overrideHadOld  bool
		overrideWasNil  bool
		overridePrevVer int
		afterOv         sceneformat.ObjectOverride
		hasAfter        bool
		nextVer         int
	}

	var changes []pendingDrop
	for _, id := range draggable {
		obj, _ := e.FindResolvedObject(id)
		if obj == nil || e.viewportFrozen(id) {
			continue
		}
		info := e.ObjectOverrideInfo(id)
		var (
			oldOv     sceneformat.ObjectOverride
			hadOld    bool
			wasNilMap bool
			prevVer   int
		)
		if info.Origin != ObjectLocal {
			if e.BuildErr != nil {
				return e.BuildErr
			}
			var ok bool
			oldOv, hadOld, wasNilMap, ok = e.currentOverrideFor(e.Doc, info)
			if !ok {
				continue
			}
			prevVer = e.Doc.Version
		}

		parentWorld := e.parentWorld3D(id)
		parentInv, ok := parentWorld.invert()
		if !ok {
			continue
		}
		parentRot := e.parentRotation3D(id, parentWorld)
		before := captureTransform3D(obj)
		after := before

		corners := e.objectCorners3DUnder(obj, parentWorld)
		rawMin, rawMax := rawAABBOfCorners3D(corners)
		cx := float64(rawMin[0]+rawMax[0]) * 0.5
		cy := float64(rawMin[1]+rawMax[1]) * 0.5
		cz := float64(rawMin[2]+rawMax[2]) * 0.5
		rayOrig := [3]float64{cx, max(cy, float64(rawMin[1])+0.05), cz}

		hitPt, hitN, hit := e.rayGround3D(s3, rayOrig, [3]float64{0, -1, 0}, exclude)
		if !hit {
			hitPt = [3]float64{cx, groundHeight, cz}
			hitN = [3]float64{0, 1, 0}
		}

		if alignNormal {
			rStart := mat3Mul(parentRot, mat3FromEulerXYZ(float64(before.RotX), float64(before.RotY), float64(before.RotZ)))
			curUp := mat3MulVec(rStart, [3]float64{0, 1, 0})
			rDelta := shortestArcMat3(curUp, hitN)
			rWorld := mat3Mul(rDelta, rStart)
			rLocal := mat3Mul(mat3Transpose(parentRot), rWorld)
			rx, ry, rz := eulerXYZFromMat3(rLocal)
			if isFiniteFloat32(float32(rx)) && isFiniteFloat32(float32(ry)) && isFiniteFloat32(float32(rz)) {
				after.RotX, after.RotY, after.RotZ = float32(rx), float32(ry), float32(rz)
			}
		}

		// Measure oriented corners at the (possibly normal-aligned) rotation to seat the bottom cleanly.
		probe := *obj
		applyTransform3D(&probe, after)
		rotCorners := e.objectCorners3DUnder(&probe, parentWorld)
		var worldDelta [3]float64
		if alignNormal {
			rotMin, rotMax := rawAABBOfCorners3D(rotCorners)
			rotCenter := [3]float64{
				float64(rotMin[0]+rotMax[0]) * 0.5,
				float64(rotMin[1]+rotMax[1]) * 0.5,
				float64(rotMin[2]+rotMax[2]) * 0.5,
			}
			minProj := math.Inf(1)
			for i := range 8 {
				rel := sub64(vec64(rotCorners[i]), rotCenter)
				minProj = min(minProj, dot64(rel, hitN))
			}
			targetCenter := add64(hitPt, scale64(hitN, -minProj))
			worldDelta = sub64(targetCenter, rotCenter)
		} else {
			rotMin, _ := rawAABBOfCorners3D(rotCorners)
			worldDelta = [3]float64{0, hitPt[1] - float64(rotMin[1]), 0}
		}

		localDelta := parentInv.vector(worldDelta)
		nx := before.X + float32(localDelta[0])
		ny := before.Y + float32(localDelta[1])
		nz := before.PosZ + float32(localDelta[2])
		if !isFiniteFloat32(nx) || !isFiniteFloat32(ny) || !isFiniteFloat32(nz) {
			continue
		}
		after.X, after.Y, after.PosZ = nx, ny, nz
		if equalTransform3D(before, after) {
			continue
		}

		p := pendingDrop{
			id:              id,
			before:          before,
			after:           after,
			overrideInfo:    info,
			overrideOld:     oldOv,
			overrideHadOld:  hadOld,
			overrideWasNil:  wasNilMap,
			overridePrevVer: prevVer,
		}
		if info.Origin != ObjectLocal {
			mode := Gizmo3DTranslate
			if alignNormal {
				mode = Gizmo3DRotate
			}
			p.afterOv = applyTransform3DOverride(oldOv, mode, Axis3DAll, before, after)
			p.hasAfter = !isEmptyObjectOverride(p.afterOv)
			p.nextVer = prevVer
			if p.hasAfter && p.nextVer < 2 {
				p.nextVer = 2
			}
			if hadOld == p.hasAfter && reflect.DeepEqual(oldOv, p.afterOv) {
				continue
			}
		}
		changes = append(changes, p)
	}

	if len(changes) == 0 {
		return nil
	}

	candidate := e.Doc.Clone()
	for _, p := range changes {
		if p.overrideInfo.Origin != ObjectLocal {
			if p.hasAfter && candidate.Version < p.nextVer {
				candidate.Version = p.nextVer
			}
			setOverrideOnDoc(candidate, p.overrideInfo, p.afterOv, p.hasAfter, p.overrideWasNil)
		} else if loc := locateObject(candidate, p.id); loc.obj != nil {
			applyTransform3D(loc.obj, p.after)
		}
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}

	label := "Drop to Ground"
	if alignNormal {
		label = "Drop to Ground (Align)"
	}
	if len(changes) == 1 {
		p := changes[0]
		if p.overrideInfo.Origin != ObjectLocal {
			e.History.Execute(&objectOverrideCmd{
				ed:          e,
				info:        p.overrideInfo,
				label:       label + " " + p.id,
				oldOv:       p.overrideOld,
				hadOld:      p.overrideHadOld,
				wasNilMap:   p.overrideWasNil,
				newOv:       p.afterOv,
				hasNew:      p.hasAfter,
				prevVersion: p.overridePrevVer,
				nextVersion: p.nextVer,
			})
		} else {
			e.History.Execute(&transform3DCmd{
				ed:     e,
				id:     p.id,
				label:  label + " " + p.id,
				before: p.before,
				after:  p.after,
			})
		}
		return nil
	}

	return e.History.Group(fmt.Sprintf("%s (%d objects)", label, len(changes)), func() error {
		for _, p := range changes {
			if p.overrideInfo.Origin != ObjectLocal {
				e.History.Execute(&objectOverrideCmd{
					ed:          e,
					info:        p.overrideInfo,
					label:       label + " " + p.id,
					oldOv:       p.overrideOld,
					hadOld:      p.overrideHadOld,
					wasNilMap:   p.overrideWasNil,
					newOv:       p.afterOv,
					hasNew:      p.hasAfter,
					prevVersion: p.overridePrevVer,
					nextVersion: p.nextVer,
				})
				continue
			}
			e.History.Execute(&transform3DCmd{
				ed:     e,
				id:     p.id,
				label:  label + " " + p.id,
				before: p.before,
				after:  p.after,
			})
		}
		return nil
	})
}

// --- 3D Vertex & Surface Snapping ---

const (
	maxObjectVertices3DSample = 4096
	vertexSnapPickRadiusPx    = 48.0
)

// SetSnapVertex toggles persistent 3D vertex snapping mode.
func (e *Editor) SetSnapVertex(on bool) {
	if e == nil || e.SnapVertex == on {
		return
	}
	e.SnapVertex = on
	e.persistSnapToSettings()
	e.notify()
}

// SetVertexSnapHold sets whether temporary vertex snap (such as holding V in 3D) is active.
func (e *Editor) SetVertexSnapHold(held bool) {
	if e == nil || e.vertexSnapHold == held {
		return
	}
	e.vertexSnapHold = held
	e.notify()
}

// VertexSnapHold reports whether temporary vertex snap hold is currently active.
func (e *Editor) VertexSnapHold() bool {
	return e != nil && e.vertexSnapHold
}

// VertexSnapActive reports whether 3D vertex snapping is enabled (either toggled via SnapVertex or held via V).
func (e *Editor) VertexSnapActive() bool {
	return e != nil && (e.SnapVertex || e.vertexSnapHold)
}

// VertexSnapDragging3D reports whether an interactive 3D vertex-snap drag is currently in progress.
func (e *Editor) VertexSnapDragging3D() bool {
	return e != nil && e.drag3D.kind == drag3DVertexSnap
}

// VertexSnapPreview3D returns the active grabbed source vertex and current snapped target point
// in world space while a vertex-snap drag is in progress.
func (e *Editor) VertexSnapPreview3D() (source, target [3]float32, hasTarget bool) {
	if e == nil || e.drag3D.kind != drag3DVertexSnap {
		return [3]float32{}, [3]float32{}, false
	}
	return vec32(e.drag3D.vertexSourceWorld), vec32(e.drag3D.vertexTargetWorld), e.drag3D.vertexHasTarget
}

func (e *Editor) indexDrawablesByObject3D(s3 *scene3DState) map[string][]*scenemodel.Drawable {
	if s3 == nil || s3.built == nil || len(s3.built.Drawables) == 0 {
		return nil
	}
	byObj := make(map[string][]*scenemodel.Drawable, len(s3.built.Drawables))
	for _, dr := range s3.built.Drawables {
		if dr == nil || dr.Node == nil || dr.LODLevel() > 0 {
			continue
		}
		owner := e.docObjectFor(dr.Object)
		if owner == "" {
			continue
		}
		byObj[owner] = append(byObj[owner], dr)
	}
	return byObj
}

func worldVerticesFromDrawables3D(drawables []*scenemodel.Drawable) [][3]float32 {
	total := 0
	for _, dr := range drawables {
		for pi := range dr.Parts {
			total += len(dr.Parts[pi].Mesh.Positions)
		}
	}
	if total == 0 {
		return nil
	}
	stride := 1
	if total > maxObjectVertices3DSample {
		stride = (total + maxObjectVertices3DSample - 1) / maxObjectVertices3DSample
	}
	out := make([][3]float32, 0, min(total, maxObjectVertices3DSample))
	idx := 0
	for _, dr := range drawables {
		m := dr.Node.WorldMatrix()
		for pi := range dr.Parts {
			for _, v := range dr.Parts[pi].Mesh.Positions {
				if idx%stride == 0 {
					wp := m.TransformPoint(v)
					if isFiniteVec3(wp) {
						out = append(out, [3]float32{wp.X, wp.Y, wp.Z})
					}
				}
				idx++
			}
		}
	}
	return out
}

// ObjectWorldVertices3D returns world-space snap vertices for object id: the vertices of its
// built 3D mesh/model drawables (stride-sampled when very dense), falling back to the 8 world-space
// oriented bounding-box corners when the object has no built mesh.
func (e *Editor) ObjectWorldVertices3D(id string) [][3]float32 {
	if e == nil || id == "" {
		return nil
	}
	s3 := e.scene3D()
	if s3 != nil && s3.built != nil {
		var drawables []*scenemodel.Drawable
		for _, dr := range s3.built.Drawables {
			if dr != nil && dr.Node != nil && dr.LODLevel() == 0 && e.docObjectFor(dr.Object) == id {
				drawables = append(drawables, dr)
			}
		}
		if out := worldVerticesFromDrawables3D(drawables); len(out) > 0 {
			return out
		}
	}
	obj, _ := e.FindResolvedObject(id)
	if obj == nil {
		return nil
	}
	corners := e.ObjectCorners3D(obj)
	out := make([][3]float32, 8)
	copy(out, corners[:])
	return out
}

func (e *Editor) nearestSourceVertex3D(ids []string, sx, sy, w, h float32) ([3]float64, bool) {
	s3 := e.scene3D()
	byObj := e.indexDrawablesByObject3D(s3)
	vc := e.activeView3DCam(w, h)
	bestDist := math.Inf(1)
	bestDepth := math.Inf(1)
	var best [3]float64
	found := false
	for _, id := range ids {
		verts := worldVerticesFromDrawables3D(byObj[id])
		if len(verts) == 0 {
			if obj, _ := e.FindResolvedObject(id); obj != nil {
				corners := e.ObjectCorners3D(obj)
				verts = corners[:]
			}
		}
		for _, v := range verts {
			px, py, depth, vis := vc.project(v, w, h)
			if !vis {
				continue
			}
			d := math.Hypot(float64(px-sx), float64(py-sy))
			if d < bestDist-1e-3 || (math.Abs(d-bestDist) <= 1e-3 && float64(depth) < bestDepth) {
				bestDist = d
				bestDepth = float64(depth)
				best = vec64(v)
				found = true
			}
		}
	}
	if !found && len(ids) > 0 {
		if obj, _ := e.FindResolvedObject(ids[0]); obj != nil {
			return vec64(e.worldPosition3D(obj)), true
		}
	}
	return best, found
}

func (e *Editor) nearestTargetSnap3D(exclude map[string]bool, sx, sy, w, h float32) (target [3]float64, isSurface, ok bool) {
	doc := e.resolvedDoc()
	if doc == nil {
		return [3]float64{}, false, false
	}
	s3 := e.scene3D()
	byObj := e.indexDrawablesByObject3D(s3)
	vc := e.activeView3DCam(w, h)

	bestDist := vertexSnapPickRadiusPx
	bestDepth := math.Inf(1)
	var best [3]float64
	foundVertex := false

	for li := range doc.Layers {
		layer := &doc.Layers[li]
		if !layer.IsVisible() || layer.EffectiveSpace() == sceneformat.SpaceScreen {
			continue
		}
		var walk func(objs []sceneformat.ObjectDoc, parent aff3)
		walk = func(objs []sceneformat.ObjectDoc, parent aff3) {
			for oi := range objs {
				o := &objs[oi]
				if e.hidden[o.ID] {
					continue
				}
				posed := e.posed3D(o)
				if !e.objectInExcludedSet3D(o.ID, exclude) {
					corners := e.objectCorners3DUnder(posed, parent)
					// Screen-AABB pre-cull: skip objects whose projected OBB cannot enter the active pick radius.
					visCount := 0
					minSX, maxSX := math.Inf(1), math.Inf(-1)
					minSY, maxSY := math.Inf(1), math.Inf(-1)
					for ci := range 8 {
						px, py, _, vis := vc.project(corners[ci], w, h)
						if vis {
							visCount++
							minSX = min(minSX, float64(px))
							maxSX = max(maxSX, float64(px))
							minSY = min(minSY, float64(py))
							maxSY = max(maxSY, float64(py))
						}
					}
					cull := visCount == 0
					if visCount == 8 {
						if maxSX < float64(sx)-bestDist || minSX > float64(sx)+bestDist ||
							maxSY < float64(sy)-bestDist || minSY > float64(sy)+bestDist {
							cull = true
						}
					}
					if !cull {
						verts := worldVerticesFromDrawables3D(byObj[o.ID])
						if len(verts) == 0 {
							verts = corners[:]
						}
						for _, v := range verts {
							px, py, depth, vis := vc.project(v, w, h)
							if !vis {
								continue
							}
							d := math.Hypot(float64(px-sx), float64(py-sy))
							if d <= bestDist+1e-3 && (!foundVertex || d < bestDist-1e-3 || (math.Abs(d-bestDist) <= 1e-3 && float64(depth) < bestDepth)) {
								if d < bestDist {
									bestDist = d
								}
								bestDepth = float64(depth)
								best = vec64(v)
								foundVertex = true
							}
						}
					}
				}
				walk(o.Children, parent.mul(local3(posed)))
			}
		}
		walk(layer.Objects, ident3)
	}
	if foundVertex {
		return best, false, true
	}

	// Surface fallback: raycast onto visible non-excluded 3D geometry/terrain under (sx, sy).
	orig32, dir32 := vc.screenRay(sx, sy, w, h)
	if pt, _, hit := e.rayGround3D(s3, vec64(orig32), vec64(dir32), exclude); hit {
		return pt, true, true
	}
	return [3]float64{}, false, false
}

// BeginVertexSnapDrag3D begins an interactive 3D vertex/surface snap drag on the currently selected
// 3D object(s): the nearest mesh vertex (or AABB corner fallback) on the selected objects to (sx, sy)
// is grabbed and snapped onto target object vertices (or surfaces) during UpdateVertexSnapDrag3D.
func (e *Editor) BeginVertexSnapDrag3D(sx, sy, w, h float32) bool {
	if e.gizmo3DBlocked() || !(w > 0 && h > 0) || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) || !isFiniteFloat32(w) || !isFiniteFloat32(h) {
		return false
	}
	draggable := e.draggableSelectedIDs()
	if len(draggable) == 0 {
		return false
	}
	for _, id := range draggable {
		if err := e.checkAgentTouchLock(id); err != nil {
			e.report(err)
			return false
		}
	}
	srcVert, ok := e.nearestSourceVertex3D(draggable, sx, sy, w, h)
	if !ok {
		return false
	}

	targets := make([]drag3DTarget, 0, len(draggable))
	for _, id := range draggable {
		obj, _ := e.FindResolvedObject(id)
		if obj == nil || e.viewportFrozen(id) {
			continue
		}
		info := e.ObjectOverrideInfo(id)
		var (
			oldOv     sceneformat.ObjectOverride
			hadOld    bool
			wasNilMap bool
			prevVer   int
		)
		if info.Origin != ObjectLocal {
			if e.BuildErr != nil {
				e.report(e.BuildErr)
				return false
			}
			var ok bool
			oldOv, hadOld, wasNilMap, ok = e.currentOverrideFor(e.Doc, info)
			if !ok {
				continue
			}
			prevVer = e.Doc.Version
		}
		parentWorld := e.parentWorld3D(id)
		parentInv, ok := parentWorld.invert()
		if !ok {
			continue
		}
		targets = append(targets, drag3DTarget{
			id:              id,
			startTransform:  captureTransform3D(obj),
			startPos:        vec64(e.worldPosition3D(obj)),
			parentInv:       parentInv,
			parentRot:       e.parentRotation3D(id, parentWorld),
			overrideInfo:    info,
			overrideOld:     oldOv,
			overrideHadOld:  hadOld,
			overrideWasNil:  wasNilMap,
			overridePrevVer: prevVer,
		})
	}
	if len(targets) == 0 {
		return false
	}

	e.drag3D = drag3DState{
		kind:              drag3DVertexSnap,
		objectID:          e.SelectedID,
		targets:           targets,
		mode:              Gizmo3DTranslate,
		axis:              Axis3DAll,
		startSX:           sx,
		startSY:           sy,
		lastSX:            sx,
		lastSY:            sy,
		vpW:               w,
		vpH:               h,
		startPos:          srcVert,
		vertexSourceWorld: srcVert,
		deltaText:         "Vertex Snap",
	}
	e.notify()
	return true
}

// UpdateVertexSnapDrag3D updates an active 3D vertex/surface snap drag, moving the selected object(s)
// live so the grabbed source vertex aligns with the nearest target vertex or surface under (sx, sy).
func (e *Editor) UpdateVertexSnapDrag3D(sx, sy float32) {
	if e == nil || e.playing || e.drag3D.kind != drag3DVertexSnap || !isFiniteFloat32(sx) || !isFiniteFloat32(sy) {
		return
	}
	st := &e.drag3D
	exclude := make(map[string]bool, len(st.targets)+len(e.selectedIDs))
	for _, t := range st.targets {
		exclude[t.id] = true
	}
	for _, id := range e.selectedIDs {
		exclude[id] = true
	}

	targetPt, isSurface, ok := e.nearestTargetSnap3D(exclude, sx, sy, st.vpW, st.vpH)
	if !ok {
		st.vertexHasTarget = false
		st.lastSX, st.lastSY = sx, sy
		e.notify()
		return
	}

	worldDelta := sub64(targetPt, st.vertexSourceWorld)
	if !isFinite3F64(worldDelta) {
		return
	}

	objs := make([]*sceneformat.ObjectDoc, len(st.targets))
	nexts := make([]Transform3D, len(st.targets))
	for i, t := range st.targets {
		obj, _ := e.FindResolvedObject(t.id)
		if obj == nil {
			e.drag3D = drag3DState{}
			return
		}
		objs[i] = obj
		local := t.parentInv.vector(worldDelta)
		tr := t.startTransform
		tr.X += float32(local[0])
		tr.Y += float32(local[1])
		tr.PosZ += float32(local[2])
		if !isFiniteFloat32(tr.X) || !isFiniteFloat32(tr.Y) || !isFiniteFloat32(tr.PosZ) {
			return
		}
		nexts[i] = tr
	}

	for i, obj := range objs {
		t := st.targets[i]
		if t.overrideInfo.Origin != ObjectLocal {
			nextOv := applyTransform3DOverride(t.overrideOld, Gizmo3DTranslate, Axis3DAll, t.startTransform, nexts[i])
			if e.Doc.Version < 2 && !isEmptyObjectOverride(nextOv) {
				e.Doc.Version = 2
			}
			setOverrideOnDoc(e.Doc, t.overrideInfo, nextOv, !isEmptyObjectOverride(nextOv), t.overrideWasNil)
		} else {
			applyTransform3D(obj, nexts[i])
		}
	}

	st.vertexTargetWorld = targetPt
	st.vertexHasTarget = true
	st.vertexTargetIsSurface = isSurface
	if isSurface {
		st.deltaText = fmt.Sprintf("Surface Snap: dx %+.2f, dy %+.2f, dz %+.2f", cleanZero64(worldDelta[0]), cleanZero64(worldDelta[1]), cleanZero64(worldDelta[2]))
	} else {
		st.deltaText = fmt.Sprintf("Vertex Snap: dx %+.2f, dy %+.2f, dz %+.2f", cleanZero64(worldDelta[0]), cleanZero64(worldDelta[1]), cleanZero64(worldDelta[2]))
	}
	st.lastSX, st.lastSY = sx, sy
	e.Rebuild()
	e.notify()
}

// EndVertexSnapDrag3D finishes an active 3D vertex-snap drag and commits all moved objects as a single
// undoable step in History. Returns true if any transform change was committed.
func (e *Editor) EndVertexSnapDrag3D() bool {
	if e == nil || e.drag3D.kind != drag3DVertexSnap {
		return false
	}
	st := e.drag3D
	e.drag3D = drag3DState{}
	defer e.resumeAutoSaveAfterInteraction()

	type pending struct {
		target   drag3DTarget
		obj      *sceneformat.ObjectDoc
		after    Transform3D
		afterOv  sceneformat.ObjectOverride
		hasAfter bool
		nextVer  int
	}
	var changed []pending
	for _, t := range st.targets {
		if t.overrideInfo.Origin != ObjectLocal {
			afterOv, hasAfter, _, ok := e.currentOverrideFor(e.Doc, t.overrideInfo)
			e.Doc.Version = t.overridePrevVer
			setOverrideOnDoc(e.Doc, t.overrideInfo, t.overrideOld, t.overrideHadOld, t.overrideWasNil)
			if ok && !(t.overrideHadOld == hasAfter && reflect.DeepEqual(t.overrideOld, afterOv)) {
				nextVer := t.overridePrevVer
				if hasAfter && nextVer < 2 {
					nextVer = 2
				}
				changed = append(changed, pending{target: t, afterOv: afterOv, hasAfter: hasAfter, nextVer: nextVer})
			}
			continue
		}
		obj, _, _ := e.FindObject(t.id)
		if obj == nil {
			continue
		}
		after := captureTransform3D(obj)
		if !equalTransform3D(t.startTransform, after) {
			changed = append(changed, pending{target: t, obj: obj, after: after})
		}
	}
	if len(changed) == 0 {
		e.Rebuild()
		e.notify()
		return false
	}
	for _, p := range changed {
		if p.target.overrideInfo.Origin == ObjectLocal {
			applyTransform3D(p.obj, p.target.startTransform)
		}
	}
	candidate := e.Doc.Clone()
	for _, p := range changed {
		if p.target.overrideInfo.Origin != ObjectLocal {
			if p.hasAfter && candidate.Version < p.nextVer {
				candidate.Version = p.nextVer
			}
			setOverrideOnDoc(candidate, p.target.overrideInfo, p.afterOv, p.hasAfter, p.target.overrideWasNil)
		} else if loc := locateObject(candidate, p.target.id); loc.obj != nil {
			applyTransform3D(loc.obj, p.after)
		}
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		e.Rebuild()
		e.notify()
		return false
	}

	label := "Vertex Snap"
	if st.vertexTargetIsSurface {
		label = "Surface Snap"
	}
	if len(changed) == 1 {
		p := changed[0]
		if p.target.overrideInfo.Origin != ObjectLocal {
			e.History.Execute(&objectOverrideCmd{
				ed:          e,
				info:        p.target.overrideInfo,
				label:       label + " " + p.target.id,
				oldOv:       p.target.overrideOld,
				hadOld:      p.target.overrideHadOld,
				wasNilMap:   p.target.overrideWasNil,
				newOv:       p.afterOv,
				hasNew:      p.hasAfter,
				prevVersion: p.target.overridePrevVer,
				nextVersion: p.nextVer,
			})
		} else {
			e.History.Execute(&transform3DCmd{
				ed:     e,
				id:     p.target.id,
				label:  label + " " + p.target.id,
				before: p.target.startTransform,
				after:  p.after,
			})
		}
		return true
	}
	_ = e.History.Group(fmt.Sprintf("%s (%d objects)", label, len(changed)), func() error {
		for _, p := range changed {
			if p.target.overrideInfo.Origin != ObjectLocal {
				e.History.Execute(&objectOverrideCmd{
					ed:          e,
					info:        p.target.overrideInfo,
					label:       label + " " + p.target.id,
					oldOv:       p.target.overrideOld,
					hadOld:      p.target.overrideHadOld,
					wasNilMap:   p.target.overrideWasNil,
					newOv:       p.afterOv,
					hasNew:      p.hasAfter,
					prevVersion: p.target.overridePrevVer,
					nextVersion: p.nextVer,
				})
				continue
			}
			e.History.Execute(&transform3DCmd{
				ed:     e,
				id:     p.target.id,
				label:  label + " " + p.target.id,
				before: p.target.startTransform,
				after:  p.after,
			})
		}
		return nil
	})
	return true
}

// CancelVertexSnapDrag3D aborts an active 3D vertex-snap drag and restores pre-drag transforms.
func (e *Editor) CancelVertexSnapDrag3D() {
	if e == nil || e.drag3D.kind != drag3DVertexSnap {
		return
	}
	st := e.drag3D
	e.drag3D = drag3DState{}
	defer e.resumeAutoSaveAfterInteraction()
	restored := false
	for _, t := range st.targets {
		if t.overrideInfo.Origin != ObjectLocal {
			e.Doc.Version = t.overridePrevVer
			setOverrideOnDoc(e.Doc, t.overrideInfo, t.overrideOld, t.overrideHadOld, t.overrideWasNil)
			restored = true
			continue
		}
		if obj, _, _ := e.FindObject(t.id); obj != nil {
			applyTransform3D(obj, t.startTransform)
			restored = true
		}
	}
	if restored {
		e.Rebuild()
	}
	e.notify()
}

func (e *Editor) drawVertexSnapOverlay3D(d *core.Drawing, w, h float32) {
	if e == nil || e.drag3D.kind != drag3DVertexSnap {
		return
	}
	vc := e.activeView3DCam(w, h)
	spec := e.Palette(nil)
	src := vec32(e.drag3D.vertexSourceWorld)
	if e.drag3D.vertexHasTarget {
		tgt := vec32(e.drag3D.vertexTargetWorld)
		if x0, y0, x1, y1, vis := vc.projectSegment(src, tgt, w, h); vis {
			d.Save().SetStrokeColor(ui.Alpha(spec.Warning.Fg, 0.85)).SetLineWidth(1.5).SetLineDash(4, 3).
				BeginPath().MoveTo(x0, y0).LineTo(x1, y1).Stroke().Restore()
		}
		if tx, ty, _, vis := vc.project(tgt, w, h); vis {
			d.Save().SetStrokeColor(spec.Warning.Fg).SetLineWidth(2).
				BeginPath().Arc(tx, ty, 6, 0, float32(2*math.Pi), false).Stroke().Restore()
		}
	} else if sx, sy, _, vis := vc.project(src, w, h); vis {
		d.Save().SetStrokeColor(spec.Accent.Edge).SetLineWidth(2).
			BeginPath().Arc(sx, sy, 5, 0, float32(2*math.Pi), false).Stroke().Restore()
	}
}

// --- Persisted 3D Camera Bookmarks (1..9) ---

// SaveCameraBookmark3D saves the active 3D viewport camera into bookmark slot (1..9) for the open scene.
// Returns false if slot is out of range or the camera holds a non-finite value.
func (e *Editor) SaveCameraBookmark3D(slot int) bool {
	if e == nil || slot < 1 || slot > CameraBookmark3DCount {
		return false
	}
	cam := camera3DStateOf(e.Camera3D)
	if !cam.finite() {
		return false
	}
	if e.cameraBookmarks3D == nil {
		e.cameraBookmarks3D = make(map[int]OrbitCamera3D)
	}
	e.cameraBookmarks3D[slot] = e.Camera3D
	e.Status = fmt.Sprintf("Saved camera bookmark %d", slot)
	e.saveViewStateQuietly()
	e.notify()
	return true
}

// RecallCameraBookmark3D restores the 3D viewport camera saved in bookmark slot (1..9).
// Returns false if slot is out of range or empty.
func (e *Editor) RecallCameraBookmark3D(slot int) bool {
	if e == nil || slot < 1 || slot > CameraBookmark3DCount || e.cameraBookmarks3D == nil {
		return false
	}
	cam, ok := e.cameraBookmarks3D[slot]
	if !ok {
		return false
	}
	e.endCameraGestures3D()
	e.lookThroughCamera3D = false
	e.Camera3D = cam
	e.Status = fmt.Sprintf("Recalled camera bookmark %d", slot)
	e.notify()
	return true
}

// ClearCameraBookmark3D removes bookmark slot (1..9) for the open scene.
// Returns false if slot is out of range or already empty.
func (e *Editor) ClearCameraBookmark3D(slot int) bool {
	if e == nil || slot < 1 || slot > CameraBookmark3DCount || e.cameraBookmarks3D == nil {
		return false
	}
	if _, ok := e.cameraBookmarks3D[slot]; !ok {
		return false
	}
	delete(e.cameraBookmarks3D, slot)
	if len(e.cameraBookmarks3D) == 0 {
		e.cameraBookmarks3D = nil
	}
	e.Status = fmt.Sprintf("Cleared camera bookmark %d", slot)
	e.saveViewStateQuietly()
	e.notify()
	return true
}

// CameraBookmark3D returns the camera saved in bookmark slot (1..9) and whether the slot is populated.
func (e *Editor) CameraBookmark3D(slot int) (OrbitCamera3D, bool) {
	if e == nil || slot < 1 || slot > CameraBookmark3DCount || e.cameraBookmarks3D == nil {
		return OrbitCamera3D{}, false
	}
	cam, ok := e.cameraBookmarks3D[slot]
	return cam, ok
}

// CameraBookmarks3D returns a copy of all saved 3D camera bookmark slots (1..9) for the active scene.
func (e *Editor) CameraBookmarks3D() map[int]OrbitCamera3D {
	if e == nil || len(e.cameraBookmarks3D) == 0 {
		return nil
	}
	return maps.Clone(e.cameraBookmarks3D)
}
