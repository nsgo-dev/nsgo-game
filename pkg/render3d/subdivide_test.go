package render3d_test

import (
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
)

// splitBox returns a unit cube centered on the origin whose six faces each have their own four vertices, normals and UVs from 0 to 1, as a flat-shaded primitive is built.
func splitBox() render3d.Mesh {
	var m render3d.Mesh
	faces := [6]struct{ n, u, v math3d.Vec3 }{
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{X: -1}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Y: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}},
		{math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}},
		{math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Y: -1}},
		{math3d.Vec3{Z: -1}, math3d.Vec3{X: -1}, math3d.Vec3{Y: -1}},
	}
	for _, f := range faces {
		base := uint32(len(m.Positions))
		for _, c := range [4][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
			p := f.n.Scale(0.5).Add(f.u.Scale(c[0] * 0.5)).Add(f.v.Scale(c[1] * 0.5))
			m.Positions = append(m.Positions, p)
			m.Normals = append(m.Normals, f.n)
			m.UVs = append(m.UVs, math3d.Vec2{X: (c[0] + 1) / 2, Y: (c[1] + 1) / 2})
		}
		// Wind counter-clockwise from outside: u cross v must point along n.
		if f.u.Cross(f.v).Dot(f.n) > 0 {
			m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
		} else {
			m.Indices = append(m.Indices, base, base+2, base+1, base, base+3, base+2)
		}
	}
	return m
}

// tetrahedron returns a regular tetrahedron centered on the origin with shared vertices, wound counter-clockwise from outside.
func tetrahedron() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 1, Y: -1, Z: -1}, {X: -1, Y: 1, Z: -1}, {X: -1, Y: -1, Z: 1}},
		Indices:   []uint32{0, 1, 2, 0, 3, 1, 0, 2, 3, 1, 3, 2},
	}
}

// edgeUse counts the triangles on each undirected edge of m, with positions welded exactly.
func edgeUse(m render3d.Mesh) map[[2]math3d.Vec3]int {
	key := func(a, b math3d.Vec3) [2]math3d.Vec3 {
		if a.X > b.X || (a.X == b.X && (a.Y > b.Y || (a.Y == b.Y && a.Z > b.Z))) {
			a, b = b, a
		}
		return [2]math3d.Vec3{a, b}
	}
	use := make(map[[2]math3d.Vec3]int)
	for i := 0; i < len(m.Indices); i += 3 {
		p := [3]math3d.Vec3{m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]}
		for k := range 3 {
			use[key(p[k], p[(k+1)%3])]++
		}
	}
	return use
}

func near(a, b math3d.Vec3, eps float32) bool {
	return a.Sub(b).Len() <= eps
}

func TestSubdivideTetrahedronMatchesLoopReference(t *testing.T) {
	m := tetrahedron()
	out, err := m.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(out.Indices) / 3; got != 16 {
		t.Fatalf("triangles = %d, want 16", got)
	}
	// With valence 3, beta is 3/16: an old vertex moves to 7/16 v + 3/16 (sum of the other three) = v/4, because the four vertices sum to zero. An edge point is 3/8 (a+b) + 1/8 (c+d) = (a+b)/4 for the same reason.
	var want []math3d.Vec3
	for i, v := range m.Positions {
		want = append(want, v.Scale(0.25))
		for _, w := range m.Positions[i+1:] {
			want = append(want, v.Add(w).Scale(0.25))
		}
	}
	if len(out.Positions) != len(want) {
		t.Fatalf("positions = %d, want %d", len(out.Positions), len(want))
	}
	for _, w := range want {
		found := false
		for _, p := range out.Positions {
			if near(p, w, 1e-5) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("no output vertex at reference position %v; got %v", w, out.Positions)
		}
	}
}

func TestSubdivideClosedMeshQuadruplesTriangles(t *testing.T) {
	for levels := 1; levels <= render3d.MaxSubdivideLevels; levels++ {
		out, err := tetrahedron().Subdivide(levels)
		if err != nil {
			t.Fatal(err)
		}
		want := 4 << (2 * levels)
		if got := len(out.Indices) / 3; got != want {
			t.Errorf("levels %d: triangles = %d, want %d", levels, got, want)
		}
		for e, n := range edgeUse(out) {
			if n != 2 {
				t.Fatalf("levels %d: edge %v used by %d triangles, want 2", levels, e, n)
			}
		}
	}
}

