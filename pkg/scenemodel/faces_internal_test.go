package scenemodel

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// The corners a per-corner lightmap UV set gives vertices of their own stay in the order of the triangles, so the polygons hold.
func TestExpandMeshWithCornerUV2KeepsFaces(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
		Faces:     []uint32{4},
	}
	out, err := expandMeshWithCornerUV2(m, make([]math3d.Vec2, 6))
	if err != nil {
		t.Fatal(err)
	}
	if !out.FacesValid() || !slices.Equal(out.Faces, m.Faces) {
		t.Fatalf("Faces = %v on %d vertices, want [4]", out.Faces, len(out.Positions))
	}
}
