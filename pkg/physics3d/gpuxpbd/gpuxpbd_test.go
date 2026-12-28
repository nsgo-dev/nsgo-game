package gpuxpbd_test

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/gpuxpbd"
	"github.com/nsgo-dev/nsgo/gpu"
)

func buildTestCloth(cols, rows int) (*physics3d.SoftWorld, physics3d.ClothGrid) {
	sw := physics3d.NewSoftWorld()
	sw.Damping = 0.04
	sw.Substeps = 4
	sw.Iterations = 4
	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: -1, Y: 2.2, Z: -1},
		Width:             2,
		Height:            2,
		Cols:              cols,
		Rows:              rows,
		TotalMass:         1.0,
		ParticleRadius:    0.04,
		StretchCompliance: 1e-5,
		BendCompliance:    0.5,
		PinTopLeft:        true,
		PinTopRight:       true,
		Friction:          0.6,
	})
	return sw, grid
}

func readVertex(buf []byte, idx int) (pos, norm physics3d.Vec3, u, v float32) {
	off := idx * gpuxpbd.VertexStride
	f := func(i int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(buf[off+i*4:]))
	}
	pos = physics3d.Vec3{X: f(0), Y: f(1), Z: f(2)}
	u = f(3)
	norm = physics3d.Vec3{X: f(4), Y: f(5), Z: f(6)}
	v = f(7)
	return pos, norm, u, v
}

func readBufferSync(t *testing.T, sr *gpu.SoftwareRenderer, buf *gpu.Buffer) []byte {
	t.Helper()
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	var out []byte
	called := false
	sr.Device().ReadBuffer(buf, 0, 0, func(data []byte, err error) {
		called = true
		if err != nil {
			t.Fatalf("ReadBuffer: %v", err)
		}
		out = slices.Clone(data)
	})
	if !called {
		t.Fatal("ReadBuffer did not invoke callback")
	}
	return out
}

