package render3d_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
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

	// WeldVertices(posTol > 0) welds matching ExtraColors within tolerance and keeps seams apart.
	tolMesh := quad()
	tolMesh.Positions[4] = math3d.Vec3{X: 1e-4}
	tolMesh.ExtraColors[0][4] = tolMesh.ExtraColors[0][0]
	tolMesh.ExtraColors[0][5] = math3d.Vec4{X: 0.99, Y: 0.99, Z: 0.99, W: 1} // distinct seam on vertex 5 vs 2
	copy(tolMesh.Custom["_XFORM"].Data[4*16:5*16], tolMesh.Custom["_XFORM"].Data[0:16])
	copy(tolMesh.Custom["_XFORM"].Data[5*16:6*16], tolMesh.Custom["_XFORM"].Data[2*16:3*16])
	if err := tolMesh.WeldVertices(1e-3); err != nil {
		t.Fatal(err)
	}
	if len(tolMesh.Positions) != 5 || len(tolMesh.ExtraColors[0]) != 5 {
		t.Fatalf("WeldVertices(1e-3) kept %d verts and %d extra colors, want 5 (v4 welded to v0, v5 kept apart)",
			len(tolMesh.Positions), len(tolMesh.ExtraColors[0]))
	}

	// MergeMeshes returns ErrInvalidMesh when ExtraColors presence mismatches.
	noExtra := same
	noExtra.ExtraColors = nil
	if _, err := render3d.MergeMeshes([]render3d.Mesh{same, noExtra}, false); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("MergeMeshes mismatched ExtraColors = %v, want ErrInvalidMesh", err)
	}

	// SliceMesh interpolates ExtraColors at the cut plane.
	sliceSrc := render3d.Mesh{
		Positions:   []math3d.Vec3{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 0, Y: 2}},
		ExtraColors: [][]math3d.Vec4{{{X: 0, Y: 0, Z: 0, W: 1}, {X: 1, Y: 0, Z: 0, W: 1}, {X: 0, Y: 1, Z: 0, W: 1}}},
	}
	sliced, err := render3d.SliceMesh(sliceSrc, render3d.DeformAxisY, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(sliced.ExtraColors) != 1 || len(sliced.ExtraColors[0]) != len(sliced.Positions) {
		t.Fatalf("SliceMesh ExtraColors len = %d, want %d", len(sliced.ExtraColors[0]), len(sliced.Positions))
	}
	foundMid := false
	for i, p := range sliced.Positions {
		// Not negated: this selects cut vertices, and a NaN position must not count as one.
		if math.Abs(float64(p.Y-1)) < 1e-5 {
			foundMid = true
			if !(math.Abs(float64(sliced.ExtraColors[0][i].Y-0.5)) <= 1e-5) {
				t.Fatalf("SliceMesh cut vertex %d ExtraColors = %v, want Y=0.5", i, sliced.ExtraColors[0][i])
			}
		}
	}
	if !foundMid {
		t.Fatal("SliceMesh did not insert cut vertices at Y=1")
	}

	// TessellateMesh interpolates ExtraColors at inserted edge midpoints.
	tess, err := render3d.TessellateMesh(sliceSrc, 1.5, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(tess.ExtraColors) != 1 || len(tess.ExtraColors[0]) != len(tess.Positions) || len(tess.Positions) <= len(sliceSrc.Positions) {
		t.Fatalf("TessellateMesh verts=%d extraColors=%v", len(tess.Positions), len(tess.ExtraColors[0]))
	}
	for i, p := range tess.Positions {
		if math.IsNaN(float64(p.X)) || math.IsNaN(float64(p.Y)) {
			t.Fatalf("TessellateMesh position %d = %v, want finite", i, p)
		}
		if math.Abs(float64(p.X-1)) < 1e-5 && math.Abs(float64(p.Y)) < 1e-5 {
			if !(math.Abs(float64(tess.ExtraColors[0][i].X-0.5)) <= 1e-5) {
				t.Fatalf("TessellateMesh midpoint ExtraColors = %v, want X=0.5", tess.ExtraColors[0][i])
			}
		}
	}

	// SkinnedMeshFromGLTF forwards COLOR_1 into SkinnedMesh.ExtraColors.
	c0 := []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}}
	c1Set := []math3d.Vec4{{X: 0.2, Y: 0.3, Z: 0.4, W: 1}, {X: 0.5, Y: 0.6, Z: 0.7, W: 1}, {X: 0.8, Y: 0.9, Z: 0.1, W: 1}}
	prim := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Joints0:   [][4]uint16{{}, {}, {}},
		Weights0:  []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
		Colors0:   c0,
		Colors:    [][]math3d.Vec4{c0, c1Set},
	}
	sm, err := render3d.SkinnedMeshFromGLTF(prim, gltf.Skin{Joints: []int{0}})
	if err != nil {
		t.Fatalf("SkinnedMeshFromGLTF with COLOR_1: %v", err)
	}
	if len(sm.ExtraColors) != 1 || !slices.Equal(sm.ExtraColors[0], c1Set) {
		t.Fatalf("SkinnedMeshFromGLTF ExtraColors = %v, want [%v]", sm.ExtraColors, c1Set)
	}
}
