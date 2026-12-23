package gpuxpbd

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestNewGPUSoftSimTethersToOnePinShareOneBatch(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	defer sr.Close()
	sw := physics3d.NewSoftWorld()
	hub := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 2}, InvMass: 1, Radius: 0.02, Pinned: true})
	for i := range 32 {
		p := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: float32(i) * 0.1, Y: 1}, InvMass: 1, Radius: 0.02})
		sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: hub, B: p, RestLength: 1, MaxOnly: true})
	}
	s, err := NewGPUSoftSim(nil, sr.Device(), sw, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.UsesGPU() {
		t.Fatal("software renderer expected to run the compute path")
	}
	if got := len(s.distBatches); got != 1 {
		t.Fatalf("distance batches = %d, want 1", got)
	}
}
