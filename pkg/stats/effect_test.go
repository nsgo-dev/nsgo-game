package stats_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"go.yaml.in/yaml/v3"
)

func TestInstantAndTimedBaseVsModifierRestoration(t *testing.T) {
	s := newSheet(t,
		stats.Def{Name: "health", Base: 100, Min: stats.Float(0), Max: stats.Float(100)},
		stats.Def{Name: "attack", Base: 10},
	)
	var events []stats.EffectEvent
	s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

	// Instant damage permanently modifies base value and returns a non-zero handle.
	hHit, err := s.Apply("enemy", stats.Effect{
		Name: "fireball-hit",
		Kind: stats.EffectInstant,
		Tags: []string{"element.fire"},
		Modifiers: []stats.Modifier{
			{Stat: "health", Op: stats.OpAdd, Value: -35},
		},
	})
	if err != nil {
		t.Fatalf("Apply instant: %v", err)
	}
	if hHit == 0 {
		t.Fatal("instant effect returned zero handle")
	}
	if _, active := s.EffectStatus(hHit); active {
		t.Fatal("instant effect should not stay active on sheet")
	}
	if s.Base("health") != 65 || s.Value("health") != 65 {
		t.Fatalf("health base=%v val=%v, want 65", s.Base("health"), s.Value("health"))
	}

	// Instant overkill clamps base at Min (0), so a later +10 heal brings health to 10 (no negative debt).
	if _, err := s.Apply("enemy", stats.Effect{
		Name:      "nuke",
		Kind:      stats.EffectInstant,
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -200}},
	}); err != nil {
		t.Fatal(err)
	}
	if s.Base("health") != 0 || s.Value("health") != 0 {
		t.Fatalf("after overkill: base=%v val=%v, want 0", s.Base("health"), s.Value("health"))
	}
	if _, err := s.Apply("healer", stats.Effect{
		Name:      "heal",
		Kind:      stats.EffectInstant,
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: 10}},
	}); err != nil {
		t.Fatal(err)
	}
	if s.Base("health") != 10 || s.Value("health") != 10 {
		t.Fatalf("after heal: base=%v val=%v, want 10", s.Base("health"), s.Value("health"))
	}

	// Timed non-periodic buff adds modifiers and restores attack exactly on expiry.
	hBuff, err := s.Apply("hero", stats.Effect{
		Name:      "might",
		Kind:      stats.EffectTimed,
		Steps:     3,
		GrantTags: []string{"status.buff.might"},
		Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpMul, Value: 1.5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Base("attack") != 10 || s.Value("attack") != 15 || !s.HasTag("status.buff.might") || !s.HasTag("status.buff") {
		t.Fatalf("with buff: base=%v val=%v tag=%v", s.Base("attack"), s.Value("attack"), s.HasTag("status.buff.might"))
	}
	for range 3 {
		s.Step()
	}
	if _, ok := s.EffectStatus(hBuff); ok {
		t.Fatal("might should have expired after 3 steps")
	}
	if s.Base("attack") != 10 || s.Value("attack") != 10 || s.HasTag("status.buff.might") {
		t.Fatalf("after expiry: base=%v val=%v tag=%v", s.Base("attack"), s.Value("attack"), s.HasTag("status.buff.might"))
	}

	// Infinite effect stays until RemoveEffect.
	hAura, err := s.Apply("aura", stats.Effect{
		Name:      "aura",
		Kind:      stats.EffectInfinite,
		GrantTags: []string{"status.buff.aura"},
		Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 4}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		s.Step()
	}
	if s.Value("attack") != 14 {
		t.Fatalf("infinite aura attack=%v, want 14", s.Value("attack"))
	}
	if !s.RemoveEffect(hAura) || s.RemoveEffect(hAura) {
		t.Fatal("RemoveEffect should return true once then false")
	}
	if s.Value("attack") != 10 || s.HasTag("status.buff.aura") {
		t.Fatalf("after RemoveEffect: attack=%v tag=%v", s.Value("attack"), s.HasTag("status.buff.aura"))
	}
	if len(events) == 0 || events[0].Kind != stats.EventEffectApplied || !events[0].Instant {
		t.Fatalf("unexpected first event: %+v", events)
	}
}

func TestPeriodicPoisonExactTicksAtExpiryAndReplaySnapshotRestore(t *testing.T) {
	poison := stats.Effect{
		Name:      "poison",
		Kind:      stats.EffectTimed,
		Steps:     300, // 5s at 60 Hz
		Period:    60,  // 1s at 60 Hz
		GrantTags: []string{"status.debuff.poison"},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
	}

	// Run A: uninterrupted 300 steps.
	sA := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0), Max: stats.Float(100)})
	var ticksA []uint64
	var expiredAtA uint64
	sA.OnEffect = func(ev stats.EffectEvent) {
		switch ev.Kind {
		case stats.EventEffectTicked:
			ticksA = append(ticksA, ev.Step)
		case stats.EventEffectExpired:
			expiredAtA = ev.Step
		}
	}
	if _, err := sA.Apply("spider", poison); err != nil {
		t.Fatal(err)
	}

	// Take snapshot mid-effect at step 145 (after 2 ticks, mid-way to 3rd tick).
	var midSnap stats.Snapshot
	for step := 1; step <= 300; step++ {
		sA.Step()
		if step == 145 {
			midSnap = sA.Snapshot()
		}
	}

	wantTicks := []uint64{60, 120, 180, 240, 300}
	if !slices.Equal(ticksA, wantTicks) {
		t.Fatalf("ticks = %v, want %v (5 exact ticks including expiry step)", ticksA, wantTicks)
	}
	if expiredAtA != 300 {
		t.Fatalf("expiredAt = %d, want 300", expiredAtA)
	}
	if sA.Value("health") != 75 || sA.Base("health") != 75 {
		t.Fatalf("health = %v (base %v), want 75", sA.Value("health"), sA.Base("health"))
	}
	if sA.HasTag("status.debuff.poison") {
		t.Fatal("poison tag should be gone after expiry")
	}

	// Run B: round-trip midSnap through BOTH JSON and YAML, restore into a fresh Sheet, finish remaining 155 steps.
	jsonBytes, err := json.Marshal(midSnap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON stats.Snapshot
	if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	yamlBytes, err := yaml.Marshal(fromJSON)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var fromYAML stats.Snapshot
	if err := yaml.Unmarshal(yamlBytes, &fromYAML); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}

	sB := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0), Max: stats.Float(100)})
	if err := sB.Restore(fromYAML); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	var ticksB []uint64
	var tickNumsB []int
	sB.OnEffect = func(ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectTicked {
			ticksB = append(ticksB, ev.Step)
			tickNumsB = append(tickNumsB, ev.Tick)
		}
	}
	for range 155 {
		sB.Step()
	}
	if !slices.Equal(ticksB, []uint64{180, 240, 300}) {
		t.Fatalf("restored ticks = %v, want [180 240 300]", ticksB)
	}
	if !slices.Equal(tickNumsB, []int{3, 4, 5}) {
		t.Fatalf("restored tick numbers = %v, want [3 4 5]", tickNumsB)
	}
	if sB.Value("health") != sA.Value("health") || sB.Base("health") != sA.Base("health") || sB.Steps() != sA.Steps() {
		t.Fatalf("replay diverged: B=(val=%v base=%v steps=%d), A=(val=%v base=%v steps=%d)",
			sB.Value("health"), sB.Base("health"), sB.Steps(),
			sA.Value("health"), sA.Base("health"), sA.Steps())
	}
}

