package mesh3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
)

func fullAttributeQuad(xOffset float32, tag float32) mesh3d.Mesh {
	return mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: xOffset + 0, Y: 0, Z: 0},
			{X: xOffset + 1, Y: 0, Z: 0},
			{X: xOffset + 1, Y: 1, Z: 0},
			{X: xOffset + 0, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		UV2s: []math3d.Vec2{
			{X: 0.1 + tag, Y: 0.2}, {X: 0.3 + tag, Y: 0.2}, {X: 0.3 + tag, Y: 0.4}, {X: 0.1 + tag, Y: 0.4},
		},
		Colors: []core.Color{
			core.RGB(0xff0000),
			core.RGB(0x00ff00),
			core.RGB(0x0000ff),
			core.RGB(0xffff00),
		},
		LinearColors: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 0, Y: 1, Z: 0, W: 1},
			{X: 0, Y: 0, Z: 1, W: 1},
			{X: 1, Y: 1, Z: 0, W: 1},
		},
		Tangents: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
		},
		ExtraUVs: [][]math3d.Vec2{
			nil,
			{{X: tag, Y: 1}, {X: tag, Y: 2}, {X: tag, Y: 3}, {X: tag, Y: 4}},
		},
		Custom: map[string]mesh3d.VertexAttribute{
			"_WEIGHT": {
				Format:     mesh3d.VertexAttributeFloat,
				Components: 1,
				Data:       []float32{tag + 1, tag + 2, tag + 3, tag + 4},
			},
			"_MASK": {
				Format:     mesh3d.VertexAttributeUnorm8,
				Components: 2,
				Data:       []float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8},
			},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestMeshGroupValidation(t *testing.T) {
	base := fullAttributeQuad(0, 0)

	// Valid indexed groups including a zero-count group.
	m := base
	m.Groups = []mesh3d.MeshGroup{
		{Start: 0, Count: 3, MaterialIndex: 0},
		{Start: 3, Count: 0, MaterialIndex: 1},
		{Start: 3, Count: 3, MaterialIndex: 2},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("valid indexed groups failed Validate: %v", err)
	}

	// Valid non-indexed groups.
	nonIdx := base.ToNonIndexed()
	nonIdx.Groups = []mesh3d.MeshGroup{
		{Start: 0, Count: 3, MaterialIndex: 0},
		{Start: 3, Count: 3, MaterialIndex: 1},
	}
	if err := nonIdx.Validate(); err != nil {
		t.Fatalf("valid non-indexed groups failed Validate: %v", err)
	}

	badCases := []struct {
		name  string
		group mesh3d.MeshGroup
	}{
		{"negative material", mesh3d.MeshGroup{Start: 0, Count: 3, MaterialIndex: -1}},
		{"unaligned start", mesh3d.MeshGroup{Start: 1, Count: 3, MaterialIndex: 0}},
		{"unaligned count", mesh3d.MeshGroup{Start: 0, Count: 2, MaterialIndex: 0}},
		{"past end", mesh3d.MeshGroup{Start: 3, Count: 6, MaterialIndex: 0}},
		{"start past end", mesh3d.MeshGroup{Start: 9, Count: 0, MaterialIndex: 0}},
		{"uint32 overflow", mesh3d.MeshGroup{Start: math.MaxUint32 - 2, Count: 6, MaterialIndex: 0}},
	}
	for _, tc := range badCases {
		t.Run("indexed/"+tc.name, func(t *testing.T) {
			bad := base
			bad.Groups = []mesh3d.MeshGroup{tc.group}
			if err := bad.Validate(); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Errorf("Validate = %v, want ErrInvalidMesh", err)
			}
		})
		t.Run("non-indexed/"+tc.name, func(t *testing.T) {
			bad := nonIdx
			bad.Groups = []mesh3d.MeshGroup{tc.group}
			if err := bad.Validate(); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Errorf("Validate = %v, want ErrInvalidMesh", err)
			}
		})
	}
}

