package gpufluid_test

import (
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid"
	"github.com/nsgo-dev/nsgo/gpu"
)

func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	var bits uint32
	switch exp {
	case 0:
		if mant == 0 {
			bits = sign << 31
		} else {
			e := int32(-14)
			for (mant & 0x400) == 0 {
				mant <<= 1
				e--
			}
			mant &= 0x3ff
			bits = (sign << 31) | (uint32(e+127) << 23) | (mant << 13)
		}
	case 31:
		bits = (sign << 31) | 0x7f800000 | (mant << 13)
	default:
		bits = (sign << 31) | ((exp + 112) << 23) | (mant << 13)
	}
	return math.Float32frombits(bits)
}

func readTextureSlice(t *testing.T, dev *gpu.Device, tex *gpu.Texture, nx, ny, z int) []byte {
	t.Helper()
	var sliceData []byte
	dev.ReadTexture(tex, gpu.TextureRegion{
		X: 0, Y: 0, Z: uint32(z),
		Width: uint32(nx), Height: uint32(ny),
	}, func(data []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		sliceData = slices.Clone(data)
	})
	if len(sliceData) < nx*ny*8 {
		t.Fatalf("ReadTexture returned %d bytes, want at least %d", len(sliceData), nx*ny*8)
	}
	return sliceData
}

