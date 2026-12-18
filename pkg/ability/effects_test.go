package ability_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func TestAbilityV2AppliesEffectsToSelfAndTargetAndStacksBySource(t *testing.T) {
	statsFile, err := stats.Parse([]byte(`version: 2
stats:
  - name: health
    base: 100
    min: 0
    max: 100
  - name: speed
    base: 10
effects:
  - name: burn
    kind: timed
    steps: 6
    period: 2
    grantTags:
      - status.debuff.burn
    stacking:
      limit: 2
      by: source
      onReapply: refresh
    modifiers:
      - stat: health
        op: add
        value: -5
  - name: haste
    kind: timed
    steps: 4
    grantTags:
      - status.buff.haste
    modifiers:
      - stat: speed
        op: mul
        value: 1.5
`))
	if err != nil {
		t.Fatalf("stats.Parse: %v", err)
	}

	set, err := ability.Parse([]byte(`version: 2
abilities:
  - id: flame-bolt
    castTime: 200ms
    tags: [ability.spell, ability.fire]
    effects:
      - effect: burn
        to: target
      - effect: haste
        to: self
  - id: quick-burn
    tags: [ability.fire]
    effects:
      - effect: burn
        to: target
`))
	if err != nil {
		t.Fatalf("ability.Parse: %v", err)
	}

	mageASheet, _ := statsFile.NewSheet()
	mageBSheet, _ := statsFile.NewSheet()
	bossSheet, _ := statsFile.NewSheet()

	casterA, err := ability.NewCaster(set, 10) // 10 Hz -> 200ms = 2 steps
	if err != nil {
		t.Fatal(err)
	}
	casterA.Sheet = mageASheet
	casterA.Effects = statsFile
	casterA.Source = "mage-a"

	casterB, err := ability.NewCaster(set, 10)
	if err != nil {
		t.Fatal(err)
	}
	casterB.Sheet = mageBSheet
	casterB.Effects = statsFile
	casterB.Source = "mage-b"

	// Delayed cast with TryActivateOn remembers target until cast completes on step 2.
	if r := casterA.TryActivateOn("flame-bolt", bossSheet); r != ability.ReasonOK {
		t.Fatalf("TryActivateOn = %v, want ReasonOK", r)
	}
	if bossSheet.HasTag("status.debuff.burn") || mageASheet.HasTag("status.buff.haste") {
		t.Fatal("effects should not apply before cast completes")
	}
	casterA.Update(nil) // step 1: still casting
	if bossSheet.HasTag("status.debuff.burn") {
		t.Fatal("effects applied too early on step 1")
	}
	casterA.Update(nil) // step 2: cast completes -> burn on boss, haste on mageA!
	if !bossSheet.HasTag("status.debuff.burn") {
		t.Fatal("boss missing burn after flame-bolt completed")
	}
	if !mageASheet.HasTag("status.buff.haste") || mageASheet.Value("speed") != 15 {
		t.Fatalf("mageA haste missing or speed=%v, want 15", mageASheet.Value("speed"))
	}

	// Mage A applies quick-burn (instant cast) -> stacks mage-a's burn to 2 stacks.
	if r := casterA.TryActivateOn("quick-burn", bossSheet); r != ability.ReasonOK {
		t.Fatalf("mageA quick-burn = %v", r)
	}
	// Mage B applies quick-burn -> separate source stack on boss (by: source)!
	if r := casterB.TryActivateOn("quick-burn", bossSheet); r != ability.ReasonOK {
		t.Fatalf("mageB quick-burn = %v", r)
	}
	active := bossSheet.ActiveEffects()
	if len(active) != 2 || active[0].Source != "mage-a" || active[0].Stacks != 2 || active[1].Source != "mage-b" || active[1].Stacks != 1 {
		t.Fatalf("boss active effects = %+v, want mage-a(2) and mage-b(1)", active)
	}
	// Step boss twice -> tick fires for mage-a (-10) and mage-b (-5) = -15 HP -> 85 HP.
	bossSheet.Step()
	bossSheet.Step()
	if bossSheet.Value("health") != 85 {
		t.Fatalf("boss health = %v, want 85", bossSheet.Value("health"))
	}
}

