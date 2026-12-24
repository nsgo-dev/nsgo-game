package render3d_test

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

func assertValidSkinnedInvariants(t *testing.T, m render3d.SkinnedMesh) {
	t.Helper()
	if err := m.Validate(); err != nil {
		t.Fatalf("SkinnedMesh.Validate failed: %v", err)
	}
	limit := render3d.MaxBoneTextureJoints
	if m.JointCount > 0 {
		limit = m.JointCount
	}
	for i := range m.Positions {
		j := m.Joints[i]
		w := m.Weights[i]
		ws := [4]float32{w.X, w.Y, w.Z, w.W}
		var sum float64
		for k := range 4 {
			if math.IsNaN(float64(ws[k])) || math.IsInf(float64(ws[k]), 0) || !(ws[k] >= 0) {
				t.Fatalf("vertex %d weight[%d] = %v invalid", i, k, ws[k])
			}
			if int(j[k]) >= limit {
				t.Fatalf("vertex %d joint[%d] = %d >= limit %d", i, k, j[k], limit)
			}
			if ws[k] == 0 && j[k] != 0 {
				t.Fatalf("vertex %d zero-weight slot %d has non-zero joint %d", i, k, j[k])
			}
			sum += float64(ws[k])
		}
		if !(math.Abs(sum-1.0) <= 1e-5) {
			t.Fatalf("vertex %d weights %v sum to %v, want 1", i, w, sum)
		}
		for k := range 3 {
			if !(ws[k] >= ws[k+1]) {
				t.Fatalf("vertex %d weights %v not sorted descending", i, w)
			}
			if !(ws[k] <= 0) && ws[k] == ws[k+1] && j[k] >= j[k+1] {
				t.Fatalf("vertex %d equal weights at slots %d,%d (%v) have non-ascending joints %v", i, k, k+1, ws[k], j)
			}
		}
	}
}

func skinnedSplitBox() render3d.SkinnedMesh {
	box := splitBox()
	joints := make([][4]uint16, len(box.Positions))
	weights := make([]math3d.Vec4, len(box.Positions))
	for i, p := range box.Positions {
		// Blend across 3 joints as a smooth function of (Y, X).
		tY := p.Y + 0.5 // [0, 1]
		tX := p.X + 0.5 // [0, 1]
		w0 := 0.5 * (1 - tY)
		w1 := 0.5 * tY
		w2 := 0.25 + 0.25*tX
		joints[i] = [4]uint16{0, 1, 2, 0}
		weights[i] = render3d.NormalizeSkinWeights(math3d.Vec4{X: w0, Y: w1, Z: w2})
	}
	return render3d.SkinnedMesh{
		Positions:  box.Positions,
		Normals:    box.Normals,
		UVs:        box.UVs,
		Joints:     joints,
		Weights:    weights,
		Indices:    box.Indices,
		JointCount: 3,
	}
}

func TestSubdivideSkinnedMatchesMeshSubdivide(t *testing.T) {
	in := skinnedSplitBox()
	inPos := slices.Clone(in.Positions)
	inJoints := slices.Clone(in.Joints)
	inWeights := slices.Clone(in.Weights)
	base := render3d.Mesh{
		Positions: in.Positions,
		Normals:   in.Normals,
		UVs:       in.UVs,
		Indices:   in.Indices,
	}

	for levels := 1; levels <= render3d.MaxSubdivideLevels; levels++ {
		wantMesh, err := base.Subdivide(levels)
		if err != nil {
			t.Fatalf("levels %d Mesh.Subdivide: %v", levels, err)
		}
		got, err := render3d.SubdivideSkinned(in, levels)
		if err != nil {
			t.Fatalf("levels %d SubdivideSkinned: %v", levels, err)
		}
		assertValidSkinnedInvariants(t, got)
		if got.JointCount != in.JointCount {
			t.Fatalf("levels %d: JointCount = %d, want %d", levels, got.JointCount, in.JointCount)
		}
		if !reflect.DeepEqual(got.Positions, wantMesh.Positions) ||
			!reflect.DeepEqual(got.Normals, wantMesh.Normals) ||
			!reflect.DeepEqual(got.UVs, wantMesh.UVs) ||
			!reflect.DeepEqual(got.Indices, wantMesh.Indices) {
			t.Fatalf("levels %d: geometry differs from Mesh.Subdivide", levels)
		}
	}
	if !reflect.DeepEqual(in.Positions, inPos) || !reflect.DeepEqual(in.Joints, inJoints) || !reflect.DeepEqual(in.Weights, inWeights) {
		t.Fatal("SubdivideSkinned mutated input slices")
	}
}

