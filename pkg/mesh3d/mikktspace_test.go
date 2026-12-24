package mesh3d_test

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func assertMikkCornersClose(t *testing.T, got, want []math3d.Vec4, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d corner tangents, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if !(math.Abs(float64(g.X-w.X)) <= tol) ||
			!(math.Abs(float64(g.Y-w.Y)) <= tol) ||
			!(math.Abs(float64(g.Z-w.Z)) <= tol) ||
			g.W != w.W {
			t.Errorf("corner %d: got %v, want %v (tol %g)", i, g, w, tol)
		}
	}
}

func assertOrthonormalTangent(t *testing.T, label string, tg math3d.Vec4, n math3d.Vec3) {
	t.Helper()
	tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
	if d := tan.Dot(n); !(math.Abs(float64(d)) <= 1e-5) || !(math.Abs(float64(tan.Len()-1)) <= 1e-5) {
		t.Errorf("%s: tangent %v is not a unit vector orthogonal to normal %v", label, tg, n)
	}
	if tg.W != 1 && tg.W != -1 {
		t.Errorf("%s: tangent W = %v, want +1 or -1", label, tg.W)
	}
}

func TestGenerateMikkTSpaceCornersNonPlanarQuadsMatchReference(t *testing.T) {
	t.Run("twisted_single_quad", func(t *testing.T) {
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0.4},
			{X: 1, Y: 1, Z: -0.3},
			{X: 0, Y: 1, Z: 0.5},
		}
		nrm := []math3d.Vec3{
			math3d.Vec3{X: -0.2, Y: -0.1, Z: 1}.Norm(),
			math3d.Vec3{X: 0.3, Y: -0.2, Z: 1}.Norm(),
			math3d.Vec3{X: 0.1, Y: 0.25, Z: 1}.Norm(),
			math3d.Vec3{X: -0.15, Y: 0.3, Z: 1}.Norm(),
		}
		uv := []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1.2, Y: 0.9},
			{X: 0.9, Y: 0.1},
			{X: 0.1, Y: 0},
		}
		faces := [][]uint32{{0, 1, 2, 3}}

		got, err := mesh3d.GenerateMikkTSpaceCorners(faces, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		// Reference output from mikktspace.c (commit 3e895b49) with V flipped to glTF convention.
		want := []math3d.Vec4{
			{X: 0.980490804, Y: -0.0430487134, Z: 0.191793308, W: 1},
			{X: 0.958829284, Y: 0.0229901988, Z: -0.283050686, W: 1},
			{X: 0.995230556, Y: -0.0369244181, Z: -0.0902919695, W: 1},
			{X: 0.934533536, Y: 0.354256719, Z: 0.0339029692, W: 1},
		}
		assertMikkCornersClose(t, got, want, 1e-6)

		// At a tight angular threshold (1 deg), quad-native MikkTSpace keeps the quad's two triangles joined (bSameOrgFace), whereas naive pre-triangulation splits them along the diagonal.
		quadTight, err := mesh3d.GenerateMikkTSpaceCornersWithThreshold(faces, pos, nrm, uv, 1)
		if err != nil {
			t.Fatal(err)
		}
		// UV diagonal 0-2 squared length is 0.9^2 + 0.9^2 = 1.62; 1-3 is 1.1^2 + 0.9^2 = 2.02, so diag 0-2 is shorter.
		triSplit, err := mesh3d.GenerateMikkTSpaceCornersWithThreshold([][]uint32{{0, 1, 2}, {0, 2, 3}}, pos, nrm, uv, 1)
		if err != nil {
			t.Fatal(err)
		}
		// Corner 0 of the quad equals quadTight[0], while naive triangulation gives two distinct tangents at vertex 0 (triSplit[0] vs triSplit[3]).
		if triSplit[0] == triSplit[3] {
			t.Fatalf("expected naive triangulation to split non-planar quad at diagonal corner 0 under 1 deg threshold; both were %v", triSplit[0])
		}
		if quadTight[0] == triSplit[0] || quadTight[0] == triSplit[3] {
			t.Fatalf("expected quad-native corner 0 (%v) to differ from both naive split halves (%v, %v)", quadTight[0], triSplit[0], triSplit[3])
		}
	})

	t.Run("curved_2x2_quad_grid", func(t *testing.T) {
		var pos, nrm []math3d.Vec3
		var uv []math3d.Vec2
		for r := range 3 {
			for c := range 3 {
				x, y := float32(c), float32(r)
				z := 0.35 * float32(math.Sin(float64(x)*1.1)*math.Cos(float64(y)*0.9))
				dzdx := 0.35 * 1.1 * float32(math.Cos(float64(x)*1.1)*math.Cos(float64(y)*0.9))
				dzdy := -0.35 * 0.9 * float32(math.Sin(float64(x)*1.1)*math.Sin(float64(y)*0.9))
				pos = append(pos, math3d.Vec3{X: x, Y: y, Z: z})
				nrm = append(nrm, math3d.Vec3{X: -dzdx, Y: -dzdy, Z: 1}.Norm())
				uv = append(uv, math3d.Vec2{X: x*0.5 + 0.08*y, Y: 1 - (y*0.5 - 0.05*x)})
			}
		}
		faces := [][]uint32{
			{0, 1, 4, 3},
			{1, 2, 5, 4},
			{3, 4, 7, 6},
			{4, 5, 8, 7},
		}
		got, err := mesh3d.GenerateMikkTSpaceCorners(faces, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		want := []math3d.Vec4{
			{X: 0.928983867, Y: 0.0952317491, Z: 0.357658744, W: 1},
			{X: 0.980220079, Y: 0.0993275717, Z: 0.171180248, W: 1},
			{X: 0.990449965, Y: 0.109810017, Z: 0.0833702087, W: 1},
			{X: 0.967931926, Y: 0.0972022712, Z: 0.231645331, W: 1},
			{X: 0.980220079, Y: 0.0993275717, Z: 0.171180248, W: 1},
			{X: 0.970272183, Y: 0.101210192, Z: -0.219837427, W: 1},
			{X: 0.985202551, Y: 0.0755745322, Z: -0.153832659, W: 1},
			{X: 0.990449965, Y: 0.109810017, Z: 0.0833702087, W: 1},
			{X: 0.967931926, Y: 0.0972022712, Z: 0.231645331, W: 1},
			{X: 0.990449965, Y: 0.109810017, Z: 0.0833702087, W: 1},
			{X: 0.992925704, Y: 0.0984880701, Z: -0.0663221478, W: 1},
			{X: 0.991172671, Y: 0.100298382, Z: -0.0867006704, W: 1},
			{X: 0.990449965, Y: 0.109810017, Z: 0.0833702087, W: 1},
			{X: 0.985202551, Y: 0.0755745322, Z: -0.153832659, W: 1},
			{X: 0.993663967, Y: 0.109817915, Z: 0.0239150804, W: 1},
			{X: 0.992925704, Y: 0.0984880701, Z: -0.0663221478, W: 1},
		}
		assertMikkCornersClose(t, got, want, 1e-6)
	})

	t.Run("uv_diagonal_tie_breaks_by_3d_position", func(t *testing.T) {
		// Equal UV diagonals (unit square), but 3D diagonal 1-3 is shorter than 0-2.
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 2, Y: 2, Z: 0},
			{X: 0, Y: 1, Z: 0},
		}
		nrm := []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		uv := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
		got, err := mesh3d.GenerateMikkTSpaceCorners([][]uint32{{0, 1, 2, 3}}, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		// Splitting along 1-3 yields (0,1,3) + (1,2,3); verify every corner is orthonormal with W = +1.
		for i, tg := range got {
			assertOrthonormalTangent(t, "tie-break corner", tg, nrm[i])
			if tg.W != 1 {
				t.Errorf("corner %d: W = %v, want 1", i, tg.W)
			}
		}
	})
}

