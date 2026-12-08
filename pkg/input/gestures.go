package input

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// GestureKind identifies a touch gesture recognized by GestureRecognizer.
type GestureKind uint8

const (
	GestureNone GestureKind = iota
	GestureTap
	GestureDoubleTap
	GestureLongPress
	GestureSwipeLeft
	GestureSwipeRight
	GestureSwipeUp
	GestureSwipeDown
	GesturePinchIn
	GesturePinchOut
	// GesturePan fires on each Update in which two fingers move their midpoint, with the movement in GestureEvent.Delta and the midpoint in GestureEvent.Position.
	GesturePan
)

// String returns a human-readable name for g.
func (g GestureKind) String() string {
	switch g {
	case GestureNone:
		return "none"
	case GestureTap:
		return "tap"
	case GestureDoubleTap:
		return "double_tap"
	case GestureLongPress:
		return "long_press"
	case GestureSwipeLeft:
		return "swipe_left"
	case GestureSwipeRight:
		return "swipe_right"
	case GestureSwipeUp:
		return "swipe_up"
	case GestureSwipeDown:
		return "swipe_down"
	case GesturePinchIn:
		return "pinch_in"
	case GesturePinchOut:
		return "pinch_out"
	case GesturePan:
		return "pan"
	default:
		return "unknown"
	}
}

// GestureConfig tunes the thresholds used by GestureRecognizer.
//
// Any non-positive field falls back to DefaultGestureConfig.
type GestureConfig struct {
	// TapMaxDuration is the maximum press duration for GestureTap.
	TapMaxDuration time.Duration
	// TapMaxDistance is the maximum finger drift in points allowed for GestureTap and GestureLongPress.
	TapMaxDistance float32
	// DoubleTapMaxInterval is the maximum elapsed time between two taps to recognize GestureDoubleTap.
	DoubleTapMaxInterval time.Duration
	// DoubleTapMaxDistance is the maximum distance in points between two taps to recognize GestureDoubleTap.
	DoubleTapMaxDistance float32
	// LongPressDuration is how long a stationary finger must be held to fire GestureLongPress.
	LongPressDuration time.Duration
	// SwipeMinDistance is the minimum drag distance in points for a directional swipe.
	SwipeMinDistance float32
	// SwipeMinVelocity is the minimum drag speed in points per second for a directional swipe.
	SwipeMinVelocity float32
	// PinchMinDelta is the minimum change in two-finger spacing in points to fire GesturePinchIn or GesturePinchOut.
	PinchMinDelta float32
}

// DefaultGestureConfig returns balanced mobile/tablet thresholds for GestureRecognizer.
func DefaultGestureConfig() GestureConfig {
	return GestureConfig{
		TapMaxDuration:       250 * time.Millisecond,
		TapMaxDistance:       18,
		DoubleTapMaxInterval: 300 * time.Millisecond,
		DoubleTapMaxDistance: 36,
		LongPressDuration:    500 * time.Millisecond,
		SwipeMinDistance:     40,
		SwipeMinVelocity:     150,
		PinchMinDelta:        10,
	}
}

func (c GestureConfig) resolved() GestureConfig {
	def := DefaultGestureConfig()
	if c.TapMaxDuration <= 0 {
		c.TapMaxDuration = def.TapMaxDuration
	}
	if c.TapMaxDistance <= 0 {
		c.TapMaxDistance = def.TapMaxDistance
	}
	if c.DoubleTapMaxInterval <= 0 {
		c.DoubleTapMaxInterval = def.DoubleTapMaxInterval
	}
	if c.DoubleTapMaxDistance <= 0 {
		c.DoubleTapMaxDistance = def.DoubleTapMaxDistance
	}
	if c.LongPressDuration <= 0 {
		c.LongPressDuration = def.LongPressDuration
	}
	if c.SwipeMinDistance <= 0 {
		c.SwipeMinDistance = def.SwipeMinDistance
	}
	if c.SwipeMinVelocity <= 0 {
		c.SwipeMinVelocity = def.SwipeMinVelocity
	}
	if c.PinchMinDelta <= 0 {
		c.PinchMinDelta = def.PinchMinDelta
	}
	return c
}