func TestSubdivideSplitBoxIsWatertightAndSmooth(t *testing.T) {
	in := splitBox()
	inUVs := append([]math3d.Vec2(nil), in.UVs...)
	out, err := in.Subdivide(2)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.UVs, inUVs) {
		t.Fatal("Subdivide changed the input mesh's UVs")
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	if got, want := len(out.Indices)/3, 12*16; got != want {
		t.Fatalf("triangles = %d, want %d", got, want)
	}
	for e, n := range edgeUse(out) {
		if n != 2 {
			t.Fatalf("edge %v used by %d triangles, want 2 (box not watertight)", e, n)
		}
	}
	// Loop smoothing pulls the corners in: no vertex may stay at a cube corner.
	for _, p := range out.Positions {
		if near(math3d.Vec3{X: abs(p.X), Y: abs(p.Y), Z: abs(p.Z)}, math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, 1e-4) {
			t.Fatalf("vertex %v is still at a cube corner", p)
		}
	}
	for i, uv := range out.UVs {
		if !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
			t.Fatalf("UV %d = %v is outside the input range [0, 1]", i, uv)
		}
	}
	for i, n := range out.Normals {
		if l := n.Len(); !(math.Abs(float64(l)-1) <= 1e-4) {
			t.Fatalf("normal %d has length %v", i, l)
		}
		if !(n.Dot(out.Positions[i]) > 0) {
			t.Fatalf("normal %d = %v points inward at %v", i, n, out.Positions[i])
		}
	}
	// Each output vertex at the same position has the same normal, so the shading has no seam where the box's faces met.
	byPos := make(map[math3d.Vec3]math3d.Vec3)
	for i, p := range out.Positions {
		if n, ok := byPos[p]; ok && n != out.Normals[i] {
			t.Fatalf("vertex at %v has normals %v and %v", p, n, out.Normals[i])
		}
		byPos[p] = out.Normals[i]
	}
}

func abs(v float32) float32 { return float32(math.Abs(float64(v))) }

func TestSubdividePlaneKeepsCornersAndStraightBorder(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -0.5, Z: -0.5}, {X: 0.5, Z: -0.5}, {X: 0.5, Z: 0.5}, {X: -0.5, Z: 0.5}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 2, 1, 0, 3, 2},
	}
	out, err := m.Subdivide(3)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range m.Positions {
		found := false
		for _, p := range out.Positions {
			if p == c {
				found = true
			}
		}
		if !found {
			t.Errorf("corner %v moved", c)
		}
	}
	for _, p := range out.Positions {
		if p.Y != 0 || !(abs(p.X) <= 0.5+1e-6) || !(abs(p.Z) <= 0.5+1e-6) {
			t.Fatalf("vertex %v left the plane's square", p)
		}
	}
	// Border vertices stay on the border lines.
	for e, n := range edgeUse(out) {
		if n != 1 {
			continue
		}
		for _, p := range e {
			if !(abs(abs(p.X)-0.5) <= 1e-6) && !(abs(abs(p.Z)-0.5) <= 1e-6) {
				t.Fatalf("border vertex %v is off the square's outline", p)
			}
		}
	}
}

func TestSubdivideToleratesOpenAndNonManifoldEdges(t *testing.T) {
	// Three triangles share the edge 0-1 (non-manifold); the rest of their edges are open.
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}, {Z: 1}, {Y: -1, Z: -1}},
		Indices:   []uint32{0, 1, 2, 1, 0, 3, 0, 1, 4},
	}
	out, err := m.Subdivide(2)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(out.Indices) / 3; got != 3*16 {
		t.Fatalf("triangles = %d, want %d", got, 3*16)
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSubdivideIsDeterministic(t *testing.T) {
	a, err := splitBox().Subdivide(3)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		b, err := splitBox().Subdivide(3)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatal("two subdivisions of the same mesh differ")
		}
	}
}

