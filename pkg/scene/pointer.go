package scene

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"runtime"
	"sync"
	"weak"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// EventMode controls how a drawable, sprite, layer, or scene object participates
// in 2D pointer hit-testing and event dispatch.
type EventMode uint8

const (
	// EventAuto is the default mode. PointerDispatcher targets participate when they define at least one pointer/input handler or a non-auto Cursor and pass pointer events through otherwise. DispatchPress and DispatchTouch stop at the topmost EventAuto hit target whether or not it has a handler, so a handler-less target still blocks presses and touches below it.
	EventAuto EventMode = iota
	// EventPassive skips the target itself during hit-testing and pointer dispatch
	// so clicks and hovers pass through its geometry, while still allowing
	// descendant subtrees (such as children of a container layer or BuiltObject)
	// to receive events.
	EventPassive
	// EventNone excludes the target (and, on containers/layers, its descendants)
	// from pointer hit-testing and event dispatch so pointer events pass through.
	EventNone
)

// String returns "auto", "passive", or "none".
func (m EventMode) String() string {
	switch m {
	case EventAuto:
		return "auto"
	case EventPassive:
		return "passive"
	case EventNone:
		return "none"
	default:
		return "auto"
	}
}

// PointerEventType names the lifecycle stage of a 2D pointer event.
type PointerEventType uint8

const (
	PointerDown PointerEventType = iota + 1
	PointerUp
	PointerMove
	PointerEnter
	PointerLeave
	PointerCancel
	PointerWheel
)

// String returns the lower-case event name (for example "pointerdown").
func (t PointerEventType) String() string {
	switch t {
	case PointerDown:
		return "pointerdown"
	case PointerUp:
		return "pointerup"
	case PointerMove:
		return "pointermove"
	case PointerEnter:
		return "pointerenter"
	case PointerLeave:
		return "pointerleave"
	case PointerCancel:
		return "pointercancel"
	case PointerWheel:
		return "pointerwheel"
	default:
		return "unknown"
	}
}

// EventPhase identifies the propagation stage during pointer event dispatch.
type EventPhase uint8

const (
	PhaseNone EventPhase = iota
	PhaseCapture
	PhaseTarget
	PhaseBubble
)

// String returns "none", "capture", "target", or "bubble".
func (p EventPhase) String() string {
	switch p {
	case PhaseCapture:
		return "capture"
	case PhaseTarget:
		return "target"
	case PhaseBubble:
		return "bubble"
	default:
		return "none"
	}
}

// PointerTarget identifies a hit-tested or captured target inside a Scene:
// either a custom Drawable or a Sprite inside a Batch.
// It is comparable so callers can compare targets directly or use them as map keys.
type PointerTarget struct {
	Layer    *Layer
	Drawable *Drawable
	Sprite   *sprite.Sprite
	Batch    *sprite.Batch
}

// DrawableTarget returns a PointerTarget referencing d.
func DrawableTarget(d *Drawable) PointerTarget {
	return PointerTarget{Drawable: d}
}

// SpriteTarget returns a PointerTarget referencing sp.
func SpriteTarget(sp *sprite.Sprite) PointerTarget {
	return PointerTarget{Sprite: sp}
}

// IsZero reports whether t references neither a Drawable nor a Sprite.
func (t PointerTarget) IsZero() bool {
	return t.Drawable == nil && t.Sprite == nil
}

// Same reports whether t and other refer to the same Drawable or Sprite,
// ignoring whether Layer or Batch metadata was populated.
func (t PointerTarget) Same(other PointerTarget) bool {
	if t.Drawable != nil || other.Drawable != nil {
		return t.Drawable != nil && t.Drawable == other.Drawable
	}
	if t.Sprite != nil || other.Sprite != nil {
		return t.Sprite != nil && t.Sprite == other.Sprite
	}
	return false
}

// PointerEvent describes one 2D pointer lifecycle event dispatched by PointerDispatcher.
type PointerEvent struct {
	// Type is the event kind (PointerDown, PointerUp, PointerMove, PointerEnter, PointerLeave, PointerCancel, PointerWheel).
	Type PointerEventType
	// PointerID uniquely identifies the pointer device or touch finger.
	PointerID int64
	// Button is the mouse button that changed on PointerDown or PointerUp.
	Button core.MouseButton
	// Buttons is a bitmask of currently pressed mouse buttons (bit (1 << uint(btn)) for btn > 0).
	Buttons uint32
	// Clicks is the consecutive click count on PointerDown/PointerUp when known.
	Clicks int
	// ViewPos is the pointer position in view/canvas coordinates (the same space Scene.HitTest accepts).
	ViewPos core.Point
	// ScreenPos is the pointer position in root/page coordinates when supplied (defaults to ViewPos).
	ScreenPos core.Point
	// WorldPos is the pointer position mapped into the target's layer coordinate space (world space for SpaceWorld, view space for SpaceScreen).
	WorldPos core.Point
	// LocalPos is the pointer position in the target's local coordinate space (untrimmed frame points for sprites, layer points for drawables).
	LocalPos core.Point
	// WheelDeltaX and WheelDeltaY are the scroll deltas for PointerWheel events.
	WheelDeltaX float32
	WheelDeltaY float32
	// Modifiers are the keyboard modifier keys held during the event.
	Modifiers core.Modifiers
	// Layer is the target's layer (or current layer during capture/bubble).
	Layer *Layer
	// Target is the primary hit or captured target of the event.
	Target PointerTarget
	// CurrentTarget is the target currently handling the event.
	CurrentTarget PointerTarget
	// Phase is the current dispatch phase (PhaseCapture, PhaseTarget, or PhaseBubble).
	Phase EventPhase

	propagationStopped          bool
	immediatePropagationStopped bool
	fromTouch                   bool
	buttonsExplicit             bool
}

// StopPropagation prevents further propagation phases after the current target finishes its callbacks.
func (e *PointerEvent) StopPropagation() {
	if e != nil {
		e.propagationStopped = true
	}
}

// StopImmediatePropagation prevents any remaining callbacks on the current target and all subsequent propagation phases from running.
func (e *PointerEvent) StopImmediatePropagation() {
	if e != nil {
		e.propagationStopped = true
		e.immediatePropagationStopped = true
	}
}

// PropagationStopped reports whether StopPropagation or StopImmediatePropagation was called on e.
func (e *PointerEvent) PropagationStopped() bool {
	return e != nil && e.propagationStopped
}

// ImmediatePropagationStopped reports whether StopImmediatePropagation was called on e.
func (e *PointerEvent) ImmediatePropagationStopped() bool {
	return e != nil && e.immediatePropagationStopped
}

