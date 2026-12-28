package render3d_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestEmitFromMeshAndUploadParticleInstances(t *testing.T) {
	boxMesh := unitBoxMesh()
	shape := render3d.EmitFromMesh(boxMesh)
	if shape.String() != "mesh" || shape.Surface() == nil || shape.Surface().TriangleCount() == 0 {
		t.Fatalf("EmitFromMesh produced invalid shape: %s surf=%v", shape.String(), shape.Surface())
	}

	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Shape:        shape,
		SpeedMin:     1,
		SpeedMax:     1,
		MaxParticles: 64,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Color:        core.RGBA(0x44cc88, 1),
		Seed:         1377,
	})
	e.Burst(32)
	for i := range e.Count() {
		p := e.Particle(i)
		// Every spawned point on unit box lies on a face (max(|x|,|y|,|z|) == 0.5).
		maxCoord := max(abs32(p.Position.X), max(abs32(p.Position.Y), abs32(p.Position.Z)))
		if !(abs32(maxCoord-0.5) <= 1e-3) {
			t.Fatalf("particle %d pos %v not on unit box surface", i, p.Position)
		}
	}

	// Upload particle transforms into render3d.InstanceBuffer and draw instanced via GPUMesh.DrawInstanced.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	gpuMesh, err := render3d.UploadMesh(nil, dev, boxMesh, render3d.MeshUpload{Label: "particle-box"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })

	instBuf, err := render3d.NewInstanceBuffer(nil, dev, render3d.InstanceBufferOptions{Capacity: 16})
	if err != nil {
		t.Fatalf("NewInstanceBuffer: %v", err)
	}
	t.Cleanup(func() { _ = instBuf.Close() })

	if err := render3d.UploadParticleInstances(instBuf, e); err != nil {
		t.Fatalf("UploadParticleInstances: %v", err)
	}
	if instBuf.Count() != 32 {
		t.Fatalf("InstanceBuffer.Count = %d, want 32", instBuf.Count())
	}

	// Verify ParticleMeshData builds a valid GPUMeshParticles3D too.
	mp, err := particles.NewGPUMeshParticles3D(nil, dev, render3d.ParticleMeshData(boxMesh), particles.GPUMeshParticles3DOptions{Capacity: 16})
	if err != nil {
		t.Fatalf("NewGPUMeshParticles3D: %v", err)
	}
	t.Cleanup(func() { _ = mp.Close() })
	if err := mp.Upload(e); err != nil {
		t.Fatalf("GPUMeshParticles3D.Upload: %v", err)
	}
	if mp.Count() != 32 {
		t.Fatalf("GPUMeshParticles3D.Count = %d, want 32", mp.Count())
	}

	// Verify empty emitter resets count cleanly.
	e.Clear()
	if err := render3d.UploadParticleInstances(instBuf, e); err != nil {
		t.Fatalf("UploadParticleInstances(empty): %v", err)
	}
	if instBuf.Count() != 0 {
		t.Fatalf("InstanceBuffer.Count after Clear = %d, want 0", instBuf.Count())
	}

	_ = math3d.Vec3Zero()
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestParticleStatsCountsBothSimulators(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Simulation:           particles.SimulationGPU,
		MaxParticles:         50,
		FallbackMaxParticles: 10,
		LifetimeMin:          time.Hour,
		LifetimeMax:          time.Hour,
		SizeMin:              1,
		SizeMax:              1,
		Seed:                 1639,
	}
	gpuDev := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined).Device()
	cpuDev := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{StorageBuffers: true}}).Device()
	onGPU, err := particles.NewSimulatedEmitter3D(nil, gpuDev, cfg, particles.SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("GPU emitter: %v", err)
	}
	defer onGPU.Close()
	onCPU, err := particles.NewSimulatedEmitter3D(nil, cpuDev, cfg, particles.SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("CPU fallback: %v", err)
	}
	defer onCPU.Close()
	if !onGPU.OnGPU() || onCPU.OnGPU() {
		t.Fatalf("OnGPU = %v and %v, want the compute device on the GPU and the other on the CPU", onGPU.OnGPU(), onCPU.OnGPU())
	}

	if got := render3d.ParticleStats(onCPU); got.TotalDrawCalls != 0 || got.Particles != 0 {
		t.Fatalf("CPU emitter before Prepare: %+v, want nothing drawn", got)
	}
	onGPU.Burst(20)
	onCPU.Burst(20)
	if err := onCPU.Prepare(nil, math3d.Vec3{Z: 5}, math3d.Vec3Forward(), math3d.Vec3Right(), math3d.Vec3Up()); err != nil {
		t.Fatalf("CPU Prepare: %v", err)
	}

	got := render3d.ParticleStats(onGPU, nil, onCPU)
	// Both simulators draw only their live particles (DrawIndexedIndirect on the GPU, DrawIndexedInstanced on the CPU).
	want := render3d.RenderStats{
		Particles:        30,
		GPUParticles:     20,
		TransparentDraws: 2,
		TotalDrawCalls:   2,
		Triangles:        2 * (20 + 10),
		Vertices:         4 * (20 + 10),
	}
	if got.Particles != want.Particles || got.GPUParticles != want.GPUParticles || got.TransparentDraws != want.TransparentDraws ||
		got.TotalDrawCalls != want.TotalDrawCalls || got.Triangles != want.Triangles || got.Vertices != want.Vertices {
		t.Fatalf("ParticleStats = %+v, want %+v", got, want)
	}

	plan := render3d.RenderStats{TotalDrawCalls: 3, OpaqueDraws: 3, Particles: 1, GPUParticles: 1}
	sum := plan.Add(got)
	if sum.TotalDrawCalls != 5 || sum.Particles != 31 || sum.GPUParticles != 21 {
		t.Fatalf("Add = %+v, want 5 draws, 31 particles and 21 on the GPU", sum)
	}
	if s := sum.Summary(); !strings.Contains(s, "particles=31 (gpu=21)") {
		t.Fatalf("Summary() = %q, want particles=31 (gpu=21)", s)
	}
	if s := (render3d.RenderStats{}).Summary(); strings.Contains(s, "particles") {
		t.Fatalf("Summary() without particles = %q, want no particle field", s)
	}
}