func TestSubdivideSkinnedSplitSeamsIdenticalWeightsAndWatertight(t *testing.T) {
	in := skinnedSplitBox()
	// Permute joint order and perturb weights slightly on half the faces to verify welding unifies seams.
	for i := len(in.Positions) / 2; i < len(in.Positions); i++ {
		j := in.Joints[i]
		w := in.Weights[i]
		in.Joints[i] = [4]uint16{j[2], j[0], j[1], j[3]}
		in.Weights[i] = math3d.Vec4{X: w.Z + 0.02, Y: w.X, Z: w.Y, W: w.W}
	}

	for _, levels := range []int{1, 2} {
		out, err := render3d.SubdivideSkinned(in, levels)
		if err != nil {
			t.Fatalf("levels %d: %v", levels, err)
		}
		assertValidSkinnedInvariants(t, out)

		type seamEntry struct {
			joints  [4]uint16
			weights math3d.Vec4
			uvs     []math3d.Vec2
		}
		byPos := make(map[math3d.Vec3]*seamEntry)
		splitCount := 0
		for i, p := range out.Positions {
			e, ok := byPos[p]
			if !ok {
				byPos[p] = &seamEntry{
					joints:  out.Joints[i],
					weights: out.Weights[i],
					uvs:     []math3d.Vec2{out.UVs[i]},
				}
				continue
			}
			splitCount++
			if e.joints != out.Joints[i] || e.weights != out.Weights[i] {
				t.Fatalf("levels %d: split seam vertex at %v has mismatched skin (%v, %v) vs (%v, %v)",
					levels, p, e.joints, e.weights, out.Joints[i], out.Weights[i])
			}
			e.uvs = append(e.uvs, out.UVs[i])
		}
		if splitCount == 0 {
			t.Fatalf("levels %d: expected split UV seam vertices, got none", levels)
		}

		// Deform with distinct non-trivial bone transforms and check the deformed mesh stays watertight.
		mats := []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: 1, Y: -0.5, Z: 0.25}).Mul(math3d.RotateY(0.4)),
			math3d.Translate(math3d.Vec3{X: -0.3, Y: 1.2, Z: -0.4}).Mul(math3d.RotateZ(-0.7)),
			math3d.Translate(math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.9}).Mul(math3d.RotateX(0.5)),
		}
		deformed := render3d.Mesh{
			Positions: make([]math3d.Vec3, len(out.Positions)),
			Normals:   make([]math3d.Vec3, len(out.Positions)),
			Indices:   out.Indices,
		}
		for i := range out.Positions {
			deformed.Positions[i], deformed.Normals[i] = render3d.SkinVertex(
				out.Positions[i], out.Normals[i], out.Joints[i], out.Weights[i], mats,
			)
		}
		for e, n := range edgeUse(deformed) {
			if n != 2 {
				t.Fatalf("levels %d: deformed edge %v used by %d triangles, want 2 (seam cracked under skinning)", levels, e, n)
			}
		}
	}
}

