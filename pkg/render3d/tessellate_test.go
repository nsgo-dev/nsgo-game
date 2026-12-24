package render3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

func maxMeshEdgeLength(m render3d.Mesh) float64 {
	var maxL float64
	if len(m.Indices) == 0 {
		for i := 0; i+2 < len(m.Positions); i += 3 {
			a, b, c := m.Positions[i], m.Positions[i+1], m.Positions[i+2]
			maxL = max(maxL, float64(b.Sub(a).Len()), float64(c.Sub(b).Len()), float64(a.Sub(c).Len()))
		}
		return maxL
	}
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]
		maxL = max(maxL, float64(b.Sub(a).Len()), float64(c.Sub(b).Len()), float64(a.Sub(c).Len()))
	}
	return maxL
}

// assertNoTJunctions verifies that no vertex of m lies strictly in the interior of any
// triangle edge of m (a geometric crack / T-junction test that works across both shared
// indexed edges and UV/normal seam edges).
func assertNoTJunctions(t *testing.T, m render3d.Mesh) {
	t.Helper()
	type posKey struct{ x, y, z int64 }
	quant := func(p math3d.Vec3) posKey {
		return posKey{
			x: int64(math.Round(float64(p.X) * 1e5)),
			y: int64(math.Round(float64(p.Y) * 1e5)),
			z: int64(math.Round(float64(p.Z) * 1e5)),
		}
	}
	uniquePos := make([]math3d.Vec3, 0, len(m.Positions))
	seen := make(map[posKey]struct{}, len(m.Positions))
	for _, p := range m.Positions {
		k := quant(p)
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			uniquePos = append(uniquePos, p)
		}
	}

	idx := m.Indices
	for k := 0; k+2 < len(idx); k += 3 {
		tri := [3]math3d.Vec3{m.Positions[idx[k]], m.Positions[idx[k+1]], m.Positions[idx[k+2]]}
		for e := range 3 {
			a, b := tri[e], tri[(e+1)%3]
			ab := b.Sub(a)
			abLenSq := ab.LenSq()
			if abLenSq < 1e-12 {
				continue
			}
			for _, v := range uniquePos {
				if v.ApproxEqual(a, 1e-5) || v.ApproxEqual(b, 1e-5) {
					continue
				}
				av := v.Sub(a)
				proj := av.Dot(ab) / abLenSq
				if proj <= 1e-4 || proj >= 1-1e-4 {
					continue
				}
				closest := a.Add(ab.Scale(proj))
				if !(v.Sub(closest).Len() >= 1e-4) {
					t.Fatalf("T-junction detected: vertex %v lies strictly inside edge (%v -> %v) at t=%v", v, a, b, proj)
				}
			}
		}
	}
}

func TestTessellateMeshPreservesFlatPlanesSharpCornersAndEdgeBound(t *testing.T) {
	box, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("mesh3d.BoxMesh: %v", err)
	}
	origPos := slices.Clone(box.Positions)
	origIdx := slices.Clone(box.Indices)

	const maxEdge = float32(0.35)
	got, err := render3d.TessellateMesh(box, maxEdge, 6)
	if err != nil {
		t.Fatalf("TessellateMesh: %v", err)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !slices.Equal(box.Positions, origPos) || !slices.Equal(box.Indices, origIdx) {
		t.Fatal("TessellateMesh mutated input mesh")
	}

	// All output edge lengths must be <= maxEdgeLength.
	if longest := maxMeshEdgeLength(got); !(longest <= float64(maxEdge)+1e-5) {
		t.Fatalf("max edge length = %v, want <= %v", longest, maxEdge)
	}

	// Every vertex must lie strictly on the flat faces of the [-0.5, 0.5]^3 box (NO Loop rounding!).
	for i, p := range got.Positions {
		m := max(math.Abs(float64(p.X)), math.Abs(float64(p.Y)), math.Abs(float64(p.Z)))
		if !(math.Abs(m-0.5) <= 1e-5) {
			t.Fatalf("vertex %d %v deviated from flat cube surface (max abs=%v, want 0.5)", i, p, m)
		}
	}

	// All 8 sharp cube corners must remain exact.
	for _, sx := range []float32{-0.5, 0.5} {
		for _, sy := range []float32{-0.5, 0.5} {
			for _, sz := range []float32{-0.5, 0.5} {
				corner := math3d.Vec3{X: sx, Y: sy, Z: sz}
				if !slices.ContainsFunc(got.Positions, func(p math3d.Vec3) bool {
					return p.ApproxEqual(corner, 1e-6)
				}) {
					t.Fatalf("sharp corner %v was lost/rounded", corner)
				}
			}
		}
	}

	// Every triangle normal must stay axis-aligned and match its vertices' normals (sharp seams preserved).
	for k := 0; k+2 < len(got.Indices); k += 3 {
		i0, i1, i2 := got.Indices[k], got.Indices[k+1], got.Indices[k+2]
		a, b, c := got.Positions[i0], got.Positions[i1], got.Positions[i2]
		fn := b.Sub(a).Cross(c.Sub(a)).Norm()
		for _, vi := range []uint32{i0, i1, i2} {
			if !(fn.Dot(got.Normals[vi]) >= 0.9999) {
				t.Fatalf("tri %d vertex %d normal %v blurred across sharp cube seam (face normal %v)", k/3, vi, got.Normals[vi], fn)
			}
		}
	}

	assertNoTJunctions(t, got)
}

