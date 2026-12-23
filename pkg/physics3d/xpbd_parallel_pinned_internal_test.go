package physics3d

import (
	"testing"
	"time"
)

func TestSoftWorldColoringRebuildsWhenPinReleased(t *testing.T) {
	sw := NewSoftWorld()
	sw.Workers = 1
	hub := sw.AddParticle(Particle{Pos: Vec3{Y: 2}, InvMass: 1, Radius: 0.02, Pinned: true})
	for i := range 16 {
		p := sw.AddParticle(Particle{Pos: Vec3{X: float32(i) * 0.1, Y: 1}, InvMass: 1, Radius: 0.02})
		sw.Distances = append(sw.Distances, DistanceConstraint{A: hub, B: p, RestLength: 1, MaxOnly: true})
	}
	sw.Step(time.Second / 60)
	if got := len(sw.colorCache.dist.Batches); got != 1 {
		t.Fatalf("pinned hub: %d distance batches, want 1", got)
	}
	sw.UnpinParticle(hub)
	sw.Step(time.Second / 60)
	if got := len(sw.colorCache.dist.Batches); got != 16 {
		t.Fatalf("released hub: %d distance batches, want 16", got)
	}
}
