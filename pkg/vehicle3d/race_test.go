package vehicle3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

func newSyntheticRace(t *testing.T, laps int) (*vehicle3d.Race, []*physics3d.Body, *physics3d.World) {
	t.Helper()
	w := physics3d.NewWorld()
	var cps []*physics3d.Body
	for i := range 3 {
		cps = append(cps, vehicle3d.AddCheckpoint(w, box(1, 1, 1), physics3d.Vec3{X: float32(10 * i)}))
	}
	r, err := vehicle3d.NewRace(laps, cps...)
	if err != nil {
		t.Fatal(err)
	}
	return r, cps, w
}

func enter(r *vehicle3d.Race, body, cp *physics3d.Body) {
	a, b := body, cp
	if b.ID < a.ID {
		a, b = b, a
	}
	r.Observe(physics3d.ContactEvent{Kind: physics3d.ContactEnter, BodyA: a, BodyB: b, IsTrigger: true})
}

func TestNewRaceValidates(t *testing.T) {
	w := physics3d.NewWorld()
	trig := vehicle3d.AddCheckpoint(w, box(1, 1, 1), physics3d.Vec3{})
	other := vehicle3d.AddCheckpoint(w, box(1, 1, 1), physics3d.Vec3{X: 5})
	solid := w.AddBody(physics3d.NewStaticBody(box(1, 1, 1), physics3d.Vec3{}))
	if !trig.IsTrigger || !trig.Static {
		t.Fatalf("AddCheckpoint made %+v", trig)
	}
	for name, f := range map[string]func() error{
		"zero laps":   func() error { _, err := vehicle3d.NewRace(0, trig, other); return err },
		"one cp":      func() error { _, err := vehicle3d.NewRace(1, trig); return err },
		"nil cp":      func() error { _, err := vehicle3d.NewRace(1, trig, nil); return err },
		"non-trigger": func() error { _, err := vehicle3d.NewRace(1, trig, solid); return err },
		"duplicate":   func() error { _, err := vehicle3d.NewRace(1, trig, other, trig); return err },
	} {
		if f() == nil {
			t.Errorf("%s: NewRace accepted it", name)
		}
	}
}

