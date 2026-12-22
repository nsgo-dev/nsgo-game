package sceneformat

import (
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
)

// HitMode selects how BuiltScene.HitTest tests a sprite BuiltObject.
type HitMode uint8

const (
	// HitAuto (default) uses alpha-threshold picking when an effective AlphaHitThreshold > 0
	// is configured on the object or scene (and the atlas holds pixel data), otherwise
	// Sprite.Frame.Shapes when present, otherwise untrimmed frame bounds.
	HitAuto HitMode = iota
	// HitBounds always tests the sprite's untrimmed frame bounds.
	HitBounds
	// HitShapes tests Sprite.Frame.Shapes when present, falling back to untrimmed frame bounds.
	HitShapes
	// HitAlpha tests the sprite's atlas pixel alpha against BuiltObject.AlphaHitThreshold
	// (inheriting BuiltScene.AlphaHitThreshold when 0, and defaulting to 1 when both are 0).
	HitAlpha
)

// String returns "auto", "bounds", "shapes", or "alpha".
func (m HitMode) String() string {
	switch m {
	case HitAuto:
		return "auto"
	case HitBounds:
		return "bounds"
	case HitShapes:
		return "shapes"
	case HitAlpha:
		return "alpha"
	default:
		return "auto"
	}
}

// BuiltPointerEvent describes one 2D pointer lifecycle event propagated through
// a BuiltScene's BuiltObject.Parent hierarchy by BuiltPointerDispatcher.
type BuiltPointerEvent struct {
	// Type is the event kind (scene.PointerDown, PointerUp, PointerMove, PointerEnter, PointerLeave, PointerCancel, PointerWheel).
	Type scene.PointerEventType
	// PointerID uniquely identifies the pointer device or touch finger.
	PointerID int64
	// Button is the mouse button that changed on PointerDown or PointerUp.
	Button core.MouseButton
	// Buttons is the bitmask of currently pressed mouse buttons.
	Buttons uint32
	// Clicks is the consecutive click count on PointerDown/PointerUp when known.
	Clicks int
	// ViewPos is the pointer position in virtual-viewport/canvas coordinates (the space BuiltScene.HitTest accepts).
	ViewPos core.Point
	// ScreenPos is the pointer position in root/page coordinates when supplied (defaults to ViewPos).
	ScreenPos core.Point
	// WorldPos is the pointer position mapped into the target's layer coordinate space (with repeat offset applied when hit on a repeated tile).
	WorldPos core.Point
	// LocalPos is the pointer position mapped into CurrentTarget's local space (updated at each node during capture, target, and bubble).
	LocalPos core.Point
	// WheelDeltaX and WheelDeltaY are the scroll deltas for PointerWheel events.
	WheelDeltaX float32
	WheelDeltaY float32
	// Modifiers are the keyboard modifier keys held during the event.
	Modifiers core.Modifiers
	// Layer is the BuiltLayer containing Target.
	Layer *BuiltLayer
	// Target is the primary hit or captured BuiltObject of the event.
	Target *BuiltObject
	// CurrentTarget is the BuiltObject currently executing its handler during capture, target, or bubble.
	CurrentTarget *BuiltObject
	// Phase is the current propagation stage (scene.PhaseCapture, PhaseTarget, or PhaseBubble).
	Phase scene.EventPhase

	propagationStopped          bool
	immediatePropagationStopped bool
	fromTouch                   bool
	buttonsExplicit             bool
}

// StopPropagation prevents further propagation after the current node finishes running its callbacks.
func (e *BuiltPointerEvent) StopPropagation() {
	if e != nil {
		e.propagationStopped = true
	}
}

// StopImmediatePropagation prevents remaining callbacks on CurrentTarget and all subsequent propagation phases from running.
func (e *BuiltPointerEvent) StopImmediatePropagation() {
	if e != nil {
		e.propagationStopped = true
		e.immediatePropagationStopped = true
	}
}

// PropagationStopped reports whether StopPropagation or StopImmediatePropagation has been called.
func (e *BuiltPointerEvent) PropagationStopped() bool {
	return e != nil && e.propagationStopped
}

// ImmediatePropagationStopped reports whether StopImmediatePropagation has been called.
func (e *BuiltPointerEvent) ImmediatePropagationStopped() bool {
	return e != nil && e.immediatePropagationStopped
}

type builtPointerState struct {
	hoverChain   []*BuiltObject // root-to-innermost chain of actually entered EventAuto objects
	hoverTarget  *BuiltObject
	hoverRepeatX float32
	hoverRepeatY float32
	captured     *BuiltObject
	capRepeatX   float32
	capRepeatY   float32
	lastViewPos  core.Point
	buttons      uint32
	seq          uint64
	hoverGen     uint64
}

// BuiltPointerDispatcher tracks stateful multi-pointer hover transitions,
// pointer capture, hover cursor hints, and capture -> target -> bubble
// propagation along BuiltObject.Parent chains in a BuiltScene.
type BuiltPointerDispatcher struct {
	// Scene is the BuiltScene hit-tested and dispatched against.
	Scene *BuiltScene
	// OnCapture optionally runs at the start of PhaseCapture before the root BuiltObject.
	OnCapture func(ev *BuiltPointerEvent)
	// OnBubble optionally runs at the end of PhaseBubble after the root BuiltObject unless propagation was stopped.
	OnBubble func(ev *BuiltPointerEvent)

	pointers map[int64]*builtPointerState
	seq      uint64
}

// NewBuiltPointerDispatcher constructs a new stateful BuiltPointerDispatcher bound to s.
func NewBuiltPointerDispatcher(s *BuiltScene) *BuiltPointerDispatcher {
	return &BuiltPointerDispatcher{
		Scene:    s,
		pointers: make(map[int64]*builtPointerState),
	}
}

