package physics3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// staticContactPadGrid is a 7x7 slab of unit voxels at y == -1, top face at y = 0.
type staticContactPadGrid struct{}

func (staticContactPadGrid) VoxelSize() float32 { return 1 }
func (staticContactPadGrid) IsSolid(x, y, z int) bool {
	return y == -1 && x >= -3 && x <= 3 && z >= -3 && z <= 3
}

type staticContactCase struct {
	name string
	// add registers the static collider in w and returns a matcher reporting whether an event names it.
	add func(w *physics3d.World) func(ev physics3d.ContactEvent) bool
	// feature is the StaticFeature a box resting at (0.5, _, 0.5) must report.
	feature func(t *testing.T, f physics3d.StaticFeature)
}

func staticContactCases() []staticContactCase {
	return []staticContactCase{
		{
			name: "TriMesh",
			add: func(w *physics3d.World) func(physics3d.ContactEvent) bool {
				verts := []physics3d.Vec3{{X: -5, Z: -5}, {X: 5, Z: -5}, {X: 5, Z: 5}, {X: -5, Z: 5}}
				tm := w.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2}))
				return func(ev physics3d.ContactEvent) bool {
					return ev.TriMesh == tm && ev.Heightfield == nil && ev.Voxel == nil
				}
			},
			feature: func(t *testing.T, f physics3d.StaticFeature) {
				if f.Triangle < 0 || f.Triangle > 1 || f.X != 0 || f.Y != 0 || f.Z != 0 {
					t.Fatalf("Feature = %+v, want Triangle 0 or 1 of the two-triangle mesh", f)
				}
			},
		},
		{
			name: "Heightfield",
			add: func(w *physics3d.World) func(physics3d.ContactEvent) bool {
				hf := w.AddHeightfield(physics3d.NewHeightfieldCollider(6, 6, 1, physics3d.Vec3{X: -2, Z: -2}, make([]float32, 36)))
				return func(ev physics3d.ContactEvent) bool {
					return ev.Heightfield == hf && ev.TriMesh == nil && ev.Voxel == nil
				}
			},
			feature: func(t *testing.T, f physics3d.StaticFeature) {
				// The heightfield starts at x = z = -2 with unit cells, so (0.5, 0.5) lies in cell column 2, row 2.
				if f.X != 2 || f.Z != 2 || f.Y != 0 || f.Triangle < 0 || f.Triangle > 1 {
					t.Fatalf("Feature = %+v, want a triangle of cell (2, 2)", f)
				}
			},
		},
		{
			name: "Voxel",
			add: func(w *physics3d.World) func(physics3d.ContactEvent) bool {
				vc := w.AddVoxelCollider(physics3d.NewVoxelCollider(staticContactPadGrid{}))
				return func(ev physics3d.ContactEvent) bool {
					return ev.Voxel == vc && ev.TriMesh == nil && ev.Heightfield == nil
				}
			},
			feature: func(t *testing.T, f physics3d.StaticFeature) {
				if f != (physics3d.StaticFeature{X: 0, Y: -1, Z: 0}) {
					t.Fatalf("Feature = %+v, want voxel (0, -1, 0)", f)
				}
			},
		},
	}
}

func dropStaticContactBox(w *physics3d.World) *physics3d.Body {
	return w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}),
		physics3d.Vec3{X: 0.5, Y: 1.5, Z: 0.5},
		1,
	))
}