func TestMergeMeshesAllAttributesAndGroups(t *testing.T) {
	a := fullAttributeQuad(0, 0)
	b := fullAttributeQuad(5, 10)

	merged, err := mesh3d.MergeMeshes([]mesh3d.Mesh{a, b}, true)
	if err != nil {
		t.Fatalf("MergeMeshes: %v", err)
	}
	if err := merged.Validate(); err != nil {
		t.Fatalf("merged.Validate: %v", err)
	}
	if len(merged.Positions) != 8 || len(merged.Indices) != 12 {
		t.Fatalf("merged counts = (%d verts, %d idx), want (8, 12)", len(merged.Positions), len(merged.Indices))
	}
	wantGroups := []mesh3d.MeshGroup{
		{Start: 0, Count: 6, MaterialIndex: 0},
		{Start: 6, Count: 6, MaterialIndex: 1},
	}
	if !slices.Equal(merged.Groups, wantGroups) {
		t.Errorf("Groups = %+v, want %+v", merged.Groups, wantGroups)
	}
	if len(merged.Normals) != 8 || len(merged.UVs) != 8 || len(merged.UV2s) != 8 ||
		len(merged.Colors) != 8 || len(merged.LinearColors) != 8 || len(merged.Tangents) != 8 {
		t.Fatalf("optional attribute lengths not preserved")
	}
	if len(merged.ExtraUVs) != 2 || merged.ExtraUVs[0] != nil || len(merged.ExtraUVs[1]) != 8 {
		t.Fatalf("ExtraUVs = %v, want [nil, len 8]", merged.ExtraUVs)
	}
	if merged.ExtraUVs[1][4] != (math3d.Vec2{X: 10, Y: 1}) {
		t.Errorf("ExtraUVs[1][4] = %v, want (10, 1)", merged.ExtraUVs[1][4])
	}
	if got := merged.Custom["_WEIGHT"].Data; !slices.Equal(got, []float32{1, 2, 3, 4, 11, 12, 13, 14}) {
		t.Errorf("_WEIGHT = %v", got)
	}
	if got := merged.Custom["_MASK"]; got.Format != mesh3d.VertexAttributeUnorm8 || got.Components != 2 || len(got.Data) != 16 {
		t.Errorf("_MASK = %+v", got)
	}
	wantIdx := []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7}
	if !slices.Equal(merged.Indices, wantIdx) {
		t.Errorf("Indices = %v, want %v", merged.Indices, wantIdx)
	}

	// buildGroups: false preserves and shifts existing groups.
	a.Groups = []mesh3d.MeshGroup{{Start: 0, Count: 3, MaterialIndex: 3}, {Start: 3, Count: 3, MaterialIndex: 4}}
	b.Groups = []mesh3d.MeshGroup{{Start: 0, Count: 6, MaterialIndex: 7}}
	mergedPreserve, err := mesh3d.MergeMeshes([]mesh3d.Mesh{a, b}, false)
	if err != nil {
		t.Fatalf("MergeMeshes(buildGroups=false): %v", err)
	}
	wantShifted := []mesh3d.MeshGroup{
		{Start: 0, Count: 3, MaterialIndex: 3},
		{Start: 3, Count: 3, MaterialIndex: 4},
		{Start: 6, Count: 6, MaterialIndex: 7},
	}
	if !slices.Equal(mergedPreserve.Groups, wantShifted) {
		t.Errorf("shifted Groups = %+v, want %+v", mergedPreserve.Groups, wantShifted)
	}
}

func TestMergeMeshesMixedAndNonIndexed(t *testing.T) {
	idx := fullAttributeQuad(0, 0)
	nonIdx := fullAttributeQuad(3, 1).ToNonIndexed()

	// Mixed indexed + non-indexed produces an indexed mesh with valid groups.
	mixed, err := mesh3d.MergeMeshes([]mesh3d.Mesh{idx, nonIdx}, true)
	if err != nil {
		t.Fatalf("MergeMeshes mixed: %v", err)
	}
	if err := mixed.Validate(); err != nil {
		t.Fatalf("mixed.Validate: %v", err)
	}
	if !mixed.Indexed() || len(mixed.Positions) != 10 || len(mixed.Indices) != 12 {
		t.Fatalf("mixed = indexed:%v verts:%d idx:%d, want true, 10, 12", mixed.Indexed(), len(mixed.Positions), len(mixed.Indices))
	}
	wantGroups := []mesh3d.MeshGroup{
		{Start: 0, Count: 6, MaterialIndex: 0},
		{Start: 6, Count: 6, MaterialIndex: 1},
	}
	if !slices.Equal(mixed.Groups, wantGroups) {
		t.Errorf("mixed Groups = %+v, want %+v", mixed.Groups, wantGroups)
	}

	// All non-indexed stays non-indexed.
	nonIdx2 := fullAttributeQuad(6, 2).ToNonIndexed()
	allNonIdx, err := mesh3d.MergeMeshes([]mesh3d.Mesh{nonIdx, nonIdx2}, true)
	if err != nil {
		t.Fatalf("MergeMeshes non-indexed: %v", err)
	}
	if err := allNonIdx.Validate(); err != nil {
		t.Fatalf("allNonIdx.Validate: %v", err)
	}
	if allNonIdx.Indexed() || len(allNonIdx.Positions) != 12 {
		t.Fatalf("allNonIdx = indexed:%v verts:%d, want false, 12", allNonIdx.Indexed(), len(allNonIdx.Positions))
	}
	if !slices.Equal(allNonIdx.Groups, wantGroups) {
		t.Errorf("allNonIdx Groups = %+v, want %+v", allNonIdx.Groups, wantGroups)
	}
}