// PointerDispatcher returns s's stateful BuiltPointerDispatcher, creating it on first call.
// Returns nil when s is nil.
func (s *BuiltScene) PointerDispatcher() *BuiltPointerDispatcher {
	if s == nil {
		return nil
	}
	if s.pointerDispatcher == nil {
		s.pointerDispatcher = NewBuiltPointerDispatcher(s)
	}
	return s.pointerDispatcher
}

func (d *BuiltPointerDispatcher) state(pointerID int64, create bool) *builtPointerState {
	if d == nil {
		return nil
	}
	if d.pointers == nil {
		if !create {
			return nil
		}
		d.pointers = make(map[int64]*builtPointerState)
	}
	st := d.pointers[pointerID]
	if st == nil && create {
		st = &builtPointerState{}
		d.pointers[pointerID] = st
	}
	return st
}

// Capture locks pointerID to target so subsequent PointerMove, PointerUp, and
// PointerCancel events route through target's parent chain even when the pointer
// moves off target, until ReleaseCapture, PointerUp, or PointerCancel.
// Returns false when target is missing, freed, hidden, culled, or disabled.
func (d *BuiltPointerDispatcher) Capture(pointerID int64, target *BuiltObject) bool {
	if d == nil || d.Scene == nil || !d.objectStillActive(target) {
		return false
	}
	st := d.state(pointerID, true)
	d.seq++
	st.seq = d.seq
	st.captured = target
	if st.hoverTarget != nil && (st.hoverTarget == target || slices.Contains(st.hoverChain, target)) {
		st.capRepeatX = st.hoverRepeatX
		st.capRepeatY = st.hoverRepeatY
	} else {
		st.capRepeatX = 0
		st.capRepeatY = 0
	}
	return true
}

// ReleaseCapture releases any active pointer capture for pointerID, reporting whether one was active.
func (d *BuiltPointerDispatcher) ReleaseCapture(pointerID int64) bool {
	st := d.state(pointerID, false)
	if st == nil || st.captured == nil {
		return false
	}
	st.captured = nil
	st.capRepeatX = 0
	st.capRepeatY = 0
	return true
}

// Captured returns the BuiltObject currently capturing pointerID if it is still active, or nil if none.
func (d *BuiltPointerDispatcher) Captured(pointerID int64) *BuiltObject {
	st := d.state(pointerID, false)
	if st == nil || st.captured == nil {
		return nil
	}
	if !d.objectStillActive(st.captured) {
		st.captured = nil
		st.capRepeatX = 0
		st.capRepeatY = 0
		return nil
	}
	return st.captured
}

// Hovered returns the innermost BuiltObject currently hovered by pointerID, or nil if none.
func (d *BuiltPointerDispatcher) Hovered(pointerID int64) *BuiltObject {
	st := d.state(pointerID, false)
	if st == nil {
		return nil
	}
	if st.hoverTarget != nil {
		return st.hoverTarget
	}
	if len(st.hoverChain) == 0 {
		return nil
	}
	return st.hoverChain[len(st.hoverChain)-1]
}

// Cursor returns the resolved hover/drag cursor hint across active pointers:
// the most recently active captured object's cursor (walking up Parent), or
// otherwise the most recently active hovered object's cursor (walking up Parent),
// defaulting to core.CursorDefault.
func (d *BuiltPointerDispatcher) Cursor() core.Cursor {
	if d == nil || d.Scene == nil || len(d.pointers) == 0 {
		return core.CursorDefault
	}
	var bestCap *builtPointerState
	var bestHover *builtPointerState
	for _, st := range d.pointers {
		if st == nil {
			continue
		}
		if st.captured != nil && d.objectStillActive(st.captured) && (bestCap == nil || st.seq > bestCap.seq) {
			bestCap = st
		}
		top := st.hoverTarget
		if top == nil && len(st.hoverChain) > 0 {
			top = st.hoverChain[len(st.hoverChain)-1]
		}
		if top != nil && d.objectStillActive(top) && (bestHover == nil || st.seq > bestHover.seq) {
			bestHover = st
		}
	}
	if bestCap != nil {
		if c := resolveBuiltCursor(bestCap.captured); c != core.CursorAuto {
			return c
		}
		return core.CursorDefault
	}
	if bestHover != nil {
		top := bestHover.hoverTarget
		if top == nil && len(bestHover.hoverChain) > 0 {
			top = bestHover.hoverChain[len(bestHover.hoverChain)-1]
		}
		if c := resolveBuiltCursor(top); c != core.CursorAuto {
			return c
		}
	}
	return core.CursorDefault
}

// CursorFor returns the resolved cursor hint for a specific pointerID, defaulting to core.CursorDefault.
func (d *BuiltPointerDispatcher) CursorFor(pointerID int64) core.Cursor {
	if d == nil || d.Scene == nil {
		return core.CursorDefault
	}
	st := d.state(pointerID, false)
	if st == nil {
		return core.CursorDefault
	}
	if st.captured != nil && d.objectStillActive(st.captured) {
		if c := resolveBuiltCursor(st.captured); c != core.CursorAuto {
			return c
		}
		return core.CursorDefault
	}
	top := st.hoverTarget
	if top == nil && len(st.hoverChain) > 0 {
		top = st.hoverChain[len(st.hoverChain)-1]
	}
	if top != nil && d.objectStillActive(top) {
		if c := resolveBuiltCursor(top); c != core.CursorAuto {
			return c
		}
	}
	return core.CursorDefault
}