// GestureEvent describes a single gesture recognized on a simulation step.
type GestureEvent struct {
	Kind     GestureKind
	Position core.Point
	// Scale is the current pinch ratio (currentDistance / initialDistance) for GesturePinchIn and GesturePinchOut, and 0 for non-pinch gestures.
	Scale float64
	// Delta is how far the two fingers' midpoint moved since the previous Update for GesturePan, and the zero point for other gestures.
	Delta core.Point
}

type gestureTouch struct {
	id          int
	startPos    core.Point
	pos         core.Point
	prevPos     core.Point
	startTime   time.Duration
	maxDist     float32
	longPressed bool
	usedInPinch bool
}

// GestureRecognizer deterministically recognizes taps, double-taps, long-presses, four-direction swipes, two-finger pinches, and two-finger panning from core.TouchEvent streams stepped by gameloop.Loop's Update(dt).
//
// Call OnTouch from the view (or Attach to wire it) and call Update(dt) once per gameloop.Loop.Update step before Actions.Step so gesture-bound actions trigger on that exact step.
//
// A touch that starts inside a touch region bound to the Actions g triggers, or inside a TouchControls control bound to it, belongs to that on-screen control and is ignored by g until it lifts, so a gesture and a region action never fire for the same touch. Set Ignore to claim touches for other on-screen controls.
//
// The zero value is ready to use.
type GestureRecognizer struct {
	// Config overrides default gesture thresholds. Zero fields use DefaultGestureConfig.
	Config GestureConfig
	// MapPoint, when set, transforms touch points from view coordinates before gesture recognition. Returning false ignores the point.
	MapPoint func(core.Point) (core.Point, bool)
	// OnGesture, when set, runs during Update for each gesture recognized on that step.
	OnGesture func(GestureEvent)
	// Ignore, when set, reports whether a touch that starts at a view point belongs to an on-screen control, so g ignores it until it lifts. It receives view coordinates before MapPoint. A bound Actions claims touches on its bound TouchRegions and on its TouchControls on its own; set Ignore for controls outside those.
	Ignore func(core.Point) bool
	// Wake, when set (for example to loop.MarkDirty on an OnDemand gameloop.Loop), is called when touch input arrives on g so an idle loop wakes to run Update. When Wake is nil and g is bound to an Actions with Wake set, g wakes through Actions.
	Wake func()

	actions  *Actions
	bindings map[GestureKind][]string

	now     time.Duration
	touches map[int]*gestureTouch
	// ignored holds the touches that started on an on-screen control, by ID, so they stay out of gestures whatever they do until they lift.
	ignored map[int]struct{}

	hasLastTap  bool
	lastTapTime time.Duration
	lastTapPos  core.Point

	pinchActive    bool
	pinchStartDist float32
	pinchRefDist   float32
	pinchStepDist  float32
	pinchScale     float64
	stepPinchScale float64
	pinchStepScale float64
	pendingPan     core.Point
	stepPan        core.Point
	stepPanValid   bool

	pending []GestureEvent
	current []GestureEvent
}

// NewGestureRecognizer returns a GestureRecognizer optionally wired to trigger actions on a.
func NewGestureRecognizer(a *Actions) *GestureRecognizer {
	return &GestureRecognizer{actions: a}
}

// BindActions wires g to trigger bound actions on a (or disconnects when a is nil).
func (g *GestureRecognizer) BindActions(a *Actions) {
	g.actions = a
}