func TestMergeMeshesErrors(t *testing.T) {
	if _, err := mesh3d.MergeMeshes(nil, false); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("empty MergeMeshes = %v, want ErrInvalidMesh", err)
	}
	a := fullAttributeQuad(0, 0)
	b := fullAttributeQuad(2, 1)

	cases := []struct {
		name   string
		mutate func(*mesh3d.Mesh)
	}{
		{"missing normals", func(m *mesh3d.Mesh) { m.Normals = nil }},
		{"missing UVs", func(m *mesh3d.Mesh) { m.UVs = nil }},
		{"missing UV2s", func(m *mesh3d.Mesh) { m.UV2s = nil }},
		{"missing Colors", func(m *mesh3d.Mesh) { m.Colors = nil }},
		{"missing LinearColors", func(m *mesh3d.Mesh) { m.LinearColors = nil }},
		{"missing Tangents", func(m *mesh3d.Mesh) { m.Tangents = nil }},
		{"missing ExtraUVs", func(m *mesh3d.Mesh) { m.ExtraUVs = nil }},
		{"missing Custom key", func(m *mesh3d.Mesh) { delete(m.Custom, "_MASK") }},
		{"Custom format mismatch", func(m *mesh3d.Mesh) {
			attr := m.Custom["_MASK"]
			attr.Format = mesh3d.VertexAttributeUnorm16
			m.Custom["_MASK"] = attr
		}},
		{"Custom components mismatch", func(m *mesh3d.Mesh) {
			m.Custom["_WEIGHT"] = mesh3d.VertexAttribute{
				Format:     mesh3d.VertexAttributeFloat,
				Components: 2,
				Data:       make([]float32, 8),
			}
		}},
		{"invalid mesh", func(m *mesh3d.Mesh) { m.Positions = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := b.ToNonIndexed() // fresh deep copy
			m.Indices = []uint32{0, 1, 2, 3, 4, 5}
			if tc.name == "invalid mesh" {
				tc.mutate(&m)
			} else {
				// Use fresh copy of b with matching 4-vertex layout.
				c := fullAttributeQuad(2, 1)
				tc.mutate(&c)
				m = c
			}
			if _, err := mesh3d.MergeMeshes([]mesh3d.Mesh{a, m}, false); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Errorf("MergeMeshes(%s) = %v, want ErrInvalidMesh", tc.name, err)
			}
		})
	}
}