// resolveBuiltCursor validates the entire ancestor chain before returning any descendant's cursor.
func resolveBuiltCursor(bo *BuiltObject) core.Cursor {
	var buf [16]*BuiltObject
	chain := appendBuiltAncestorChain(buf[:0], bo)
	if len(chain) == 0 {
		return core.CursorAuto
	}
	// First check the full chain for any dead, hidden, or EventNone ancestor.
	for _, n := range chain {
		if n == nil || n.isDead() || !n.WorldVisible || n.EventMode == scene.EventNone {
			return core.CursorAuto
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		n := chain[i]
		if n.EventMode == scene.EventAuto && n.Cursor != core.CursorAuto {
			return n.Cursor
		}
	}
	return core.CursorAuto
}

// DispatchDown dispatches a PointerDown event for pointerID at viewPos.
func (d *BuiltPointerDispatcher) DispatchDown(pointerID int64, viewPos core.Point, button core.MouseButton, mods core.Modifiers) bool {
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerDown,
		PointerID: pointerID,
		Button:    button,
		Clicks:    1,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchMove dispatches a PointerMove event for pointerID at viewPos, updating ancestor-aware enter/leave transitions.
func (d *BuiltPointerDispatcher) DispatchMove(pointerID int64, viewPos core.Point, mods core.Modifiers) bool {
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerMove,
		PointerID: pointerID,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchUp dispatches a PointerUp event for pointerID at viewPos, releasing any active capture afterwards and reconciling hover state.
func (d *BuiltPointerDispatcher) DispatchUp(pointerID int64, viewPos core.Point, button core.MouseButton, mods core.Modifiers) bool {
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerUp,
		PointerID: pointerID,
		Button:    button,
		Clicks:    1,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchCancel dispatches a PointerCancel event for pointerID, releasing capture and firing PointerLeave on hovered objects.
func (d *BuiltPointerDispatcher) DispatchCancel(pointerID int64) bool {
	st := d.state(pointerID, false)
	var pos core.Point
	if st != nil {
		pos = st.lastViewPos
	}
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerCancel,
		PointerID: pointerID,
		ViewPos:   pos,
		ScreenPos: pos,
	})
}

// DispatchWheel dispatches a PointerWheel event for pointerID at viewPos with scroll deltas (deltaX, deltaY).
func (d *BuiltPointerDispatcher) DispatchWheel(pointerID int64, viewPos core.Point, deltaX, deltaY float32, mods core.Modifiers) bool {
	return d.Dispatch(BuiltPointerEvent{
		Type:        scene.PointerWheel,
		PointerID:   pointerID,
		ViewPos:     viewPos,
		ScreenPos:   viewPos,
		WheelDeltaX: deltaX,
		WheelDeltaY: deltaY,
		Modifiers:   mods,
	})
}

// Leave clears hover state for pointerID, firing PointerLeave bottom-up on its hovered chain.
func (d *BuiltPointerDispatcher) Leave(pointerID int64) bool {
	if d == nil || d.Scene == nil {
		return false
	}
	st := d.state(pointerID, false)
	if st == nil {
		return false
	}
	st.hoverGen++
	st.hoverTarget = nil
	if len(st.hoverChain) == 0 {
		if st.captured == nil && st.buttons == 0 {
			delete(d.pointers, pointerID)
		}
		return false
	}
	old := st.hoverChain
	oldRX, oldRY := st.hoverRepeatX, st.hoverRepeatY
	st.hoverChain = nil
	st.hoverRepeatX = 0
	st.hoverRepeatY = 0
	ev := BuiltPointerEvent{
		Type:      scene.PointerLeave,
		PointerID: pointerID,
		Buttons:   st.buttons,
		ViewPos:   st.lastViewPos,
		ScreenPos: st.lastViewPos,
	}
	ran := d.fireLeaveChain(old, oldRX, oldRY, ev)
	if cur := d.pointers[pointerID]; cur == st && len(st.hoverChain) == 0 && st.captured == nil && st.buttons == 0 {
		delete(d.pointers, pointerID)
	}
	return ran
}

// LeaveAll fires PointerLeave on every currently hovered pointer and clears hover state.
func (d *BuiltPointerDispatcher) LeaveAll() bool {
	if d == nil || d.Scene == nil || len(d.pointers) == 0 {
		return false
	}
	ids := make([]int64, 0, len(d.pointers))
	for id, st := range d.pointers {
		if st != nil && (len(st.hoverChain) > 0 || st.hoverTarget != nil) {
			ids = append(ids, id)
		}
	}
	any := false
	for _, id := range ids {
		if d.Leave(id) {
			any = true
		}
	}
	return any
}

// HandleMouseMove adapts an NSGo core.MouseEvent to PointerMove on pointer ID 0.
func (d *BuiltPointerDispatcher) HandleMouseMove(ev core.MouseEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	pev := BuiltPointerEvent{
		Type:      scene.PointerMove,
		PointerID: 0,
		Button:    ev.PressedButton,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	}
	if ev.PressedButton == core.MouseButtonNone {
		pev.Buttons = 0
		pev.buttonsExplicit = true
	}
	return d.Dispatch(pev)
}

// HandleMouseDown adapts an NSGo core.MouseButtonEvent to PointerDown on pointer ID 0.
func (d *BuiltPointerDispatcher) HandleMouseDown(ev core.MouseButtonEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerDown,
		PointerID: 0,
		Button:    ev.Button,
		Clicks:    ev.Clicks,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	})
}

// HandleMouseUp adapts an NSGo core.MouseButtonEvent to PointerUp on pointer ID 0.
func (d *BuiltPointerDispatcher) HandleMouseUp(ev core.MouseButtonEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	return d.Dispatch(BuiltPointerEvent{
		Type:      scene.PointerUp,
		PointerID: 0,
		Button:    ev.Button,
		Clicks:    ev.Clicks,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	})
}