// TestParticleStatsCountsSubEmitterChildren checks that a CPU-simulated emitter's sub-emitter particles, which it draws, count in Particles too, so the stats agree with the instances drawn while only children are alive.
func TestParticleStatsCountsSubEmitterChildren(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		MaxParticles: 10,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  100 * time.Millisecond,
		Seed:         4563,
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtEnd,
			Amount: 2,
			Config: particles.Emitter3DConfig{MaxParticles: 64, LifetimeMin: time.Second, LifetimeMax: time.Second},
		}},
	}
	dev := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{}}).Device()
	em, err := particles.NewSimulatedEmitter3D(nil, dev, cfg, particles.SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D: %v", err)
	}
	defer em.Close()
	em.Burst(10)
	for range 10 {
		em.Step(20 * time.Millisecond)
	}
	if err := em.Prepare(nil, math3d.Vec3{Z: 5}, math3d.Vec3Forward(), math3d.Vec3Right(), math3d.Vec3Up()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if em.CPU().Count() != 0 || em.DrawnInstances() == 0 {
		t.Fatalf("parents = %d, drawn = %d; want only children alive", em.CPU().Count(), em.DrawnInstances())
	}
	got := render3d.ParticleStats(em)
	if got.Particles != em.DrawnInstances() || got.Triangles != 2*uint64(em.DrawnInstances()) {
		t.Fatalf("ParticleStats = %+v, want %d particles and their %d triangles", got, em.DrawnInstances(), 2*em.DrawnInstances())
	}
}