func isFinitePoint(p core.Point) bool {
	return isFinite32(float32(p.X)) && isFinite32(float32(p.Y))
}

func drawableInteractive(d *Drawable) bool {
	if d == nil {
		return false
	}
	return d.OnPointer != nil ||
		d.OnPointerDown != nil ||
		d.OnPointerUp != nil ||
		d.OnPointerMove != nil ||
		d.OnPointerEnter != nil ||
		d.OnPointerLeave != nil ||
		d.OnPointerCancel != nil ||
		d.OnWheel != nil ||
		d.OnPress != nil ||
		d.OnTouch != nil ||
		d.Cursor != core.CursorAuto
}

func hitOptionsInteractive(o *HitOptions) bool {
	if o == nil {
		return false
	}
	return o.OnPointer != nil ||
		o.OnPointerDown != nil ||
		o.OnPointerUp != nil ||
		o.OnPointerMove != nil ||
		o.OnPointerEnter != nil ||
		o.OnPointerLeave != nil ||
		o.OnPointerCancel != nil ||
		o.OnWheel != nil ||
		o.OnPress != nil ||
		o.OnTouch != nil ||
		o.Cursor != core.CursorAuto
}

type pointerState struct {
	hovered           PointerTarget
	hoverRepeatOffset core.Point
	captured          PointerTarget
	capRepeatOffset   core.Point
	lastViewPos       core.Point
	buttons           uint32
	seq               uint64
	hoverGen          uint64
}

// PointerDispatcher tracks stateful multi-pointer hover, drag capture, cursor
// resolution, and capture/target/bubble event dispatch over a Scene.
type PointerDispatcher struct {
	// Scene is the scene hit-tested and dispatched against.
	Scene *Scene
	// OnCapture optionally runs during PhaseCapture before layer and target callbacks.
	OnCapture func(ev *PointerEvent)
	// OnBubble optionally runs during PhaseBubble after target and layer callbacks unless propagation was stopped.
	OnBubble func(ev *PointerEvent)

	pointers map[int64]*pointerState
	seq      uint64
}

// NewPointerDispatcher returns a stateful PointerDispatcher bound to s.
func NewPointerDispatcher(s *Scene) *PointerDispatcher {
	return &PointerDispatcher{
		Scene:    s,
		pointers: make(map[int64]*pointerState),
	}
}

// NewPointerDispatcher returns a stateful PointerDispatcher bound to s.
func (s *Scene) NewPointerDispatcher() *PointerDispatcher {
	return NewPointerDispatcher(s)
}

func (d *PointerDispatcher) state(pointerID int64, create bool) *pointerState {
	if d == nil {
		return nil
	}
	if d.pointers == nil {
		if !create {
			return nil
		}
		d.pointers = make(map[int64]*pointerState)
	}
	st := d.pointers[pointerID]
	if st == nil && create {
		st = &pointerState{}
		d.pointers[pointerID] = st
	}
	return st
}

// Capture locks pointerID to target so subsequent PointerMove, PointerUp, and
// PointerCancel events route directly to target even when the pointer moves
// outside target's hit geometry, until ReleaseCapture, PointerUp, or PointerCancel.
// Returns false when target is missing from the scene, hidden, invisible, or disabled.
func (d *PointerDispatcher) Capture(pointerID int64, target PointerTarget) bool {
	if d == nil || d.Scene == nil || target.IsZero() {
		return false
	}
	resolved, active := d.findActiveTarget(target)
	if !active {
		return false
	}
	st := d.state(pointerID, true)
	d.seq++
	st.seq = d.seq
	st.captured = resolved
	if st.hovered.Same(resolved) {
		st.capRepeatOffset = st.hoverRepeatOffset
	} else {
		st.capRepeatOffset = core.Point{}
	}
	return true
}

// ReleaseCapture releases any active pointer capture for pointerID, reporting whether one was active.
func (d *PointerDispatcher) ReleaseCapture(pointerID int64) bool {
	st := d.state(pointerID, false)
	if st == nil || st.captured.IsZero() {
		return false
	}
	st.captured = PointerTarget{}
	st.capRepeatOffset = core.Point{}
	return true
}

// Captured returns the target currently capturing pointerID, if it is still active in the scene.
func (d *PointerDispatcher) Captured(pointerID int64) (PointerTarget, bool) {
	st := d.state(pointerID, false)
	if st == nil || st.captured.IsZero() {
		return PointerTarget{}, false
	}
	resolved, active := d.findActiveTarget(st.captured)
	if !active {
		st.captured = PointerTarget{}
		st.capRepeatOffset = core.Point{}
		return PointerTarget{}, false
	}
	st.captured = resolved
	return resolved, true
}

// Hovered returns the target currently hovered by pointerID, if any.
func (d *PointerDispatcher) Hovered(pointerID int64) (PointerTarget, bool) {
	st := d.state(pointerID, false)
	if st == nil || st.hovered.IsZero() {
		return PointerTarget{}, false
	}
	return st.hovered, true
}

// Cursor returns the resolved hover/drag cursor hint across active pointers:
// the most recently updated active captured target's cursor if any pointer holds capture,
// otherwise the most recently updated active hovered target's cursor, defaulting to core.CursorDefault.
func (d *PointerDispatcher) Cursor() core.Cursor {
	if d == nil || d.Scene == nil || len(d.pointers) == 0 {
		return core.CursorDefault
	}
	var bestCap *pointerState
	var bestCapTarget PointerTarget
	var bestHover *pointerState
	var bestHoverTarget PointerTarget
	for _, st := range d.pointers {
		if st == nil {
			continue
		}
		if !st.captured.IsZero() {
			if resolved, active := d.findActiveTarget(st.captured); active {
				if bestCap == nil || st.seq > bestCap.seq {
					bestCap = st
					bestCapTarget = resolved
				}
			}
		}
		if !st.hovered.IsZero() {
			if resolved, active := d.findActiveTarget(st.hovered); active {
				if bestHover == nil || st.seq > bestHover.seq {
					bestHover = st
					bestHoverTarget = resolved
				}
			}
		}
	}
	if bestCap != nil {
		if c := d.cursorForActiveTarget(bestCapTarget); c != core.CursorAuto {
			return c
		}
		return core.CursorDefault
	}
	if bestHover != nil {
		if c := d.cursorForActiveTarget(bestHoverTarget); c != core.CursorAuto {
			return c
		}
	}
	return core.CursorDefault
}

