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

func TestMeshGenerateNormalsAndTangents(t *testing.T) {
	m := render3d.Mesh{Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}, UVs: []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}}}
	if err := m.GenerateNormals(true, 0); err != nil {
		t.Fatal(err)
	}
	if !(m.Normals[0].Z >= .99) {
		t.Fatal(m.Normals)
	}
	if err := m.GenerateTangents(); err != nil {
		t.Fatal(err)
	}
	if len(m.Tangents) != 3 {
		t.Fatal("tangents missing")
	}
}

func TestMeshGenerateTangentsFollowsUV(t *testing.T) {
	// U runs along +Y and V along -X, so the tangent must point along +Y, not along an arbitrary axis.
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: -1, Y: 0, Z: 0}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
	}
	if err := m.GenerateTangents(); err != nil {
		t.Fatal(err)
	}
	for i, tg := range m.Tangents {
		if !(tg.Y >= .99) || tg.W != 1 {
			t.Fatalf("tangent %d = %v, want +Y with W = 1", i, tg)
		}
	}

	// Mirroring V flips the handedness.
	m.UVs = []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0, Y: 0}}
	m.Tangents = nil
	if err := m.GenerateTangents(); err != nil {
		t.Fatal(err)
	}
	for i, tg := range m.Tangents {
		if !(tg.Y >= .99) || tg.W != -1 {
			t.Fatalf("mirrored tangent %d = %v, want +Y with W = -1", i, tg)
		}
	}
}

func TestMeshGenerateTangentsDegenerateUVAndInvalidMesh(t *testing.T) {
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		UVs:       make([]math3d.Vec2, 3),
	}
	if err := m.GenerateTangents(); err != nil {
		t.Fatal(err)
	}
	for i, tg := range m.Tangents {
		n := m.Normals[i]
		if d := tg.X*n.X + tg.Y*n.Y + tg.Z*n.Z; !(d <= 1e-5) || !(d >= -1e-5) || tg.W != 1 {
			t.Fatalf("fallback tangent %d = %v is not orthogonal to %v with W = 1", i, tg, n)
		}
	}
	bad := render3d.Mesh{Positions: m.Positions, UVs: m.UVs, Normals: m.Normals, Indices: []uint32{0, 1, 7}}
	if err := bad.GenerateTangents(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("out-of-range index error = %v, want ErrInvalidMesh", err)
	}
}

func TestMeshValidateRejectsNonFiniteExtendedAttributes(t *testing.T) {
	base := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}
	nan := float32(math.NaN())
	for name, m := range map[string]render3d.Mesh{
		"tangent": {Positions: base, Tangents: []math3d.Vec4{{X: 1, W: 1}, {X: nan, W: 1}, {X: 1, W: 1}}},
		"uv2":     {Positions: base, UV2s: []math3d.Vec2{{}, {X: nan}, {}}},
	} {
		if err := m.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("%s: error = %v, want ErrInvalidMesh", name, err)
		}
	}
}

func sharedUnitCube() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0.5},  // 0: front-bottom-left
			{X: 0.5, Y: -0.5, Z: 0.5},   // 1: front-bottom-right
			{X: 0.5, Y: 0.5, Z: 0.5},    // 2: front-top-right
			{X: -0.5, Y: 0.5, Z: 0.5},   // 3: front-top-left
			{X: -0.5, Y: -0.5, Z: -0.5}, // 4: back-bottom-left
			{X: 0.5, Y: -0.5, Z: -0.5},  // 5: back-bottom-right
			{X: 0.5, Y: 0.5, Z: -0.5},   // 6: back-top-right
			{X: -0.5, Y: 0.5, Z: -0.5},  // 7: back-top-left
		},
		Indices: []uint32{
			0, 1, 2, 0, 2, 3, // +Z
			5, 4, 7, 5, 7, 6, // -Z
			1, 5, 6, 1, 6, 2, // +X
			4, 0, 3, 4, 3, 7, // -X
			3, 2, 6, 3, 6, 7, // +Y
			4, 5, 1, 4, 1, 0, // -Y
		},
	}
}