func TestTessellateMeshMixedSplitsWatertightAndSeamPreservation(t *testing.T) {
	// Two adjacent triangles sharing geometric edge (0,0,0)-(4,0,0), with distinct UV seam
	// and normal seam (non-indexed / duplicated seam vertices), plus unequal side lengths
	// so iteration 1 triggers 1-edge and 2-edge splits simultaneously!
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			// Tri 0: base edge len 4, side edges len ~2.06 (trigger 1-edge split at maxEdge=2.5)
			{X: 0, Y: 0, Z: 0}, {X: 4, Y: 0, Z: 0}, {X: 2, Y: 0.5, Z: 0},
			// Tri 1: shares base edge (4,0,0)-(0,0,0) across a UV/color seam, plus long third edge len ~4.12 (triggers 2-edge split at maxEdge=2.5!)
			{X: 4, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 0}, {X: 0, Y: -1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1},
			{Z: -1}, {Z: -1}, {Z: -1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 0.4, Y: 0}, {X: 0.2, Y: 0.4},
			{X: 0.9, Y: 0.9}, {X: 0.6, Y: 0.9}, {X: 0.6, Y: 0.6},
		},
		UV2s: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: 1},
			{X: 1, Y: 1}, {X: 0, Y: 1}, {X: 0, Y: 0},
		},
		ExtraUVs: [][]math3d.Vec2{{
			{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 1, Y: 2},
			{X: 2, Y: 2}, {X: 0, Y: 2}, {X: 0, Y: 0},
		}},
		Tangents: []math3d.Vec4{
			{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1},
			{X: -1, W: -1}, {X: -1, W: -1}, {X: -1, W: -1},
		},
		Colors: []core.Color{
			0xff0000ff, 0xff0000ff, 0xff0000ff,
			0x0000ffff, 0x0000ffff, 0x0000ffff,
		},
		LinearColors: []math3d.Vec4{
			{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1},
			{Z: 1, W: 1}, {Z: 1, W: 1}, {Z: 1, W: 1},
		},
		Custom: map[string]render3d.VertexAttribute{
			"_ID": {Format: render3d.VertexAttributeFloat, Components: 1, Data: []float32{0, 0, 0, 1, 1, 1}},
		},
	}

	// Single iteration at maxEdge=2.5 exercises 1-edge and 2-edge splits across the seam!
	onePass, err := render3d.TessellateMesh(m, 2.5, 1)
	if err != nil {
		t.Fatalf("1-pass TessellateMesh: %v", err)
	}
	if err := onePass.Validate(); err != nil {
		t.Fatalf("1-pass Validate: %v", err)
	}
	assertNoTJunctions(t, onePass)

	// Full refinement down to maxEdge=0.6.
	full, err := render3d.TessellateMesh(m, 0.6, 8)
	if err != nil {
		t.Fatalf("full TessellateMesh: %v", err)
	}
	if err := full.Validate(); err != nil {
		t.Fatalf("full Validate: %v", err)
	}
	if longest := maxMeshEdgeLength(full); !(longest <= 0.6+1e-5) {
		t.Fatalf("max edge length = %v, want <= 0.6", longest)
	}
	assertNoTJunctions(t, full)

	// Verify UV/color/normal/custom seam was NEVER blended across the two faces!
	for i, n := range full.Normals {
		if math.IsNaN(float64(n.Z)) {
			t.Fatalf("vertex %d normal = %v, want finite", i, n)
		}
		if n.Z > 0 {
			if !(full.UVs[i].X <= 0.45) || !(full.LinearColors[i].X >= 0.99) || !(full.Custom["_ID"].Data[i] <= 0.01) {
				t.Fatalf("face 0 vertex %d leaked face 1 seam attributes: uv=%v col=%v _ID=%v", i, full.UVs[i], full.LinearColors[i], full.Custom["_ID"].Data[i])
			}
		} else {
			if !(full.UVs[i].X >= 0.55) || !(full.LinearColors[i].Z >= 0.99) || !(full.Custom["_ID"].Data[i] >= 0.99) {
				t.Fatalf("face 1 vertex %d leaked face 0 seam attributes: uv=%v col=%v _ID=%v", i, full.UVs[i], full.LinearColors[i], full.Custom["_ID"].Data[i])
			}
		}
	}
}