func TestPeriodicTickOnApplyAndAcrossLoopPause(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0)})
	ticks := 0
	s.OnEffect = func(ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectTicked {
			ticks++
		}
	}
	_, err := s.Apply("fire", stats.Effect{
		Name:        "burn",
		Kind:        stats.EffectTimed,
		Steps:       4,
		Period:      2,
		TickOnApply: true,
		Modifiers:   []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Tick #1 happened immediately on apply.
	if ticks != 1 || s.Value("health") != 95 {
		t.Fatalf("after TickOnApply: ticks=%d health=%v, want 1 and 95", ticks, s.Value("health"))
	}

	l := &gameloop.Loop{Rate: 50, Update: func(time.Duration) { s.Step() }}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		l.Run(cx)
		return core.View{}
	})
	// Advance 2 steps (40ms at 50Hz) -> Tick #2 at step 2.
	app.Advance(40 * time.Millisecond)
	if ticks != 2 || s.Value("health") != 90 {
		t.Fatalf("after 2 steps: ticks=%d health=%v, want 2 and 90", ticks, s.Value("health"))
	}
	// Pause for 5 seconds -> zero ticks, zero drift!
	l.SetPaused(true)
	app.Advance(5 * time.Second)
	if ticks != 2 || s.Value("health") != 90 {
		t.Fatalf("while paused: ticks=%d health=%v, want 2 and 90", ticks, s.Value("health"))
	}
	// Unpause and advance 2 more steps -> Tick #3 on expiry step 4, then expires.
	l.SetPaused(false)
	app.Advance(40 * time.Millisecond)
	if ticks != 3 || s.Value("health") != 85 || len(s.ActiveEffects()) != 0 {
		t.Fatalf("after unpause: ticks=%d health=%v active=%d, want 3, 85, 0", ticks, s.Value("health"), len(s.ActiveEffects()))
	}
}

func TestOngoingSuppressionHoldsPeriodAndPreventsTickFarming(t *testing.T) {
	s := newSheet(t,
		stats.Def{Name: "health", Base: 100, Min: stats.Float(0)},
		stats.Def{Name: "speed", Base: 10},
	)
	s.AddTag("env.in-acid")

	var evKinds []stats.EffectEventKind
	var tickSteps []uint64
	s.OnEffect = func(ev stats.EffectEvent) {
		evKinds = append(evKinds, ev.Kind)
		if ev.Kind == stats.EventEffectTicked {
			tickSteps = append(tickSteps, ev.Step)
		}
	}

	h, err := s.Apply("acid", stats.Effect{
		Name:      "acid-burn",
		Kind:      stats.EffectTimed,
		Steps:     10,
		Period:    3,
		GrantTags: []string{"status.debuff.acid"},
		Ongoing:   &tags.QueryDoc{All: []tags.QueryTerm{tags.TagTerm("env.in-acid")}},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -10}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Step 1: active, remaining=9, periodLeft=2.
	s.Step()
	if !s.HasTag("status.debuff.acid") {
		t.Fatal("acid tag should be active on step 1")
	}
	// Remove env.in-acid before step 2 -> suppressed on step 2; duration keeps counting down.
	s.RemoveTag("env.in-acid")
	s.Step() // step 2: suppressed, remaining=8
	st, ok := s.EffectStatus(h)
	if !ok || !st.Suppressed || st.Remaining != 8 || s.HasTag("status.debuff.acid") {
		t.Fatalf("step 2 status = %+v (ok=%v tag=%v)", st, ok, s.HasTag("status.debuff.acid"))
	}
	s.Step() // step 3: still suppressed, remaining=7, NO tick!
	s.Step() // step 4: still suppressed, remaining=6, NO tick!
	if len(tickSteps) != 0 {
		t.Fatalf("ticks fired while suppressed: %v", tickSteps)
	}

	// Re-enter acid before step 5 -> resumes on step 5; next tick MUST be a full period (3 steps) away -> step 8!
	s.AddTag("env.in-acid")
	s.Step() // step 5: resumed, remaining=5, periodLeft=3
	st, _ = s.EffectStatus(h)
	if st.Suppressed || st.PeriodLeft != 3 || !s.HasTag("status.debuff.acid") {
		t.Fatalf("step 5 resumed status = %+v", st)
	}
	s.Step() // step 6: remaining=4, periodLeft=2
	s.Step() // step 7: remaining=3, periodLeft=1
	if len(tickSteps) != 0 {
		t.Fatalf("tick fired too early after resume: %v", tickSteps)
	}
	s.Step() // step 8: remaining=2, periodLeft=0 -> TICK #1!
	if !slices.Equal(tickSteps, []uint64{8}) || s.Value("health") != 90 {
		t.Fatalf("step 8 ticks=%v health=%v, want [8] and 90", tickSteps, s.Value("health"))
	}
	s.Step() // step 9: remaining=1
	s.Step() // step 10: expires without a second tick (periodLeft only reached 1)
	if !slices.Equal(tickSteps, []uint64{8}) || len(s.ActiveEffects()) != 0 {
		t.Fatalf("final ticks=%v active=%d", tickSteps, len(s.ActiveEffects()))
	}

	// Verify toggling requirement every step CANNOT farm ticks.
	s2 := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0)})
	s2.AddTag("env.in-acid")
	farmTicks := 0
	s2.OnEffect = func(ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectTicked {
			farmTicks++
		}
	}
	if _, err := s2.Apply("acid", stats.Effect{
		Name:      "acid-burn",
		Kind:      stats.EffectTimed,
		Steps:     20,
		Period:    3,
		Ongoing:   &tags.QueryDoc{All: []tags.QueryTerm{tags.TagTerm("env.in-acid")}},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -10}},
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if i%2 == 0 {
			s2.RemoveTag("env.in-acid")
		} else {
			s2.AddTag("env.in-acid")
		}
		s2.Step()
	}
	if farmTicks != 0 {
		t.Fatalf("toggling requirement farmed %d ticks, want 0", farmTicks)
	}
}