func TestRaceCountsLapsInOrder(t *testing.T) {
	r, cps, w := newSyntheticRace(t, 2)
	car := w.AddBody(physics3d.NewDynamicBody(box(1, 1, 1), physics3d.Vec3{}, 1))
	var events []vehicle3d.LapEvent
	r.OnLap = func(ev vehicle3d.LapEvent) { events = append(events, ev) }
	rc := r.AddRacer(car, "a")

	tick := func(n int) {
		for range n {
			r.Tick()
		}
	}
	// Re-entering the start line before passing the others is not a lap, and skipping checkpoint 1 does not count checkpoint 2.
	tick(5)
	enter(r, car, cps[0])
	enter(r, car, cps[2])
	if rc.Laps != 0 || rc.Next != 1 {
		t.Fatalf("out-of-order checkpoints counted: %+v", rc)
	}
	tick(5)
	enter(r, car, cps[1])
	tick(5)
	enter(r, car, cps[2])
	if rc.Next != 0 {
		t.Fatalf("Next = %d after the last checkpoint, want 0", rc.Next)
	}
	tick(5)
	enter(r, car, cps[0])
	if rc.Laps != 1 || rc.LastLap != 20 || rc.BestLap != 20 || rc.LapStart != 20 || rc.Next != 1 || rc.Finished {
		t.Fatalf("after lap 1: %+v", rc)
	}
	tick(3)
	enter(r, car, cps[1])
	enter(r, car, cps[2])
	tick(3)
	enter(r, car, cps[0])
	if !rc.Finished || rc.FinishStep != 26 || rc.Laps != 2 || rc.LastLap != 6 || rc.BestLap != 6 {
		t.Fatalf("after lap 2: %+v", rc)
	}
	want := []vehicle3d.LapEvent{
		{Racer: rc, Lap: 1, Steps: 20, Best: true},
		{Racer: rc, Lap: 2, Steps: 6, Best: true, Finished: true},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %+v", events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
	// A finished racer stops counting.
	enter(r, car, cps[1])
	if rc.Next != 1 {
		t.Fatal("finished racer kept advancing")
	}
}

func TestRaceIgnoresOtherEvents(t *testing.T) {
	r, cps, w := newSyntheticRace(t, 1)
	car := w.AddBody(physics3d.NewDynamicBody(box(1, 1, 1), physics3d.Vec3{}, 1))
	other := w.AddBody(physics3d.NewDynamicBody(box(1, 1, 1), physics3d.Vec3{}, 1))
	rc := r.AddRacer(car, "a")
	r.Observe(physics3d.ContactEvent{Kind: physics3d.ContactStay, BodyA: cps[1], BodyB: car, IsTrigger: true})
	r.Observe(physics3d.ContactEvent{Kind: physics3d.ContactExit, BodyA: cps[1], BodyB: car, IsTrigger: true})
	r.Observe(physics3d.ContactEvent{Kind: physics3d.ContactEnter, BodyA: cps[1], BodyB: car})
	enter(r, other, cps[1])
	enter(r, car, other)
	if rc.Next != 1 {
		t.Fatalf("ignored events advanced the racer: %+v", rc)
	}
	enter(r, car, cps[1])
	if rc.Next != 2 {
		t.Fatal("ContactEnter on the next checkpoint was not counted")
	}
}

func TestRaceStandings(t *testing.T) {
	r, cps, w := newSyntheticRace(t, 1)
	body := func() *physics3d.Body {
		return w.AddBody(physics3d.NewDynamicBody(box(1, 1, 1), physics3d.Vec3{}, 1))
	}
	slow, fast, mid, idle, tie := r.AddRacer(body(), "slow"), r.AddRacer(body(), "fast"), r.AddRacer(body(), "mid"), r.AddRacer(body(), "idle"), r.AddRacer(body(), "tie")
	lap := func(rc *vehicle3d.Racer) {
		enter(r, rc.Body, cps[1])
		enter(r, rc.Body, cps[2])
		enter(r, rc.Body, cps[0])
	}
	r.Tick()
	lap(fast)
	r.Tick()
	lap(slow)
	enter(r, mid.Body, cps[1])
	enter(r, mid.Body, cps[2])
	got := r.Standings()
	want := []*vehicle3d.Racer{fast, slow, mid, idle, tie}
	for i := range want {
		if got[i] != want[i] {
			names := ""
			for _, rc := range got {
				names += rc.Name + " "
			}
			t.Fatalf("standings = %s", names)
		}
	}
	if len(r.Racers()) != 5 || r.Racers()[0] != slow {
		t.Fatal("Racers is not in add order")
	}
}

// TestRaceThroughWorldTriggers checks that World.OnTrigger delivers checkpoint events to Race.Observe for a car driving through gates.
func TestRaceThroughWorldTriggers(t *testing.T) {
	tt := newTestTrack(1)
	d := newDriver(tt.car, tt.waypoints)
	seen := map[int]bool{}
	for i := 0; i < 20*rate && tt.racer.Laps == 0; i++ {
		tt.step(d)
		seen[tt.racer.Next] = true
	}
	for _, n := range []int{0, 1, 2, 3} {
		if !seen[n] {
			t.Fatalf("racer never headed for checkpoint %d", n)
		}
	}
	if tt.racer.Laps != 1 {
		t.Fatalf("no lap in 20 s: %+v", tt.racer)
	}
}

func TestAddCheckpointAt(t *testing.T) {
	gate := box(7, 2, 0.5)
	pos := physics3d.Vec3{X: 3, Y: 1, Z: -4}

	if got := vehicle3d.AddCheckpoint(nil, gate, pos); got != nil {
		t.Fatalf("AddCheckpoint(nil, ...) = %+v, want nil", got)
	}
	if got := vehicle3d.AddCheckpointAt(nil, gate, pos, physics3d.QuatIdentity()); got != nil {
		t.Fatalf("AddCheckpointAt(nil, ...) = %+v, want nil", got)
	}

	w := physics3d.NewWorld()

	// AddCheckpoint remains backward compatible and creates an axis-aligned trigger body.
	aligned := vehicle3d.AddCheckpoint(w, gate, pos)
	if aligned == nil || !aligned.Static || !aligned.IsTrigger || aligned.Tag != "checkpoint" {
		t.Fatalf("AddCheckpoint returned %+v", aligned)
	}
	if aligned.Pos != pos || aligned.Rot != physics3d.QuatIdentity() {
		t.Fatalf("AddCheckpoint pose = (%v, %v), want (%v, %v)", aligned.Pos, aligned.Rot, pos, physics3d.QuatIdentity())
	}

	// AddCheckpointAt preserves normalized orientations.
	rot45 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/4))
	rotated := vehicle3d.AddCheckpointAt(w, gate, pos, rot45)
	if rotated == nil || !rotated.Static || !rotated.IsTrigger || rotated.Tag != "checkpoint" {
		t.Fatalf("AddCheckpointAt returned %+v", rotated)
	}
	if rotated.Pos != pos || rotated.Rot != rot45 {
		t.Fatalf("AddCheckpointAt pose = (%v, %v), want (%v, %v)", rotated.Pos, rotated.Rot, pos, rot45)
	}

	// Non-unit finite rotations are normalized.
	unnorm := physics3d.Quat{Y: 2, W: 2}
	wantNorm := unnorm.Norm()
	normed := vehicle3d.AddCheckpointAt(w, gate, pos, unnorm)
	if normed.Rot != wantNorm {
		t.Fatalf("AddCheckpointAt unnormalized rot = %v, want %v", normed.Rot, wantNorm)
	}
	if !(math.Abs(float64(normed.Rot.LenSq()-1)) <= 1e-5) {
		t.Fatalf("normalized rot LenSq = %v, want 1", normed.Rot.LenSq())
	}

	// Negative-W identity is canonicalized to QuatIdentity().
	negIdent := vehicle3d.AddCheckpointAt(w, gate, pos, physics3d.Quat{W: -1})
	if negIdent.Rot != physics3d.QuatIdentity() {
		t.Fatalf("AddCheckpointAt Quat{W: -1} rot = %v, want identity", negIdent.Rot)
	}

	// Negative-W non-identity rotation preserves the same 45-degree orientation.
	negRot45 := physics3d.Quat{Y: -rot45.Y, W: -rot45.W}
	negRotated := vehicle3d.AddCheckpointAt(w, gate, pos, negRot45)
	if negRotated.Rot != negRot45 {
		t.Fatalf("AddCheckpointAt negative-W rot = %v, want %v", negRotated.Rot, negRot45)
	}
	if angle := negRotated.Rot.AngleTo(rot45); !(angle <= 1e-5) {
		t.Fatalf("negative-W rot angular diff from rot45 = %v, want ~0", angle)
	}

	// 180-degree rotation with W == 0 is preserved.
	rot180 := physics3d.Quat{Y: 1}
	halfTurn := vehicle3d.AddCheckpointAt(w, gate, pos, rot180)
	if halfTurn.Rot != rot180 {
		t.Fatalf("AddCheckpointAt 180-deg rot = %v, want %v", halfTurn.Rot, rot180)
	}
	if got := halfTurn.Rot.RotateVec(physics3d.Vec3{Z: -1}); !(got.Sub(physics3d.Vec3{Z: 1}).Len() <= 1e-5) {
		t.Fatalf("180-deg rot transformed -Z to %v, want (0, 0, 1)", got)
	}

	// Zero, tiny, overflowing, and non-finite rotations fall back to identity.
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	badRots := []struct {
		name string
		rot  physics3d.Quat
	}{
		{"zero", physics3d.Quat{}},
		{"tiny", physics3d.Quat{Y: 1e-10}},
		{"overflow", physics3d.Quat{Y: 1e30, W: 1e30}},
		{"nan-x", physics3d.Quat{X: nan, W: 1}},
		{"nan-y", physics3d.Quat{Y: nan, W: 1}},
		{"nan-z", physics3d.Quat{Z: nan, W: 1}},
		{"nan-w", physics3d.Quat{W: nan}},
		{"pos-inf", physics3d.Quat{Y: posInf, W: 1}},
		{"neg-inf", physics3d.Quat{Z: negInf, W: 1}},
	}
	for _, tc := range badRots {
		cp := vehicle3d.AddCheckpointAt(w, gate, pos, tc.rot)
		if cp == nil || !cp.Static || !cp.IsTrigger || cp.Tag != "checkpoint" {
			t.Fatalf("%s: AddCheckpointAt returned %+v", tc.name, cp)
		}
		if cp.Rot != physics3d.QuatIdentity() {
			t.Fatalf("%s: rot = %v, want identity", tc.name, cp.Rot)
		}
	}
}