func TestSubdivideKeepsTriangleOrderPerParent(t *testing.T) {
	m := splitBox()
	out, err := m.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	// Triangle i of the result lies in input triangle i/4: its centroid is on the same face of the cube.
	for i := 0; i < len(out.Indices)/3; i++ {
		parent := i / 4
		n := m.Normals[m.Indices[parent*3]]
		c := out.Positions[out.Indices[i*3]].Add(out.Positions[out.Indices[i*3+1]]).Add(out.Positions[out.Indices[i*3+2]]).Scale(1.0 / 3)
		if !(c.Dot(n) > 0) {
			t.Fatalf("triangle %d (centroid %v) is not on the face of parent %d (normal %v)", i, c, parent, n)
		}
	}
}

func TestSubdivideRegeneratesTangents(t *testing.T) {
	m := splitBox()
	if err := m.GenerateTangents(); err != nil {
		t.Fatal(err)
	}
	out, err := m.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tangents) != len(out.Positions) {
		t.Fatalf("tangents = %d, want %d", len(out.Tangents), len(out.Positions))
	}
}

func TestSubdivideRejectsBadLevelsAndHugeResults(t *testing.T) {
	for _, levels := range []int{-1, 0, render3d.MaxSubdivideLevels + 1} {
		if _, err := tetrahedron().Subdivide(levels); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("levels %d: err = %v, want ErrInvalidMesh", levels, err)
		}
	}
	nanMesh := tetrahedron()
	nanMesh.Positions[0].X = float32(math.NaN())
	if _, err := nanMesh.Subdivide(1); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("NaN position: err = %v, want ErrInvalidMesh", err)
	}
	infMesh := tetrahedron()
	infMesh.Positions[0].Y = float32(math.Inf(1))
	if _, err := infMesh.Subdivide(1); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("Inf position: err = %v, want ErrInvalidMesh", err)
	}
	tris := render3d.MaxSubdivideTriangles>>6 + 1
	m := render3d.Mesh{Positions: make([]math3d.Vec3, tris*3)}
	for i := range m.Positions {
		m.Positions[i] = math3d.Vec3{X: float32(i)}
	}
	if _, err := m.Subdivide(3); !errors.Is(err, render3d.ErrSubdivideTooLarge) {
		t.Fatalf("err = %v, want ErrSubdivideTooLarge", err)
	}
}

func TestSubdivideInterpolatesColorsUV2sAndNonIndexed(t *testing.T) {
	// Non-indexed triangle with UV2s and Colors only (no UVs, no Indices).
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		UV2s:      []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		Colors:    []core.Color{core.RGB(0x000000), core.RGB(0xFF0000), core.RGB(0x00FF00)},
	}
	out, err := m.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := len(out.Indices) / 3; got != 4 {
		t.Fatalf("triangles = %d, want 4", got)
	}
	if len(out.UV2s) != len(out.Positions) || len(out.Colors) != len(out.Positions) {
		t.Fatalf("UV2s=%d Colors=%d Positions=%d, want equal", len(out.UV2s), len(out.Colors), len(out.Positions))
	}
	wantMid := core.RGB(0x800000)
	foundMid := false
	for _, c := range out.Colors {
		if c == wantMid {
			foundMid = true
			break
		}
	}
	if !foundMid {
		t.Fatalf("midpoint color %v not found in %v", wantMid, out.Colors)
	}
}

func TestSubdivideDegenerateAndLargeCoordinates(t *testing.T) {
	// Collinear and collapsed triangles must subdivide into a finite valid mesh.
	degen := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0}, {X: 1}, {X: 2}, {X: 0}},
		Indices:   []uint32{0, 1, 2, 0, 3, 1},
	}
	out, err := degen.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("degenerate output invalid: %v", err)
	}

	// Large finite coordinates exceeding int64 / subdivideWeldQuant must stay distinct when welded.
	const big = float32(1e15)
	large := render3d.Mesh{
		Positions: []math3d.Vec3{{X: big, Y: 0, Z: 0}, {X: big * 2, Y: 0, Z: 0}, {X: big, Y: big, Z: 0}},
		Indices:   []uint32{0, 1, 2},
	}
	outLarge, err := large.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := outLarge.Validate(); err != nil {
		t.Fatalf("large coordinate output invalid: %v", err)
	}
	if len(outLarge.Positions) != 6 {
		t.Fatalf("large coordinate positions = %d, want 6 distinct vertices", len(outLarge.Positions))
	}
}

