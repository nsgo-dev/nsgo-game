package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

const impulseTestDt = time.Second / 60

// impulseOn returns the total impulse ev reports for body: BodyA receives Normal*NormalImpulse + TangentImpulse and BodyB the negation.
func impulseOn(ev physics3d.ContactEvent, body *physics3d.Body) physics3d.Vec3 {
	onA := ev.Normal.Scale(ev.NormalImpulse).Add(ev.TangentImpulse)
	if ev.BodyA == body {
		return onA
	}
	return onA.Neg()
}

// pairEvent returns the solid event of the most recent Step between a and b.
func pairEvent(t *testing.T, w *physics3d.World, a, b *physics3d.Body) (physics3d.ContactEvent, bool) {
	t.Helper()
	var found physics3d.ContactEvent
	ok := false
	for _, ev := range w.ContactEvents() {
		if ev.IsTrigger || !((ev.BodyA == a && ev.BodyB == b) || (ev.BodyA == b && ev.BodyB == a)) {
			continue
		}
		if ok {
			t.Fatalf("more than one event for the pair in one step: %+v and %+v", found, ev)
		}
		found, ok = ev, true
	}
	return found, ok
}

func nearlyEqual(got, want, rel float32) bool {
	return float32(math.Abs(float64(got-want))) <= rel*float32(math.Max(math.Abs(float64(want)), 1e-3))
}

// checkMomentum asserts that the impulse ev reports on body equals the momentum change the step gave it beyond gravity (damping is zero in these worlds).
func checkMomentum(t *testing.T, w *physics3d.World, ev physics3d.ContactEvent, body *physics3d.Body, velBefore physics3d.Vec3) {
	t.Helper()
	dt := float32(impulseTestDt.Seconds())
	applied := body.Vel.Sub(velBefore).Sub(w.Gravity.Scale(dt)).Scale(body.Mass)
	reported := impulseOn(ev, body)
	if d := applied.Sub(reported).Len(); !(d <= 1e-3*max(applied.Len(), 1)) {
		t.Fatalf("reported impulse on body %d = %+v, momentum change says %+v (diff %g)", body.ID, reported, applied, d)
	}
}

func newDropWorld(substeps int, restitution float32, dynamicFirst bool) (*physics3d.World, *physics3d.Body, *physics3d.Body) {
	const mass, height = 2, 5
	w := physics3d.NewWorld()
	w.Substeps = substeps
	groundBody := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5})
	boxBody := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5 + height}, mass)
	boxBody.LinearDamping = 0
	boxBody.AngularDamping = 0
	boxBody.Restitution = restitution
	var ground, box *physics3d.Body
	if dynamicFirst {
		box = w.AddBody(boxBody)
		ground = w.AddBody(groundBody)
	} else {
		ground = w.AddBody(groundBody)
		box = w.AddBody(boxBody)
	}
	return w, ground, box
}

// TestContactImpulseOnDrop drops a 2 kg box 5 m onto a static box and checks that the ContactEnter impulse is m*sqrt(2gh)*(1+e) and equals the momentum the box lost, in both body orders and with and without substeps (#4108).
func TestContactImpulseOnDrop(t *testing.T) {
	for _, tc := range []struct {
		name         string
		substeps     int
		restitution  float32
		dynamicFirst bool
		preSolve     bool
	}{
		{"inelastic", 0, 0, false, false},
		{"inelastic/dynamic-first", 0, 0, true, false},
		{"inelastic/one-substep", 1, 0, false, false},
		{"bouncy", 0, 0.5, false, false},
		{"bouncy/dynamic-first/one-substep", 1, 0.5, true, false},
		// With PreSolve set, runPreSolve records the pair instead of recordContact, so it must also carry earlier substeps' impulses forward.
		{"inelastic/presolve", 0, 0, false, true},
		{"bouncy/dynamic-first/presolve", 0, 0.5, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, ground, box := newDropWorld(tc.substeps, tc.restitution, tc.dynamicFirst)
			if tc.preSolve {
				w.PreSolve = func(*physics3d.PreSolveContact) {}
			}
			want := box.Mass * float32(math.Sqrt(2*9.81*5)) * (1 + tc.restitution)

			var enter physics3d.ContactEvent
			sawEnter, sawExit := false, false
			for step := 0; step < 240 && !(sawEnter && (tc.restitution == 0 || sawExit)); step++ {
				before := box.Vel
				w.Step(impulseTestDt)
				ev, ok := pairEvent(t, w, ground, box)
				if !ok {
					continue
				}
				switch ev.Kind {
				case physics3d.ContactEnter:
					if sawEnter {
						break
					}
					enter, sawEnter = ev, true
					checkMomentum(t, w, ev, box, before)
				case physics3d.ContactStay:
					checkMomentum(t, w, ev, box, before)
				case physics3d.ContactExit:
					sawExit = true
					if ev.NormalImpulse != 0 || ev.TangentImpulse != (physics3d.Vec3{}) {
						t.Fatalf("ContactExit carries an impulse: %+v", ev)
					}
				}
			}
			if !sawEnter {
				t.Fatal("box never touched the ground")
			}
			if !nearlyEqual(enter.NormalImpulse, want, 0.05) {
				t.Fatalf("ContactEnter NormalImpulse = %g, want %g within 5%%", enter.NormalImpulse, want)
			}
			if !(tc.restitution <= 0) && !sawExit {
				t.Fatal("bouncing box never left the ground")
			}
		})
	}
}

