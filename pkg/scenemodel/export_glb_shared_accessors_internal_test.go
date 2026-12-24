package scenemodel

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// TestAddGeometryAccessorMatchesEveryField checks that addGeometryAccessor returns an earlier accessor only when component type, type, count, normalization, bounds, bufferView target, byte stride and bytes all match, and writes a bufferView only for a new accessor (#5036).
func TestAddGeometryAccessorMatchesEveryField(t *testing.T) {
	data := []byte{0, 0, 128, 63, 0, 0, 0, 64, 0, 0, 64, 64, 0, 0, 128, 64}
	base := exportGLTFAccessor{ComponentType: int(gltf.ComponentFloat), Count: 4, Type: string(gltf.AccessorScalar), Min: []float32{1}, Max: []float32{4}}
	e := newGLBExporter(&Built{}, ExportOptions{})
	first := e.addGeometryAccessor(base, data, 34962, 0)
	if got := e.addGeometryAccessor(base, append([]byte(nil), data...), 34962, 0); got != first || len(e.accessors) != 1 || len(e.bufferViews) != 1 {
		t.Fatalf("identical accessor is %d of %d accessors and %d bufferViews, want %d of 1 and 1", got, len(e.accessors), len(e.bufferViews), first)
	}
	for _, tc := range []struct {
		name           string
		acc            exportGLTFAccessor
		data           []byte
		target, stride int
	}{
		{"component type", exportGLTFAccessor{ComponentType: int(gltf.ComponentUnsignedInt), Count: 4, Type: base.Type, Min: base.Min, Max: base.Max}, data, 34962, 0},
		{"normalized", exportGLTFAccessor{ComponentType: base.ComponentType, Normalized: true, Count: 4, Type: base.Type, Min: base.Min, Max: base.Max}, data, 34962, 0},
		{"type", exportGLTFAccessor{ComponentType: base.ComponentType, Count: 1, Type: string(gltf.AccessorVec4)}, data, 34962, 0},
		{"count", exportGLTFAccessor{ComponentType: base.ComponentType, Count: 2, Type: base.Type, Min: base.Min, Max: base.Max}, data, 34962, 0},
		{"no bounds", exportGLTFAccessor{ComponentType: base.ComponentType, Count: 4, Type: base.Type}, data, 34962, 0},
		{"other max", exportGLTFAccessor{ComponentType: base.ComponentType, Count: 4, Type: base.Type, Min: base.Min, Max: []float32{5}}, data, 34962, 0},
		{"target", base, data, 34963, 0},
		{"stride", base, data, 34962, 8},
		{"one bit", base, append(append([]byte(nil), data[:15]...), 65), 34962, 0},
	} {
		n := len(e.accessors)
		if got := e.addGeometryAccessor(tc.acc, tc.data, tc.target, tc.stride); got != n || len(e.bufferViews) != n+1 {
			t.Errorf("%s: accessor %d with %d bufferViews, want new accessor %d with %d", tc.name, got, len(e.bufferViews), n, n+1)
		}
		if got := e.addGeometryAccessor(tc.acc, tc.data, tc.target, tc.stride); got != n {
			t.Errorf("%s: repeating it gives accessor %d, want %d", tc.name, got, n)
		}
	}
	// Bounds compare bit for bit, so -0 and +0 stay apart even though they compare equal.
	zero := exportGLTFAccessor{ComponentType: base.ComponentType, Count: 4, Type: base.Type, Min: []float32{0}, Max: []float32{4}}
	z := e.addGeometryAccessor(zero, data, 0, 0)
	zero.Min = []float32{float32(math.Copysign(0, -1))}
	if got := e.addGeometryAccessor(zero, data, 0, 0); got == z {
		t.Error("min -0 matched min +0")
	}
	if v := e.bufferViews[e.accessors[first].BufferView]; v.Target != 34962 || v.ByteStride != 0 || v.ByteLength != len(data) {
		t.Fatalf("first bufferView %+v", v)
	}
}
