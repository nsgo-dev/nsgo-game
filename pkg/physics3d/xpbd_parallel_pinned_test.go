package physics3d_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// tetherFan builds one pinned hub particle with n free particles, each tethered to the hub.
func tetherFan(n int) *physics3d.SoftWorld {
	sw := physics3d.NewSoftWorld()
	hub := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 2}, InvMass: 0, Radius: 0.02})
	for i := range n {
		p := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: float32(i) * 0.1, Y: 1}, InvMass: 1, Radius: 0.02})
		sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: hub, B: p, RestLength: 1, MaxOnly: true})
	}
	return sw
}

func TestColorDistanceConstraintsSkipPinnedTethersShareOneBatch(t *testing.T) {
	sw := tetherFan(64)
	if got := len(physics3d.ColorDistanceConstraints(len(sw.Particles), sw.Distances).Batches); got != 64 {
		t.Fatalf("ColorDistanceConstraints batches = %d, want 64 (it counts the pin as shared)", got)
	}
	col := physics3d.ColorDistanceConstraintsSkipPinned(sw.Particles, sw.Distances)
	if len(col.Batches) != 1 || len(col.Order) != 64 {
		t.Fatalf("SkipPinned batches = %d, order = %d; want 1 batch of 64", len(col.Batches), len(col.Order))
	}
}

func TestColorSkipPinnedBendingAndVolumeShareOnlyPins(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	a := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{}, InvMass: 0, Radius: 0.02})
	b := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{X: 1}, InvMass: 0, Radius: 0.02})
	var bends []physics3d.BendingConstraint
	var vols []physics3d.VolumeConstraint
	for i := range 8 {
		c := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: float32(i + 1)}, InvMass: 1, Radius: 0.02})
		d := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Z: float32(i + 1)}, InvMass: 1, Radius: 0.02})
		bends = append(bends, physics3d.BendingConstraint{A: a, B: b, C: c, D: d})
		vols = append(vols, physics3d.VolumeConstraint{A: a, B: b, C: c, D: d})
	}
	if got := len(physics3d.ColorBendingConstraintsSkipPinned(sw.Particles, bends).Batches); got != 1 {
		t.Errorf("bending batches = %d, want 1", got)
	}
	if got := len(physics3d.ColorVolumeConstraintsSkipPinned(sw.Particles, vols).Batches); got != 1 {
		t.Errorf("volume batches = %d, want 1", got)
	}
	if got := len(physics3d.ColorBendingConstraints(len(sw.Particles), bends).Batches); got != 8 {
		t.Errorf("ColorBendingConstraints batches = %d, want 8", got)
	}
}

func TestColorSkipPinnedBatchesShareOnlyPinnedParticles(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	g := sw.AddCloth(physics3d.ClothConfig{Width: 2, Height: 2, Cols: 12, Rows: 12, PinTopLeft: true, PinTopRight: true})
	sw.AddSoftBox(physics3d.SoftBoxConfig{Center: physics3d.Vec3{X: 4, Y: 2}})
	for c := 0; c <= 12; c++ {
		sw.Particles[g.Index(c, 0)].Pinned = true
	}
	sw.Particles[len(sw.Particles)-1].InvMass = 0
	for r := 1; r <= 12; r++ {
		for c := 0; c <= 12; c++ {
			pin := g.Index(c/7*12, 0)
			sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: pin, B: g.Index(c, r), RestLength: 1, MaxOnly: true})
		}
	}
	check := func(name string, col physics3d.ConstraintColoring, total int, verts func(ci int) []int) {
		t.Helper()
		if len(col.Order) != total {
			t.Fatalf("%s coloring covered %d constraints, want %d", name, len(col.Order), total)
		}
		seen := make([]bool, total)
		for bi, batch := range col.Batches {
			used := make([]bool, len(sw.Particles))
			for idx := batch.Start; idx < batch.End; idx++ {
				ci := col.Order[idx]
				if seen[ci] {
					t.Fatalf("%s constraint %d appeared twice", name, ci)
				}
				seen[ci] = true
				for _, v := range verts(ci) {
					if sw.Particles[v].IsPinned() {
						continue
					}
					if used[v] {
						t.Fatalf("%s batch %d shares free particle %d on constraint %d", name, bi, v, ci)
					}
					used[v] = true
				}
			}
		}
	}
	dist := physics3d.ColorDistanceConstraintsSkipPinned(sw.Particles, sw.Distances)
	check("distance", dist, len(sw.Distances), func(ci int) []int { return []int{sw.Distances[ci].A, sw.Distances[ci].B} })
	plain := physics3d.ColorDistanceConstraints(len(sw.Particles), sw.Distances)
	if len(dist.Batches) >= len(plain.Batches) {
		t.Errorf("SkipPinned distance batches = %d, want fewer than ColorDistanceConstraints's %d", len(dist.Batches), len(plain.Batches))
	}
	check("bending", physics3d.ColorBendingConstraintsSkipPinned(sw.Particles, sw.Bendings), len(sw.Bendings), func(ci int) []int {
		c := sw.Bendings[ci]
		return []int{c.A, c.B, c.C, c.D}
	})
	check("volume", physics3d.ColorVolumeConstraintsSkipPinned(sw.Particles, sw.Volumes), len(sw.Volumes), func(ci int) []int {
		c := sw.Volumes[ci]
		return []int{c.A, c.B, c.C, c.D}
	})
}

