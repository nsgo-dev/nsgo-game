package physics3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestPass3SubstepStaticHeavyAndSnapshotParity(t *testing.T) {
	buildWorld := func() *physics3d.World {
		w := physics3d.NewWorld()
		w.Workers = 1
		floor := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 50, Y: 0.5, Z: 50}})
		w.AddBody(physics3d.NewStaticBody(floor, physics3d.Vec3{Y: -0.5}))
		prop := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
		for i := range 50 {
			w.AddBody(physics3d.NewStaticBody(prop, physics3d.Vec3{X: float32(i)*2 + 10, Y: 0.5, Z: 10}))
		}
		for r := range 4 {
			b := physics3d.NewDynamicBody(prop, physics3d.Vec3{X: 0, Y: 0.5 + float32(r)*1.0, Z: 0}, 1)
			b.Friction = 0.6
			b.StaticFriction = 0.8
			w.AddBody(b)
		}
		return w
	}

	// Compare a default world (substepFast enabled) against one with a no-op ShouldCollide hook (forces full syncAllBodies every substep):
	// every body position, rotation, velocity, and snapshot checksum must be bit-identical.
	wFast := buildWorld()
	wFull := buildWorld()
	wFull.ShouldCollide = func(_, _ *physics3d.Body) bool { return true }

	const dt = time.Second / 60
	for step := range 40 {
		wFast.Step(dt)
		wFull.Step(dt)
		if wFast.Checksum() != wFull.Checksum() {
			t.Fatalf("step %d checksum mismatch: fast=%x full=%x", step, wFast.Checksum(), wFull.Checksum())
		}
	}

	// Verify Save -> Restore preserves residualDepth tracking cleanly.
	snap := wFast.Save()
	wRestored := physics3d.NewWorld()
	if err := wRestored.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for step := range 20 {
		wFast.Step(dt)
		wRestored.Step(dt)
		if wFast.Checksum() != wRestored.Checksum() {
			t.Fatalf("post-restore step %d checksum mismatch: %x vs %x", step, wFast.Checksum(), wRestored.Checksum())
		}
	}
}
