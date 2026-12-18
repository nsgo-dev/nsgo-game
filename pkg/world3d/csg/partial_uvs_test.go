package csg_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// cornerUVs returns a function that fails t on err and otherwise returns the position and UV of every triangle corner of s's mesh, in index order.
func cornerUVs(t *testing.T) func(s *csg.Solid, err error) ([]math3d.Vec3, []math3d.Vec2) {
	return func(s *csg.Solid, err error) ([]math3d.Vec3, []math3d.Vec2) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		m := s.ToMesh().Mesh
		pos := make([]math3d.Vec3, len(m.Indices))
		uvs := make([]math3d.Vec2, len(m.Indices))
		for k, idx := range m.Indices {
			pos[k], uvs[k] = m.Positions[idx], m.UVs[idx]
		}
		return pos, uvs
	}
}

// TestFromMeshPartialUVs checks that FromMeshPartialUVs keeps the UVs of the vertices hasUV marks and gives every other vertex exactly the UV FromMesh gives a mesh without UVs (#3738).
func TestFromMeshPartialUVs(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	m := box.ToMesh().Mesh
	bare := m
	bare.UVs = nil
	corners := cornerUVs(t)
	ownPos, own := corners(csg.FromMesh(m, 0))
	_, projected := corners(csg.FromMesh(bare, 0))
	if len(own) != len(projected) {
		t.Fatalf("%d corners with UVs and %d without", len(own), len(projected))
	}

	// The vertices on the +X side keep their UVs; the rest are projected.
	hasUV := make([]bool, len(m.Positions))
	for i, p := range m.Positions {
		hasUV[i] = p.X > 0
	}
	pos, got := corners(csg.FromMeshPartialUVs(m, hasUV, 0))
	if len(got) != len(own) {
		t.Fatalf("%d corners, want %d", len(got), len(own))
	}
	kept, moved := 0, 0
	for k := range got {
		if pos[k] != ownPos[k] {
			t.Fatalf("corner %d at %v, want %v", k, pos[k], ownPos[k])
		}
		want := projected[k]
		if pos[k].X > 0 {
			want = own[k]
			kept++
		} else {
			moved++
		}
		if got[k] != want {
			t.Fatalf("corner %d at %v has UV %v, want %v", k, pos[k], got[k], want)
		}
	}
	if kept == 0 || moved == 0 {
		t.Fatalf("%d kept and %d projected corners, want some of each", kept, moved)
	}

	// A nil hasUV is FromMesh, and one that marks no vertex projects every vertex.
	if _, all := corners(csg.FromMeshPartialUVs(m, nil, 0)); !slices.Equal(all, own) {
		t.Fatal("a nil hasUV does not keep every UV")
	}
	if _, none := corners(csg.FromMeshPartialUVs(m, make([]bool, len(m.Positions)), 0)); !slices.Equal(none, projected) {
		t.Fatal("a hasUV that marks no vertex does not project every vertex")
	}

	for name, tc := range map[string]struct {
		m     render3d.Mesh
		hasUV []bool
	}{
		"short hasUV":   {m, hasUV[1:]},
		"hasUV, no UVs": {bare, hasUV},
		"invalid mesh":  {render3d.Mesh{Positions: m.Positions, Indices: []uint32{0, 1, uint32(len(m.Positions))}}, nil},
	} {
		if _, err := csg.FromMeshPartialUVs(tc.m, tc.hasUV, 0); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("%s: error = %v, want ErrInvalidInput", name, err)
		}
	}
}