func TestStaticColliderContactEventsLifecycle(t *testing.T) {
	const dt = time.Second / 60
	for _, tc := range staticContactCases() {
		t.Run(tc.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			names := tc.add(w)
			box := dropStaticContactBox(w)

			var events []physics3d.ContactEvent
			w.OnContact = func(ev physics3d.ContactEvent) {
				if ev.BodyA != box {
					t.Fatalf("event BodyA = %v, want the dropped box", ev.BodyA)
				}
				if ev.BodyB != nil || ev.ChildIndexA != -1 || ev.ChildIndexB != -1 || ev.IsTrigger {
					t.Fatalf("static contact event = %+v, want BodyB nil, child indices -1 and a solid contact", ev)
				}
				if !names(ev) {
					t.Fatalf("event %+v does not name the %s collider", ev, tc.name)
				}
				events = append(events, ev)
			}

			// Fall, land and rest long enough to fall asleep.
			enterStep := -1
			for step := range 240 {
				before := len(events)
				w.Step(dt)
				got := events[before:]
				if len(got) > 1 {
					t.Fatalf("step %d emitted %d events for one body and collider, want at most 1: %+v", step, len(got), got)
				}
				if len(got) == 0 {
					if enterStep >= 0 {
						t.Fatalf("step %d emitted no event while the box rests on the %s", step, tc.name)
					}
					continue
				}
				ev := got[0]
				if enterStep < 0 {
					if ev.Kind != physics3d.ContactEnter {
						t.Fatalf("first event kind = %v, want ContactEnter", ev.Kind)
					}
					enterStep = step
				} else if ev.Kind != physics3d.ContactStay {
					t.Fatalf("step %d event kind = %v, want ContactStay while resting", step, ev.Kind)
				}
				if !(ev.Normal.Y >= 0.99) {
					t.Fatalf("event normal = %+v, want +Y pointing from the %s toward the box", ev.Normal, tc.name)
				}
				tc.feature(t, ev.Feature)
			}
			if enterStep < 0 {
				t.Fatalf("box never touched the %s", tc.name)
			}
			if !box.Sleeping {
				t.Fatalf("box did not fall asleep on the %s (pos %+v, vel %+v)", tc.name, box.Pos, box.Vel)
			}
			if !(box.Pos.Y >= 0.2) || !(box.Pos.Y <= 0.3) {
				t.Fatalf("box rests at y = %v, want about 0.25", box.Pos.Y)
			}
			active := w.ActiveContacts()
			if len(active) != 1 || !names(active[0]) || active[0].Kind != physics3d.ContactStay {
				t.Fatalf("ActiveContacts() = %+v, want the one resting contact with the %s", active, tc.name)
			}

			// Leave the collider: launch the box upward with gravity off so it never comes back.
			w.Gravity = physics3d.Vec3{}
			box.Vel = physics3d.Vec3{Y: 4}
			events = events[:0]
			for range 60 {
				w.Step(dt)
			}
			exits := 0
			for i, ev := range events {
				switch ev.Kind {
				case physics3d.ContactEnter:
					t.Fatalf("event %d is a ContactEnter after leaving the %s", i, tc.name)
				case physics3d.ContactExit:
					exits++
					if i != len(events)-1 {
						t.Fatalf("ContactExit at %d is followed by %+v", i, events[i+1:])
					}
				}
			}
			if exits != 1 {
				t.Fatalf("ContactExit count = %d, want exactly 1 (events %+v)", exits, events)
			}
			if len(w.ActiveContacts()) != 0 {
				t.Fatalf("ActiveContacts() = %+v after leaving, want none", w.ActiveContacts())
			}
		})
	}
}

func TestStaticColliderContactEventsBodyPairsFirst(t *testing.T) {
	w := physics3d.NewWorld()
	verts := []physics3d.Vec3{{X: -5, Z: -5}, {X: 5, Z: -5}, {X: 5, Z: 5}, {X: -5, Z: 5}}
	tm := w.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2}))
	bottom := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}), physics3d.Vec3{Y: 0.5}, 1))
	top := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}}), physics3d.Vec3{Y: 1.4}, 1))
	for range 30 {
		w.Step(time.Second / 60)
	}
	active := w.ActiveContacts()
	if len(active) != 2 {
		t.Fatalf("ActiveContacts() = %+v, want the box pair and the bottom box on the mesh", active)
	}
	if active[0].BodyA != bottom || active[0].BodyB != top || active[0].TriMesh != nil {
		t.Fatalf("ActiveContacts()[0] = %+v, want the bottom/top body pair first", active[0])
	}
	if active[1].BodyA != bottom || active[1].BodyB != nil || active[1].TriMesh != tm {
		t.Fatalf("ActiveContacts()[1] = %+v, want the bottom box on the mesh", active[1])
	}
	if got := w.ContactEvents(); len(got) != 2 || got[0].BodyB != top || got[1].TriMesh != tm {
		t.Fatalf("ContactEvents() = %+v, want the same order as ActiveContacts", got)
	}
}