func TestStackingModesOverflowAndExpiryPolicies(t *testing.T) {
	t.Run("by target, refresh, overflow, opAdd/opMul scaling", func(t *testing.T) {
		s := newSheet(t,
			stats.Def{Name: "attack", Base: 10},
			stats.Def{Name: "speed", Base: 10},
		)
		var events []stats.EffectEvent
		s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

		fury := stats.Effect{
			Name:  "fury",
			Kind:  stats.EffectTimed,
			Steps: 4,
			Stacking: &stats.Stacking{
				Limit:     3,
				By:        stats.StackByTarget,
				OnReapply: stats.ReapplyRefresh,
				OnExpire:  stats.ExpireAll,
			},
			Modifiers: []stats.Modifier{
				{Stat: "attack", Op: stats.OpAdd, Value: 5},
				{Stat: "speed", Op: stats.OpMul, Value: 2},
			},
		}
		h1, err := s.Apply("caster-a", fury)
		if err != nil || h1 == 0 {
			t.Fatalf("apply 1: h=%d err=%v", h1, err)
		}
		s.Step()                             // remaining=3
		h2, err := s.Apply("caster-b", fury) // different source, merges because by: target
		if err != nil || h2 != h1 {
			t.Fatalf("apply 2 should merge into h1=%d, got h2=%d err=%v", h1, h2, err)
		}
		st, _ := s.EffectStatus(h1)
		if st.Stacks != 2 || st.Remaining != 4 { // refreshed to 4
			t.Fatalf("after stack 2: %+v, want stacks=2 remaining=4", st)
		}
		if s.Value("attack") != 20 || s.Value("speed") != 40 { // 10+2*5=20, 10*2^2=40
			t.Fatalf("2 stacks: attack=%v speed=%v, want 20 and 40", s.Value("attack"), s.Value("speed"))
		}
		if _, err := s.Apply("caster-c", fury); err != nil {
			t.Fatal(err)
		}
		if s.Value("attack") != 25 || s.Value("speed") != 80 { // 10+3*5=25, 10*2^3=80
			t.Fatalf("3 stacks: attack=%v speed=%v, want 25 and 80", s.Value("attack"), s.Value("speed"))
		}
		// 4th application overflows -> refused with RefuseStackLimit!
		h4, err := s.Apply("caster-d", fury)
		if err != nil || h4 != 0 {
			t.Fatalf("overflow apply: h=%d err=%v, want 0, nil", h4, err)
		}
		last := events[len(events)-1]
		if last.Kind != stats.EventEffectRefused || last.Reason != stats.RefuseStackLimit {
			t.Fatalf("overflow event = %+v, want Refused(RefuseStackLimit)", last)
		}
		// All 3 stacks expire together after 4 steps (onExpire: all).
		for range 4 {
			s.Step()
		}
		if s.Value("attack") != 10 || s.Value("speed") != 10 || len(s.ActiveEffects()) != 0 {
			t.Fatalf("after onExpire:all: attack=%v speed=%v active=%d", s.Value("attack"), s.Value("speed"), len(s.ActiveEffects()))
		}
	})

	t.Run("by source keeps separate stacks per caster", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		curse := stats.Effect{
			Name:  "curse",
			Kind:  stats.EffectTimed,
			Steps: 5,
			Stacking: &stats.Stacking{
				Limit:     2,
				By:        stats.StackBySource,
				OnReapply: stats.ReapplyRefresh,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: -2}},
		}
		hA1, _ := s.Apply("witch-a", curse)
		hA2, _ := s.Apply("witch-a", curse)
		hA3, _ := s.Apply("witch-a", curse) // overflow for witch-a
		hB1, _ := s.Apply("witch-b", curse) // separate stack for witch-b
		if hA1 == 0 || hA2 != hA1 || hA3 != 0 || hB1 == 0 || hB1 == hA1 {
			t.Fatalf("handles: A1=%d A2=%d A3=%d B1=%d", hA1, hA2, hA3, hB1)
		}
		// 2 stacks from witch-a (-4) + 1 stack from witch-b (-2) = 4.
		if s.Value("attack") != 4 {
			t.Fatalf("attack = %v, want 4", s.Value("attack"))
		}
	})

	t.Run("onReapply extend and keep", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		ext := stats.Effect{
			Name:      "extend-buff",
			Kind:      stats.EffectTimed,
			Steps:     5,
			Stacking:  &stats.Stacking{Limit: 3, OnReapply: stats.ReapplyExtend},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
		}
		hExt, _ := s.Apply("a", ext)
		s.Step() // remaining=4
		_, _ = s.Apply("a", ext)
		if st, _ := s.EffectStatus(hExt); st.Remaining != 9 || st.Stacks != 2 {
			t.Fatalf("extend: %+v, want remaining=9 stacks=2", st)
		}

		keep := stats.Effect{
			Name:      "keep-buff",
			Kind:      stats.EffectTimed,
			Steps:     5,
			Stacking:  &stats.Stacking{Limit: 3, OnReapply: stats.ReapplyKeep},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
		}
		hKeep, _ := s.Apply("a", keep)
		s.Step() // remaining=4
		_, _ = s.Apply("a", keep)
		if st, _ := s.EffectStatus(hKeep); st.Remaining != 4 || st.Stacks != 2 {
			t.Fatalf("keep: %+v, want remaining=4 stacks=2", st)
		}
	})

	t.Run("onReapply separate creates independent instances up to limit", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		sep := stats.Effect{
			Name:      "bleed",
			Kind:      stats.EffectTimed,
			Steps:     3,
			Stacking:  &stats.Stacking{Limit: 2, By: stats.StackByTarget, OnReapply: stats.ReapplySeparate},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: -1}},
		}
		h1, _ := s.Apply("a", sep)
		s.Step() // h1 remaining=2
		h2, _ := s.Apply("b", sep)
		h3, _ := s.Apply("c", sep) // limit 2 -> refused!
		if h1 == 0 || h2 == 0 || h1 == h2 || h3 != 0 {
			t.Fatalf("separate handles: h1=%d h2=%d h3=%d", h1, h2, h3)
		}
		if s.Value("attack") != 8 {
			t.Fatalf("attack = %v, want 8", s.Value("attack"))
		}
		s.Step() // h1 rem=1, h2 rem=2
		s.Step() // h1 expires, h2 rem=1
		if s.Value("attack") != 9 || len(s.ActiveEffects()) != 1 {
			t.Fatalf("after h1 expires: attack=%v active=%d", s.Value("attack"), len(s.ActiveEffects()))
		}
	})

	t.Run("period keep vs reset on reapply", func(t *testing.T) {
		sKeep := newSheet(t, stats.Def{Name: "hp", Base: 100})
		dotKeep := stats.Effect{
			Name:      "dot",
			Kind:      stats.EffectTimed,
			Steps:     10,
			Period:    4,
			Stacking:  &stats.Stacking{Limit: 3, OnReapply: stats.ReapplyRefresh, Period: stats.PeriodKeep},
			Modifiers: []stats.Modifier{{Stat: "hp", Op: stats.OpAdd, Value: -5}},
		}
		hKeep, _ := sKeep.Apply("a", dotKeep)
		sKeep.Step() // periodLeft=3
		sKeep.Step() // periodLeft=2
		_, _ = sKeep.Apply("a", dotKeep)
		if st, _ := sKeep.EffectStatus(hKeep); st.PeriodLeft != 2 {
			t.Fatalf("period:keep periodLeft=%d, want 2", st.PeriodLeft)
		}
		sKeep.Step()
		sKeep.Step() // ticks at step 4 with 2 stacks (-10)
		if sKeep.Value("hp") != 90 {
			t.Fatalf("period:keep hp=%v, want 90", sKeep.Value("hp"))
		}

		sReset := newSheet(t, stats.Def{Name: "hp", Base: 100})
		dotReset := dotKeep
		dotReset.Stacking = &stats.Stacking{Limit: 3, OnReapply: stats.ReapplyRefresh, Period: stats.PeriodReset}
		hReset, _ := sReset.Apply("a", dotReset)
		sReset.Step() // periodLeft=3
		sReset.Step() // periodLeft=2
		_, _ = sReset.Apply("a", dotReset)
		if st, _ := sReset.EffectStatus(hReset); st.PeriodLeft != 4 {
			t.Fatalf("period:reset periodLeft=%d, want 4", st.PeriodLeft)
		}
		sReset.Step()
		sReset.Step()
		if sReset.Value("hp") != 100 {
			t.Fatalf("period:reset ticked early: hp=%v", sReset.Value("hp"))
		}
	})

	t.Run("onExpire one drops one stack at a time", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		var expiredStacks []int
		s.OnEffect = func(ev stats.EffectEvent) {
			if ev.Kind == stats.EventEffectExpired {
				expiredStacks = append(expiredStacks, ev.Stacks)
			}
		}
		frenzy := stats.Effect{
			Name:      "frenzy",
			Kind:      stats.EffectTimed,
			Steps:     2,
			Stacking:  &stats.Stacking{Limit: 3, OnReapply: stats.ReapplyRefresh, OnExpire: stats.ExpireOne},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 5}},
		}
		_, _ = s.Apply("a", frenzy)
		_, _ = s.Apply("a", frenzy)
		_, _ = s.Apply("a", frenzy) // 3 stacks -> attack 25
		if s.Value("attack") != 25 {
			t.Fatalf("3 stacks attack=%v, want 25", s.Value("attack"))
		}
		s.Step()
		s.Step() // drops to 2 stacks -> attack 20, remaining=2
		if s.Value("attack") != 20 {
			t.Fatalf("after 1st expire: attack=%v, want 20", s.Value("attack"))
		}
		s.Step()
		s.Step() // drops to 1 stack -> attack 15, remaining=2
		if s.Value("attack") != 15 {
			t.Fatalf("after 2nd expire: attack=%v, want 15", s.Value("attack"))
		}
		s.Step()
		s.Step() // expires completely -> attack 10
		if s.Value("attack") != 10 || len(s.ActiveEffects()) != 0 {
			t.Fatalf("after 3rd expire: attack=%v active=%d", s.Value("attack"), len(s.ActiveEffects()))
		}
		if !slices.Equal(expiredStacks, []int{2, 1, 0}) {
			t.Fatalf("expiredStacks = %v, want [2 1 0]", expiredStacks)
		}
	})
}

