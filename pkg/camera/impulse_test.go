package camera_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestImpulseDeterminismStackingAndDecay(t *testing.T) {
	run := func() ([]math3d.Vec3, int) {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
		d := camera.NewDirector3D(cam)
		d.Add(camera.NewFixed3D("base", math3d.Vec3{Z: 5}, math3d.QuatIdentity()), 1)
		d.Snap()

		src := &camera.ImpulseSource{
			Seed: 99,
			Profile: camera.ImpulseProfile{
				PositionAmplitude: math3d.Vec3{X: 1, Y: 1, Z: 0},
				RotationAmplitude: math3d.Vec3{Z: 0.1},
				Frequency:         15,
				Decay:             2, // strength 1 decays to 0 in 500ms
			},
		}
		d.Impulse(src, 0.5)
		d.Step(50 * time.Millisecond)
		oneHit := d.ImpulseOffset3D()

		// Second simultaneous hit stacks additively.
		d.Impulse(src, 0.5)
		d.Step(50 * time.Millisecond)
		twoHits := d.ImpulseOffset3D()

		for range 30 {
			d.Step(50 * time.Millisecond)
		}
		return []math3d.Vec3{oneHit, twoHits, d.ImpulseOffset3D()}, d.ActiveImpulses()
	}

	a, remA := run()
	b, remB := run()
	if remA != 0 || remB != 0 {
		t.Fatalf("expected all impulses decayed to 0, got %d / %d", remA, remB)
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("step %d non-deterministic: %v != %v", i, a[i], b[i])
		}
	}
	if a[0].Len() == 0 {
		t.Fatal("expected non-zero first hit shake")
	}
	if a[2] != (math3d.Vec3{}) {
		t.Fatalf("expected decayed offset == 0, got %v", a[2])
	}

	// Verify additive stacking: two simultaneous hits produce greater or equal displacement than one alone at same t.
	cam1 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	cam2 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d1 := camera.NewDirector3D(cam1)
	d2 := camera.NewDirector3D(cam2)
	src := &camera.ImpulseSource{Seed: 7, Profile: camera.DefaultImpulseProfile()}
	d1.Impulse(src, 0.4)
	d2.Impulse(src, 0.4)
	d2.Impulse(src, 0.4)
	d1.Step(20 * time.Millisecond)
	d2.Step(20 * time.Millisecond)
	if !approxVec3(d2.ImpulseOffset3D(), d1.ImpulseOffset3D().Scale(2), 1e-5) {
		t.Fatalf("additive double hit = %v, want 2x single hit %v", d2.ImpulseOffset3D(), d1.ImpulseOffset3D().Scale(2))
	}
}

func TestImpulseSpatialAttenuation(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.Add(camera.NewFixed3D("base", math3d.Vec3{}, math3d.QuatIdentity()), 1)
	d.Snap()

	far := &camera.ImpulseSource{
		Seed:        1,
		Position:    math3d.Vec3{X: 25},
		HasPosition: true,
		MaxDistance: 20,
	}
	d.Impulse(far, 1)
	if d.ActiveImpulses() != 0 {
		t.Fatalf("impulse beyond MaxDistance should be culled, got %d", d.ActiveImpulses())
	}

	near := &camera.ImpulseSource{
		Seed:        1,
		Position:    math3d.Vec3{X: 10},
		HasPosition: true,
		MaxDistance: 20,
	}
	d.Impulse(near, 1)
	if d.ActiveImpulses() != 1 {
		t.Fatalf("impulse within MaxDistance should activate, got %d", d.ActiveImpulses())
	}
}

func TestSampleImpulseMatchesDirectorImpulse(t *testing.T) {
	profile := camera.ImpulseProfile{
		PositionAmplitude: math3d.Vec3{X: 1, Y: 0.5, Z: 0.25},
		RotationAmplitude: math3d.Vec3{X: 0.05, Y: 0.1, Z: 0.2},
		Frequency:         15,
		Decay:             2,
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	d.Add(camera.NewFixed3D("base", math3d.Vec3{Z: 5}, math3d.QuatIdentity()), 1)
	d.Snap()
	d.Impulse(&camera.ImpulseSource{Seed: 99, Profile: profile}, 0.5)
	d.Step(50 * time.Millisecond)

	// After one 50ms step the Director's impulse has elapsed 0.05s and power 0.5 - 2*0.05.
	pos, rot := camera.SampleImpulse(profile, 99, 0.05, 0.5-2*0.05, 1)
	if pos == (math3d.Vec3{}) || rot == (math3d.Vec3{}) {
		t.Fatalf("SampleImpulse returned no shake: %v %v", pos, rot)
	}
	if got := d.ImpulseOffset3D(); got != pos {
		t.Fatalf("Director position offset %v, SampleImpulse %v", got, pos)
	}
	if got := d.ImpulseRotation3D(); got != rot {
		t.Fatalf("Director rotation offset %v, SampleImpulse %v", got, rot)
	}

	again, _ := camera.SampleImpulse(profile, 99, 0.05, 0.4, 1)
	if again != pos {
		t.Fatalf("SampleImpulse is not deterministic: %v vs %v", again, pos)
	}
	if other, _ := camera.SampleImpulse(profile, 100, 0.05, 0.4, 1); other == pos {
		t.Fatalf("seed 100 gives the same offset as seed 99: %v", other)
	}
	for _, tc := range []struct{ power, scale float64 }{{0, 1}, {-1, 1}, {0.4, 0}, {0.4, -1}} {
		if p, r := camera.SampleImpulse(profile, 99, 0.05, tc.power, tc.scale); p != (math3d.Vec3{}) || r != (math3d.Vec3{}) {
			t.Fatalf("power %v scale %v: offset %v %v, want zero", tc.power, tc.scale, p, r)
		}
	}
}
