package render3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// uvRun returns n UVs whose U counts up from start.
func uvRun(start float32, n int) []math3d.Vec2 {
	out := make([]math3d.Vec2, n)
	for i := range out {
		out[i] = math3d.Vec2{X: start + float32(i), Y: 0.5}
	}
	return out
}

// TestMeshValidateExtraUVs checks that Mesh.Validate and SkinnedMesh.Validate accept extra UV sets that are empty or have one finite entry per position and refuse a set of another length or with a non-finite value (#4075).
func TestMeshValidateExtraUVs(t *testing.T) {
	tri := func(sets ...[]math3d.Vec2) render3d.Mesh {
		return render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, ExtraUVs: sets}
	}
	if err := tri(nil, uvRun(0, 3)).Validate(); err != nil {
		t.Fatalf("Validate(empty set, full set) = %v", err)
	}
	if err := tri(uvRun(0, 2)).Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("Validate(2 UVs for 3 positions) = %v, want ErrInvalidMesh", err)
	}
	nan := uvRun(0, 3)
	nan[1].Y = float32(math.NaN())
	if err := tri(uvRun(0, 3), nan).Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("Validate(NaN UV) = %v, want ErrInvalidMesh", err)
	}
	sm := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Joints:    make([][4]uint16, 3),
		Weights:   []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
		ExtraUVs:  [][]math3d.Vec2{uvRun(0, 1)},
	}
	if err := sm.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SkinnedMesh.Validate(1 UV for 3 positions) = %v, want ErrInvalidMesh", err)
	}
}

// TestGenerateNormalsKeepsExtraUVs checks that flat shading gives each triangle corner its source vertex's extra UVs, keeping an empty set empty, and that smooth shading keeps apart vertices at one position that differ only in an extra UV set (#4075).
func TestGenerateNormalsKeepsExtraUVs(t *testing.T) {
	quad := func(third []math3d.Vec2) render3d.Mesh {
		return render3d.Mesh{
			Positions: []math3d.Vec3{{}, {X: 1}, {X: 1, Z: -1}, {Z: -1}, {}, {X: 1, Z: -1}},
			Indices:   []uint32{0, 1, 2, 3, 4, 5},
			ExtraUVs:  [][]math3d.Vec2{nil, third},
		}
	}

	flat := quad(uvRun(10, 6))
	flat.Indices = []uint32{2, 1, 0}
	if err := flat.GenerateNormals(false, 0); err != nil {
		t.Fatal(err)
	}
	want := []math3d.Vec2{{X: 12, Y: 0.5}, {X: 11, Y: 0.5}, {X: 10, Y: 0.5}}
	if len(flat.ExtraUVs) != 2 || flat.ExtraUVs[0] != nil || !slices.Equal(flat.ExtraUVs[1], want) {
		t.Fatalf("flat ExtraUVs = %v, want [nil %v]", flat.ExtraUVs, want)
	}

	smooth := quad(uvRun(10, 6))
	if err := smooth.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if len(smooth.Positions) != 6 || len(smooth.ExtraUVs[1]) != 6 {
		t.Fatalf("smooth kept %d vertices and %d extra UVs, want 6 kept apart by TEXCOORD_3", len(smooth.Positions), len(smooth.ExtraUVs[1]))
	}
	for i, v := range smooth.Indices {
		if got := smooth.ExtraUVs[1][v]; got.X != 10+float32(i) {
			t.Fatalf("corner %d reads extra UV %v, want U %d", i, got, 10+i)
		}
	}

	shared := uvRun(10, 6)
	shared[4], shared[5] = shared[0], shared[2]
	same := quad(shared)
	if err := same.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if len(same.Positions) != 4 || len(same.ExtraUVs[1]) != 4 || same.ExtraUVs[0] != nil {
		t.Fatalf("smooth kept %d vertices and ExtraUVs %v, want shared corners welded to 4", len(same.Positions), same.ExtraUVs)
	}
}

// TestSplitMeshSpatialXZKeepsExtraUVs checks that each chunk carries its own vertices' extra UVs (#4075).
func TestSplitMeshSpatialXZKeepsExtraUVs(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Z: -1}, {X: 10}, {X: 11}, {X: 10, Z: -1}},
		ExtraUVs:  [][]math3d.Vec2{uvRun(0, 6)},
	}
	chunks := render3d.SplitMeshSpatialXZ(m, math3d.Vec3{Z: -1}, math3d.Vec3{X: 11}, 2, 1)
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	var got []math3d.Vec2
	for _, c := range chunks {
		if err := c.Mesh.Validate(); err != nil {
			t.Fatal(err)
		}
		got = append(got, c.Mesh.ExtraUVs[0]...)
	}
	if !slices.Equal(got, m.ExtraUVs[0]) {
		t.Fatalf("chunks hold extra UVs %v, want %v", got, m.ExtraUVs[0])
	}
}

// TestSkinnedMeshFromGLTFKeepsExtraUVs checks that SkinnedMeshFromGLTF forwards TEXCOORD_2 and up as ExtraUVs (#4075).
func TestSkinnedMeshFromGLTFKeepsExtraUVs(t *testing.T) {
	uv0, uv1, uv2 := uvRun(0, 3), uvRun(10, 3), uvRun(20, 3)
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Positions:  []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		TexCoords0: uv0,
		TexCoords1: uv1,
		TexCoords:  [][]math3d.Vec2{uv0, uv1, uv2},
		Joints0:    make([][4]uint16, 3),
		Weights0:   []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
	}
	sm, err := render3d.SkinnedMeshFromGLTF(prim, gltf.Skin{Joints: []int{0}})
	if err != nil {
		t.Fatal(err)
	}
	if len(sm.ExtraUVs) != 1 || !slices.Equal(sm.ExtraUVs[0], uv2) {
		t.Fatalf("ExtraUVs = %v, want [%v]", sm.ExtraUVs, uv2)
	}
}