func TestGenerateMikkTSpaceCornersMirroredUVSeam(t *testing.T) {
	// Two quads sharing the exact seam vertices 1 and 4: left quad maps U along +X, right quad mirrors U along -X.
	pos := []math3d.Vec3{
		{X: -1, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 0.2}, {X: 1, Y: 0, Z: 0},
		{X: -1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0.2}, {X: 1, Y: 1, Z: 0},
	}
	nrm := []math3d.Vec3{
		math3d.Vec3{X: -0.2, Y: 0, Z: 1}.Norm(), math3d.Vec3{X: 0, Y: 0, Z: 1}.Norm(), math3d.Vec3{X: 0.2, Y: 0, Z: 1}.Norm(),
		math3d.Vec3{X: -0.2, Y: 0, Z: 1}.Norm(), math3d.Vec3{X: 0, Y: 0, Z: 1}.Norm(), math3d.Vec3{X: 0.2, Y: 0, Z: 1}.Norm(),
	}
	uv := []math3d.Vec2{
		{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 1},
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 0},
	}
	faces := [][]uint32{
		{0, 1, 4, 3},
		{1, 2, 5, 4},
	}
	got, err := mesh3d.GenerateMikkTSpaceCorners(faces, pos, nrm, uv)
	if err != nil {
		t.Fatal(err)
	}
	want := []math3d.Vec4{
		{X: 0.980580628, Y: 0, Z: 0.196116149, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0.980580628, Y: 0, Z: 0.19611612, W: 1},
		{X: -1, Y: 0, Z: 0, W: -1},
		{X: -0.980580628, Y: 0, Z: 0.19611612, W: -1},
		{X: -0.980580628, Y: 0, Z: 0.196116149, W: -1},
		{X: -1, Y: 0, Z: 0, W: -1},
	}
	assertMikkCornersClose(t, got, want, 1e-6)

	// Confirm the shared seam vertices (face 0 corners 1,2 vs face 1 corners 0,3) get opposite handedness without collapsing.
	if got[1].W != 1 || got[4].W != -1 || got[2].W != 1 || got[7].W != -1 {
		t.Fatalf("seam corners did not split handedness: face0=(%v,%v), face1=(%v,%v)", got[1], got[2], got[4], got[7])
	}
}