func TestGPUSoftSimClothComputeAndColliders(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	if !dev.SupportsCompute() {
		t.Fatal("software renderer expected to support compute")
	}

	sw, grid := buildTestCloth(6, 6)
	// Shift one bending RestAngle outside (-pi, pi] to verify encodeBendings normalization.
	if len(sw.Bendings) > 0 {
		sw.Bendings[0].RestAngle = float32(2 * math.Pi)
	}
	tris := grid.Triangles()
	uvs := make([][2]float32, len(sw.Particles))
	for r := 0; r <= grid.Rows; r++ {
		for c := 0; c <= grid.Cols; c++ {
			uvs[grid.Index(c, r)] = [2]float32{float32(c) / float32(grid.Cols), float32(r) / float32(grid.Rows)}
		}
	}

	sphereCenter := physics3d.Vec3{X: 0, Y: 1.0, Z: 0}
	sphereRadius := float32(0.8)
	sim, err := gpuxpbd.NewGPUSoftSim(nil, dev, sw, gpuxpbd.Options{
		Label:     "test-cloth",
		Triangles: tris,
		UVs:       uvs,
		SphereColliders: []gpuxpbd.SphereCollider{
			{Center: sphereCenter, Radius: sphereRadius, Friction: 0.3},
		},
		PlaneColliders: []gpuxpbd.PlaneCollider{
			{Normal: physics3d.Vec3{Y: 1}, Offset: 0, Friction: 0.4},
		},
	})
	if err != nil {
		t.Fatalf("NewGPUSoftSim: %v", err)
	}
	defer sim.Close()

	if !sim.UsesGPU() {
		t.Fatal("expected UsesGPU() == true on compute-capable device")
	}
	if sim.VertexBuffer() == nil {
		t.Fatal("expected non-nil VertexBuffer")
	}
	if sim.ParticleCount() != len(sw.Particles) {
		t.Fatalf("ParticleCount = %d, want %d", sim.ParticleCount(), len(sw.Particles))
	}

	const dt = time.Second / 60
	for range 20 {
		enc := dev.BeginEncoder()
		if err := sim.Step(enc, dt); err != nil {
			t.Fatalf("Step: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	// Dynamically raise floor plane and adjust sphere via SetPlaneColliders/SetSphereColliders.
	sphereCenter = physics3d.Vec3{X: 0, Y: 1.1, Z: 0}
	sim.SetSphereColliders([]gpuxpbd.SphereCollider{
		{Center: sphereCenter, Radius: sphereRadius, Friction: 0.35},
	})
	sim.SetPlaneColliders([]gpuxpbd.PlaneCollider{
		{Normal: physics3d.Vec3{Y: 1}, Offset: 0.2, Friction: 0.4},
	})
	for range 15 {
		enc := dev.BeginEncoder()
		if err := sim.Step(enc, dt); err != nil {
			t.Fatalf("Step after collider update: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	raw := readBufferSync(t, sr, sim.VertexBuffer())
	if len(raw) != len(sw.Particles)*gpuxpbd.VertexStride {
		t.Fatalf("vertex buffer bytes = %d, want %d", len(raw), len(sw.Particles)*gpuxpbd.VertexStride)
	}

	// Pinned top corners must stay fixed at origin and (+2, 0, 0) offset.
	tlPos, _, tlU, tlV := readVertex(raw, grid.Index(0, 0))
	trPos, _, _, _ := readVertex(raw, grid.Index(grid.Cols, 0))
	if !(tlPos.Dist(physics3d.Vec3{X: -1, Y: 2.2, Z: -1}) <= 1e-4) {
		t.Fatalf("pinned top-left drifted: %+v", tlPos)
	}
	if !(trPos.Dist(physics3d.Vec3{X: 1, Y: 2.2, Z: -1}) <= 1e-4) {
		t.Fatalf("pinned top-right drifted: %+v", trPos)
	}
	if tlU != 0 || tlV != 0 {
		t.Fatalf("unexpected top-left UV (%v, %v)", tlU, tlV)
	}

	// Free bottom corners must drop under gravity while staying above raised floor & outside sphere.
	blPos, _, _, _ := readVertex(raw, grid.Index(0, grid.Rows))
	if !(blPos.Y < 2.0) {
		t.Fatalf("unpinned bottom-left did not drape under gravity: %+v", blPos)
	}
	for i := range len(sw.Particles) {
		pos, norm, _, _ := readVertex(raw, i)
		if math.IsNaN(float64(pos.X)) || math.IsNaN(float64(pos.Y)) || math.IsNaN(float64(pos.Z)) {
			t.Fatalf("particle %d has NaN position: %+v", i, pos)
		}
		if !(pos.Y >= 0.18) {
			t.Fatalf("particle %d penetrated raised floor plane (offset=0.2): %+v", i, pos)
		}
		if d := pos.Dist(sphereCenter); !(d >= sphereRadius-0.02) {
			t.Fatalf("particle %d penetrated sphere collider: dist=%.4f < %.2f", i, d, sphereRadius)
		}
		nLen := norm.Len()
		if !(math.Abs(float64(nLen-1.0)) <= 1e-3) {
			t.Fatalf("particle %d normal not unit length: len=%.4f (%+v)", i, nLen, norm)
		}
	}

	// Idempotent Close() and Step after Close().
	if err := sim.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := sim.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if sim.VertexBuffer() != nil {
		t.Fatal("VertexBuffer must be nil after Close")
	}
	enc := dev.BeginEncoder()
	if err := sim.Step(enc, dt); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Step after Close = %v, want ErrDeviceLost", err)
	}
	_ = enc.Finish()

	var nilSim *gpuxpbd.GPUSoftSim
	if err := nilSim.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
}

func TestGPUSoftSimCPUFallbackCollidersAndFriction(t *testing.T) {
	// Case 1: Non-compute GPU device (e.g. WebGL 2 / GLES 3.0 profile) with both sphere and plane colliders.
	noCompute := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{Texture3D: true}})
	defer noCompute.Close()
	dev := noCompute.Device()
	if dev.SupportsCompute() {
		t.Fatal("expected SupportsCompute() == false")
	}

	sw, grid := buildTestCloth(4, 4)
	sphereCenter := physics3d.Vec3{X: 0, Y: 1.0, Z: 0}
	sphereRadius := float32(0.75)
	sim, err := gpuxpbd.NewGPUSoftSim(nil, dev, sw, gpuxpbd.Options{
		Triangles: grid.Triangles(),
		SphereColliders: []gpuxpbd.SphereCollider{
			{Center: sphereCenter, Radius: sphereRadius, Friction: 0.5},
		},
		PlaneColliders: []gpuxpbd.PlaneCollider{
			{Normal: physics3d.Vec3{Y: 1}, Offset: 0.4, Friction: 0.5},
		},
	})
	if err != nil {
		t.Fatalf("NewGPUSoftSim fallback: %v", err)
	}
	defer sim.Close()

	if sim.UsesGPU() || sim.CPUWorld() == nil || sim.VertexBuffer() == nil {
		t.Fatal("expected CPU fallback with valid CPUWorld and VertexBuffer")
	}
	if err := sim.Simulate(nil, time.Second/60); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("Simulate on CPU fallback = %v, want ErrUnsupported", err)
	}

	for range 30 {
		if err := sim.Step(nil, time.Second/60); err != nil {
			t.Fatalf("CPU fallback Step: %v", err)
		}
	}
	for i := range len(sw.Particles) {
		pos, norm, _, _ := readVertex(sim.CPUVertices(), i)
		if !(pos.Y >= 0.39) {
			t.Fatalf("CPU fallback particle %d penetrated plane (offset=0.4): %+v", i, pos)
		}
		if d := pos.Dist(sphereCenter); !(d >= sphereRadius-0.02) {
			t.Fatalf("CPU fallback particle %d penetrated sphere: dist=%.4f < %.2f", i, d, sphereRadius)
		}
		if !(math.Abs(float64(norm.Len()-1)) <= 1e-3) {
			t.Fatalf("CPU fallback normal %d not unit length: %+v", i, norm)
		}
	}
	if !sim.VertexBuffer().Valid() {
		t.Fatal("fallback VertexBuffer is not valid")
	}

	// Verify SetPlaneColliders and SetSphereColliders take effect on CPU fallback too.
	sim.SetPlaneColliders([]gpuxpbd.PlaneCollider{{Normal: physics3d.Vec3{Y: 1}, Offset: 0.9, Friction: 0.5}})
	sim.SetSphereColliders(nil)
	for range 10 {
		if err := sim.Step(nil, time.Second/60); err != nil {
			t.Fatalf("CPU fallback Step after SetPlaneColliders: %v", err)
		}
	}
	for i := range len(sw.Particles) {
		pos, _, _, _ := readVertex(sim.CPUVertices(), i)
		if !(pos.Y >= 0.89) {
			t.Fatalf("CPU fallback particle %d below updated plane (offset=0.9): %+v", i, pos)
		}
	}

	// Case 2: Verify Coulomb tangential friction on CPU fallback visibly slows sliding particles.
	runSlide := func(planeFriction float32) float32 {
		swSlide := physics3d.NewSoftWorld()
		swSlide.Substeps = 4
		swSlide.Iterations = 2
		swSlide.Damping = 0
		swSlide.AddParticle(physics3d.Particle{
			Pos:      physics3d.Vec3{X: 0, Y: 0.05, Z: 0},
			PrevPos:  physics3d.Vec3{X: 0, Y: 0.05, Z: 0},
			Vel:      physics3d.Vec3{X: 3.0, Y: 0, Z: 0},
			InvMass:  1,
			Radius:   0.05,
			Friction: 0.9,
		})
		s, err := gpuxpbd.NewGPUSoftSim(nil, nil, swSlide, gpuxpbd.Options{
			PlaneColliders: []gpuxpbd.PlaneCollider{
				{Normal: physics3d.Vec3{Y: 1}, Offset: 0, Friction: planeFriction},
			},
		})
		if err != nil {
			t.Fatalf("NewGPUSoftSim slide: %v", err)
		}
		defer s.Close()
		for range 30 {
			if err := s.Step(nil, time.Second/60); err != nil {
				t.Fatalf("slide Step: %v", err)
			}
		}
		pos, _, _, _ := readVertex(s.CPUVertices(), 0)
		return pos.X
	}
	xNoFric := runSlide(0)
	xHighFric := runSlide(0.9)
	if !(xHighFric < xNoFric-0.3) {
		t.Fatalf("expected CPU fallback plane friction to brake sliding: xNoFric=%.4f xHighFric=%.4f", xNoFric, xHighFric)
	}

	// Case 3: Nil device headless CPU fallback & Step after Close.
	sw2, grid2 := buildTestCloth(3, 3)
	headless, err := gpuxpbd.NewGPUSoftSim(nil, nil, sw2, gpuxpbd.Options{Triangles: grid2.Triangles()})
	if err != nil {
		t.Fatalf("NewGPUSoftSim(nil): %v", err)
	}
	if headless.UsesGPU() || headless.VertexBuffer() != nil {
		t.Fatal("nil device should run pure CPU fallback without GPU buffer")
	}
	for range 10 {
		if err := headless.Step(nil, time.Second/60); err != nil {
			t.Fatalf("headless Step: %v", err)
		}
	}
	if err := headless.Close(); err != nil || headless.Close() != nil {
		t.Fatal("headless idempotent Close failed")
	}
	if err := headless.Step(nil, time.Second/60); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("headless Step after Close = %v, want ErrDeviceLost", err)
	}
}

func TestGPUSoftSimCPUFallbackDoesNotTear(t *testing.T) {
	makeTearable := func() *physics3d.SoftWorld {
		sw, _ := buildTestCloth(4, 4)
		for i := range sw.Distances {
			sw.Distances[i].BreakStretch = 1.0001
		}
		return sw
	}
	broken := func(sw *physics3d.SoftWorld) int {
		n := 0
		for _, c := range sw.Distances {
			if c.Broken {
				n++
			}
		}
		return n
	}

	// The same cloth tears in a plain SoftWorld, so the fallback must be dropping BreakStretch on purpose.
	control := makeTearable()
	for range 30 {
		control.Step(time.Second / 60)
	}
	if broken(control) == 0 {
		t.Fatal("control SoftWorld did not tear; the test cloth no longer stretches past BreakStretch")
	}

	s, err := gpuxpbd.NewGPUSoftSim(nil, nil, makeTearable(), gpuxpbd.Options{})
	if err != nil {
		t.Fatalf("NewGPUSoftSim(nil): %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for range 30 {
		if err := s.Step(nil, time.Second/60); err != nil {
			t.Fatalf("Step: %v", err)
		}
	}
	if n := broken(s.CPUWorld()); n != 0 {
		t.Fatalf("CPU fallback broke %d constraints; the GPU path never tears", n)
	}
}
