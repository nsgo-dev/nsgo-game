package render3d_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestAppendInstanceDataDeterministic(t *testing.T) {
	m := math3d.Translate(math3d.Vec3{X: 2, Y: 3, Z: 4})
	got := render3d.AppendInstanceData(nil, []math3d.Mat4{m}, []core.Color{0x11223344}, []math3d.Vec4{{X: 5, Y: 6, Z: 7, W: 8}})
	if len(got) != render3d.InstanceStride {
		t.Fatalf("packed length %d, want %d", len(got), render3d.InstanceStride)
	}
	if binary.LittleEndian.Uint32(got[render3d.InstanceModelOffset+12:]) != math.Float32bits(0) {
		t.Fatalf("unexpected matrix bytes")
	}
	if got[render3d.InstanceColorOffset] != 0x11 || got[render3d.InstanceColorOffset+3] != 0x44 {
		t.Fatalf("color bytes = %x, want 11223344", got[render3d.InstanceColorOffset:render3d.InstanceColorOffset+4])
	}
	if v := math.Float32frombits(binary.LittleEndian.Uint32(got[render3d.InstanceCustomOffset:])); v != 5 {
		t.Fatalf("custom x = %v, want 5", v)
	}
	again := render3d.AppendInstanceData(nil, []math3d.Mat4{m}, []core.Color{0x11223344}, []math3d.Vec4{{X: 5, Y: 6, Z: 7, W: 8}})
	if string(got) != string(again) {
		t.Fatal("packing is not deterministic")
	}
}

func TestMultiMeshValidationAndCount(t *testing.T) {
	m := render3d.MultiMesh{Transforms: make([]math3d.Mat4, 2), VisibleInstanceCount: 99}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := m.Count(); got != 2 {
		t.Fatalf("Count = %d, want 2", got)
	}
	m.Colors = []core.Color{0}
	if err := m.Validate(); err == nil {
		t.Fatal("expected color length error")
	}
	m.Colors = nil
	m.VisibleInstanceCount = -1
	if err := m.Validate(); err == nil {
		t.Fatal("expected negative visible count error")
	}
}

func TestInstancedMeshLayout(t *testing.T) {
	layout := render3d.InstancedMeshLayout()
	if layout.Stride != render3d.InstanceStride || len(layout.Attributes) != 6 {
		t.Fatalf("layout = %#v", layout)
	}
	if layout.StepMode != gpu.StepInstance {
		t.Fatalf("step mode = %d", layout.StepMode)
	}
}