func TestGenerateMikkTSpaceCornersDegenerate(t *testing.T) {
	t.Run("degenerate_uv_quad_adjacent_to_healthy_quad", func(t *testing.T) {
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0},
			{X: 0, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 2, Y: 1, Z: 0},
		}
		nrm := []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		uv := []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 1},
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 0},
		}
		faces := [][]uint32{{0, 1, 4, 3}, {1, 2, 5, 4}}
		got, err := mesh3d.GenerateMikkTSpaceCorners(faces, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		// Healthy quad (corners 0..3) and shared corners of degenerate-UV quad (corners 4 and 7) match mikktspace.c; outer unassigned corners (5, 6) get orthonormal fallback with W = +1.
		want := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
		for _, c := range []int{0, 1, 2, 3, 4, 7} {
			assertMikkCornersClose(t, got[c:c+1], []math3d.Vec4{want}, 1e-6)
		}
		for _, c := range []int{5, 6} {
			assertOrthonormalTangent(t, "unassigned degenerate-UV corner", got[c], nrm[faces[1][c-4]])
			if got[c].W != 1 {
				t.Errorf("corner %d: W = %v, want 1", c, got[c].W)
			}
		}
	})

	t.Run("quad_with_one_degenerate_triangle", func(t *testing.T) {
		// Vertex 3 coincides in position with vertex 0, with a distinct UV so it would not weld on naive triangles.
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 0},
		}
		nrm := []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		uv := []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 0}, {X: 0.1, Y: 0.9},
		}
		got, err := mesh3d.GenerateMikkTSpaceCorners([][]uint32{{0, 1, 2, 3}}, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		// Reference output from mikktspace.c (DegenPrologue/DegenEpilogue QUAD_ONE_DEGEN_TRI path).
		want := []math3d.Vec4{
			{X: 0.993883729, Y: 0.110431544, Z: 0, W: 1},
			{X: 0.993883729, Y: 0.110431544, Z: 0, W: 1},
			{X: 0.993883729, Y: 0.110431544, Z: 0, W: 1},
			{X: 0.993883729, Y: 0.110431544, Z: 0, W: 1},
		}
		assertMikkCornersClose(t, got, want, 1e-6)
	})

	t.Run("folded_uv_quad_uniform_orientation", func(t *testing.T) {
		// Quad whose two triangles have opposite UV winding; InitTriInfo forces both to the larger-area triangle's orientation.
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0},
		}
		nrm := []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		uv := []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0.8, Y: 0.8},
		}
		got, err := mesh3d.GenerateMikkTSpaceCorners([][]uint32{{0, 1, 2, 3}}, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		want := []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 0.943628371, Y: -0.331006974, Z: 0, W: 1},
			{X: 0.780868769, Y: -0.624695003, Z: 0, W: 1},
			{X: 0.943628371, Y: -0.331006974, Z: 0, W: 1},
		}
		assertMikkCornersClose(t, got, want, 1e-6)
	})

	t.Run("degenerate_triangle_copies_healthy_neighbor", func(t *testing.T) {
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0},
		}
		nrm := []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		uv := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
		// Face 0 is a degenerate triangle (0, 0, 1); face 1 is a healthy quad.
		got, err := mesh3d.GenerateMikkTSpaceCorners([][]uint32{{0, 0, 1}, {0, 1, 2, 3}}, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 7 {
			t.Fatalf("got %d corners, want 7", len(got))
		}
		want := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
		for c := range got {
			assertMikkCornersClose(t, got[c:c+1], []math3d.Vec4{want}, 1e-6)
		}
	})

	t.Run("isolated_degenerate_uv_fallback", func(t *testing.T) {
		pos := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 1}, {X: 0, Y: 0, Z: 1},
		}
		// Normal along +X so (1,0,0) would be parallel to normal; fallback must be orthogonal.
		nrm := []math3d.Vec3{
			{X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0},
		}
		uv := make([]math3d.Vec2, 4)
		got, err := mesh3d.GenerateMikkTSpaceCorners([][]uint32{{0, 1, 2, 3}}, pos, nrm, uv)
		if err != nil {
			t.Fatal(err)
		}
		for i, tg := range got {
			assertOrthonormalTangent(t, "isolated degenerate UV", tg, nrm[i])
			if tg.W != 1 {
				t.Errorf("corner %d: W = %v, want 1", i, tg.W)
			}
		}
	})
}

