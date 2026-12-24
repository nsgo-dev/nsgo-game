package gpuxpbd_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/gpuxpbd"
	"github.com/nsgo-dev/nsgo/gpu"
)

// These tests step the GPU path (on the software renderer) and a SoftWorld given the same inputs side by side and bound the largest particle gap between them. The SoftWorld uses Workers = 1, so it solves the same graph-colored batches in the same order as the GPU, and what remains is float32 against float64 arithmetic plus, for meshes, the order in which a particle meets several triangles. Each test also checks that its feature moves the cloth by many times the tolerance, so a GPU path that ignored it would fail.
const (
	// motionTol bounds the gap, in metres, for wind, damping and pins on a 2 m cloth after 30 to 60 steps.
	motionTol = 1e-3
	// meshTol bounds it for a cloth draped over a mesh, where a particle touching two triangles at once meets them in grid order on the GPU and in BVH order in SoftWorld.
	meshTol = 1e-2
	// fallbackTol bounds the gap between the CPU fallback and the SoftWorld, which run the same float64 solver.
	fallbackTol = 1e-5
	parityDt    = time.Second / 60
)

type gpuRun struct {
	t   *testing.T
	sr  *gpu.SoftwareRenderer
	sim *gpuxpbd.GPUSoftSim
}

func newGPURun(t *testing.T, sw *physics3d.SoftWorld, opts gpuxpbd.Options) *gpuRun {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(func() { sr.Close() })
	sim, err := gpuxpbd.NewGPUSoftSim(nil, sr.Device(), sw, opts)
	if err != nil {
		t.Fatalf("NewGPUSoftSim: %v", err)
	}
	t.Cleanup(func() { _ = sim.Close() })
	if !sim.UsesGPU() {
		t.Fatal("expected the GPU compute path")
	}
	return &gpuRun{t: t, sr: sr, sim: sim}
}

func (r *gpuRun) step() {
	r.t.Helper()
	enc := r.sr.Device().BeginEncoder()
	if err := r.sim.Step(enc, parityDt); err != nil {
		r.t.Fatalf("Step: %v", err)
	}
	r.sr.Device().Submit(enc.Finish())
}

func (r *gpuRun) positions() []physics3d.Vec3 {
	r.t.Helper()
	return vertexPositions(readBufferSync(r.t, r.sr, r.sim.VertexBuffer()))
}

func newFallback(t *testing.T, sw *physics3d.SoftWorld, opts gpuxpbd.Options) *gpuxpbd.GPUSoftSim {
	t.Helper()
	sim, err := gpuxpbd.NewGPUSoftSim(nil, nil, sw, opts)
	if err != nil {
		t.Fatalf("NewGPUSoftSim(nil): %v", err)
	}
	t.Cleanup(func() { _ = sim.Close() })
	return sim
}

func stepFallback(t *testing.T, sim *gpuxpbd.GPUSoftSim) {
	t.Helper()
	if err := sim.Step(nil, parityDt); err != nil {
		t.Fatalf("fallback Step: %v", err)
	}
}

func vertexPositions(buf []byte) []physics3d.Vec3 {
	out := make([]physics3d.Vec3, len(buf)/gpuxpbd.VertexStride)
	for i := range out {
		out[i], _, _, _ = readVertex(buf, i)
	}
	return out
}

func softPositions(sw *physics3d.SoftWorld) []physics3d.Vec3 {
	out := make([]physics3d.Vec3, len(sw.Particles))
	for i := range sw.Particles {
		out[i] = sw.Particles[i].Pos
	}
	return out
}

func maxGap(t *testing.T, a, b []physics3d.Vec3) float32 {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("position counts differ: %d and %d", len(a), len(b))
	}
	var gap float32
	for i := range a {
		d := a[i].Dist(b[i])
		if math.IsNaN(float64(d)) {
			t.Fatalf("particle %d is NaN: %+v vs %+v", i, a[i], b[i])
		}
		gap = max(gap, d)
	}
	return gap
}

func checkGap(t *testing.T, what string, got, want []physics3d.Vec3, tol float32) {
	t.Helper()
	gap := maxGap(t, got, want)
	t.Logf("%s: max gap %.3g m", what, gap)
	if !(gap <= tol) {
		t.Fatalf("%s: max gap %.4g m exceeds %.4g m", what, gap, tol)
	}
}

func checkEffect(t *testing.T, what string, with, without []physics3d.Vec3, tol float32) {
	t.Helper()
	effect := maxGap(t, with, without)
	t.Logf("%s: moves the cloth by %.3g m", what, effect)
	if !(effect >= 20*tol) {
		t.Fatalf("%s moves the cloth only %.4g m; the fixture no longer exercises it", what, effect)
	}
}

