package scene

import (
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
)

type screenViewport struct {
	vp *screen.Viewport
}

// HostOptions configures the reactive view host returned by Manager.View.
type HostOptions struct {
	// Class sets Tailwind CSS classes on the outer host container view.
	Class string
	// Style sets layout and appearance on the outer host container view. When Width or Height are unset, the missing dimension defaults to 100%. When Position is unset, it defaults to core.Relative.
	Style core.Style
	// StyleFunc optionally supplies reactive styles for the outer host container view.
	StyleFunc func() core.Style
	// Ref optionally attaches a core.Ref to the persistent interactive stage view (where Manager.Actions is attached). Call Ref.Focus once the host is mounted so focused key input reaches Manager.Actions; the stage persists across 2D and 3D scene switches, so focus and pointer lock survive them.
	Ref *core.Ref
	// TestID optionally sets core.View.TestID on the outer host container view.
	TestID string
	// StageTestID optionally sets core.View.TestID on the inner stage view that receives attached input events and hosts mounted scenes.
	StageTestID string
	// TransitionTestID optionally sets core.View.TestID on the top transition overlay canvas.
	TransitionTestID string
	// Label optionally sets core.View.Label on the outer host container view.
	Label string
	// CanvasElementsHidden hides the canvases the host draws 2D scenes on from assistive technology (aria-hidden on the web), for a game whose scene other views already describe, so they are not reported as unlabelled images. Children and the views of Controller.View scenes stay accessible. The transition overlay canvas is hidden either way, as it only repeats the scenes' pixels.
	CanvasElementsHidden bool
	// OnLayout optionally receives layout bounds changes of the outer host view.
	OnLayout func(core.Bounds)
	// Alpha optionally returns the interpolation fraction in [0, 1) for 2D scene redraws. Reading a reactive signal inside Alpha (such as a loop tick or interpolation signal) redraws mounted 2D canvases on every loop frame without causing mounted 3D gpu.View scenes to rebuild or commit.
	Alpha func() float64
	// Viewport optionally scales and clips 2D scenes rendered by the host through screen.Viewport. Transparent pushed 2D overlays treat a zero BarColor as core.Transparent so underlying 3D views remain visible in margin areas.
	Viewport *screen.Viewport
	// ResolutionScale, ResolutionScaleFunc, Sampling and SamplingFunc are core.Canvas's, set on every canvas the host draws 2D scenes on and on the transition overlay, so a game whose quality tier lowers its resolution, such as by quality.Selector.CanvasScale, keeps it across scenes and transitions. Controller.View scenes and Children are not scaled.
	ResolutionScale     float32
	ResolutionScaleFunc func() float32
	Sampling            core.ImageSampling
	SamplingFunc        func() core.ImageSampling
	// Children are optional persistent native views (such as a global HUD, audio controls, or debug overlay) mounted above all scenes and transitions.
	Children []core.Node
}

