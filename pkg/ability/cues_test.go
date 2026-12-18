package ability_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
)

func TestAbilityCuesParseRoundTripAndValidation(t *testing.T) {
	src := `version: 2
abilities:
  - id: fire-bolt
    castTime: 200ms
    cues: [cue.cast.fire, cue.hit.fire]
  - id: beam
    channelTime: 400ms
    tickInterval: 200ms
    cues: [cue.channel.beam]
`
	set, err := ability.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := ability.Encode(set)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(src)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, src)
	}

	for name, bad := range map[string]string{
		"v1 with cues":       "version: 1\nabilities:\n  - id: a\n    cues: [cue.hit.fire]\n",
		"v2 invalid cue tag": "version: 2\nabilities:\n  - id: a\n    cues: [123bad]\n",
		"v2 duplicate cue":   "version: 2\nabilities:\n  - id: a\n    cues: [cue.hit.fire, cue.hit.fire]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ability.Parse([]byte(bad)); err == nil {
				t.Fatalf("Parse accepted invalid case %q", name)
			}
		})
	}
}

func TestCasterCueEventsAndActiveCuesLifecycle(t *testing.T) {
	set, err := ability.Parse([]byte(`version: 2
abilities:
  - id: cleave
    cues: [cue.hit.fire]
  - id: fireball
    castTime: 200ms
    cues: [cue.cast.fire]
  - id: beam
    channelTime: 400ms
    tickInterval: 200ms
    cues: [cue.channel.beam]
`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ability.NewCaster(set, 10) // 10 Hz -> 100ms/step
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Cues("cleave"); !slices.Equal(got, []string{"cue.hit.fire"}) {
		t.Fatalf("Cues(cleave) = %v", got)
	}
	if got := c.Cues("missing"); got != nil {
		t.Fatalf("Cues(missing) = %v, want nil", got)
	}

	var emitted []cues.Event
	c.OnEvent = func(ev ability.Event) {
		emitted = append(emitted, c.CueEvents(ev, "hero")...)
	}

	// 1. Instant ability emits EventExecuted only.
	if r := c.TryActivate("cleave"); r != ability.ReasonOK {
		t.Fatalf("TryActivate cleave = %v", r)
	}
	if len(emitted) != 1 || emitted[0].Kind != cues.EventExecuted || emitted[0].Tag != "cue.hit.fire" || emitted[0].Target != "hero" {
		t.Fatalf("instant cleave cue events = %+v", emitted)
	}
	if active := c.ActiveCues("hero"); len(active) != 0 {
		t.Fatalf("ActiveCues after instant cleave = %+v, want empty", active)
	}

	// 2. Cast-time ability emits EventAdded on start, reports ActiveCues mid-cast, then EventExecuted + EventRemoved on complete.
	emitted = nil
	if r := c.TryActivate("fireball"); r != ability.ReasonOK {
		t.Fatalf("TryActivate fireball = %v", r)
	}
	if len(emitted) != 1 || emitted[0].Kind != cues.EventAdded || emitted[0].Tag != "cue.cast.fire" {
		t.Fatalf("fireball start cues = %+v", emitted)
	}
	if active := c.ActiveCues("hero"); !slices.Equal(active, []cues.Active{{Tag: "cue.cast.fire", Target: "hero"}}) {
		t.Fatalf("ActiveCues mid-cast = %+v", active)
	}
	emitted = nil
	c.Update(nil) // step 1
	c.Update(nil) // step 2 -> cast completes
	if len(emitted) != 2 || emitted[0].Kind != cues.EventExecuted || emitted[1].Kind != cues.EventRemoved {
		t.Fatalf("fireball complete cues = %+v, want [Executed, Removed]", emitted)
	}
	if active := c.ActiveCues("hero"); len(active) != 0 {
		t.Fatalf("ActiveCues after fireball = %+v, want empty", active)
	}

	// 3. Channeling ability emits Executed + Added on start, Executed per tick, Removed on end.
	emitted = nil
	if r := c.TryActivate("beam"); r != ability.ReasonOK {
		t.Fatalf("TryActivate beam = %v", r)
	}
	if len(emitted) != 2 || emitted[0].Kind != cues.EventExecuted || emitted[1].Kind != cues.EventAdded {
		t.Fatalf("beam start cues = %+v, want [Executed, Added]", emitted)
	}
	if active := c.ActiveCues("hero"); !slices.Equal(active, []cues.Active{{Tag: "cue.channel.beam", Target: "hero"}}) {
		t.Fatalf("ActiveCues while channeling = %+v", active)
	}
	emitted = nil
	for range 4 {
		c.Update(nil)
	}
	// 2 ticks (step+2, step+4) + channel ended at step+4 -> [Executed(tick1), Executed(tick2), Removed].
	if len(emitted) != 3 || emitted[0].Kind != cues.EventExecuted || emitted[1].Kind != cues.EventExecuted || emitted[2].Kind != cues.EventRemoved {
		t.Fatalf("beam channel cues = %+v, want [Executed, Executed, Removed]", emitted)
	}
	if emitted[0].Instance == emitted[1].Instance {
		t.Fatalf("channel tick instances collided: %q", emitted[0].Instance)
	}

	// Verify ability.Event remains comparable.
	var evA, evB ability.Event
	if evA != evB {
		t.Fatal("zero ability.Event values should compare equal")
	}
}
