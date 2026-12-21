package gpufluid_test

import (
	"encoding/binary"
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

func TestGPUDomainComputeAndFallback(t *testing.T) {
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
		PressureIterations: 8,
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.35, 0},
		[3]float32{0.45, 0.25, 0.45},
		4.0,
		1.5,
		[3]float32{0, 0.8, 0},
	)

	// 1. GPU compute path on software renderer.
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	gd, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{
		Label:      "test-smoke-gpu",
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

	var sliceData []byte
	dev.ReadTexture(gd.Texture(), gpu.TextureRegion{
		X: 0, Y: 0, Z: 4,
		Width: uint32(cfg.NX), Height: uint32(cfg.NY),
	}, func(data []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		sliceData = slices.Clone(data)
	})
	if len(sliceData) < cfg.NX*cfg.NY*8 {
		t.Fatalf("ReadTexture returned %d bytes, want at least %d", len(sliceData), cfg.NX*cfg.NY*8)
	}
	var maxDens, maxTemp float32
	minTrans := float32(2.0)
	for i := range cfg.NX * cfg.NY {
		off := i * 8
		d := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+0:]))
		tp := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+2:]))
		tr := float16ToFloat32(binary.LittleEndian.Uint16(sliceData[off+4:]))
		if d > maxDens {
			maxDens = d
		}
		if tp > maxTemp {
			maxTemp = tp
		}
		if tr < minTrans {
			minTrans = tr
		}
	}
	if maxDens <= 0.05 || maxTemp <= 0.05 {
		t.Fatalf("expected positive smoke/temperature in 3D texture, got maxDens=%.4f maxTemp=%.4f", maxDens, maxTemp)
	}
	if minTrans >= 0.999 {
		t.Fatalf("expected directional self-shadowing transmittance < 1, got minTrans=%.4f", minTrans)
	}

	enc := dev.BeginEncoder()
	if err := gd.Reset(enc); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if gd.StepCount() != 0 {
		t.Fatalf("StepCount after Reset = %d, want 0", gd.StepCount())
	}
	if err := gd.Close(); err != nil || gd.Close() != nil {
		t.Fatal("idempotent Close failed")
	}
	if gd.Texture() != nil {
		t.Fatal("Texture must be nil after Close")
	}

	// 2. Compute-unavailable CPU fallback (with Texture3D available).
	noCompute := gpu.NewSoftwareRendererWithFeatures(16, 16, gpu.FormatUndefined, gpu.Features{Texture3D: true})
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
	if fb.CPUDomain().TotalDensity() <= 0 {
		t.Fatal("fallback CPU domain produced zero density")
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
}

func TestGPULiquidDomainComputeAndFallback(t *testing.T) {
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
	}
	fillSrc := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{0, 0.15, 0},
		HalfExtents: [3]float32{0.25, 0.2, 0.25},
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

	readMeanY := func() float64 {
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
		var sum float64
		for i := range added {
			y := math.Float32frombits(binary.LittleEndian.Uint32(raw[i*32+4:]))
			if math.IsNaN(float64(y)) || y < -0.51 || y > 0.51 {
				t.Fatalf("particle %d Y out of bounds: %v", i, y)
			}
			sum += float64(y)
		}
		return sum / float64(added)
	}

	y0 := readMeanY()
	for range 6 {
		enc := dev.BeginEncoder()
		if err := gl.Step(enc); err != nil {
			t.Fatalf("GPULiquidDomain.Step: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	y1 := readMeanY()
	if y1 >= y0-0.02 {
		t.Fatalf("GPU liquid did not fall under gravity: y0=%.4f y1=%.4f", y0, y1)
	}

	var sliceData []byte
	dev.ReadTexture(gl.Texture(), gpu.TextureRegion{
		X: 0, Y: 0, Z: 4,
		Width: uint32(cfg.NX), Height: uint32(cfg.NY),
	}, func(data []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		sliceData = slices.Clone(data)
	})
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

	if err := gl.Close(); err != nil || gl.Close() != nil {
		t.Fatal("GPULiquidDomain idempotent Close failed")
	}
	if gl.Texture() != nil || gl.ParticleBuffer() != nil {
		t.Fatal("GPU resources must be nil after Close")
	}

	// 2. Compute-unavailable CPU fallback.
	noCompute := gpu.NewSoftwareRendererWithFeatures(16, 16, gpu.FormatUndefined, gpu.Features{Texture3D: true})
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
}
