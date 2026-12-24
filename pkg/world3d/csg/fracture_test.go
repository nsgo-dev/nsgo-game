package csg_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// assertWatertightDirected verifies that res passes Mesh.Validate, has unit
// normals and finite UVs, positive signed volume, and every directed half-edge
// (a -> b) has an exact matching opposite half-edge (b -> a) after position
// welding (closed oriented 2-manifold).
func assertWatertightDirected(t *testing.T, res csg.Result) {
	t.Helper()
	assertValidMesh(t, res)
	m := res.Mesh
	for i, uv := range m.UVs {
		if math.IsNaN(float64(uv.X)) || math.IsInf(float64(uv.X), 0) ||
			math.IsNaN(float64(uv.Y)) || math.IsInf(float64(uv.Y), 0) {
			t.Fatalf("UV %d = %v is not finite", i, uv)
		}
	}

	b := m.Bounds()
	sz := b.Size()
	ext := max(float64(sz.X), max(float64(sz.Y), float64(sz.Z)))
	quant := 1e4 / max(1e-9, ext)
	type qKey struct{ x, y, z int64 }
	weld := make(map[qKey]int, len(m.Positions))
	vid := make([]int, len(m.Positions))
	for i, p := range m.Positions {
		k := qKey{
			x: int64(math.Round(float64(p.X) * quant)),
			y: int64(math.Round(float64(p.Y) * quant)),
			z: int64(math.Round(float64(p.Z) * quant)),
		}
		id, ok := weld[k]
		if !ok {
			id = len(weld)
			weld[k] = id
		}
		vid[i] = id
	}

	type dirEdge struct{ a, b int }
	edgeCount := make(map[dirEdge]int, len(m.Indices))
	triCount := 0
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := vid[m.Indices[i]], vid[m.Indices[i+1]], vid[m.Indices[i+2]]
		if a == b || b == c || c == a {
			continue
		}
		triCount++
		edgeCount[dirEdge{a, b}]++
		edgeCount[dirEdge{b, c}]++
		edgeCount[dirEdge{c, a}]++
	}
	if triCount == 0 {
		t.Fatal("mesh has no non-degenerate triangles")
	}

	unmatched := 0
	nonManifold := 0
	for e, cnt := range edgeCount {
		rev := edgeCount[dirEdge{e.b, e.a}]
		if cnt != rev {
			unmatched++
		}
		if cnt > 1 {
			nonManifold++
		}
	}
	if unmatched != 0 || nonManifold != 0 {
		t.Fatalf("mesh is not a closed oriented 2-manifold: unmatchedDirectedEdges=%d duplicateDirectedEdges=%d (tris=%d)", unmatched, nonManifold, triCount)
	}
	if vol := res.Volume(); !(vol > 0) {
		t.Fatalf("mesh signed volume = %v, want > 0 (outward winding)", vol)
	}
}

func assertCapTriangles(t *testing.T, res csg.Result, wantMat int, wantNormal math3d.Vec3, normalizedUV bool) {
	t.Helper()
	wantNormal = wantNormal.Norm()
	capTris := 0
	m := res.Mesh
	for ti, mid := range res.MaterialIDs {
		if mid != wantMat {
			continue
		}
		capTris++
		i0, i1, i2 := m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		fnRaw := p1.Sub(p0).Cross(p2.Sub(p0))
		fn := fnRaw.Norm()
		if dot := fn.Dot(wantNormal); !(dot >= 1-1e-3) {
			t.Fatalf("cap triangle %d (area=%.3e, p0=%v p1=%v p2=%v) geometric normal %v dot want %v = %v, want ~1",
				ti, 0.5*fnRaw.Len(), p0, p1, p2, fn, wantNormal, dot)
		}
		for _, idx := range [3]uint32{i0, i1, i2} {
			if dot := m.Normals[idx].Dot(wantNormal); !(dot >= 1-1e-3) {
				t.Fatalf("cap vertex %d normal %v dot want %v = %v, want ~1", idx, m.Normals[idx], wantNormal, dot)
			}
			uv := m.UVs[idx]
			if normalizedUV && (!(uv.X >= -1e-4) || !(uv.X <= 1+1e-4) || !(uv.Y >= -1e-4) || !(uv.Y <= 1+1e-4)) {
				t.Fatalf("normalized cap UV %v outside [0, 1]", uv)
			}
		}
	}
	if capTris == 0 {
		t.Fatalf("expected cap triangles with material ID %d, got 0", wantMat)
	}
}

func buildHollowTorus(t *testing.T) csg.Result {
	t.Helper()
	// Revolve a circular ring with a circular hole around the Y axis to produce
	// a true hollow torus: vertical cuts yield two disjoint annuli (2 outer
	// loops + 2 hole loops) and horizontal cuts yield nested loops.
	const segs = 20
	const majorR = 2.0
	const outerR = 0.6
	const innerR = 0.3
	outer := make([]math3d.Vec2, segs)
	hole := make([]math3d.Vec2, segs)
	for i := range segs {
		a := 2 * math.Pi * float64(i) / float64(segs)
		outer[i] = math3d.Vec2{
			X: float32(majorR + outerR*math.Cos(a)),
			Y: float32(outerR * math.Sin(a)),
		}
		hole[i] = math3d.Vec2{
			X: float32(majorR + innerR*math.Cos(a)),
			Y: float32(innerR * math.Sin(a)),
		}
	}
	solid, err := (csg.Polygon{
		Points:      outer,
		Holes:       [][]math3d.Vec2{hole},
		Mode:        csg.PolygonSpin,
		SpinDegrees: 360,
		SpinSides:   24,
	}).Build()
	if err != nil {
		t.Fatalf("build hollow torus: %v", err)
	}
	return solid.ToMesh()
}

func buildLShape(t *testing.T) csg.Result {
	t.Helper()
	solid, err := (csg.Polygon{
		Points: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 2, Y: 0},
			{X: 2, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 2},
			{X: 0, Y: 2},
		},
		Mode:  csg.PolygonDepth,
		Depth: 1.5,
	}).Build()
	if err != nil {
		t.Fatalf("build L-shape: %v", err)
	}
	return solid.ToMesh()
}