// HandleWheel adapts an NSGo core.WheelEvent to PointerWheel on pointer ID 0.
func (d *BuiltPointerDispatcher) HandleWheel(ev core.WheelEvent) bool {
	return d.Dispatch(BuiltPointerEvent{
		Type:        scene.PointerWheel,
		PointerID:   0,
		ViewPos:     ev.Position,
		ScreenPos:   ev.Position,
		WheelDeltaX: float32(ev.Delta.X),
		WheelDeltaY: float32(ev.Delta.Y),
		Modifiers:   ev.Modifiers,
	})
}

// HandleTouch adapts an NSGo core.TouchEvent (one or more fingers) keyed by each finger's Touch.ID.
// Lifted or cancelled touch fingers fire PointerLeave and release their tracked state.
func (d *BuiltPointerDispatcher) HandleTouch(ev core.TouchEvent) bool {
	if d == nil || d.Scene == nil || len(ev.Touches) == 0 {
		return false
	}
	var typ scene.PointerEventType
	switch ev.Phase {
	case core.TouchStart:
		typ = scene.PointerDown
	case core.TouchMove:
		typ = scene.PointerMove
	case core.TouchEnd:
		typ = scene.PointerUp
	case core.TouchCancel:
		typ = scene.PointerCancel
	default:
		return false
	}
	hasChanged := false
	for _, t := range ev.Touches {
		if t.Changed {
			hasChanged = true
			break
		}
	}
	handled := false
	for _, t := range ev.Touches {
		if hasChanged && !t.Changed {
			continue
		}
		screen := t.PagePosition
		if screen == (core.Point{}) {
			screen = t.Position
		}
		if d.Dispatch(BuiltPointerEvent{
			Type:      typ,
			PointerID: int64(t.ID),
			ViewPos:   t.Position,
			ScreenPos: screen,
			fromTouch: true,
		}) {
			handled = true
		}
	}
	return handled
}

// Dispatch processes one BuiltPointerEvent through hit testing, ancestor-aware
// hover enter/leave transitions, pointer capture, and capture -> target -> bubble
// propagation along BuiltObject.Parent chains, returning whether any handler ran.
func (d *BuiltPointerDispatcher) Dispatch(ev BuiltPointerEvent) bool {
	if d == nil || d.Scene == nil {
		return false
	}
	switch ev.Type {
	case scene.PointerDown, scene.PointerUp, scene.PointerMove, scene.PointerWheel:
		if !isFinitePointCore(ev.ViewPos) {
			return false
		}
		if ev.Type == scene.PointerWheel && (!isFinite(ev.WheelDeltaX) || !isFinite(ev.WheelDeltaY)) {
			return false
		}
	case scene.PointerCancel:
		if !isFinitePointCore(ev.ViewPos) {
			ev.ViewPos = core.Point{}
		}
	default:
		return false
	}
	if !isFinitePointCore(ev.ScreenPos) || (ev.ScreenPos == (core.Point{}) && ev.ViewPos != (core.Point{})) {
		ev.ScreenPos = ev.ViewPos
	}

	st := d.state(ev.PointerID, true)
	d.seq++
	st.seq = d.seq
	if ev.Type != scene.PointerCancel {
		st.lastViewPos = ev.ViewPos
	} else if ev.ViewPos == (core.Point{}) {
		ev.ViewPos = st.lastViewPos
		ev.ScreenPos = st.lastViewPos
	}

	// Synchronize button bitmask without clobbering multi-button holds on move
	// while clearing stale bits when HandleMouseMove reports MouseButtonNone.
	if ev.buttonsExplicit {
		st.buttons = ev.Buttons
	} else if ev.Buttons != 0 {
		st.buttons = ev.Buttons
	} else {
		switch ev.Type {
		case scene.PointerDown:
			if ev.Button != core.MouseButtonNone {
				st.buttons |= 1 << uint(ev.Button)
			}
		case scene.PointerUp:
			if ev.Button != core.MouseButtonNone {
				st.buttons &^= 1 << uint(ev.Button)
			}
		case scene.PointerMove:
			if ev.Button != core.MouseButtonNone {
				st.buttons |= 1 << uint(ev.Button)
			}
		case scene.PointerCancel:
			st.buttons = 0
		}
		ev.Buttons = st.buttons
	}

	// PointerCancel targets active captured (or hovered) object, releases capture, clears hover, and cleans up state.
	if ev.Type == scene.PointerCancel {
		st.hoverGen++
		var target *BuiltObject
		var targetRX, targetRY float32
		if st.captured != nil && d.objectStillActive(st.captured) {
			target = st.captured
			targetRX, targetRY = st.capRepeatX, st.capRepeatY
		}
		if target == nil && len(st.hoverChain) > 0 {
			cand := st.hoverChain[len(st.hoverChain)-1]
			if d.objectStillActive(cand) {
				target = cand
				targetRX, targetRY = st.hoverRepeatX, st.hoverRepeatY
			}
		}
		st.captured = nil
		st.capRepeatX = 0
		st.capRepeatY = 0
		oldChain := st.hoverChain
		oldRX, oldRY := st.hoverRepeatX, st.hoverRepeatY
		st.hoverChain = nil
		st.hoverTarget = nil
		st.hoverRepeatX = 0
		st.hoverRepeatY = 0
		delete(d.pointers, ev.PointerID)

		handled := false
		if target != nil {
			layer, lx, ly := d.objectLayerPoint(target, ev.ViewPos)
			handled = d.propagate(target, layer, lx-targetRX, ly-targetRY, ev)
		}
		if len(oldChain) > 0 {
			leaveEv := makeBuiltHoverEvent(ev, scene.PointerLeave)
			if d.fireLeaveChain(oldChain, oldRX, oldRY, leaveEv) {
				handled = true
			}
		}
		return handled
	}

	// Validate captured target against live visibility, culling, removal, and ancestor EventMode.
	if st.captured != nil && !d.objectStillActive(st.captured) {
		st.captured = nil
		st.capRepeatX = 0
		st.capRepeatY = 0
	}

	// While captured, route PointerMove, PointerUp, PointerWheel, and secondary PointerDown
	// directly through the captured target's chain without corrupting hover state.
	if st.captured != nil {
		capObj := st.captured
		capRX, capRY := st.capRepeatX, st.capRepeatY
		layer, lx, ly := d.objectLayerPoint(capObj, ev.ViewPos)
		handled := d.propagate(capObj, layer, lx-capRX, ly-capRY, ev)
		if ev.Type == scene.PointerUp {
			st.captured = nil
			st.capRepeatX = 0
			st.capRepeatY = 0
			if ev.fromTouch {
				if d.finishTouchPointer(ev.PointerID, st, ev) {
					handled = true
				}
			} else {
				hit, ok := d.pickInteractive(ev.ViewPos)
				if d.updateHover(st, hit, ok, ev) {
					handled = true
				}
			}
		}
		return handled
	}

	hit, ok := d.pickInteractive(ev.ViewPos)
	handled := false
	if d.updateHover(st, hit, ok, ev) {
		handled = true
	}

	if ok && hit.obj != nil {
		if d.propagate(hit.obj, hit.layer, hit.lx, hit.ly, ev) {
			handled = true
		}
	} else {
		if d.deliverEmpty(ev) {
			handled = true
		}
	}

	if ev.Type == scene.PointerUp {
		if st.captured != nil {
			st.captured = nil
			st.capRepeatX = 0
			st.capRepeatY = 0
		}
		if ev.fromTouch {
			if d.finishTouchPointer(ev.PointerID, st, ev) {
				handled = true
			}
		}
	}
	return handled
}