func TestStaticColliderContactEventsDeterministic(t *testing.T) {
	run := func() []physics3d.ContactEvent {
		w := physics3d.NewWorld()
		var out []physics3d.ContactEvent
		w.OnContact = func(ev physics3d.ContactEvent) { out = append(out, ev) }
		for _, tc := range staticContactCases() {
			tc.add(w)
		}
		for i := range 4 {
			w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}),
				physics3d.Vec3{X: float32(i) - 1.5, Y: 1 + float32(i)*0.3, Z: 0.5},
				1,
			))
		}
		for range 120 {
			w.Step(time.Second / 60)
		}
		return out
	}
	type summary struct {
		kind               physics3d.ContactEventKind
		bodyA              int
		triMesh, hf, voxel int
		feature            physics3d.StaticFeature
		point, normal      physics3d.Vec3
		depth              float32
	}
	summarize := func(evs []physics3d.ContactEvent) []summary {
		out := make([]summary, len(evs))
		for i, ev := range evs {
			s := summary{kind: ev.Kind, bodyA: ev.BodyA.ID, feature: ev.Feature, point: ev.Point, normal: ev.Normal, depth: ev.Depth}
			if ev.TriMesh != nil {
				s.triMesh = ev.TriMesh.ID
			}
			if ev.Heightfield != nil {
				s.hf = ev.Heightfield.ID
			}
			if ev.Voxel != nil {
				s.voxel = ev.Voxel.ID
			}
			out[i] = s
		}
		return out
	}
	a, b := summarize(run()), summarize(run())
	if len(a) == 0 {
		t.Fatal("no static contact events")
	}
	if len(a) != len(b) {
		t.Fatalf("runs emitted %d and %d events", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("event %d differs between runs: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestStaticColliderContactExitOnRemoval(t *testing.T) {
	const dt = time.Second / 60
	w := physics3d.NewWorld()
	verts := []physics3d.Vec3{{X: -5, Z: -5}, {X: 5, Z: -5}, {X: 5, Z: 5}, {X: -5, Z: 5}}
	tm := w.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2}))
	// Body IDs and collider IDs both start at 1, so the first box shares the mesh's ID.
	first := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: -2, Y: 0.25}, 1))
	second := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: 2, Y: 0.25}, 1))
	if first.ID != tm.ID {
		t.Fatalf("first box ID %d, mesh ID %d: the test needs them equal", first.ID, tm.ID)
	}
	for range 120 {
		w.Step(dt)
	}
	if len(w.ActiveContacts()) != 2 {
		t.Fatalf("ActiveContacts() = %+v, want both boxes on the mesh", w.ActiveContacts())
	}

	var events []physics3d.ContactEvent
	w.OnContact = func(ev physics3d.ContactEvent) { events = append(events, ev) }
	w.RemoveBody(first.ID)
	if len(events) != 1 || events[0].Kind != physics3d.ContactExit || events[0].BodyA != first || events[0].TriMesh != tm {
		t.Fatalf("RemoveBody events = %+v, want one ContactExit for the removed box only", events)
	}

	events = events[:0]
	w.RemoveTriMesh(tm.ID)
	w.Step(dt)
	if len(events) != 1 || events[0].Kind != physics3d.ContactExit || events[0].BodyA != second || events[0].TriMesh != tm {
		t.Fatalf("events after RemoveTriMesh = %+v, want one ContactExit naming the removed mesh", events)
	}
}

