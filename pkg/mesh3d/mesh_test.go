package mesh3d_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func TestUses32BitIndicesKeepsRestartIndexFree(t *testing.T) {
	for _, tt := range []struct {
		vertices int
		want     bool
		size     int
	}{
		{vertices: 3, want: false, size: 8},
		{vertices: 0xFFFF, want: false, size: 8},
		{vertices: 0x10000, want: true, size: 12},
	} {
		m := mesh3d.Mesh{Positions: make([]math3d.Vec3, tt.vertices), Indices: []uint32{0, 1, 2}}
		if got := m.Uses32BitIndices(); got != tt.want {
			t.Errorf("%d vertices: Uses32BitIndices = %v, want %v", tt.vertices, got, tt.want)
		}
		if got := m.IndexDataSize(); got != tt.size {
			t.Errorf("%d vertices: IndexDataSize = %d, want %d", tt.vertices, got, tt.size)
		}
		if got := len(m.AppendIndexData(nil)); got != tt.size {
			t.Errorf("%d vertices: AppendIndexData wrote %d bytes, want %d", tt.vertices, got, tt.size)
		}
	}
}

func TestGeometryErrorsWrapErrInvalidMesh(t *testing.T) {
	bad := mesh3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}}}
	if err := bad.Validate(); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("Validate = %v, want ErrInvalidMesh", err)
	}
	if err := bad.GenerateNormals(true, 0); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("GenerateNormals = %v, want ErrInvalidMesh", err)
	}
	if _, err := bad.Subdivide(1); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("Subdivide = %v, want ErrInvalidMesh", err)
	}
}

func TestSubdivideSplitsEachTriangleIntoFour(t *testing.T) {
	tri := mesh3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}}
	out, err := tri.Subdivide(2)
	if err != nil {
		t.Fatalf("Subdivide: %v", err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("subdivided mesh: %v", err)
	}
	if got := len(out.Indices) / 3; got != 16 {
		t.Errorf("triangles = %d, want 16", got)
	}
	if len(out.Normals) != len(out.Positions) {
		t.Errorf("%d normals for %d positions", len(out.Normals), len(out.Positions))
	}
}