func (d *BuiltPointerDispatcher) finishTouchPointer(pointerID int64, st *builtPointerState, base BuiltPointerEvent) bool {
	if d.pointers[pointerID] != st {
		return false
	}
	st.hoverGen++
	old := st.hoverChain
	oldRX, oldRY := st.hoverRepeatX, st.hoverRepeatY
	st.hoverChain = nil
	st.hoverTarget = nil
	st.hoverRepeatX = 0
	st.hoverRepeatY = 0
	st.captured = nil
	st.capRepeatX = 0
	st.capRepeatY = 0
	delete(d.pointers, pointerID)
	if len(old) == 0 {
		return false
	}
	return d.fireLeaveChain(old, oldRX, oldRY, makeBuiltHoverEvent(base, scene.PointerLeave))
}

func makeBuiltHoverEvent(base BuiltPointerEvent, typ scene.PointerEventType) BuiltPointerEvent {
	return BuiltPointerEvent{
		Type:      typ,
		PointerID: base.PointerID,
		Buttons:   base.Buttons,
		ViewPos:   base.ViewPos,
		ScreenPos: base.ScreenPos,
		Modifiers: base.Modifiers,
	}
}

func (d *BuiltPointerDispatcher) pickInteractive(viewPos core.Point) (builtHit, bool) {
	hits := d.Scene.hitTestDetailed(float32(viewPos.X), float32(viewPos.Y))
	for _, h := range hits {
		if h.obj == nil || h.obj.isDead() {
			continue
		}
		if chainHasEventNone(h.obj) {
			continue
		}
		if h.obj.EventMode == scene.EventPassive {
			continue
		}
		if chainInteractive(h.obj) {
			return h, true
		}
	}
	return builtHit{}, false
}

// appendBuiltAncestorChain appends the root-to-bo chain into dst without heap
// allocations for hierarchies up to depth 16, while guarding against parent cycles.
func appendBuiltAncestorChain(dst []*BuiltObject, bo *BuiltObject) []*BuiltObject {
	if bo == nil {
		return dst
	}
	start := len(dst)
	var seenMap map[*BuiltObject]bool
	for cur := bo; cur != nil; cur = cur.Parent {
		dup := false
		if seenMap != nil {
			dup = seenMap[cur]
			if !dup {
				seenMap[cur] = true
			}
		} else {
			for i := start; i < len(dst); i++ {
				if dst[i] == cur {
					dup = true
					break
				}
			}
			if !dup && len(dst)-start >= 16 {
				seenMap = make(map[*BuiltObject]bool, len(dst)-start+8)
				for i := start; i < len(dst); i++ {
					seenMap[dst[i]] = true
				}
				seenMap[cur] = true
			}
		}
		if dup {
			break
		}
		dst = append(dst, cur)
	}
	slices.Reverse(dst[start:])
	return dst
}

func chainHasEventNone(bo *BuiltObject) bool {
	var seenBuf [16]*BuiltObject
	seenLen := 0
	var seenMap map[*BuiltObject]bool
	for cur := bo; cur != nil; cur = cur.Parent {
		if seenMap != nil {
			if seenMap[cur] {
				break
			}
			seenMap[cur] = true
		} else {
			for i := 0; i < seenLen; i++ {
				if seenBuf[i] == cur {
					return false
				}
			}
			if seenLen < len(seenBuf) {
				seenBuf[seenLen] = cur
				seenLen++
			} else {
				seenMap = make(map[*BuiltObject]bool, len(seenBuf)*2)
				for i := 0; i < seenLen; i++ {
					seenMap[seenBuf[i]] = true
				}
				seenMap[cur] = true
			}
		}
		if cur.EventMode == scene.EventNone {
			return true
		}
	}
	return false
}