// View returns a reactive NSGo view host that mounts and switches between 2D canvas scenes (Controller.Draw / Controller.Scene) and 3D or native view scenes (Controller.View, such as gpu.View or Overlay3D.View).
//
// Each entered scene is keyed by a unique instance ID via core.Each so mounted views (including 3D gpu.View surfaces and GPU pipelines) stay alive across transition frames and across Push/PushWithTransition/Pop/PopWithTransition of 2D overlays, and unmount cleanly when the scene exits. The host owns no state of its own: everything it renders lives on the Manager, so it needs no scope beyond the one it is mounted in.
//
// When Manager.Actions is non-nil at the time View is called, View attaches it to the persistent stage view so touch, mouse, pointer-lock, and focused key input stay wired across 2D <-> 3D scene switches. Key events reach the stage only while it holds focus; focus it through HostOptions.Ref, or call Actions.WatchKeys to read keys regardless of focus.
//
// Across a transition:
//   - Pure 2D transitions (Wipe, Slide, Push, Iris, ClockWipe, Dissolve, ShaderTransition, and CustomTransition) render directly through the transition overlay canvas for exact pixel parity with Manager.Draw.
//   - Fade(d, color) (non-transparent) fades the outgoing scene under a colored overlay canvas over the first half, reveals the incoming scene at the midpoint, and fades the overlay out over the second half.
//   - Crossfade(d) (or Fade(d, 0)) crossfades the outgoing and incoming scene wrappers' Opacity from 1->0 and 0->1 while keeping shared visible base scenes (such as under a Transparent overlay) at full opacity.
//   - Slide(d, dir) and Push(d, dir) animate scene wrapper translation transforms when a Controller.View scene is involved, keeping underlying Transparent base scenes stationary and avoiding GPU surface resizes.
//   - Wipe, Iris, ClockWipe, Dissolve, and ShaderTransition fall back to smooth wrapper opacity crossfade when a Controller.View scene is involved so GPU surfaces are never resized mid-transition.
//   - CustomTransition, or a constructor's Transition whose Draw the caller replaced, switches visibility at the midpoint while drawing custom overlay effects on top when a Controller.View scene is involved.
//   - A Transition with a nil Draw shows the incoming scene for its whole Duration, as Manager.Draw does.
func (m *Manager) View(opts HostOptions) core.Node {
	hostStyle := opts.Style
	if hostStyle.Position == 0 {
		hostStyle.Position = core.Relative
	}
	if hostStyle.Width == (core.Length{}) {
		hostStyle.Width = core.Pct(100)
	}
	if hostStyle.Height == (core.Length{}) {
		hostStyle.Height = core.Pct(100)
	}

	if m == nil {
		return core.View{
			Class:     opts.Class,
			Style:     hostStyle,
			StyleFunc: opts.StyleFunc,
			TestID:    opts.TestID,
			Label:     opts.Label,
			OnLayout:  opts.OnLayout,
			Children:  opts.Children,
		}
	}

	entriesNode := core.Each(
		func() []uint64 {
			if m.entriesRev != nil {
				_ = m.entriesRev.Get()
			}
			return m.liveSceneIDs()
		},
		func(id uint64) uint64 { return id },
		func(rowScope *core.Scope, item func() uint64, _ func() int) core.Node {
			id := item()
			ms := m.findManagedScene(id)
			if ms == nil || ms.ctrl == nil {
				return core.View{Style: hiddenFillStyle()}
			}
			return m.buildSceneEntryView(rowScope, ms, opts)
		},
	)

	// The overlay only repeats the scenes' pixels, so it is hidden from assistive technology whatever CanvasElementsHidden says.
	transitionOverlay := core.Canvas{
		TestID:              opts.TransitionTestID,
		ElementsHidden:      true,
		ResolutionScale:     opts.ResolutionScale,
		ResolutionScaleFunc: opts.ResolutionScaleFunc,
		Sampling:            opts.Sampling,
		SamplingFunc:        opts.SamplingFunc,
		Style: core.Style{
			Position:      core.Absolute,
			Top:           core.Pt(0),
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Bottom:        core.Pt(0),
			PointerEvents: core.PointerEventsNone,
		},
		Draw: func(d *core.Drawing, size core.Size) {
			if m.rev != nil {
				_ = m.rev.Get()
			}
			if m.trans == nil || m.trans.tr == nil {
				return
			}
			alpha := 0.0
			if opts.Alpha != nil {
				alpha = opts.Alpha()
			}
			m.drawHostTransitionOverlay(d, size, alpha, opts.Viewport)
		},
	}

	stage := core.View{
		TestID: opts.StageTestID,
		Ref:    opts.Ref,
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Left:     core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Overflow: core.Hidden,
		},
		Children: []core.Node{
			entriesNode,
			transitionOverlay,
		},
	}
	if m.Actions != nil {
		stage.Focusable = func() bool { return true }
		m.Actions.Attach(&stage)
	}

	children := make([]core.Node, 0, len(opts.Children)+2)
	children = append(children, stage)
	if m.LoadingView != nil {
		loadingView := m.LoadingView
		children = append(children, core.Show{
			When: func() bool { return m.LoadingGroup() != nil },
			Then: func(cx *core.Scope) core.Node {
				g := m.LoadingGroup()
				if g == nil {
					return core.Group{}
				}
				return core.View{
					Style:    fillStyle(),
					Children: []core.Node{loadingView(cx, g)},
				}
			},
		})
	}
	children = append(children, opts.Children...)

	return core.View{
		Class:     opts.Class,
		Style:     hostStyle,
		StyleFunc: opts.StyleFunc,
		TestID:    opts.TestID,
		Label:     opts.Label,
		OnLayout:  opts.OnLayout,
		Children:  children,
	}
}