func TestSliceMeshShapesWatertightAndVolume(t *testing.T) {
	boxSolid, err := csg.Box(math3d.Vec3{X: 2, Y: 3, Z: 4})
	if err != nil {
		t.Fatal(err)
	}
	cylSolid, err := csg.Cylinder(1.0, 3.0, 32)
	if err != nil {
		t.Fatal(err)
	}
	torusSolid, err := csg.Torus(2.0, 0.5, 32, 16)
	if err != nil {
		t.Fatal(err)
	}
	hollowBoxSolid, err := boxSolid.ConvexShell(0.3, false, false)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		res      csg.Result
		plane    math3d.Plane
		uvScale  float32
		volTol   float64
		wantDiff bool
	}{
		{
			name:   "box_axis_aligned",
			res:    boxSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{X: 0.25}, math3d.Vec3{X: 1}),
			volTol: 1e-3,
		},
		{
			name:    "box_tilted_plane",
			res:     boxSolid.ToMesh(),
			plane:   math3d.PlaneFromPointNormal(math3d.Vec3{X: 0.1, Y: -0.2, Z: 0.3}, math3d.Vec3{X: 1, Y: 2, Z: -1.5}),
			uvScale: 0.5,
			volTol:  1e-3,
		},
		{
			name:   "box_diagonal_through_edges",
			res:    boxSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{X: 3, Y: 2, Z: 0}),
			volTol: 1e-3,
		},
		{
			name:   "cylinder_diagonal",
			res:    cylSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{Y: 0.2}, math3d.Vec3{X: 0.4, Y: 1, Z: -0.3}),
			volTol: 2e-3,
		},
		{
			name:   "cylinder_vertical_offcenter",
			res:    cylSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{X: 0.35}, math3d.Vec3{X: 1}),
			volTol: 2e-3,
		},
		{
			name:   "concave_L_diagonal",
			res:    buildLShape(t),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{X: 0.8, Y: 0.8}, math3d.Vec3{X: 1, Y: 1, Z: 0.2}),
			volTol: 1e-3,
		},
		{
			name:   "concave_L_coplanar_step",
			res:    buildLShape(t),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{Y: 1}, math3d.Vec3{Y: 1}),
			volTol: 1e-3,
		},
		{
			name:   "solid_torus_vertical_two_outer_loops",
			res:    torusSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Z: 1}),
			volTol: 5e-3,
		},
		{
			name:   "solid_torus_equator_annulus_hole",
			res:    torusSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Y: 1}),
			volTol: 5e-3,
		},
		{
			name:   "hollow_box_inner_hole",
			res:    hollowBoxSolid.ToMesh(),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{X: 0.1}, math3d.Vec3{X: 1, Y: 0.2, Z: 0.1}),
			volTol: 2e-3,
		},
		{
			name:   "hollow_torus_vertical_two_annuli",
			res:    buildHollowTorus(t),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Z: 1}),
			volTol: 5e-3,
		},
		{
			name:   "hollow_torus_tilted_multi_hole",
			res:    buildHollowTorus(t),
			plane:  math3d.PlaneFromPointNormal(math3d.Vec3{Y: 0.1}, math3d.Vec3{X: 0.2, Y: 1, Z: 0.3}),
			volTol: 5e-3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			origVol := tc.res.Volume()
			const interiorMat = 7
			front, back, err := csg.SliceMesh(tc.res.Mesh, tc.plane, csg.SliceOptions{
				InteriorMaterialID: interiorMat,
				CapUVScale:         tc.uvScale,
			})
			if err != nil {
				t.Fatalf("SliceMesh: %v", err)
			}
			assertWatertightDirected(t, front)
			assertWatertightDirected(t, back)
			assertApprox(t, "front+back volume", front.Volume()+back.Volume(), origVol, tc.volTol)

			normUV := tc.uvScale == 0
			assertCapTriangles(t, front, interiorMat, tc.plane.Normal.Scale(-1), normUV)
			assertCapTriangles(t, back, interiorMat, tc.plane.Normal, normUV)

			// Verify multi-material SubMeshes include both exterior (0) and interior (7).
			for sideName, side := range map[string]csg.Result{"front": front, "back": back} {
				parts := side.SubMeshes()
				if len(parts) != 2 || parts[0].MaterialID != 0 || parts[1].MaterialID != interiorMat {
					t.Errorf("%s SubMeshes = %d parts, want materials [0, %d]", sideName, len(parts), interiorMat)
				}
			}
		})
	}
}

