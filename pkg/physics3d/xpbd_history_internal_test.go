package physics3d

import (
	"testing"
	"time"
)

func TestSoftWorldBodyHistoryTracksOnlyLiveBodies(t *testing.T) {
	w := NewWorld()
	w.Gravity = Vec3{}
	var bodies []*Body
	for i := range 4 {
		bodies = append(bodies, w.AddBody(NewDynamicBody(SphereShape(Sphere{Radius: 0.5}), Vec3{X: float32(i) * 10}, 1)))
	}
	sw := NewSoftWorld()
	sw.World = w
	sw.AddParticle(Particle{Pos: Vec3{Y: 50}, InvMass: 1})

	const dt = time.Second / 60
	sw.Step(dt)
	if len(sw.bodyHistory) != len(bodies) {
		t.Fatalf("history holds %d bodies, want %d", len(sw.bodyHistory), len(bodies))
	}

	w.RemoveBody(bodies[1].ID)
	w.RemoveBody(bodies[3].ID)
	sw.Step(dt)
	if len(sw.bodyHistory) != 2 {
		t.Fatalf("history holds %d bodies after removing two, want 2", len(sw.bodyHistory))
	}
	for _, b := range []*Body{bodies[0], bodies[2]} {
		if _, ok := sw.findBodyHistory(b); !ok {
			t.Fatalf("history lost live body %d", b.ID)
		}
	}
	for _, b := range []*Body{bodies[1], bodies[3]} {
		if _, ok := sw.findBodyHistory(b); ok {
			t.Fatalf("history still references removed body %d", b.ID)
		}
	}

	sw.ClearBodyHistory()
	if len(sw.bodyHistory) != 0 {
		t.Fatalf("ClearBodyHistory left %d entries", len(sw.bodyHistory))
	}
}
