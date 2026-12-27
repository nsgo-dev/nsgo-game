package mesh3d_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func TestAppendVertexDataCombinations(t *testing.T) {
	pos := []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -4, Y: 5.5, Z: 6}, {X: 0, Y: -1, Z: 2}}
	nrm := []math3d.Vec3{{X: 0, Y: 1, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}}
	uvs := []math3d.Vec2{{X: 0.25, Y: 0.75}, {X: 1, Y: 0}, {X: 0.5, Y: 0.5}}

	for _, tc := range []struct {
		name string
		n    []math3d.Vec3
		uv   []math3d.Vec2
	}{
		{"pos_only", nil, nil},
		{"pos_nrm", nrm, nil},
		{"pos_uv", nil, uvs},
		{"pos_nrm_uv", nrm, uvs},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mesh3d.Mesh{Positions: pos, Normals: tc.n, UVs: tc.uv}
			got := m.AppendVertexData([]byte{0xde, 0xad})
			if len(got) != 2+len(pos)*mesh3d.VertexStride {
				t.Fatalf("len = %d, want %d", len(got), 2+len(pos)*mesh3d.VertexStride)
			}
			if got[0] != 0xde || got[1] != 0xad {
				t.Fatalf("prefix corrupted: %x", got[:2])
			}
			want := make([]byte, len(pos)*mesh3d.VertexStride)
			for i, p := range pos {
				off := i * mesh3d.VertexStride
				binary.LittleEndian.PutUint32(want[off+0:], math.Float32bits(p.X))
				binary.LittleEndian.PutUint32(want[off+4:], math.Float32bits(p.Y))
				binary.LittleEndian.PutUint32(want[off+8:], math.Float32bits(p.Z))
				if tc.n != nil {
					binary.LittleEndian.PutUint32(want[off+12:], math.Float32bits(tc.n[i].X))
					binary.LittleEndian.PutUint32(want[off+16:], math.Float32bits(tc.n[i].Y))
					binary.LittleEndian.PutUint32(want[off+20:], math.Float32bits(tc.n[i].Z))
				}
				if tc.uv != nil {
					binary.LittleEndian.PutUint32(want[off+24:], math.Float32bits(tc.uv[i].X))
					binary.LittleEndian.PutUint32(want[off+28:], math.Float32bits(tc.uv[i].Y))
				}
			}
			if !bytes.Equal(got[2:], want) {
				t.Fatalf("AppendVertexData mismatch")
			}
		})
	}
}

func TestGenerateSmoothNormalsCreaseAndUnlimited(t *testing.T) {
	// Cube with sharp 90-degree edges: unlimited smooth averages corners, 45-degree crease splits faces.
	box, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("BoxMesh: %v", err)
	}
	smooth := box
	smooth.Normals = nil
	if err := smooth.GenerateNormals(true, 0); err != nil {
		t.Fatalf("GenerateNormals(smooth, 0): %v", err)
	}
	if err := smooth.Validate(); err != nil {
		t.Fatalf("smooth Validate: %v", err)
	}
	for i, n := range smooth.Normals {
		if !math3d.ApproxEqual(n.Len(), 1, 1e-4) {
			t.Fatalf("smooth normal[%d] len = %v", i, n.Len())
		}
	}

	creased := box
	creased.Normals = nil
	if err := creased.GenerateNormals(true, math3d.DegToRad(45)); err != nil {
		t.Fatalf("GenerateNormals(smooth, 45deg): %v", err)
	}
	if err := creased.Validate(); err != nil {
		t.Fatalf("creased Validate: %v", err)
	}
	if len(creased.Positions) != 24 {
		t.Fatalf("creased box vertices = %d, want 24", len(creased.Positions))
	}
}