func TestGenerateMikkTSpaceCornersAngularThreshold(t *testing.T) {
	pos := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 2, Y: 1, Z: 0},
	}
	nrm := []math3d.Vec3{
		{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
	}
	// Quad 0 maps U along +X; Quad 1 rotates U by ~56.3 degrees while keeping identical UVs on shared seam vertices 1 and 4.
	uv := []math3d.Vec2{
		{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1.5, Y: -0.5},
		{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1.5, Y: -1.5},
	}
	faces := [][]uint32{
		{0, 1, 4, 3},
		{1, 2, 5, 4},
	}

	got180, err := mesh3d.GenerateMikkTSpaceCornersWithThreshold(faces, pos, nrm, uv, 180)
	if err != nil {
		t.Fatal(err)
	}
	want180 := []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0.881674588, Y: -0.471857935, Z: 0, W: 1},
		{X: 0.881674588, Y: -0.471857935, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0.881674588, Y: -0.471857935, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
		{X: 0.881674588, Y: -0.471857935, Z: 0, W: 1},
	}
	assertMikkCornersClose(t, got180, want180, 1e-6)

	got45, err := mesh3d.GenerateMikkTSpaceCornersWithThreshold(faces, pos, nrm, uv, 45)
	if err != nil {
		t.Fatal(err)
	}
	want45 := []math3d.Vec4{
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 1, Y: 0, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
		{X: 0.554700136, Y: -0.832050264, Z: 0, W: 1},
	}
	assertMikkCornersClose(t, got45, want45, 1e-6)
}

func TestGenerateMikkTSpaceTangentsPerVertexConsistency(t *testing.T) {
	m, err := mesh3d.SphereMesh(1, 12, 8, mesh3d.SphereOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}

	faces := make([][]uint32, 0, len(m.Indices)/3)
	for i := 0; i < len(m.Indices); i += 3 {
		faces = append(faces, []uint32{m.Indices[i], m.Indices[i+1], m.Indices[i+2]})
	}
	corners, err := mesh3d.GenerateMikkTSpaceCorners(faces, m.Positions, m.Normals, m.UVs)
	if err != nil {
		t.Fatal(err)
	}
	seen := make([]bool, len(m.Positions))
	for c, v := range m.Indices {
		if seen[v] {
			continue
		}
		seen[v] = true
		if m.Tangents[v] != corners[c] {
			t.Fatalf("vertex %d (first corner %d): per-vertex tangent %v != corner tangent %v", v, c, m.Tangents[v], corners[c])
		}
	}
}

