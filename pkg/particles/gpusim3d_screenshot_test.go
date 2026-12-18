package particles_test

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const gpuSimScreenshotDir = "../../docs/screenshots/particles3d-gpu-sim"

func gpuSimScreenshotConfig(sim string) particles.Emitter3DConfig {
	return particles.Emitter3DConfig{
		Simulation:           sim,
		Position:             math3d.Vec3{Y: -0.6},
		Shape:                particles.Cone(0.45, 0.25),
		MaxParticles:         400,
		FallbackMaxParticles: 400,
		Rate:                 260,
		LifetimeMin:          1100 * time.Millisecond,
		LifetimeMax:          1900 * time.Millisecond,
		SpeedMin:             4.8,
		SpeedMax:             7.8,
		Spread:               0.35,
		Gravity:              math3d.Vec3{Y: -6.2},
		Drag:                 0.28,
		SizeMin:              0.22,
		SizeMax:              0.42,
		SizeCurve: particles.FloatCurve{
			{T: 0, Value: 0.45},
			{T: 0.2, Value: 1.15},
			{T: 0.75, Value: 0.85},
			{T: 1, Value: 0.15},
		},
		AlphaCurve: particles.FloatCurve{
			{T: 0, Value: 0.95},
			{T: 0.65, Value: 0.75},
			{T: 1, Value: 0},
		},
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.RGBA(0xFFF4C2, 1)},
			{T: 0.28, Color: core.RGBA(0xFF7B1A, 1)},
			{T: 0.65, Color: core.RGBA(0xD92B6B, 0.9)},
			{T: 1, Color: core.RGBA(0x3B4CCA, 0.5)},
		},
		Blend: particles.BlendAlpha,
		Seed:  1639,
	}
}

func renderSimulated3DScreenshot(t *testing.T, sim string) *image.RGBA {
	t.Helper()
	const width, height = 640, 360

	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camPos := math3d.Vec3{X: 0, Y: 2.1, Z: 8.2}
	target := math3d.Vec3{X: 0, Y: 1.5, Z: 0}
	worldUp := math3d.Vec3Up()
	camFwd := target.Sub(camPos).Norm()
	camRight := camFwd.Cross(worldUp).Norm()
	camUp := camRight.Cross(camFwd).Norm()

	view := math3d.LookAt(camPos, target, worldUp)
	proj := math3d.Perspective(50*math.Pi/180, float32(width)/float32(height), 0.1, 50)
	cam := newTestCameraGPU(t, nil, dev, view, proj, camPos.Vec4(1), false)
	t.Cleanup(cam.close)

	pipe, err := particles.NewParticlePipeline(nil, dev, particles.ParticlePipelineOptions{
		Label:        "gpusim-screenshot",
		CameraLayout: cam.layout,
		DepthFormat:  gpu.FormatDepth24Plus,
		Blend:        particles.BlendAlpha,
		SoftCircle:   true,
	})
	if err != nil {
		t.Fatalf("NewParticlePipeline: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	em, err := particles.NewSimulatedEmitter3D(nil, dev, gpuSimScreenshotConfig(sim), particles.SimulatedEmitter3DOptions{
		Label: "gpusim-screenshot-" + sim,
	})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D(%s): %v", sim, err)
	}
	t.Cleanup(func() { _ = em.Close() })

	wantGPU := sim == particles.SimulationGPU
	if em.OnGPU() != wantGPU {
		t.Fatalf("OnGPU() = %v, want %v", em.OnGPU(), wantGPU)
	}

	const step = time.Second / 60
	em.Burst(60)
	for range 90 {
		em.Step(step)
	}

	enc := dev.BeginEncoder()
	var cp *gpu.ComputePass
	if em.OnGPU() {
		cp = enc.BeginComputePass()
	}
	if err := em.Prepare(cp, camPos, camFwd, camRight, camUp); err != nil {
		t.Fatalf("Prepare(%s): %v", sim, err)
	}
	if cp != nil {
		cp.End()
	}

	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x0A0F1A),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	rp.SetPipeline(pipe)
	rp.SetBindGroup(0, cam.group)
	em.Draw(rp)
	rp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer(%s): %v", sim, err)
	}
	return sr.Image()
}

func writeParticlesScreenshotPNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("encode %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", path, err)
	}
}

// TestGPUSimulation3DScreenshots renders the same 3D particle fountain on the CPU simulator (fallback path) and on the GPU compute simulator, verifying visual equivalence and optionally updating docs/screenshots/particles3d-gpu-sim when UPDATE_PARTICLES3D_GPU_SCREENSHOTS=1.
func TestGPUSimulation3DScreenshots(t *testing.T) {
	before := renderSimulated3DScreenshot(t, particles.SimulationCPU)
	after := renderSimulated3DScreenshot(t, particles.SimulationGPU)

	if before.Bounds() != after.Bounds() {
		t.Fatalf("bounds mismatch: cpu=%v gpu=%v", before.Bounds(), after.Bounds())
	}

	total := before.Bounds().Dx() * before.Bounds().Dy()
	lit := 0
	diffPixels := 0
	for i := 0; i < len(before.Pix); i += 4 {
		if before.Pix[i] > 40 || before.Pix[i+1] > 40 || before.Pix[i+2] > 60 {
			lit++
		}
		if max(before.Pix[i], after.Pix[i])-min(before.Pix[i], after.Pix[i]) > 2 ||
			max(before.Pix[i+1], after.Pix[i+1])-min(before.Pix[i+1], after.Pix[i+1]) > 2 ||
			max(before.Pix[i+2], after.Pix[i+2])-min(before.Pix[i+2], after.Pix[i+2]) > 2 ||
			max(before.Pix[i+3], after.Pix[i+3])-min(before.Pix[i+3], after.Pix[i+3]) > 2 {
			diffPixels++
		}
	}
	if lit < total/20 {
		t.Fatalf("only %d lit pixels out of %d; want a visible 3D particle fountain", lit, total)
	}
	if diffPixels > total/200 {
		t.Fatalf("CPU vs GPU compute path differed on %d / %d pixels (>0.5%%)", diffPixels, total)
	}

	if os.Getenv("UPDATE_PARTICLES3D_GPU_SCREENSHOTS") == "1" {
		writeParticlesScreenshotPNG(t, filepath.Join(gpuSimScreenshotDir, "before.png"), before)
		writeParticlesScreenshotPNG(t, filepath.Join(gpuSimScreenshotDir, "after.png"), after)
	}
}
