package stats

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/internal/tagmatch"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

// EffectHandle identifies one gameplay effect application on a Sheet.
// Handles start at 1 and are never reused by the same sheet; 0 means no effect was applied (such as a refused application).
type EffectHandle uint64

// EffectEventKind identifies a gameplay effect lifecycle event on a Sheet.
type EffectEventKind uint8

const (
	// EventEffectApplied is sent when an effect is applied (including instant effects).
	EventEffectApplied EffectEventKind = iota + 1
	// EventEffectTicked is sent on each periodic tick of an active effect (including TickOnApply and a tick on the expiry step).
	EventEffectTicked
	// EventEffectStacked is sent when reapplying an effect merges into an existing active instance.
	EventEffectStacked
	// EventEffectSuppressed is sent when an active effect's Ongoing query evaluates to false.
	EventEffectSuppressed
	// EventEffectResumed is sent when a suppressed effect's Ongoing query evaluates to true again.
	EventEffectResumed
	// EventEffectExpired is sent when an effect's duration ends or it is removed.
	// Stacks is 0 when the effect leaves the sheet, or > 0 when Stacking.OnExpire == ExpireOne dropped one stack.
	EventEffectExpired
	// EventEffectRefused is sent when an effect application is refused by immunity, require, stack limit or chance.
	EventEffectRefused
	// EventEffectRefreshed is sent when reapplying an effect at Stacking.Limit updates an existing instance under AtLimitReapply without adding a stack.
	EventEffectRefreshed
)

var effectEventNames = [...]string{
	"",
	"applied",
	"ticked",
	"stacked",
	"suppressed",
	"resumed",
	"expired",
	"refused",
	"refreshed",
}

// String returns a short lower-case name for k.
func (k EffectEventKind) String() string {
	if k > 0 && int(k) < len(effectEventNames) {
		return effectEventNames[k]
	}
	return fmt.Sprintf("EffectEventKind(%d)", uint8(k))
}

// RefuseReason says why a Sheet refused an effect application.
type RefuseReason uint8

const (
	// RefuseNone means the event is not a refusal.
	RefuseNone RefuseReason = iota
	// RefuseImmune means an active non-suppressed effect's ImmuneTo query matched the incoming effect.
	RefuseImmune
	// RefuseRequirement means the incoming effect's Require query did not match the target sheet's tags.
	RefuseRequirement
	// RefuseStackLimit means the effect already reached its Stacking.Limit.
	RefuseStackLimit
	// RefuseChance means the deterministic random roll against Effect.Chance did not succeed.
	RefuseChance
)

var refuseReasonNames = [...]string{
	"none",
	"immune",
	"requirement",
	"stack limit",
	"chance",
}

// String returns a short lower-case name for r.
func (r RefuseReason) String() string {
	if int(r) < len(refuseReasonNames) {
		return refuseReasonNames[r]
	}
	return fmt.Sprintf("RefuseReason(%d)", uint8(r))
}

// EffectEvent reports one lifecycle change of a gameplay effect on a Sheet, for UI, hooks and cues.
type EffectEvent struct {
	// Kind is what happened.
	Kind EffectEventKind
	// Handle identifies the effect application (0 for EventEffectRefused).
	Handle EffectHandle
	// Effect is the effect's Name.
	Effect string
	// Source is the source string passed to Apply or Refresh.
	Source string
	// Step is the Sheet's step count when the event occurred.
	Step uint64
	// Stacks is the effect's stack count after the event (0 when removed/refused).
	Stacks int
	// Tick is the 1-based periodic tick count for EventEffectTicked, and 0 otherwise.
	Tick int
	// Reason is why EventEffectRefused happened, and RefuseNone otherwise.
	Reason RefuseReason
	// Instant reports whether the effect's kind is EffectInstant.
	Instant bool
	// Cue holds the effect's declared cue tag (such as "cue.status.burning"), when set.
	Cue string
	// Tags holds the effect's combined Tags and GrantTags for cue dispatch.
	Tags []string
}

func (e EffectEvent) cueTags() []string {
	if e.Cue == "" {
		return e.Tags
	}
	if len(e.Tags) == 0 {
		return []string{e.Cue}
	}
	if slices.Contains(e.Tags, e.Cue) {
		return e.Tags
	}
	out := make([]string, 0, len(e.Tags)+1)
	out = append(out, e.Cue)
	out = append(out, e.Tags...)
	return out
}