func TestGPUDomainComputeFireAndFallback(t *testing.T) {
	cfg := fluid3d.Config{
		NX:                 8,
		NY:                 12,
		NZ:                 8,
		Size:               [3]float32{2, 3, 2},
		StepRate:           24,
		Substeps:           1,
		Boundary:           fluid3d.BoundaryOpen,
		Buoyancy:           1.0,
		HeatBuoyancy:       2.0,
		Dissipation:        0.1,
		Cooling:            0.5,
		ReactionSpeed:      1.8,
		FlameSmoke:         0.9,
		FlameHeat:          2.2,
		Ignition:           0.3,
		PressureIterations: 8,
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.35, 0},
		[3]float32{0.45, 0.25, 0.45},
		2.0,
		1.5,
		[3]float32{0, 0.8, 0},
	)
	src.Fuel = 2.0

	// 1. GPU compute path on software renderer (including fire combustion & NaN Extinction sanitization).
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	gdNaN, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{
		Label:      "test-nan-ext",
		LightDir:   [3]float32{0, 1, 0},
		Extinction: float32(math.NaN()),
	})
	if err != nil {
		t.Fatalf("NewGPUDomain(NaN Extinction): %v", err)
	}
	enc := dev.BeginEncoder()
	if err := gdNaN.Step(enc, src); err != nil {
		t.Fatalf("Step with sanitized NaN Extinction: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	nanSlice := readTextureSlice(t, dev, gdNaN.Texture(), cfg.NX, cfg.NY, 4)
	for i := range cfg.NX * cfg.NY {
		tr := float16ToFloat32(binary.LittleEndian.Uint16(nanSlice[i*8+4:]))
		if math.IsNaN(float64(tr)) || !(tr >= 0.99) {
			t.Fatalf("expected NaN Extinction sanitized to 0 (transmittance=1), got %.4f", tr)
		}
	}
	_ = gdNaN.Close()

	gd, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{
		Label:      "test-smoke-fire-gpu",
		LightDir:   [3]float32{0, 1, 0},
		Extinction: 2.0,
	})
	if err != nil {
		t.Fatalf("NewGPUDomain: %v", err)
	}
	defer gd.Close()

	if !gd.UsesGPU() {
		t.Fatal("expected GPUDomain.UsesGPU() == true")
	}
	if gd.Texture() == nil || !gd.Texture().Valid() {
		t.Fatal("expected valid 3D GPU texture")
	}

	for range 6 {
		enc := dev.BeginEncoder()
		if err := gd.Step(enc, src); err != nil {
			t.Fatalf("GPUDomain.Step: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	if gd.StepCount() != 6 {
		t.Fatalf("StepCount = %d, want 6", gd.StepCount())
	}

	sliceData := readTextureSlice(t, dev, gd.Texture(), cfg.NX, cfg.NY, 4)
	var maxDens, maxTemp float32
	minTrans := float32(2.0)
	for i := range cfg.NX * cfg.NY {
		off := i * 8
		d := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+0:]))
		tp := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+2:]))
		tr := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+4:]))
		maxDens = max(maxDens, d)
		maxTemp = max(maxTemp, tp)
		minTrans = min(minTrans, tr)
	}
	if !(maxDens > 0.05) || !(maxTemp > 0.05) {
		t.Fatalf("expected positive smoke/fire temperature in 3D texture, got maxDens=%.4f maxTemp=%.4f", maxDens, maxTemp)
	}
	if !(minTrans < 0.999) {
		t.Fatalf("expected directional self-shadowing transmittance < 1, got minTrans=%.4f", minTrans)
	}

	enc = dev.BeginEncoder()
	if err := gd.Reset(enc); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if gd.StepCount() != 0 {
		t.Fatalf("StepCount after Reset = %d, want 0", gd.StepCount())
	}
	clearedSlice := readTextureSlice(t, dev, gd.Texture(), cfg.NX, cfg.NY, 4)
	for i := range cfg.NX * cfg.NY {
		d := float16ToFloat32(binary.LittleEndian.Uint16(clearedSlice[i*8:]))
		if d != 0 {
			t.Fatalf("expected zero density in 3D texture after Reset, got %.4f at cell %d", d, i)
		}
	}

	if err := gd.Close(); err != nil || gd.Close() != nil {
		t.Fatal("idempotent Close failed")
	}
	if gd.Texture() != nil {
		t.Fatal("Texture must be nil after Close")
	}
	enc = dev.BeginEncoder()
	if err := gd.Step(enc, src); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Step after Close = %v, want ErrDeviceLost", err)
	}
	if err := gd.Reset(enc); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Reset after Close = %v, want ErrDeviceLost", err)
	}
	_ = enc.Finish()

	// 2. Compute-unavailable CPU fallback (with Texture3D available) + Reset updates Texture().
	noCompute := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{Texture3D: true}})
	defer noCompute.Close()
	fb, err := gpufluid.NewGPUDomain(nil, noCompute.Device(), cfg, gpufluid.GPUDomainOptions{Label: "fallback"})
	if err != nil {
		t.Fatalf("NewGPUDomain fallback: %v", err)
	}
	defer fb.Close()
	if fb.UsesGPU() || fb.CPUDomain() == nil || fb.Texture() == nil {
		t.Fatal("expected CPU fallback with valid 3D texture upload")
	}
	for range 4 {
		if err := fb.Step(nil, src); err != nil {
			t.Fatalf("fallback Step: %v", err)
		}
	}
	if !(fb.CPUDomain().TotalDensity() > 0) {
		t.Fatal("fallback CPU domain produced zero density")
	}
	if err := fb.Reset(nil); err != nil {
		t.Fatalf("fallback Reset: %v", err)
	}
	if fb.CPUDomain().TotalDensity() != 0 {
		t.Fatal("fallback CPU domain not cleared after Reset")
	}
	fbSlice := readTextureSlice(t, noCompute.Device(), fb.Texture(), cfg.NX, cfg.NY, 4)
	for i := range cfg.NX * cfg.NY {
		if d := float16ToFloat32(binary.LittleEndian.Uint16(fbSlice[i*8:])); d != 0 {
			t.Fatalf("CPU fallback Texture() retained stale density %.4f after Reset", d)
		}
	}

	// 3. Nil device headless CPU fallback.
	headless, err := gpufluid.NewGPUDomain(nil, nil, cfg, gpufluid.GPUDomainOptions{})
	if err != nil {
		t.Fatalf("NewGPUDomain(nil): %v", err)
	}
	if headless.UsesGPU() || headless.Texture() != nil || headless.CPUDomain() == nil {
		t.Fatal("expected pure CPU fallback for nil device")
	}
	if err := headless.Step(nil, src); err != nil {
		t.Fatalf("headless Step: %v", err)
	}
	if err := headless.Close(); err != nil || headless.Close() != nil {
		t.Fatal("headless idempotent Close failed")
	}
	if err := headless.Step(nil, src); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("headless Step after Close = %v, want ErrDeviceLost", err)
	}
}