func TestTessellateMeshSafetyCapAndValidation(t *testing.T) {
	box, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatalf("mesh3d.BoxMesh: %v", err)
	}

	// Custom MaxTriangles safety cap prevents blowup and keeps complete crack-free passes.
	capped, err := render3d.TessellateMeshWithOptions(box, render3d.TessellateOptions{
		MaxEdgeLength: 1e-6,
		MaxIterations: 50,
		MaxTriangles:  200,
	})
	if err != nil {
		t.Fatalf("capped TessellateMeshWithOptions: %v", err)
	}
	if err := capped.Validate(); err != nil {
		t.Fatalf("capped Validate: %v", err)
	}
	tris := len(capped.Indices) / 3
	if tris > 200 || tris <= 12 {
		t.Fatalf("capped triangle count = %d, want in (12, 200]", tris)
	}
	assertNoTJunctions(t, capped)

	// Default safety cap prevents OOM on tiny maxEdgeLength with high maxIterations.
	defCapped, err := render3d.TessellateMesh(box, 1e-6, 50)
	if err != nil {
		t.Fatalf("default-capped TessellateMesh: %v", err)
	}
	if gotTris := len(defCapped.Indices) / 3; gotTris > render3d.DefaultMaxTessellateTriangles {
		t.Fatalf("default-capped triangles = %d > %d", gotTris, render3d.DefaultMaxTessellateTriangles)
	}

	// maxIterations == 0 returns an independent copy unchanged.
	zeroIter, err := render3d.TessellateMesh(box, 0.1, 0)
	if err != nil {
		t.Fatalf("zero-iter TessellateMesh: %v", err)
	}
	if !slices.Equal(zeroIter.Positions, box.Positions) {
		t.Fatal("maxIterations=0 changed positions")
	}
	zeroIter.Positions[0].X += 5
	if zeroIter.Positions[0] == box.Positions[0] {
		t.Fatal("maxIterations=0 aliased input slice")
	}

	// Invalid arguments return ErrInvalidMesh.
	if _, err := render3d.TessellateMesh(box, 0, 2); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("zero maxEdgeLength err = %v", err)
	}
	if _, err := render3d.TessellateMesh(box, -1, 2); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("negative maxEdgeLength err = %v", err)
	}
	if _, err := render3d.TessellateMesh(box, float32(math.NaN()), 2); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("NaN maxEdgeLength err = %v", err)
	}
	if _, err := render3d.TessellateMesh(box, 0.5, -1); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("negative maxIterations err = %v", err)
	}
	if _, err := render3d.TessellateMeshWithOptions(box, render3d.TessellateOptions{MaxEdgeLength: 0.5, MaxIterations: 2, MaxTriangles: -1}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("negative MaxTriangles err = %v", err)
	}
	if _, err := render3d.TessellateMesh(render3d.Mesh{}, 0.5, 2); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("empty mesh err = %v", err)
	}
}
