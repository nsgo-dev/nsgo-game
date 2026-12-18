package cues_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
)

const burningSet = "version: 1\ncues:\n  - tag: cue.hit.fire\n    once: true\n    particles:\n      file: fx/hit.yaml\n  - tag: cue.status.burning\n    whileActive: true\n    particles:\n      file: fx/burning.yaml\n      attach: chest\n    sound:\n      file: sfx/burning.yaml\n      loop: true\n  - tag: cue.status.frozen\n    whileActive: true\n    animation: frozen\n"

type recorder struct{ log []string }

func (r *recorder) hooks() cues.Hooks {
	return cues.Hooks{
		Particles: func(p cues.Particles, e cues.Event) { r.log = append(r.log, "particles "+p.File+" "+e.Target) },
		Sound:     func(s cues.Sound, e cues.Event) { r.log = append(r.log, "sound "+s.File+" "+e.Target) },
		Animation: func(a string, e cues.Event) { r.log = append(r.log, "animation "+a+" "+e.Target) },
		Stop:      func(c cues.Cue, e cues.Event) { r.log = append(r.log, "stop "+c.Tag+" "+e.Target) },
	}
}

func newPlayer(t *testing.T, doc string) (*cues.Player, *recorder) {
	t.Helper()
	set, err := cues.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	r := &recorder{}
	p, err := cues.NewPlayer(set, r.hooks())
	if err != nil {
		t.Fatal(err)
	}
	return p, r
}

func expectLog(t *testing.T, r *recorder, want ...string) {
	t.Helper()
	if !slices.Equal(r.log, want) {
		t.Fatalf("log = %q, want %q", r.log, want)
	}
	r.log = nil
}

func TestBurningStartsAndStopsOnceAcrossRollback(t *testing.T) {
	p, r := newPlayer(t, burningSet)
	burning := cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 5}
	p.Dispatch(burning)
	expectLog(t, r, "particles fx/burning.yaml hero", "sound sfx/burning.yaml hero")

	// A rollback to step 3 re-simulates steps 3 to 7: the replayed start is ignored and the present state still holds burning.
	p.Dispatch(burning)
	p.Reconcile([]cues.Active{{Tag: "cue.status.burning", Target: "hero"}}, 7)
	expectLog(t, r)

	p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventRemoved, Step: 9})
	p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventRemoved, Step: 9})
	expectLog(t, r, "stop cue.status.burning hero")
}

func TestOnceSuppressesReplay(t *testing.T) {
	p, r := newPlayer(t, burningSet)
	hit := cues.Event{Tag: "cue.hit.fire", Target: "hero", Instance: "cast-1", Kind: cues.EventExecuted, Step: 8}
	p.Dispatch(hit)
	p.Dispatch(hit)
	expectLog(t, r, "particles fx/hit.yaml hero")

	second := hit
	second.Instance = "cast-2"
	p.Dispatch(second)
	expectLog(t, r, "particles fx/hit.yaml hero")

	// Added and Removed do not drive a once-only cue, and Executed does not start a while-active one.
	p.Dispatch(cues.Event{Tag: "cue.hit.fire", Target: "hero", Kind: cues.EventAdded, Step: 9})
	p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventExecuted, Step: 9})
	p.Dispatch(cues.Event{Tag: "cue.unknown", Target: "hero", Kind: cues.EventExecuted, Step: 9})
	expectLog(t, r)
}

func TestForgetDropsOldOneShots(t *testing.T) {
	p, r := newPlayer(t, burningSet)
	old := cues.Event{Tag: "cue.hit.fire", Target: "hero", Kind: cues.EventExecuted, Step: 2}
	recent := cues.Event{Tag: "cue.hit.fire", Target: "hero", Kind: cues.EventExecuted, Step: 6}
	p.Dispatch(old)
	p.Dispatch(recent)
	r.log = nil
	p.Forget(5)
	p.Dispatch(recent)
	expectLog(t, r)
	p.Dispatch(old)
	expectLog(t, r, "particles fx/hit.yaml hero")
}

func TestReconcileStopsInSortedOrderAndStartsInInputOrder(t *testing.T) {
	p, r := newPlayer(t, burningSet)
	for _, target := range []string{"zed", "amy"} {
		p.Dispatch(cues.Event{Tag: "cue.status.frozen", Target: target, Kind: cues.EventAdded, Step: 1})
		p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: target, Kind: cues.EventAdded, Step: 1})
	}
	r.log = nil
	p.Reconcile([]cues.Active{{Tag: "cue.status.frozen", Target: "zed"}, {Tag: "cue.status.frozen", Target: "bob"}, {Tag: "cue.status.burning", Target: "bob"}}, 4)
	expectLog(t, r,
		"stop cue.status.burning amy", "stop cue.status.burning zed", "stop cue.status.frozen amy",
		"animation frozen bob", "particles fx/burning.yaml bob", "sound sfx/burning.yaml bob")

	p.Reset(5)
	expectLog(t, r, "stop cue.status.burning bob", "stop cue.status.frozen bob", "stop cue.status.frozen zed")
}

func TestOnceAndWhileActiveCueRestartsAfterRemoval(t *testing.T) {
	p, r := newPlayer(t, "version: 1\ncues:\n  - tag: cue.status.shock\n    once: true\n    whileActive: true\n    animation: shock\n")
	added := cues.Event{Tag: "cue.status.shock", Target: "hero", Kind: cues.EventAdded, Step: 5}
	p.Dispatch(added)
	p.Dispatch(cues.Event{Tag: "cue.status.shock", Target: "hero", Kind: cues.EventExecuted, Step: 5})
	expectLog(t, r, "animation shock hero", "animation shock hero")

	// A rollback whose corrected present lacks the cue stops it, and re-simulation adding it again at the same step restarts it.
	p.Reconcile(nil, 3)
	p.Dispatch(added)
	expectLog(t, r, "stop cue.status.shock hero", "animation shock hero")
}