func TestSubdivideSkinnedInteriorAndBoundaryWeights(t *testing.T) {
	// Unit square in XZ split along diagonal 0-2:
	//   3 --- 2
	//   | \   |
	//   |   \ |
	//   0 --- 1
	// Each corner has weight 1 on its own joint (0..3).
	quad := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{
			{X: 0, Z: 0},
			{X: 1, Z: 0},
			{X: 1, Z: 1},
			{X: 0, Z: 1},
		},
		Joints: [][4]uint16{
			{0, 0, 0, 0},
			{1, 0, 0, 0},
			{2, 0, 0, 0},
			{3, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{X: 1},
			{X: 1},
			{X: 1},
			{X: 1},
		},
		Indices:    []uint32{0, 2, 1, 0, 3, 2},
		JointCount: 4,
	}
	out, err := render3d.SubdivideSkinned(quad, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, out)

	findAt := func(target math3d.Vec3) ([4]uint16, math3d.Vec4) {
		t.Helper()
		for i, p := range out.Positions {
			if near(p, target, 1e-5) {
				return out.Joints[i], out.Weights[i]
			}
		}
		t.Fatalf("no output vertex near %v in %v", target, out.Positions)
		return [4]uint16{}, math3d.Vec4{}
	}

	// Interior diagonal edge 0-2 (opposites 1 and 3): 3/8 on joints 0 & 2, 1/8 on joints 1 & 3.
	jDiag, wDiag := findAt(math3d.Vec3{X: 0.5, Z: 0.5})
	if jDiag != [4]uint16{0, 2, 1, 3} {
		t.Fatalf("interior edge joints = %v, want [0 2 1 3]", jDiag)
	}
	if !(math.Abs(float64(wDiag.X)-0.375) <= 1e-6) || !(math.Abs(float64(wDiag.Y)-0.375) <= 1e-6) ||
		!(math.Abs(float64(wDiag.Z)-0.125) <= 1e-6) || !(math.Abs(float64(wDiag.W)-0.125) <= 1e-6) {
		t.Fatalf("interior edge weights = %v, want (0.375, 0.375, 0.125, 0.125)", wDiag)
	}

	// Boundary edge 0-1: 1/2 on joints 0 & 1.
	jBound, wBound := findAt(math3d.Vec3{X: 0.5, Z: 0})
	if jBound != [4]uint16{0, 1, 0, 0} {
		t.Fatalf("boundary edge 0-1 joints = %v, want [0 1 0 0]", jBound)
	}
	if !(math.Abs(float64(wBound.X)-0.5) <= 1e-6) || !(math.Abs(float64(wBound.Y)-0.5) <= 1e-6) || wBound.Z != 0 || wBound.W != 0 {
		t.Fatalf("boundary edge 0-1 weights = %v, want (0.5, 0.5, 0, 0)", wBound)
	}

	// Corner 0 stays fixed at weight 1 on joint 0.
	jCorner, wCorner := findAt(math3d.Vec3{X: 0, Z: 0})
	if jCorner != [4]uint16{0, 0, 0, 0} || wCorner != (math3d.Vec4{X: 1}) {
		t.Fatalf("corner 0 = (%v, %v), want ([0 0 0 0], (1,0,0,0))", jCorner, wCorner)
	}

	// Closed tetrahedron checks Loop beta rule on valence-3 interior even vertices (7/16 self, 3/16 each neighbor).
	tetBase := tetrahedron()
	tet := render3d.SkinnedMesh{
		Positions:  tetBase.Positions,
		Indices:    tetBase.Indices,
		Joints:     [][4]uint16{{0}, {1}, {2}, {3}},
		Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
		JointCount: 4,
	}
	tetOut, err := render3d.SubdivideSkinned(tet, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, tetOut)
	// Vertex 0 moves to (0.25, 0.25, 0.25) with weights 7/16 on joint 0 and 3/16 on joints 1, 2, 3.
	foundEven0 := false
	for i, p := range tetOut.Positions {
		if near(p, math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}, 1e-5) {
			foundEven0 = true
			if tetOut.Joints[i] != [4]uint16{0, 1, 2, 3} {
				t.Fatalf("tet even vertex 0 joints = %v, want [0 1 2 3]", tetOut.Joints[i])
			}
			w := tetOut.Weights[i]
			if !(math.Abs(float64(w.X)-7.0/16) <= 1e-6) || !(math.Abs(float64(w.Y)-3.0/16) <= 1e-6) ||
				!(math.Abs(float64(w.Z)-3.0/16) <= 1e-6) || !(math.Abs(float64(w.W)-3.0/16) <= 1e-6) {
				t.Fatalf("tet even vertex 0 weights = %v, want (7/16, 3/16, 3/16, 3/16)", w)
			}
		}
	}
	if !foundEven0 {
		t.Fatal("tet even vertex 0 not found")
	}

	// Smooth boundary even vertex: 2-quad strip with straight border 0-1-2 at Z=0 -> vertex 1 gets 3/4 self + 1/8 each neighbor.
	strip := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{
			{X: 0, Z: 0}, {X: 1, Z: 0}, {X: 2, Z: 0},
			{X: 0, Z: 1}, {X: 1, Z: 1}, {X: 2, Z: 1},
		},
		Indices:    []uint32{0, 4, 1, 0, 3, 4, 1, 5, 2, 1, 4, 5},
		Joints:     [][4]uint16{{0}, {1}, {2}, {3}, {4}, {5}},
		Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}},
		JointCount: 6,
	}
	stripOut, err := render3d.SubdivideSkinned(strip, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, stripOut)
	foundBorderMid := false
	for i, p := range stripOut.Positions {
		if near(p, math3d.Vec3{X: 1, Z: 0}, 1e-5) {
			foundBorderMid = true
			if stripOut.Joints[i] != [4]uint16{1, 0, 2, 0} {
				t.Fatalf("smooth border vertex joints = %v, want [1 0 2 0]", stripOut.Joints[i])
			}
			w := stripOut.Weights[i]
			if !(math.Abs(float64(w.X)-0.75) <= 1e-6) || !(math.Abs(float64(w.Y)-0.125) <= 1e-6) ||
				!(math.Abs(float64(w.Z)-0.125) <= 1e-6) || w.W != 0 {
				t.Fatalf("smooth border vertex weights = %v, want (0.75, 0.125, 0.125, 0)", w)
			}
		}
	}
	if !foundBorderMid {
		t.Fatal("smooth border vertex not found")
	}
}

