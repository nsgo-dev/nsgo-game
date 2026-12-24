package render3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

func render3dRichQuad(xOffset float32, tag float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: xOffset, Y: 0, Z: 0},
			{X: xOffset + 1, Y: 0, Z: 0},
			{X: xOffset + 1, Y: 1, Z: 0},
			{X: xOffset, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		UV2s: []math3d.Vec2{
			{X: tag, Y: 0}, {X: tag + 0.5, Y: 0}, {X: tag + 0.5, Y: 0.5}, {X: tag, Y: 0.5},
		},
		Colors: []core.Color{
			core.RGB(0xc80a0a),
			core.RGB(0x0ac80a),
			core.RGB(0x0a0ac8),
			core.RGB(0xc8c80a),
		},
		LinearColors: []math3d.Vec4{
			{X: 0.8, Y: 0.1, Z: 0.1, W: 1},
			{X: 0.1, Y: 0.8, Z: 0.1, W: 1},
			{X: 0.1, Y: 0.1, Z: 0.8, W: 1},
			{X: 0.8, Y: 0.8, Z: 0.1, W: 1},
		},
		Tangents: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
		},
		Custom: map[string]render3d.VertexAttribute{
			"_DIRT": {
				Format:     render3d.VertexAttributeUnorm8,
				Components: 1,
				Data:       []float32{0.1, 0.2, 0.3, 0.4},
			},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestRender3DMeshOpsPipeline(t *testing.T) {
	a := render3dRichQuad(0, 0)
	b := render3dRichQuad(1, 0.25)

	merged, err := render3d.MergeMeshes([]render3d.Mesh{a, b}, true)
	if err != nil {
		t.Fatalf("render3d.MergeMeshes: %v", err)
	}
	wantGroups := []render3d.MeshGroup{
		{Start: 0, Count: 6, MaterialIndex: 0},
		{Start: 6, Count: 6, MaterialIndex: 1},
	}
	if !slices.Equal(merged.Groups, wantGroups) {
		t.Fatalf("Groups = %+v, want %+v", merged.Groups, wantGroups)
	}

	// Expand to non-indexed, transform with reflection, center, weld, and compute BoundingSphere.
	m := merged.ToNonIndexed()
	if m.Indexed() || len(m.Positions) != 12 {
		t.Fatalf("ToNonIndexed = indexed:%v len:%d", m.Indexed(), len(m.Positions))
	}
	if err := m.Transform(math3d.Translate(math3d.Vec3{X: 4, Y: 2, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1}))); err != nil {
		t.Fatalf("Transform: %v", err)
	}
	for i, tan := range m.Tangents {
		if tan.W != -1 {
			t.Fatalf("reflected tangent[%d].W = %v, want -1", i, tan.W)
		}
	}
	oldCenter := m.Center()
	if !oldCenter.ApproxEqual(math3d.Vec3{X: 3, Y: 2.5, Z: 0}, 1e-5) {
		t.Errorf("Center() = %v, want (3, 2.5, 0)", oldCenter)
	}
	if !m.Bounds().Center().ApproxEqual(math3d.Vec3{}, 1e-5) {
		t.Errorf("centered Bounds().Center() = %v, want zero", m.Bounds().Center())
	}
	if err := m.WeldVertices(1e-4); err != nil {
		t.Fatalf("WeldVertices: %v", err)
	}
	// Each quad shares 2 diagonal vertices (6 -> 4 each), while the shared edge between quad a and b
	// has different UV/UV2/Color seams so it must stay split: 4 + 4 = 8 unique vertices.
	if !m.Indexed() || len(m.Positions) != 8 || len(m.Indices) != 12 {
		t.Fatalf("after WeldVertices: indexed=%v verts=%d idx=%d, want true, 8, 12", m.Indexed(), len(m.Positions), len(m.Indices))
	}
	if !slices.Equal(m.Groups, wantGroups) {
		t.Errorf("Groups after ops = %+v, want %+v", m.Groups, wantGroups)
	}
	if len(m.Custom["_DIRT"].Data) != 8 || len(m.UV2s) != 8 || len(m.LinearColors) != 8 {
		t.Errorf("attributes not preserved through full pipeline")
	}
	s := m.BoundingSphere()
	if !(s.Radius > 0) {
		t.Fatalf("BoundingSphere = %+v, want positive radius", s)
	}
	for i, p := range m.Positions {
		if !s.Contains(p) {
			t.Errorf("BoundingSphere %+v does not contain vertex %d (%v)", s, i, p)
		}
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("final mesh Validate: %v", err)
	}

	// Verify render3d.ErrInvalidMesh wrapping on errors.
	if err := m.WeldVertices(float32(math.NaN())); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("WeldVertices(NaN) = %v, want render3d.ErrInvalidMesh", err)
	}
	if _, err := render3d.MergeMeshes(nil, false); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("MergeMeshes(nil) = %v, want render3d.ErrInvalidMesh", err)
	}
}