func TestStaticColliderContactSnapshotRoundTrip(t *testing.T) {
	const dt = time.Second / 60
	build := func() *physics3d.World {
		w := physics3d.NewWorld()
		w.AddHeightfield(physics3d.NewHeightfieldCollider(6, 6, 1, physics3d.Vec3{X: -2, Z: -2}, make([]float32, 36)))
		w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: 0.5, Y: 0.6, Z: 0.5}, 1))
		return w
	}
	w := build()
	for range 20 {
		w.Step(dt)
	}
	if len(w.ActiveContacts()) != 1 {
		t.Fatalf("ActiveContacts() = %+v, want the box on the heightfield", w.ActiveContacts())
	}

	data, err := json.Marshal(w.Save())
	if err != nil {
		t.Fatal(err)
	}
	var snap physics3d.WorldSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.ActiveContacts) != 1 || snap.ActiveContacts[0].HeightfieldID == 0 || len(snap.ContactEvents) != 1 || snap.ContactEvents[0].HeightfieldID == 0 {
		t.Fatalf("snapshot contacts %+v / events %+v, want the heightfield contact", snap.ActiveContacts, snap.ContactEvents)
	}

	restored := physics3d.NewWorld()
	if err := restored.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if restored.Checksum() != w.Checksum() {
		t.Fatal("restored checksum differs from the saved world")
	}
	hf := restored.Heightfields()[0]
	saved := w.ActiveContacts()[0]
	if !(saved.NormalImpulse > 0) {
		t.Fatalf("saved contact %+v, want the resting impulse of an awake box", saved)
	}
	if got := restored.ActiveContacts(); len(got) != 1 || got[0].Heightfield != hf || got[0].Feature != saved.Feature || got[0].NormalImpulse != saved.NormalImpulse || got[0].TangentImpulse != saved.TangentImpulse {
		t.Fatalf("restored ActiveContacts() = %+v, want %+v naming the restored heightfield", got, saved)
	}
	if got := restored.ContactEvents(); len(got) != 1 || got[0].Heightfield != hf || got[0].NormalImpulse != w.ContactEvents()[0].NormalImpulse {
		t.Fatalf("restored ContactEvents() = %+v, want the event naming the restored heightfield", got)
	}

	var kinds []physics3d.ContactEventKind
	restored.OnContact = func(ev physics3d.ContactEvent) { kinds = append(kinds, ev.Kind) }
	restored.Step(dt)
	w.Step(dt)
	if len(kinds) != 1 || kinds[0] != physics3d.ContactStay {
		t.Fatalf("first step after Restore emitted %v, want one ContactStay", kinds)
	}
	if restored.Checksum() != w.Checksum() {
		t.Fatal("restored world diverged from the original after one step")
	}
}

func TestStaticColliderContactEventsPreSolve(t *testing.T) {
	const dt = time.Second / 60
	for _, tc := range staticContactCases() {
		t.Run(tc.name, func(t *testing.T) {
			run := func(preSolve func(*physics3d.PreSolveContact)) []physics3d.ContactEventKind {
				w := physics3d.NewWorld()
				tc.add(w)
				dropStaticContactBox(w)
				w.PreSolve = preSolve
				var kinds []physics3d.ContactEventKind
				w.OnContact = func(ev physics3d.ContactEvent) { kinds = append(kinds, ev.Kind) }
				for range 90 {
					w.Step(dt)
				}
				return kinds
			}

			// A hook that keeps every manifold reports the same lifecycle as no hook.
			plain := run(nil)
			kept := run(func(*physics3d.PreSolveContact) {})
			if len(plain) == 0 || plain[0] != physics3d.ContactEnter {
				t.Fatalf("events without PreSolve = %v, want a ContactEnter first", plain)
			}
			if len(kept) != len(plain) {
				t.Fatalf("events with a pass-through PreSolve = %v, want %v", kept, plain)
			}
			for i := range plain {
				if kept[i] != plain[i] {
					t.Fatalf("events with a pass-through PreSolve = %v, want %v", kept, plain)
				}
			}

			// Disabling every static manifold lets the box sink through without any event, as a disabled body pair does.
			disabled := run(func(c *physics3d.PreSolveContact) {
				if c.BodyB == nil {
					c.Disable()
				}
			})
			if len(disabled) != 0 {
				t.Fatalf("events with every static manifold disabled = %v, want none", disabled)
			}
		})
	}
}