func TestSubdivideLinearColorsPrecisionSeamsAndValidation(t *testing.T) {
	// High-precision sub-8-bit and HDR linear RGBA values on a non-indexed triangle with LinearColors only.
	c0 := math3d.Vec4{X: 0.001234, Y: 0.000567, Z: 2.25, W: 0.123456}
	c1 := math3d.Vec4{X: 0.003456, Y: 0.002345, Z: 0.75, W: 0.876544}
	c2 := math3d.Vec4{X: 0.000111, Y: 1.5, Z: 0.000888, W: 0.5}
	m := render3d.Mesh{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		LinearColors: []math3d.Vec4{c0, c1, c2},
	}
	origCopy := append([]math3d.Vec4(nil), m.LinearColors...)

	out1, err := m.Subdivide(1)
	if err != nil {
		t.Fatalf("Subdivide(1): %v", err)
	}
	if !reflect.DeepEqual(m.LinearColors, origCopy) {
		t.Fatal("Subdivide mutated input LinearColors")
	}
	if err := out1.Validate(); err != nil {
		t.Fatalf("out1.Validate: %v", err)
	}
	if len(out1.LinearColors) != len(out1.Positions) || len(out1.LinearColors) != 6 {
		t.Fatalf("LinearColors len = %d, Positions len = %d, want 6", len(out1.LinearColors), len(out1.Positions))
	}
	if out1.Colors != nil {
		t.Fatalf("Colors = %v, want nil when input had only LinearColors", out1.Colors)
	}

	// Verify exact float32 linear midpoints with zero 8-bit quantization.
	wantMid01 := math3d.Vec4{
		X: float32(0.5 * (float64(c0.X) + float64(c1.X))),
		Y: float32(0.5 * (float64(c0.Y) + float64(c1.Y))),
		Z: float32(0.5 * (float64(c0.Z) + float64(c1.Z))),
		W: float32(0.5 * (float64(c0.W) + float64(c1.W))),
	}
	foundMid01 := false
	for _, c := range out1.LinearColors {
		if c == wantMid01 {
			foundMid01 = true
			break
		}
	}
	if !foundMid01 {
		t.Fatalf("exact linear midpoint %v not found in %v", wantMid01, out1.LinearColors)
	}

	// Level 2 subdivision is deterministic and keeps full precision.
	out2a, err := m.Subdivide(2)
	if err != nil {
		t.Fatalf("Subdivide(2) first: %v", err)
	}
	out2b, err := m.Subdivide(2)
	if err != nil {
		t.Fatalf("Subdivide(2) second: %v", err)
	}
	if !reflect.DeepEqual(out2a, out2b) {
		t.Fatal("Subdivide(2) with LinearColors is not deterministic")
	}
	if len(out2a.LinearColors) != len(out2a.Positions) {
		t.Fatalf("level 2 LinearColors=%d != Positions=%d", len(out2a.LinearColors), len(out2a.Positions))
	}

	// Hard color seam across a shared edge: geometry stays welded while seam colors stay separate per side.
	leftColor := math3d.Vec4{X: 0.001234, Y: 0.002345, Z: 0.003456, W: 0.9}
	rightColor := math3d.Vec4{X: 1.75, Y: 0.25, Z: 0.5, W: 0.4}
	seamMesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, // left tri
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, // right tri (split seam vertices)
		},
		LinearColors: []math3d.Vec4{
			leftColor, leftColor, leftColor,
			rightColor, rightColor, rightColor,
		},
		Indices: []uint32{0, 1, 2, 3, 4, 5},
	}
	seamOut, err := seamMesh.Subdivide(2)
	if err != nil {
		t.Fatalf("seam Subdivide: %v", err)
	}
	if err := seamOut.Validate(); err != nil {
		t.Fatalf("seamOut.Validate: %v", err)
	}
	// First half of triangles belong to parent 0 (left), second half to parent 1 (right).
	totalTris := len(seamOut.Indices) / 3
	for ti := range totalTris {
		want := leftColor
		if ti >= totalTris/2 {
			want = rightColor
		}
		for k := range 3 {
			got := seamOut.LinearColors[seamOut.Indices[ti*3+k]]
			if got != want {
				t.Fatalf("seam tri %d corner %d linear color = %v, want exact %v (bleed across seam)", ti, k, got, want)
			}
		}
	}
	// Verify shared seam edge was geometrically welded (every interior seam edge has 2 incident triangles).
	seamEdges := edgeUse(seamOut)
	interiorCount := 0
	for _, cnt := range seamEdges {
		if cnt == 2 {
			interiorCount++
		}
	}
	if interiorCount == 0 {
		t.Fatal("seam mesh was not geometrically welded along shared edge")
	}

	// Validation: mismatched length and non-finite components must fail with ErrInvalidMesh.
	badLen := m
	badLen.LinearColors = []math3d.Vec4{c0}
	if _, err := badLen.Subdivide(1); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("bad LinearColors length err = %v, want ErrInvalidMesh", err)
	}
	for _, bad := range []math3d.Vec4{
		{X: float32(math.NaN()), W: 1},
		{Y: float32(math.Inf(1)), W: 1},
		{Z: float32(math.Inf(-1)), W: 1},
		{W: float32(math.NaN())},
	} {
		badVal := m
		badVal.LinearColors = []math3d.Vec4{bad, c1, c2}
		if _, err := badVal.Subdivide(1); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("non-finite LinearColor %v err = %v, want ErrInvalidMesh", bad, err)
		}
	}
}