// CursorFor returns the resolved cursor hint for a specific pointerID, defaulting to core.CursorDefault.
func (d *PointerDispatcher) CursorFor(pointerID int64) core.Cursor {
	if d == nil || d.Scene == nil {
		return core.CursorDefault
	}
	st := d.state(pointerID, false)
	if st == nil {
		return core.CursorDefault
	}
	if !st.captured.IsZero() {
		if resolved, active := d.findActiveTarget(st.captured); active {
			if c := d.cursorForActiveTarget(resolved); c != core.CursorAuto {
				return c
			}
			return core.CursorDefault
		}
	}
	if !st.hovered.IsZero() {
		if resolved, active := d.findActiveTarget(st.hovered); active {
			if c := d.cursorForActiveTarget(resolved); c != core.CursorAuto {
				return c
			}
		}
	}
	return core.CursorDefault
}

func (d *PointerDispatcher) cursorForActiveTarget(t PointerTarget) core.Cursor {
	if t.Layer == nil || !t.Layer.Visible || t.Layer.EventMode == EventNone || !layerVisibleForMask(t.Layer.VisibilityLayers, d.Scene.CullMask) {
		return core.CursorAuto
	}
	if t.Drawable != nil {
		if !t.Drawable.Visible || t.Drawable.EventMode != EventAuto {
			return core.CursorAuto
		}
		if t.Drawable.Cursor != core.CursorAuto {
			return t.Drawable.Cursor
		}
	} else if t.Sprite != nil && d.Scene != nil && d.Scene.spriteHits != nil {
		opts := d.Scene.spriteHits[t.Sprite]
		if opts.Ignore || opts.EventMode != EventAuto {
			return core.CursorAuto
		}
		if opts.Cursor != core.CursorAuto {
			return opts.Cursor
		}
	}
	if t.Layer.Cursor != core.CursorAuto {
		return t.Layer.Cursor
	}
	return core.CursorAuto
}

