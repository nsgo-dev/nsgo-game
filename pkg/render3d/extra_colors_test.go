package render3d_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestMeshValidateExtraColorsAndMAT4 checks that Mesh.Validate and SkinnedMesh.Validate accept well-formed ExtraColors and 16-component MAT4 custom attributes and reject count mismatches or non-finite values (#4853).
func TestMeshValidateExtraColorsAndMAT4(t *testing.T) {
	pos := []math3d.Vec3{{}, {X: 1}, {Y: 1}}
	nan := float32(math.NaN())
	validColor := []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}}
	validMat4 := make([]float32, 3*16)
	for i := range validMat4 {
		validMat4[i] = float32(i)
	}

	m := render3d.Mesh{
		Positions:   pos,
		ExtraColors: [][]math3d.Vec4{validColor, nil, validColor},
		Custom:      map[string]render3d.VertexAttribute{"_XFORM": {Components: 16, Data: validMat4}},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("valid mesh with ExtraColors and MAT4 custom attribute: %v", err)
	}

	sm := render3d.SkinnedMesh{
		Positions:   pos,
		Joints:      [][4]uint16{{}, {}, {}},
		Weights:     []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
		JointCount:  1,
		ExtraColors: [][]math3d.Vec4{validColor},
	}
	if err := sm.Validate(); err != nil {
		t.Fatalf("valid SkinnedMesh with ExtraColors: %v", err)
	}

	for _, tc := range []struct {
		name string
		mesh render3d.Mesh
		want string
	}{
		{
			"extra color count mismatch",
			render3d.Mesh{Positions: pos, ExtraColors: [][]math3d.Vec4{validColor[:2]}},
			"extra colors",
		},
		{
			"extra color non-finite",
			render3d.Mesh{Positions: pos, ExtraColors: [][]math3d.Vec4{{{X: nan, W: 1}, {W: 1}, {W: 1}}}},
			"not finite",
		},
		{
			"MAT4 custom length mismatch",
			render3d.Mesh{Positions: pos, Custom: map[string]render3d.VertexAttribute{"_XFORM": {Components: 16, Data: validMat4[:31]}}},
			"values for 3 vertices",
		},
	} {
		err := tc.mesh.Validate()
		if !errors.Is(err, render3d.ErrInvalidMesh) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Validate() = %v, want ErrInvalidMesh mentioning %q", tc.name, err, tc.want)
		}
	}
}