// customMask returns the 4-component float _MASK and 1-component unorm8 _WIND values a plane vertex at p carries in the custom attribute tests: linear in X and Z, with sub-8-bit and out-of-[0, 1] channels so quantization or clamping would show.
func customMask(p math3d.Vec3) ([4]float32, float32) {
	u, v := p.X+0.5, p.Z+0.5
	return [4]float32{0.001 + 0.002*u, 0.0005 + 0.0015*v, 1.25 + 1.5*u, -0.75 + 0.5*v}, u
}

// withCustomMask returns m with _MASK and _WIND set from each position by customMask.
func withCustomMask(m render3d.Mesh) render3d.Mesh {
	mask := render3d.VertexAttribute{Format: render3d.VertexAttributeFloat, Components: 4}
	wind := render3d.VertexAttribute{Format: render3d.VertexAttributeUnorm8, Components: 1}
	for _, p := range m.Positions {
		mv, wv := customMask(p)
		mask.Data = append(mask.Data, mv[:]...)
		wind.Data = append(wind.Data, wv)
	}
	m.Custom = map[string]render3d.VertexAttribute{"_MASK": mask, "_WIND": wind}
	return m
}

// customRange returns the per-component minimum and maximum of a.
func customRange(a render3d.VertexAttribute) (lo, hi []float32) {
	lo = slices.Clone(a.Data[:a.Components])
	hi = slices.Clone(a.Data[:a.Components])
	for i, x := range a.Data {
		c := i % a.Components
		lo[c], hi[c] = min(lo[c], x), max(hi[c], x)
	}
	return lo, hi
}

// checkCustomCarried fails unless out has every custom attribute of in with its format and components, one entry per vertex, and each value within the input's range of that component.
func checkCustomCarried(t *testing.T, in, out render3d.Mesh) {
	t.Helper()
	if err := out.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(out.Custom) != len(in.Custom) {
		t.Fatalf("custom attributes = %v, want %d of them", slices.Sorted(maps.Keys(out.Custom)), len(in.Custom))
	}
	for name, a := range in.Custom {
		got, ok := out.Custom[name]
		if !ok {
			t.Fatalf("custom attribute %s dropped", name)
		}
		if got.Format != a.Format || got.Components != a.Components || len(got.Data) != a.Components*len(out.Positions) {
			t.Fatalf("%s = %s x%d with %d values, want %s x%d with %d", name, got.Format, got.Components, len(got.Data), a.Format, a.Components, a.Components*len(out.Positions))
		}
		lo, hi := customRange(a)
		for i, x := range got.Data {
			if c := i % a.Components; !(x >= lo[c]) || !(x <= hi[c]) {
				t.Fatalf("%s value %d = %v, outside the input range [%v, %v]", name, i, x, lo[c], hi[c])
			}
		}
	}
}