// BindGesture binds action to gesture kind. When kind is recognized, g triggers action on its bound Actions. Binding GestureNone removes action's gesture bindings.
func (g *GestureRecognizer) BindGesture(action string, kind GestureKind) {
	if action == "" {
		return
	}
	if kind == GestureNone {
		g.UnbindGesture(action)
		return
	}
	if g.bindings == nil {
		g.bindings = make(map[GestureKind][]string)
	}
	if !slices.Contains(g.bindings[kind], action) {
		g.bindings[kind] = append(g.bindings[kind], action)
	}
}

// UnbindGesture removes all gesture bindings for action.
func (g *GestureRecognizer) UnbindGesture(action string) {
	for kind, list := range g.bindings {
		if i := slices.Index(list, action); i >= 0 {
			list = slices.Delete(list, i, i+1)
			if len(list) == 0 {
				delete(g.bindings, kind)
			} else {
				g.bindings[kind] = list
			}
		}
	}
}

// Triggered reports whether kind fired on the most recent Update step.
func (g *GestureRecognizer) Triggered(kind GestureKind) bool {
	for _, ev := range g.current {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

// Events returns a copy of all gestures recognized on the most recent Update step.
func (g *GestureRecognizer) Events() []GestureEvent {
	if len(g.current) == 0 {
		return nil
	}
	return slices.Clone(g.current)
}

// PinchScale returns the current two-finger pinch scale ratio (currentDistance / initialDistance), or 1 when no pinch is active.
func (g *GestureRecognizer) PinchScale() float64 {
	if g.pinchActive && g.pinchScale > 0 {
		return g.pinchScale
	}
	if g.stepPinchScale > 0 {
		return g.stepPinchScale
	}
	return 1
}

// Pan returns the movement of the two fingers' midpoint accumulated over the touch moves between the previous Update and the most recent one, and whether exactly two fingers were down at the most recent Update. A step on which the two fingers did not move reports a zero delta that is valid; a step on which a finger touched down or lifted reports only the movement after it.
func (g *GestureRecognizer) Pan() (core.Point, bool) {
	return g.stepPan, g.stepPanValid
}

// PinchCenter returns the midpoint of the two fingers after MapPoint, or the zero point when exactly two fingers are not down.
func (g *GestureRecognizer) PinchCenter() core.Point {
	return g.pinchCenter()
}

// PinchStepScale returns the ratio the two fingers' spacing changed by between the previous Update and the most recent one: 1.5 when it grew by half, 0.5 when it halved, and 1 when it did not change or a two-finger pinch is not active.
func (g *GestureRecognizer) PinchStepScale() float64 {
	if g.pinchStepScale > 0 {
		return g.pinchStepScale
	}
	return 1
}

func (g *GestureRecognizer) pinchCenter() core.Point {
	if len(g.touches) != 2 {
		return core.Point{}
	}
	a, b := g.twoTouches()
	if a == nil || b == nil {
		return core.Point{}
	}
	return core.Point{X: (a.pos.X + b.pos.X) / 2, Y: (a.pos.Y + b.pos.Y) / 2}
}

// Reset clears active touches, ignored touches, pinch state, pending tap history, and the current step's events while keeping Config, MapPoint, Ignore, OnGesture, and gesture bindings.
func (g *GestureRecognizer) Reset() {
	clear(g.touches)
	clear(g.ignored)
	g.hasLastTap = false
	g.pinchActive = false
	g.pinchStartDist = 0
	g.pinchRefDist = 0
	g.pinchStepDist = 0
	g.pinchScale = 0
	g.stepPinchScale = 0
	g.pinchStepScale = 0
	g.pendingPan = core.Point{}
	g.stepPan = core.Point{}
	g.stepPanValid = false
	g.pending = g.pending[:0]
	g.current = g.current[:0]
}

// Attach wires g.OnTouch onto v, chaining any existing v.OnTouch callback.
func (g *GestureRecognizer) Attach(v *core.View) {
	if v == nil {
		return
	}
	if prev := v.OnTouch; prev != nil {
		v.OnTouch = func(ev core.TouchEvent) { g.OnTouch(ev); prev(ev) }
	} else {
		v.OnTouch = g.OnTouch
	}
}

// Update advances the deterministic gesture clock by dt, evaluates held long-presses, promotes pending touch gestures into the current step, raises GesturePan for a step in which two fingers moved their midpoint, and triggers any bound Actions.
func (g *GestureRecognizer) Update(dt time.Duration) {
	if dt > 0 {
		g.now += dt
	}
	cfg := g.Config.resolved()

	if g.hasLastTap && g.now-g.lastTapTime > cfg.DoubleTapMaxInterval {
		g.hasLastTap = false
	}

	g.current = append(g.current[:0], g.pending...)
	g.pending = g.pending[:0]

	g.stepPanValid = len(g.touches) == 2
	g.stepPan = core.Point{}
	if g.stepPanValid {
		g.stepPan = g.pendingPan
	}
	g.pendingPan = core.Point{}

	g.stepPinchScale = 0
	for _, ev := range g.current {
		if ev.Kind == GesturePinchIn || ev.Kind == GesturePinchOut {
			g.stepPinchScale = ev.Scale
		}
	}

	g.pinchStepScale = 0
	if g.pinchActive && len(g.touches) == 2 {
		a, b := g.twoTouches()
		dist := pointDist(a.pos, b.pos)
		if g.pinchStepDist > 0 && dist > 0 {
			g.pinchStepScale = float64(dist) / float64(g.pinchStepDist)
		}
		g.pinchStepDist = dist
	}

	if g.stepPanValid && g.stepPan != (core.Point{}) {
		ev := GestureEvent{Kind: GesturePan, Position: g.pinchCenter(), Delta: g.stepPan}
		g.current = append(g.current, ev)
		g.triggerBound(GesturePan)
	}

	if len(g.touches) == 1 {
		for _, t := range g.touches {
			if !t.usedInPinch && !t.longPressed && t.maxDist <= cfg.TapMaxDistance && g.now-t.startTime >= cfg.LongPressDuration {
				t.longPressed = true
				g.hasLastTap = false
				ev := GestureEvent{Kind: GestureLongPress, Position: t.pos}
				g.current = append(g.current, ev)
				g.triggerBound(GestureLongPress)
			}
		}
	}

	if g.OnGesture != nil {
		for _, ev := range g.current {
			g.OnGesture(ev)
		}
	}
}

// OnTouch records touch activity for gesture recognition.
func (g *GestureRecognizer) OnTouch(ev core.TouchEvent) {
	cfg := g.Config.resolved()
	hadTouches := len(g.touches) > 0
	touchesChanged := false
	wokeActions := false

	switch ev.Phase {
	case core.TouchStart:
		if g.touches == nil && len(ev.Touches) > 0 {
			g.touches = make(map[int]*gestureTouch, len(ev.Touches))
		}
		for _, t := range ev.Touches {
			if _, owned := g.ignored[t.ID]; owned {
				continue
			}
			if existing, exists := g.touches[t.ID]; exists {
				if pos, ok := g.mapPoint(t.Position); ok {
					existing.pos = pos
					if d := pointDist(existing.startPos, pos); d > existing.maxDist {
						existing.maxDist = d
					}
				}
				continue
			}
			if g.claimed(t.Position) {
				if g.ignored == nil {
					g.ignored = make(map[int]struct{}, len(ev.Touches))
				}
				g.ignored[t.ID] = struct{}{}
				continue
			}
			pos, ok := g.mapPoint(t.Position)
			if !ok {
				continue
			}
			g.touches[t.ID] = &gestureTouch{
				id:        t.ID,
				startPos:  pos,
				pos:       pos,
				prevPos:   pos,
				startTime: g.now,
			}
			touchesChanged = true
		}
		if touchesChanged {
			g.syncPinchStart()
		}

	case core.TouchMove:
		for _, t := range ev.Touches {
			existing, ok := g.touches[t.ID]
			if !ok {
				continue
			}
			pos, mapped := g.mapPoint(t.Position)
			if !mapped {
				continue
			}
			existing.pos = pos
			if d := pointDist(existing.startPos, pos); d > existing.maxDist {
				existing.maxDist = d
			}
		}
		wokeActions = g.checkPinchMove(cfg)

	case core.TouchEnd:
		hasChanged := touchesHaveChanged(ev.Touches)
		for _, t := range ev.Touches {
			released := t.Changed || !hasChanged
			if _, owned := g.ignored[t.ID]; owned {
				if released {
					delete(g.ignored, t.ID)
				}
				continue
			}
			existing, ok := g.touches[t.ID]
			if !ok {
				continue
			}
			if pos, mapped := g.mapPoint(t.Position); mapped {
				existing.pos = pos
				if d := pointDist(existing.startPos, pos); d > existing.maxDist {
					existing.maxDist = d
				}
			}
			if !released {
				continue
			}
			delete(g.touches, t.ID)
			touchesChanged = true
			if !existing.usedInPinch && !existing.longPressed {
				if g.classifyRelease(existing, cfg) {
					wokeActions = true
				}
			}
		}
		if touchesChanged {
			g.syncPinchStart()
		}

	case core.TouchCancel:
		if len(ev.Touches) == 0 {
			clear(g.touches)
			clear(g.ignored)
			g.pinchActive = false
			g.pinchStepDist = 0
			g.pendingPan = core.Point{}
			if hadTouches {
				g.notifyWake(false)
			}
			return
		}
		hasChanged := touchesHaveChanged(ev.Touches)
		for _, t := range ev.Touches {
			if t.Changed || !hasChanged {
				if _, ok := g.touches[t.ID]; ok {
					delete(g.touches, t.ID)
					touchesChanged = true
				}
				delete(g.ignored, t.ID)
			}
		}
		if touchesChanged {
			g.syncPinchStart()
		}
	}

	if touchesChanged {
		// The set of gesture fingers changed, so movement before it belongs to a different pair.
		g.pendingPan = core.Point{}
	} else if len(g.touches) == 2 {
		pan := g.twoFingerPan()
		g.pendingPan.X += pan.X
		g.pendingPan.Y += pan.Y
	}
	for _, t := range g.touches {
		t.prevPos = t.pos
	}

	if len(ev.Touches) > 0 || (ev.Phase == core.TouchCancel && hadTouches) {
		g.notifyWake(wokeActions)
	}
}

func (g *GestureRecognizer) twoFingerPan() core.Point {
	if len(g.touches) != 2 {
		return core.Point{}
	}
	var cur, prev core.Point
	for _, t := range g.touches {
		cur.X += t.pos.X
		cur.Y += t.pos.Y
		prev.X += t.prevPos.X
		prev.Y += t.prevPos.Y
	}
	return core.Point{X: (cur.X - prev.X) / 2, Y: (cur.Y - prev.Y) / 2}
}

func (g *GestureRecognizer) syncPinchStart() {
	if len(g.touches) >= 2 {
		for _, t := range g.touches {
			t.usedInPinch = true
		}
		g.hasLastTap = false
	}
	if len(g.touches) == 2 {
		if !g.pinchActive {
			a, b := g.twoTouches()
			dist := pointDist(a.pos, b.pos)
			g.pinchActive = true
			g.pinchStartDist = dist
			g.pinchRefDist = dist
			g.pinchStepDist = dist
			g.pinchScale = 1
		}
	} else {
		g.pinchActive = false
		g.pinchStepDist = 0
	}
}

func (g *GestureRecognizer) checkPinchMove(cfg GestureConfig) bool {
	if !g.pinchActive || len(g.touches) != 2 {
		return false
	}
	a, b := g.twoTouches()
	dist := pointDist(a.pos, b.pos)
	if g.pinchStartDist > 0 {
		g.pinchScale = float64(dist) / float64(g.pinchStartDist)
	} else {
		g.pinchScale = 1
	}

	delta := dist - g.pinchRefDist
	if math.Abs(float64(delta)) < float64(cfg.PinchMinDelta) {
		return false
	}
	g.pinchRefDist = dist
	mid := core.Point{
		X: (a.pos.X + b.pos.X) / 2,
		Y: (a.pos.Y + b.pos.Y) / 2,
	}
	kind := GesturePinchOut
	if delta < 0 {
		kind = GesturePinchIn
	}
	return g.emitPending(GestureEvent{Kind: kind, Position: mid, Scale: g.pinchScale})
}

func (g *GestureRecognizer) classifyRelease(t *gestureTouch, cfg GestureConfig) bool {
	dur := g.now - t.startTime
	if dur <= cfg.TapMaxDuration && t.maxDist <= cfg.TapMaxDistance {
		woke := g.emitPending(GestureEvent{Kind: GestureTap, Position: t.pos})
		if g.hasLastTap && g.now-g.lastTapTime <= cfg.DoubleTapMaxInterval && pointDist(g.lastTapPos, t.pos) <= cfg.DoubleTapMaxDistance {
			g.hasLastTap = false
			if g.emitPending(GestureEvent{Kind: GestureDoubleTap, Position: t.pos}) {
				woke = true
			}
		} else {
			g.hasLastTap = true
			g.lastTapTime = g.now
			g.lastTapPos = t.pos
		}
		return woke
	}

	dx := float32(t.pos.X - t.startPos.X)
	dy := float32(t.pos.Y - t.startPos.Y)
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist < cfg.SwipeMinDistance {
		g.hasLastTap = false
		return false
	}

	if dur > 0 {
		vel := dist / float32(dur.Seconds())
		if vel < cfg.SwipeMinVelocity {
			g.hasLastTap = false
			return false
		}
	}

	var kind GestureKind
	if math.Abs(float64(dx)) >= math.Abs(float64(dy)) {
		if dx > 0 {
			kind = GestureSwipeRight
		} else {
			kind = GestureSwipeLeft
		}
	} else {
		if dy > 0 {
			kind = GestureSwipeDown
		} else {
			kind = GestureSwipeUp
		}
	}
	g.hasLastTap = false
	return g.emitPending(GestureEvent{Kind: kind, Position: t.pos})
}

func (g *GestureRecognizer) emitPending(ev GestureEvent) bool {
	g.pending = append(g.pending, ev)
	return g.triggerBound(ev.Kind)
}

func (g *GestureRecognizer) triggerBound(kind GestureKind) bool {
	if g.actions == nil {
		return false
	}
	triggered := false
	for _, action := range g.bindings[kind] {
		g.actions.Trigger(action)
		triggered = true
	}
	return triggered
}

func (g *GestureRecognizer) notifyWake(wokeActions bool) {
	if g.Wake != nil {
		g.Wake()
	}
	if !wokeActions && g.actions != nil {
		g.actions.wake()
	}
}

func (g *GestureRecognizer) twoTouches() (*gestureTouch, *gestureTouch) {
	var a, b *gestureTouch
	for _, t := range g.touches {
		if a == nil {
			a = t
		} else {
			b = t
			break
		}
	}
	return a, b
}

func (g *GestureRecognizer) mapPoint(p core.Point) (core.Point, bool) {
	if g.MapPoint == nil {
		return p, true
	}
	return g.MapPoint(p)
}

// claimed reports whether a touch starting at view point p belongs to an on-screen control: an Ignore hook says so, or a bound Actions lists it on a TouchRegion or TouchControls control.
func (g *GestureRecognizer) claimed(p core.Point) bool {
	if g.Ignore != nil && g.Ignore(p) {
		return true
	}
	return g.actions != nil && g.actions.claimsTouch(p)
}