func parityCloth(cols, rows int) (*physics3d.SoftWorld, physics3d.ClothGrid) {
	sw, grid := buildTestCloth(cols, rows)
	sw.Workers = 1
	return sw, grid
}

func TestGPUSoftSimParticleWindMatchesSoftWorld(t *testing.T) {
	const cols, rows = 6, 6
	build := func() *physics3d.SoftWorld {
		sw, grid := parityCloth(cols, rows)
		for r := 0; r <= rows; r++ {
			for c := 0; c <= cols; c++ {
				p := &sw.Particles[grid.Index(c, r)]
				p.Wind = physics3d.Vec3{X: 6 * float32(c) / cols, Z: -5 * float32(r) / rows}
				if (c+r)%2 == 0 {
					p.Damping = 0.8
				}
			}
		}
		return sw
	}
	ref := build()
	calm, grid := parityCloth(cols, rows)
	opts := gpuxpbd.Options{Triangles: grid.Triangles()}
	g := newGPURun(t, build(), opts)
	fb := newFallback(t, build(), opts)

	for range 20 {
		ref.Step(parityDt)
		calm.Step(parityDt)
		g.step()
		stepFallback(t, fb)
	}
	checkGap(t, "GPU, initial Particle.Wind and Damping", g.positions(), softPositions(ref), motionTol)
	checkGap(t, "fallback, initial Particle.Wind and Damping", vertexPositions(fb.CPUVertices()), softPositions(ref), fallbackTol)
	checkEffect(t, "per-particle wind and damping", softPositions(ref), softPositions(calm), motionTol)

	// A gust that varies across the cloth, changed every step.
	gust := make([]physics3d.Vec3, len(ref.Particles))
	for step := range 30 {
		for i := range gust {
			phase := float64(step)*0.3 + float64(i)*0.7
			gust[i] = physics3d.Vec3{X: float32(4 * math.Sin(phase)), Y: 1, Z: float32(3 * math.Cos(phase))}
			ref.Particles[i].Wind = gust[i]
		}
		if err := g.sim.SetParticleWind(gust); err != nil {
			t.Fatalf("SetParticleWind: %v", err)
		}
		if err := fb.SetParticleWind(gust); err != nil {
			t.Fatalf("fallback SetParticleWind: %v", err)
		}
		ref.Step(parityDt)
		calm.Step(parityDt)
		g.step()
		stepFallback(t, fb)
	}
	checkGap(t, "GPU, SetParticleWind gusts", g.positions(), softPositions(ref), motionTol)
	checkGap(t, "fallback, SetParticleWind gusts", vertexPositions(fb.CPUVertices()), softPositions(ref), fallbackTol)

	// Clearing the wind leaves the per-particle damping in place.
	for i := range ref.Particles {
		ref.Particles[i].Wind = physics3d.Vec3{}
	}
	if err := g.sim.SetParticleWind(nil); err != nil {
		t.Fatalf("SetParticleWind(nil): %v", err)
	}
	for range 10 {
		ref.Step(parityDt)
		g.step()
	}
	checkGap(t, "GPU, wind cleared", g.positions(), softPositions(ref), motionTol)

	if err := g.sim.SetParticleWind(make([]physics3d.Vec3, 3)); !errors.Is(err, gpuxpbd.ErrInvalidConfig) {
		t.Fatalf("SetParticleWind with 3 values = %v, want ErrInvalidConfig", err)
	}
	bad := make([]physics3d.Vec3, len(ref.Particles))
	bad[4].Y = float32(math.NaN())
	if err := g.sim.SetParticleWind(bad); !errors.Is(err, gpuxpbd.ErrInvalidConfig) {
		t.Fatalf("SetParticleWind with NaN = %v, want ErrInvalidConfig", err)
	}
}