// TestContactImpulseBetweenDynamicBodies collides two dynamic boxes head-on without gravity and checks that each body's momentum change matches the impulse the event reports on it, so BodyB really receives the negation.
func TestContactImpulseBetweenDynamicBodies(t *testing.T) {
	for _, lightFirst := range []bool{false, true} {
		w := physics3d.NewWorld()
		w.Gravity = physics3d.Vec3{}
		shape := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
		lightBody := physics3d.NewDynamicBody(shape, physics3d.Vec3{}, 1)
		heavyBody := physics3d.NewDynamicBody(shape, physics3d.Vec3{X: 2, Y: 0.1}, 2)
		for _, b := range []*physics3d.Body{&lightBody, &heavyBody} {
			b.LinearDamping, b.AngularDamping = 0, 0
			b.Friction = 0.5
		}
		lightBody.Vel = physics3d.Vec3{X: 3, Z: 0.5}
		heavyBody.Vel = physics3d.Vec3{X: -1}
		var light, heavy *physics3d.Body
		if lightFirst {
			light, heavy = w.AddBody(lightBody), w.AddBody(heavyBody)
		} else {
			heavy, light = w.AddBody(heavyBody), w.AddBody(lightBody)
		}

		hit := false
		for step := 0; step < 60 && !hit; step++ {
			beforeLight, beforeHeavy := light.Vel, heavy.Vel
			w.Step(impulseTestDt)
			ev, ok := pairEvent(t, w, light, heavy)
			if !ok || ev.Kind != physics3d.ContactEnter {
				continue
			}
			hit = true
			if !(ev.NormalImpulse > 0) {
				t.Fatalf("lightFirst=%v: ContactEnter NormalImpulse = %g, want > 0", lightFirst, ev.NormalImpulse)
			}
			checkMomentum(t, w, ev, light, beforeLight)
			checkMomentum(t, w, ev, heavy, beforeHeavy)
		}
		if !hit {
			t.Fatalf("lightFirst=%v: the boxes never collided", lightFirst)
		}
	}
}

// TestContactImpulseRestingAndSleeping checks that a resting box reports its weight times the step as ContactStay impulse, and nothing once it sleeps and the solver skips the pair.
func TestContactImpulseRestingAndSleeping(t *testing.T) {
	w := physics3d.NewWorld()
	ground := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}), physics3d.Vec3{Y: -0.5}))
	box := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 3))

	weight := box.Mass * 9.81 * float32(impulseTestDt.Seconds())
	sawAwakeStay := false
	for step := 0; step < 600 && !box.Sleeping; step++ {
		w.Step(impulseTestDt)
		ev, ok := pairEvent(t, w, ground, box)
		if !ok || ev.Kind != physics3d.ContactStay || step < 10 || box.Sleeping {
			continue
		}
		sawAwakeStay = true
		if !nearlyEqual(ev.NormalImpulse, weight, 0.02) {
			t.Fatalf("step %d: resting NormalImpulse = %g, want m*g*dt = %g", step, ev.NormalImpulse, weight)
		}
	}
	if !sawAwakeStay {
		t.Fatal("no ContactStay while the box was awake")
	}
	if !box.Sleeping {
		t.Fatal("resting box never fell asleep")
	}
	w.Step(impulseTestDt)
	ev, ok := pairEvent(t, w, ground, box)
	if !ok || ev.Kind != physics3d.ContactStay {
		t.Fatalf("sleeping box event = %+v (found %v), want ContactStay", ev, ok)
	}
	if ev.NormalImpulse != 0 || ev.TangentImpulse != (physics3d.Vec3{}) {
		t.Fatalf("sleeping pair reports an impulse the solver did not apply: %+v", ev)
	}
	for _, ac := range w.ActiveContacts() {
		if ac.NormalImpulse != 0 {
			t.Fatalf("ActiveContacts reports an impulse for a sleeping pair: %+v", ac)
		}
	}
}

