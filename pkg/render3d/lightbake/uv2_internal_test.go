package lightbake

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func assertUnwrapResultsBitIdentical(t *testing.T, name string, got, want UnwrapResult) {
	t.Helper()
	if got.Width != want.Width || got.Height != want.Height || got.PerCorner != want.PerCorner {
		t.Fatalf("%s: header mismatch got (%dx%d, perCorner=%v) want (%dx%d, perCorner=%v)",
			name, got.Width, got.Height, got.PerCorner, want.Width, want.Height, want.PerCorner)
	}
	if len(got.UV2) != len(want.UV2) {
		t.Fatalf("%s: len(UV2) = %d, want %d", name, len(got.UV2), len(want.UV2))
	}
	for i := range got.UV2 {
		gx, gy := math.Float32bits(got.UV2[i].X), math.Float32bits(got.UV2[i].Y)
		wx, wy := math.Float32bits(want.UV2[i].X), math.Float32bits(want.UV2[i].Y)
		if gx != wx || gy != wy {
			t.Fatalf("%s: UV2[%d] bit mismatch got (%v [0x%08x], %v [0x%08x]) want (%v [0x%08x], %v [0x%08x])",
				name, i, got.UV2[i].X, gx, got.UV2[i].Y, gy, want.UV2[i].X, wx, want.UV2[i].Y, wy)
		}
	}
	if len(got.Charts) != len(want.Charts) {
		t.Fatalf("%s: chart count got %d, want %d", name, len(got.Charts), len(want.Charts))
	}
	for i := range got.Charts {
		gc, wc := got.Charts[i], want.Charts[i]
		if gc.Rect != wc.Rect {
			t.Fatalf("%s: chart %d rect got %+v, want %+v", name, i, gc.Rect, wc.Rect)
		}
		if math.Float32bits(gc.Normal.X) != math.Float32bits(wc.Normal.X) ||
			math.Float32bits(gc.Normal.Y) != math.Float32bits(wc.Normal.Y) ||
			math.Float32bits(gc.Normal.Z) != math.Float32bits(wc.Normal.Z) {
			t.Fatalf("%s: chart %d normal got %v, want %v", name, i, gc.Normal, wc.Normal)
		}
		if !slices.Equal(gc.Triangles, wc.Triangles) {
			t.Fatalf("%s: chart %d triangles mismatch (len %d vs %d)", name, i, len(gc.Triangles), len(wc.Triangles))
		}
	}
}

// makeSpiralRampMesh builds a smooth helical ramp spanning 1.75 turns whose face normals
// all point nearly +Y, so the second turn projects directly over the first turn in UV space.
// This guarantees true-positive UV overlap rejections inside a chart larger than uvHashMinTris.
func makeSpiralRampMesh(radialSegs, angularSegs int) render3d.Mesh {
	rCols := radialSegs + 1
	aRows := angularSegs + 1
	positions := make([]math3d.Vec3, rCols*aRows)
	const maxAngle = 3.5 * math.Pi // 1.75 full turns
	for ia := range aRows {
		theta := maxAngle * float64(ia) / float64(angularSegs)
		cosT, sinT := math.Cos(theta), math.Sin(theta)
		y := 0.15 * theta
		for ir := range rCols {
			r := 1.0 + 1.5*float64(ir)/float64(radialSegs)
			positions[ia*rCols+ir] = math3d.Vec3{
				X: float32(r * cosT),
				Y: float32(y),
				Z: float32(r * sinT),
			}
		}
	}
	indices := make([]uint32, 0, radialSegs*angularSegs*6)
	for ia := range angularSegs {
		for ir := range radialSegs {
			i00 := uint32(ia*rCols + ir)
			i10 := i00 + 1
			i01 := i00 + uint32(rCols)
			i11 := i01 + 1
			indices = append(indices, i00, i10, i01, i10, i11, i01)
		}
	}
	return render3d.Mesh{Positions: positions, Indices: indices}
}