func TestWeldVerticesExactAndToleranceWithSeamPreservation(t *testing.T) {
	// Start from a non-indexed quad (6 vertices = 2 triangles sharing 2 diagonal corners) with 2 groups.
	q := fullAttributeQuad(0, 0)
	q.Groups = []mesh3d.MeshGroup{
		{Start: 0, Count: 3, MaterialIndex: 0},
		{Start: 3, Count: 3, MaterialIndex: 1},
	}
	nonIdx := q.ToNonIndexed()
	if nonIdx.Indexed() || len(nonIdx.Positions) != 6 {
		t.Fatalf("expected 6 non-indexed vertices")
	}

	// Exact weld collapses 6 -> 4 vertices and preserves Groups + all attributes.
	exact := nonIdx.ToNonIndexed()
	// Put -0.0 on one duplicate to verify signed-zero normalization.
	exact.Positions[3].X = float32(math.Copysign(0, -1))
	if err := exact.WeldVertices(0); err != nil {
		t.Fatalf("WeldVertices(0): %v", err)
	}
	if err := exact.Validate(); err != nil {
		t.Fatalf("exact.Validate: %v", err)
	}
	if !exact.Indexed() || len(exact.Positions) != 4 || len(exact.Indices) != 6 {
		t.Fatalf("exact weld = indexed:%v verts:%d idx:%d, want true, 4, 6", exact.Indexed(), len(exact.Positions), len(exact.Indices))
	}
	if !slices.Equal(exact.Groups, q.Groups) {
		t.Errorf("Groups = %+v, want %+v", exact.Groups, q.Groups)
	}
	if len(exact.Custom["_WEIGHT"].Data) != 4 || len(exact.ExtraUVs[1]) != 4 {
		t.Errorf("Custom/ExtraUVs not compacted to 4 vertices")
	}

	// Tolerance weld across cell boundary (0.9997 vs 1.0002 with posTol = 1e-3).
	tolMesh := nonIdx.ToNonIndexed()
	tolMesh.Positions[2].X = 0.9997
	tolMesh.Positions[4].X = 1.0002 // distance 0.0005 <= 0.001, crosses x=1.0 cell boundary
	if err := tolMesh.WeldVertices(1e-3); err != nil {
		t.Fatalf("WeldVertices(1e-3): %v", err)
	}
	if len(tolMesh.Positions) != 4 {
		t.Errorf("cross-boundary weld verts = %d, want 4", len(tolMesh.Positions))
	}

	// Seam preservation: vertices at identical position with differing normal, UV, UV2, Color,
	// LinearColor, Tangent, ExtraUV, or Custom attribute MUST NOT merge.
	seamCases := []struct {
		name   string
		mutate func(*mesh3d.Mesh)
	}{
		{"hard normal seam", func(m *mesh3d.Mesh) { m.Normals[3] = math3d.Vec3{X: 1} }},
		{"UV seam", func(m *mesh3d.Mesh) { m.UVs[3] = math3d.Vec2{X: 0.5, Y: 0.5} }},
		{"UV2 seam", func(m *mesh3d.Mesh) { m.UV2s[3] = math3d.Vec2{X: 0.9, Y: 0.9} }},
		{"Color seam", func(m *mesh3d.Mesh) { m.Colors[3] = core.RGB(0x010203) }},
		{"LinearColor seam", func(m *mesh3d.Mesh) { m.LinearColors[3] = math3d.Vec4{X: 0.2, Y: 0.2, Z: 0.2, W: 1} }},
		{"Tangent W seam", func(m *mesh3d.Mesh) { m.Tangents[3].W = -1 }},
		{"ExtraUV seam", func(m *mesh3d.Mesh) { m.ExtraUVs[1][3] = math3d.Vec2{X: 99, Y: 99} }},
		{"Custom seam", func(m *mesh3d.Mesh) { m.Custom["_WEIGHT"].Data[3] = 42 }},
	}
	for _, tc := range seamCases {
		for _, tol := range []float32{0, 1e-3} {
			t.Run(tc.name, func(t *testing.T) {
				m := nonIdx.ToNonIndexed()
				tc.mutate(&m)
				if err := m.WeldVertices(tol); err != nil {
					t.Fatalf("WeldVertices(%v): %v", tol, err)
				}
				// Corner 3 differs from corner 0, while corner 4 still matches corner 2 -> 5 unique vertices.
				if len(m.Positions) != 5 {
					t.Errorf("tol=%v verts = %d, want 5 (seam must not weld)", tol, len(m.Positions))
				}
			})
		}
	}

	// Regression tests: per-axis spatial hashing keeps tolerance welding active for all posTol > 0
	// even when coordinates exceed 1e15*posTol on some vertices or axes.
	t.Run("large-coordinate-outlier-still-welds-nearby", func(t *testing.T) {
		m := mesh3d.Mesh{
			Positions: []math3d.Vec3{
				{X: 0, Y: 0, Z: 0},
				{X: 1, Y: 0, Z: 0},
				{X: 1e12, Y: 0, Z: 0},
				{X: 5e-5, Y: 0, Z: 0}, // within 1e-4 of vertex 0
				{X: 1, Y: 0, Z: 0},
				{X: 1e12, Y: 1, Z: 0},
			},
		}
		if err := m.WeldVertices(1e-4); err != nil {
			t.Fatalf("WeldVertices: %v", err)
		}
		if len(m.Positions) != 4 {
			t.Fatalf("verts = %d, want 4 (nearby pair and shared vertex must weld despite 1e12 outlier)", len(m.Positions))
		}
		if m.Indices[0] != m.Indices[3] {
			t.Errorf("indices 0 (%d) and 3 (%d) did not weld", m.Indices[0], m.Indices[3])
		}
	})

	t.Run("large-X-small-Y-axis-welds", func(t *testing.T) {
		m := mesh3d.Mesh{
			Positions: []math3d.Vec3{
				{X: 1e12, Y: 0, Z: 0},
				{X: 1e12, Y: 1, Z: 0},
				{X: 1e12, Y: 0, Z: 1},
				{X: 1e12, Y: 5e-5, Z: 0}, // exact X match, within 1e-4 on Y
				{X: 1e12, Y: 1, Z: 0},
				{X: 1e12, Y: 0, Z: 1},
			},
		}
		if err := m.WeldVertices(1e-4); err != nil {
			t.Fatalf("WeldVertices: %v", err)
		}
		if len(m.Positions) != 3 {
			t.Fatalf("verts = %d, want 3", len(m.Positions))
		}
		if m.Indices[0] != m.Indices[3] {
			t.Errorf("indices 0 (%d) and 3 (%d) did not weld on small-Y axis", m.Indices[0], m.Indices[3])
		}
	})

	t.Run("tiny-posTol-preserves-attr-tolerance", func(t *testing.T) {
		m := mesh3d.Mesh{
			Positions: []math3d.Vec3{
				{X: 1, Y: 0, Z: 0},
				{X: 2, Y: 0, Z: 0},
				{X: 1, Y: 1, Z: 0},
				{X: 1, Y: 0, Z: 0},
				{X: 2, Y: 0, Z: 0},
				{X: 1, Y: 1, Z: 0},
			},
			Normals: []math3d.Vec3{
				{X: 0, Y: 0, Z: 1},
				{X: 0, Y: 0, Z: 1},
				{X: 0, Y: 0, Z: 1},
				{X: 1e-6, Y: 0, Z: 1}, // differs by 1e-6 <= 1e-5 attrTol
				{X: 0, Y: 0, Z: 1},
				{X: 0, Y: 0, Z: 1},
			},
		}
		if err := m.WeldVertices(1e-20); err != nil {
			t.Fatalf("WeldVertices(1e-20): %v", err)
		}
		if len(m.Positions) != 3 {
			t.Fatalf("verts = %d, want 3 (1e-6 normal diff must weld when posTol > 0)", len(m.Positions))
		}
	})

	// Error cases leave mesh untouched.
	var nilMesh *mesh3d.Mesh
	if err := nilMesh.WeldVertices(0); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("nil WeldVertices = %v, want ErrInvalidMesh", err)
	}
	for _, badTol := range []float32{-1e-4, float32(math.NaN()), float32(math.Inf(1))} {
		m := nonIdx.ToNonIndexed()
		if err := m.WeldVertices(badTol); !errors.Is(err, mesh3d.ErrInvalidMesh) {
			t.Errorf("WeldVertices(%v) = %v, want ErrInvalidMesh", badTol, err)
		}
		if m.Indexed() {
			t.Errorf("WeldVertices(%v) mutated mesh on error", badTol)
		}
	}
}