// A pinned particle that at most one constraint touches never decides a color, so skipping it changes nothing.
func TestColorSkipPinnedUnchangedWithoutSharedPins(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	sw.AddCloth(physics3d.ClothConfig{Width: 2, Height: 2, Cols: 10, Rows: 10})
	sw.AddSoftBox(physics3d.SoftBoxConfig{Center: physics3d.Vec3{X: 4, Y: 2}})
	pin := sw.AddParticle(physics3d.Particle{Pos: physics3d.Vec3{Y: 3}, InvMass: 0, Radius: 0.02})
	sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: pin, B: 0, RestLength: 1})
	n := len(sw.Particles)
	same := func(name string, a, b physics3d.ConstraintColoring) {
		t.Helper()
		if !slices.Equal(a.Order, b.Order) || !slices.Equal(a.Batches, b.Batches) {
			t.Errorf("%s coloring changed: %d batches vs %d", name, len(a.Batches), len(b.Batches))
		}
	}
	same("distance", physics3d.ColorDistanceConstraints(n, sw.Distances), physics3d.ColorDistanceConstraintsSkipPinned(sw.Particles, sw.Distances))
	same("bending", physics3d.ColorBendingConstraints(n, sw.Bendings), physics3d.ColorBendingConstraintsSkipPinned(sw.Particles, sw.Bendings))
	same("volume", physics3d.ColorVolumeConstraints(n, sw.Volumes), physics3d.ColorVolumeConstraintsSkipPinned(sw.Particles, sw.Volumes))
}

func TestSoftWorldParallelTethersBitIdentical(t *testing.T) {
	run := func(workers int) uint64 {
		sw := physics3d.NewSoftWorld()
		sw.Workers = workers
		g := sw.AddCloth(physics3d.ClothConfig{
			Origin: physics3d.Vec3{X: -1, Y: 2, Z: -1}, Width: 2, Height: 2, Cols: 16, Rows: 16,
			StretchCompliance: 1e-5, BendCompliance: 0.05, PinTopLeft: true, PinTopRight: true,
		})
		pins := [2]int{g.Index(0, 0), g.Index(16, 0)}
		for r := 1; r <= 16; r++ {
			for c := 0; c <= 16; c++ {
				pin := pins[c/9]
				i := g.Index(c, r)
				d := sw.Particles[i].Pos.Sub(sw.Particles[pin].Pos).Len()
				sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: pin, B: i, RestLength: d, MaxOnly: true})
			}
		}
		for range 30 {
			sw.Step(time.Second / 60)
		}
		// Releasing a pin must rebuild the coloring before tethers that share it run in parallel.
		sw.UnpinParticle(pins[1])
		for range 30 {
			sw.Step(time.Second / 60)
		}
		return sw.Checksum()
	}
	want := run(1)
	for _, w := range []int{2, 4, 8} {
		if got := run(w); got != want {
			t.Fatalf("Workers=%d checksum %#016x, want Workers=1's %#016x", w, got, want)
		}
	}
}