// makeGradedGridMesh builds a planar quad grid whose cell spacing grows exponentially
// from one side to the other (or shrinks when reverse is true), exercising adaptive cellSize
// rebuilds and oversized triangle fallback inside a single chart.
func makeGradedGridMesh(n int, reverse bool) render3d.Mesh {
	vertsPerSide := n + 1
	coords := make([]float32, vertsPerSide)
	var acc float64
	for i := 1; i < vertsPerSide; i++ {
		t := float64(i-1) / float64(max(n-1, 1))
		if reverse {
			t = 1 - t
		}
		// Step spans 3 orders of magnitude: 0.005 to 5.0.
		step := 0.005 * math.Pow(1000, t)
		acc += step
		coords[i] = float32(acc)
	}
	positions := make([]math3d.Vec3, vertsPerSide*vertsPerSide)
	for iz := range vertsPerSide {
		for ix := range vertsPerSide {
			positions[iz*vertsPerSide+ix] = math3d.Vec3{X: coords[ix], Y: 0, Z: coords[iz]}
		}
	}
	indices := make([]uint32, 0, n*n*6)
	for iz := range n {
		for ix := range n {
			i00 := uint32(iz*vertsPerSide + ix)
			i10 := i00 + 1
			i01 := i00 + uint32(vertsPerSide)
			i11 := i01 + 1
			indices = append(indices, i00, i01, i10, i10, i01, i11)
		}
	}
	return render3d.Mesh{Positions: positions, Indices: indices}
}

// makeSliverAndDegenerateMesh builds a planar strip with high-aspect slivers (100:1)
// and zero-area degenerate triangles attached along shared edges.
func makeSliverAndDegenerateMesh(n int) render3d.Mesh {
	positions := make([]math3d.Vec3, 0, (n+1)*2+n)
	for i := range n + 1 {
		x := float32(i) * 0.02
		positions = append(positions, math3d.Vec3{X: x, Y: 0, Z: 0}, math3d.Vec3{X: x, Y: 0, Z: 2.0})
	}
	indices := make([]uint32, 0, n*9)
	for i := range n {
		a := uint32(i * 2)
		b := a + 1
		c := a + 2
		d := a + 3
		indices = append(indices, a, b, c, c, b, d)
		// Add a degenerate zero-area triangle sharing edge (a, c).
		if i%4 == 0 {
			mid := uint32(len(positions))
			positions = append(positions, math3d.Vec3{X: (positions[a].X + positions[c].X) * 0.5, Y: 0, Z: 0})
			indices = append(indices, a, mid, c)
		}
	}
	return render3d.Mesh{Positions: positions, Indices: indices}
}

func makeUVSphereMesh(stacks, slicesCount int) render3d.Mesh {
	positions := make([]math3d.Vec3, 0, (stacks+1)*(slicesCount+1))
	for i := range stacks + 1 {
		phi := math.Pi * float64(i) / float64(stacks)
		sinP, cosP := math.Sin(phi), math.Cos(phi)
		for j := range slicesCount + 1 {
			theta := 2 * math.Pi * float64(j) / float64(slicesCount)
			positions = append(positions, math3d.Vec3{
				X: float32(sinP * math.Cos(theta)),
				Y: float32(cosP),
				Z: float32(sinP * math.Sin(theta)),
			})
		}
	}
	cols := slicesCount + 1
	indices := make([]uint32, 0, stacks*slicesCount*6)
	for i := range stacks {
		for j := range slicesCount {
			i00 := uint32(i*cols + j)
			i10 := i00 + 1
			i01 := i00 + uint32(cols)
			i11 := i01 + 1
			indices = append(indices, i00, i01, i10, i10, i01, i11)
		}
	}
	return render3d.Mesh{Positions: positions, Indices: indices}
}

func expandNonIndexed(m render3d.Mesh) render3d.Mesh {
	if len(m.Indices) == 0 {
		return m
	}
	positions := make([]math3d.Vec3, len(m.Indices))
	for i, idx := range m.Indices {
		positions[i] = m.Positions[idx]
	}
	return render3d.Mesh{Positions: positions}
}

