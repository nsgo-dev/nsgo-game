package gametime

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
)

var (
	// ErrInvalidTime reports an invalid "HH:MM" clock time or a time outside the calendar's active day window.
	ErrInvalidTime = errors.New("gametime: invalid clock time")
	// ErrInvalidInterval reports a non-positive day interval passed to [Clock.Every].
	ErrInvalidInterval = errors.New("gametime: invalid day interval")
)

const maxEventDaysPerAdvance = 1_000_000

type eventKind uint8

const (
	eventAt eventKind = iota
	eventEveryDay
	eventSeason
	eventDayEnd
)

type eventSub struct {
	id         uint64
	kind       eventKind
	active     bool
	triggerMin int    // eventAt: active-day minute offset in [dayStartMin, dayEndMin]
	everyDays  int64  // eventEveryDay: >= 1
	anchorDay  int64  // eventEveryDay: totalDays at registration
	nextDay    uint64 // eventEveryDay: next totalDays to trigger
	fn         func(Date)
}

type varsBinding struct {
	id       uint64
	vars     *flow.Vars
	active   bool
	synced   bool
	lastDate Date
}

type clockRuntime struct {
	nextID        uint64
	subs          []*eventSub
	dispatchDepth int
	generation    uint64
	hasDayEndDay  bool
	lastDayEndDay int64

	// Rational sub-nanosecond accumulator for StepAtRate / AttachLoop.
	subNum int64
	subDen int64

	// Bound flow.Vars stores kept in sync with Clock.Now().
	bindings []*varsBinding
}

func (c *Clock) ensureRuntime() *clockRuntime {
	if c.rt == nil {
		c.rt = &clockRuntime{}
	}
	return c.rt
}

func (rt *clockRuntime) hasEvents() bool {
	if rt == nil {
		return false
	}
	for _, s := range rt.subs {
		if s.active {
			return true
		}
	}
	return false
}

func (rt *clockRuntime) compact() {
	if rt == nil || rt.dispatchDepth > 0 {
		return
	}
	w := 0
	for _, s := range rt.subs {
		if s.active {
			rt.subs[w] = s
			w++
		}
	}
	clear(rt.subs[w:])
	rt.subs = rt.subs[:w]

	bw := 0
	for _, b := range rt.bindings {
		if b.active {
			rt.bindings[bw] = b
			bw++
		}
	}
	clear(rt.bindings[bw:])
	rt.bindings = rt.bindings[:bw]
}

func (rt *clockRuntime) realignEveryListeners(totalDays int64) {
	if rt == nil {
		return
	}
	td := max(0, totalDays)
	tdU := uint64(td)
	for _, s := range rt.subs {
		if !s.active || s.kind != eventEveryDay || s.everyDays <= 0 {
			continue
		}
		anchor := max(0, s.anchorDay)
		if td < anchor {
			s.nextDay = tdU + uint64(s.everyDays)
		} else {
			rem := (td - anchor) % s.everyDays
			s.nextDay = tdU + uint64(s.everyDays-rem)
		}
	}
}

// EventHandle is a cancellation handle for a clock event registered with [Clock.At], [Clock.Every], [Clock.OnSeason], or [Clock.OnDayEnd].
type EventHandle struct {
	rt *clockRuntime
	id uint64
}

// Cancel unregisters the event so it will not fire again. Calling Cancel on a nil or already-cancelled handle is a no-op.
func (h *EventHandle) Cancel() {
	if h == nil || h.rt == nil || h.id == 0 {
		return
	}
	for _, s := range h.rt.subs {
		if s.id == h.id {
			s.active = false
			s.fn = nil
			break
		}
	}
	h.rt.compact()
}

// Active reports whether the event is still registered on its clock.
func (h *EventHandle) Active() bool {
	if h == nil || h.rt == nil || h.id == 0 {
		return false
	}
	for _, s := range h.rt.subs {
		if s.id == h.id {
			return s.active
		}
	}
	return false
}

