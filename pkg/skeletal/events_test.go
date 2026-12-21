package skeletal_test

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
)

const eventRig = skeletal.SchemaComment + `
version: 1
bones:
  - {name: root}
animations:
  jump:
    duration: 0.2
    events:
      - {time: 0.2, name: land}
  run:
    duration: 0.4
    loop: true
    events:
      - {time: 0, name: start}
      - {time: 0.1, name: step}
      - {time: 0.3, name: step}
`

func loadEventRig(t *testing.T) *skeletal.SkeletonData {
	t.Helper()
	data, err := skeletal.Load([]byte(eventRig))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAnimationEventsRoundTrip(t *testing.T) {
	data := loadEventRig(t)
	want := []skeletal.AnimationEvent{{Time: 0, Name: "start"}, {Time: 100 * time.Millisecond, Name: "step"}, {Time: 300 * time.Millisecond, Name: "step"}}
	if got := data.Animations["run"].Events; !reflect.DeepEqual(got, want) {
		t.Fatalf("run events = %v, want %v", got, want)
	}
	out, err := skeletal.Encode(data)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != eventRig {
		t.Fatalf("Encode:\n%s\nwant:\n%s", out, eventRig)
	}
}

func TestAnimationEventsFireOncePerLoopInOrder(t *testing.T) {
	sk := skeletal.NewSkeleton(loadEventRig(t), nil)
	var got []string
	sk.OnEvent = func(anim, name string) { got = append(got, anim+":"+name) }
	if err := sk.Play("run", true); err != nil {
		t.Fatal(err)
	}
	// Sixteen 50 ms steps cover two whole passes of the 400 ms loop.
	for range 16 {
		sk.Update(50 * time.Millisecond)
	}
	want := []string{"run:start", "run:step", "run:step", "run:start", "run:step", "run:step"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}

	// One step longer than a pass that wraps past the end still fires every crossed event once per pass.
	got = nil
	sk.Update(550 * time.Millisecond) // [0, 550ms): a full pass, then start and step at 400 and 500 ms
	want = []string{"run:start", "run:step", "run:step", "run:start", "run:step"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events in a wrapping step = %v, want %v", got, want)
	}
}

func TestAnimationEventsAtTheEndOfAOneShot(t *testing.T) {
	sk := skeletal.NewSkeleton(loadEventRig(t), nil)
	var got []string
	sk.OnEvent = func(_, name string) { got = append(got, name) }
	if err := sk.Play("jump", false); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		sk.Update(50 * time.Millisecond)
	}
	if !reflect.DeepEqual(got, []string{"land"}) {
		t.Fatalf("events = %v, want one land", got)
	}
}

const payloadRig = skeletal.SchemaComment + `
version: 1
bones:
  - {name: root}
animations:
  idle:
    duration: 0.4
  walk:
    duration: 0.4
    loop: true
    events:
      - {time: 0.1, name: footstep, int: 1, float: 0.5, string: left}
      - {time: 0.3, name: footstep, int: -2, float: 0.25, string: right}
      - {time: 0.35, name: hit, int: 7}
      - {time: 0.375, name: cue, string: '#7: "go"'}
`

func TestAnimationEventPayloadsRoundTrip(t *testing.T) {
	data, err := skeletal.Load([]byte(payloadRig))
	if err != nil {
		t.Fatal(err)
	}
	want := []skeletal.AnimationEvent{
		{Time: 100 * time.Millisecond, Name: "footstep", Int: 1, Float: 0.5, String: "left"},
		{Time: 300 * time.Millisecond, Name: "footstep", Int: -2, Float: 0.25, String: "right"},
		{Time: 350 * time.Millisecond, Name: "hit", Int: 7},
		{Time: 375 * time.Millisecond, Name: "cue", String: `#7: "go"`},
	}
	if got := data.Animations["walk"].Events; !reflect.DeepEqual(got, want) {
		t.Fatalf("walk events = %+v, want %+v", got, want)
	}
	out, err := skeletal.Encode(data)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != payloadRig {
		t.Fatalf("Encode:\n%s\nwant:\n%s", out, payloadRig)
	}
}