func TestUnwrapMeshMatchesBruteForceBitForBit(t *testing.T) {
	type testCase struct {
		name      string
		mesh      render3d.Mesh
		world     math3d.Mat4
		tpu       float32
		padding   int
		maxSize   int
		minCharts int
	}

	var cases []testCase
	for _, shape := range []string{"box", "plane", "sphere", "cylinder", "capsule"} {
		m, err := scenemodel.PrimitiveMesh(shape)
		if err != nil {
			t.Fatalf("PrimitiveMesh(%s): %v", shape, err)
		}
		cases = append(cases, testCase{
			name:      "primitive_" + shape,
			mesh:      m,
			world:     math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}),
			tpu:       8,
			padding:   3,
			maxSize:   256,
			minCharts: 1,
		})
	}

	spiral := makeSpiralRampMesh(4, 70)
	gradedGrow := makeGradedGridMesh(22, false)
	gradedShrink := makeGradedGridMesh(22, true)
	slivers := makeSliverAndDegenerateMesh(60)
	hiSphere := makeUVSphereMesh(20, 28)

	nonUniformWorld := math3d.Translate(math3d.Vec3{X: 12000, Y: -8500, Z: 4300}).
		Mul(math3d.RotateY(0.7)).
		Mul(math3d.Scale(math3d.Vec3{X: 15, Y: 0.25, Z: 3.5}))

	cases = append(cases,
		testCase{
			name:      "spiral_self_overlap",
			mesh:      spiral,
			world:     math3d.Mat4Identity(),
			tpu:       8,
			padding:   2,
			maxSize:   256,
			minCharts: 2, // second turn must split due to UV overlap
		},
		testCase{
			name:      "high_res_uv_sphere",
			mesh:      hiSphere,
			world:     math3d.Mat4Identity(),
			tpu:       16,
			padding:   2,
			maxSize:   256,
			minCharts: 2,
		},
		testCase{
			name:      "graded_small_to_large",
			mesh:      gradedGrow,
			world:     math3d.Mat4Identity(),
			tpu:       4,
			padding:   2,
			maxSize:   256,
			minCharts: 1,
		},
		testCase{
			name:      "graded_large_to_small",
			mesh:      gradedShrink,
			world:     math3d.Mat4Identity(),
			tpu:       4,
			padding:   2,
			maxSize:   256,
			minCharts: 1,
		},
		testCase{
			name:      "slivers_and_degenerate",
			mesh:      slivers,
			world:     math3d.Mat4Identity(),
			tpu:       8,
			padding:   2,
			maxSize:   256,
			minCharts: 1,
		},
		testCase{
			name:      "non_uniform_far_from_origin",
			mesh:      spiral,
			world:     nonUniformWorld,
			tpu:       4,
			padding:   2,
			maxSize:   256,
			minCharts: 2,
		},
		testCase{
			name:      "non_indexed_spiral",
			mesh:      expandNonIndexed(spiral),
			world:     math3d.Mat4Identity(),
			tpu:       8,
			padding:   2,
			maxSize:   256,
			minCharts: 2,
		},
	)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := unwrapMesh(tc.mesh, tc.world, tc.tpu, tc.padding, tc.maxSize, true)
			if err != nil {
				t.Fatalf("unwrapMesh(spatialHash=true): %v", err)
			}
			want, err := unwrapMesh(tc.mesh, tc.world, tc.tpu, tc.padding, tc.maxSize, false)
			if err != nil {
				t.Fatalf("unwrapMesh(spatialHash=false): %v", err)
			}
			if len(got.Charts) < tc.minCharts {
				t.Fatalf("%s: got %d charts, want at least %d", tc.name, len(got.Charts), tc.minCharts)
			}
			assertUnwrapResultsBitIdentical(t, tc.name, got, want)
		})
	}
}

func bruteForceOverlaps(cand uvTri2D, placed []uvTri2D) bool {
	for _, prev := range placed {
		if trianglesOverlap2D(cand, prev) {
			return true
		}
	}
	return false
}