func TestGPULiquidDomainComputeObstacleResetAndFallback(t *testing.T) {
	obsCenter := [3]float32{0, -0.25, 0}
	obsRadius := float32(0.16)
	cfg := fluid3d.LiquidConfig{
		NX:                 8,
		NY:                 8,
		NZ:                 8,
		Size:               [3]float32{1, 1, 1},
		StepRate:           24,
		Substeps:           1,
		Seed:               5,
		Gravity:            [3]float32{0, -9.81, 0},
		PICBlend:           0.1,
		ParticlesPerAxis:   2,
		PressureIterations: 12,
		Obstacles: []fluid3d.Obstacle{
			fluid3d.ObstacleSphere{Center: obsCenter, Radius: obsRadius},
		},
	}
	fillSrc := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, 0.2, 0},
		HalfExtents: [3]float32{0.25, 0.18, 0.25},
	}

	// 1. GPU compute path on software renderer.
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	gl, err := gpufluid.NewGPULiquidDomain(nil, dev, cfg, gpufluid.GPULiquidOptions{
		Label:              "test-liquid-gpu",
		PressureIterations: 8,
	})
	if err != nil {
		t.Fatalf("NewGPULiquidDomain: %v", err)
	}
	defer gl.Close()

	if !gl.UsesGPU() {
		t.Fatal("expected GPULiquidDomain.UsesGPU() == true")
	}
	if gl.Texture() == nil || !gl.Texture().Valid() {
		t.Fatal("expected valid 3D SDF texture")
	}
	added, err := gl.Fill(fillSrc)
	if err != nil || added == 0 {
		t.Fatalf("Fill: added=%d err=%v", added, err)
	}
	if gl.ParticleCount() != added {
		t.Fatalf("ParticleCount = %d, want %d", gl.ParticleCount(), added)
	}

	// Per-step LiquidSource inflows must be explicitly rejected with gpu.ErrUnsupported on GPU path.
	enc := dev.BeginEncoder()
	if err := gl.Step(enc, fillSrc); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("Step with sources on GPU path = %v, want ErrUnsupported", err)
	}
	_ = enc.Finish()

	readParticles := func() (meanY float64, minObsDist float64) {
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		var raw []byte
		dev.ReadBuffer(gl.ParticleBuffer(), 0, uint64(added*32), func(data []byte, err error) {
			if err != nil {
				t.Fatalf("ReadBuffer: %v", err)
			}
			raw = slices.Clone(data)
		})
		minObsDist = math.Inf(1)
		var sum float64
		for i := range added {
			x := math.Float32frombits(binary.LittleEndian.Uint32(raw[i*32+0:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(raw[i*32+4:]))
			z := math.Float32frombits(binary.LittleEndian.Uint32(raw[i*32+8:]))
			if math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsNaN(float64(z)) || !(y >= -0.51) || !(y <= 0.51) {
				t.Fatalf("particle %d out of bounds: (%v, %v, %v)", i, x, y, z)
			}
			sum += float64(y)
			dx := float64(x - obsCenter[0])
			dy := float64(y - obsCenter[1])
			dz := float64(z - obsCenter[2])
			d := math.Sqrt(dx*dx + dy*dy + dz*dz)
			minObsDist = min(minObsDist, d)
		}
		return sum / float64(added), minObsDist
	}

	y0, _ := readParticles()
	for range 8 {
		enc := dev.BeginEncoder()
		if err := gl.Step(enc); err != nil {
			t.Fatalf("GPULiquidDomain.Step: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	y1, minObsDist := readParticles()
	if !(y1 < y0-0.02) {
		t.Fatalf("GPU liquid did not fall under gravity: y0=%.4f y1=%.4f", y0, y1)
	}
	// Cell spacing is 1/8 = 0.125; sampled SDF push-out should keep particles out of the sphere core.
	if !(minObsDist >= float64(obsRadius)-0.08) {
		t.Fatalf("GPU liquid particles penetrated ObstacleSphere core: minDist=%.4f radius=%.2f", minObsDist, obsRadius)
	}

	sliceData := readTextureSlice(t, dev, gl.Texture(), cfg.NX, cfg.NY, 4)
	hasNeg, hasPos := false, false
	for i := range cfg.NX * cfg.NY {
		sdf := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[i*8:]))
		if sdf < 0 {
			hasNeg = true
		} else if sdf > 0 {
			hasPos = true
		}
	}
	if !hasNeg || !hasPos {
		t.Fatalf("expected both interior (<0) and exterior (>0) SDF cells in 3D texture: hasNeg=%v hasPos=%v", hasNeg, hasPos)
	}

	// GPU Reset must clear particles and update Texture() back to positive air SDF.
	enc = dev.BeginEncoder()
	if err := gl.Reset(enc); err != nil {
		t.Fatalf("GPULiquidDomain.Reset: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if gl.ParticleCount() != 0 || gl.StepCount() != 0 {
		t.Fatalf("expected 0 particles & 0 steps after Reset, got %d / %d", gl.ParticleCount(), gl.StepCount())
	}
	resetSlice := readTextureSlice(t, dev, gl.Texture(), cfg.NX, cfg.NY, 4)
	for i := range cfg.NX * cfg.NY {
		sdf := float16ToFloat32(binary.LittleEndian.Uint16(resetSlice[i*8:]))
		occ := float16ToFloat32(binary.LittleEndian.Uint16(resetSlice[i*8+2:]))
		if !(sdf > 0) || occ != 0 {
			t.Fatalf("GPU Reset left stale liquid cell %d: sdf=%.4f occ=%.4f", i, sdf, occ)
		}
	}

	if err := gl.Close(); err != nil || gl.Close() != nil {
		t.Fatal("GPULiquidDomain idempotent Close failed")
	}
	if gl.Texture() != nil || gl.ParticleBuffer() != nil {
		t.Fatal("GPU resources must be nil after Close")
	}
	enc = dev.BeginEncoder()
	if err := gl.Step(enc); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Step after Close = %v, want ErrDeviceLost", err)
	}
	if err := gl.Reset(enc); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Reset after Close = %v, want ErrDeviceLost", err)
	}
	_ = enc.Finish()

	// 2. Compute-unavailable CPU fallback + Reset updates Texture().
	noCompute := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{Texture3D: true}})
	defer noCompute.Close()
	fb, err := gpufluid.NewGPULiquidDomain(nil, noCompute.Device(), cfg, gpufluid.GPULiquidOptions{Label: "fallback"})
	if err != nil {
		t.Fatalf("NewGPULiquidDomain fallback: %v", err)
	}
	defer fb.Close()
	if fb.UsesGPU() || fb.CPUDomain() == nil || fb.Texture() == nil {
		t.Fatal("expected CPU fallback with valid 3D texture")
	}
	if n, err := fb.Fill(fillSrc); err != nil || n == 0 {
		t.Fatalf("fallback Fill: n=%d err=%v", n, err)
	}
	for range 4 {
		if err := fb.Step(nil); err != nil {
			t.Fatalf("fallback Step: %v", err)
		}
	}
	if fb.StepCount() != 4 {
		t.Fatalf("fallback StepCount = %d, want 4", fb.StepCount())
	}
	if err := fb.Reset(nil); err != nil {
		t.Fatalf("fallback Reset: %v", err)
	}
	if fb.ParticleCount() != 0 || fb.StepCount() != 0 {
		t.Fatalf("fallback after Reset: particles=%d steps=%d", fb.ParticleCount(), fb.StepCount())
	}
	fbResetSlice := readTextureSlice(t, noCompute.Device(), fb.Texture(), cfg.NX, cfg.NY, 4)
	for i := range cfg.NX * cfg.NY {
		sdf := float16ToFloat32(binary.LittleEndian.Uint16(fbResetSlice[i*8:]))
		if !(sdf > 0) {
			t.Fatalf("CPU fallback Reset left stale negative SDF %.4f at cell %d", sdf, i)
		}
	}

	// 3. Nil device headless CPU fallback.
	headless, err := gpufluid.NewGPULiquidDomain(nil, nil, cfg, gpufluid.GPULiquidOptions{})
	if err != nil {
		t.Fatalf("NewGPULiquidDomain(nil): %v", err)
	}
	if headless.UsesGPU() || headless.Texture() != nil || headless.CPUDomain() == nil {
		t.Fatal("expected pure CPU fallback for nil device")
	}
	if _, err := headless.Fill(fillSrc); err != nil {
		t.Fatalf("headless Fill: %v", err)
	}
	if err := headless.Step(nil); err != nil {
		t.Fatalf("headless Step: %v", err)
	}
	if err := headless.Close(); err != nil || headless.Close() != nil {
		t.Fatal("headless idempotent Close failed")
	}
	if err := headless.Step(nil); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("headless Step after Close = %v, want ErrDeviceLost", err)
	}
}