// TestMeshOpsPreserveExtraColorsAndMAT4 checks that GenerateNormals, WeldVertices, MergeMeshes, ToNonIndexed, FlipWinding, Clone and SplitMeshSpatialXZ carry ExtraColors and MAT4 custom attributes cleanly (#4853).
func TestMeshOpsPreserveExtraColorsAndMAT4(t *testing.T) {
	c1 := func(v float32) math3d.Vec4 { return math3d.Vec4{X: v, Y: 1 - v, Z: 0.5, W: 1} }
	matOf := func(base float32) []float32 {
		out := make([]float32, 16)
		for i := range 16 {
			out[i] = base + float32(i)*0.1
		}
		return out
	}

	quad := func() render3d.Mesh {
		var mData []float32
		for i := range 6 {
			mData = append(mData, matOf(float32(i))...)
		}
		return render3d.Mesh{
			Positions:    []math3d.Vec3{{}, {X: 1}, {X: 1, Z: -1}, {Z: -1}, {}, {X: 1, Z: -1}},
			Indices:      []uint32{0, 1, 2, 3, 4, 5},
			LinearColors: []math3d.Vec4{c1(0), c1(0.2), c1(0.4), c1(0.6), c1(0), c1(0.4)},
			ExtraColors:  [][]math3d.Vec4{{c1(0.1), c1(0.2), c1(0.3), c1(0.4), c1(0.5), c1(0.6)}},
			Custom:       map[string]render3d.VertexAttribute{"_XFORM": {Components: 16, Data: mData}},
		}
	}

	// Flat normals expand corners in index order.
	flat := quad()
	flat.Indices = []uint32{2, 1, 0}
	if err := flat.GenerateNormals(false, 0); err != nil {
		t.Fatal(err)
	}
	if got := flat.ExtraColors[0]; !slices.Equal(got, []math3d.Vec4{c1(0.3), c1(0.2), c1(0.1)}) {
		t.Fatalf("flat ExtraColors[0] = %v", got)
	}

	// Smooth normals keep apart vertices differing only in ExtraColors.
	smooth := quad()
	if err := smooth.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if len(smooth.Positions) != 6 || len(smooth.ExtraColors[0]) != 6 {
		t.Fatalf("smooth welded to %d positions, want 6 kept apart by ExtraColors", len(smooth.Positions))
	}

	// WeldVertices compacts when ExtraColors and MAT4 match, and keeps seams apart when they differ.
	same := quad()
	same.ExtraColors[0][4] = same.ExtraColors[0][0]
	same.ExtraColors[0][5] = same.ExtraColors[0][2]
	copy(same.Custom["_XFORM"].Data[4*16:5*16], same.Custom["_XFORM"].Data[0:16])
	copy(same.Custom["_XFORM"].Data[5*16:6*16], same.Custom["_XFORM"].Data[2*16:3*16])
	if err := same.WeldVertices(0); err != nil {
		t.Fatal(err)
	}
	if len(same.Positions) != 4 || len(same.ExtraColors[0]) != 4 || len(same.Custom["_XFORM"].Data) != 4*16 {
		t.Fatalf("WeldVertices(0) kept %d verts, %d extra colors, %d mat floats; want 4, 4, 64",
			len(same.Positions), len(same.ExtraColors[0]), len(same.Custom["_XFORM"].Data))
	}

	// Non-indexed FlipWinding swaps vertices 1 and 2 in ExtraColors and 16-component Custom.
	nonIdx := same.ToNonIndexed()
	origC1 := nonIdx.ExtraColors[0][1]
	origC2 := nonIdx.ExtraColors[0][2]
	origM1 := slices.Clone(nonIdx.Custom["_XFORM"].Data[16:32])
	origM2 := slices.Clone(nonIdx.Custom["_XFORM"].Data[32:48])
	nonIdx.FlipWinding()
	if nonIdx.ExtraColors[0][1] != origC2 || nonIdx.ExtraColors[0][2] != origC1 {
		t.Fatalf("FlipWinding did not swap ExtraColors[0]")
	}
	if !slices.Equal(nonIdx.Custom["_XFORM"].Data[16:32], origM2) || !slices.Equal(nonIdx.Custom["_XFORM"].Data[32:48], origM1) {
		t.Fatalf("FlipWinding did not swap MAT4 Custom attribute")
	}

	// MergeMeshes preserves ExtraColors and MAT4.
	merged, err := render3d.MergeMeshes([]render3d.Mesh{same, same}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged.ExtraColors) != 1 || len(merged.ExtraColors[0]) != 8 || len(merged.Custom["_XFORM"].Data) != 8*16 {
		t.Fatalf("MergeMeshes: ExtraColors=%d(%d), MAT4=%d", len(merged.ExtraColors), len(merged.ExtraColors[0]), len(merged.Custom["_XFORM"].Data))
	}

	// SplitMeshSpatialXZ preserves ExtraColors and MAT4.
	splitMesh := render3d.Mesh{
		Positions:   []math3d.Vec3{{}, {X: 1}, {Z: -1}, {X: 10}, {X: 11}, {X: 10, Z: -1}},
		ExtraColors: [][]math3d.Vec4{{c1(0), c1(0.2), c1(0.4), c1(0.6), c1(0.8), c1(1)}},
		Custom:      map[string]render3d.VertexAttribute{"_XFORM": {Components: 16, Data: make([]float32, 6*16)}},
	}
	for i := range splitMesh.Custom["_XFORM"].Data {
		splitMesh.Custom["_XFORM"].Data[i] = float32(i)
	}
	chunks := render3d.SplitMeshSpatialXZ(splitMesh, math3d.Vec3{Z: -1}, math3d.Vec3{X: 11}, 2, 1)
	if len(chunks) != 2 {
		t.Fatalf("SplitMeshSpatialXZ returned %d chunks, want 2", len(chunks))
	}
	var gotColors []math3d.Vec4
	for _, ch := range chunks {
		if err := ch.Mesh.Validate(); err != nil {
			t.Fatal(err)
		}
		gotColors = append(gotColors, ch.Mesh.ExtraColors[0]...)
	}
	if !slices.Equal(gotColors, splitMesh.ExtraColors[0]) {
		t.Fatalf("SplitMeshSpatialXZ ExtraColors = %v, want %v", gotColors, splitMesh.ExtraColors[0])
	}
}