func TestSubdivideSkinnedTopFourMergeAndTieBreaking(t *testing.T) {
	// Single boundary triangle where edge 0-1 blends 6 distinct joints plus a duplicate joint on vertex 0.
	// Vertex 0: joint 5 (0.2 + 0.2 = 0.4), joint 2 (0.3), joint 9 (0.3) -> unnormalized sum 1.0
	// Vertex 1: joint 7 (0.4), joint 1 (0.3), joint 4 (0.2), joint 6 (0.1) -> sum 1.0
	// Midpoint of boundary edge 0-1 (0.5 each):
	//   joint 5: 0.20, joint 7: 0.20 (tie -> 5 < 7)
	//   joint 1: 0.15, joint 2: 0.15, joint 9: 0.15 (3-way tie -> 1 < 2 < 9, so 1 & 2 kept, 9 dropped!)
	//   joint 4: 0.10 (dropped), joint 6: 0.05 (dropped)
	// Surviving top-4 raw weights: 5: 0.20, 7: 0.20, 1: 0.15, 2: 0.15 -> sum = 0.70
	// Normalized: 5: 2/7, 7: 2/7, 1: 3/14, 2: 3/14.
	tri := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{{X: 0}, {X: 2}, {Y: 2}},
		Joints: [][4]uint16{
			{5, 5, 2, 9},
			{7, 1, 4, 6},
			{3, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{X: 2, Y: 2, Z: 3, W: 3}, // unnormalized (sum 10)
			{X: 0.4, Y: 0.3, Z: 0.2, W: 0.1},
			{X: 1},
		},
		Indices:    []uint32{0, 1, 2},
		JointCount: 10,
	}
	out, err := render3d.SubdivideSkinned(tri, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, out)

	foundMid := false
	for i, p := range out.Positions {
		if near(p, math3d.Vec3{X: 1}, 1e-5) {
			foundMid = true
			wantJ := [4]uint16{5, 7, 1, 2}
			if out.Joints[i] != wantJ {
				t.Fatalf("midpoint joints = %v, want %v", out.Joints[i], wantJ)
			}
			w := out.Weights[i]
			wantW := [4]float64{0.20 / 0.70, 0.20 / 0.70, 0.15 / 0.70, 0.15 / 0.70}
			gotW := [4]float64{float64(w.X), float64(w.Y), float64(w.Z), float64(w.W)}
			for k := range 4 {
				if !(math.Abs(gotW[k]-wantW[k]) <= 1e-6) {
					t.Fatalf("midpoint weight[%d] = %v, want %v (all=%v)", k, gotW[k], wantW[k], w)
				}
			}
		}
	}
	if !foundMid {
		t.Fatal("edge midpoint not found")
	}
}