// CueEvents converts e into deterministic cues.Event values for a target identifier.
// One-shot cues are keyed by (effect handle, step) so rollback re-simulation does not replay them.
func (e EffectEvent) CueEvents(target string) []cues.Event {
	cueTags := e.cueTags()
	if len(cueTags) == 0 {
		return nil
	}
	inst := strconv.FormatUint(uint64(e.Handle), 10)
	var out []cues.Event
	switch e.Kind {
	case EventEffectApplied:
		for _, tag := range cueTags {
			out = append(out, cues.Event{
				Tag:      tag,
				Target:   target,
				Instance: inst,
				Kind:     cues.EventExecuted,
				Step:     e.Step,
			})
			if !e.Instant {
				out = append(out, cues.Event{
					Tag:      tag,
					Target:   target,
					Instance: inst,
					Kind:     cues.EventAdded,
					Step:     e.Step,
				})
			}
		}
	case EventEffectTicked:
		tickInst := inst + ":" + strconv.Itoa(e.Tick)
		for _, tag := range cueTags {
			out = append(out, cues.Event{
				Tag:      tag,
				Target:   target,
				Instance: tickInst,
				Kind:     cues.EventExecuted,
				Step:     e.Step,
			})
		}
	case EventEffectSuppressed:
		for _, tag := range cueTags {
			out = append(out, cues.Event{
				Tag:    tag,
				Target: target,
				Kind:   cues.EventRemoved,
				Step:   e.Step,
			})
		}
	case EventEffectResumed:
		for _, tag := range cueTags {
			out = append(out, cues.Event{
				Tag:    tag,
				Target: target,
				Kind:   cues.EventAdded,
				Step:   e.Step,
			})
		}
	case EventEffectExpired:
		if e.Stacks == 0 {
			for _, tag := range cueTags {
				out = append(out, cues.Event{
					Tag:    tag,
					Target: target,
					Kind:   cues.EventRemoved,
					Step:   e.Step,
				})
			}
		}
	}
	return out
}

// EffectHook is a custom Go callback keyed by effect name on a Sheet.
type EffectHook func(s *Sheet, ev EffectEvent)

// ActiveEffect describes one gameplay effect currently active on a Sheet.
type ActiveEffect struct {
	Handle     EffectHandle
	Name       string
	Source     string
	Kind       EffectKind
	Stacks     int
	Remaining  int
	Period     int
	PeriodLeft int
	Ticks      int
	Suppressed bool
	Cue        string
	GrantTags  []string
}

type effectInstance struct {
	handle     EffectHandle
	source     string
	effect     Effect
	tags       []string // combined deduplicated Tags + GrantTags
	stacks     int
	remaining  int
	periodLeft int
	ticks      int
	suppressed bool
	entries    []*entry // attached entries in s.mods (empty when periodic or suppressed)

	resumedThisStep       bool
	periodSteppedThisStep bool
}

// SetEffectHook registers a Go hook invoked whenever an effect with the given name emits an event.
// Passing a nil hook removes any previously registered hook for effectName.
func (s *Sheet) SetEffectHook(effectName string, hook EffectHook) {
	if hook == nil {
		delete(s.hooks, effectName)
		return
	}
	if s.hooks == nil {
		s.hooks = make(map[string]EffectHook)
	}
	s.hooks[effectName] = hook
}

// AddTag increments the reference count of tag on s (and mirrors it into Sheet.Tags when bound).
func (s *Sheet) AddTag(tag string) {
	if tag == "" {
		return
	}
	s.explicitTags = addTagCount(s.explicitTags, tag, 1)
	s.mirrorTagAdd(tag, 1)
}

// RemoveTag decrements the reference count of tag on s (and mirrors it into Sheet.Tags when bound).
func (s *Sheet) RemoveTag(tag string) {
	if tag == "" {
		return
	}
	var removed bool
	s.explicitTags, removed = removeTagCount(s.explicitTags, tag, 1)
	if removed {
		s.mirrorTagRemove(tag, 1)
	}
}

// HasTag reports whether s holds tag or any descendant under tag (from explicit tags,
// active non-suppressed effects' GrantTags, or Sheet.Tags).
func (s *Sheet) HasTag(tag string) bool {
	if tag == "" {
		return false
	}
	for _, tc := range s.explicitTags {
		if tagmatch.Matches(tc.name, tag) {
			return true
		}
	}
	for _, tc := range s.grantedTags {
		if tagmatch.Matches(tc.name, tag) {
			return true
		}
	}
	if s.Tags != nil {
		if reg := s.Tags.Registry(); reg != nil {
			if t, ok := reg.Lookup(tag); ok && s.Tags.Has(t) {
				return true
			}
		}
	}
	return false
}