func TestImmunityRequireStackingCheckedBeforeChanceDrawsNoRandom(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0)})
	rng := random.New(42)
	s.Random = rng

	var refused []stats.RefuseReason
	s.OnEffect = func(ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectRefused {
			refused = append(refused, ev.Reason)
		}
	}

	// Grant immunity to status.debuff (parent matches status.debuff.poison!).
	wardHandle, err := s.Apply("ward", stats.Effect{
		Name:      "debuff-ward",
		Kind:      stats.EffectInfinite,
		GrantTags: []string{"status.buff.ward"},
		ImmuneTo:  &tags.QueryDoc{Any: []tags.QueryTerm{tags.TagTerm("status.debuff")}},
	})
	if err != nil {
		t.Fatal(err)
	}

	before := rng.State()
	poison := stats.Effect{
		Name:      "poison",
		Kind:      stats.EffectTimed,
		Steps:     10,
		Period:    5,
		Chance:    stats.Float(0.5),
		GrantTags: []string{"status.debuff.poison"},
		Require:   &tags.QueryDoc{All: []tags.QueryTerm{tags.TagTerm("status.vulnerable")}},
		Stacking:  &stats.Stacking{Limit: 1},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
	}

	// 1. Refused by immunity -> MUST NOT draw from RNG!
	if h, err := s.Apply("enemy", poison); err != nil || h != 0 {
		t.Fatalf("expected immune refusal, got h=%d err=%v", h, err)
	}
	if rng.State() != before {
		t.Fatal("immune refusal drew from random.Stream")
	}

	// Remove immunity -> now fails Require -> MUST NOT draw from RNG!
	s.RemoveEffect(wardHandle)
	if h, err := s.Apply("enemy", poison); err != nil || h != 0 {
		t.Fatalf("expected require refusal, got h=%d err=%v", h, err)
	}
	if rng.State() != before {
		t.Fatal("require refusal drew from random.Stream")
	}

	// Satisfy Require -> chance rolls deterministically until it succeeds, then stack limit refuses WITHOUT drawing RNG!
	s.AddTag("status.vulnerable")
	var applied stats.EffectHandle
	for range 20 {
		h, err := s.Apply("enemy", poison)
		if err != nil {
			t.Fatal(err)
		}
		if h != 0 {
			applied = h
			break
		}
	}
	if applied == 0 {
		t.Fatal("poison never succeeded in 20 rolls at chance 0.5")
	}
	afterApply := rng.State()
	// Now at stack limit 1 -> overflow refusal MUST NOT draw from RNG!
	if h, err := s.Apply("enemy", poison); err != nil || h != 0 {
		t.Fatalf("expected stack limit refusal, got h=%d err=%v", h, err)
	}
	if rng.State() != afterApply {
		t.Fatal("stack limit refusal drew from random.Stream")
	}
	if refused[0] != stats.RefuseImmune || refused[1] != stats.RefuseRequirement || refused[len(refused)-1] != stats.RefuseStackLimit {
		t.Fatalf("refused reasons = %v", refused)
	}

	// Missing Random stream returns ErrNoRandomStream when 0 < chance < 1.
	noRNG := newSheet(t, stats.Def{Name: "health", Base: 100})
	if _, err := noRNG.Apply("enemy", stats.Effect{
		Name:      "lucky",
		Kind:      stats.EffectInstant,
		Chance:    stats.Float(0.5),
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -1}},
	}); !errors.Is(err, stats.ErrNoRandomStream) {
		t.Fatalf("nil Random err = %v, want ErrNoRandomStream", err)
	}
}

func TestEffectHookTagsContainerMirrorAndCueRollbackDeduplication(t *testing.T) {
	reg, err := tags.NewRegistry(
		tags.Definition{Name: "status.debuff.burn"},
		tags.Definition{Name: "cue.hit.fire"},
	)
	if err != nil {
		t.Fatal(err)
	}
	burnTag, _ := reg.Lookup("status.debuff.burn")
	debuffTag, _ := reg.Lookup("status.debuff")

	cueSet, err := cues.Parse([]byte(`version: 1
cues:
  - tag: status.debuff.burn
    once: true
    whileActive: true
    flash:
      color: '#ff6600'
      duration: 50ms
`))
	if err != nil {
		t.Fatal(err)
	}

	var flashes, stops int
	player, err := cues.NewPlayer(cueSet, cues.Hooks{
		Flash: func(cues.Flash, cues.Event) { flashes++ },
		Stop:  func(cues.Cue, cues.Event) { stops++ },
	})
	if err != nil {
		t.Fatal(err)
	}

	s := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0)})
	s.Tags = tags.NewContainer(reg)

	hookCalls := 0
	s.SetEffectHook("burn", func(sh *stats.Sheet, ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectTicked {
			hookCalls++
		}
	})
	s.OnEffect = func(ev stats.EffectEvent) {
		for _, ce := range ev.CueEvents("hero") {
			player.Dispatch(ce)
		}
	}

	burn := stats.Effect{
		Name:      "burn",
		Kind:      stats.EffectTimed,
		Steps:     6,
		Period:    3,
		GrantTags: []string{"status.debuff.burn"},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -5}},
	}

	// Snapshot at step 0 before burn, then apply burn and run 3 steps (apply + tick 1).
	snap0 := s.Snapshot()
	if _, err := s.Apply("mage", burn); err != nil {
		t.Fatal(err)
	}
	if !s.Tags.Has(burnTag) || !s.Tags.Has(debuffTag) {
		t.Fatal("Sheet.Tags did not mirror GrantTags")
	}
	for range 3 {
		s.Step()
	}
	// Apply fired once + whileActive (2 Flash calls: 1 Executed + 1 Added), then tick 1 fired 1 Executed = 3 flashes total.
	if flashes != 3 || hookCalls != 1 {
		t.Fatalf("before rollback: flashes=%d hookCalls=%d, want 3 and 1", flashes, hookCalls)
	}

	// Rollback to snap0: Tags container is cleanly restored (no burnTag)!
	if err := s.Restore(snap0); err != nil {
		t.Fatal(err)
	}
	if s.Tags.Has(burnTag) {
		t.Fatal("Restore did not unmirror burnTag from Sheet.Tags")
	}

	// Re-simulate the exact same burn + 3 steps -> cues MUST be deduplicated by (handle, step)!
	if _, err := s.Apply("mage", burn); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.Step()
	}
	player.Reconcile(s.ActiveCues("hero"), s.Steps())
	if flashes != 3 || stops != 0 {
		t.Fatalf("after rollback re-simulation: flashes=%d stops=%d, want 3 and 0 (no duplicate flash or loop restart)", flashes, stops)
	}
	if hookCalls != 2 {
		t.Fatalf("hookCalls = %d, want 2 (1 initial + 1 re-simulated)", hookCalls)
	}

	// Finish remaining 3 steps -> tick 2 (step 6) fires 1 new flash, then expiry stops the whileActive cue.
	for range 3 {
		s.Step()
	}
	if flashes != 4 || stops != 1 || s.Tags.Has(burnTag) {
		t.Fatalf("after expiry: flashes=%d stops=%d hasTag=%v, want 4, 1, false", flashes, stops, s.Tags.Has(burnTag))
	}
}

func TestVersion1AndVersion2Validation(t *testing.T) {
	// Version 1 file with grantTags and flat immuneTo list loads and round-trips byte-for-byte.
	v1YAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/stats.v1.json
version: 1
stats:
  - name: health
    base: 100
effects:
  - name: ward
    grantTags:
      - status.buff.ward
    immuneTo:
      - status.debuff.poison
    modifiers:
      - stat: health
        op: add
        value: 10
`
	f1, err := stats.Parse([]byte(v1YAML))
	if err != nil {
		t.Fatalf("Parse v1: %v", err)
	}
	out1, err := stats.Encode(f1)
	if err != nil {
		t.Fatalf("Encode v1: %v", err)
	}
	if string(out1) != v1YAML {
		t.Fatalf("v1 round-trip changed:\n%s\nwant:\n%s", out1, v1YAML)
	}

	// Version 1 refuses v2-only fields.
	v1WithV2Field := `version: 1
stats:
  - name: health
    base: 100
effects:
  - name: poison
    kind: timed
    steps: 10
    period: 5
    tickOnApply: true
    modifiers:
      - stat: health
        op: add
        value: -1
`
	if _, err := stats.Parse([]byte(v1WithV2Field)); err == nil {
		t.Fatal("v1 accepted v2 tickOnApply field")
	}

	// Version 2 rejects invalid combinations.
	invalidV2 := map[string]string{
		"tickOnApply without period": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: timed
    steps: 5
    tickOnApply: true
    modifiers:
      - stat: hp
        op: add
        value: -1
`,
		"chance out of range": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: instant
    chance: 1.5
    modifiers:
      - stat: hp
        op: add
        value: -1
`,
		"instant with stacking": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: instant
    stacking:
      limit: 2
    modifiers:
      - stat: hp
        op: add
        value: -1
`,
		"empty require query": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: instant
    require: {}
    modifiers:
      - stat: hp
        op: add
        value: -1
`,
		"onExpire one on infinite": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: infinite
    stacking:
      limit: 2
      onExpire: one
    modifiers:
      - stat: hp
        op: add
        value: 1
`,
		"bad stacking limit": `version: 2
stats:
  - name: hp
    base: 10
effects:
  - name: bad
    kind: timed
    steps: 5
    stacking:
      limit: 0
    modifiers:
      - stat: hp
        op: add
        value: 1
`,
	}
	for name, src := range invalidV2 {
		t.Run(name, func(t *testing.T) {
			if _, err := stats.Parse([]byte(src)); err == nil {
				t.Fatalf("Parse accepted invalid v2 case %q", name)
			}
		})
	}
}