func TestTransformNormalMatrixAndReflectionWindingFlip(t *testing.T) {
	// 1. Non-uniform scale on a sloped triangle verifies inverse-transpose normal and orthogonal tangent.
	tri := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 0, Y: 0, Z: 1},
		},
		Normals: []math3d.Vec3{
			math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm(),
			math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm(),
			math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm(),
		},
		Tangents: []math3d.Vec4{
			{X: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().X, Y: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().Y, Z: 0, W: 1},
			{X: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().X, Y: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().Y, Z: 0, W: 1},
			{X: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().X, Y: math3d.Vec3{X: 1, Y: -1, Z: 0}.Norm().Y, Z: 0, W: 1},
		},
		Indices: []uint32{0, 1, 2},
	}
	scaleMat := math3d.Scale(math3d.Vec3{X: 2, Y: 1, Z: 1})
	if err := tri.Transform(scaleMat); err != nil {
		t.Fatalf("Transform non-uniform scale: %v", err)
	}
	wantN := math3d.Vec3{X: 0.5, Y: 1, Z: 0}.Norm()
	for i, n := range tri.Normals {
		if !n.ApproxEqual(wantN, 1e-5) {
			t.Errorf("normal[%d] = %v, want %v", i, n, wantN)
		}
		tv := math3d.Vec3{X: tri.Tangents[i].X, Y: tri.Tangents[i].Y, Z: tri.Tangents[i].Z}
		if !(math.Abs(float64(n.Dot(tv))) <= 1e-5) {
			t.Errorf("tangent[%d] not orthogonal to normal: dot=%v", i, n.Dot(tv))
		}
		if tri.Tangents[i].W != 1 {
			t.Errorf("positive-det tangent W = %v, want 1", tri.Tangents[i].W)
		}
	}
	if !slices.Equal(tri.Indices, []uint32{0, 1, 2}) {
		t.Errorf("positive-det Transform unexpectedly flipped indices: %v", tri.Indices)
	}

	// 2. Negative-determinant reflection flips winding AND tangent handedness W, keeping
	// geometric face normal aligned with transformed normal and bitangent = cross(N', T')*W'.
	for _, indexed := range []bool{true, false} {
		name := "indexed"
		if !indexed {
			name = "non-indexed"
		}
		t.Run("reflect-X/"+name, func(t *testing.T) {
			m := fullAttributeQuad(0, 1)
			m.Groups = []mesh3d.MeshGroup{{Start: 0, Count: 6, MaterialIndex: 2}}
			if !indexed {
				m = m.ToNonIndexed()
			}
			reflectX := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
			if err := m.Transform(reflectX); err != nil {
				t.Fatalf("Transform reflectX: %v", err)
			}
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate after reflection: %v", err)
			}
			// Check first triangle geometric face normal is still +Z after winding flip!
			var p0, p1, p2 math3d.Vec3
			if indexed {
				p0, p1, p2 = m.Positions[m.Indices[0]], m.Positions[m.Indices[1]], m.Positions[m.Indices[2]]
			} else {
				p0, p1, p2 = m.Positions[0], m.Positions[1], m.Positions[2]
			}
			faceN := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
			if !faceN.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
				t.Errorf("reflected face normal = %v, want (0,0,1)", faceN)
			}
			for i, n := range m.Normals {
				if !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
					t.Errorf("normal[%d] = %v, want (0,0,1)", i, n)
				}
				tan := m.Tangents[i]
				// T' = (-1, 0, 0), W' = -1 => B' = cross((0,0,1), (-1,0,0)) * (-1) = (0,-1,0)*(-1) = (0,+1,0) == M3 * (0,1,0).
				tv := math3d.Vec3{X: tan.X, Y: tan.Y, Z: tan.Z}
				if !tv.ApproxEqual(math3d.Vec3{X: -1}, 1e-5) || tan.W != -1 {
					t.Errorf("tangent[%d] = %v, want (-1,0,0,-1)", i, tan)
				}
				bitangent := n.Cross(tv).Scale(tan.W)
				if !bitangent.ApproxEqual(math3d.Vec3{Y: 1}, 1e-5) {
					t.Errorf("reconstructed bitangent[%d] = %v, want (0,1,0)", i, bitangent)
				}
			}
			// Non-spatial attributes and groups preserved.
			if len(m.UV2s) != len(m.Positions) || len(m.Colors) != len(m.Positions) ||
				len(m.LinearColors) != len(m.Positions) || len(m.Custom["_WEIGHT"].Data) != len(m.Positions) ||
				!slices.Equal(m.Groups, []mesh3d.MeshGroup{{Start: 0, Count: 6, MaterialIndex: 2}}) {
				t.Errorf("attributes or groups damaged by reflection Transform")
			}
		})
	}

	// 3. Extreme uniform scales, homogeneous w < 0, projective rejection, and subnormal/overflow guards.
	t.Run("tiny-and-huge-uniform-scales", func(t *testing.T) {
		for _, s := range []float32{1e-16, 1e14} {
			m := fullAttributeQuad(0, 0)
			if err := m.Transform(math3d.Scale(math3d.Vec3{X: s, Y: s, Z: s})); err != nil {
				t.Fatalf("Transform(Scale(%g)): %v", s, err)
			}
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate after Scale(%g): %v", s, err)
			}
			if !m.Positions[1].ApproxEqual(math3d.Vec3{X: s}, s*1e-5) {
				t.Errorf("Scale(%g) pos[1] = %v, want (%g,0,0)", s, m.Positions[1], s)
			}
			for i, n := range m.Normals {
				if !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
					t.Errorf("Scale(%g) normal[%d] = %v, want (0,0,1)", s, i, n)
				}
			}
		}
	})

	t.Run("negative-identity-preserves-all", func(t *testing.T) {
		m := fullAttributeQuad(0, 0)
		origPos := slices.Clone(m.Positions)
		origIdx := slices.Clone(m.Indices)
		negID := math3d.Mat4{
			-1, 0, 0, 0,
			0, -1, 0, 0,
			0, 0, -1, 0,
			0, 0, 0, -1,
		}
		if err := m.Transform(negID); err != nil {
			t.Fatalf("Transform(-I): %v", err)
		}
		if !slices.Equal(m.Positions, origPos) || !slices.Equal(m.Indices, origIdx) {
			t.Errorf("-I altered positions or winding: pos=%v idx=%v", m.Positions, m.Indices)
		}
		for i, n := range m.Normals {
			if !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
				t.Errorf("-I normal[%d] = %v, want (0,0,1)", i, n)
			}
			if m.Tangents[i].W != 1 {
				t.Errorf("-I tangent[%d].W = %v, want 1", i, m.Tangents[i].W)
			}
		}
	})

	t.Run("diag-1-1-1-neg1-inverts-consistently", func(t *testing.T) {
		m := fullAttributeQuad(0, 0)
		mat := math3d.Mat4{
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
			0, 0, 0, -1,
		}
		if err := m.Transform(mat); err != nil {
			t.Fatalf("Transform(diag(1,1,1,-1)): %v", err)
		}
		// Central inversion maps (x,y,z) -> (-x,-y,-z), flips normals to -Z, flips tangent W to -1, and flips winding so face normal matches -Z.
		if !m.Positions[1].ApproxEqual(math3d.Vec3{X: -1}, 1e-5) {
			t.Errorf("pos[1] = %v, want (-1,0,0)", m.Positions[1])
		}
		p0, p1, p2 := m.Positions[m.Indices[0]], m.Positions[m.Indices[1]], m.Positions[m.Indices[2]]
		faceN := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		if !faceN.ApproxEqual(math3d.Vec3{Z: -1}, 1e-5) {
			t.Errorf("face normal = %v, want (0,0,-1)", faceN)
		}
		for i, n := range m.Normals {
			if !n.ApproxEqual(math3d.Vec3{Z: -1}, 1e-5) {
				t.Errorf("normal[%d] = %v, want (0,0,-1)", i, n)
			}
			if m.Tangents[i].W != -1 {
				t.Errorf("tangent[%d].W = %v, want -1", i, m.Tangents[i].W)
			}
		}
	})

	t.Run("subnormal-and-projective-guards", func(t *testing.T) {
		// Subnormal float32 scale: det3 is tiny (~2.75e-135 in float64) yet valid and finite.
		tiny := float32(math.SmallestNonzeroFloat32)
		mTiny := fullAttributeQuad(0, 0)
		if err := mTiny.Transform(math3d.Scale(math3d.Vec3{X: tiny, Y: tiny, Z: tiny})); err != nil {
			t.Fatalf("Transform(SmallestNonzeroFloat32): %v", err)
		}
		if err := mTiny.Validate(); err != nil {
			t.Fatalf("Validate after tiny scale: %v", err)
		}
		for i, n := range mTiny.Normals {
			if !n.ApproxEqual(math3d.Vec3{Z: 1}, 1e-5) {
				t.Errorf("tiny scale normal[%d] = %v, want (0,0,1)", i, n)
			}
		}

		// Non-affine projective matrix must be rejected without mutating m.
		mProj := fullAttributeQuad(0, 0)
		origPos := slices.Clone(mProj.Positions)
		proj := math3d.Mat4Identity()
		proj[3] = 1
		if err := mProj.Transform(proj); !errors.Is(err, mesh3d.ErrInvalidMesh) {
			t.Errorf("projective Transform = %v, want ErrInvalidMesh", err)
		}
		if !slices.Equal(mProj.Positions, origPos) {
			t.Errorf("projective Transform mutated mesh on error")
		}

		// Position overflow during transform must be rejected without mutating m.
		mOv := fullAttributeQuad(1, 0)
		origOv := slices.Clone(mOv.Positions)
		if err := mOv.Transform(math3d.Scale(math3d.Vec3{X: 3e38, Y: 3e38, Z: 3e38})); !errors.Is(err, mesh3d.ErrInvalidMesh) {
			t.Errorf("overflowing Transform = %v, want ErrInvalidMesh", err)
		}
		if !slices.Equal(mOv.Positions, origOv) {
			t.Errorf("overflowing Transform mutated mesh on error")
		}
	})

	// 4. Error cases: singular and non-finite matrices do not mutate m.
	m := fullAttributeQuad(0, 0)
	origPos := slices.Clone(m.Positions)
	if err := m.Transform(math3d.Scale(math3d.Vec3{X: 1, Y: 0, Z: 1})); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("singular Transform = %v, want ErrInvalidMesh", err)
	}
	nanMat := math3d.Mat4Identity()
	nanMat[0] = float32(math.NaN())
	if err := m.Transform(nanMat); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Errorf("NaN Transform = %v, want ErrInvalidMesh", err)
	}
	if !slices.Equal(m.Positions, origPos) {
		t.Errorf("Transform mutated mesh on error")
	}
}