func TestGenerateNormalsCreaseSplittingOnCube(t *testing.T) {
	// At 30°, 90° cube edges exceed the crease threshold: 8 shared vertices must split into 24 (4 per face) with exact axis normals.
	sharp := sharedUnitCube()
	if err := sharp.GenerateNormals(true, math3d.DegToRad(30)); err != nil {
		t.Fatalf("GenerateNormals(30deg): %v", err)
	}
	if err := sharp.Validate(); err != nil {
		t.Fatalf("Validate(30deg): %v", err)
	}
	if len(sharp.Positions) != 24 || len(sharp.Indices) != 36 {
		t.Fatalf("30deg cube: verts=%d indices=%d, want 24 and 36", len(sharp.Positions), len(sharp.Indices))
	}
	for i, n := range sharp.Normals {
		ax := math.Abs(float64(n.X))
		ay := math.Abs(float64(n.Y))
		az := math.Abs(float64(n.Z))
		if !(math.Abs(max(ax, max(ay, az))-1) <= 1e-5) {
			t.Errorf("sharp normal[%d] = %v, want unit axis vector", i, n)
		}
	}

	// At 100°, 90° cube edges stay below the crease threshold: all 8 corners stay welded with area-weighted normals pointing into each corner's octant (matching unlimited angle=0).
	smooth := sharedUnitCube()
	if err := smooth.GenerateNormals(true, math3d.DegToRad(100)); err != nil {
		t.Fatalf("GenerateNormals(100deg): %v", err)
	}
	if err := smooth.Validate(); err != nil {
		t.Fatalf("Validate(100deg): %v", err)
	}
	if len(smooth.Positions) != 8 || len(smooth.Indices) != 36 {
		t.Fatalf("100deg cube: verts=%d indices=%d, want 8 and 36", len(smooth.Positions), len(smooth.Indices))
	}
	unlimited := sharedUnitCube()
	if err := unlimited.GenerateNormals(true, 0); err != nil {
		t.Fatalf("GenerateNormals(0): %v", err)
	}
	if !slices.Equal(smooth.Normals, unlimited.Normals) {
		t.Fatalf("100deg cube normals differ from unlimited smooth normals:\n100deg: %v\nunlimited: %v", smooth.Normals, unlimited.Normals)
	}
	for i, p := range smooth.Positions {
		n := smooth.Normals[i]
		if !(math.Abs(float64(n.Len()-1)) <= 1e-5) {
			t.Errorf("smooth normal[%d] = %v is not unit length", i, n)
		}
		if !(n.X*p.X > 0) || !(n.Y*p.Y > 0) || !(n.Z*p.Z > 0) {
			t.Errorf("smooth normal[%d] at %v = %v does not blend all three incident faces", i, p, n)
		}
	}
}