func TestGPUSoftSimPinnedPositionsMatchSoftWorld(t *testing.T) {
	const cols, rows = 6, 6
	ref, grid := parityCloth(cols, rows)
	still, _ := parityCloth(cols, rows)
	tl, tr := grid.Index(0, 0), grid.Index(cols, 0)
	tl0, tr0 := ref.Particles[tl].Pos, ref.Particles[tr].Pos
	aTL := ref.AddAnchor(tl, tl0, physics3d.Vec3{}, -1)
	aTR := ref.AddAnchor(tr, tr0, physics3d.Vec3{}, -1)
	ref.SnapAnchors()

	gsw, _ := parityCloth(cols, rows)
	opts := gpuxpbd.Options{Triangles: grid.Triangles()}
	g := newGPURun(t, gsw, opts)
	fsw, _ := parityCloth(cols, rows)
	fb := newFallback(t, fsw, opts)
	// A far plane sends this fallback through its one-substep collider loop without touching the cloth.
	csw, _ := parityCloth(cols, rows)
	fbc := newFallback(t, csw, gpuxpbd.Options{Triangles: grid.Triangles(), PlaneColliders: []gpuxpbd.PlaneCollider{{Normal: physics3d.Vec3{Y: 1}, Offset: -100}}})

	pins := []int{tl, tr}
	var want [2]physics3d.Vec3
	want[0], want[1] = tl0, tr0
	for step := 1; step <= 45; step++ {
		// Every seventh step gives no new targets, so the pins must hold.
		if step%7 != 0 {
			phase := float64(step) * 0.15
			want[0] = tl0.Add(physics3d.Vec3{X: float32(0.4 * math.Sin(phase)), Y: float32(0.3 * (1 - math.Cos(phase))), Z: float32(0.3 * math.Sin(phase/2))})
			want[1] = tr0.Add(physics3d.Vec3{X: float32(0.2 * math.Sin(phase)), Y: float32(-0.2 * math.Sin(phase)), Z: float32(0.5 * math.Sin(phase/3))})
			ref.Anchors[aTL].Anchor, ref.Anchors[aTR].Anchor = want[0], want[1]
			for _, sim := range []*gpuxpbd.GPUSoftSim{g.sim, fb, fbc} {
				if err := sim.SetPinnedPositions(pins, want[:]); err != nil {
					t.Fatalf("SetPinnedPositions: %v", err)
				}
			}
		}
		ref.Step(parityDt)
		still.Step(parityDt)
		g.step()
		stepFallback(t, fb)
		stepFallback(t, fbc)
		if step%5 == 0 || step%7 == 0 {
			got := g.positions()
			for k, i := range pins {
				if got[i] != want[k] {
					t.Fatalf("step %d: GPU pin %d at %+v, want %+v", step, i, got[i], want[k])
				}
			}
		}
	}
	checkGap(t, "GPU, moving pins", g.positions(), softPositions(ref), motionTol)
	checkGap(t, "fallback, moving pins", vertexPositions(fb.CPUVertices()), softPositions(ref), fallbackTol)
	checkGap(t, "fallback with colliders, moving pins", vertexPositions(fbc.CPUVertices()), softPositions(ref), 1e-3)
	checkEffect(t, "moving pins", softPositions(ref), softPositions(still), motionTol)

	// The last occurrence of a repeated index wins.
	target := tl0.Add(physics3d.Vec3{Y: 0.1})
	if err := g.sim.SetPinnedPositions([]int{tl, tl}, []physics3d.Vec3{{}, target}); err != nil {
		t.Fatalf("SetPinnedPositions with a repeated index: %v", err)
	}
	g.step()
	if got := g.positions()[tl]; got != target {
		t.Fatalf("repeated index: pin at %+v, want the last position %+v", got, target)
	}

	free := grid.Index(2, 3)
	for name, call := range map[string]func() error{
		"free particle":   func() error { return g.sim.SetPinnedPositions([]int{free}, []physics3d.Vec3{{}}) },
		"out of range":    func() error { return g.sim.SetPinnedPositions([]int{len(ref.Particles)}, []physics3d.Vec3{{}}) },
		"length mismatch": func() error { return g.sim.SetPinnedPositions([]int{tl, tr}, []physics3d.Vec3{{}}) },
		"NaN position":    func() error { return g.sim.SetPinnedPositions([]int{tl}, []physics3d.Vec3{{X: float32(math.NaN())}}) },
		"fallback free":   func() error { return fb.SetPinnedPositions([]int{free}, []physics3d.Vec3{{}}) },
	} {
		if err := call(); !errors.Is(err, gpuxpbd.ErrInvalidConfig) {
			t.Fatalf("%s: SetPinnedPositions = %v, want ErrInvalidConfig", name, err)
		}
	}
	// A rejected call changes nothing: the pin from the repeated-index call holds.
	_ = g.sim.SetPinnedPositions([]int{tl, free}, []physics3d.Vec3{{}, {}})
	g.step()
	if got := g.positions()[tl]; got != target {
		t.Fatalf("after a rejected call the pin moved to %+v, want %+v", got, target)
	}
}

// boxMesh returns a closed box with outward-facing triangles.
func boxMesh(center, half physics3d.Vec3) ([]physics3d.Vec3, []uint32) {
	verts := make([]physics3d.Vec3, 0, 8)
	for i := range 8 {
		v := center
		if i&1 != 0 {
			v.X += half.X
		} else {
			v.X -= half.X
		}
		if i&2 != 0 {
			v.Y += half.Y
		} else {
			v.Y -= half.Y
		}
		if i&4 != 0 {
			v.Z += half.Z
		} else {
			v.Z -= half.Z
		}
		verts = append(verts, v)
	}
	idx := []uint32{
		0, 2, 3, 0, 3, 1, // -Z
		4, 5, 7, 4, 7, 6, // +Z
		0, 4, 6, 0, 6, 2, // -X
		1, 3, 7, 1, 7, 5, // +X
		0, 1, 5, 0, 5, 4, // -Y
		2, 6, 7, 2, 7, 3, // +Y
	}
	return verts, idx
}