func TestSubdivideSkinnedNonIndexedAndZeroWeightFallback(t *testing.T) {
	// Non-indexed triangle with JointCount == 0 (defaults to MaxBoneTextureJoints) and an all-zero weight vertex.
	m := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}},
		Joints: [][4]uint16{
			{12, 3, 0, 0},
			{4, 0, 0, 0},
			{4, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{}, // zero weights fall back to (1, 0, 0, 0) on joint 12
			{X: 1},
			{X: 1},
		},
	}
	out, err := render3d.SubdivideSkinned(m, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, out)
	if out.JointCount != 0 {
		t.Fatalf("JointCount = %d, want 0", out.JointCount)
	}
	if len(out.Indices)/3 != 4 {
		t.Fatalf("triangles = %d, want 4", len(out.Indices)/3)
	}
	// Corner 0 should carry joint 12 with weight 1.
	found := false
	for i, p := range out.Positions {
		if near(p, math3d.Vec3{}, 1e-5) {
			found = true
			if out.Joints[i] != [4]uint16{12, 0, 0, 0} || out.Weights[i] != (math3d.Vec4{X: 1}) {
				t.Fatalf("zero-weight fallback corner = (%v, %v), want ([12 0 0 0], (1,0,0,0))", out.Joints[i], out.Weights[i])
			}
		}
	}
	if !found {
		t.Fatal("corner 0 not found")
	}
}

// TestSubdivideSkinnedCarriesJointsPastMaxSkinJoints subdivides a skin whose joints lie past the 128 of a GPUSkinPalette, which SkinnedMesh.Validate accepts up to MaxBoneTextureJoints.
func TestSubdivideSkinnedCarriesJointsPastMaxSkinJoints(t *testing.T) {
	last := uint16(render3d.MaxBoneTextureJoints - 1)
	for _, jointCount := range []int{0, render3d.MaxBoneTextureJoints} {
		m := render3d.SkinnedMesh{
			Positions:  []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}},
			Joints:     [][4]uint16{{200, 0, 0, 0}, {last, 200, 0, 0}, {last, 0, 0, 0}},
			Weights:    []math3d.Vec4{{X: 1}, {X: 0.5, Y: 0.5}, {X: 1}},
			JointCount: jointCount,
		}
		out, err := render3d.SubdivideSkinned(m, 2)
		if err != nil {
			t.Fatalf("JointCount %d: %v", jointCount, err)
		}
		assertValidSkinnedInvariants(t, out)
		if !slices.ContainsFunc(out.Joints, func(j [4]uint16) bool { return slices.Contains(j[:], last) }) {
			t.Fatalf("JointCount %d: no subdivided vertex keeps joint %d", jointCount, last)
		}
		for i, p := range out.Positions {
			if near(p, math3d.Vec3{}, 1e-5) && (out.Joints[i] != [4]uint16{200, 0, 0, 0} || out.Weights[i] != (math3d.Vec4{X: 1})) {
				t.Fatalf("JointCount %d: corner 0 = (%v, %v), want ([200 0 0 0], (1,0,0,0))", jointCount, out.Joints[i], out.Weights[i])
			}
			if near(p, math3d.Vec3{Y: 1}, 1e-5) && (out.Joints[i] != [4]uint16{last, 0, 0, 0} || out.Weights[i] != (math3d.Vec4{X: 1})) {
				t.Fatalf("JointCount %d: corner 2 = (%v, %v), want ([%d 0 0 0], (1,0,0,0))", jointCount, out.Joints[i], out.Weights[i], last)
			}
		}
	}
}

func TestSubdivideSkinnedIsDeterministic(t *testing.T) {
	in := skinnedSplitBox()
	first, err := render3d.SubdivideSkinned(in, 3)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		again, err := render3d.SubdivideSkinned(skinnedSplitBox(), 3)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, again) {
			t.Fatal("repeated SubdivideSkinned calls produced different outputs")
		}
	}
}

