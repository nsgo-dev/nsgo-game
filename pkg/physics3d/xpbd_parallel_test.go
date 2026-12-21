package physics3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestConstraintColoringIndependentBatches(t *testing.T) {
	sw := physics3d.NewSoftWorld()
	sw.AddCloth(physics3d.ClothConfig{
		Width: 2, Height: 2, Cols: 12, Rows: 12,
		PinTopLeft: true, PinTopRight: true,
	})
	sw.AddSoftBox(physics3d.SoftBoxConfig{
		Center: physics3d.Vec3{X: 4, Y: 2, Z: 0},
	})
	n := len(sw.Particles)

	distCol := physics3d.ColorDistanceConstraints(n, sw.Distances)
	if len(distCol.Order) != len(sw.Distances) {
		t.Fatalf("distance coloring covered %d constraints, want %d", len(distCol.Order), len(sw.Distances))
	}
	seenDist := make([]bool, len(sw.Distances))
	for bi, batch := range distCol.Batches {
		used := make([]bool, n)
		for idx := batch.Start; idx < batch.End; idx++ {
			ci := distCol.Order[idx]
			if seenDist[ci] {
				t.Fatalf("distance constraint %d appeared twice", ci)
			}
			seenDist[ci] = true
			c := sw.Distances[ci]
			if used[c.A] || used[c.B] {
				t.Fatalf("distance batch %d shares particle on constraint %d (%d, %d)", bi, ci, c.A, c.B)
			}
			used[c.A] = true
			used[c.B] = true
		}
	}

	bendCol := physics3d.ColorBendingConstraints(n, sw.Bendings)
	if len(bendCol.Order) != len(sw.Bendings) {
		t.Fatalf("bending coloring covered %d constraints, want %d", len(bendCol.Order), len(sw.Bendings))
	}
	seenBend := make([]bool, len(sw.Bendings))
	for bi, batch := range bendCol.Batches {
		used := make([]bool, n)
		for idx := batch.Start; idx < batch.End; idx++ {
			ci := bendCol.Order[idx]
			if seenBend[ci] {
				t.Fatalf("bending constraint %d appeared twice", ci)
			}
			seenBend[ci] = true
			c := sw.Bendings[ci]
			for _, v := range [4]int{c.A, c.B, c.C, c.D} {
				if used[v] {
					t.Fatalf("bending batch %d shares particle %d on constraint %d", bi, v, ci)
				}
			}
			for _, v := range [4]int{c.A, c.B, c.C, c.D} {
				used[v] = true
			}
		}
	}

	volCol := physics3d.ColorVolumeConstraints(n, sw.Volumes)
	if len(volCol.Order) != len(sw.Volumes) {
		t.Fatalf("volume coloring covered %d constraints, want %d", len(volCol.Order), len(sw.Volumes))
	}
	seenVol := make([]bool, len(sw.Volumes))
	for bi, batch := range volCol.Batches {
		used := make([]bool, n)
		for idx := batch.Start; idx < batch.End; idx++ {
			ci := volCol.Order[idx]
			if seenVol[ci] {
				t.Fatalf("volume constraint %d appeared twice", ci)
			}
			seenVol[ci] = true
			c := sw.Volumes[ci]
			for _, v := range [4]int{c.A, c.B, c.C, c.D} {
				if used[v] {
					t.Fatalf("volume batch %d shares particle %d on constraint %d", bi, v, ci)
				}
			}
			for _, v := range [4]int{c.A, c.B, c.C, c.D} {
				used[v] = true
			}
		}
	}
}