func TestSliceMeshEdgeCases(t *testing.T) {
	boxSolid, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	boxRes := boxSolid.ToMesh()

	t.Run("miss_front_only_exact_copy", func(t *testing.T) {
		// Plane x = -5 with normal +X -> entire box has SignedDist >= 4 > 0.
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: -5}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 3})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		if len(back.Mesh.Positions) != 0 || len(back.Mesh.Indices) != 0 {
			t.Fatalf("expected empty back, got %d verts", len(back.Mesh.Positions))
		}
		if !slices.Equal(front.Mesh.Positions, boxRes.Mesh.Positions) || !slices.Equal(front.Mesh.Indices, boxRes.Mesh.Indices) {
			t.Fatal("expected exact copy on front side when plane misses mesh")
		}
		assertWatertightDirected(t, front)
	})

	t.Run("miss_back_only_exact_copy", func(t *testing.T) {
		// Plane x = +5 with normal +X -> entire box has SignedDist <= -4 < 0.
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: 5}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 3})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		if len(front.Mesh.Positions) != 0 || len(front.Mesh.Indices) != 0 {
			t.Fatalf("expected empty front, got %d verts", len(front.Mesh.Positions))
		}
		if !slices.Equal(back.Mesh.Positions, boxRes.Mesh.Positions) || !slices.Equal(back.Mesh.Indices, boxRes.Mesh.Indices) {
			t.Fatal("expected exact copy on back side when plane misses mesh")
		}
		assertWatertightDirected(t, back)
	})

	t.Run("tangent_coplanar_face", func(t *testing.T) {
		// Plane x = +1 with normal +X lies flush on the +X face of [-1, 1]^3.
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: 1}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 5})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		if len(front.Mesh.Indices) != 0 {
			t.Fatalf("expected empty front on tangent coplanar cut, got %d indices", len(front.Mesh.Indices))
		}
		assertWatertightDirected(t, back)
		assertApprox(t, "back volume", back.Volume(), 8.0, 1e-4)
		for _, mid := range back.MaterialIDs {
			if mid == 5 {
				t.Fatal("tangent coplanar cut should not generate duplicate interior cap faces")
			}
		}
	})

	t.Run("non_unit_plane_normal", func(t *testing.T) {
		// 4*x - 2 = 0 <=> x = 0.5, front is [0.5, 1] (vol 2), back is [-1, 0.5] (vol 6).
		pl := math3d.Plane{Normal: math3d.Vec3{X: 4, Y: 0, Z: 0}, D: -2}
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 2})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "front volume", front.Volume(), 2.0, 1e-4)
		assertApprox(t, "back volume", back.Volume(), 6.0, 1e-4)
	})

	t.Run("skip_cap_leaves_open_boundary", func(t *testing.T) {
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{
			InteriorMaterialID: 9,
			SkipCap:            true,
		})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		assertValidMesh(t, front)
		assertValidMesh(t, back)
		for _, mid := range front.MaterialIDs {
			if mid == 9 {
				t.Fatal("SkipCap should not emit interior cap triangles")
			}
		}
		if _, _, _, _, boundary, _ := meshTopology(front.Mesh); boundary == 0 {
			t.Fatal("SkipCap front mesh should have open boundary edges")
		}
	})

	t.Run("center_result", func(t *testing.T) {
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(boxRes.Mesh, pl, csg.SliceOptions{CenterResult: true})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		if c := front.Mesh.Bounds().Center(); !(c.Len() <= 1e-4) {
			t.Errorf("centered front bounds center = %v, want ~(0,0,0)", c)
		}
		if c := back.Mesh.Bounds().Center(); !(c.Len() <= 1e-4) {
			t.Errorf("centered back bounds center = %v, want ~(0,0,0)", c)
		}
	})

	t.Run("slice_result_preserves_multi_materials_and_colors", func(t *testing.T) {
		boxA, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
		boxB := boxA.Transform(math3d.Translate(math3d.Vec3{X: 1})).WithMaterial(1)
		combined, err := boxA.Union(boxB)
		if err != nil {
			t.Fatal(err)
		}
		res := combined.ToMesh()
		// Attach linear vertex colors to verify interpolation through split edges.
		res.Mesh.LinearColors = make([]math3d.Vec4, len(res.Mesh.Positions))
		for i, p := range res.Mesh.Positions {
			res.Mesh.LinearColors[i] = math3d.Vec4{X: (p.X + 1) * 0.3, Y: 0.5, Z: 0.8, W: 1}
		}
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{Y: 0}, math3d.Vec3{Y: 1})
		front, back, err := csg.SliceResult(res, pl, csg.SliceOptions{InteriorMaterialID: 2})
		if err != nil {
			t.Fatalf("SliceResult: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "summed volume", front.Volume()+back.Volume(), res.Volume(), 1e-3)
		if len(front.Mesh.LinearColors) != len(front.Mesh.Positions) {
			t.Fatalf("expected LinearColors preserved on front, got %d for %d positions", len(front.Mesh.LinearColors), len(front.Mesh.Positions))
		}
		parts := front.SubMeshes()
		if len(parts) != 3 || parts[0].MaterialID != 0 || parts[1].MaterialID != 1 || parts[2].MaterialID != 2 {
			t.Errorf("front SubMeshes = %d parts, want material IDs [0, 1, 2]", len(parts))
		}
	})

	t.Run("non_indexed_mesh_without_normals_or_uvs", func(t *testing.T) {
		raw := mesh3d.Mesh{
			Positions: make([]math3d.Vec3, 0, len(boxRes.Mesh.Indices)),
		}
		for _, idx := range boxRes.Mesh.Indices {
			raw.Positions = append(raw.Positions, boxRes.Mesh.Positions[idx])
		}
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(raw, pl, csg.SliceOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("SliceMesh non-indexed: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "summed volume", front.Volume()+back.Volume(), 8.0, 1e-4)
	})

	t.Run("invalid_inputs", func(t *testing.T) {
		validPlane := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Y: 1})
		badCases := []struct {
			name string
			res  csg.Result
			pl   math3d.Plane
			opts csg.SliceOptions
		}{
			{"empty_mesh", csg.Result{}, validPlane, csg.SliceOptions{}},
			{"zero_normal", boxRes, math3d.Plane{Normal: math3d.Vec3{}, D: 0}, csg.SliceOptions{}},
			{"nan_normal", boxRes, math3d.Plane{Normal: math3d.Vec3{X: float32(math.NaN())}, D: 0}, csg.SliceOptions{}},
			{"inf_d", boxRes, math3d.Plane{Normal: math3d.Vec3{Y: 1}, D: float32(math.Inf(1))}, csg.SliceOptions{}},
			{"negative_uv_scale", boxRes, validPlane, csg.SliceOptions{CapUVScale: -1}},
			{"nan_uv_scale", boxRes, validPlane, csg.SliceOptions{CapUVScale: float32(math.NaN())}},
			{"mismatched_mat_ids", csg.Result{Mesh: boxRes.Mesh, MaterialIDs: []int{0}}, validPlane, csg.SliceOptions{}},
			{"invalid_mesh_index", csg.Result{Mesh: mesh3d.Mesh{Positions: []math3d.Vec3{{}}, Indices: []uint32{0, 1, 2}}}, validPlane, csg.SliceOptions{}},
		}
		for _, bc := range badCases {
			t.Run(bc.name, func(t *testing.T) {
				_, _, err := csg.SliceResult(bc.res, bc.pl, bc.opts)
				if !errors.Is(err, csg.ErrInvalidInput) {
					t.Fatalf("err = %v, want ErrInvalidInput", err)
				}
			})
		}
	})
}