// At registers fn to fire once per day whenever the clock crosses or reaches clockTime ("HH:MM"). Even when a single Step or Skip crosses several days, fn fires once for each crossing in chronological order. Returns an error wrapping [ErrInvalidTime] if c is nil, clockTime is malformed, or clockTime falls outside the active day.
func (c *Clock) At(clockTime string, fn func(Date)) (*EventHandle, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: nil clock", ErrInvalidTime)
	}
	h, m, err := parseClockTime(clockTime, c.hoursPerDay(), c.minutesPerHour())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidTime, err)
	}
	activeMin, ok := c.resolveActiveMinute(h, m, true)
	if !ok {
		return nil, fmt.Errorf("%w: %q falls outside active day [%02d:00, %02d:00]", ErrInvalidTime, clockTime, c.dayStartMin()/c.minutesPerHour(), (c.dayEndMin()/c.minutesPerHour())%c.hoursPerDay())
	}
	if fn == nil {
		return &EventHandle{}, nil
	}
	rt := c.ensureRuntime()
	rt.nextID++
	sub := &eventSub{
		id:         rt.nextID,
		kind:       eventAt,
		active:     true,
		triggerMin: activeMin,
		fn:         fn,
	}
	rt.subs = append(rt.subs, sub)
	return &EventHandle{rt: rt, id: sub.id}, nil
}

// Every registers fn to fire once every days day rollovers (for example Every(1, fn) for every new day, or Every(7, fn) for every week). Each crossing fires fn once with the new day's start [Date]. Returns an error wrapping [ErrInvalidInterval] if c is nil or days <= 0.
func (c *Clock) Every(days int, fn func(Date)) (*EventHandle, error) {
	if c == nil {
		return nil, fmt.Errorf("%w: nil clock", ErrInvalidInterval)
	}
	if days <= 0 {
		return nil, fmt.Errorf("%w: days must be >= 1, got %d", ErrInvalidInterval, days)
	}
	if fn == nil {
		return &EventHandle{}, nil
	}
	rt := c.ensureRuntime()
	rt.nextID++
	d := int64(days)
	anchor := max(0, c.totalDays)
	sub := &eventSub{
		id:        rt.nextID,
		kind:      eventEveryDay,
		active:    true,
		everyDays: d,
		anchorDay: anchor,
		nextDay:   uint64(anchor) + uint64(d),
		fn:        fn,
	}
	rt.subs = append(rt.subs, sub)
	return &EventHandle{rt: rt, id: sub.id}, nil
}

// OnSeason registers fn to fire once each time the clock crosses into a new season, passing day 1 of the new season at the calendar's day start hour.
func (c *Clock) OnSeason(fn func(Date)) *EventHandle {
	if c == nil || fn == nil {
		return &EventHandle{}
	}
	rt := c.ensureRuntime()
	rt.nextID++
	sub := &eventSub{
		id:     rt.nextID,
		kind:   eventSeason,
		active: true,
		fn:     fn,
	}
	rt.subs = append(rt.subs, sub)
	return &EventHandle{rt: rt, id: sub.id}
}

// OnDayEnd registers fn to fire once each time a day reaches its end hour (for example 02:00 pass-out) immediately before rolling over to the next day's start hour.
func (c *Clock) OnDayEnd(fn func(Date)) *EventHandle {
	if c == nil || fn == nil {
		return &EventHandle{}
	}
	rt := c.ensureRuntime()
	rt.nextID++
	sub := &eventSub{
		id:     rt.nextID,
		kind:   eventDayEnd,
		active: true,
		fn:     fn,
	}
	rt.subs = append(rt.subs, sub)
	return &EventHandle{rt: rt, id: sub.id}
}

func (c *Clock) advanceWithEvents(daysDelta uint64, finalMin int, newPartial time.Duration, stopOnPause bool) {
	rt := c.rt
	startMin := c.dayStartMin()
	endMin := c.dayEndMin()
	prevMin := c.Minute

	// Fast path: same day and no At event lies in (prevMin, finalMin].
	if daysDelta == 0 && !rt.hasAtInRange(prevMin+1, finalMin) {
		c.Minute = finalMin
		c.Partial = newPartial
		c.syncBoundVars()
		return
	}

	rt.dispatchDepth++
	gen := rt.generation
	defer func() {
		rt.dispatchDepth--
		rt.compact()
	}()

	stopped := func() bool {
		return rt.generation != gen || (stopOnPause && c.Paused)
	}

	if daysDelta == 0 {
		c.dispatchAtRange(prevMin+1, finalMin, gen, stopOnPause)
		if !stopped() {
			c.Minute = finalMin
			c.Partial = newPartial
			c.syncBoundVars()
		}
		return
	}

	// Guard against pathological math.MaxInt64 skips hanging event dispatch.
	if daysDelta > maxEventDaysPerAdvance {
		c.addDaysFast(daysDelta - maxEventDaysPerAdvance)
		rt.realignEveryListeners(c.totalDays)
		daysDelta = maxEventDaysPerAdvance
	}

	// Finish the remainder of the starting day up through endMin.
	c.dispatchAtRange(prevMin+1, endMin, gen, stopOnPause)
	if stopped() {
		return
	}
	c.dispatchDayEnd(endMin, gen, stopOnPause)
	if stopped() {
		return
	}

	for d := uint64(1); d <= daysDelta; d++ {
		seasonChanged := c.stepOneDay()
		c.Partial = 0
		c.syncBoundVars()

		if seasonChanged {
			c.dispatchSeason(gen, stopOnPause)
			if stopped() {
				return
			}
		}
		c.dispatchEveryDay(gen, stopOnPause)
		if stopped() {
			return
		}

		hi := endMin
		if d == daysDelta {
			hi = finalMin
		}
		c.dispatchAtRange(startMin, hi, gen, stopOnPause)
		if stopped() {
			return
		}

		if d < daysDelta {
			c.dispatchDayEnd(endMin, gen, stopOnPause)
			if stopped() {
				return
			}
		}
	}

	if !stopped() {
		c.Minute = finalMin
		c.Partial = newPartial
		c.syncBoundVars()
	}
}