func TestSubdivideSkinnedRejectsInvalidInputs(t *testing.T) {
	valid := skinnedSplitBox()
	for _, levels := range []int{-1, 0, render3d.MaxSubdivideLevels + 1} {
		if _, err := render3d.SubdivideSkinned(valid, levels); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("levels %d: err = %v, want ErrInvalidMesh", levels, err)
		}
	}

	nanPos := skinnedSplitBox()
	nanPos.Positions[0].X = float32(math.NaN())
	if _, err := render3d.SubdivideSkinned(nanPos, 1); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("NaN position: err = %v, want ErrInvalidMesh", err)
	}

	badJoints := skinnedSplitBox()
	badJoints.Joints[0][0] = uint16(badJoints.JointCount)
	if _, err := render3d.SubdivideSkinned(badJoints, 1); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Errorf("out-of-range joint: err = %v, want ErrInvalidSkin", err)
	}

	negWeight := skinnedSplitBox()
	negWeight.Weights[0].X = -0.1
	if _, err := render3d.SubdivideSkinned(negWeight, 1); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Errorf("negative weight: err = %v, want ErrInvalidSkin", err)
	}

	shortWeights := skinnedSplitBox()
	shortWeights.Weights = shortWeights.Weights[:1]
	if _, err := render3d.SubdivideSkinned(shortWeights, 1); !errors.Is(err, render3d.ErrInvalidSkin) {
		t.Errorf("short weights: err = %v, want ErrInvalidSkin", err)
	}

	tris := render3d.MaxSubdivideTriangles>>6 + 1
	huge := render3d.SkinnedMesh{
		Positions:  make([]math3d.Vec3, tris*3),
		Joints:     make([][4]uint16, tris*3),
		Weights:    make([]math3d.Vec4, tris*3),
		JointCount: 1,
	}
	for i := range huge.Positions {
		huge.Positions[i] = math3d.Vec3{X: float32(i)}
		huge.Weights[i] = math3d.Vec4{X: 1}
	}
	if _, err := render3d.SubdivideSkinned(huge, 3); !errors.Is(err, render3d.ErrSubdivideTooLarge) {
		t.Fatalf("huge mesh: err = %v, want ErrSubdivideTooLarge", err)
	}
}

func TestSubdivideSkinnedNonManifoldDegenerateAndExtremeWeights(t *testing.T) {
	// Three triangles share edge 0-1 (non-manifold), plus a degenerate collapsed triangle and extreme 3e38 weights.
	const big = float32(3e38)
	m := render3d.SkinnedMesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}, {Y: -1, Z: -1}},
		Indices:   []uint32{0, 1, 2, 1, 0, 3, 0, 1, 4, 0, 0, 1},
		Joints: [][4]uint16{
			{0, 1, 2, 3},
			{1, 2, 3, 4},
			{2, 0, 0, 0},
			{3, 0, 0, 0},
			{4, 0, 0, 0},
		},
		Weights: []math3d.Vec4{
			{X: big, Y: big, Z: big, W: big},
			{X: 1, Y: 1e-38, Z: 0, W: 0},
			{X: 1},
			{X: 1},
			{X: 1},
		},
		JointCount: 5,
	}
	out, err := render3d.SubdivideSkinned(m, 2)
	if err != nil {
		t.Fatal(err)
	}
	assertValidSkinnedInvariants(t, out)
	if got := len(out.Indices) / 3; got != 4*16 {
		t.Fatalf("triangles = %d, want %d", got, 4*16)
	}
}

// skinnedSplitBoxWithAttrs returns skinnedSplitBox with per-face Colors and LinearColors (seams on every edge of the box), UV2s and generated tangents, plus the same mesh without skinning.
func skinnedSplitBoxWithAttrs(t *testing.T) (render3d.SkinnedMesh, render3d.Mesh) {
	t.Helper()
	sm := skinnedSplitBox()
	n := len(sm.Positions)
	sm.Colors = make([]core.Color, n)
	sm.LinearColors = make([]math3d.Vec4, n)
	sm.UV2s = make([]math3d.Vec2, n)
	for i, p := range sm.Positions {
		face := i / 4
		sm.Colors[i] = core.Color(uint32(40*face+i%4*7)<<24 | uint32(255-30*face)<<16 | uint32(17*i%256)<<8 | 0xff)
		// Sub-8-bit and HDR values, so an 8-bit round trip would show.
		sm.LinearColors[i] = math3d.Vec4{X: 0.001 * float32(i+1), Y: 1.5 + p.Y, Z: float32(face) / 7, W: 0.25 + p.X*0.5}
		sm.UV2s[i] = math3d.Vec2{X: 0.5 + p.X*0.25, Y: 0.25 + p.Z*0.25}
	}
	base := render3d.Mesh{
		Positions:    sm.Positions,
		Normals:      sm.Normals,
		UVs:          sm.UVs,
		UV2s:         sm.UV2s,
		Colors:       sm.Colors,
		LinearColors: sm.LinearColors,
		Indices:      sm.Indices,
	}
	if err := base.GenerateTangents(); err != nil {
		t.Fatalf("GenerateTangents: %v", err)
	}
	sm.Tangents = base.Tangents
	return sm, base
}