func drapeCloth() (*physics3d.SoftWorld, physics3d.ClothGrid) {
	sw := physics3d.NewSoftWorld()
	sw.Damping = 0.04
	sw.Substeps = 4
	sw.Iterations = 4
	sw.Workers = 1
	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: -1, Y: 2.2, Z: -1},
		Width:             2,
		Height:            2,
		Cols:              8,
		Rows:              8,
		TotalMass:         1.0,
		ParticleRadius:    0.04,
		StretchCompliance: 1e-5,
		BendCompliance:    0.5,
		Friction:          0.6,
	})
	return sw, grid
}

func TestGPUSoftSimMeshColliderMatchesSoftWorld(t *testing.T) {
	center, half := physics3d.Vec3{Y: 1.2}, physics3d.Vec3{X: 0.5, Y: 0.3, Z: 0.5}
	verts, idx := boxMesh(center, half)
	tm := physics3d.NewTriMeshCollider(verts, idx)
	tm.Friction = 0.5

	ref, grid := drapeCloth()
	ref.World = physics3d.NewWorld()
	ref.World.AddTriMesh(tm)
	falling, _ := drapeCloth()
	opts := gpuxpbd.Options{Triangles: grid.Triangles(), MeshColliders: []*physics3d.TriMeshCollider{tm}}
	gsw, _ := drapeCloth()
	g := newGPURun(t, gsw, opts)
	fsw, _ := drapeCloth()
	fb := newFallback(t, fsw, opts)

	for range 45 {
		ref.Step(parityDt)
		falling.Step(parityDt)
		g.step()
		stepFallback(t, fb)
	}
	got := g.positions()
	checkGap(t, "GPU, draped over a mesh", got, softPositions(ref), meshTol)
	checkGap(t, "fallback, draped over a mesh", vertexPositions(fb.CPUVertices()), softPositions(ref), fallbackTol)
	checkEffect(t, "mesh collider", softPositions(ref), softPositions(falling), meshTol)
	top := center.Y + half.Y
	for i, p := range got {
		if !(math.Abs(float64(p.X)) >= float64(half.X)) && !(math.Abs(float64(p.Z)) >= float64(half.Z)) && !(p.Y >= top+0.04-0.01) {
			t.Fatalf("particle %d at %+v sank into the box top at y=%.2f", i, p, top)
		}
	}

	// Animate the mesh, rising and sliding a little each step: UpdateVertices moves it for the SoftWorld, SetMeshColliders for GPUSoftSim.
	moved := make([]physics3d.Vec3, len(verts))
	for step := 1; step <= 15; step++ {
		for i, v := range verts {
			moved[i] = v.Add(physics3d.Vec3{X: 0.006 * float32(step), Y: 0.004 * float32(step)})
		}
		if err := tm.UpdateVertices(moved); err != nil {
			t.Fatalf("UpdateVertices: %v", err)
		}
		for _, sim := range []*gpuxpbd.GPUSoftSim{g.sim, fb} {
			if err := sim.SetMeshColliders([]*physics3d.TriMeshCollider{tm}); err != nil {
				t.Fatalf("SetMeshColliders: %v", err)
			}
		}
		ref.Step(parityDt)
		g.step()
		stepFallback(t, fb)
	}
	checkGap(t, "GPU, while the mesh moves", g.positions(), softPositions(ref), meshTol)
	checkGap(t, "fallback, while the mesh moves", vertexPositions(fb.CPUVertices()), softPositions(ref), fallbackTol)

	// A second, larger mesh grows the GPU buffers; removing every mesh lets the cloth fall.
	floorVerts := []physics3d.Vec3{{X: -3, Y: -1, Z: -3}, {X: 3, Y: -1, Z: -3}, {X: 3, Y: -1, Z: 3}, {X: -3, Y: -1, Z: 3}}
	floor := physics3d.NewTriMeshCollider(floorVerts, []uint32{0, 2, 1, 0, 3, 2})
	if err := g.sim.SetMeshColliders([]*physics3d.TriMeshCollider{tm, floor}); err != nil {
		t.Fatalf("SetMeshColliders with two meshes: %v", err)
	}
	g.step()
	if err := g.sim.SetMeshColliders(nil); err != nil {
		t.Fatalf("SetMeshColliders(nil): %v", err)
	}
	for range 30 {
		g.step()
	}
	lowest := float32(math.Inf(1))
	for _, p := range g.positions() {
		lowest = min(lowest, p.Y)
	}
	if !(lowest <= top) {
		t.Fatalf("with no mesh the cloth still rests at y=%.3f", lowest)
	}
}