func TestPeriodicExpireOneDoesNotDoubleDecrementPeriod(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "health", Base: 100, Min: stats.Float(0)})
	var tickSteps []uint64
	var tickStacks []int
	s.OnEffect = func(ev stats.EffectEvent) {
		if ev.Kind == stats.EventEffectTicked {
			tickSteps = append(tickSteps, ev.Step)
			tickStacks = append(tickStacks, ev.Stacks)
		}
	}

	eff := stats.Effect{
		Name:   "bleed",
		Kind:   stats.EffectTimed,
		Steps:  5,
		Period: 3,
		Stacking: &stats.Stacking{
			Limit:     3,
			By:        stats.StackByTarget,
			OnReapply: stats.ReapplyRefresh,
			Period:    stats.PeriodKeep,
			OnExpire:  stats.ExpireOne,
		},
		Modifiers: []stats.Modifier{{Stat: "health", Op: stats.OpAdd, Value: -2}},
	}
	if _, err := s.Apply("a", eff); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply("b", eff); err != nil {
		t.Fatal(err)
	}

	// Steps 1..10:
	// - Step 3: tick #1 (2 stacks, -4 hp), periodLeft resets to 3.
	// - Step 5: duration reaches 0 with periodLeft 2 -> 1 (not due yet), drops to 1 stack and remaining resets to 5.
	// - Step 6: periodLeft 1 -> 0 -> tick #2 (1 stack, -2 hp), periodLeft resets to 3.
	// - Step 9: tick #3 (1 stack, -2 hp), periodLeft resets to 3.
	// - Step 10: expires completely (periodLeft 2 -> 1, not due).
	for range 10 {
		s.Step()
	}

	wantSteps := []uint64{3, 6, 9}
	wantStacks := []int{2, 1, 1}
	if !slices.Equal(tickSteps, wantSteps) {
		t.Fatalf("tick steps = %v, want %v", tickSteps, wantSteps)
	}
	if !slices.Equal(tickStacks, wantStacks) {
		t.Fatalf("tick stacks = %v, want %v", tickStacks, wantStacks)
	}
	if got := s.Value("health"); got != 92 {
		t.Fatalf("health = %v, want 92", got)
	}
}

func TestReapplyExtendSaturatesAtMaxInt(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "attack", Base: 10})
	eff := stats.Effect{
		Name:  "long-buff",
		Kind:  stats.EffectTimed,
		Steps: math.MaxInt - 2,
		Stacking: &stats.Stacking{
			Limit:     3,
			By:        stats.StackByTarget,
			OnReapply: stats.ReapplyExtend,
		},
		Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
	}
	h, err := s.Apply("a", eff)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Apply("b", eff); err != nil {
		t.Fatal(err)
	}
	st, ok := s.EffectStatus(h)
	if !ok {
		t.Fatal("effect missing after extend")
	}
	if st.Remaining != math.MaxInt {
		t.Fatalf("remaining = %d, want math.MaxInt", st.Remaining)
	}
	s.Step()
	st, ok = s.EffectStatus(h)
	if !ok || st.Remaining != math.MaxInt-1 {
		t.Fatalf("after 1 step: ok=%v remaining=%d, want true and %d", ok, st.Remaining, math.MaxInt-1)
	}
}

func TestRefreshErrNoRandomStreamFlushesDetachedState(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "attack", Base: 10})
	var changes []stats.Change
	var events []stats.EffectEvent
	s.OnChange = func(c stats.Change) { changes = append(changes, c) }
	s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

	if _, err := s.Apply("src", stats.Effect{
		Name:      "might",
		Kind:      stats.EffectInfinite,
		Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 5}},
	}); err != nil {
		t.Fatal(err)
	}
	changes = nil
	events = nil

	// Refresh with a chance effect when Sheet.Random is nil returns ErrNoRandomStream,
	// and must still flush the detached prior effect's stat change and expiry event.
	_, err := s.Refresh("src", stats.Effect{
		Name:      "proc",
		Kind:      stats.EffectInfinite,
		Chance:    stats.Float(0.5),
		Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 3}},
	})
	if !errors.Is(err, stats.ErrNoRandomStream) {
		t.Fatalf("Refresh err = %v, want ErrNoRandomStream", err)
	}
	if got := s.Value("attack"); got != 10 {
		t.Fatalf("attack = %v, want 10", got)
	}
	if len(changes) != 1 || changes[0].Old != 15 || changes[0].New != 10 {
		t.Fatalf("changes = %+v, want [{attack 15 10}]", changes)
	}
	if len(events) != 1 || events[0].Kind != stats.EventEffectExpired || events[0].Effect != "might" {
		t.Fatalf("events = %+v, want single expired event for might", events)
	}
}

func TestRestoreRejectsMalformedEffectSnapshots(t *testing.T) {
	s := newSheet(t, stats.Def{Name: "attack", Base: 10})

	cases := map[string]stats.Snapshot{
		"nextId below standalone max with omitted modIds": {
			Bases: []stats.BaseState{{Stat: "attack", Base: 10}},
			Modifiers: []stats.ModifierState{{
				ID:    5,
				Stat:  "attack",
				Op:    stats.OpAdd,
				Value: 1,
			}},
			Effects: []stats.EffectState{{
				Handle: 1,
				Effect: stats.Effect{
					Name:      "buff",
					Kind:      stats.EffectInfinite,
					Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 2}},
				},
				Stacks: 1,
			}},
			NextID:           0,
			NextEffectHandle: 1,
		},
		"periodic effect with modIds": {
			Bases: []stats.BaseState{{Stat: "attack", Base: 10}},
			Effects: []stats.EffectState{{
				Handle: 1,
				Effect: stats.Effect{
					Name:      "dot",
					Kind:      stats.EffectTimed,
					Steps:     10,
					Period:    2,
					Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: -1}},
				},
				Stacks:     1,
				Remaining:  10,
				PeriodLeft: 2,
				ModIDs:     []stats.ID{1},
			}},
			NextID:           1,
			NextEffectHandle: 1,
		},
		"stacks > 1 on non-stacking effect": {
			Bases: []stats.BaseState{{Stat: "attack", Base: 10}},
			Effects: []stats.EffectState{{
				Handle: 1,
				Effect: stats.Effect{
					Name:      "buff",
					Kind:      stats.EffectInfinite,
					Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 2}},
				},
				Stacks: 2,
			}},
			NextID:           1,
			NextEffectHandle: 1,
		},
		"stacks > 1 on separate reapply effect": {
			Bases: []stats.BaseState{{Stat: "attack", Base: 10}},
			Effects: []stats.EffectState{{
				Handle: 1,
				Effect: stats.Effect{
					Name: "buff",
					Kind: stats.EffectInfinite,
					Stacking: &stats.Stacking{
						Limit:     3,
						OnReapply: stats.ReapplySeparate,
					},
					Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 2}},
				},
				Stacks: 2,
			}},
			NextID:           1,
			NextEffectHandle: 1,
		},
	}

	for name, snap := range cases {
		t.Run(name, func(t *testing.T) {
			if err := s.Restore(snap); !errors.Is(err, stats.ErrInvalidSnapshot) {
				t.Fatalf("Restore(%s) err = %v, want ErrInvalidSnapshot", name, err)
			}
		})
	}
}