func TestSubdivideSkinnedCarriesColorsUV2sAndTangentsLikeSubdivide(t *testing.T) {
	in, base := skinnedSplitBoxWithAttrs(t)
	inColors := slices.Clone(in.Colors)
	inLinear := slices.Clone(in.LinearColors)
	inUV2 := slices.Clone(in.UV2s)
	inTan := slices.Clone(in.Tangents)
	for levels := 1; levels <= render3d.MaxSubdivideLevels; levels++ {
		want, err := base.Subdivide(levels)
		if err != nil {
			t.Fatalf("levels %d Mesh.Subdivide: %v", levels, err)
		}
		got, err := render3d.SubdivideSkinned(in, levels)
		if err != nil {
			t.Fatalf("levels %d SubdivideSkinned: %v", levels, err)
		}
		assertValidSkinnedInvariants(t, got)
		for _, c := range []struct {
			name      string
			got, want any
			n         int
		}{
			{"Positions", got.Positions, want.Positions, len(want.Positions)},
			{"Normals", got.Normals, want.Normals, len(want.Normals)},
			{"UVs", got.UVs, want.UVs, len(want.UVs)},
			{"UV2s", got.UV2s, want.UV2s, len(want.UV2s)},
			{"Colors", got.Colors, want.Colors, len(want.Colors)},
			{"LinearColors", got.LinearColors, want.LinearColors, len(want.LinearColors)},
			{"Tangents", got.Tangents, want.Tangents, len(want.Tangents)},
			{"Indices", got.Indices, want.Indices, len(want.Indices)},
		} {
			if c.n == 0 {
				t.Fatalf("levels %d: Mesh.Subdivide returned no %s", levels, c.name)
			}
			if !reflect.DeepEqual(c.got, c.want) {
				t.Fatalf("levels %d: %s differ from Mesh.Subdivide", levels, c.name)
			}
		}
		for i, tg := range got.Tangents {
			n := got.Normals[i]
			if dot := n.Dot(math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}); !(math.Abs(float64(dot)) <= 1e-4) {
				t.Fatalf("levels %d: tangent %d not orthogonal to its normal (dot %v)", levels, i, dot)
			}
			if tg.W != 1 && tg.W != -1 {
				t.Fatalf("levels %d: tangent %d handedness %v", levels, i, tg.W)
			}
		}
	}
	if !slices.Equal(in.Colors, inColors) || !slices.Equal(in.LinearColors, inLinear) || !slices.Equal(in.UV2s, inUV2) || !slices.Equal(in.Tangents, inTan) {
		t.Fatal("SubdivideSkinned mutated input attributes")
	}
}

func TestSubdivideSkinnedLinearColorsWithoutUVs(t *testing.T) {
	c0 := math3d.Vec4{X: 0.0013, Y: 0, Z: 2.5, W: 1}
	c1 := math3d.Vec4{X: 0.0021, Y: 1, Z: 0, W: 0.5}
	c2 := math3d.Vec4{X: 0, Y: 0.0007, Z: 1, W: 0}
	in := render3d.SkinnedMesh{
		Positions:    []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		LinearColors: []math3d.Vec4{c0, c1, c2},
		Joints:       [][4]uint16{{0}, {1}, {0, 1}},
		Weights:      []math3d.Vec4{{X: 1}, {X: 1}, {X: 0.5, Y: 0.5}},
		JointCount:   2,
	}
	got, err := render3d.SubdivideSkinned(in, 1)
	if err != nil {
		t.Fatalf("SubdivideSkinned: %v", err)
	}
	assertValidSkinnedInvariants(t, got)
	if len(got.LinearColors) != len(got.Positions) || len(got.Colors) != 0 || len(got.UVs) != 0 {
		t.Fatalf("LinearColors=%d Colors=%d UVs=%d for %d positions, want only LinearColors", len(got.LinearColors), len(got.Colors), len(got.UVs), len(got.Positions))
	}
	mid := math3d.Vec4{X: float32(0.5 * (float64(c0.X) + float64(c1.X))), Y: 0.5, Z: 1.25, W: 0.75}
	if !slices.Contains(got.LinearColors, mid) {
		t.Fatalf("linear midpoint %v of corners 0 and 1 not in %v", mid, got.LinearColors)
	}
	for _, c := range []math3d.Vec4{c0, c1, c2} {
		if !slices.Contains(got.LinearColors, c) {
			t.Fatalf("corner color %v not kept in %v", c, got.LinearColors)
		}
	}
}