// DispatchDown dispatches a PointerDown event for pointerID at viewPos.
func (d *PointerDispatcher) DispatchDown(pointerID int64, viewPos core.Point, button core.MouseButton, mods core.Modifiers) bool {
	return d.Dispatch(PointerEvent{
		Type:      PointerDown,
		PointerID: pointerID,
		Button:    button,
		Clicks:    1,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchMove dispatches a PointerMove event for pointerID at viewPos, updating hover enter/leave transitions.
func (d *PointerDispatcher) DispatchMove(pointerID int64, viewPos core.Point, mods core.Modifiers) bool {
	return d.Dispatch(PointerEvent{
		Type:      PointerMove,
		PointerID: pointerID,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchUp dispatches a PointerUp event for pointerID at viewPos, releasing any active capture afterwards and reconciling hover state.
func (d *PointerDispatcher) DispatchUp(pointerID int64, viewPos core.Point, button core.MouseButton, mods core.Modifiers) bool {
	return d.Dispatch(PointerEvent{
		Type:      PointerUp,
		PointerID: pointerID,
		Button:    button,
		Clicks:    1,
		ViewPos:   viewPos,
		ScreenPos: viewPos,
		Modifiers: mods,
	})
}

// DispatchCancel dispatches a PointerCancel event for pointerID, releasing capture and clearing hover state.
func (d *PointerDispatcher) DispatchCancel(pointerID int64) bool {
	st := d.state(pointerID, false)
	var pos core.Point
	if st != nil {
		pos = st.lastViewPos
	}
	return d.Dispatch(PointerEvent{
		Type:      PointerCancel,
		PointerID: pointerID,
		ViewPos:   pos,
		ScreenPos: pos,
	})
}

// DispatchWheel dispatches a PointerWheel event for pointerID at viewPos with scroll deltas (deltaX, deltaY).
func (d *PointerDispatcher) DispatchWheel(pointerID int64, viewPos core.Point, deltaX, deltaY float32, mods core.Modifiers) bool {
	return d.Dispatch(PointerEvent{
		Type:        PointerWheel,
		PointerID:   pointerID,
		ViewPos:     viewPos,
		ScreenPos:   viewPos,
		WheelDeltaX: deltaX,
		WheelDeltaY: deltaY,
		Modifiers:   mods,
	})
}

// Leave clears hover state for pointerID, firing PointerLeave on its hovered target if any.
func (d *PointerDispatcher) Leave(pointerID int64) bool {
	if d == nil || d.Scene == nil {
		return false
	}
	st := d.state(pointerID, false)
	if st == nil {
		return false
	}
	st.hoverGen++
	if st.hovered.IsZero() {
		if st.captured.IsZero() && st.buttons == 0 {
			delete(d.pointers, pointerID)
		}
		return false
	}
	old := st.hovered
	oldOff := st.hoverRepeatOffset
	st.hovered = PointerTarget{}
	st.hoverRepeatOffset = core.Point{}
	ev := PointerEvent{
		Type:      PointerLeave,
		PointerID: pointerID,
		Buttons:   st.buttons,
		ViewPos:   st.lastViewPos,
		ScreenPos: st.lastViewPos,
	}
	ran := d.deliverHoverTransition(old, oldOff, ev)
	if cur := d.pointers[pointerID]; cur == st && st.hovered.IsZero() && st.captured.IsZero() && st.buttons == 0 {
		delete(d.pointers, pointerID)
	}
	return ran
}

// LeaveAll fires PointerLeave on every currently hovered pointer and clears hover state.
func (d *PointerDispatcher) LeaveAll() bool {
	if d == nil || d.Scene == nil || len(d.pointers) == 0 {
		return false
	}
	ids := make([]int64, 0, len(d.pointers))
	for id, st := range d.pointers {
		if st != nil && !st.hovered.IsZero() {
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
func (d *PointerDispatcher) HandleMouseMove(ev core.MouseEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	pev := PointerEvent{
		Type:      PointerMove,
		PointerID: 0,
		Button:    ev.PressedButton,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	}
	if ev.PressedButton == core.MouseButtonNone {
		// Explicitly report no buttons pressed so buttons released outside the window clear stale state.
		pev.Buttons = 0
		pev.buttonsExplicit = true
	}
	return d.Dispatch(pev)
}

// HandleMouseDown adapts an NSGo core.MouseButtonEvent to PointerDown on pointer ID 0.
func (d *PointerDispatcher) HandleMouseDown(ev core.MouseButtonEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	return d.Dispatch(PointerEvent{
		Type:      PointerDown,
		PointerID: 0,
		Button:    ev.Button,
		Clicks:    ev.Clicks,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	})
}

// HandleMouseUp adapts an NSGo core.MouseButtonEvent to PointerUp on pointer ID 0.
func (d *PointerDispatcher) HandleMouseUp(ev core.MouseButtonEvent) bool {
	screen := ev.PagePosition
	if screen == (core.Point{}) {
		screen = ev.Position
	}
	return d.Dispatch(PointerEvent{
		Type:      PointerUp,
		PointerID: 0,
		Button:    ev.Button,
		Clicks:    ev.Clicks,
		ViewPos:   ev.Position,
		ScreenPos: screen,
		Modifiers: ev.Modifiers,
	})
}

// HandleWheel adapts an NSGo core.WheelEvent to PointerWheel on pointer ID 0.
func (d *PointerDispatcher) HandleWheel(ev core.WheelEvent) bool {
	return d.Dispatch(PointerEvent{
		Type:        PointerWheel,
		PointerID:   0,
		ViewPos:     ev.Position,
		ScreenPos:   ev.Position,
		WheelDeltaX: float32(ev.Delta.X),
		WheelDeltaY: float32(ev.Delta.Y),
		Modifiers:   ev.Modifiers,
	})
}

// HandleTouch adapts an NSGo core.TouchEvent (one or more fingers) to PointerDown,
// PointerMove, PointerUp, or PointerCancel keyed by each finger's Touch.ID.
// Lifted or cancelled touch fingers fire PointerLeave and release their tracked state.
func (d *PointerDispatcher) HandleTouch(ev core.TouchEvent) bool {
	if d == nil || d.Scene == nil || len(ev.Touches) == 0 {
		return false
	}
	var typ PointerEventType
	switch ev.Phase {
	case core.TouchStart:
		typ = PointerDown
	case core.TouchMove:
		typ = PointerMove
	case core.TouchEnd:
		typ = PointerUp
	case core.TouchCancel:
		typ = PointerCancel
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
		if d.Dispatch(PointerEvent{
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

// Dispatch processes one PointerEvent through hit testing, hover transitions,
// pointer capture, and capture -> target -> bubble delivery, returning whether
// any handler ran.
func (d *PointerDispatcher) Dispatch(ev PointerEvent) bool {
	if d == nil || d.Scene == nil {
		return false
	}
	switch ev.Type {
	case PointerDown, PointerUp, PointerMove, PointerWheel:
		if !isFinitePoint(ev.ViewPos) {
			return false
		}
		if ev.Type == PointerWheel && (!isFinite32(ev.WheelDeltaX) || !isFinite32(ev.WheelDeltaY)) {
			return false
		}
	case PointerCancel:
		if !isFinitePoint(ev.ViewPos) {
			ev.ViewPos = core.Point{}
		}
	default:
		return false
	}
	if !isFinitePoint(ev.ScreenPos) || (ev.ScreenPos == (core.Point{}) && ev.ViewPos != (core.Point{})) {
		ev.ScreenPos = ev.ViewPos
	}

	st := d.state(ev.PointerID, true)
	d.seq++
	st.seq = d.seq
	if ev.Type != PointerCancel {
		st.lastViewPos = ev.ViewPos
	} else if ev.ViewPos == (core.Point{}) {
		ev.ViewPos = st.lastViewPos
		ev.ScreenPos = st.lastViewPos
	}

	// Synchronize button bitmask without clobbering multi-button holds on move
	// while still clearing stale bits when HandleMouseMove reports MouseButtonNone.
	if ev.buttonsExplicit {
		st.buttons = ev.Buttons
	} else if ev.Buttons != 0 {
		st.buttons = ev.Buttons
	} else {
		switch ev.Type {
		case PointerDown:
			if ev.Button != core.MouseButtonNone {
				st.buttons |= 1 << uint(ev.Button)
			}
		case PointerUp:
			if ev.Button != core.MouseButtonNone {
				st.buttons &^= 1 << uint(ev.Button)
			}
		case PointerMove:
			if ev.Button != core.MouseButtonNone {
				st.buttons |= 1 << uint(ev.Button)
			}
		case PointerCancel:
			st.buttons = 0
		}
		ev.Buttons = st.buttons
	}

	// PointerCancel targets active captured target (or hovered target), releases capture, clears hover, and cleans up state.
	if ev.Type == PointerCancel {
		st.hoverGen++
		var target PointerTarget
		var targetOff core.Point
		if !st.captured.IsZero() {
			if resolved, active := d.findActiveTarget(st.captured); active {
				target = resolved
				targetOff = st.capRepeatOffset
			}
		}
		if target.IsZero() && !st.hovered.IsZero() {
			if resolved, active := d.findActiveTarget(st.hovered); active {
				target = resolved
				targetOff = st.hoverRepeatOffset
			}
		}
		st.captured = PointerTarget{}
		st.capRepeatOffset = core.Point{}
		prevHover := st.hovered
		prevHoverOff := st.hoverRepeatOffset
		st.hovered = PointerTarget{}
		st.hoverRepeatOffset = core.Point{}
		delete(d.pointers, ev.PointerID)

		handled := false
		if !target.IsZero() {
			handled = d.deliverToTarget(target, nil, targetOff, ev)
		}
		if !prevHover.IsZero() {
			leaveEv := makeHoverEvent(ev, PointerLeave)
			if d.deliverHoverTransition(prevHover, prevHoverOff, leaveEv) {
				handled = true
			}
		}
		return handled
	}

	// Validate any active capture against live scene visibility, removal, Alpha, and EventMode.
	var activeCap PointerTarget
	var capOff core.Point
	if !st.captured.IsZero() {
		if resolved, active := d.findActiveTarget(st.captured); active {
			st.captured = resolved
			activeCap = resolved
			capOff = st.capRepeatOffset
		} else {
			st.captured = PointerTarget{}
			st.capRepeatOffset = core.Point{}
		}
	}

	// While captured, route PointerMove, PointerUp, PointerWheel, and secondary PointerDown
	// directly to the captured target without corrupting hover state.
	if !activeCap.IsZero() {
		handled := d.deliverToTarget(activeCap, nil, capOff, ev)
		if ev.Type == PointerUp {
			st.captured = PointerTarget{}
			st.capRepeatOffset = core.Point{}
			if ev.fromTouch {
				if d.finishTouchPointer(ev.PointerID, st, ev) {
					handled = true
				}
			} else {
				// Reconcile hover at the release position so hover state stays accurate after dragging off-target.
				hit, ok := d.pickInteractive(ev.ViewPos)
				var next PointerTarget
				var hitPtr *HitResult
				if ok {
					next = targetFromHit(hit)
					hitPtr = &hit
				}
				if d.updateHover(st, next, hitPtr, ev) {
					handled = true
				}
			}
		}
		return handled
	}

	// Pick topmost interactive target at ViewPos.
	hit, ok := d.pickInteractive(ev.ViewPos)
	var target PointerTarget
	var hitPtr *HitResult
	if ok {
		target = targetFromHit(hit)
		hitPtr = &hit
	}

	handled := false
	if d.updateHover(st, target, hitPtr, ev) {
		handled = true
	}

	if !target.IsZero() {
		if d.deliverToTarget(target, hitPtr, core.Point{}, ev) {
			handled = true
		}
	} else {
		// Still allow dispatcher-level capture/bubble listeners to observe events on empty space if registered.
		if d.deliverEmpty(ev) {
			handled = true
		}
	}

	if ev.Type == PointerUp {
		if !st.captured.IsZero() {
			st.captured = PointerTarget{}
			st.capRepeatOffset = core.Point{}
		}
		if ev.fromTouch {
			if d.finishTouchPointer(ev.PointerID, st, ev) {
				handled = true
			}
		}
	}
	return handled
}

func (d *PointerDispatcher) finishTouchPointer(pointerID int64, st *pointerState, base PointerEvent) bool {
	if d.pointers[pointerID] != st {
		return false
	}
	st.hoverGen++
	old := st.hovered
	oldOff := st.hoverRepeatOffset
	st.hovered = PointerTarget{}
	st.hoverRepeatOffset = core.Point{}
	st.captured = PointerTarget{}
	st.capRepeatOffset = core.Point{}
	delete(d.pointers, pointerID)
	if old.IsZero() {
		return false
	}
	return d.deliverHoverTransition(old, oldOff, makeHoverEvent(base, PointerLeave))
}

func makeHoverEvent(base PointerEvent, typ PointerEventType) PointerEvent {
	return PointerEvent{
		Type:      typ,
		PointerID: base.PointerID,
		Buttons:   base.Buttons,
		ViewPos:   base.ViewPos,
		ScreenPos: base.ScreenPos,
		Modifiers: base.Modifiers,
	}
}

func targetFromHit(h HitResult) PointerTarget {
	return PointerTarget{
		Layer:    h.Layer,
		Drawable: h.Drawable,
		Sprite:   h.Sprite,
		Batch:    h.Batch,
	}
}

func (d *PointerDispatcher) pickInteractive(viewPos core.Point) (HitResult, bool) {
	var best HitResult
	found := false
	d.Scene.walkHits(viewPos, func(r HitResult) bool {
		if r.Drawable != nil {
			if r.Drawable.EventMode != EventAuto {
				return true
			}
			if !drawableInteractive(r.Drawable) && !layerHasPointerHooks(r.Layer) {
				return true
			}
			best = r
			found = true
			return false
		}
		if r.Sprite != nil {
			var opts HitOptions
			if d.Scene.spriteHits != nil {
				opts = d.Scene.spriteHits[r.Sprite]
			}
			if opts.Ignore || opts.EventMode != EventAuto {
				return true
			}
			if !hitOptionsInteractive(&opts) && !layerHasPointerHooks(r.Layer) {
				return true
			}
			best = r
			found = true
			return false
		}
		return true
	})
	return best, found
}

func layerHasPointerHooks(l *Layer) bool {
	if l == nil || l.EventMode != EventAuto {
		return false
	}
	return l.OnPointerCapture != nil || l.OnPointer != nil || l.Cursor != core.CursorAuto
}

func (d *PointerDispatcher) repeatOffsetForHit(hit *HitResult) core.Point {
	if hit == nil || hit.Layer == nil {
		return core.Point{}
	}
	raw := d.Scene.viewToLayerPoint(hit.Layer, hit.ViewPoint)
	return core.Point{
		X: raw.X - hit.Point.X,
		Y: raw.Y - hit.Point.Y,
	}
}

func (d *PointerDispatcher) updateHover(st *pointerState, next PointerTarget, nextHit *HitResult, base PointerEvent) bool {
	if st.hovered.Same(next) {
		if !next.IsZero() {
			st.hovered = next
			st.hoverRepeatOffset = d.repeatOffsetForHit(nextHit)
		}
		return false
	}
	old := st.hovered
	oldOff := st.hoverRepeatOffset
	gen := st.hoverGen
	handled := false

	// Clear hover BEFORE firing PointerLeave so re-entrant Leave/Cancel never sees next as hovered.
	st.hovered = PointerTarget{}
	st.hoverRepeatOffset = core.Point{}
	if !old.IsZero() {
		leaveEv := makeHoverEvent(base, PointerLeave)
		if d.deliverHoverTransition(old, oldOff, leaveEv) {
			handled = true
		}
		// Abort pending enter if OnPointerLeave re-entrantly called Leave, Cancel, or another dispatch.
		if d.pointers[base.PointerID] != st || st.hoverGen != gen || !st.hovered.IsZero() {
			return handled
		}
	}
	if !next.IsZero() {
		if _, active := d.findActiveTarget(next); !active {
			return handled
		}
		st.hovered = next
		st.hoverRepeatOffset = d.repeatOffsetForHit(nextHit)
		enterEv := makeHoverEvent(base, PointerEnter)
		if d.deliverHoverTransitionWithHit(next, nextHit, enterEv) {
			handled = true
		}
	}
	return handled
}

func (d *PointerDispatcher) deliverHoverTransition(target PointerTarget, repeatOff core.Point, ev PointerEvent) bool {
	resolved := d.resolveTargetAny(target)
	ev.Target = resolved
	ev.CurrentTarget = resolved
	ev.Layer = resolved.Layer
	ev.Phase = PhaseTarget
	d.populatePositions(&ev, resolved, nil, repeatOff)
	return d.invokeTargetCallbacks(resolved, &ev)
}

func (d *PointerDispatcher) deliverHoverTransitionWithHit(target PointerTarget, hit *HitResult, ev PointerEvent) bool {
	resolved := d.resolveTargetAny(target)
	ev.Target = resolved
	ev.CurrentTarget = resolved
	ev.Layer = resolved.Layer
	ev.Phase = PhaseTarget
	d.populatePositions(&ev, resolved, hit, core.Point{})
	return d.invokeTargetCallbacks(resolved, &ev)
}

func (d *PointerDispatcher) deliverEmpty(ev PointerEvent) bool {
	ev.WorldPos = ev.ViewPos
	ev.LocalPos = ev.ViewPos
	ran := false
	if d.OnCapture != nil {
		ev.Phase = PhaseCapture
		d.OnCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}
	if d.OnBubble != nil {
		ev.Phase = PhaseBubble
		d.OnBubble(&ev)
		ran = true
	}
	return ran
}

func (d *PointerDispatcher) deliverToTarget(target PointerTarget, hit *HitResult, repeatOff core.Point, ev PointerEvent) bool {
	ev.Target = target
	ev.Layer = target.Layer
	d.populatePositions(&ev, target, hit, repeatOff)

	ran := false

	// PhaseCapture: Dispatcher -> Layer.
	if d.OnCapture != nil {
		ev.Phase = PhaseCapture
		ev.CurrentTarget = PointerTarget{}
		d.OnCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}
	if target.Layer != nil && target.Layer.EventMode == EventAuto && target.Layer.OnPointerCapture != nil {
		ev.Phase = PhaseCapture
		ev.CurrentTarget = PointerTarget{Layer: target.Layer}
		target.Layer.OnPointerCapture(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}

	// PhaseTarget: Target callbacks.
	ev.Phase = PhaseTarget
	ev.CurrentTarget = target
	if d.invokeTargetCallbacks(target, &ev) {
		ran = true
	}
	if ev.PropagationStopped() {
		return ran
	}

	// PhaseBubble: Layer -> Dispatcher.
	if target.Layer != nil && target.Layer.EventMode == EventAuto && target.Layer.OnPointer != nil {
		ev.Phase = PhaseBubble
		ev.CurrentTarget = PointerTarget{Layer: target.Layer}
		target.Layer.OnPointer(&ev)
		ran = true
		if ev.PropagationStopped() {
			return ran
		}
	}
	if d.OnBubble != nil {
		ev.Phase = PhaseBubble
		ev.CurrentTarget = PointerTarget{}
		d.OnBubble(&ev)
		ran = true
	}
	return ran
}

func (d *PointerDispatcher) invokeTargetCallbacks(target PointerTarget, ev *PointerEvent) bool {
	ran := false
	if target.Drawable != nil {
		dr := target.Drawable
		if dr.OnPointer != nil {
			dr.OnPointer(ev)
			ran = true
			if ev.ImmediatePropagationStopped() {
				return ran
			}
		}
		if cb := drawableTypedHandler(dr, ev.Type); cb != nil {
			cb(ev)
			ran = true
		}
		return ran
	}
	if target.Sprite != nil && d.Scene != nil && d.Scene.spriteHits != nil {
		opts := d.Scene.spriteHits[target.Sprite]
		if opts.OnPointer != nil {
			opts.OnPointer(ev)
			ran = true
			if ev.ImmediatePropagationStopped() {
				return ran
			}
		}
		if cb := hitOptionsTypedHandler(&opts, ev.Type); cb != nil {
			cb(ev)
			ran = true
		}
	}
	return ran
}

func drawableTypedHandler(dr *Drawable, typ PointerEventType) func(*PointerEvent) {
	switch typ {
	case PointerDown:
		return dr.OnPointerDown
	case PointerUp:
		return dr.OnPointerUp
	case PointerMove:
		return dr.OnPointerMove
	case PointerEnter:
		return dr.OnPointerEnter
	case PointerLeave:
		return dr.OnPointerLeave
	case PointerCancel:
		return dr.OnPointerCancel
	case PointerWheel:
		return dr.OnWheel
	default:
		return nil
	}
}

func hitOptionsTypedHandler(o *HitOptions, typ PointerEventType) func(*PointerEvent) {
	switch typ {
	case PointerDown:
		return o.OnPointerDown
	case PointerUp:
		return o.OnPointerUp
	case PointerMove:
		return o.OnPointerMove
	case PointerEnter:
		return o.OnPointerEnter
	case PointerLeave:
		return o.OnPointerLeave
	case PointerCancel:
		return o.OnPointerCancel
	case PointerWheel:
		return o.OnWheel
	default:
		return nil
	}
}

func (d *PointerDispatcher) populatePositions(ev *PointerEvent, target PointerTarget, hit *HitResult, repeatOff core.Point) {
	if hit != nil {
		ev.WorldPos = hit.Point
	} else {
		raw := d.Scene.viewToLayerPoint(target.Layer, ev.ViewPos)
		ev.WorldPos = core.Point{
			X: raw.X - repeatOff.X,
			Y: raw.Y - repeatOff.Y,
		}
	}
	ev.LocalPos = ev.WorldPos
	if target.Sprite != nil {
		if lp, ok := SpriteToLocal(target.Sprite, ev.WorldPos); ok {
			ev.LocalPos = lp
		}
	}
}

func (s *Scene) viewToLayerPoint(l *Layer, viewP core.Point) core.Point {
	if s == nil || l == nil {
		return viewP
	}
	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return viewP
	}
	if l.usesCamera(s.Camera) {
		pcam := l.parallaxCamera(s.Camera)
		pt := pcam.ViewToWorld(viewP)
		return invertLayerRotScale(pt, l.Rotation, scale)
	}
	pt := core.Point{
		X: viewP.X - core.Points(l.OffsetX),
		Y: viewP.Y - core.Points(l.OffsetY),
	}
	return invertLayerRotScale(pt, l.Rotation, scale)
}

// resolveTargetAny resolves t's current Layer/Batch from d.Scene if still present,
// falling back to t itself when already removed (for cleanup PointerLeave delivery).
func (d *PointerDispatcher) resolveTargetAny(t PointerTarget) PointerTarget {
	if d == nil || d.Scene == nil || t.IsZero() {
		return t
	}
	for _, l := range d.Scene.Layers {
		if l == nil {
			continue
		}
		if found, ok := findTargetInItems(l, l.Items, t, false, nil); ok {
			return found
		}
	}
	return t
}

// findActiveTarget verifies that t still exists in d.Scene under a visible,
// non-culled, non-EventNone layer and visible ancestor groups, and that t itself
// is visible, EventAuto, and (for sprites) has positive finite Alpha and !Ignore.
func (d *PointerDispatcher) findActiveTarget(t PointerTarget) (PointerTarget, bool) {
	if d == nil || d.Scene == nil || t.IsZero() {
		return PointerTarget{}, false
	}
	if t.Drawable != nil {
		if !t.Drawable.Visible || t.Drawable.EventMode != EventAuto {
			return PointerTarget{}, false
		}
	} else if t.Sprite != nil {
		if t.Sprite.Alpha <= 0 || !isFinite32(t.Sprite.Alpha) {
			return PointerTarget{}, false
		}
		if d.Scene.spriteHits != nil {
			opts := d.Scene.spriteHits[t.Sprite]
			if opts.Ignore || opts.EventMode != EventAuto {
				return PointerTarget{}, false
			}
		}
	}
	for _, l := range d.Scene.Layers {
		if l == nil || !l.Visible || l.EventMode == EventNone || !layerVisibleForMask(l.VisibilityLayers, d.Scene.CullMask) {
			continue
		}
		if found, ok := findTargetInItems(l, l.Items, t, true, nil); ok {
			return found, true
		}
	}
	return PointerTarget{}, false
}

func findTargetInItems(l *Layer, items []Item, want PointerTarget, requireVisible bool, visited map[any]bool) (PointerTarget, bool) {
	for _, it := range items {
		if want.Drawable != nil && it.Drawable == want.Drawable {
			return PointerTarget{Layer: l, Drawable: it.Drawable}, true
		}
		if want.Sprite != nil && it.Batch != nil {
			for _, sp := range it.Batch.Sprites {
				if sp == want.Sprite {
					return PointerTarget{Layer: l, Sprite: sp, Batch: it.Batch}, true
				}
			}
		}
		if it.CanvasGroup != nil && (!requireVisible || it.CanvasGroup.Visible) {
			if visited == nil {
				visited = make(map[any]bool)
			}
			if !visited[it.CanvasGroup] {
				visited[it.CanvasGroup] = true
				if found, ok := findTargetInItems(l, it.CanvasGroup.Items, want, requireVisible, visited); ok {
					return found, true
				}
			}
		}
		if it.CachedGroup != nil && (!requireVisible || it.CachedGroup.Visible) {
			if visited == nil {
				visited = make(map[any]bool)
			}
			if !visited[it.CachedGroup] {
				visited[it.CachedGroup] = true
				if found, ok := findTargetInItems(l, it.CachedGroup.Items, want, requireVisible, visited); ok {
					return found, true
				}
			}
		}
	}
	return PointerTarget{}, false
}

// --- Alpha-threshold pixel picking ---

const (
	maxAlphaCacheEntries = 64
	maxAlphaCacheBytes   = 64 << 20 // 64 MiB cap across live cached atlas buffers
)

type decodedAlphaEntry struct {
	dataPtr *byte
	dataLen int
	version uint64
	rgba    *image.RGBA
	bytes   int
}

var (
	alphaDecodeMu    sync.RWMutex
	alphaDecodeCache = make(map[weak.Pointer[sprite.Atlas]]decodedAlphaEntry)
	alphaDecodeBytes int
)

func evictAtlasAlphaCache(wp weak.Pointer[sprite.Atlas]) {
	alphaDecodeMu.Lock()
	if ent, ok := alphaDecodeCache[wp]; ok {
		alphaDecodeBytes -= ent.bytes
		delete(alphaDecodeCache, wp)
	}
	alphaDecodeMu.Unlock()
}

func resolveAtlasAlphaRGBA(atlas *sprite.Atlas) (*image.RGBA, bool) {
	if atlas == nil {
		return nil, false
	}
	img := atlas.Image
	if img.Pixels != nil {
		if img.Pixels.Rect.Empty() {
			return nil, false
		}
		return img.Pixels, true
	}
	if len(img.Data) == 0 {
		return nil, false
	}
	dataPtr := &img.Data[0]
	dataLen := len(img.Data)
	wp := weak.Make(atlas)

	alphaDecodeMu.RLock()
	if ent, ok := alphaDecodeCache[wp]; ok &&
		ent.dataPtr == dataPtr && ent.dataLen == dataLen && ent.version == img.Version && ent.rgba != nil {
		alphaDecodeMu.RUnlock()
		return ent.rgba, true
	}
	alphaDecodeMu.RUnlock()

	decoded, _, err := image.Decode(bytes.NewReader(img.Data))
	if err != nil {
		return nil, false
	}
	rgba := toRGBA(decoded)
	if rgba == nil {
		return nil, false
	}
	entryBytes := len(rgba.Pix)

	alphaDecodeMu.Lock()
	// Prune any collected weak keys first.
	for k, ent := range alphaDecodeCache {
		if k.Value() == nil {
			alphaDecodeBytes -= ent.bytes
			delete(alphaDecodeCache, k)
		}
	}
	if prev, existed := alphaDecodeCache[wp]; existed {
		alphaDecodeBytes -= prev.bytes
		delete(alphaDecodeCache, wp)
	} else {
		runtime.AddCleanup(atlas, evictAtlasAlphaCache, wp)
	}
	if len(alphaDecodeCache) >= maxAlphaCacheEntries || alphaDecodeBytes+entryBytes > maxAlphaCacheBytes {
		clear(alphaDecodeCache)
		alphaDecodeBytes = 0
	}
	if entryBytes <= maxAlphaCacheBytes {
		alphaDecodeCache[wp] = decodedAlphaEntry{
			dataPtr: dataPtr,
			dataLen: dataLen,
			version: img.Version,
			rgba:    rgba,
			bytes:   entryBytes,
		}
		alphaDecodeBytes += entryBytes
	}
	alphaDecodeMu.Unlock()
	return rgba, true
}

func toRGBA(img image.Image) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Empty() {
		return nil
	}
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dRow := (y - b.Min.Y) * dst.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			r16, g16, b16, a16 := img.At(x, y).RGBA()
			off := dRow + (x-b.Min.X)*4
			dst.Pix[off+0] = uint8(r16 >> 8)
			dst.Pix[off+1] = uint8(g16 >> 8)
			dst.Pix[off+2] = uint8(b16 >> 8)
			dst.Pix[off+3] = uint8(a16 >> 8)
		}
	}
	return dst
}

// FrameAlphaAt reports whether the untrimmed local point local inside frame has a pixel alpha >= alphaThreshold in atlas's image.
//
// Points outside the frame's trimmed content rectangle ([OffsetX, OffsetX+W) x [OffsetY, OffsetY+H)) are transparent padding and always return false, as are points of a frame with a Mesh outside every triangle of it. A Rotated frame is sampled where the image holds its picture turned. An alphaThreshold of 0 defaults to 1 (matching any pixel with non-zero alpha). Returns false safely when atlas is nil, has no in-memory Pixels or Data, has non-finite Image.Size, or local is non-finite or out of bounds.
func FrameAlphaAt(atlas *sprite.Atlas, frame sprite.Frame, local core.Point, alphaThreshold uint8) bool {
	if atlas == nil || !isFinitePoint(local) {
		return false
	}
	if !isFinite32(frame.X) || !isFinite32(frame.Y) || !isFinite32(frame.W) || !isFinite32(frame.H) ||
		!isFinite32(frame.OffsetX) || !isFinite32(frame.OffsetY) {
		return false
	}
	if !(frame.W > 0) || !(frame.H > 0) {
		return false
	}
	u, v := float64(local.X), float64(local.Y)
	offX, offY := float64(frame.OffsetX), float64(frame.OffsetY)
	fw, fh := float64(frame.W), float64(frame.H)
	if u < offX || u >= offX+fw || v < offY || v >= offY+fh {
		return false
	}

	rgba, ok := resolveAtlasAlphaRGBA(atlas)
	if !ok {
		return false
	}

	pxPerPtX, pxPerPtY := 1.0, 1.0
	sw, sh := float64(atlas.Image.Size.Width), float64(atlas.Image.Size.Height)
	if math.IsNaN(sw) || math.IsInf(sw, 0) || math.IsNaN(sh) || math.IsInf(sh, 0) {
		return false
	}
	dx, dy := float64(rgba.Rect.Dx()), float64(rgba.Rect.Dy())
	if sw > 0 && sh > 0 {
		pxPerPtX = dx / sw
		pxPerPtY = dy / sh
	}

	var ax, ay float64
	// turned says ax runs right to left over the picture, so that the pixel at a point is the one ending at ax rather than starting there.
	turned := false
	switch {
	case frame.Mesh != nil:
		// A polygon-packed frame draws only its mesh: a point outside every triangle is transparent, and one inside samples the image where the triangle's UV put it, which also turns a Rotated frame back.
		mu, mv, ok := frameMeshImagePoint(frame.Mesh, u, v)
		if !ok {
			return false
		}
		ax, ay = mu*pxPerPtX, mv*pxPerPtY
	case frame.Rotated:
		// The image holds the picture turned a quarter turn clockwise, H wide and W high: upright column u is its row from the top, and upright row v its column from the right.
		ax = (float64(frame.X) + (offY + fh - v)) * pxPerPtX
		ay = (float64(frame.Y) + (u - offX)) * pxPerPtY
		turned = true
	default:
		ax = (float64(frame.X) + (u - offX)) * pxPerPtX
		ay = (float64(frame.Y) + (v - offY)) * pxPerPtY
	}
	if math.IsNaN(ax) || math.IsInf(ax, 0) || math.IsNaN(ay) || math.IsInf(ay, 0) || ay < 0 || ay >= dy {
		return false
	}
	var px int
	if turned {
		if ax <= 0 || ax > dx {
			return false
		}
		px = rgba.Rect.Min.X + int(math.Ceil(ax)) - 1
	} else {
		if ax < 0 || ax >= dx {
			return false
		}
		px = rgba.Rect.Min.X + int(math.Floor(ax))
	}
	py := rgba.Rect.Min.Y + int(math.Floor(ay))
	if px < rgba.Rect.Min.X || px >= rgba.Rect.Max.X || py < rgba.Rect.Min.Y || py >= rgba.Rect.Max.Y {
		return false
	}

	thresh := alphaThreshold
	if thresh == 0 {
		thresh = 1
	}
	idx := (py-rgba.Rect.Min.Y)*rgba.Stride + (px-rgba.Rect.Min.X)*4 + 3
	if idx < 0 || idx >= len(rgba.Pix) {
		return false
	}
	return rgba.Pix[idx] >= thresh
}

// frameMeshImagePoint returns where the point x, y of a frame, in untrimmed frame points, is in the atlas's image, in its points, by the first of mesh's triangles that covers it, and false when none does.
func frameMeshImagePoint(mesh *sprite.FrameMesh, x, y float64) (float64, float64, bool) {
	// eps keeps a point on the edge two triangles share inside one of them despite rounding.
	const eps = 1e-9
	n := min(len(mesh.Vertices), len(mesh.UV))
	for _, t := range mesh.Triangles {
		if uint(t[0]) >= uint(n) || uint(t[1]) >= uint(n) || uint(t[2]) >= uint(n) {
			continue
		}
		a, b, c := mesh.Vertices[t[0]], mesh.Vertices[t[1]], mesh.Vertices[t[2]]
		x0, y0 := float64(a.X), float64(a.Y)
		x1, y1 := float64(b.X), float64(b.Y)
		x2, y2 := float64(c.X), float64(c.Y)
		den := (y1-y2)*(x0-x2) + (x2-x1)*(y0-y2)
		if den == 0 || math.IsNaN(den) || math.IsInf(den, 0) {
			continue
		}
		l0 := ((y1-y2)*(x-x2) + (x2-x1)*(y-y2)) / den
		l1 := ((y2-y0)*(x-x2) + (x0-x2)*(y-y2)) / den
		l2 := 1 - l0 - l1
		if l0 < -eps || l1 < -eps || l2 < -eps {
			continue
		}
		ua, ub, uc := mesh.UV[t[0]], mesh.UV[t[1]], mesh.UV[t[2]]
		return l0*float64(ua.X) + l1*float64(ub.X) + l2*float64(uc.X), l0*float64(ua.Y) + l1*float64(ub.Y) + l2*float64(uc.Y), true
	}
	return 0, 0, false
}

// SpriteAlphaContains reports whether layer-space point p hits an opaque pixel
// (alpha >= alphaThreshold, with 0 defaulting to 1) of sp in atlas, respecting
// sp's position, origin, scale, rotation, sprite/frame FlipX and FlipY, and
// frame trim offsets. Invisible sprites (Alpha <= 0) never hit.
func SpriteAlphaContains(atlas *sprite.Atlas, sp *sprite.Sprite, p core.Point, alphaThreshold uint8) bool {
	if atlas == nil || sp == nil || sp.Alpha <= 0 || !isFinite32(sp.Alpha) {
		return false
	}
	local, ok := SpriteToLocal(sp, p)
	if !ok {
		return false
	}
	return FrameAlphaAt(atlas, sp.Frame, local, alphaThreshold)
}

// AlphaHit returns a HitFunc that tests whether a layer-space point hits a pixel
// of sp in atlas with alpha >= alphaThreshold (0 defaults to 1), respecting
// position, origin, scale, rotation, trim offsets, and sprite/frame flips.
func AlphaHit(atlas *sprite.Atlas, sp *sprite.Sprite, alphaThreshold uint8) HitFunc {
	if atlas == nil || sp == nil {
		return func(core.Point) bool { return false }
	}
	return func(p core.Point) bool {
		return SpriteAlphaContains(atlas, sp, p, alphaThreshold)
	}
}

// AlphaHitAffine returns a HitFunc that inverts an arbitrary 2D affine transform
// world (mapping stored untrimmed frame coordinates to layer space, including
// TRS, flips, and skew/shear) and tests pixel alpha >= alphaThreshold (0 defaults
// to 1) against frame in atlas.
func AlphaHitAffine(atlas *sprite.Atlas, frame sprite.Frame, world math2d.Affine, alphaThreshold uint8) HitFunc {
	if atlas == nil {
		return func(core.Point) bool { return false }
	}
	inv, ok := world.Invert()
	if !ok {
		return func(core.Point) bool { return false }
	}
	return func(p core.Point) bool {
		if !isFinitePoint(p) {
			return false
		}
		lp := inv.TransformPoint(math2d.Vec2{X: float32(p.X), Y: float32(p.Y)})
		return FrameAlphaAt(atlas, frame, core.Point{X: core.Points(lp.X), Y: core.Points(lp.Y)}, alphaThreshold)
	}
}