func TestEffectCueFieldRoundTripValidationAndEvents(t *testing.T) {
	src := `# yaml-language-server: $schema=https://nsgo.games/schemas/stats.v2.json
version: 2
stats:
  - name: health
    base: 100
effects:
  - name: burning
    kind: timed
    steps: 4
    cue: cue.status.burning
`
	f, err := stats.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := stats.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(encoded) != src {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, src)
	}

	// Version 1 refuses cue; version 2 refuses invalid cue tag.
	for name, bad := range map[string]string{
		"v1 with cue": "version: 1\nstats:\n  - name: health\n    base: 100\neffects:\n  - name: b\n    steps: 2\n    cue: cue.status.burning\n    modifiers:\n      - stat: health\n        op: add\n        value: -1\n",
		"v2 bad cue":  "version: 2\nstats:\n  - name: health\n    base: 100\neffects:\n  - name: b\n    kind: timed\n    steps: 2\n    cue: 123bad\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := stats.Parse([]byte(bad)); err == nil {
				t.Fatalf("Parse accepted %q", name)
			}
		})
	}

	s, err := f.NewSheet()
	if err != nil {
		t.Fatal(err)
	}
	var got []cues.Event
	s.OnEffect = func(ev stats.EffectEvent) {
		if ev.Cue != "cue.status.burning" {
			t.Errorf("EffectEvent.Cue = %q, want cue.status.burning", ev.Cue)
		}
		got = append(got, ev.CueEvents("hero")...)
	}
	burn, _ := f.Effect("burning")
	if _, err := s.Apply("trap", burn); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Tag != "cue.status.burning" || got[0].Kind != cues.EventExecuted || got[1].Kind != cues.EventAdded {
		t.Fatalf("apply cue events = %+v", got)
	}
	if active := s.ActiveCues("hero"); len(active) != 1 || active[0] != (cues.Active{Tag: "cue.status.burning", Target: "hero"}) {
		t.Fatalf("ActiveCues = %+v", active)
	}
	if activeEffs := s.ActiveEffects(); len(activeEffs) != 1 || activeEffs[0].Cue != "cue.status.burning" {
		t.Fatalf("ActiveEffects = %+v", activeEffs)
	}

	// Snapshot/Restore preserves Cue.
	snap := s.Snapshot()
	s2, _ := f.NewSheet()
	if err := s2.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if active := s2.ActiveCues("hero"); len(active) != 1 || active[0].Tag != "cue.status.burning" {
		t.Fatalf("restored ActiveCues = %+v", active)
	}
}