// ActiveTags returns the sorted, deduplicated list of tag names currently active on s.
func (s *Sheet) ActiveTags() []string {
	set := make(map[string]struct{}, len(s.explicitTags)+len(s.grantedTags))
	for _, tc := range s.explicitTags {
		set[tc.name] = struct{}{}
	}
	for _, tc := range s.grantedTags {
		set[tc.name] = struct{}{}
	}
	if s.Tags != nil {
		for _, t := range s.Tags.Tags() {
			if name := t.Name(); name != "" {
				set[name] = struct{}{}
			}
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// ActiveCues returns the active while-active cues for target from s's active non-suppressed effects,
// sorted deterministically by tag for cues.Player.Reconcile after rollback.
func (s *Sheet) ActiveCues(target string) []cues.Active {
	set := make(map[string]struct{})
	for _, inst := range s.effects {
		if inst.suppressed {
			continue
		}
		if inst.effect.Cue != "" {
			set[inst.effect.Cue] = struct{}{}
		}
		for _, tag := range inst.tags {
			set[tag] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]cues.Active, len(names))
	for i, name := range names {
		out[i] = cues.Active{Tag: name, Target: target}
	}
	return out
}

// ActiveEffects returns all gameplay effects currently active on s, in application order.
func (s *Sheet) ActiveEffects() []ActiveEffect {
	if len(s.effects) == 0 {
		return nil
	}
	out := make([]ActiveEffect, len(s.effects))
	for i, inst := range s.effects {
		out[i] = inst.status()
	}
	return out
}

// EffectStatus returns the status of the active effect handle h, or false if h is not active on s.
func (s *Sheet) EffectStatus(h EffectHandle) (ActiveEffect, bool) {
	if h == 0 {
		return ActiveEffect{}, false
	}
	for _, inst := range s.effects {
		if inst.handle == h {
			return inst.status(), true
		}
	}
	return ActiveEffect{}, false
}

func (inst *effectInstance) status() ActiveEffect {
	return ActiveEffect{
		Handle:     inst.handle,
		Name:       inst.effect.Name,
		Source:     inst.source,
		Kind:       inst.effect.EffectiveKind(),
		Stacks:     inst.stacks,
		Remaining:  inst.remaining,
		Period:     inst.effect.Period,
		PeriodLeft: inst.periodLeft,
		Ticks:      inst.ticks,
		Suppressed: inst.suppressed,
		Cue:        inst.effect.Cue,
		GrantTags:  append([]string(nil), inst.effect.GrantTags...),
	}
}

// Apply evaluates and applies gameplay effect e from source to s.
//
// Checks run in deterministic order: validation, immunity, require, stacking limit, and chance.
// A refused application draws no random number (except when refused by chance itself), emits
// EventEffectRefused, and returns (0, nil).
//
// Instant effects modify stat base values immediately and return a unique EffectHandle for cue
// deduplication. Timed and infinite effects stay on the sheet, tracking stacks, duration,
// ongoing suppression, granted tags, immunity and periodic ticks on Sheet.Step.
func (s *Sheet) Apply(source string, e Effect) (EffectHandle, error) {
	handle, err := s.applyNoFlush(source, e)
	if err != nil {
		return 0, err
	}
	s.flush()
	s.flushEffectEvents()
	return handle, nil
}

// Refresh removes every modifier and active gameplay effect from source and applies e from source
// in their place as one recompute: OnChange reports only the net change. When e is invalid it
// changes nothing.
func (s *Sheet) Refresh(source string, e Effect) (EffectHandle, error) {
	targets, err := s.checkRuntimeEffect(e)
	if err != nil {
		return 0, err
	}
	s.detachWhere(func(o *entry) bool { return o.source == source })
	s.detachEffectsWhere(func(inst *effectInstance) bool { return inst.source == source })
	handle, err := s.applyValidatedNoFlush(targets, source, e)
	s.flush()
	s.flushEffectEvents()
	if err != nil {
		return 0, err
	}
	return handle, nil
}

// RemoveEffect removes the active gameplay effect identified by h, detaching its modifiers and
// granted tags, and reports whether h was active.
func (s *Sheet) RemoveEffect(h EffectHandle) bool {
	if h == 0 {
		return false
	}
	n := s.detachEffectsWhere(func(inst *effectInstance) bool { return inst.handle == h })
	if n == 0 {
		return false
	}
	s.flush()
	s.flushEffectEvents()
	return true
}

// RemoveEffectsByTag removes every active gameplay effect whose Tags or GrantTags match tag
// under gameplay-tag hierarchy, and returns how many effects were removed.
func (s *Sheet) RemoveEffectsByTag(tag string) int {
	if tag == "" {
		return 0
	}
	n := s.detachEffectsWhere(func(inst *effectInstance) bool {
		return tagmatch.HasTag(inst.tags, tag)
	})
	if n > 0 {
		s.flush()
		s.flushEffectEvents()
	}
	return n
}

func (s *Sheet) applyNoFlush(source string, e Effect) (EffectHandle, error) {
	targets, err := s.checkRuntimeEffect(e)
	if err != nil {
		return 0, err
	}
	return s.applyValidatedNoFlush(targets, source, e)
}

func (s *Sheet) applyValidatedNoFlush(targets []*stat, source string, e Effect) (EffectHandle, error) {
	eff := e.Clone()
	incomingTags := combinedEffectTags(eff)
	kind := eff.EffectiveKind()
	isInstant := kind == EffectInstant

	// 1. Immunity check (before stacking and before chance).
	if s.isImmuneTo(incomingTags) {
		s.emitEffect(EffectEvent{
			Kind:    EventEffectRefused,
			Effect:  eff.Name,
			Source:  source,
			Step:    s.steps,
			Reason:  RefuseImmune,
			Instant: isInstant,
			Cue:     eff.Cue,
			Tags:    incomingTags,
		})
		return 0, nil
	}

	// 2. Require check (checked once on apply, before stacking and before chance).
	if eff.Require != nil && !s.matchesQuery(eff.Require) {
		s.emitEffect(EffectEvent{
			Kind:    EventEffectRefused,
			Effect:  eff.Name,
			Source:  source,
			Step:    s.steps,
			Reason:  RefuseRequirement,
			Instant: isInstant,
			Cue:     eff.Cue,
			Tags:    incomingTags,
		})
		return 0, nil
	}

	// 3. Stacking check (before chance, so overflow draws no random number).
	var mergeTarget *effectInstance
	var refreshTarget *effectInstance
	if !isInstant && eff.Stacking != nil {
		limit := eff.Stacking.Limit
		bySource := eff.Stacking.EffectiveBy() == StackBySource
		reapply := eff.Stacking.EffectiveOnReapply()
		atLimit := eff.Stacking.EffectiveAtLimit()
		if reapply == ReapplySeparate {
			count := 0
			var least *effectInstance
			for _, inst := range s.effects {
				if inst.effect.Name == eff.Name && (!bySource || inst.source == source) {
					count++
					if least == nil || inst.remaining < least.remaining {
						least = inst
					}
				}
			}
			if count >= limit {
				if atLimit == AtLimitReapply {
					refreshTarget = least
				} else {
					s.emitEffect(EffectEvent{
						Kind:   EventEffectRefused,
						Effect: eff.Name,
						Source: source,
						Step:   s.steps,
						Reason: RefuseStackLimit,
						Cue:    eff.Cue,
						Tags:   incomingTags,
					})
					return 0, nil
				}
			}
		} else {
			for _, inst := range s.effects {
				if inst.effect.Name == eff.Name && (!bySource || inst.source == source) {
					mergeTarget = inst
					break
				}
			}
			if mergeTarget != nil && mergeTarget.stacks >= limit {
				if atLimit == AtLimitReapply {
					refreshTarget = mergeTarget
					mergeTarget = nil
				} else {
					s.emitEffect(EffectEvent{
						Kind:   EventEffectRefused,
						Effect: eff.Name,
						Source: source,
						Step:   s.steps,
						Reason: RefuseStackLimit,
						Cue:    eff.Cue,
						Tags:   incomingTags,
					})
					return 0, nil
				}
			}
		}
	}

	// 4. Chance roll (drawn from Sheet.Random only after immunity, require and stacking pass).
	if eff.Chance != nil && *eff.Chance < 1 {
		if *eff.Chance <= 0 {
			s.emitEffect(EffectEvent{
				Kind:    EventEffectRefused,
				Effect:  eff.Name,
				Source:  source,
				Step:    s.steps,
				Reason:  RefuseChance,
				Instant: isInstant,
				Cue:     eff.Cue,
				Tags:    incomingTags,
			})
			return 0, nil
		}
		if s.Random == nil {
			return 0, ErrNoRandomStream
		}
		if s.Random.Float64() >= *eff.Chance {
			s.emitEffect(EffectEvent{
				Kind:    EventEffectRefused,
				Effect:  eff.Name,
				Source:  source,
				Step:    s.steps,
				Reason:  RefuseChance,
				Instant: isInstant,
				Cue:     eff.Cue,
				Tags:    incomingTags,
			})
			return 0, nil
		}
	}

	// 5a. Instant effect: modify base values directly and emit EventEffectApplied.
	if isInstant {
		s.nextHandle++
		handle := s.nextHandle
		for i, m := range eff.Modifiers {
			s.applyBaseModifier(targets[i], m, 1)
		}
		s.emitEffect(EffectEvent{
			Kind:    EventEffectApplied,
			Handle:  handle,
			Effect:  eff.Name,
			Source:  source,
			Step:    s.steps,
			Stacks:  1,
			Instant: true,
			Cue:     eff.Cue,
			Tags:    incomingTags,
		})
		return handle, nil
	}

	// 5b. Refresh existing instance at stack limit without adding a stack or recomputing stats.
	if refreshTarget != nil {
		applyStackDuration(refreshTarget, eff, kind)
		if kind == EffectTimed {
			for _, e := range refreshTarget.entries {
				e.remaining = refreshTarget.remaining
			}
		}
		if eff.Period > 0 && !refreshTarget.suppressed && eff.Stacking.EffectivePeriod() == PeriodReset {
			refreshTarget.periodLeft = eff.Period
		}
		s.emitEffect(EffectEvent{
			Kind:   EventEffectRefreshed,
			Handle: refreshTarget.handle,
			Effect: refreshTarget.effect.Name,
			Source: source,
			Step:   s.steps,
			Stacks: refreshTarget.stacks,
			Cue:    refreshTarget.effect.Cue,
			Tags:   refreshTarget.tags,
		})
		return refreshTarget.handle, nil
	}

	// 5c. Merge into existing stacked instance.
	if mergeTarget != nil {
		mergeTarget.stacks++
		applyStackDuration(mergeTarget, eff, kind)
		if eff.Period > 0 && !mergeTarget.suppressed && eff.Stacking.EffectivePeriod() == PeriodReset {
			mergeTarget.periodLeft = eff.Period
		}
		if !mergeTarget.suppressed && eff.Period == 0 {
			s.syncEffectEntries(mergeTarget)
		}
		s.emitEffect(EffectEvent{
			Kind:   EventEffectStacked,
			Handle: mergeTarget.handle,
			Effect: mergeTarget.effect.Name,
			Source: source,
			Step:   s.steps,
			Stacks: mergeTarget.stacks,
			Cue:    mergeTarget.effect.Cue,
			Tags:   mergeTarget.tags,
		})
		return mergeTarget.handle, nil
	}

	// 5d. Create new active timed or infinite instance.
	s.nextHandle++
	handle := s.nextHandle
	inst := &effectInstance{
		handle:    handle,
		source:    source,
		effect:    eff,
		tags:      incomingTags,
		stacks:    1,
		remaining: eff.Steps,
	}
	if eff.Ongoing != nil && !s.matchesQuery(eff.Ongoing) {
		inst.suppressed = true
	} else {
		s.addGrantedTags(inst.effect.GrantTags)
		if eff.Period == 0 {
			s.attachEffectEntries(inst, targets)
		} else {
			inst.periodLeft = eff.Period
		}
	}
	s.effects = append(s.effects, inst)

	s.emitEffect(EffectEvent{
		Kind:   EventEffectApplied,
		Handle: handle,
		Effect: eff.Name,
		Source: source,
		Step:   s.steps,
		Stacks: 1,
		Cue:    inst.effect.Cue,
		Tags:   inst.tags,
	})
	if inst.suppressed {
		s.emitEffect(EffectEvent{
			Kind:   EventEffectSuppressed,
			Handle: handle,
			Effect: eff.Name,
			Source: source,
			Step:   s.steps,
			Stacks: 1,
			Cue:    inst.effect.Cue,
			Tags:   inst.tags,
		})
	} else if eff.Period > 0 && eff.TickOnApply {
		inst.ticks++
		for i, m := range eff.Modifiers {
			s.applyBaseModifier(targets[i], m, inst.stacks)
		}
		s.emitEffect(EffectEvent{
			Kind:   EventEffectTicked,
			Handle: handle,
			Effect: eff.Name,
			Source: source,
			Step:   s.steps,
			Stacks: inst.stacks,
			Tick:   inst.ticks,
			Cue:    inst.effect.Cue,
			Tags:   inst.tags,
		})
	}
	return handle, nil
}

// Step advances timed modifiers and active gameplay effects by one fixed step.
// Call it once from each gameloop.Loop Update.
//
// Each step runs in one deterministic order:
//  1. Expire: decrement remaining steps; a periodic tick due on the expiry step fires before
//     the effect expires (or drops one stack for Stacking.OnExpire == ExpireOne).
//  2. Evaluate ongoing: suppress effects whose Ongoing query became false (holding their period)
//     and resume suppressed effects whose Ongoing query became true (setting next tick a full period away).
//  3. Tick periods: advance active non-suppressed periodic effects and apply scaled modifiers to base values.
//  4. Recompute: flush dirty stats in definition order (calling OnChange) and deliver queued effect hooks/events.
func (s *Sheet) Step() {
	s.steps++
	for _, inst := range s.effects {
		inst.resumedThisStep = false
		inst.periodSteppedThisStep = false
	}

	// Phase 1: Expire standalone timed modifiers and timed effects.
	s.detachWhere(func(e *entry) bool {
		if e.effectHandle != 0 || e.remaining == 0 {
			return false
		}
		e.remaining--
		return e.remaining == 0
	})

	if len(s.effects) > 0 {
		surviving := s.effects[:0]
		for _, inst := range s.effects {
			if inst.remaining == 0 {
				surviving = append(surviving, inst)
				continue
			}
			inst.remaining--
			if inst.remaining > 0 {
				for _, e := range inst.entries {
					e.remaining = inst.remaining
				}
				surviving = append(surviving, inst)
				continue
			}

			// Duration reached 0 on this step.
			// Fire a final periodic tick on the expiry step when due and active.
			if !inst.suppressed && inst.effect.Period > 0 {
				inst.periodLeft--
				inst.periodSteppedThisStep = true
				if inst.periodLeft <= 0 {
					if inst.effect.Ongoing == nil || s.matchesQuery(inst.effect.Ongoing) {
						inst.ticks++
						s.applyEffectBaseTick(inst)
						s.emitEffect(EffectEvent{
							Kind:   EventEffectTicked,
							Handle: inst.handle,
							Effect: inst.effect.Name,
							Source: inst.source,
							Step:   s.steps,
							Stacks: inst.stacks,
							Tick:   inst.ticks,
							Cue:    inst.effect.Cue,
							Tags:   inst.tags,
						})
					}
					inst.periodLeft = inst.effect.Period
				}
			}

			// Handle onExpire: one vs all.
			if inst.stacks > 1 && inst.effect.Stacking != nil && inst.effect.Stacking.EffectiveOnExpire() == ExpireOne {
				inst.stacks--
				inst.remaining = inst.effect.Steps
				if !inst.suppressed && inst.effect.Period == 0 {
					s.syncEffectEntries(inst)
				}
				surviving = append(surviving, inst)
				s.emitEffect(EffectEvent{
					Kind:   EventEffectExpired,
					Handle: inst.handle,
					Effect: inst.effect.Name,
					Source: inst.source,
					Step:   s.steps,
					Stacks: inst.stacks,
					Cue:    inst.effect.Cue,
					Tags:   inst.tags,
				})
				continue
			}

			// Expire completely.
			s.detachEffectEntries(inst)
			if !inst.suppressed {
				s.removeGrantedTags(inst.effect.GrantTags)
			}
			s.emitEffect(EffectEvent{
				Kind:   EventEffectExpired,
				Handle: inst.handle,
				Effect: inst.effect.Name,
				Source: inst.source,
				Step:   s.steps,
				Stacks: 0,
				Cue:    inst.effect.Cue,
				Tags:   inst.tags,
			})
		}
		clear(s.effects[len(surviving):])
		s.effects = surviving
	}

	// Phase 2: Evaluate ongoing queries.
	for _, inst := range s.effects {
		if inst.effect.Ongoing == nil {
			continue
		}
		holds := s.matchesQuery(inst.effect.Ongoing)
		switch {
		case !holds && !inst.suppressed:
			inst.suppressed = true
			s.detachEffectEntries(inst)
			s.removeGrantedTags(inst.effect.GrantTags)
			inst.periodLeft = 0
			s.emitEffect(EffectEvent{
				Kind:   EventEffectSuppressed,
				Handle: inst.handle,
				Effect: inst.effect.Name,
				Source: inst.source,
				Step:   s.steps,
				Stacks: inst.stacks,
				Cue:    inst.effect.Cue,
				Tags:   inst.tags,
			})
		case holds && inst.suppressed:
			inst.suppressed = false
			inst.resumedThisStep = true
			s.addGrantedTags(inst.effect.GrantTags)
			if inst.effect.Period == 0 {
				s.attachEffectEntriesByLookup(inst)
			} else {
				// Next tick is a full period away so toggling cannot farm ticks.
				inst.periodLeft = inst.effect.Period
			}
			s.emitEffect(EffectEvent{
				Kind:   EventEffectResumed,
				Handle: inst.handle,
				Effect: inst.effect.Name,
				Source: inst.source,
				Step:   s.steps,
				Stacks: inst.stacks,
				Cue:    inst.effect.Cue,
				Tags:   inst.tags,
			})
		}
	}

	// Phase 3: Tick periods on active non-suppressed periodic effects.
	for _, inst := range s.effects {
		if inst.suppressed || inst.effect.Period == 0 || inst.resumedThisStep || inst.periodSteppedThisStep {
			continue
		}
		inst.periodLeft--
		if inst.periodLeft <= 0 {
			inst.periodLeft = inst.effect.Period
			inst.ticks++
			s.applyEffectBaseTick(inst)
			s.emitEffect(EffectEvent{
				Kind:   EventEffectTicked,
				Handle: inst.handle,
				Effect: inst.effect.Name,
				Source: inst.source,
				Step:   s.steps,
				Stacks: inst.stacks,
				Tick:   inst.ticks,
				Cue:    inst.effect.Cue,
				Tags:   inst.tags,
			})
		}
	}

	// Phase 4: Recompute dirty stats and deliver queued effect events/hooks.
	s.flush()
	s.flushEffectEvents()
}

func (s *Sheet) checkRuntimeEffect(e Effect) ([]*stat, error) {
	if e.Kind != "" && !e.Kind.Valid() {
		return nil, fmt.Errorf("stats: effect %q: unknown kind %q", e.Name, e.Kind)
	}
	if e.Steps < 0 {
		return nil, fmt.Errorf("stats: effect %q: %w %d", e.Name, ErrInvalidSteps, e.Steps)
	}
	if e.Period < 0 {
		return nil, fmt.Errorf("stats: effect %q: negative period %d", e.Name, e.Period)
	}
	switch {
	case e.Kind == EffectTimed && e.Steps == 0:
		return nil, fmt.Errorf("stats: effect %q: timed effect without steps", e.Name)
	case (e.Kind == EffectInfinite || e.Kind == EffectInstant) && e.Steps > 0:
		return nil, fmt.Errorf("stats: effect %q: %s effect with steps %d", e.Name, e.Kind, e.Steps)
	case e.Kind == EffectInstant && e.Period > 0:
		return nil, fmt.Errorf("stats: effect %q: instant effect with period %d", e.Name, e.Period)
	case e.TickOnApply && e.Period == 0:
		return nil, fmt.Errorf("stats: effect %q: tickOnApply requires period > 0", e.Name)
	}
	if e.Chance != nil {
		c := *e.Chance
		if !finite(c) || c < 0 || c > 1 {
			return nil, fmt.Errorf("stats: effect %q: chance %w: %v", e.Name, ErrInvalidValue, c)
		}
	}
	if e.Cue != "" && !tags.ValidName(e.Cue) {
		return nil, fmt.Errorf("stats: effect %q: invalid cue tag %q", e.Name, e.Cue)
	}
	if e.Stacking != nil {
		if e.EffectiveKind() == EffectInstant {
			return nil, fmt.Errorf("stats: effect %q: instant effect cannot stack", e.Name)
		}
		if e.Stacking.Limit < 1 {
			return nil, fmt.Errorf("stats: effect %q: stacking limit %d must be >= 1", e.Name, e.Stacking.Limit)
		}
		if e.Stacking.By != "" && !e.Stacking.By.Valid() {
			return nil, fmt.Errorf("stats: effect %q: unknown stacking.by %q", e.Name, e.Stacking.By)
		}
		if e.Stacking.OnReapply != "" && !e.Stacking.OnReapply.Valid() {
			return nil, fmt.Errorf("stats: effect %q: unknown stacking.onReapply %q", e.Name, e.Stacking.OnReapply)
		}
		if e.Stacking.AtLimit != "" && !e.Stacking.AtLimit.Valid() {
			return nil, fmt.Errorf("stats: effect %q: unknown stacking.atLimit %q", e.Name, e.Stacking.AtLimit)
		}
		if e.Stacking.Period != "" && !e.Stacking.Period.Valid() {
			return nil, fmt.Errorf("stats: effect %q: unknown stacking.period %q", e.Name, e.Stacking.Period)
		}
		if e.Stacking.OnExpire != "" && !e.Stacking.OnExpire.Valid() {
			return nil, fmt.Errorf("stats: effect %q: unknown stacking.onExpire %q", e.Name, e.Stacking.OnExpire)
		}
	}
	for _, q := range []*tags.QueryDoc{e.Require, e.Ongoing, e.ImmuneTo} {
		if q != nil {
			if err := q.Validate(); err != nil {
				return nil, fmt.Errorf("stats: effect %q: %w", e.Name, err)
			}
		}
	}
	targets := make([]*stat, len(e.Modifiers))
	for i, m := range e.Modifiers {
		st, err := s.check(m, e.Steps)
		if err != nil {
			return nil, fmt.Errorf("stats: effect %q: modifiers[%d]: %w", e.Name, i, err)
		}
		targets[i] = st
	}
	return targets, nil
}

func applyStackDuration(inst *effectInstance, eff Effect, kind EffectKind) {
	if kind != EffectTimed {
		return
	}
	switch eff.Stacking.EffectiveOnReapply() {
	case ReapplyRefresh, ReapplySeparate:
		inst.remaining = eff.Steps
	case ReapplyExtend:
		if inst.remaining > math.MaxInt-eff.Steps {
			inst.remaining = math.MaxInt
		} else {
			inst.remaining += eff.Steps
		}
	case ReapplyKeep:
		// leave remaining unchanged
	}
}

func (s *Sheet) attachEffectEntries(inst *effectInstance, targets []*stat) {
	inst.entries = make([]*entry, len(inst.effect.Modifiers))
	for i, m := range inst.effect.Modifiers {
		scaled := scaleModifier(m, inst.stacks)
		inst.entries[i] = s.add(targets[i], inst.source, scaled, inst.remaining, inst.handle)
	}
}

func (s *Sheet) attachEffectEntriesByLookup(inst *effectInstance) {
	inst.entries = make([]*entry, 0, len(inst.effect.Modifiers))
	for _, m := range inst.effect.Modifiers {
		st, ok := s.byName[m.Stat]
		if !ok {
			continue
		}
		scaled := scaleModifier(m, inst.stacks)
		inst.entries = append(inst.entries, s.add(st, inst.source, scaled, inst.remaining, inst.handle))
	}
}

func (s *Sheet) syncEffectEntries(inst *effectInstance) {
	if len(inst.entries) != len(inst.effect.Modifiers) {
		s.detachEffectEntries(inst)
		s.attachEffectEntriesByLookup(inst)
		return
	}
	for i, m := range inst.effect.Modifiers {
		e := inst.entries[i]
		e.mod = scaleModifier(m, inst.stacks)
		e.remaining = inst.remaining
		s.mark(e.stat)
	}
}

func (s *Sheet) detachEffectEntries(inst *effectInstance) {
	if len(inst.entries) == 0 {
		return
	}
	handle := inst.handle
	s.detachWhere(func(e *entry) bool { return e.effectHandle == handle })
	inst.entries = nil
}

func (s *Sheet) detachEffectsWhere(match func(*effectInstance) bool) int {
	n := 0
	surviving := s.effects[:0]
	for _, inst := range s.effects {
		if !match(inst) {
			surviving = append(surviving, inst)
			continue
		}
		s.detachEffectEntries(inst)
		if !inst.suppressed {
			s.removeGrantedTags(inst.effect.GrantTags)
		}
		s.emitEffect(EffectEvent{
			Kind:   EventEffectExpired,
			Handle: inst.handle,
			Effect: inst.effect.Name,
			Source: inst.source,
			Step:   s.steps,
			Stacks: 0,
			Cue:    inst.effect.Cue,
			Tags:   inst.tags,
		})
		n++
	}
	clear(s.effects[len(surviving):])
	s.effects = surviving
	return n
}

func (s *Sheet) applyEffectBaseTick(inst *effectInstance) {
	for _, m := range inst.effect.Modifiers {
		st, ok := s.byName[m.Stat]
		if !ok {
			continue
		}
		s.applyBaseModifier(st, m, inst.stacks)
	}
}

func (s *Sheet) applyBaseModifier(st *stat, m Modifier, stacks int) {
	sm := scaleModifier(m, stacks)
	v := st.def.Base
	switch sm.Op {
	case OpAdd:
		v = saturate(v + sm.Value)
	case OpMul:
		v = saturate(v * sm.Value)
	case OpOverride:
		v = sm.Value
	}
	if st.def.Min != nil && v < *st.def.Min {
		v = *st.def.Min
	}
	if st.def.Max != nil && v > *st.def.Max {
		v = *st.def.Max
	}
	st.def.Base = v
	s.mark(st)
}

func scaleModifier(m Modifier, stacks int) Modifier {
	if stacks <= 1 {
		return m
	}
	switch m.Op {
	case OpAdd:
		m.Value = saturate(m.Value * float64(stacks))
	case OpMul:
		m.Value = powFloat(m.Value, stacks)
	case OpOverride:
		// Overrides do not multiply with stacks.
	}
	return m
}

// powFloat raises base to a positive integer exponent using deterministic IEEE 754 multiplication.
func powFloat(base float64, exp int) float64 {
	if exp <= 1 {
		return base
	}
	result := 1.0
	b := base
	for exp > 0 {
		if exp&1 == 1 {
			result = saturate(result * b)
		}
		exp >>= 1
		if exp > 0 {
			b = saturate(b * b)
		}
	}
	return result
}

func (s *Sheet) isImmuneTo(incomingTags []string) bool {
	for _, inst := range s.effects {
		if inst.suppressed || inst.effect.ImmuneTo == nil {
			continue
		}
		if matchesQueryDoc(inst.effect.ImmuneTo, func(q string) bool {
			return tagmatch.HasTag(incomingTags, q)
		}) {
			return true
		}
	}
	return false
}

func (s *Sheet) matchesQuery(doc *tags.QueryDoc) bool {
	return matchesQueryDoc(doc, s.HasTag)
}

func matchesQueryDoc(doc *tags.QueryDoc, hasTag func(string) bool) bool {
	if doc == nil {
		return true
	}
	evalTerm := func(t tags.QueryTerm) bool {
		if t.Query != nil {
			return matchesQueryDoc(t.Query, hasTag)
		}
		return hasTag(t.Tag)
	}
	for _, t := range doc.All {
		if !evalTerm(t) {
			return false
		}
	}
	if len(doc.Any) > 0 {
		ok := false
		for _, t := range doc.Any {
			if evalTerm(t) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for _, t := range doc.None {
		if evalTerm(t) {
			return false
		}
	}
	return true
}

func combinedEffectTags(e Effect) []string {
	if len(e.Tags) == 0 && len(e.GrantTags) == 0 {
		return nil
	}
	out := make([]string, 0, len(e.Tags)+len(e.GrantTags))
	seen := make(map[string]struct{}, len(e.Tags)+len(e.GrantTags))
	for _, t := range e.Tags {
		if t == "" {
			continue
		}
		if _, dup := seen[t]; !dup {
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	for _, t := range e.GrantTags {
		if t == "" {
			continue
		}
		if _, dup := seen[t]; !dup {
			seen[t] = struct{}{}
			out = append(out, t)
		}
	}
	return out
}

func (s *Sheet) addGrantedTags(list []string) {
	for _, t := range list {
		if t == "" {
			continue
		}
		s.grantedTags = addTagCount(s.grantedTags, t, 1)
		s.mirrorTagAdd(t, 1)
	}
}

func (s *Sheet) removeGrantedTags(list []string) {
	for _, t := range list {
		if t == "" {
			continue
		}
		var removed bool
		s.grantedTags, removed = removeTagCount(s.grantedTags, t, 1)
		if removed {
			s.mirrorTagRemove(t, 1)
		}
	}
}

func (s *Sheet) mirrorTagAdd(name string, count int) {
	if s.Tags == nil || count <= 0 {
		return
	}
	if reg := s.Tags.Registry(); reg != nil {
		if t, ok := reg.Lookup(name); ok {
			s.Tags.AddCount(t, count)
		}
	}
}

func (s *Sheet) mirrorTagRemove(name string, count int) {
	if s.Tags == nil || count <= 0 {
		return
	}
	if reg := s.Tags.Registry(); reg != nil {
		if t, ok := reg.Lookup(name); ok {
			for range count {
				s.Tags.Remove(t)
			}
		}
	}
}

func (s *Sheet) unmirrorOwnedTags() {
	if s.Tags == nil {
		return
	}
	for _, tc := range s.explicitTags {
		s.mirrorTagRemove(tc.name, tc.count)
	}
	for _, tc := range s.grantedTags {
		s.mirrorTagRemove(tc.name, tc.count)
	}
}

func (s *Sheet) mirrorOwnedTags() {
	if s.Tags == nil {
		return
	}
	for _, tc := range s.explicitTags {
		s.mirrorTagAdd(tc.name, tc.count)
	}
	for _, tc := range s.grantedTags {
		s.mirrorTagAdd(tc.name, tc.count)
	}
}

func addTagCount(list []tagCount, name string, n int) []tagCount {
	if n <= 0 {
		return list
	}
	idx, found := slices.BinarySearchFunc(list, name, func(tc tagCount, target string) int {
		switch {
		case tc.name < target:
			return -1
		case tc.name > target:
			return 1
		default:
			return 0
		}
	})
	if found {
		list[idx].count += n
		return list
	}
	return slices.Insert(list, idx, tagCount{name: name, count: n})
}

func removeTagCount(list []tagCount, name string, n int) ([]tagCount, bool) {
	if n <= 0 {
		return list, false
	}
	idx, found := slices.BinarySearchFunc(list, name, func(tc tagCount, target string) int {
		switch {
		case tc.name < target:
			return -1
		case tc.name > target:
			return 1
		default:
			return 0
		}
	})
	if !found {
		return list, false
	}
	if list[idx].count > n {
		list[idx].count -= n
		return list, true
	}
	return slices.Delete(list, idx, idx+1), true
}

func (s *Sheet) emitEffect(ev EffectEvent) {
	if len(ev.Tags) > 0 {
		ev.Tags = append([]string(nil), ev.Tags...)
	}
	s.effectQueue = append(s.effectQueue, ev)
}

func (s *Sheet) flushEffectEvents() {
	if s.flushingEvents {
		return
	}
	s.flushingEvents = true
	defer func() {
		clear(s.effectQueue)
		s.effectQueue = s.effectQueue[:0]
		s.flushingEvents = false
	}()
	for i := 0; i < len(s.effectQueue); i++ {
		ev := s.effectQueue[i]
		if ev.Kind != EventEffectRefused && s.hooks != nil {
			if hook := s.hooks[ev.Effect]; hook != nil {
				hook(s, ev)
				if s.dirty {
					s.flush()
				}
			}
		}
		if s.OnEffect != nil {
			s.OnEffect(ev)
			if s.dirty {
				s.flush()
			}
		}
	}
}