func TestSubdivideCarriesCustomAttributes(t *testing.T) {
	m := withCustomMask(makeSubdividedPlane(3))
	orig := slices.Clone(m.Custom["_MASK"].Data)
	for levels := 1; levels <= render3d.MaxSubdivideLevels; levels++ {
		out, err := m.Subdivide(levels)
		if err != nil {
			t.Fatalf("Subdivide(%d): %v", levels, err)
		}
		checkCustomCarried(t, m, out)
		// Corner k of input triangle tri lands on corner k of output triangle tri*4^levels + k*(4^levels-1)/3 and keeps its values exactly.
		n := 1 << (2 * levels)
		for tri := range len(m.Indices) / 3 {
			for k := range 3 {
				src := int(m.Indices[tri*3+k])
				dst := int(out.Indices[(tri*n+k*(n-1)/3)*3+k])
				for name, a := range m.Custom {
					c := a.Components
					if got, want := out.Custom[name].Data[dst*c:dst*c+c], a.Data[src*c:src*c+c]; !slices.Equal(got, want) {
						t.Fatalf("level %d triangle %d corner %d: %s = %v, want %v", levels, tri, k, name, got, want)
					}
				}
			}
		}
		again, err := m.Subdivide(levels)
		if err != nil {
			t.Fatalf("Subdivide(%d) again: %v", levels, err)
		}
		if !reflect.DeepEqual(out, again) {
			t.Fatalf("Subdivide(%d) with custom attributes is not deterministic", levels)
		}
	}
	if !slices.Equal(m.Custom["_MASK"].Data, orig) {
		t.Fatal("Subdivide mutated the input's custom attribute")
	}

	// An edge midpoint takes the float64 average of its ends, rounded once.
	out, err := m.Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	a, b := int(m.Indices[0]), int(m.Indices[1])
	ab := int(out.Indices[1])
	mask := m.Custom["_MASK"].Data
	for c := range 4 {
		want := float32(0.5 * (float64(mask[a*4+c]) + float64(mask[b*4+c])))
		if got := out.Custom["_MASK"].Data[ab*4+c]; got != want {
			t.Fatalf("midpoint _MASK[%d] = %v, want %v", c, got, want)
		}
	}

	// A hard _MASK seam (same position, different value) on a mesh with no other attribute stays split, with no bleeding across it, while the geometry stays welded.
	left := []float32{0.001234, 0.25, 1.5, 0.9}
	right := []float32{0.75, 0.002345, -0.5, 0.1}
	seam := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1}, {}, {Y: 1},
			{}, {X: 1}, {Y: 1},
		},
		Indices: []uint32{0, 1, 2, 3, 4, 5},
		Custom:  map[string]render3d.VertexAttribute{"_MASK": {Components: 4, Data: slices.Concat(left, left, left, right, right, right)}},
	}
	seamOut, err := seam.Subdivide(2)
	if err != nil {
		t.Fatalf("seam Subdivide: %v", err)
	}
	checkCustomCarried(t, seam, seamOut)
	tris := len(seamOut.Indices) / 3
	for ti := range tris {
		want := left
		if ti >= tris/2 {
			want = right
		}
		for k := range 3 {
			v := int(seamOut.Indices[ti*3+k])
			if got := seamOut.Custom["_MASK"].Data[v*4 : v*4+4]; !slices.Equal(got, want) {
				t.Fatalf("seam triangle %d corner %d _MASK = %v, want %v (bleed across seam)", ti, k, got, want)
			}
		}
	}
	welded := false
	for _, n := range edgeUse(seamOut) {
		welded = welded || n == 2
	}
	if !welded {
		t.Fatal("seam mesh was not welded along its shared edge")
	}
}