func TestGenerateNormalsCreaseOnOctagonalPrism(t *testing.T) {
	// Regular octagonal prism: adjacent side faces are 45° apart; side-to-cap faces are 90° apart.
	buildPrism := func() render3d.Mesh {
		const sides = 8
		var m render3d.Mesh
		// Top and bottom rings plus cap centers.
		for s := range sides {
			ang := float64(s) * 2 * math.Pi / sides
			x, z := float32(math.Cos(ang)), float32(-math.Sin(ang))
			m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: 0, Z: z}) // bottom: 2*s
			m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: 1, Z: z}) // top: 2*s+1
		}
		botCenter := uint32(len(m.Positions))
		m.Positions = append(m.Positions, math3d.Vec3{Y: 0})
		topCenter := uint32(len(m.Positions))
		m.Positions = append(m.Positions, math3d.Vec3{Y: 1})
		for s := range sides {
			next := (s + 1) % sides
			b0, t0 := uint32(2*s), uint32(2*s+1)
			b1, t1 := uint32(2*next), uint32(2*next+1)
			// Side quad (CCW from outside).
			m.Indices = append(m.Indices, b0, b1, t1, b0, t1, t0)
			// Top cap (+Y).
			m.Indices = append(m.Indices, topCenter, t0, t1)
			// Bottom cap (-Y).
			m.Indices = append(m.Indices, botCenter, b1, b0)
		}
		return m
	}

	// 30° threshold: 45° sides stay faceted, 90° caps stay sharp (8*4 side verts + 8*2 cap ring verts + 2 centers = 50).
	faceted := buildPrism()
	if err := faceted.GenerateNormals(true, math3d.DegToRad(30)); err != nil {
		t.Fatalf("30deg prism: %v", err)
	}
	if len(faceted.Positions) != 50 {
		t.Fatalf("30deg octagonal prism verts = %d, want 50 (faceted sides + sharp caps)", len(faceted.Positions))
	}

	// 60° threshold: 45° sides weld smoothly (16 side verts), 90° caps stay sharp (16 cap ring verts + 2 centers = 34).
	round := buildPrism()
	if err := round.GenerateNormals(true, math3d.DegToRad(60)); err != nil {
		t.Fatalf("60deg prism: %v", err)
	}
	if len(round.Positions) != 34 {
		t.Fatalf("60deg octagonal prism verts = %d, want 34 (smooth sides + sharp caps)", len(round.Positions))
	}
	// Every side vertex normal must stay horizontal (|Y| < 1e-5) because 90° caps were excluded.
	sideCount, capCount := 0, 0
	for _, n := range round.Normals {
		if math.Abs(float64(n.Y)) > 0.999 {
			capCount++
		} else if math.Abs(float64(n.Y)) < 1e-5 {
			sideCount++
		} else {
			t.Errorf("60deg prism produced blended cap/side normal %v", n)
		}
	}
	if sideCount != 16 || capCount != 18 {
		t.Errorf("60deg prism side/cap verts = %d/%d, want 16/18", sideCount, capCount)
	}
}