func TestAbilityV2BlockedByRequiresAndCancels(t *testing.T) {
	statsFile, err := stats.Parse([]byte(`version: 2
stats:
  - name: health
    base: 100
effects:
  - name: stun
    kind: timed
    steps: 5
    grantTags:
      - status.debuff.stun
`))
	if err != nil {
		t.Fatal(err)
	}

	set, err := ability.Parse([]byte(`version: 2
abilities:
  - id: fireball
    castTime: 500ms
    tags: [ability.spell, ability.fire]
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff
  - id: drain
    channelTime: 1s
    tags: [ability.channel]
  - id: ultimate
    channelTime: 1s
    tags: [ability.channel, ability.uninterruptible]
  - id: dash
    tags: [ability.movement]
    blockedBy:
      any:
        - status.debuff.stun
        - ability.uninterruptible
    cancels:
      any:
        - ability.spell
        - ability.channel
`))
	if err != nil {
		t.Fatalf("ability.Parse: %v", err)
	}

	heroSheet, _ := statsFile.NewSheet()
	c, err := ability.NewCaster(set, 10) // 10 Hz -> 500ms = 5 steps
	if err != nil {
		t.Fatal(err)
	}
	c.Sheet = heroSheet
	c.Effects = statsFile
	var events []ability.Event
	c.OnEvent = func(e ability.Event) { events = append(events, e) }

	// 1. Missing requires tag -> ReasonCondition.
	if r := c.CanActivate("fireball"); r != ability.ReasonCondition {
		t.Fatalf("CanActivate without grounded = %v, want ReasonCondition", r)
	}
	heroSheet.AddTag("status.grounded")
	if r := c.CanActivate("fireball"); r != ability.ReasonOK {
		t.Fatalf("CanActivate with grounded = %v, want ReasonOK", r)
	}

	// 2. Apply stun effect (grants status.debuff.stun) -> parent blockedBy status.debuff returns ReasonBlocked!
	stunEff, _ := statsFile.Effect("stun")
	if _, err := heroSheet.Apply("enemy", stunEff); err != nil {
		t.Fatal(err)
	}
	if r := c.TryActivate("fireball"); r != ability.ReasonBlocked {
		t.Fatalf("TryActivate while stunned = %v, want ReasonBlocked", r)
	}

	// Expire stun (5 steps) -> fireball can start casting.
	for range 5 {
		heroSheet.Step()
	}
	if r := c.TryActivate("fireball"); r != ability.ReasonOK {
		t.Fatalf("TryActivate after stun expired = %v, want ReasonOK", r)
	}
	// Apply stun mid-cast -> next Caster.Update interrupts fireball with ReasonBlocked!
	if _, err := heroSheet.Apply("enemy", stunEff); err != nil {
		t.Fatal(err)
	}
	events = nil
	c.Update(nil)
	if len(events) != 1 || events[0].Kind != ability.EventInterrupted || events[0].Reason != ability.ReasonBlocked {
		t.Fatalf("mid-cast stun events = %+v, want EventInterrupted(ReasonBlocked)", events)
	}
	for range 5 {
		heroSheet.Step()
	}

	// 3. Cancels: dash cancels active drain channel (ability.channel matches cancels).
	if r := c.TryActivate("drain"); r != ability.ReasonOK {
		t.Fatalf("TryActivate drain = %v", r)
	}
	if id, phase, _, ok := c.Active(); !ok || id != "drain" || phase != ability.PhaseChanneling {
		t.Fatalf("expected drain channeling, got id=%q phase=%v ok=%v", id, phase, ok)
	}
	events = nil
	if r := c.TryActivate("dash"); r != ability.ReasonOK {
		t.Fatalf("dash canceling drain = %v, want ReasonOK", r)
	}
	var kinds []ability.EventKind
	for _, ev := range events {
		kinds = append(kinds, ev.Kind)
	}
	if want := []ability.EventKind{ability.EventCanceled, ability.EventStarted, ability.EventActivated}; !slices.Equal(kinds, want) {
		t.Fatalf("cancel+dash events = %v, want %v", kinds, want)
	}

	// 4. Active ability tag blocks cancel: ultimate has ability.uninterruptible which matches dash.blockedBy!
	if r := c.TryActivate("ultimate"); r != ability.ReasonOK {
		t.Fatalf("TryActivate ultimate = %v", r)
	}
	if r := c.TryActivate("dash"); r != ability.ReasonBlocked {
		t.Fatalf("dash against uninterruptible ultimate = %v, want ReasonBlocked", r)
	}
	if id, _, _, ok := c.Active(); !ok || id != "ultimate" {
		t.Fatalf("ultimate should still be active, got id=%q ok=%v", id, ok)
	}
}