func assertVoronoiPartition(t *testing.T, orig csg.Result, sites []math3d.Vec3, shards []csg.FractureShard, opts csg.FractureOptions, volTol float64) {
	t.Helper()
	if len(shards) == 0 {
		t.Fatal("expected at least one fracture shard")
	}
	var sumVol float64
	for si, sh := range shards {
		assertWatertightDirected(t, sh.Result())
		if sh.SiteIndex < 0 || sh.SiteIndex >= len(sites) {
			t.Fatalf("shard %d SiteIndex = %d out of range [0, %d)", si, sh.SiteIndex, len(sites))
		}
		meshVol := sh.Result().Volume()
		assertApprox(t, "shard volume field vs mesh volume", float64(sh.Volume), meshVol, max(1e-4, meshVol*1e-4))
		sumVol += meshVol

		gotBounds := sh.Mesh.Bounds()
		if !(gotBounds.Min.Sub(sh.Bounds.Min).Len() <= 1e-5) || !(gotBounds.Max.Sub(sh.Bounds.Max).Len() <= 1e-5) {
			t.Fatalf("shard %d Bounds %v != Mesh.Bounds() %v", si, sh.Bounds, gotBounds)
		}

		// Verify centered shards have their volume centroid at the origin.
		if !opts.KeepWorldSpace {
			// Recompute centered mesh centroid via divergence theorem.
			var v6Sum float64
			var cSum math3d.Vec3
			m := sh.Mesh
			for i := 0; i+2 < len(m.Indices); i += 3 {
				a := m.Positions[m.Indices[i]]
				b := m.Positions[m.Indices[i+1]]
				c := m.Positions[m.Indices[i+2]]
				v6 := float64(a.Dot(b.Cross(c)))
				v6Sum += v6
				cSum = cSum.Add(a.Add(b).Add(c).Scale(float32(v6)))
			}
			sz := sh.Bounds.Size()
			shExt := max(float32(1e-9), max(sz.X, max(sz.Y, sz.Z)))
			localCentroid := cSum.Scale(float32(1.0 / (4.0 * v6Sum)))
			if !(localCentroid.Len() <= 2e-3*shExt) {
				t.Errorf("shard %d centered centroid = %v, want ~(0,0,0)", si, localCentroid)
			}
		}

		// Verify non-overlapping Voronoi ownership: every vertex in world space
		// must be at least as close to its owning site as to every other site.
		origSz := orig.Mesh.Bounds().Size()
		origExt := max(float32(1e-9), max(origSz.X, max(origSz.Y, origSz.Z)))
		ownTol := max(2e-3*origExt, 1e-6*sh.Offset.Len())
		ownSite := sites[sh.SiteIndex]
		for vi, p := range sh.Mesh.Positions {
			wp := p
			if !opts.KeepWorldSpace {
				wp = p.Add(sh.Offset)
			}
			dOwn := wp.Dist(ownSite)
			for j, other := range sites {
				dOther := wp.Dist(other)
				if !(dOwn <= dOther+ownTol) {
					t.Fatalf("shard %d (site %d) vertex %d world=%v is closer to site %d (dist %.5f) than own site (dist %.5f)",
						si, sh.SiteIndex, vi, wp, j, dOther, dOwn)
				}
			}
		}
	}
	assertApprox(t, "summed shard volume vs original", sumVol, orig.Volume(), volTol)
}

func TestFractureVoronoiConvexAndConcave(t *testing.T) {
	boxSolid, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	sphereSolid, err := csg.Sphere(1.2, 20, 10)
	if err != nil {
		t.Fatal(err)
	}
	cylSolid, err := csg.Cylinder(1.0, 2.5, 24)
	if err != nil {
		t.Fatal(err)
	}
	hollowBoxSolid, err := boxSolid.ConvexShell(0.35, false, false)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name           string
		res            csg.Result
		siteCount      int
		seed           uint64
		keepWorldSpace bool
		volTol         float64
	}{
		{"box_1_site", boxSolid.ToMesh(), 1, 101, false, 1e-4},
		{"box_2_sites", boxSolid.ToMesh(), 2, 102, false, 1e-3},
		{"box_8_sites", boxSolid.ToMesh(), 8, 103, false, 2e-3},
		{"box_16_sites", boxSolid.ToMesh(), 16, 104, false, 5e-3},
		{"box_8_sites_world_space", boxSolid.ToMesh(), 8, 105, true, 2e-3},
		{"sphere_8_sites", sphereSolid.ToMesh(), 8, 201, false, 5e-3},
		{"sphere_16_sites", sphereSolid.ToMesh(), 16, 202, false, 5e-3},
		{"cylinder_12_sites", cylSolid.ToMesh(), 12, 301, false, 5e-3},
		{"concave_L_8_sites", buildLShape(t), 8, 401, false, 5e-3},
		{"hollow_box_6_sites", hollowBoxSolid.ToMesh(), 6, 501, false, 5e-3},
		{"hollow_torus_6_sites", buildHollowTorus(t), 6, 601, false, 1e-2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sites := csg.GenerateVoronoiSites(tc.res.Mesh.Bounds(), tc.siteCount, tc.seed)
			if len(sites) != tc.siteCount {
				t.Fatalf("GenerateVoronoiSites len = %d, want %d", len(sites), tc.siteCount)
			}
			opts := csg.FractureOptions{
				InteriorMaterialID: 4,
				KeepWorldSpace:     tc.keepWorldSpace,
			}
			shards, err := csg.FractureVoronoi(tc.res.Mesh, sites, opts)
			if err != nil {
				t.Fatalf("FractureVoronoi: %v", err)
			}
			assertVoronoiPartition(t, tc.res, sites, shards, opts, tc.volTol)
			if tc.siteCount > 1 {
				// Multi-site fracture must introduce interior cap material on cut faces.
				sawInterior := false
				for _, sh := range shards {
					if slices.Contains(sh.MaterialIDs, 4) {
						sawInterior = true
						break
					}
				}
				if !sawInterior {
					t.Error("expected interior material ID 4 on Voronoi fracture faces")
				}
			}
		})
	}
}