func fillStyle() core.Style {
	return core.Style{
		Position: core.Absolute,
		Top:      core.Pt(0),
		Left:     core.Pt(0),
		Right:    core.Pt(0),
		Bottom:   core.Pt(0),
	}
}

func hiddenFillStyle() core.Style {
	st := fillStyle()
	st.Visibility = core.VisibilityHidden
	st.PointerEvents = core.PointerEventsNone
	return st
}

func hostOverlayDriven(kind transitionKind, hasView bool) bool {
	if hasView {
		return false
	}
	switch kind {
	case transitionWipe, transitionSlide, transitionPush, transitionIris, transitionClockWipe, transitionDissolve, transitionShader, transitionCustom:
		return true
	default:
		return false
	}
}

func slideInTransform(dir Direction, p float64) core.Transform {
	rem := float32(100 * (1 - p))
	switch dir {
	case DirectionRight:
		return core.Transform{TranslateXPercent: -rem}
	case DirectionDown:
		return core.Transform{TranslateYPercent: -rem}
	case DirectionUp:
		return core.Transform{TranslateYPercent: rem}
	default: // DirectionLeft
		return core.Transform{TranslateXPercent: rem}
	}
}

func slideOutTransform(dir Direction, p float64) core.Transform {
	pct := float32(100 * p)
	switch dir {
	case DirectionRight:
		return core.Transform{TranslateXPercent: pct}
	case DirectionDown:
		return core.Transform{TranslateYPercent: pct}
	case DirectionUp:
		return core.Transform{TranslateYPercent: -pct}
	default: // DirectionLeft
		return core.Transform{TranslateXPercent: -pct}
	}
}

func (m *Manager) liveSceneIDs() []uint64 {
	n := len(m.stack)
	if m.trans != nil {
		n += len(m.trans.old)
	}
	if n == 0 {
		return nil
	}
	ids := make([]uint64, 0, n)
	var seen map[uint64]struct{}
	if m.trans != nil && len(m.trans.old) > 0 && len(m.stack) > 0 {
		seen = make(map[uint64]struct{}, n)
	}
	add := func(ms *managedScene) {
		if ms == nil {
			return
		}
		if seen != nil {
			if _, ok := seen[ms.id]; ok {
				return
			}
			seen[ms.id] = struct{}{}
		}
		ids = append(ids, ms.id)
	}
	if m.trans != nil {
		for _, ms := range m.trans.old {
			add(ms)
		}
	}
	for _, ms := range m.stack {
		add(ms)
	}
	return ids
}

func (m *Manager) findManagedScene(id uint64) *managedScene {
	for _, ms := range m.stack {
		if ms != nil && ms.id == id {
			return ms
		}
	}
	if m.trans != nil {
		for _, ms := range m.trans.old {
			if ms != nil && ms.id == id {
				return ms
			}
		}
	}
	return nil
}

func visibleStackStart(stack []*managedScene) int {
	if len(stack) == 0 {
		return 0
	}
	start := len(stack) - 1
	for start > 0 && stack[start].ctrl != nil && stack[start].ctrl.Transparent {
		start--
	}
	return start
}

func stackHasView(stack []*managedScene) bool {
	if len(stack) == 0 {
		return false
	}
	for i := visibleStackStart(stack); i < len(stack); i++ {
		if stack[i] != nil && stack[i].ctrl != nil && stack[i].ctrl.View != nil {
			return true
		}
	}
	return false
}

func (m *Manager) transitionHasView() bool {
	if m.trans == nil {
		return false
	}
	return stackHasView(m.trans.old) || stackHasView(m.stack)
}