func TestCenterBoundingSphereToNonIndexedFlipWinding(t *testing.T) {
	// Center
	m := fullAttributeQuad(10, 0)
	m.Positions[0].Y = 4
	m.Positions[1].Y = 4
	m.Positions[2].Y = 6
	m.Positions[3].Y = 6
	prevCenter := m.Center()
	wantCenter := math3d.Vec3{X: 10.5, Y: 5, Z: 0}
	if !prevCenter.ApproxEqual(wantCenter, 1e-5) {
		t.Errorf("Center() = %v, want %v", prevCenter, wantCenter)
	}
	if got := m.Bounds().Center(); !got.ApproxEqual(math3d.Vec3{}, 1e-5) {
		t.Errorf("centered Bounds().Center() = %v, want (0,0,0)", got)
	}
	var empty mesh3d.Mesh
	if c := empty.Center(); c != (math3d.Vec3{}) {
		t.Errorf("empty.Center() = %v, want zero", c)
	}

	// Regression: Center must not overflow float32 when min+max exceeds math.MaxFloat32.
	large := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 2e38, Y: 0, Z: 0},
			{X: 3e38, Y: 0, Z: 0},
			{X: 2.5e38, Y: 1e38, Z: 0},
		},
	}
	largeCenter := large.Center()
	if !largeCenter.IsFinite() || !(math.Abs(float64(largeCenter.X-2.5e38)) <= 1e33) {
		t.Errorf("large Center() = %v, want finite ~(2.5e38, 0.5e38, 0)", largeCenter)
	}
	if err := large.Validate(); err != nil {
		t.Fatalf("large mesh invalid after Center(): %v", err)
	}
	for i, p := range large.Positions {
		if !p.IsFinite() {
			t.Errorf("large centered pos[%d] = %v is not finite", i, p)
		}
	}

	// BoundingSphere
	if s := empty.BoundingSphere(); s.Radius != -1 {
		t.Errorf("empty.BoundingSphere().Radius = %v, want -1", s.Radius)
	}
	// Regression: BoundingSphere must return empty sphere (Radius -1) when radius overflows float32.
	hugeBox := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -3e38, Y: -3e38, Z: -3e38},
			{X: 3e38, Y: 3e38, Z: 3e38},
			{X: -3e38, Y: 3e38, Z: -3e38},
		},
	}
	if s := hugeBox.BoundingSphere(); s.Radius != -1 {
		t.Errorf("hugeBox.BoundingSphere() = %+v, want Radius -1", s)
	}
	cube := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 1, Y: 2, Z: 3}, {X: 3, Y: 2, Z: 3}, {X: 3, Y: 4, Z: 3},
			{X: 1, Y: 4, Z: 3}, {X: 1, Y: 2, Z: 5}, {X: 3, Y: 4, Z: 5},
		},
	}
	sphere := cube.BoundingSphere()
	for i, p := range cube.Positions {
		if !sphere.Contains(p) {
			t.Errorf("BoundingSphere %+v does not contain vertex %d (%v)", sphere, i, p)
		}
	}
	wantR := float32(math.Sqrt(3))
	if !(math.Abs(float64(sphere.Radius-wantR)) <= 1e-4) {
		t.Errorf("cube BoundingSphere radius = %v, want ~%v", sphere.Radius, wantR)
	}

	// ToNonIndexed preserves every attribute and Groups, and FlipWinding swaps in lockstep.
	idx := fullAttributeQuad(0, 5)
	idx.Groups = []mesh3d.MeshGroup{
		{Start: 0, Count: 3, MaterialIndex: 0},
		{Start: 3, Count: 3, MaterialIndex: 1},
	}
	exp := idx.ToNonIndexed()
	if exp.Indexed() || exp.Indices != nil || len(exp.Positions) != 6 || !slices.Equal(exp.Groups, idx.Groups) {
		t.Fatalf("ToNonIndexed failed: indexed=%v indices=%v len=%d groups=%+v", exp.Indexed(), exp.Indices, len(exp.Positions), exp.Groups)
	}
	// Non-nil empty Indices slice becomes nil on ToNonIndexed.
	nonNilEmpty := exp.ToNonIndexed()
	nonNilEmpty.Indices = []uint32{}
	if got := nonNilEmpty.ToNonIndexed(); got.Indices != nil {
		t.Errorf("ToNonIndexed on non-nil empty Indices returned non-nil slice")
	}
	if err := exp.Validate(); err != nil {
		t.Fatalf("exp.Validate: %v", err)
	}
	// Check corner 4 came from vertex 2 across all attributes.
	if exp.Positions[4] != idx.Positions[2] ||
		exp.UV2s[4] != idx.UV2s[2] ||
		exp.Colors[4] != idx.Colors[2] ||
		exp.LinearColors[4] != idx.LinearColors[2] ||
		exp.Tangents[4] != idx.Tangents[2] ||
		exp.ExtraUVs[1][4] != idx.ExtraUVs[1][2] ||
		exp.Custom["_WEIGHT"].Data[4] != idx.Custom["_WEIGHT"].Data[2] {
		t.Errorf("ToNonIndexed lost attribute correspondence")
	}

	// FlipWinding on non-indexed swaps corners 1<->2 and 4<->5 across ALL attributes, and double-flip restores.
	orig := exp.ToNonIndexed()
	exp.FlipWinding()
	if exp.Positions[1] != orig.Positions[2] || exp.Positions[2] != orig.Positions[1] ||
		exp.UV2s[1] != orig.UV2s[2] || exp.Colors[1] != orig.Colors[2] ||
		exp.LinearColors[1] != orig.LinearColors[2] || exp.Tangents[1] != orig.Tangents[2] ||
		exp.ExtraUVs[1][1] != orig.ExtraUVs[1][2] ||
		exp.Custom["_WEIGHT"].Data[1] != orig.Custom["_WEIGHT"].Data[2] ||
		exp.Custom["_MASK"].Data[2] != orig.Custom["_MASK"].Data[4] ||
		exp.Custom["_MASK"].Data[3] != orig.Custom["_MASK"].Data[5] {
		t.Errorf("non-indexed FlipWinding did not swap all attributes in lockstep")
	}
	exp.FlipWinding()
	if !slices.Equal(exp.Positions, orig.Positions) ||
		!slices.Equal(exp.Custom["_MASK"].Data, orig.Custom["_MASK"].Data) {
		t.Errorf("double FlipWinding did not restore non-indexed mesh")
	}
}