func TestFractureVoronoiEdgeCasesAndDeterminism(t *testing.T) {
	boxSolid, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	boxRes := boxSolid.ToMesh()

	t.Run("duplicate_and_nearly_coincident_sites", func(t *testing.T) {
		sites := []math3d.Vec3{
			{X: -0.5, Y: 0, Z: 0},
			{X: -0.5, Y: 0, Z: 0},        // exact duplicate
			{X: -0.5 + 1e-7, Y: 0, Z: 0}, // nearly coincident
			{X: 0.5, Y: 0, Z: 0},
			{X: 0.5, Y: 0, Z: 0}, // exact duplicate
		}
		shards, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("FractureVoronoi: %v", err)
		}
		if len(shards) != 2 {
			t.Fatalf("got %d shards, want 2 after deduplicating coincident sites", len(shards))
		}
		if shards[0].SiteIndex != 0 || shards[1].SiteIndex != 3 {
			t.Errorf("SiteIndices = [%d, %d], want [0, 3]", shards[0].SiteIndex, shards[1].SiteIndex)
		}
		assertVoronoiPartition(t, boxRes, sites, shards, csg.FractureOptions{InteriorMaterialID: 1}, 1e-3)
	})

	t.Run("out_of_bounds_sites_skip_empty_cells", func(t *testing.T) {
		sites := []math3d.Vec3{
			{X: -0.5, Y: 0, Z: 0},
			{X: 0.5, Y: 0, Z: 0},
			{X: 100, Y: 0, Z: 0},  // completely shielded by (0.5, 0, 0)
			{X: -100, Y: 0, Z: 0}, // completely shielded by (-0.5, 0, 0)
		}
		shards, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 2})
		if err != nil {
			t.Fatalf("FractureVoronoi: %v", err)
		}
		if len(shards) != 2 {
			t.Fatalf("got %d shards, want 2 (empty out-of-bounds cells skipped)", len(shards))
		}
		assertVoronoiPartition(t, boxRes, sites, shards, csg.FractureOptions{InteriorMaterialID: 2}, 1e-3)
	})

	t.Run("min_shard_volume_filters_small_shards", func(t *testing.T) {
		// Split [-1, 1]^3 at x = 0.9: back shard vol = 7.6, front shard vol = 0.4.
		sites := []math3d.Vec3{
			{X: 0.8, Y: 0, Z: 0},
			{X: 1.0, Y: 0, Z: 0},
		}
		shards, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{MinShardVolume: 1.0})
		if err != nil {
			t.Fatalf("FractureVoronoi: %v", err)
		}
		if len(shards) != 1 {
			t.Fatalf("got %d shards, want 1 after MinShardVolume filter", len(shards))
		}
		assertApprox(t, "surviving shard volume", float64(shards[0].Volume), 7.6, 1e-3)
	})

	t.Run("keep_world_space_matches_centered_plus_offset", func(t *testing.T) {
		sites := csg.GenerateVoronoiSites(boxRes.Mesh.Bounds(), 6, 777)
		centered, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatal(err)
		}
		world, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 1, KeepWorldSpace: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(centered) != len(world) {
			t.Fatalf("shard count mismatch: %d vs %d", len(centered), len(world))
		}
		for i := range centered {
			if centered[i].Offset != world[i].Offset {
				t.Fatalf("shard %d offset mismatch: %v vs %v", i, centered[i].Offset, world[i].Offset)
			}
			bLocal := centered[i].Bounds
			bWorld := world[i].Bounds
			if !(bLocal.Min.Add(centered[i].Offset).Sub(bWorld.Min).Len() <= 1e-4) ||
				!(bLocal.Max.Add(centered[i].Offset).Sub(bWorld.Max).Len() <= 1e-4) {
				t.Errorf("shard %d bounds mismatch between centered+offset and world space", i)
			}
		}
	})

	t.Run("determinism", func(t *testing.T) {
		sites := csg.GenerateVoronoiSites(boxRes.Mesh.Bounds(), 10, 999)
		a, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 3})
		if err != nil {
			t.Fatal(err)
		}
		b, err := csg.FractureVoronoi(boxRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 3})
		if err != nil {
			t.Fatal(err)
		}
		if len(a) != len(b) {
			t.Fatalf("determinism shard count mismatch: %d vs %d", len(a), len(b))
		}
		for i := range a {
			if a[i].SiteIndex != b[i].SiteIndex || a[i].Offset != b[i].Offset || a[i].Volume != b[i].Volume {
				t.Fatalf("shard %d metadata non-deterministic", i)
			}
			if !slices.Equal(a[i].Mesh.Positions, b[i].Mesh.Positions) ||
				!slices.Equal(a[i].Mesh.Normals, b[i].Mesh.Normals) ||
				!slices.Equal(a[i].Mesh.UVs, b[i].Mesh.UVs) ||
				!slices.Equal(a[i].Mesh.Indices, b[i].Mesh.Indices) ||
				!slices.Equal(a[i].MaterialIDs, b[i].MaterialIDs) {
				t.Fatalf("shard %d geometry non-deterministic", i)
			}
		}
	})

	t.Run("invalid_inputs_and_dos_guard", func(t *testing.T) {
		goodSites := []math3d.Vec3{{X: 0}}
		if _, err := csg.FractureVoronoi(boxRes.Mesh, nil, csg.FractureOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("nil sites err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.FractureVoronoi(boxRes.Mesh, []math3d.Vec3{{X: float32(math.NaN())}}, csg.FractureOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("NaN site err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.FractureVoronoi(boxRes.Mesh, []math3d.Vec3{{Z: float32(math.Inf(-1))}}, csg.FractureOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("Inf site err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.FractureVoronoi(boxRes.Mesh, goodSites, csg.FractureOptions{CapUVScale: -0.5}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("negative CapUVScale err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.FractureVoronoi(boxRes.Mesh, goodSites, csg.FractureOptions{MinShardVolume: -0.1}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("negative MinShardVolume err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.FractureVoronoi(mesh3d.Mesh{}, goodSites, csg.FractureOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("empty mesh err = %v, want ErrInvalidInput", err)
		}
		tooMany := make([]math3d.Vec3, 1025)
		if _, err := csg.FractureVoronoi(boxRes.Mesh, tooMany, csg.FractureOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
			t.Errorf("too many sites err = %v, want ErrComplexityLimit", err)
		}
	})

	t.Run("generate_voronoi_sites", func(t *testing.T) {
		if got := csg.GenerateVoronoiSites(math3d.AABBEmpty(), 5, 1); got != nil {
			t.Errorf("empty bounds = %v, want nil", got)
		}
		if got := csg.GenerateVoronoiSites(boxRes.Mesh.Bounds(), 0, 1); got != nil {
			t.Errorf("count=0 = %v, want nil", got)
		}
		b := math3d.AABB{Min: math3d.Vec3{X: -2, Y: 1, Z: -3}, Max: math3d.Vec3{X: 4, Y: 5, Z: 2}}
		s1 := csg.GenerateVoronoiSites(b, 32, 42)
		s2 := csg.GenerateVoronoiSites(b, 32, 42)
		if !slices.Equal(s1, s2) {
			t.Fatal("GenerateVoronoiSites is not deterministic")
		}
		for i, p := range s1 {
			if !b.Contains(p) {
				t.Fatalf("site %d = %v outside bounds %v", i, p, b)
			}
		}
	})
}

func TestSliceAndFractureStressScalesAndMultiMaterial(t *testing.T) {
	t.Run("far_from_origin_and_tiny_scale", func(t *testing.T) {
		bigBox, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
		if err != nil {
			t.Fatal(err)
		}
		shifted := bigBox.Transform(math3d.Translate(math3d.Vec3{X: 500, Y: -300, Z: 1000})).ToMesh()
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: 500.2, Y: -300, Z: 1000}, math3d.Vec3{X: 1, Y: 0.5, Z: -0.25})
		front, back, err := csg.SliceMesh(shifted.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("shifted SliceMesh: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "shifted volume", front.Volume()+back.Volume(), shifted.Volume(), 5e-3)

		shiftedSites := csg.GenerateVoronoiSites(shifted.Mesh.Bounds(), 8, 55)
		shiftedShards, err := csg.FractureVoronoi(shifted.Mesh, shiftedSites, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("shifted FractureVoronoi: %v", err)
		}
		assertVoronoiPartition(t, shifted, shiftedSites, shiftedShards, csg.FractureOptions{InteriorMaterialID: 1}, 5e-2)

		tinyBox, err := csg.Box(math3d.Vec3{X: 0.002, Y: 0.002, Z: 0.002})
		if err != nil {
			t.Fatal(err)
		}
		tinyRes := tinyBox.ToMesh()
		tinySites := csg.GenerateVoronoiSites(tinyRes.Mesh.Bounds(), 4, 88)
		shards, err := csg.FractureVoronoi(tinyRes.Mesh, tinySites, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("tiny FractureVoronoi: %v", err)
		}
		assertVoronoiPartition(t, tinyRes, tinySites, shards, csg.FractureOptions{InteriorMaterialID: 1}, 1e-10)
	})

	t.Run("fracture_voronoi_result_preserves_multi_materials", func(t *testing.T) {
		boxA, _ := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
		boxB := boxA.Transform(math3d.Translate(math3d.Vec3{X: 1})).WithMaterial(1)
		combined, err := boxA.Union(boxB)
		if err != nil {
			t.Fatal(err)
		}
		res := combined.ToMesh()
		sites := csg.GenerateVoronoiSites(res.Mesh.Bounds(), 6, 314)
		opts := csg.FractureOptions{InteriorMaterialID: 2}
		shards, err := csg.FractureVoronoiResult(res, sites, opts)
		if err != nil {
			t.Fatalf("FractureVoronoiResult: %v", err)
		}
		assertVoronoiPartition(t, res, sites, shards, opts, 5e-3)
		seenMat := make(map[int]bool)
		for _, sh := range shards {
			for _, mid := range sh.MaterialIDs {
				seenMat[mid] = true
			}
		}
		if !seenMat[0] || !seenMat[1] || !seenMat[2] {
			t.Errorf("expected materials {0, 1, 2} across shards, got %v", seenMat)
		}
	})

	t.Run("randomized_planes_watertight_stress", func(t *testing.T) {
		boxSolid, _ := csg.Box(math3d.Vec3{X: 2, Y: 3, Z: 4})
		shapes := []struct {
			name string
			res  csg.Result
		}{
			{"box", boxSolid.ToMesh()},
			{"lshape", buildLShape(t)},
		}
		for _, sh := range shapes {
			bounds := sh.res.Mesh.Bounds()
			pts := csg.GenerateVoronoiSites(bounds, 20, 12345)
			dirs := csg.GenerateVoronoiSites(math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}, 20, 67890)
			for i := range pts {
				if dirs[i].LenSq() < 1e-4 {
					continue
				}
				pl := math3d.PlaneFromPointNormal(pts[i], dirs[i])
				front, back, err := csg.SliceMesh(sh.res.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 1})
				if err != nil {
					t.Fatalf("%s plane %d: %v", sh.name, i, err)
				}
				if len(front.Mesh.Indices) > 0 {
					assertWatertightDirected(t, front)
				}
				if len(back.Mesh.Indices) > 0 {
					assertWatertightDirected(t, back)
				}
				assertApprox(t, sh.name+" summed volume", front.Volume()+back.Volume(), sh.res.Volume(), 5e-3)
			}
		}
	})
}

func TestSliceAndFractureReviewRegressions(t *testing.T) {
	t.Run("extreme_world_offset_1e5", func(t *testing.T) {
		box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
		if err != nil {
			t.Fatal(err)
		}
		const off = float32(1e5)
		shifted := box.Transform(math3d.Translate(math3d.Vec3{X: off, Y: off, Z: off})).ToMesh()
		// Plane x = 1e5 splits the 2x2x2 cube cleanly into two 1x2x2 halves.
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: off, Y: off, Z: off}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(shifted.Mesh, pl, csg.SliceOptions{
			InteriorMaterialID: 2,
			CenterResult:       true,
		})
		if err != nil {
			t.Fatalf("SliceMesh at 1e5: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "1e5 front volume", front.Volume(), 4.0, 1e-2)
		assertApprox(t, "1e5 back volume", back.Volume(), 4.0, 1e-2)

		sites := csg.GenerateVoronoiSites(shifted.Mesh.Bounds(), 8, 4242)
		shards, err := csg.FractureVoronoi(shifted.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 3})
		if err != nil {
			t.Fatalf("FractureVoronoi at 1e5: %v", err)
		}
		assertVoronoiPartition(t, shifted, sites, shards, csg.FractureOptions{InteriorMaterialID: 3}, 5e-2)
	})

	t.Run("tiny_scale_1e-4_and_near_coincident_sites", func(t *testing.T) {
		const s = float32(1e-4)
		unitBox, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
		if err != nil {
			t.Fatal(err)
		}
		tinyRes := unitBox.ToMesh()
		for i := range tinyRes.Mesh.Positions {
			tinyRes.Mesh.Positions[i] = tinyRes.Mesh.Positions[i].Scale(s)
		}
		wantVol := float64(s) * float64(s) * float64(s)

		pl := math3d.PlaneFromPointNormal(math3d.Vec3{X: s * 0.1}, math3d.Vec3{X: 1, Y: 0.5, Z: -0.25})
		front, back, err := csg.SliceMesh(tinyRes.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("tiny SliceMesh: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "tiny slice summed volume", front.Volume()+back.Volume(), wantVol, wantVol*1e-3)

		// Sites separated by 1e-11 (distinct in float32 at 2e-5, yet within
		// 1e-6 * 1e-4 = 1e-10) must deduplicate to 2 shards without doubling volume.
		sites := []math3d.Vec3{
			{X: -2e-5, Y: 0, Z: 0},
			{X: -2e-5 + 1e-11, Y: 0, Z: 0},
			{X: 2e-5, Y: 0, Z: 0},
		}
		shards, err := csg.FractureVoronoi(tinyRes.Mesh, sites, csg.FractureOptions{InteriorMaterialID: 2})
		if err != nil {
			t.Fatalf("tiny FractureVoronoi: %v", err)
		}
		if len(shards) != 2 {
			t.Fatalf("got %d shards, want 2 after deduplicating near-coincident tiny-scale sites", len(shards))
		}
		assertVoronoiPartition(t, tinyRes, sites, shards, csg.FractureOptions{InteriorMaterialID: 2}, wantVol*1e-3)
	})

	t.Run("perpendicular_thin_rib_inside_plane_eps", func(t *testing.T) {
		// Build a closed box [-1, 1]^3 whose vertical side walls have an extra
		// horizontal strip spanning y in [-4e-7, +4e-7] (strictly inside
		// [-workPlaneEps, +workPlaneEps] for a cut at y = 0). Those vertical
		// triangles have normal perpendicular to +Y and must be split cleanly
		// rather than dropped.
		ys := [4]float32{-1, -4e-7, 4e-7, 1}
		ring := [4][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
		var m mesh3d.Mesh
		for _, y := range ys {
			for _, xz := range ring {
				m.Positions = append(m.Positions, math3d.Vec3{X: xz[0], Y: y, Z: xz[1]})
			}
		}
		addQuad := func(a, b, c, d uint32) {
			m.Indices = append(m.Indices, a, b, c, a, c, d)
		}
		// Side wall bands (outward CCW when viewed from outside).
		for band := uint32(0); band < 3; band++ {
			lo := band * 4
			hi := (band + 1) * 4
			for side := uint32(0); side < 4; side++ {
				next := (side + 1) % 4
				addQuad(lo+side, hi+side, hi+next, lo+next)
			}
		}
		// Bottom cap (y = -1, normal -Y) and top cap (y = +1, normal +Y).
		addQuad(0, 1, 2, 3)
		addQuad(12, 15, 14, 13)

		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Y: 1})
		front, back, err := csg.SliceMesh(m, pl, csg.SliceOptions{InteriorMaterialID: 5})
		if err != nil {
			t.Fatalf("SliceMesh thin perpendicular rib: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "front volume", front.Volume(), 4.0, 1e-3)
		assertApprox(t, "back volume", back.Volume(), 4.0, 1e-3)
	})

	t.Run("multi_level_nesting_depth_2_island_in_hole", func(t *testing.T) {
		// Outer hollow box ([-2, 2]^3 minus [-1.2, 1.2]^3) plus a smaller solid
		// box ([-0.5, 0.5]^3) centered inside the cavity yields 3 nested loops
		// on y = 0: depth 0 outer CCW, depth 1 hole CW, depth 2 inner island CCW.
		outerBox, err := csg.Box(math3d.Vec3{X: 4, Y: 4, Z: 4})
		if err != nil {
			t.Fatal(err)
		}
		shell, err := outerBox.ConvexShell(0.8, false, false)
		if err != nil {
			t.Fatal(err)
		}
		core, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
		if err != nil {
			t.Fatal(err)
		}
		nested, err := shell.Union(core)
		if err != nil {
			t.Fatal(err)
		}
		res := nested.ToMesh()
		wantVol := 64.0 - math.Pow(2.4, 3) + 1.0
		assertApprox(t, "nested source volume", res.Volume(), wantVol, 1e-3)

		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Y: 1})
		front, back, err := csg.SliceMesh(res.Mesh, pl, csg.SliceOptions{InteriorMaterialID: 6})
		if err != nil {
			t.Fatalf("SliceMesh depth-2 nested: %v", err)
		}
		assertWatertightDirected(t, front)
		assertWatertightDirected(t, back)
		assertApprox(t, "depth-2 front volume", front.Volume(), wantVol*0.5, 1e-2)
		assertApprox(t, "depth-2 back volume", back.Volume(), wantVol*0.5, 1e-2)
	})

	t.Run("open_non_watertight_mesh_graceful", func(t *testing.T) {
		// Single open quad spanning x in [-1, 1] sliced at x = 0 must not panic or hang.
		quad := mesh3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -1, Y: -1, Z: 0},
				{X: 1, Y: -1, Z: 0},
				{X: 1, Y: 1, Z: 0},
				{X: -1, Y: 1, Z: 0},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{X: 1})
		front, back, err := csg.SliceMesh(quad, pl, csg.SliceOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("SliceMesh open quad: %v", err)
		}
		assertValidMesh(t, front)
		assertValidMesh(t, back)
	})

	t.Run("voronoi_budget_and_cap_ring_complexity_guards", func(t *testing.T) {
		// Dense sphere with many sites must stop cleanly with ErrComplexityLimit.
		denseSphere, err := csg.Sphere(1.0, 128, 64)
		if err != nil {
			t.Fatal(err)
		}
		res := denseSphere.ToMesh()
		sites := csg.GenerateVoronoiSites(res.Mesh.Bounds(), 400, 9001)
		if _, err := csg.FractureVoronoi(res.Mesh, sites, csg.FractureOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
			t.Fatalf("dense Voronoi err = %v, want ErrComplexityLimit", err)
		}

		// Closed prism with 4200 radial segments exceeds maxCapRingVertices (4096)
		// when sliced across its waist.
		const nSeg = 4200
		var prism mesh3d.Mesh
		prism.Positions = make([]math3d.Vec3, 0, 2*nSeg+2)
		for i := range nSeg {
			a := 2 * math.Pi * float64(i) / float64(nSeg)
			c, s := float32(math.Cos(a)), float32(math.Sin(a))
			prism.Positions = append(prism.Positions, math3d.Vec3{X: c, Y: -1, Z: s})
		}
		for i := range nSeg {
			a := 2 * math.Pi * float64(i) / float64(nSeg)
			c, s := float32(math.Cos(a)), float32(math.Sin(a))
			prism.Positions = append(prism.Positions, math3d.Vec3{X: c, Y: 1, Z: s})
		}
		botCenter := uint32(len(prism.Positions))
		prism.Positions = append(prism.Positions, math3d.Vec3{Y: -1})
		topCenter := uint32(len(prism.Positions))
		prism.Positions = append(prism.Positions, math3d.Vec3{Y: 1})
		for i := range uint32(nSeg) {
			next := (i + 1) % uint32(nSeg)
			b0, b1 := i, next
			t0, t1 := uint32(nSeg)+i, uint32(nSeg)+next
			prism.Indices = append(prism.Indices, b0, t0, t1, b0, t1, b1)
			prism.Indices = append(prism.Indices, botCenter, b0, b1)
			prism.Indices = append(prism.Indices, topCenter, t1, t0)
		}
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{}, math3d.Vec3{Y: 1})
		if _, _, err := csg.SliceMesh(prism, pl, csg.SliceOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
			t.Fatalf("oversized cap ring err = %v, want ErrComplexityLimit", err)
		}
	})

	t.Run("voronoi_extra_edge_cases_and_non_finite_volume_guard", func(t *testing.T) {
		box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
		if err != nil {
			t.Fatal(err)
		}
		boxRes := box.ToMesh()

		// Single site with KeepWorldSpace: true.
		singleWorld, err := csg.FractureVoronoi(boxRes.Mesh, []math3d.Vec3{{X: 0.25}}, csg.FractureOptions{KeepWorldSpace: true})
		if err != nil || len(singleWorld) != 1 {
			t.Fatalf("single site KeepWorldSpace: len=%d err=%v", len(singleWorld), err)
		}
		assertWatertightDirected(t, singleWorld[0].Result())
		if !(singleWorld[0].Bounds.Min.Sub(boxRes.Mesh.Bounds().Min).Len() <= 1e-4) {
			t.Errorf("single site KeepWorldSpace bounds = %v, want %v", singleWorld[0].Bounds, boxRes.Mesh.Bounds())
		}

		// Collinear sites along X.
		collinear := []math3d.Vec3{{X: -0.75}, {X: -0.25}, {X: 0.25}, {X: 0.75}}
		colShards, err := csg.FractureVoronoi(boxRes.Mesh, collinear, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("collinear Voronoi: %v", err)
		}
		if len(colShards) != 4 {
			t.Fatalf("collinear shards = %d, want 4", len(colShards))
		}
		assertVoronoiPartition(t, boxRes, collinear, colShards, csg.FractureOptions{InteriorMaterialID: 1}, 1e-3)

		// Coplanar sites in y = 0 plane.
		coplanar := []math3d.Vec3{
			{X: -0.5, Z: -0.5},
			{X: 0.5, Z: -0.5},
			{X: 0.5, Z: 0.5},
			{X: -0.5, Z: 0.5},
		}
		copShards, err := csg.FractureVoronoi(boxRes.Mesh, coplanar, csg.FractureOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("coplanar Voronoi: %v", err)
		}
		if len(copShards) != 4 {
			t.Fatalf("coplanar shards = %d, want 4", len(copShards))
		}
		assertVoronoiPartition(t, boxRes, coplanar, copShards, csg.FractureOptions{InteriorMaterialID: 1}, 1e-3)

		// MinShardVolume larger than entire mesh filters all shards cleanly (len == 0, err == nil).
		emptySingle, err := csg.FractureVoronoi(boxRes.Mesh, []math3d.Vec3{{}}, csg.FractureOptions{MinShardVolume: 100})
		if err != nil || len(emptySingle) != 0 {
			t.Fatalf("single-site filtered all: len=%d err=%v, want 0/nil", len(emptySingle), err)
		}
		emptyMulti, err := csg.FractureVoronoi(boxRes.Mesh, collinear, csg.FractureOptions{MinShardVolume: 100})
		if err != nil || len(emptyMulti) != 0 {
			t.Fatalf("multi-site filtered all: len=%d err=%v, want 0/nil", len(emptyMulti), err)
		}

		// NaN / Inf options return ErrInvalidInput.
		for _, opt := range []csg.FractureOptions{
			{MinShardVolume: float32(math.NaN())},
			{MinShardVolume: float32(math.Inf(1))},
			{CapUVScale: float32(math.NaN())},
			{CapUVScale: float32(math.Inf(1))},
		} {
			if _, err := csg.FractureVoronoi(boxRes.Mesh, []math3d.Vec3{{}}, opt); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("opt %+v err = %v, want ErrInvalidInput", opt, err)
			}
		}

		// Huge box whose volume (1e42) overflows float32 to +Inf must not return
		// any shard with a non-finite Volume or Offset.
		hugeBox, err := csg.Box(math3d.Vec3{X: 1e14, Y: 1e14, Z: 1e14})
		if err != nil {
			t.Fatal(err)
		}
		hugeRes := hugeBox.ToMesh()
		if sh, err := csg.FractureVoronoi(hugeRes.Mesh, []math3d.Vec3{{}}, csg.FractureOptions{}); err != nil || len(sh) != 0 {
			t.Fatalf("huge single-site overflow guard: len=%d err=%v, want 0/nil", len(sh), err)
		}
		hugeSites := []math3d.Vec3{{X: -1e13}, {X: 1e13}}
		if sh, err := csg.FractureVoronoi(hugeRes.Mesh, hugeSites, csg.FractureOptions{}); err != nil || len(sh) != 0 {
			t.Fatalf("huge multi-site overflow guard: len=%d err=%v, want 0/nil", len(sh), err)
		}
	})

	t.Run("interop_shade_glb_and_collider", func(t *testing.T) {
		cyl, err := csg.Cylinder(1.0, 2.0, 20)
		if err != nil {
			t.Fatal(err)
		}
		pl := math3d.PlaneFromPointNormal(math3d.Vec3{Y: 0.2}, math3d.Vec3{X: 0.3, Y: 1, Z: 0})
		front, _, err := csg.SliceMesh(cyl.ToMesh().Mesh, pl, csg.SliceOptions{InteriorMaterialID: 1})
		if err != nil {
			t.Fatalf("SliceMesh: %v", err)
		}
		flat := front.Shade(csg.ShadingFlat, 0)
		smooth := front.Shade(csg.ShadingSmooth, 45)
		assertValidMesh(t, flat)
		assertValidMesh(t, smooth)
		glbBytes, err := csg.EncodeGLB(smooth, csg.GLBOptions{
			Name: "sliced_cyl",
			Materials: []csg.GLBMaterial{
				{Name: "outer", Roughness: 0.5},
				{Name: "inner", Roughness: 0.9},
			},
			Collider: csg.GLBCollider{Enabled: true},
		})
		if err != nil || len(glbBytes) == 0 {
			t.Fatalf("EncodeGLB sliced: len=%d err=%v", len(glbBytes), err)
		}
		if col := csg.ColliderFromMesh(front.Mesh, math3d.Mat4Identity()); col == nil {
			t.Fatal("ColliderFromMesh returned nil for sliced mesh")
		}

		sites := csg.GenerateVoronoiSites(front.Mesh.Bounds(), 4, 77)
		shards, err := csg.FractureVoronoiResult(front, sites, csg.FractureOptions{InteriorMaterialID: 2})
		if err != nil || len(shards) == 0 {
			t.Fatalf("FractureVoronoiResult: len=%d err=%v", len(shards), err)
		}
		shRes := shards[0].Result().Shade(csg.ShadingSmooth, 35)
		assertValidMesh(t, shRes)
		if data, err := csg.EncodeGLB(shRes, csg.GLBOptions{Name: "shard0"}); err != nil || len(data) == 0 {
			t.Fatalf("EncodeGLB shard: len=%d err=%v", len(data), err)
		}
		if col := csg.ColliderFromMesh(shards[0].Mesh, math3d.Translate(shards[0].Offset)); col == nil {
			t.Fatal("ColliderFromMesh returned nil for fracture shard")
		}
	})
}