func TestSoftWorldParallelBitIdentical(t *testing.T) {
	type result struct {
		checksum  uint64
		particles []physics3d.Particle
		normals   []physics3d.Vec3
		crate     physics3d.Body
	}
	run := func(workers int) result {
		world := physics3d.NewWorld()
		world.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
			physics3d.Vec3{Y: -0.5},
		))
		world.AddBody(physics3d.NewStaticBody(
			physics3d.SphereShape(physics3d.Sphere{Radius: 0.9}),
			physics3d.Vec3{X: 0, Y: 1.0, Z: 0},
		))
		crate := world.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}}),
			physics3d.Vec3{X: 4.0, Y: 3.8, Z: 0},
			4.0,
		))

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Workers = workers
		sw.Wind = physics3d.Vec3{X: 0.6, Z: -0.3}
		sw.Damping = 0.04

		cloth := sw.AddCloth(physics3d.ClothConfig{
			Origin:            physics3d.Vec3{X: -1.1, Y: 2.2, Z: -1.1},
			Width:             2.2,
			Height:            2.2,
			Cols:              14,
			Rows:              14,
			TotalMass:         1.2,
			ParticleRadius:    0.04,
			StretchCompliance: 1e-5,
			BendCompliance:    0.05,
			PinTopLeft:        true,
			PinTopRight:       true,
			Friction:          0.35,
		})
		sw.AddSoftBox(physics3d.SoftBoxConfig{
			Center:           physics3d.Vec3{X: -2.5, Y: 1.8, Z: 0.4},
			HalfExtents:      physics3d.Vec3{X: 0.35, Y: 0.35, Z: 0.35},
			TotalMass:        1.5,
			ParticleRadius:   0.04,
			EdgeCompliance:   1e-4,
			VolumeCompliance: 1e-5,
			Restitution:      0.35,
		})
		rope := sw.AddRope(physics3d.RopeConfig{
			Start:          physics3d.Vec3{X: 2.5, Y: 4.0, Z: 0},
			End:            physics3d.Vec3{X: 4.0, Y: 4.0, Z: 0},
			Segments:       10,
			TotalMass:      0.3,
			ParticleRadius: 0.03,
			Compliance:     0,
			PinStart:       true,
		})
		sw.AttachBody(rope[len(rope)-1], crate, physics3d.Vec3{Y: 0.2}, 0)

		const dt = time.Second / 60
		for range 45 {
			world.Step(dt)
			sw.Step(dt)
		}

		// Mutate topology mid-run to verify color cache invalidation stays identical across workers.
		sw.AddSoftBox(physics3d.SoftBoxConfig{
			Center:      physics3d.Vec3{X: 2.5, Y: 1.5, Z: 1.5},
			HalfExtents: physics3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
		})
		for range 15 {
			world.Step(dt)
			sw.Step(dt)
		}

		normals := sw.ComputeVertexNormals(cloth.Triangles(), nil)
		return result{
			checksum:  sw.Checksum(),
			particles: append([]physics3d.Particle(nil), sw.Particles...),
			normals:   normals,
			crate:     *crate,
		}
	}

	r1 := run(1)
	for _, w := range []int{2, 4, 8} {
		rw := run(w)
		if r1.checksum != rw.checksum {
			t.Fatalf("SoftWorld checksum mismatch: Workers=1 -> %#016x, Workers=%d -> %#016x", r1.checksum, w, rw.checksum)
		}
		if len(r1.particles) != len(rw.particles) {
			t.Fatalf("particle count mismatch: %d vs %d", len(r1.particles), len(rw.particles))
		}
		for i := range r1.particles {
			a, b := r1.particles[i], rw.particles[i]
			if math.Float32bits(a.Pos.X) != math.Float32bits(b.Pos.X) ||
				math.Float32bits(a.Pos.Y) != math.Float32bits(b.Pos.Y) ||
				math.Float32bits(a.Pos.Z) != math.Float32bits(b.Pos.Z) ||
				math.Float32bits(a.Vel.X) != math.Float32bits(b.Vel.X) ||
				math.Float32bits(a.Vel.Y) != math.Float32bits(b.Vel.Y) ||
				math.Float32bits(a.Vel.Z) != math.Float32bits(b.Vel.Z) {
				t.Fatalf("Workers=%d particle %d diverged: %+v vs %+v", w, i, a, b)
			}
		}
		if len(r1.normals) != len(rw.normals) {
			t.Fatalf("normal count mismatch: %d vs %d", len(r1.normals), len(rw.normals))
		}
		for i := range r1.normals {
			a, b := r1.normals[i], rw.normals[i]
			if math.Float32bits(a.X) != math.Float32bits(b.X) ||
				math.Float32bits(a.Y) != math.Float32bits(b.Y) ||
				math.Float32bits(a.Z) != math.Float32bits(b.Z) {
				t.Fatalf("Workers=%d normal %d diverged: %+v vs %+v", w, i, a, b)
			}
		}
		if math.Float32bits(r1.crate.Pos.X) != math.Float32bits(rw.crate.Pos.X) ||
			math.Float32bits(r1.crate.Pos.Y) != math.Float32bits(rw.crate.Pos.Y) ||
			math.Float32bits(r1.crate.Pos.Z) != math.Float32bits(rw.crate.Pos.Z) ||
			math.Float32bits(r1.crate.Rot.W) != math.Float32bits(rw.crate.Rot.W) {
			t.Fatalf("Workers=%d attached crate diverged: %+v vs %+v", w, r1.crate, rw.crate)
		}
	}
}