func TestGenerateMikkTSpaceCornersValidation(t *testing.T) {
	pos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	nrm := []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}}
	uv := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 0}}
	tri := [][]uint32{{0, 1, 2}}

	cases := []struct {
		name      string
		faces     [][]uint32
		pos, nrm  []math3d.Vec3
		uv        []math3d.Vec2
		threshold float32
	}{
		{"empty_faces", nil, pos, nrm, uv, 180},
		{"empty_positions", tri, nil, nil, nil, 180},
		{"mismatched_normals", tri, pos, nrm[:2], uv, 180},
		{"mismatched_uvs", tri, pos, nrm, uv[:2], 180},
		{"face_0_corners", [][]uint32{{}}, pos, nrm, uv, 180},
		{"face_2_corners", [][]uint32{{0, 1}}, pos, nrm, uv, 180},
		{"face_5_corners", [][]uint32{{0, 1, 2, 0, 1}}, pos, nrm, uv, 180},
		{"index_out_of_range", [][]uint32{{0, 1, 3}}, pos, nrm, uv, 180},
		{"nan_position", tri, []math3d.Vec3{{X: float32(math.NaN())}, pos[1], pos[2]}, nrm, uv, 180},
		{"inf_normal", tri, pos, []math3d.Vec3{{X: float32(math.Inf(1))}, nrm[1], nrm[2]}, uv, 180},
		{"nan_uv", tri, pos, nrm, []math3d.Vec2{{X: float32(math.NaN())}, uv[1], uv[2]}, 180},
		{"negative_threshold", tri, pos, nrm, uv, -1},
		{"threshold_above_180", tri, pos, nrm, uv, 181},
		{"nan_threshold", tri, pos, nrm, uv, float32(math.NaN())},
		{"inf_threshold", tri, pos, nrm, uv, float32(math.Inf(1))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mesh3d.GenerateMikkTSpaceCornersWithThreshold(tc.faces, tc.pos, tc.nrm, tc.uv, tc.threshold)
			if !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Fatalf("got err %v, want ErrInvalidMesh", err)
			}
		})
	}
}

func TestGenerateMikkTSpaceReportsFallbacks(t *testing.T) {
	up := math3d.Vec3{Z: 1}
	quad := func(x float32) []math3d.Vec3 {
		return []math3d.Vec3{{X: x}, {X: x + 1}, {X: x + 1, Y: 1}, {X: x, Y: 1}}
	}
	mapped := []math3d.Vec2{{Y: 1}, {X: 1, Y: 1}, {X: 1}, {}}
	collapsed := []math3d.Vec2{{X: .5, Y: .5}, {X: .5, Y: .5}, {X: .5, Y: .5}, {X: .5, Y: .5}}
	normals := func(n int) []math3d.Vec3 { return slices.Repeat([]math3d.Vec3{up}, n) }

	// A mapped quad, one whose UVs coincide, and a vertex no triangle uses.
	m := &mesh3d.Mesh{
		Positions: append(append(quad(0), quad(3)...), math3d.Vec3{X: 9}),
		Normals:   normals(9),
		UVs:       append(append(slices.Clone(mapped), collapsed...), math3d.Vec2{}),
		Indices:   []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
	}
	plain := *m
	if err := plain.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	fallback, err := m.GenerateMikkTSpaceTangentsReport()
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint32{4, 5, 6, 7, 8}; !slices.Equal(fallback, want) {
		t.Errorf("fallback vertices = %v, want %v", fallback, want)
	}
	if !slices.Equal(m.Tangents, plain.Tangents) {
		t.Errorf("tangents = %v, want those of GenerateMikkTSpaceTangents, %v", m.Tangents, plain.Tangents)
	}

	faces := [][]uint32{{0, 1, 2, 3}, {4, 5, 6, 7}}
	corners, fallback, err := mesh3d.GenerateMikkTSpaceCornersReport(faces, m.Positions, m.Normals, m.UVs)
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint32{4, 5, 6, 7}; !slices.Equal(fallback, want) {
		t.Errorf("fallback corners = %v, want %v", fallback, want)
	}
	plainCorners, err := mesh3d.GenerateMikkTSpaceCorners(faces, m.Positions, m.Normals, m.UVs)
	if err != nil || !slices.Equal(corners, plainCorners) {
		t.Errorf("corners = %v, want those of GenerateMikkTSpaceCorners, %v (%v)", corners, plainCorners, err)
	}

	whole := &mesh3d.Mesh{Positions: quad(0), Normals: normals(4), UVs: mapped, Indices: []uint32{0, 1, 2, 0, 2, 3}}
	if fallback, err := whole.GenerateMikkTSpaceTangentsReport(); err != nil || len(fallback) != 0 {
		t.Errorf("a well-mapped quad has fallback vertices %v (%v), want none", fallback, err)
	}
	if _, fallback, err := mesh3d.GenerateMikkTSpaceCornersReport(faces[:1], whole.Positions, whole.Normals, whole.UVs); err != nil || len(fallback) != 0 {
		t.Errorf("a well-mapped quad has fallback corners %v (%v), want none", fallback, err)
	}
}