func TestAbilityV2WithStandaloneTagsContainerAndZeroAllocUpdate(t *testing.T) {
	reg, err := tags.NewRegistry(
		tags.Definition{Name: "status.grounded"},
		tags.Definition{Name: "status.debuff.stun"},
	)
	if err != nil {
		t.Fatal(err)
	}
	grounded, _ := reg.Lookup("status.grounded")
	cont := tags.NewContainer(reg)
	cont.Add(grounded)

	set, err := ability.Parse([]byte(`version: 2
abilities:
  - id: jump
    castTime: 100ms
    requires:
      all:
        - status.grounded
    blockedBy:
      any:
        - status.debuff.stun
`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ability.NewCaster(set, 60)
	if err != nil {
		t.Fatal(err)
	}
	c.Tags = cont
	if r := c.TryActivate("jump"); r != ability.ReasonOK {
		t.Fatalf("TryActivate with Tags container = %v, want ReasonOK", r)
	}
	allocs := testing.AllocsPerRun(100, func() {
		c.Update(nil)
	})
	if allocs != 0 {
		t.Fatalf("Caster.Update with v2 tag queries allocated %v times, want 0", allocs)
	}
}

func TestAbilityVersionGatingValidation(t *testing.T) {
	// Version 1 refuses v2 fields.
	for name, src := range map[string]string{
		"v1 with tags":      "version: 1\nabilities:\n  - id: a\n    tags: [ability.fire]\n",
		"v1 with requires":  "version: 1\nabilities:\n  - id: a\n    requires:\n      all: [status.ok]\n",
		"v1 with blockedBy": "version: 1\nabilities:\n  - id: a\n    blockedBy:\n      any: [status.stun]\n",
		"v1 with cancels":   "version: 1\nabilities:\n  - id: a\n    cancels:\n      any: [ability.spell]\n",
		"v1 with effects":   "version: 1\nabilities:\n  - id: a\n    effects:\n      - effect: burn\n        to: target\n",
		// Version 2 refuses v1 conditions and invalid v2 fields.
		"v2 with conditions":     "version: 2\nabilities:\n  - id: a\n    conditions: [grounded]\n",
		"v2 with empty requires": "version: 2\nabilities:\n  - id: a\n    requires: {}\n",
		"v2 with bad effect to":  "version: 2\nabilities:\n  - id: a\n    effects:\n      - effect: burn\n        to: area\n",
		"v2 with empty effect":   "version: 2\nabilities:\n  - id: a\n    effects:\n      - effect: \"\"\n        to: self\n",
		"v2 with duplicate tags": "version: 2\nabilities:\n  - id: a\n    tags: [ability.fire, ability.fire]\n",
		"v2 with bad tag syntax": "version: 2\nabilities:\n  - id: a\n    tags: [123bad]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ability.Parse([]byte(src)); err == nil {
				t.Fatalf("Parse accepted invalid case %q", name)
			}
		})
	}
}