// TestAddCheckpointAtRotatedGateRace verifies that rotated gates on a 45-degree track trigger
// exactly once per lap for Race lap counting, trigger at the rotated gate plane near the edge,
// and do not trigger when a car drives parallel just outside the rotated box.
func TestAddCheckpointAtRotatedGateRace(t *testing.T) {
	gate := box(7, 2, 0.5)
	rot45 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/4))
	rot90 := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, float32(math.Pi/2))

	t.Run("rotated_45_degree_race", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(box(120, 1, 120), physics3d.Vec3{Y: -1}))

		// Rotate the entire stadium track by 45 degrees so both straights run at 45 degrees.
		// Start/finish (cp 0) sits just behind the spawn point so lap 1 crosses cp 1 -> 2 -> 3 -> 0
		// without an extra initial trigger on cp 0.
		cps := []*physics3d.Body{
			vehicle3d.AddCheckpointAt(w, gate, rot45.RotateVec(physics3d.Vec3{Y: 1, Z: 17}), rot45),
			vehicle3d.AddCheckpointAt(w, gate, rot45.RotateVec(physics3d.Vec3{Y: 1, Z: 0}), rot45),
			vehicle3d.AddCheckpointAt(w, gate, rot45.RotateVec(physics3d.Vec3{X: trackRadius, Y: 1, Z: -trackHalf - trackRadius}), rot45.Mul(rot90)),
			vehicle3d.AddCheckpointAt(w, gate, rot45.RotateVec(physics3d.Vec3{X: 2 * trackRadius, Y: 1, Z: 0}), rot45),
		}
		race, err := vehicle3d.NewRace(2, cps...)
		if err != nil {
			t.Fatal(err)
		}
		car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), rot45.RotateVec(physics3d.Vec3{Y: 0.62, Z: 14}), rot45)
		if err != nil {
			t.Fatal(err)
		}
		enterCounts := make([]int, len(cps))
		w.OnTrigger = func(ev physics3d.ContactEvent) {
			if ev.Kind == physics3d.ContactEnter && ev.IsTrigger {
				for i, cp := range cps {
					if (ev.BodyA == car.Body && ev.BodyB == cp) || (ev.BodyB == car.Body && ev.BodyA == cp) {
						enterCounts[i]++
					}
				}
			}
			race.Observe(ev)
		}

		var lapEvents []vehicle3d.LapEvent
		race.OnLap = func(ev vehicle3d.LapEvent) { lapEvents = append(lapEvents, ev) }

		racer := race.AddRacer(car.Body, "rotated")

		baseWaypoints := stadium()
		rotWaypoints := make([]physics3d.Vec3, len(baseWaypoints))
		for i, p := range baseWaypoints {
			rotWaypoints[i] = rot45.RotateVec(p)
		}
		tt := &testTrack{
			world:     w,
			car:       car,
			race:      race,
			racer:     racer,
			waypoints: rotWaypoints,
		}
		d := newDriver(car, rotWaypoints)

		for i := 0; i < 40*rate && !racer.Finished; i++ {
			tt.step(d)
		}
		if !racer.Finished || racer.Laps != 2 {
			t.Fatalf("did not finish 2 laps in 40 s: %+v (enterCounts=%v)", racer, enterCounts)
		}
		if len(lapEvents) != 2 || lapEvents[0].Lap != 1 || lapEvents[1].Lap != 2 || !lapEvents[1].Finished {
			t.Fatalf("unexpected lap events: %+v", lapEvents)
		}
		for i, count := range enterCounts {
			if count != 2 {
				t.Errorf("checkpoint %d ContactEnter count = %d over 2 laps, want 2", i, count)
			}
		}
	})

	t.Run("straight_edge_and_parallel_miss", func(t *testing.T) {
		fwd := rot45.RotateVec(physics3d.Vec3{Z: -1})
		right := rot45.RotateVec(physics3d.Vec3{X: 1})

		driveStraight := func(lateralOffset float32) (enters int, triggerLocalZ []float32, endForward float32) {
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(box(80, 1, 80), physics3d.Vec3{Y: -1}))
			cp := vehicle3d.AddCheckpointAt(w, gate, physics3d.Vec3{Y: 1}, rot45)
			start := right.Scale(lateralOffset).Add(fwd.Scale(-14))
			start.Y = 0.62
			car, err := vehicle3d.New(w, vehicle3d.ReferenceConfig(), start, rot45)
			if err != nil {
				t.Fatal(err)
			}
			w.OnTrigger = func(ev physics3d.ContactEvent) {
				if ev.Kind == physics3d.ContactEnter && ev.IsTrigger &&
					((ev.BodyA == car.Body && ev.BodyB == cp) || (ev.BodyB == car.Body && ev.BodyA == cp)) {
					enters++
					// Local Z in the gate's frame is the signed distance along -fwd from the gate plane.
					triggerLocalZ = append(triggerLocalZ, -fwd.Dot(car.Body.Pos))
				}
			}
			car.SetInput(vehicle3d.Input{Throttle: 0.8})
			for range 5 * rate {
				car.Step(w, dt)
				w.Step(dt)
			}
			return enters, triggerLocalZ, fwd.Dot(car.Body.Pos)
		}

		// Inside the rotated gate near its edge (offset 5.5 + chassis half-width 0.9 < gate half-width 7.0):
		// triggers once right at the rotated gate plane (not at world Z == 0, which would be localZ ≈ 5.5).
		inEnters, inLocalZ, inEnd := driveStraight(5.5)
		if !(inEnd > 10) {
			t.Fatalf("inside car only reached forward=%v, expected > 10", inEnd)
		}
		if inEnters != 1 {
			t.Fatalf("inside rotated gate ContactEnter count = %d, want 1 (localZ=%v)", inEnters, inLocalZ)
		}
		if !(math.Abs(float64(inLocalZ[0])) <= 2.8) {
			t.Fatalf("inside rotated gate triggered at localZ=%v, expected near gate plane (<= 2.8)", inLocalZ[0])
		}

		// Parallel just outside the rotated gate (offset 8.5 > gate half-width 7.0 + chassis half-width 0.9):
		// must not trigger the gate even though the car passes alongside it.
		outEnters, outLocalZ, outEnd := driveStraight(8.5)
		if !(outEnd > 10) {
			t.Fatalf("outside car only reached forward=%v, expected > 10", outEnd)
		}
		if outEnters != 0 {
			t.Fatalf("parallel outside rotated gate ContactEnter count = %d (localZ=%v), want 0", outEnters, outLocalZ)
		}
	})
}