func TestGenerateNormalsPreservesUVSeamsAndExtendedAttributes(t *testing.T) {
	// Two triangles meeting along a gentle 20° fold, with a UV seam along the shared edge.
	rad := float64(math3d.DegToRad(20))
	c, s := float32(math.Cos(rad)), float32(math.Sin(rad))
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, // tri 0 (UV seam U=0)
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: -c, Y: 0, Z: -s}, // tri 1 (UV seam U=1)
		},
		UVs:    []math3d.Vec2{{X: 0, Y: 0}, {X: 0.5, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0.5, Y: 0}},
		Colors: []core.Color{1, 2, 3, 4, 5, 6},
		LinearColors: []math3d.Vec4{
			{X: 0.001, W: 1}, {X: 0.002, W: 1}, {X: 0.003, W: 1},
			{X: 1.5, W: 0.5}, {X: 1.6, W: 0.5}, {X: 1.7, W: 0.5},
		},
		Tangents: []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: -1}, {X: 1, W: -1}, {X: 1, W: -1}},
		UV2s:     []math3d.Vec2{{X: 0.1, Y: 0.2}, {X: 0.3, Y: 0.4}, {X: 0.5, Y: 0.6}, {X: 0.7, Y: 0.8}, {X: 0.9, Y: 0.1}, {X: 0.2, Y: 0.3}},
	}
	if err := m.GenerateNormals(true, math3d.DegToRad(45)); err != nil {
		t.Fatalf("GenerateNormals smooth seam: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	// Seam vertices have different UVs so all 6 vertices stay distinct, yet the two copies at (0,0,0) and (0,1,0) must share identical smoothed normals.
	if len(m.Positions) != 6 {
		t.Fatalf("verts = %d, want 6 (UV seam preserved)", len(m.Positions))
	}
	v0a, v0b := m.Indices[0], m.Indices[3]
	if v0a == v0b {
		t.Fatal("UV seam vertices were merged")
	}
	if m.Normals[v0a] != m.Normals[v0b] {
		t.Fatalf("seam normals differ: %v vs %v", m.Normals[v0a], m.Normals[v0b])
	}
	if m.UVs[v0a].X != 0 || m.UVs[v0b].X != 1 {
		t.Fatalf("seam UVs = %v / %v, want U=0 and U=1", m.UVs[v0a], m.UVs[v0b])
	}
	if m.Colors[v0a] != 1 || m.Colors[v0b] != 4 || m.LinearColors[v0a].X != 0.001 || m.LinearColors[v0b].X != 1.5 || m.Tangents[v0a].W != 1 || m.Tangents[v0b].W != -1 || m.UV2s[v0a].X != 0.1 || m.UV2s[v0b].X != 0.7 {
		t.Fatal("extended attributes did not follow their seam vertices")
	}
}

func TestGenerateNormalsFlatUnsharesAndHandlesDegenerate(t *testing.T) {
	m := sharedUnitCube()
	if err := m.GenerateNormals(false, 0); err != nil {
		t.Fatalf("GenerateNormals flat: %v", err)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate flat: %v", err)
	}
	if len(m.Positions) != 36 || len(m.Indices) != 0 {
		t.Fatalf("flat cube: verts=%d indices=%d, want 36 and 0", len(m.Positions), len(m.Indices))
	}
	for tri := 0; tri < 12; tri++ {
		n0, n1, n2 := m.Normals[tri*3], m.Normals[tri*3+1], m.Normals[tri*3+2]
		if n0 != n1 || n1 != n2 {
			t.Fatalf("tri %d corners have differing normals %v, %v, %v", tri, n0, n1, n2)
		}
	}

	// Degenerate triangle falls back to +Y.
	deg := render3d.Mesh{Positions: []math3d.Vec3{{}, {}, {}}}
	if err := deg.GenerateNormals(false, 0); err != nil {
		t.Fatalf("GenerateNormals degenerate flat: %v", err)
	}
	for i, n := range deg.Normals {
		if n != (math3d.Vec3{Y: 1}) {
			t.Fatalf("degenerate flat normal[%d] = %v, want +Y", i, n)
		}
	}
}

func TestGenerateNormalsInvalidInputsAndDeterminism(t *testing.T) {
	var nilMesh *render3d.Mesh
	if err := nilMesh.GenerateNormals(true, 0); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("nil mesh error = %v, want ErrInvalidMesh", err)
	}
	for name, angle := range map[string]float32{
		"negative": -0.1,
		"nan":      float32(math.NaN()),
		"posInf":   float32(math.Inf(1)),
		"negInf":   float32(math.Inf(-1)),
	} {
		m := sharedUnitCube()
		if err := m.GenerateNormals(true, angle); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Errorf("%s angle (%v): error = %v, want ErrInvalidMesh", name, angle, err)
		}
	}

	a, b := sharedUnitCube(), sharedUnitCube()
	if err := a.GenerateNormals(true, math3d.DegToRad(30)); err != nil {
		t.Fatal(err)
	}
	if err := b.GenerateNormals(true, math3d.DegToRad(30)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Positions, b.Positions) || !slices.Equal(a.Normals, b.Normals) || !slices.Equal(a.Indices, b.Indices) {
		t.Fatal("GenerateNormals is not deterministic")
	}
}

func TestGenerateNormalsSliverDoesNotDoubleWeight(t *testing.T) {
	// Tri 0 is a sliver whose two corners near the origin quantize to the same 1e-5 cell (cross = (0, 0, 4e-6)).
	// Tri 1 has only one corner at the origin with the same cross-product magnitude (0, 4e-6, 0).
	// Deduplicating per-triangle entries at a welded cell gives a 45° average (0, 1/sqrt(2), 1/sqrt(2)) instead of weighting tri 0 twice.
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 4e-6, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, // tri 0: cross = (0, 0, 4e-6), 2 corners at origin cell
			{X: 0, Y: 0, Z: 0}, {X: 2e-3, Y: 0, Z: 0}, {X: 0, Y: 0, Z: -2e-3}, // tri 1: cross = (0, 4e-6, 0), 1 corner at origin cell
		},
	}
	if err := m.GenerateNormals(true, 0); err != nil {
		t.Fatalf("GenerateNormals: %v", err)
	}
	n := m.Normals[m.Indices[0]]
	want := float32(math.Sqrt2 / 2)
	if !(math.Abs(float64(n.Y-want)) <= 1e-4) || !(math.Abs(float64(n.Z-want)) <= 1e-4) {
		t.Fatalf("sliver-shared origin normal = %v, want ~(0, %.4f, %.4f)", n, want, want)
	}
}