func TestSoftWorldParallelMultiAttachmentAndMeshHeightfield(t *testing.T) {
	run := func(workers int) (uint64, physics3d.Body) {
		world := physics3d.NewWorld()
		// Static triangle mesh ramp under the cloth.
		ramp := physics3d.NewTriMeshCollider(
			[]physics3d.Vec3{
				{X: -3, Y: 0.2, Z: -3},
				{X: 3, Y: 0.2, Z: -3},
				{X: 3, Y: 0.8, Z: 3},
				{X: -3, Y: 0.8, Z: 3},
			},
			[]uint32{0, 2, 1, 0, 3, 2},
		)
		world.AddTriMesh(ramp)

		// Static heightfield beside the ramp.
		heights := make([]float32, 5*5)
		for rz := range 5 {
			for cx := range 5 {
				heights[rz*5+cx] = 0.1 * float32(cx+rz)
			}
		}
		hf := physics3d.NewHeightfieldCollider(5, 5, 0.8, physics3d.Vec3{X: 3.5, Y: 0, Z: -1.6}, heights)
		world.AddHeightfield(hf)

		// Single dynamic rigid body with MULTIPLE cloth/rope particles attached to it.
		bar := world.AddBody(physics3d.NewDynamicBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1.0, Y: 0.12, Z: 0.12}}),
			physics3d.Vec3{X: 0, Y: 1.6, Z: 0},
			3.0,
		))

		sw := physics3d.NewSoftWorld()
		sw.World = world
		sw.Workers = workers
		sw.Damping = 0.03

		cloth := sw.AddCloth(physics3d.ClothConfig{
			Origin:         physics3d.Vec3{X: -1.0, Y: 2.6, Z: -0.6},
			Width:          2.0,
			Height:         1.2,
			Cols:           8,
			Rows:           6,
			TotalMass:      1.0,
			ParticleRadius: 0.04,
			PinTopLeft:     true,
			PinTopRight:    true,
			Friction:       0.4,
		})
		// Attach 4 bottom-edge particles to the SAME dynamic body at distinct local offsets.
		for _, col := range []int{0, 2, 5, 8} {
			lx := -1.0 + 2.0*float32(col)/8.0
			sw.AttachBody(cloth.Index(col, cloth.Rows), bar, physics3d.Vec3{X: lx, Y: 0.12}, 0)
		}
		// Soft box dropping onto the heightfield.
		sw.AddSoftBox(physics3d.SoftBoxConfig{
			Center:      physics3d.Vec3{X: 5.0, Y: 1.8, Z: 0},
			HalfExtents: physics3d.Vec3{X: 0.3, Y: 0.3, Z: 0.3},
		})

		const dt = time.Second / 60
		for range 40 {
			world.Step(dt)
			sw.Step(dt)
		}
		return sw.Checksum(), *bar
	}

	c1, b1 := run(1)
	for _, w := range []int{2, 4, 8} {
		cw, bw := run(w)
		if c1 != cw {
			t.Fatalf("multi-attach/mesh/hf checksum mismatch: Workers=1 -> %#016x, Workers=%d -> %#016x", c1, w, cw)
		}
		if math.Float32bits(b1.Pos.X) != math.Float32bits(bw.Pos.X) ||
			math.Float32bits(b1.Pos.Y) != math.Float32bits(bw.Pos.Y) ||
			math.Float32bits(b1.Pos.Z) != math.Float32bits(bw.Pos.Z) ||
			math.Float32bits(b1.Rot.W) != math.Float32bits(bw.Rot.W) {
			t.Fatalf("Workers=%d shared dynamic body diverged: %+v vs %+v", w, b1, bw)
		}
	}
}

func BenchmarkSoftWorldClothParallel(b *testing.B) {
	for _, workers := range []int{1, 4} {
		name := "Workers=1"
		if workers == 4 {
			name = "Workers=4"
		}
		b.Run(name, func(b *testing.B) {
			sw := physics3d.NewSoftWorld()
			sw.Workers = workers
			sw.Wind = physics3d.Vec3{X: 0.4, Z: 0.2}
			sw.AddCloth(physics3d.ClothConfig{
				Width: 3.2, Height: 3.2, Cols: 32, Rows: 32,
				PinTopLeft: true, PinTopRight: true,
			})
			b.ResetTimer()
			for b.Loop() {
				sw.Step(time.Second / 60)
			}
		})
	}
}