func TestUVSpatialHashEdgeCasesMatchesBruteForce(t *testing.T) {
	var h uvSpatialHash
	h.reset()
	var placed []uvTri2D

	addTri := func(tri uvTri2D) {
		placed = append(placed, tri)
		h.add(len(placed)-1, tri, placed)
	}

	// Seed with enough regular unit-scale triangles to activate the hash table.
	for i := range uvHashMinTris + 16 {
		x := float32(i%8) * 1.0
		y := float32(i/8) * 1.0
		addTri(makeUVTri2D(
			math3d.Vec2{X: x, Y: y},
			math3d.Vec2{X: x + 0.9, Y: y},
			math3d.Vec2{X: x, Y: y + 0.9},
		))
	}
	if !h.active {
		t.Fatalf("expected spatial hash to be active with %d triangles", len(placed))
	}

	// Add oversized triangle spanning >> uvHashMaxTriCells cells, plus a far-away
	// huge-coordinate triangle and a non-finite triangle.
	addTri(makeUVTri2D(
		math3d.Vec2{X: -500, Y: -500},
		math3d.Vec2{X: 500, Y: -500},
		math3d.Vec2{X: -500, Y: -499},
	))
	addTri(makeUVTri2D(
		math3d.Vec2{X: 1e30, Y: 1e30},
		math3d.Vec2{X: 1e30 + 1e25, Y: 1e30},
		math3d.Vec2{X: 1e30, Y: 1e30 + 1e25},
	))
	addTri(makeUVTri2D(
		math3d.Vec2{X: float32(math.NaN()), Y: 0},
		math3d.Vec2{X: 1, Y: 0},
		math3d.Vec2{X: 0, Y: 1},
	))
	if len(h.oversized) < 3 {
		t.Fatalf("expected oversized fallback entries, got %d", len(h.oversized))
	}

	// Epsilon boundary probes around triangle 0 ([0,0]-[0.9,0]-[0,0.9]), oversized
	// triangle, huge coordinates, and non-finite candidates.
	probes := []uvTri2D{
		// Exact shared edge (must not overlap)
		makeUVTri2D(math3d.Vec2{X: 0.9, Y: 0}, math3d.Vec2{X: 0.9, Y: 0.9}, math3d.Vec2{X: 0, Y: 0.9}),
		// Touching within eps = 1e-5
		makeUVTri2D(math3d.Vec2{X: 0.9 - 5e-6, Y: 0}, math3d.Vec2{X: 1.5, Y: 0}, math3d.Vec2{X: 1.5, Y: 0.5}),
		// Crossing by 2e-5 (strictly overlapping)
		makeUVTri2D(math3d.Vec2{X: 0.9 - 2e-5, Y: 0}, math3d.Vec2{X: 1.5, Y: 0}, math3d.Vec2{X: 0.9 - 2e-5, Y: 0.5}),
		// Strictly overlapping the oversized triangle at (-400, -499.5)
		makeUVTri2D(math3d.Vec2{X: -400, Y: -501}, math3d.Vec2{X: -399, Y: -501}, math3d.Vec2{X: -400, Y: -498}),
		// Oversized candidate spanning hundreds of cells, overlapping regular grid
		makeUVTri2D(math3d.Vec2{X: -100, Y: -100}, math3d.Vec2{X: 100, Y: -100}, math3d.Vec2{X: 0.2, Y: 100}),
		// Oversized candidate strictly disjoint from everything
		makeUVTri2D(math3d.Vec2{X: 1000, Y: 1000}, math3d.Vec2{X: 2000, Y: 1000}, math3d.Vec2{X: 1000, Y: 2000}),
		// Huge-coordinate candidate
		makeUVTri2D(math3d.Vec2{X: 1e30, Y: 1e30}, math3d.Vec2{X: 1e30 + 1e24, Y: 1e30}, math3d.Vec2{X: 1e30, Y: 1e30 + 1e24}),
		// Non-finite candidate
		makeUVTri2D(math3d.Vec2{X: float32(math.Inf(1)), Y: 0}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 0, Y: 1}),
	}

	// Also force uint32 stamp wraparound during queries.
	h.stamp = math.MaxUint32 - 2
	for i, q := range probes {
		got := h.overlaps(q, placed)
		want := bruteForceOverlaps(q, placed)
		if got != want {
			t.Fatalf("probe %d: spatialHash=%v, bruteForce=%v (tri=%+v)", i, got, want, q)
		}
	}

	// Randomized mixed-scale stress check (deterministic seed).
	rng := rand.New(rand.NewPCG(3616, 42))
	h.reset()
	placed = placed[:0]
	scales := []float32{1e-3, 1e-2, 0.1, 1.0, 20.0}
	for range 400 {
		s := scales[rng.IntN(len(scales))]
		ox := (rng.Float32()*2 - 1) * 10
		oy := (rng.Float32()*2 - 1) * 10
		tri := makeUVTri2D(
			math3d.Vec2{X: ox, Y: oy},
			math3d.Vec2{X: ox + s*(0.2+rng.Float32()), Y: oy + s*(rng.Float32()-0.5)*0.5},
			math3d.Vec2{X: ox + s*(rng.Float32()-0.5)*0.5, Y: oy + s*(0.2+rng.Float32())},
		)
		got := h.overlaps(tri, placed)
		want := bruteForceOverlaps(tri, placed)
		if got != want {
			t.Fatalf("random tri at len=%d: spatialHash=%v, bruteForce=%v", len(placed), got, want)
		}
		if !got {
			placed = append(placed, tri)
			h.add(len(placed)-1, tri, placed)
		}
	}
}
