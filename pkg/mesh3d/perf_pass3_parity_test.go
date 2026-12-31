package mesh3d_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func TestPass3Mesh3DParity(t *testing.T) {
	// 1. MikkTSpace tangents on indexed grid must produce unit orthogonal frames with valid W.
	m := benchGridMesh(16)
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatalf("GenerateMikkTSpaceTangents: %v", err)
	}
	if len(m.Tangents) != len(m.Positions) {
		t.Fatalf("tangents len=%d, want %d", len(m.Tangents), len(m.Positions))
	}
	for i, tan := range m.Tangents {
		v := math3d.Vec3{X: tan.X, Y: tan.Y, Z: tan.Z}
		if !math3d.ApproxEqual(v.Len(), 1, 1e-4) {
			t.Fatalf("tangent[%d] not unit: %v", i, tan)
		}
		if tan.W != 1 && tan.W != -1 {
			t.Fatalf("tangent[%d].W = %v, want ±1", i, tan.W)
		}
		if !(math.Abs(float64(v.Dot(m.Normals[i]))) <= 1e-3) {
			t.Fatalf("tangent[%d] not orthogonal to normal: dot=%v", i, v.Dot(m.Normals[i]))
		}
	}

	// 2. WeldVertices(0) on unrolled grid must recover exact vertex count and valid mesh.
	unrolled := mesh3d.Mesh{
		Positions: make([]math3d.Vec3, len(m.Indices)),
		Normals:   make([]math3d.Vec3, len(m.Indices)),
		UVs:       make([]math3d.Vec2, len(m.Indices)),
	}
	for i, idx := range m.Indices {
		unrolled.Positions[i] = m.Positions[idx]
		unrolled.Normals[i] = m.Normals[idx]
		unrolled.UVs[i] = m.UVs[idx]
	}
	if err := unrolled.WeldVertices(0); err != nil {
		t.Fatalf("WeldVertices(0): %v", err)
	}
	if len(unrolled.Positions) != len(m.Positions) {
		t.Fatalf("welded positions=%d, want %d", len(unrolled.Positions), len(m.Positions))
	}
	if err := unrolled.Validate(); err != nil {
		t.Fatalf("welded Validate: %v", err)
	}

	// 3. AppendIndexData 16-bit (with odd tail) and 32-bit (>65535 vertices) byte parity.
	for _, n := range []int{5, 17, 65537} {
		idxCount := 9 // non-multiple of 4
		positions := make([]math3d.Vec3, n)
		indices := make([]uint32, idxCount)
		for i := range idxCount {
			indices[i] = uint32((i * 7) % n)
		}
		tm := mesh3d.Mesh{Positions: positions, Indices: indices}
		got := tm.AppendIndexData([]byte{0xaa})
		var want []byte
		want = append(want, 0xaa)
		if tm.Uses32BitIndices() {
			for _, idx := range indices {
				want = binary.LittleEndian.AppendUint32(want, idx)
			}
		} else {
			for _, idx := range indices {
				want = binary.LittleEndian.AppendUint16(want, uint16(idx))
			}
			for (len(want)-1)%4 != 0 {
				want = append(want, 0)
			}
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("AppendIndexData(n=%d) mismatch: got %x want %x", n, got, want)
		}
	}
}