// staticEvent returns the solid event of the most recent Step between body and a static collider.
func staticEvent(t *testing.T, w *physics3d.World, body *physics3d.Body) (physics3d.ContactEvent, bool) {
	t.Helper()
	var found physics3d.ContactEvent
	ok := false
	for _, ev := range w.ContactEvents() {
		if ev.BodyA != body || ev.BodyB != nil {
			continue
		}
		if ok {
			t.Fatalf("more than one static contact event for body %d in one step: %+v and %+v", body.ID, found, ev)
		}
		found, ok = ev, true
	}
	return found, ok
}

// TestStaticColliderContactImpulse drops a box onto each static collider kind and checks that the reported impulses match the momentum the box lost, equal its weight times the step while it rests awake, and are zero once it sleeps.
func TestStaticColliderContactImpulse(t *testing.T) {
	const height = 2
	for _, tc := range staticContactCases() {
		t.Run(tc.name, func(t *testing.T) {
			w := physics3d.NewWorld()
			tc.add(w)
			body := physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: 0.5, Y: 0.25 + height, Z: 0.5}, 2)
			body.LinearDamping = 0
			body.AngularDamping = 0
			box := w.AddBody(body)
			weight := box.Mass * 9.81 * float32(impulseTestDt.Seconds())

			var enter physics3d.ContactEvent
			sawEnter, sawAwakeStay := false, false
			for step := 0; step < 600 && !box.Sleeping; step++ {
				before := box.Vel
				w.Step(impulseTestDt)
				ev, ok := staticEvent(t, w, box)
				if !ok || box.Sleeping {
					continue
				}
				checkMomentum(t, w, ev, box, before)
				switch {
				case ev.Kind == physics3d.ContactEnter:
					enter, sawEnter = ev, true
				case ev.Kind == physics3d.ContactStay && sawEnter && step > 60:
					sawAwakeStay = true
					if !nearlyEqual(ev.NormalImpulse, weight, 0.02) {
						t.Fatalf("step %d: resting NormalImpulse = %g, want m*g*dt = %g", step, ev.NormalImpulse, weight)
					}
				}
			}
			if !sawEnter || !sawAwakeStay || !box.Sleeping {
				t.Fatalf("enter %v, awake stay %v, sleeping %v: want all", sawEnter, sawAwakeStay, box.Sleeping)
			}
			if want := box.Mass * float32(math.Sqrt(2*9.81*height)); !nearlyEqual(enter.NormalImpulse, want, 0.05) {
				t.Fatalf("ContactEnter NormalImpulse = %g, want m*sqrt(2gh) = %g within 5%%", enter.NormalImpulse, want)
			}

			w.Step(impulseTestDt)
			ev, ok := staticEvent(t, w, box)
			if !ok || ev.Kind != physics3d.ContactStay || ev.NormalImpulse != 0 || ev.TangentImpulse != (physics3d.Vec3{}) {
				t.Fatalf("sleeping box event = %+v (found %v), want a ContactStay without impulse", ev, ok)
			}
			for _, ac := range w.ActiveContacts() {
				if ac.NormalImpulse != 0 || ac.TangentImpulse != (physics3d.Vec3{}) {
					t.Fatalf("ActiveContacts reports an impulse for a sleeping body: %+v", ac)
				}
			}
		})
	}
}

// TestStaticColliderContactImpulseContinuousCollision fires a ball fast enough to need continuous collision into a triangle-mesh floor and checks that the impact impulse is reported on the static contact.
func TestStaticColliderContactImpulseContinuousCollision(t *testing.T) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	verts := []physics3d.Vec3{{X: -5, Z: -5}, {X: 5, Z: -5}, {X: 5, Z: 5}, {X: -5, Z: 5}}
	w.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2}))
	b := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.1}), physics3d.Vec3{Y: 3}, 0.5)
	b.LinearDamping = 0
	b.Vel = physics3d.Vec3{Y: -60}
	ball := w.AddBody(b)

	for range 30 {
		before := ball.Vel
		w.Step(impulseTestDt)
		ev, ok := staticEvent(t, w, ball)
		if !ok {
			continue
		}
		if ev.Kind != physics3d.ContactEnter {
			t.Fatalf("first event = %+v, want ContactEnter", ev)
		}
		if !(ball.Pos.Y >= 0) {
			t.Fatalf("ball tunnelled through the mesh to y=%g", ball.Pos.Y)
		}
		checkMomentum(t, w, ev, ball, before)
		if want := ball.Mass * 60; !nearlyEqual(ev.NormalImpulse, want, 0.02) {
			t.Fatalf("NormalImpulse = %g, want m*v = %g", ev.NormalImpulse, want)
		}
		return
	}
	t.Fatal("ball never hit the mesh")
}