// TestContactImpulseFriction slides a box along the ground and checks that TangentImpulse is the friction impulse that slowed it, bounded by the Coulomb cone, in both body orders.
func TestContactImpulseFriction(t *testing.T) {
	for _, dynamicFirst := range []bool{false, true} {
		w, ground, box := newDropWorld(0, 0, dynamicFirst)
		box.Pos = physics3d.Vec3{Y: 0.5}
		for range 5 {
			w.Step(impulseTestDt)
		}
		box.Vel = physics3d.Vec3{X: 4}
		before := box.Vel
		w.Step(impulseTestDt)
		ev, ok := pairEvent(t, w, ground, box)
		if !ok || ev.Kind != physics3d.ContactStay {
			t.Fatalf("dynamicFirst=%v: event = %+v (found %v), want ContactStay", dynamicFirst, ev, ok)
		}
		checkMomentum(t, w, ev, box, before)
		onBox := impulseOn(ev, box)
		if !(onBox.X < 0) {
			t.Fatalf("dynamicFirst=%v: friction impulse on the sliding box = %+v, want it against +X motion", dynamicFirst, onBox)
		}
		if tl := ev.TangentImpulse.Len(); !(tl <= 0.5*ev.NormalImpulse*1.001) {
			t.Fatalf("dynamicFirst=%v: |TangentImpulse| = %g exceeds friction 0.5 * NormalImpulse %g", dynamicFirst, tl, ev.NormalImpulse)
		}
	}
}

// TestContactImpulseContinuousCollision fires a small sphere fast enough to be swept by continuous collision into a static wall and checks the impact impulse is reported.
func TestContactImpulseContinuousCollision(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	wall := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.05, Y: 2, Z: 2}}), physics3d.Vec3{X: 5}))
	b := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{}, 0.5)
	b.LinearDamping = 0
	b.Vel = physics3d.Vec3{X: 60}
	ball := w.AddBody(b)

	for step := 0; step < 30; step++ {
		before := ball.Vel
		w.Step(impulseTestDt)
		ev, ok := pairEvent(t, w, wall, ball)
		if !ok {
			continue
		}
		if ev.Kind != physics3d.ContactEnter {
			t.Fatalf("first event = %+v, want ContactEnter", ev)
		}
		if !(ball.Pos.X <= 5) {
			t.Fatalf("ball tunnelled through the wall to x=%g", ball.Pos.X)
		}
		checkMomentum(t, w, ev, ball, before)
		if want := ball.Mass * 60; !nearlyEqual(ev.NormalImpulse, want, 0.02) {
			t.Fatalf("NormalImpulse = %g, want m*v = %g", ev.NormalImpulse, want)
		}
		return
	}
	t.Fatal("ball never hit the wall")
}

// TestContactImpulseDeterministicAndSnapshotted replays the same drop twice and through a JSON snapshot and requires bit-identical impulses.
func TestContactImpulseDeterministicAndSnapshotted(t *testing.T) {
	run := func() ([]physics3d.ContactEvent, *physics3d.World) {
		w, _, _ := newDropWorld(0, 0.3, false)
		var all []physics3d.ContactEvent
		for range 120 {
			w.Step(impulseTestDt)
			all = append(all, w.ContactEvents()...)
		}
		return all, w
	}
	first, w := run()
	second, _ := run()
	if len(first) == 0 || len(first) != len(second) {
		t.Fatalf("event counts differ or are empty: %d vs %d", len(first), len(second))
	}
	for i := range first {
		a, b := first[i], second[i]
		if a.Kind != b.Kind || a.BodyA.ID != b.BodyA.ID || a.BodyB.ID != b.BodyB.ID || a.Point != b.Point || a.Normal != b.Normal || a.Depth != b.Depth ||
			math.Float32bits(a.NormalImpulse) != math.Float32bits(b.NormalImpulse) || a.TangentImpulse != b.TangentImpulse {
			t.Fatalf("event %d differs between identical runs: %+v vs %+v", i, a, b)
		}
	}

	raw, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var snap physics3d.WorldSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	restored := physics3d.NewWorld()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, pair := range []struct {
		name      string
		got, want []physics3d.ContactEvent
	}{
		{"ContactEvents", restored.ContactEvents(), w.ContactEvents()},
		{"ActiveContacts", restored.ActiveContacts(), w.ActiveContacts()},
	} {
		if len(pair.want) == 0 || len(pair.got) != len(pair.want) {
			t.Fatalf("%s: restored %d entries, want %d (non-zero)", pair.name, len(pair.got), len(pair.want))
		}
		for i := range pair.want {
			if pair.want[i].NormalImpulse == 0 {
				t.Fatalf("%s[%d]: resting contact reports no impulse before Save: %+v", pair.name, i, pair.want[i])
			}
			if pair.got[i].NormalImpulse != pair.want[i].NormalImpulse || pair.got[i].TangentImpulse != pair.want[i].TangentImpulse {
				t.Fatalf("%s[%d]: restored impulses %g/%+v, want %g/%+v", pair.name, i, pair.got[i].NormalImpulse, pair.got[i].TangentImpulse, pair.want[i].NormalImpulse, pair.want[i].TangentImpulse)
			}
		}
	}
}
