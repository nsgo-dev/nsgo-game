package particles

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSimulatedEmitter3DCPUPathUploadsFlipbookInstances checks that on a device without compute, as under nsgotest.NoGPUCompute, a flipbook definition drawn through SimulatedEmitter3D uploads 56-byte flipbook instances with each particle's UV sub-rect, and reports that Draw needs the flipbook vertex layout, rather than drawing the whole sheet on every particle.
func TestSimulatedEmitter3DCPUPathUploadsFlipbookInstances(t *testing.T) {
	dev := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{}}).Device()
	cfg := Emitter3DConfig{
		MaxParticles: 32,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SizeMin:      0.2,
		SizeMax:      0.2,
		Flipbook:     Flipbook3D{Columns: 4, Rows: 4},
		Seed:         4563,
	}
	s, err := NewSimulatedEmitter3D(nil, dev, cfg, SimulatedEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D: %v", err)
	}
	defer s.Close()
	if s.OnGPU() || !s.Flipbook() {
		t.Fatalf("OnGPU = %v, Flipbook = %v; want the CPU path drawing flipbook instances", s.OnGPU(), s.Flipbook())
	}
	s.Burst(12)
	s.Step(300 * time.Millisecond)
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	if err := s.Prepare(nil, math3d.Vec3{Z: 5}, math3d.Vec3Forward(), camRight, camUp); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if s.cpuDraw.stride != ParticleFlipbookInstanceStride {
		t.Fatalf("instance stride = %d, want %d", s.cpuDraw.stride, ParticleFlipbookInstanceStride)
	}
	uploaded := s.cpuDraw.scratch
	if len(uploaded) != 12*ParticleFlipbookInstanceStride || s.DrawnInstances() != 12 {
		t.Fatalf("uploaded %d bytes for %d instances, want 12 instances of %d bytes", len(uploaded), s.DrawnInstances(), ParticleFlipbookInstanceStride)
	}
	if want := s.CPU().AppendFlipbookInstances(nil, camRight, camUp); !bytes.Equal(uploaded, want) {
		t.Fatal("uploaded instances differ from Emitter3D.AppendFlipbookInstances")
	}
	// 300 ms into a 1 s lifetime over 16 frames, every particle shows frame 4, the first cell of the second row of the 4x4 sheet.
	for i := range 12 {
		rect := uploaded[i*ParticleFlipbookInstanceStride+ParticleFlipbookUVRectOffset:]
		var uv [4]float32
		for k := range uv {
			uv[k] = math.Float32frombits(binary.LittleEndian.Uint32(rect[4*k:]))
		}
		if uv != [4]float32{0, 0.25, 0.25, 0.25} {
			t.Fatalf("instance %d UV rect = %v, want [0 0.25 0.25 0.25]", i, uv)
		}
	}
}