// TestStaticColliderContactIgnoredWhileSleeping checks that IgnoreStaticCollision ends the contact of a body already asleep on the collider, as IgnoreCollision does for a sleeping body pair.
func TestStaticColliderContactIgnoredWhileSleeping(t *testing.T) {
	w := physics3d.NewWorld()
	verts := []physics3d.Vec3{{X: -5, Z: -5}, {X: 5, Z: -5}, {X: 5, Z: 5}, {X: -5, Z: 5}}
	tm := w.AddTriMesh(physics3d.NewTriMeshCollider(verts, []uint32{0, 2, 1, 0, 3, 2}))
	box := w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{Y: 0.25}, 1))
	for step := 0; step < 600 && !box.Sleeping; step++ {
		w.Step(impulseTestDt)
	}
	if !box.Sleeping || len(w.ActiveContacts()) != 1 {
		t.Fatalf("sleeping %v, ActiveContacts() = %+v: want the box asleep on the mesh", box.Sleeping, w.ActiveContacts())
	}
	w.IgnoreStaticCollision(box, tm.ID)
	w.Step(impulseTestDt)
	if got := w.ContactEvents(); len(got) != 1 || got[0].Kind != physics3d.ContactExit || got[0].TriMesh != tm {
		t.Fatalf("events after IgnoreStaticCollision = %+v, want one ContactExit naming the mesh", got)
	}
	if len(w.ActiveContacts()) != 0 {
		t.Fatalf("ActiveContacts() = %+v after IgnoreStaticCollision, want none", w.ActiveContacts())
	}
}

// TestStaticColliderContactSnapshotRejectsUnknownCollider checks that Restore refuses a snapshot whose contact names a missing static collider, or more than one, instead of restoring it as a body pair.
func TestStaticColliderContactSnapshotRejectsUnknownCollider(t *testing.T) {
	w := physics3d.NewWorld()
	hf := w.AddHeightfield(physics3d.NewHeightfieldCollider(6, 6, 1, physics3d.Vec3{X: -2, Z: -2}, make([]float32, 36)))
	// A second collider far from the box, so a contact can name two colliders that both exist.
	far := w.AddTriMesh(physics3d.NewTriMeshCollider([]physics3d.Vec3{{X: 50}, {X: 51}, {X: 50, Z: 1}}, []uint32{0, 2, 1}))
	w.AddBody(physics3d.NewDynamicBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}}), physics3d.Vec3{X: 0.5, Y: 0.25, Z: 0.5}, 1))
	w.Step(impulseTestDt)
	if len(w.Save().ActiveContacts) != 1 {
		t.Fatalf("ActiveContacts() = %+v, want the box on the heightfield", w.ActiveContacts())
	}
	for _, tc := range []struct {
		name   string
		mutate func(*physics3d.WorldSnapshot)
	}{
		{"missing active contact collider", func(s *physics3d.WorldSnapshot) { s.ActiveContacts[0].HeightfieldID = hf.ID + 100 }},
		{"two active contact colliders", func(s *physics3d.WorldSnapshot) { s.ActiveContacts[0].TriMeshID = far.ID }},
		{"missing event collider", func(s *physics3d.WorldSnapshot) {
			s.ContactEvents[0].HeightfieldID, s.ContactEvents[0].VoxelID = 0, hf.ID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := w.Save()
			tc.mutate(&snap)
			if err := physics3d.NewWorld().Restore(snap); err == nil {
				t.Fatal("Restore accepted the snapshot, want an error")
			}
		})
	}
}