func TestStackingAtLimitReapply(t *testing.T) {
	t.Run("refresh keeps stacks, refreshes duration, preserves periodic phase, no cues or recompute", func(t *testing.T) {
		cueSet, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.status.sunder
    once: true
    whileActive: true
    flash:
      color: '#ffaa00'
      duration: 50ms
`))
		if err != nil {
			t.Fatal(err)
		}
		var flashes, stops int
		player, err := cues.NewPlayer(cueSet, cues.Hooks{
			Flash: func(cues.Flash, cues.Event) { flashes++ },
			Stop:  func(cues.Cue, cues.Event) { stops++ },
		})
		if err != nil {
			t.Fatal(err)
		}

		s := newSheet(t, stats.Def{Name: "armor", Base: 100})
		var changes []stats.Change
		var events []stats.EffectEvent
		var hookEvents []stats.EffectEvent
		s.OnChange = func(c stats.Change) { changes = append(changes, c) }
		s.SetEffectHook("sunder", func(_ *stats.Sheet, ev stats.EffectEvent) {
			hookEvents = append(hookEvents, ev)
		})
		s.OnEffect = func(ev stats.EffectEvent) {
			events = append(events, ev)
			for _, ce := range ev.CueEvents("boss") {
				player.Dispatch(ce)
			}
		}

		sunder := stats.Effect{
			Name:  "sunder",
			Kind:  stats.EffectTimed,
			Steps: 10,
			Cue:   "cue.status.sunder",
			Stacking: &stats.Stacking{
				Limit:     3,
				OnReapply: stats.ReapplyRefresh,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "armor", Op: stats.OpAdd, Value: -5}},
		}

		h1, err := s.Apply("player", sunder)
		if err != nil || h1 == 0 {
			t.Fatalf("apply 1: h=%d err=%v", h1, err)
		}
		_, _ = s.Apply("player", sunder)
		_, _ = s.Apply("player", sunder)
		for range 4 {
			s.Step()
		}
		if st, _ := s.EffectStatus(h1); st.Stacks != 3 || st.Remaining != 6 {
			t.Fatalf("before cap reapply: %+v, want stacks=3 remaining=6", st)
		}
		if s.Value("armor") != 85 {
			t.Fatalf("armor = %v, want 85", s.Value("armor"))
		}

		// Reset observers before reapplying at the cap.
		changes = nil
		events = nil
		hookEvents = nil
		flashesBefore, stopsBefore := flashes, stops

		h4, err := s.Apply("player", sunder)
		if err != nil || h4 != h1 {
			t.Fatalf("reapply at cap: h=%d err=%v, want h1=%d, nil", h4, err, h1)
		}
		st, ok := s.EffectStatus(h1)
		if !ok || st.Stacks != 3 || st.Remaining != 10 {
			t.Fatalf("after cap reapply: ok=%v status=%+v, want stacks=3 remaining=10", ok, st)
		}
		if mods := s.Modifiers(); len(mods) != 1 || mods[0].Remaining != 10 {
			t.Fatalf("modifiers = %+v, want single modifier with remaining=10", mods)
		}
		if len(changes) != 0 {
			t.Fatalf("cap reapply triggered stat changes: %+v", changes)
		}
		if flashes != flashesBefore || stops != stopsBefore {
			t.Fatalf("cap reapply fired cues: flashes %d->%d stops %d->%d", flashesBefore, flashes, stopsBefore, stops)
		}
		if len(events) != 1 || events[0].Kind != stats.EventEffectRefreshed || events[0].Handle != h1 || events[0].Stacks != 3 || events[0].Reason != stats.RefuseNone {
			t.Fatalf("events = %+v, want single EventEffectRefreshed", events)
		}
		if events[0].Kind.String() != "refreshed" {
			t.Fatalf("EventEffectRefreshed.String() = %q, want refreshed", events[0].Kind.String())
		}
		if len(hookEvents) != 1 || hookEvents[0].Kind != stats.EventEffectRefreshed {
			t.Fatalf("hookEvents = %+v, want single EventEffectRefreshed", hookEvents)
		}
		if len(events[0].CueEvents("boss")) != 0 {
			t.Fatalf("EventEffectRefreshed produced cue events: %+v", events[0].CueEvents("boss"))
		}

		// Periodic effect preserves periodic phase under PeriodKeep (default).
		sDot := newSheet(t, stats.Def{Name: "hp", Base: 100})
		bleed := stats.Effect{
			Name:   "bleed",
			Kind:   stats.EffectTimed,
			Steps:  10,
			Period: 4,
			Stacking: &stats.Stacking{
				Limit:     2,
				OnReapply: stats.ReapplyRefresh,
				AtLimit:   stats.AtLimitReapply,
				Period:    stats.PeriodKeep,
			},
			Modifiers: []stats.Modifier{{Stat: "hp", Op: stats.OpAdd, Value: -5}},
		}
		hDot, _ := sDot.Apply("a", bleed)
		_, _ = sDot.Apply("a", bleed)
		sDot.Step() // remaining=9, periodLeft=3
		sDot.Step() // remaining=8, periodLeft=2
		if h, err := sDot.Apply("a", bleed); err != nil || h != hDot {
			t.Fatalf("bleed cap reapply: h=%d err=%v", h, err)
		}
		if st, _ := sDot.EffectStatus(hDot); st.Stacks != 2 || st.Remaining != 10 || st.PeriodLeft != 2 {
			t.Fatalf("bleed after cap reapply: %+v, want stacks=2 remaining=10 periodLeft=2", st)
		}
		sDot.Step() // periodLeft=1
		sDot.Step() // step 4: ticks with 2 stacks (-10)
		if sDot.Value("hp") != 90 {
			t.Fatalf("hp after preserved periodic tick = %v, want 90", sDot.Value("hp"))
		}

		// Periodic effect resets period countdown under PeriodReset.
		sReset := newSheet(t, stats.Def{Name: "hp", Base: 100})
		bleedReset := bleed
		bleedReset.Stacking = &stats.Stacking{
			Limit:     2,
			OnReapply: stats.ReapplyRefresh,
			AtLimit:   stats.AtLimitReapply,
			Period:    stats.PeriodReset,
		}
		hReset, _ := sReset.Apply("a", bleedReset)
		_, _ = sReset.Apply("a", bleedReset)
		sReset.Step()
		sReset.Step()
		_, _ = sReset.Apply("a", bleedReset)
		if st, _ := sReset.EffectStatus(hReset); st.PeriodLeft != 4 || st.Remaining != 10 {
			t.Fatalf("bleed period:reset at cap: %+v, want remaining=10 periodLeft=4", st)
		}
	})

	t.Run("extend and keep at limit", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		var events []stats.EffectEvent
		s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

		ext := stats.Effect{
			Name:  "extend-cap",
			Kind:  stats.EffectTimed,
			Steps: 5,
			Stacking: &stats.Stacking{
				Limit:     2,
				OnReapply: stats.ReapplyExtend,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 3}},
		}
		hExt, _ := s.Apply("a", ext)
		s.Step()                 // rem=4
		_, _ = s.Apply("a", ext) // stacks=2, rem=9
		s.Step()                 // rem=8
		events = nil
		hExt3, err := s.Apply("a", ext)
		if err != nil || hExt3 != hExt {
			t.Fatalf("extend at cap: h=%d err=%v", hExt3, err)
		}
		if st, _ := s.EffectStatus(hExt); st.Stacks != 2 || st.Remaining != 13 {
			t.Fatalf("extend at cap status = %+v, want stacks=2 remaining=13", st)
		}
		if mods := s.Modifiers(); len(mods) != 1 || mods[0].Remaining != 13 {
			t.Fatalf("extend at cap modifiers = %+v, want remaining=13", mods)
		}
		if len(events) != 1 || events[0].Kind != stats.EventEffectRefreshed || events[0].Stacks != 2 {
			t.Fatalf("extend at cap events = %+v", events)
		}

		// Extend saturation at MaxInt.
		sMax := newSheet(t, stats.Def{Name: "attack", Base: 10})
		longEff := stats.Effect{
			Name:  "long",
			Kind:  stats.EffectTimed,
			Steps: math.MaxInt - 2,
			Stacking: &stats.Stacking{
				Limit:     1,
				OnReapply: stats.ReapplyExtend,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
		}
		hLong, _ := sMax.Apply("a", longEff)
		_, _ = sMax.Apply("a", longEff)
		if st, _ := sMax.EffectStatus(hLong); st.Remaining != math.MaxInt || st.Stacks != 1 {
			t.Fatalf("maxint extend at cap: %+v, want remaining=MaxInt stacks=1", st)
		}

		// Keep preserves remaining steps and emits EventEffectRefreshed rather than refusing.
		keep := stats.Effect{
			Name:  "keep-cap",
			Kind:  stats.EffectTimed,
			Steps: 5,
			Stacking: &stats.Stacking{
				Limit:     2,
				OnReapply: stats.ReapplyKeep,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
		}
		hKeep, _ := s.Apply("a", keep)
		s.Step()                  // rem=4
		_, _ = s.Apply("a", keep) // stacks=2, rem=4
		s.Step()                  // rem=3
		events = nil
		hKeep3, err := s.Apply("a", keep)
		if err != nil || hKeep3 != hKeep {
			t.Fatalf("keep at cap: h=%d err=%v", hKeep3, err)
		}
		if st, _ := s.EffectStatus(hKeep); st.Stacks != 2 || st.Remaining != 3 {
			t.Fatalf("keep at cap status = %+v, want stacks=2 remaining=3", st)
		}
		if len(events) != 1 || events[0].Kind != stats.EventEffectRefreshed || events[0].Stacks != 2 {
			t.Fatalf("keep at cap events = %+v", events)
		}
	})

	t.Run("separate mode refreshes instance with least remaining steps", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		var events []stats.EffectEvent
		s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

		sep := stats.Effect{
			Name:  "bleed",
			Kind:  stats.EffectTimed,
			Steps: 5,
			Stacking: &stats.Stacking{
				Limit:     2,
				By:        stats.StackByTarget,
				OnReapply: stats.ReapplySeparate,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: -1}},
		}
		h1, _ := s.Apply("a", sep)
		s.Step()
		s.Step()                   // h1 rem=3
		h2, _ := s.Apply("b", sep) // h2 rem=5
		s.Step()                   // h1 rem=2, h2 rem=4

		events = nil
		h3, err := s.Apply("c", sep)
		if err != nil || h3 != h1 {
			t.Fatalf("separate at cap: h=%d err=%v, want h1=%d", h3, err, h1)
		}
		st1, _ := s.EffectStatus(h1)
		st2, _ := s.EffectStatus(h2)
		if st1.Remaining != 5 || st2.Remaining != 4 || len(s.ActiveEffects()) != 2 {
			t.Fatalf("after separate refresh: st1=%+v st2=%+v count=%d", st1, st2, len(s.ActiveEffects()))
		}
		if len(events) != 1 || events[0].Kind != stats.EventEffectRefreshed || events[0].Handle != h1 || events[0].Source != "c" || events[0].Stacks != 1 {
			t.Fatalf("separate refresh events = %+v", events)
		}
		// Now h2 has less remaining (4 < 5): next reapply refreshes h2.
		if h4, _ := s.Apply("d", sep); h4 != h2 {
			t.Fatalf("second separate refresh: h=%d, want h2=%d", h4, h2)
		}
		if st2, _ = s.EffectStatus(h2); st2.Remaining != 5 {
			t.Fatalf("h2 remaining = %d, want 5", st2.Remaining)
		}
		// Tie-breaker: both have remaining=5; earliest applied (h1) wins.
		s.Step() // both remaining=4
		if h5, _ := s.Apply("e", sep); h5 != h1 {
			t.Fatalf("tie-break separate refresh: h=%d, want h1=%d", h5, h1)
		}
		if st1, _ = s.EffectStatus(h1); st1.Remaining != 5 {
			t.Fatalf("h1 remaining after tie-break = %d, want 5", st1.Remaining)
		}

		// by: source scopes separate at-limit refresh to the matching source.
		sSrc := newSheet(t, stats.Def{Name: "attack", Base: 10})
		sepSrc := sep
		sepSrc.Stacking = &stats.Stacking{
			Limit:     1,
			By:        stats.StackBySource,
			OnReapply: stats.ReapplySeparate,
			AtLimit:   stats.AtLimitReapply,
		}
		hA, _ := sSrc.Apply("a", sepSrc)
		sSrc.Step()
		hB, _ := sSrc.Apply("b", sepSrc)
		if hA == hB || hB == 0 {
			t.Fatalf("by:source separate handles: hA=%d hB=%d", hA, hB)
		}
		if hA2, _ := sSrc.Apply("a", sepSrc); hA2 != hA {
			t.Fatalf("by:source refresh: h=%d, want hA=%d", hA2, hA)
		}
		if stA, _ := sSrc.EffectStatus(hA); stA.Remaining != 5 {
			t.Fatalf("hA remaining = %d, want 5", stA.Remaining)
		}
	})

	t.Run("default atLimit refuses and chance rolls at cap under reapply", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "attack", Base: 10})
		s.Random = random.New(7)

		var events []stats.EffectEvent
		s.OnEffect = func(ev stats.EffectEvent) { events = append(events, ev) }

		// Default (omitted AtLimit) refuses without refreshing duration.
		defEff := stats.Effect{
			Name:      "def-cap",
			Kind:      stats.EffectTimed,
			Steps:     6,
			Stacking:  &stats.Stacking{Limit: 1, OnReapply: stats.ReapplyRefresh},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 2}},
		}
		hDef, _ := s.Apply("a", defEff)
		s.Step() // rem=5
		if h2, _ := s.Apply("a", defEff); h2 != 0 {
			t.Fatalf("default atLimit applied: h=%d, want 0", h2)
		}
		if st, _ := s.EffectStatus(hDef); st.Remaining != 5 {
			t.Fatalf("default atLimit mutated remaining to %d, want 5", st.Remaining)
		}

		// With atLimit: reapply and chance < 1, chance still rolls at the cap.
		proc := stats.Effect{
			Name:   "proc-buff",
			Kind:   stats.EffectTimed,
			Steps:  10,
			Chance: stats.Float(0.5),
			Stacking: &stats.Stacking{
				Limit:     1,
				OnReapply: stats.ReapplyRefresh,
				AtLimit:   stats.AtLimitReapply,
			},
			Modifiers: []stats.Modifier{{Stat: "attack", Op: stats.OpAdd, Value: 1}},
		}
		var hProc stats.EffectHandle
		for range 20 {
			if h, _ := s.Apply("a", proc); h != 0 {
				hProc = h
				break
			}
		}
		if hProc == 0 {
			t.Fatal("proc-buff never applied")
		}
		s.Step()
		s.Step() // rem=8
		sawRefused, sawRefreshed := false, false
		for range 30 {
			events = nil
			h, err := s.Apply("a", proc)
			if err != nil {
				t.Fatal(err)
			}
			st, _ := s.EffectStatus(hProc)
			if h == 0 {
				sawRefused = true
				if len(events) != 1 || events[0].Kind != stats.EventEffectRefused || events[0].Reason != stats.RefuseChance {
					t.Fatalf("failed chance at cap events = %+v", events)
				}
				if !sawRefreshed && st.Remaining != 8 {
					t.Fatalf("failed chance refreshed remaining to %d, want 8", st.Remaining)
				}
			} else {
				sawRefreshed = true
				if h != hProc || st.Remaining != 10 || st.Stacks != 1 {
					t.Fatalf("succeeded chance at cap: h=%d status=%+v", h, st)
				}
				if len(events) != 1 || events[0].Kind != stats.EventEffectRefreshed {
					t.Fatalf("succeeded chance at cap events = %+v", events)
				}
				break
			}
		}
		if !sawRefused || !sawRefreshed {
			t.Fatalf("expected both chance refusal and refresh at cap (refused=%v refreshed=%v)", sawRefused, sawRefreshed)
		}
	})

	t.Run("suppressed and infinite effects at limit", func(t *testing.T) {
		s := newSheet(t, stats.Def{Name: "hp", Base: 100})
		s.AddTag("env.wet")
		eff := stats.Effect{
			Name:    "chill",
			Kind:    stats.EffectTimed,
			Steps:   10,
			Period:  4,
			Ongoing: &tags.QueryDoc{All: []tags.QueryTerm{tags.TagTerm("env.wet")}},
			Stacking: &stats.Stacking{
				Limit:     1,
				OnReapply: stats.ReapplyRefresh,
				AtLimit:   stats.AtLimitReapply,
				Period:    stats.PeriodReset,
			},
			Modifiers: []stats.Modifier{{Stat: "hp", Op: stats.OpAdd, Value: -1}},
		}
		h, _ := s.Apply("a", eff)
		s.RemoveTag("env.wet")
		s.Step() // suppressed, remaining=9, periodLeft=0
		if h2, _ := s.Apply("a", eff); h2 != h {
			t.Fatalf("suppressed refresh: h=%d, want %d", h2, h)
		}
		if st, _ := s.EffectStatus(h); !st.Suppressed || st.Remaining != 10 || st.PeriodLeft != 0 {
			t.Fatalf("suppressed refresh status = %+v, want suppressed=true remaining=10 periodLeft=0", st)
		}

		// Infinite periodic effect with period: reset.
		inf := stats.Effect{
			Name:   "aura-dot",
			Kind:   stats.EffectInfinite,
			Period: 4,
			Stacking: &stats.Stacking{
				Limit:   1,
				AtLimit: stats.AtLimitReapply,
				Period:  stats.PeriodReset,
			},
			Modifiers: []stats.Modifier{{Stat: "hp", Op: stats.OpAdd, Value: -1}},
		}
		hInf, _ := s.Apply("a", inf)
		s.Step()
		s.Step() // periodLeft=2
		if hInf2, _ := s.Apply("a", inf); hInf2 != hInf {
			t.Fatalf("infinite refresh: h=%d, want %d", hInf2, hInf)
		}
		if st, _ := s.EffectStatus(hInf); st.Stacks != 1 || st.PeriodLeft != 4 || st.Remaining != 0 {
			t.Fatalf("infinite refresh status = %+v, want stacks=1 periodLeft=4 remaining=0", st)
		}
	})

	t.Run("YAML round-trip, validation, and snapshot restore", func(t *testing.T) {
		src := `# yaml-language-server: $schema=https://nsgo.games/schemas/stats.v2.json
version: 2
stats:
  - name: armor
    base: 100
effects:
  - name: sunder
    kind: timed
    steps: 100
    stacking:
      limit: 3
      onReapply: refresh
      atLimit: reapply
    modifiers:
      - stat: armor
        op: add
        value: -5
  - name: capped
    kind: timed
    steps: 50
    stacking:
      limit: 2
      atLimit: refuse
    modifiers:
      - stat: armor
        op: add
        value: -2
`
		f, err := stats.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		encoded, err := stats.Encode(f)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if string(encoded) != src {
			t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, src)
		}

		// Invalid stacking.atLimit fails Parse, Apply, and Restore.
		badYAML := `version: 2
stats:
  - name: armor
    base: 100
effects:
  - name: bad
    kind: timed
    steps: 10
    stacking:
      limit: 2
      atLimit: overwrite
    modifiers:
      - stat: armor
        op: add
        value: -1
`
		if _, err := stats.Parse([]byte(badYAML)); err == nil {
			t.Fatal("Parse accepted invalid stacking.atLimit")
		}

		s, _ := f.NewSheet()
		sunder, _ := f.Effect("sunder")
		badEff := sunder
		badEff.Stacking = &stats.Stacking{Limit: 2, AtLimit: "overwrite"}
		if _, err := s.Apply("a", badEff); err == nil {
			t.Fatal("Apply accepted invalid stacking.atLimit")
		}

		// Snapshot + JSON/YAML round-trip + Restore preserves AtLimit.
		h, _ := s.Apply("a", sunder)
		_, _ = s.Apply("a", sunder)
		_, _ = s.Apply("a", sunder)
		for range 20 {
			s.Step()
		}
		snap := s.Snapshot()
		jsonBytes, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		var fromJSON stats.Snapshot
		if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
			t.Fatal(err)
		}
		yamlBytes, err := yaml.Marshal(fromJSON)
		if err != nil {
			t.Fatal(err)
		}
		var fromYAML stats.Snapshot
		if err := yaml.Unmarshal(yamlBytes, &fromYAML); err != nil {
			t.Fatal(err)
		}
		s2, _ := f.NewSheet()
		if err := s2.Restore(fromYAML); err != nil {
			t.Fatalf("Restore: %v", err)
		}
		if h2, err := s2.Apply("a", sunder); err != nil || h2 != h {
			t.Fatalf("post-restore cap reapply: h=%d err=%v, want %d", h2, err, h)
		}
		if st, _ := s2.EffectStatus(h); st.Stacks != 3 || st.Remaining != 100 {
			t.Fatalf("post-restore status = %+v, want stacks=3 remaining=100", st)
		}

		// Restore rejects invalid stacking.atLimit.
		badSnap := fromYAML
		badSnap.Effects[0].Effect.Stacking.AtLimit = "overwrite"
		if err := s2.Restore(badSnap); !errors.Is(err, stats.ErrInvalidSnapshot) {
			t.Fatalf("Restore bad atLimit err = %v, want ErrInvalidSnapshot", err)
		}
	})
}