func (rt *clockRuntime) hasAtInRange(lo, hi int) bool {
	if lo > hi {
		return false
	}
	for _, s := range rt.subs {
		if s.active && s.kind == eventAt && s.triggerMin >= lo && s.triggerMin <= hi {
			return true
		}
	}
	return false
}

func (c *Clock) dispatchAtRange(lo, hi int, gen uint64, stopOnPause bool) {
	if lo > hi {
		return
	}
	rt := c.rt
	cursor := lo
	for cursor <= hi {
		if rt.generation != gen || (stopOnPause && c.Paused) {
			return
		}
		nextMin := hi + 1
		for _, s := range rt.subs {
			if s.active && s.kind == eventAt && s.triggerMin >= cursor && s.triggerMin <= hi && s.triggerMin < nextMin {
				nextMin = s.triggerMin
			}
		}
		if nextMin > hi {
			return
		}
		c.Minute = nextMin
		c.Partial = 0
		date := c.Now()
		c.syncBoundVars()
		maxID := rt.nextID
		for i := 0; i < len(rt.subs); i++ {
			if rt.generation != gen || (stopOnPause && c.Paused) {
				return
			}
			s := rt.subs[i]
			if !s.active || s.id > maxID || s.kind != eventAt || s.triggerMin != nextMin {
				continue
			}
			if s.fn != nil {
				s.fn(date)
			}
		}
		cursor = nextMin + 1
	}
}

func (c *Clock) dispatchDayEnd(endMin int, gen uint64, stopOnPause bool) {
	rt := c.rt
	if rt.hasDayEndDay && rt.lastDayEndDay == c.totalDays {
		return
	}
	hasAny := false
	for _, s := range rt.subs {
		if s.active && s.kind == eventDayEnd {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return
	}
	rt.hasDayEndDay = true
	rt.lastDayEndDay = c.totalDays
	c.Minute = endMin
	c.Partial = 0
	date := c.dateAt(c.Year, c.Season, c.Day, endMin, c.totalDays)
	c.syncBoundVars()
	maxID := rt.nextID
	for i := 0; i < len(rt.subs); i++ {
		if rt.generation != gen || (stopOnPause && c.Paused) {
			return
		}
		s := rt.subs[i]
		if !s.active || s.id > maxID || s.kind != eventDayEnd {
			continue
		}
		if s.fn != nil {
			s.fn(date)
		}
	}
}

func (c *Clock) dispatchSeason(gen uint64, stopOnPause bool) {
	rt := c.rt
	date := c.Now()
	maxID := rt.nextID
	for i := 0; i < len(rt.subs); i++ {
		if rt.generation != gen || (stopOnPause && c.Paused) {
			return
		}
		s := rt.subs[i]
		if !s.active || s.id > maxID || s.kind != eventSeason {
			continue
		}
		if s.fn != nil {
			s.fn(date)
		}
	}
}

func (c *Clock) dispatchEveryDay(gen uint64, stopOnPause bool) {
	rt := c.rt
	date := c.Now()
	td := uint64(max(0, c.totalDays))
	maxID := rt.nextID
	for i := 0; i < len(rt.subs); i++ {
		if rt.generation != gen || (stopOnPause && c.Paused) {
			return
		}
		s := rt.subs[i]
		if !s.active || s.id > maxID || s.kind != eventEveryDay {
			continue
		}
		if td < s.nextDay {
			continue
		}
		step := uint64(s.everyDays)
		if step > math.MaxUint64-s.nextDay {
			s.nextDay = math.MaxUint64
		} else {
			s.nextDay += step
		}
		if s.fn != nil {
			s.fn(date)
		}
	}
}
