package skeletal_test

import (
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

func TestAnimationEventsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ events, want string }{
		"no name":      {"[{time: 0.1}]", "has no name"},
		"past the end": {"[{time: 0.5, name: late}]", "outside"},
		"out of order": {"[{time: 0.2, name: a}, {time: 0.1, name: b}]", "precedes"},
		"unknown key":  {"[{time: 0.1, name: a, at: 2}]", `unknown field "at"`},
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
}