func (m *Manager) transitionNewPointerEvents(newIdx int) core.PointerEvents {
	if m.trans != nil && !m.trans.isPop && newIdx == len(m.stack)-1 {
		return core.PointerEventsAuto
	}
	return core.PointerEventsNone
}

func (m *Manager) entryStyle(id uint64) core.Style {
	if m.rev != nil {
		_ = m.rev.Get()
	}

	if m.trans == nil || m.trans.tr == nil {
		idx := -1
		for i, ms := range m.stack {
			if ms != nil && ms.id == id {
				idx = i
				break
			}
		}
		if idx < 0 || idx < visibleStackStart(m.stack) {
			return hiddenFillStyle()
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		if idx < len(m.stack)-1 {
			st.PointerEvents = core.PointerEventsNone
		} else {
			st.PointerEvents = core.PointerEventsAuto
		}
		return st
	}

	tr := m.trans.tr
	kind := tr.hostKind()
	hasView := m.transitionHasView()
	if hostOverlayDriven(kind, hasView) {
		// Pure 2D transitions driven by transitionOverlay hide all entry wrappers
		// so the overlay renders the exact composited frame with zero double-drawing.
		return hiddenFillStyle()
	}

	inNew, newIdx := false, -1
	for i, ms := range m.stack {
		if ms != nil && ms.id == id {
			inNew, newIdx = true, i
			break
		}
	}
	inOld, oldIdx := false, -1
	for i, ms := range m.trans.old {
		if ms != nil && ms.id == id {
			inOld, oldIdx = true, i
			break
		}
	}
	oldVis := inOld && oldIdx >= visibleStackStart(m.trans.old)
	newVis := inNew && newIdx >= visibleStackStart(m.stack)
	if !oldVis && !newVis {
		return hiddenFillStyle()
	}
	// A scene visible in both old and new stacks (such as an underlying base scene
	// during Transparent PushWithTransition/PopWithTransition or Reload on a stacked
	// overlay) stays mounted and visible at full opacity and identity transform.
	if oldVis && newVis {
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.PointerEvents = core.PointerEventsNone
		return st
	}

	p := clamp01(m.trans.progress)
	isNew := newVis

	switch kind {
	case transitionNone:
		if !isNew {
			return hiddenFillStyle()
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st

	case transitionFadeColor:
		if p < 0.5 {
			if isNew {
				return hiddenFillStyle()
			}
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		if !isNew {
			return hiddenFillStyle()
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st

	case transitionSlide:
		// View-backed Slide: translate the incoming scene in (or the outgoing overlay
		// out on PopWithTransition) while keeping the other side stationary.
		if m.trans.isPop {
			if isNew {
				st := fillStyle()
				st.Visibility = core.VisibilityVisible
				st.PointerEvents = core.PointerEventsNone
				return st
			}
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.Transform = slideOutTransform(tr.wipeDir, p)
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		if !isNew {
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.Transform = slideInTransform(tr.wipeDir, p)
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st

	case transitionPush:
		// View-backed Push: translate outgoing out and incoming in simultaneously.
		if !isNew {
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.Transform = slideOutTransform(tr.wipeDir, p)
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.Transform = slideInTransform(tr.wipeDir, p)
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st

	case transitionCrossfade, transitionWipe, transitionIris, transitionClockWipe, transitionDissolve, transitionShader:
		if !isNew {
			a := float32(1 - p)
			if a <= 0 {
				return hiddenFillStyle()
			}
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.Opacity = core.Alpha(a)
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		a := float32(p)
		if a <= 0 {
			return hiddenFillStyle()
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.Opacity = core.Alpha(a)
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st

	default: // transitionCustom (with hasView)
		if p < 0.5 {
			if isNew {
				return hiddenFillStyle()
			}
			st := fillStyle()
			st.Visibility = core.VisibilityVisible
			st.PointerEvents = core.PointerEventsNone
			return st
		}
		if !isNew {
			return hiddenFillStyle()
		}
		st := fillStyle()
		st.Visibility = core.VisibilityVisible
		st.PointerEvents = m.transitionNewPointerEvents(newIdx)
		return st
	}
}

func (m *Manager) buildSceneEntryView(rowScope *core.Scope, ms *managedScene, opts HostOptions) core.Node {
	ctrl := ms.ctrl
	id := ms.id

	var children []core.Node
	if ctrl.View != nil {
		if node := ctrl.View(rowScope); node != nil {
			children = append(children, node)
		}
	}

	if ctrl.View == nil || ctrl.Draw != nil || ctrl.Scene != nil {
		canvasStyle := fillStyle()
		if ctrl.View != nil {
			canvasStyle.PointerEvents = core.PointerEventsNone
		}
		canvas := core.Canvas{
			Style:               canvasStyle,
			ElementsHidden:      opts.CanvasElementsHidden,
			ResolutionScale:     opts.ResolutionScale,
			ResolutionScaleFunc: opts.ResolutionScaleFunc,
			Sampling:            opts.Sampling,
			SamplingFunc:        opts.SamplingFunc,
			Draw: func(d *core.Drawing, size core.Size) {
				if m.rev != nil {
					_ = m.rev.Get()
				}
				alpha := 0.0
				if opts.Alpha != nil {
					alpha = opts.Alpha()
				}
				if ms.exited || ctrl == nil {
					return
				}
				drawController2D(ctrl, d, size, alpha, opts.Viewport)
			},
		}
		children = append(children, canvas)
	}

	return core.View{
		StyleFunc: func() core.Style {
			return m.entryStyle(id)
		},
		Children: children,
	}
}

func drawController2D(ctrl *Controller, d *core.Drawing, size core.Size, alpha float64, vp *screen.Viewport) {
	if ctrl == nil || d == nil {
		return
	}
	if ctrl.Draw == nil && ctrl.Scene == nil {
		return
	}
	drawBody := func(dst *core.Drawing) {
		if ctrl.Draw != nil {
			ctrl.Draw(dst, alpha)
		} else if ctrl.Scene != nil {
			ctrl.Scene.Draw(dst)
		}
	}
	if vp != nil {
		useVP := *vp
		if ctrl.Transparent && useVP.BarColor == 0 {
			useVP.BarColor = core.Transparent
		}
		useVP.Draw(d, size, func(dst *core.Drawing, _ core.Size) {
			drawBody(dst)
		})
		return
	}
	drawBody(d)
}

func (m *Manager) drawHostTransitionOverlay(d *core.Drawing, size core.Size, alpha float64, vp *screen.Viewport) {
	tr := m.trans.tr
	p := clamp01(m.trans.progress)
	kind := tr.hostKind()
	hasView := m.transitionHasView()

	if hostOverlayDriven(kind, hasView) {
		m.drawTransitionFrame(d, size, alpha, &screenViewport{vp: vp})
		return
	}

	switch kind {
	case transitionFadeColor:
		var overlayAlpha float32
		if p < 0.5 {
			overlayAlpha = float32(p * 2)
		} else {
			overlayAlpha = float32((1 - p) * 2)
		}
		if overlayAlpha > 0 && validTransitionSize(size) {
			d.Save()
			d.SetAlpha(overlayAlpha)
			d.SetFillColor(tr.fadeColor)
			d.FillRect(0, 0, float32(size.Width), float32(size.Height))
			d.Restore()
		}

	case transitionCustom:
		if tr.Draw == nil {
			return
		}
		noop := func(*core.Drawing) {}
		tr.Draw(d, size, p, noop, noop)
	}
}

func drawManagedScenesWithViewport(scenes []*managedScene, d *core.Drawing, size core.Size, alpha float64, vp *screen.Viewport) {
	for _, ms := range scenes {
		if ms == nil || ms.ctrl == nil {
			continue
		}
		drawController2D(ms.ctrl, d, size, alpha, vp)
	}
}

func drawSceneStackWithViewport(stack []*managedScene, d *core.Drawing, size core.Size, alpha float64, vp *screen.Viewport) {
	if len(stack) == 0 {
		return
	}
	drawManagedScenesWithViewport(visibleSlice(stack), d, size, alpha, vp)
}