func builtObjectOwnInteractive(bo *BuiltObject) bool {
	if bo == nil || bo.EventMode != scene.EventAuto {
		return false
	}
	return bo.OnPointerCapture != nil ||
		bo.OnPointer != nil ||
		bo.OnPointerDown != nil ||
		bo.OnPointerUp != nil ||
		bo.OnPointerMove != nil ||
		bo.OnPointerEnter != nil ||
		bo.OnPointerLeave != nil ||
		bo.OnPointerCancel != nil ||
		bo.OnWheel != nil ||
		bo.Cursor != core.CursorAuto
}

func chainInteractive(bo *BuiltObject) bool {
	var seenBuf [16]*BuiltObject
	seenLen := 0
	var seenMap map[*BuiltObject]bool
	for cur := bo; cur != nil; cur = cur.Parent {
		if seenMap != nil {
			if seenMap[cur] {
				break
			}
			seenMap[cur] = true
		} else {
			for i := 0; i < seenLen; i++ {
				if seenBuf[i] == cur {
					return false
				}
			}
			if seenLen < len(seenBuf) {
				seenBuf[seenLen] = cur
				seenLen++
			} else {
				seenMap = make(map[*BuiltObject]bool, len(seenBuf)*2)
				for i := 0; i < seenLen; i++ {
					seenMap[seenBuf[i]] = true
				}
				seenMap[cur] = true
			}
		}
		if builtObjectOwnInteractive(cur) {
			return true
		}
	}
	return false
}

func (d *BuiltPointerDispatcher) objectStillActive(bo *BuiltObject) bool {
	if d == nil || d.Scene == nil || bo == nil || bo.isDead() || !bo.WorldVisible || bo.EventMode != scene.EventAuto {
		return false
	}
	if !visibilityMatches(bo.VisibilityLayers, d.Scene.CullMask) {
		return false
	}
	if bo.Sprite != nil && bo.Polygon == nil && bo.Line == nil && bo.Skeleton == nil && bo.TilingSprite == nil && bo.NineSlice == nil && bo.Graphics == nil {
		if bo.Sprite.Alpha <= 0 || !isFinite(bo.Sprite.Alpha) {
			return false
		}
	}
	if bo.Graphics != nil && bo.Sprite == nil && bo.Polygon == nil && bo.Line == nil && bo.Skeleton == nil && bo.TilingSprite == nil && bo.NineSlice == nil {
		if bo.Graphics.Alpha <= 0 || !isFinite(bo.Graphics.Alpha) {
			return false
		}
		if bo.Graphics.Tint != 0 && bo.Graphics.Tint&0xff == 0 {
			return false
		}
	}
	if bo.Sprite != nil && bo.Graphics != nil && bo.Polygon == nil && bo.Line == nil && bo.Skeleton == nil && bo.TilingSprite == nil && bo.NineSlice == nil {
		spriteHidden := bo.Sprite.Alpha <= 0 || !isFinite(bo.Sprite.Alpha)
		graphicsHidden := bo.Graphics.Alpha <= 0 || !isFinite(bo.Graphics.Alpha) ||
			(bo.Graphics.Tint != 0 && bo.Graphics.Tint&0xff == 0)
		if spriteHidden && graphicsHidden {
			return false
		}
	}
	layer := d.Scene.Layer(bo.Layer)
	if layer == nil || !layer.Visible || !visibilityMatches(layer.VisibilityLayers, d.Scene.CullMask) {
		return false
	}
	if bo.ID != "" {
		if d.Scene.Objects[bo.ID] != bo {
			return false
		}
	}
	if !objectInBuiltTree(layer.Objects, bo) {
		return false
	}
	var buf [16]*BuiltObject
	chain := appendBuiltAncestorChain(buf[:0], bo)
	for _, n := range chain {
		if n == nil || n.isDead() || !n.WorldVisible || n.EventMode == scene.EventNone {
			return false
		}
	}
	return true
}

func objectInBuiltTree(objs []*BuiltObject, target *BuiltObject) bool {
	var visitedBuf [32]*BuiltObject
	visitedLen := 0
	var visitedMap map[*BuiltObject]bool
	var walk func(list []*BuiltObject) bool
	walk = func(list []*BuiltObject) bool {
		for _, bo := range list {
			if bo == nil {
				continue
			}
			if bo == target {
				return true
			}
			if visitedMap != nil {
				if visitedMap[bo] {
					continue
				}
				visitedMap[bo] = true
			} else {
				seen := false
				for i := 0; i < visitedLen; i++ {
					if visitedBuf[i] == bo {
						seen = true
						break
					}
				}
				if seen {
					continue
				}
				if visitedLen < len(visitedBuf) {
					visitedBuf[visitedLen] = bo
					visitedLen++
				} else {
					visitedMap = make(map[*BuiltObject]bool, len(visitedBuf)*2)
					for i := 0; i < visitedLen; i++ {
						visitedMap[visitedBuf[i]] = true
					}
					visitedMap[bo] = true
				}
			}
			if walk(bo.Children) {
				return true
			}
		}
		return false
	}
	return walk(objs)
}

func (d *BuiltPointerDispatcher) repeatOffsetForHit(hit builtHit, viewPos core.Point) (float32, float32) {
	if hit.obj == nil {
		return 0, 0
	}
	_, rawLX, rawLY := d.objectLayerPoint(hit.obj, viewPos)
	return rawLX - hit.lx, rawLY - hit.ly
}