func TestAnimationEventPayloadsReachOnEventData(t *testing.T) {
	data, err := skeletal.Load([]byte(payloadRig))
	if err != nil {
		t.Fatal(err)
	}
	sk := skeletal.NewSkeleton(data, nil)
	var order []string
	var got []skeletal.AnimationEvent
	sk.OnEvent = func(anim, name string) { order = append(order, "name:"+anim+":"+name) }
	sk.OnEventData = func(anim string, ev skeletal.AnimationEvent) {
		order = append(order, "data:"+anim+":"+ev.Name)
		got = append(got, ev)
	}
	if err := sk.Play("walk", true); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		sk.Update(50 * time.Millisecond)
	}
	if !reflect.DeepEqual(got, data.Animations["walk"].Events) {
		t.Fatalf("OnEventData events = %+v, want %+v", got, data.Animations["walk"].Events)
	}
	wantOrder := []string{
		"name:walk:footstep", "data:walk:footstep",
		"name:walk:footstep", "data:walk:footstep",
		"name:walk:hit", "data:walk:hit",
		"name:walk:cue", "data:walk:cue",
	}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("callback order = %v, want %v", order, wantOrder)
	}

	// OnEventData alone fires without OnEvent, and switching animations from it stops the rest of the step's events.
	sk = skeletal.NewSkeleton(data, nil)
	got = nil
	sk.OnEventData = func(_ string, ev skeletal.AnimationEvent) {
		got = append(got, ev)
		if ev.String == "left" {
			if err := sk.Play("idle", false); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := sk.Play("walk", true); err != nil {
		t.Fatal(err)
	}
	sk.Update(400 * time.Millisecond)
	if len(got) != 1 || got[0].String != "left" {
		t.Fatalf("OnEventData alone = %+v, want only the left footstep before the switch to idle", got)
	}

	// OnEvent clearing itself no longer stops the step while OnEventData is still set, and payloads reach OnEventData from a reversed second track.
	sk = skeletal.NewSkeleton(data, nil)
	got = nil
	sk.OnEvent = func(_, _ string) { sk.OnEvent = nil }
	sk.OnEventData = func(_ string, ev skeletal.AnimationEvent) { got = append(got, ev) }
	if err := sk.SetTrack(1, "walk", skeletal.TrackConfig{TimeScale: -1}); err != nil {
		t.Fatal(err)
	}
	sk.Update(400 * time.Millisecond)
	events := data.Animations["walk"].Events
	wantReverse := []skeletal.AnimationEvent{events[3], events[2], events[1], events[0]}
	if !reflect.DeepEqual(got, wantReverse) {
		t.Fatalf("reversed track 1 OnEventData = %+v, want %+v", got, wantReverse)
	}
}

func TestAnimationEventsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ events, want string }{
		"no name":          {"[{time: 0.1}]", "has no name"},
		"past the end":     {"[{time: 0.5, name: late}]", "outside"},
		"out of order":     {"[{time: 0.2, name: a}, {time: 0.1, name: b}]", "precedes"},
		"unknown key":      {"[{time: 0.1, name: a, at: 2}]", `unknown field "at"`},
		"non-finite float": {"[{time: 0.1, name: a, float: .nan}]", "not finite"},
		"infinite float":   {"[{time: 0.1, name: a, float: -.inf}]", "not finite"},
		"int overflow":     {"[{time: 0.1, name: a, int: 2147483648}]", "int32"},
		"fractional int":   {"[{time: 0.1, name: a, int: 1.5}]", "not a whole number"},
		"string int":       {"[{time: 0.1, name: a, int: \"1\"}]", "not a whole number"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := "version: 1\nbones:\n  - {name: root}\nanimations:\n  a:\n    duration: 0.4\n    events: " + tc.events + "\n"
			_, err := skeletal.Load([]byte(rig))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want one containing %q", err, tc.want)
			}
		})
	}

	sd := loadEventRig(t)
	sd.Animations["jump"].Events = []skeletal.AnimationEvent{{Time: time.Second, Name: "late"}}
	if _, err := skeletal.Encode(sd); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("Encode error = %v, want an event outside the duration refused", err)
	}
	sd.Animations["jump"].Events = []skeletal.AnimationEvent{{Time: 0, Name: "land", Float: float32(math.Inf(1))}}
	if _, err := skeletal.Encode(sd); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("Encode error = %v, want a non-finite float payload refused", err)
	}
}