func (d *BuiltPointerDispatcher) updateHover(st *builtPointerState, hit builtHit, ok bool, base BuiltPointerEvent) bool {
	var fullBuf [16]*BuiltObject
	var nextEntered []*BuiltObject
	if ok && hit.obj != nil {
		full := appendBuiltAncestorChain(fullBuf[:0], hit.obj)
		nextEntered = make([]*BuiltObject, 0, len(full))
		for _, n := range full {
			if n != nil && !n.isDead() && n.EventMode == scene.EventAuto {
				nextEntered = append(nextEntered, n)
			}
		}
	}

	oldChain := st.hoverChain
	common := 0
	for common < len(oldChain) && common < len(nextEntered) && oldChain[common] == nextEntered[common] {
		common++
	}
	if common == len(oldChain) && common == len(nextEntered) {
		if ok && hit.obj != nil {
			st.hoverTarget = hit.obj
			st.hoverRepeatX, st.hoverRepeatY = d.repeatOffsetForHit(hit, base.ViewPos)
		} else {
			st.hoverTarget = nil
			st.hoverRepeatX, st.hoverRepeatY = 0, 0
		}
		return false
	}

	oldRX, oldRY := st.hoverRepeatX, st.hoverRepeatY
	gen := st.hoverGen
	handled := false

	// Pop exited nodes bottom-up one by one BEFORE firing each PointerLeave so
	// re-entrant Leave()/DispatchCancel() never sees not-yet-entered nodes in hoverChain.
	st.hoverTarget = nil
	for len(st.hoverChain) > common {
		idx := len(st.hoverChain) - 1
		node := st.hoverChain[idx]
		st.hoverChain = st.hoverChain[:idx]
		if node == nil || node.isDead() {
			continue
		}
		layer, rawLX, rawLY := d.objectLayerPoint(node, base.ViewPos)
		lx, ly := rawLX-oldRX, rawLY-oldRY
		evCopy := makeBuiltHoverEvent(base, scene.PointerLeave)
		evCopy.Layer = layer
		evCopy.Target = node
		evCopy.CurrentTarget = node
		evCopy.Phase = scene.PhaseTarget
		evCopy.WorldPos = core.Point{X: core.Points(lx), Y: core.Points(ly)}
		evCopy.LocalPos = objectLocalPoint(node, lx, ly)
		if invokeBuiltTargetCallbacks(node, &evCopy) {
			handled = true
		}
		if d.pointers[base.PointerID] != st || st.hoverGen != gen {
			return handled
		}
	}

	// Push newly entered nodes top-down one by one before firing each PointerEnter.
	if common < len(nextEntered) {
		newRX, newRY := d.repeatOffsetForHit(hit, base.ViewPos)
		st.hoverRepeatX, st.hoverRepeatY = newRX, newRY
		for i := common; i < len(nextEntered); i++ {
			node := nextEntered[i]
			if node == nil || node.isDead() || node.EventMode != scene.EventAuto {
				continue
			}
			st.hoverChain = append(st.hoverChain, node)
			st.hoverTarget = node
			evCopy := makeBuiltHoverEvent(base, scene.PointerEnter)
			evCopy.Layer = hit.layer
			evCopy.Target = node
			evCopy.CurrentTarget = node
			evCopy.Phase = scene.PhaseTarget
			evCopy.WorldPos = core.Point{X: core.Points(hit.lx), Y: core.Points(hit.ly)}
			evCopy.LocalPos = objectLocalPoint(node, hit.lx, hit.ly)
			if invokeBuiltTargetCallbacks(node, &evCopy) {
				handled = true
			}
			if d.pointers[base.PointerID] != st || st.hoverGen != gen {
				return handled
			}
		}
		if ok && hit.obj != nil {
			st.hoverTarget = hit.obj
		}
	} else if len(st.hoverChain) > 0 {
		if ok && hit.obj != nil {
			st.hoverTarget = hit.obj
			st.hoverRepeatX, st.hoverRepeatY = d.repeatOffsetForHit(hit, base.ViewPos)
		} else {
			st.hoverTarget = st.hoverChain[len(st.hoverChain)-1]
		}
	} else {
		st.hoverRepeatX, st.hoverRepeatY = 0, 0
	}
	return handled
}

func (d *BuiltPointerDispatcher) fireLeaveChain(exited []*BuiltObject, repeatX, repeatY float32, base BuiltPointerEvent) bool {
	handled := false
	for i := len(exited) - 1; i >= 0; i-- {
		node := exited[i]
		if node == nil || node.isDead() {
			continue
		}
		layer, rawLX, rawLY := d.objectLayerPoint(node, base.ViewPos)
		lx, ly := rawLX-repeatX, rawLY-repeatY
		evCopy := makeBuiltHoverEvent(base, scene.PointerLeave)
		evCopy.Layer = layer
		evCopy.Target = node
		evCopy.CurrentTarget = node
		evCopy.Phase = scene.PhaseTarget
		evCopy.WorldPos = core.Point{X: core.Points(lx), Y: core.Points(ly)}
		evCopy.LocalPos = objectLocalPoint(node, lx, ly)
		if invokeBuiltTargetCallbacks(node, &evCopy) {
			handled = true
		}
	}
	return handled
}

func (d *BuiltPointerDispatcher) deliverEmpty(ev BuiltPointerEvent) bool {
	ev.WorldPos = ev.ViewPos
	ev.LocalPos = ev.ViewPos
	ran := false
	if d.OnCapture != nil {
		ev.Phase = scene.PhaseCapture
		d.OnCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}
	if d.OnBubble != nil {
		ev.Phase = scene.PhaseBubble
		d.OnBubble(&ev)
		ran = true
	}
	return ran
}

func (d *BuiltPointerDispatcher) propagate(target *BuiltObject, layer *BuiltLayer, lx, ly float32, ev BuiltPointerEvent) bool {
	var buf [16]*BuiltObject
	chain := appendBuiltAncestorChain(buf[:0], target)
	if len(chain) == 0 {
		return false
	}
	for _, n := range chain {
		if n == nil || n.isDead() || !n.WorldVisible || n.EventMode == scene.EventNone {
			return false
		}
	}
	ev.Layer = layer
	ev.Target = target
	ev.WorldPos = core.Point{X: core.Points(lx), Y: core.Points(ly)}

	ran := false

	// PhaseCapture: Dispatcher -> ancestors from root down to direct parent.
	if d.OnCapture != nil {
		ev.Phase = scene.PhaseCapture
		ev.CurrentTarget = nil
		ev.LocalPos = ev.WorldPos
		d.OnCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}
	for i := 0; i < len(chain)-1; i++ {
		node := chain[i]
		if node == nil || node.isDead() || node.EventMode != scene.EventAuto {
			continue
		}
		if node.OnPointerCapture == nil {
			continue
		}
		ev.Phase = scene.PhaseCapture
		ev.CurrentTarget = node
		ev.LocalPos = objectLocalPoint(node, lx, ly)
		node.OnPointerCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}

	// PhaseTarget: Target receives capture hook (if set), OnPointer, and typed callback.
	if !target.isDead() && target.EventMode == scene.EventAuto {
		ev.Phase = scene.PhaseTarget
		ev.CurrentTarget = target
		ev.LocalPos = objectLocalPoint(target, lx, ly)
		if target.OnPointerCapture != nil {
			target.OnPointerCapture(&ev)
			ran = true
			if ev.ImmediatePropagationStopped() {
				return ran
			}
		}
		if invokeBuiltTargetCallbacks(target, &ev) {
			ran = true
		}
		if ev.PropagationStopped() {
			return ran
		}
	}

	// PhaseBubble: Ancestors from direct parent up to root -> Dispatcher.
	for i := len(chain) - 2; i >= 0; i-- {
		node := chain[i]
		if node == nil || node.isDead() || node.EventMode != scene.EventAuto {
			continue
		}
		ev.Phase = scene.PhaseBubble
		ev.CurrentTarget = node
		ev.LocalPos = objectLocalPoint(node, lx, ly)
		if invokeBuiltTargetCallbacks(node, &ev) {
			ran = true
		}
		if ev.PropagationStopped() {
			return ran
		}
	}
	if d.OnBubble != nil {
		ev.Phase = scene.PhaseBubble
		ev.CurrentTarget = nil
		ev.LocalPos = ev.WorldPos
		d.OnBubble(&ev)
		ran = true
	}
	return ran
}

func invokeBuiltTargetCallbacks(bo *BuiltObject, ev *BuiltPointerEvent) bool {
	ran := false
	if bo.OnPointer != nil {
		bo.OnPointer(ev)
		ran = true
		if ev.ImmediatePropagationStopped() {
			return ran
		}
	}
	if cb := builtObjectTypedHandler(bo, ev.Type); cb != nil {
		cb(ev)
		ran = true
	}
	return ran
}

func builtObjectTypedHandler(bo *BuiltObject, typ scene.PointerEventType) func(*BuiltPointerEvent) {
	switch typ {
	case scene.PointerDown:
		return bo.OnPointerDown
	case scene.PointerUp:
		return bo.OnPointerUp
	case scene.PointerMove:
		return bo.OnPointerMove
	case scene.PointerEnter:
		return bo.OnPointerEnter
	case scene.PointerLeave:
		return bo.OnPointerLeave
	case scene.PointerCancel:
		return bo.OnPointerCancel
	case scene.PointerWheel:
		return bo.OnWheel
	default:
		return nil
	}
}

func (d *BuiltPointerDispatcher) objectLayerPoint(bo *BuiltObject, viewPos core.Point) (*BuiltLayer, float32, float32) {
	if d == nil || d.Scene == nil || bo == nil {
		return nil, float32(viewPos.X), float32(viewPos.Y)
	}
	layer := d.Scene.Layer(bo.Layer)
	if layer == nil {
		return nil, float32(viewPos.X), float32(viewPos.Y)
	}
	scale := layer.effectiveScale()
	if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
		return layer, float32(viewPos.X), float32(viewPos.Y)
	}
	var vw, vh float32
	if d.Scene.Doc != nil {
		vw, vh = d.Scene.Doc.VirtualWidth, d.Scene.Doc.VirtualHeight
	}
	lx, ly := d.Scene.viewToLayerContent(layer, vw, vh, scale, float32(viewPos.X), float32(viewPos.Y))
	return layer, lx, ly
}

func objectLocalPoint(bo *BuiltObject, lx, ly float32) core.Point {
	if bo == nil || !isFinite(lx) || !isFinite(ly) {
		return core.Point{}
	}
	if bo.Sprite != nil {
		if lp, _, _, ok := builtSpriteToLocal(bo, lx, ly); ok {
			return core.Point{X: core.Points(lp.X), Y: core.Points(lp.Y)}
		}
	}
	if inv, ok := bo.World.Invert(); ok {
		p := inv.TransformPoint(math2d.Vec2{X: lx, Y: ly})
		if isFinite(p.X) && isFinite(p.Y) {
			return core.Point{X: core.Points(p.X), Y: core.Points(p.Y)}
		}
	}
	return core.Point{X: core.Points(lx), Y: core.Points(ly)}
}

func isFinitePointCore(p core.Point) bool {
	return isFinite(float32(p.X)) && isFinite(float32(p.Y))
}
