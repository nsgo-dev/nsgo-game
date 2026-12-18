package csg_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"github.com/nsgo-dev/nsgo/core"
)

func TestParseShadingMode(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want csg.ShadingMode
		str  string
	}{
		{"", csg.ShadingAuto, "auto"},
		{"auto", csg.ShadingAuto, "auto"},
		{"flat", csg.ShadingFlat, "flat"},
		{"smooth", csg.ShadingSmooth, "smooth"},
	} {
		got, err := csg.ParseShadingMode(tc.in)
		if err != nil {
			t.Fatalf("ParseShadingMode(%q): %v", tc.in, err)
		}
		if got != tc.want || got.String() != tc.str {
			t.Fatalf("ParseShadingMode(%q) = %v (%q), want %v (%q)", tc.in, got, got.String(), tc.want, tc.str)
		}
	}
	if _, err := csg.ParseShadingMode("phong"); !errors.Is(err, csg.ErrInvalidInput) {
		t.Fatalf("ParseShadingMode(phong) error = %v, want ErrInvalidInput", err)
	}
}

func vaseSolid(t *testing.T) *csg.Solid {
	t.Helper()
	pts := []math3d.Vec2{
		{X: 0, Y: 0}, {X: 0.12, Y: 0}, {X: 0.16, Y: 0.05}, {X: 0.18, Y: 0.12},
		{X: 0.16, Y: 0.2}, {X: 0.1, Y: 0.28}, {X: 0.08, Y: 0.34}, {X: 0.1, Y: 0.4}, {X: 0, Y: 0.4},
	}
	s, err := csg.Polygon{
		Points:    pts,
		Mode:      csg.PolygonSpin,
		SpinSides: 48,
	}.Build()
	if err != nil {
		t.Fatalf("vase Build: %v", err)
	}
	return s
}

func octagonRodSolid(t *testing.T) *csg.Solid {
	t.Helper()
	pts := []math3d.Vec2{
		{X: 0.05, Y: 0}, {X: 0.0354, Y: 0.0354}, {X: 0, Y: 0.05}, {X: -0.0354, Y: 0.0354},
		{X: -0.05, Y: 0}, {X: -0.0354, Y: -0.0354}, {X: 0, Y: -0.05}, {X: 0.0354, Y: -0.0354},
	}
	s, err := csg.Polygon{
		Points: pts,
		Mode:   csg.PolygonDepth,
		Depth:  0.3,
	}.Build()
	if err != nil {
		t.Fatalf("rod Build: %v", err)
	}
	return s
}

type posKey3 struct{ x, y, z int64 }

func qPos3(p math3d.Vec3) posKey3 {
	const scale = 1e4
	return posKey3{
		x: int64(math.Round(float64(p.X) * scale)),
		y: int64(math.Round(float64(p.Y) * scale)),
		z: int64(math.Round(float64(p.Z) * scale)),
	}
}

func uniqueNormalsAt(res csg.Result, match func(math3d.Vec3) bool) map[posKey3][]math3d.Vec3 {
	out := make(map[posKey3][]math3d.Vec3)
	for i, p := range res.Mesh.Positions {
		if !match(p) {
			continue
		}
		k := qPos3(p)
		n := res.Mesh.Normals[i]
		found := false
		for _, existing := range out[k] {
			if existing.ApproxEqual(n, 1e-4) {
				found = true
				break
			}
		}
		if !found {
			out[k] = append(out[k], n)
		}
	}
	return out
}

func TestShadeVaseSmooth45RemovesBandsAndKeepsSharpCaps(t *testing.T) {
	base := vaseSolid(t).ToMesh()
	// Verify auto keeps bands (2 distinct normals at interior profile rings).
	autoInterior := uniqueNormalsAt(base, func(p math3d.Vec3) bool { return p.Y > 0.02 && p.Y < 0.38 })
	banded := 0
	for _, ns := range autoInterior {
		if len(ns) > 1 {
			banded++
		}
	}
	if banded == 0 {
		t.Fatal("expected auto vase to show profile bands before smooth shading")
	}

	smooth := base.Shade(csg.ShadingSmooth, 45)
	if err := smooth.Mesh.Validate(); err != nil {
		t.Fatalf("smooth vase Validate: %v", err)
	}
	if len(smooth.MaterialIDs) != len(base.MaterialIDs) {
		t.Fatalf("MaterialIDs len = %d, want %d", len(smooth.MaterialIDs), len(base.MaterialIDs))
	}

	// Interior profile rings must each have exactly ONE normal per position (no bands, even at the UV seam).
	smoothInterior := uniqueNormalsAt(smooth, func(p math3d.Vec3) bool { return p.Y > 0.02 && p.Y < 0.38 })
	if len(smoothInterior) == 0 {
		t.Fatal("no interior vase positions found")
	}
	for k, ns := range smoothInterior {
		if len(ns) != 1 {
			t.Fatalf("interior vase position %v has %d normals %v, want 1", k, len(ns), ns)
		}
	}

	// Base rim (Y=0, r≈0.12, ~51.3° crease) and top rim (Y=0.4, r≈0.10, ~108.4° crease) must stay sharp (2 normals: cap + side).
	for name, y := range map[string]float32{"base": 0, "top": 0.4} {
		rim := uniqueNormalsAt(smooth, func(p math3d.Vec3) bool {
			r := math.Hypot(float64(p.X), float64(p.Z))
			return math.Abs(float64(p.Y-y)) < 1e-3 && r > 0.05
		})
		if len(rim) != 48 {
			t.Fatalf("%s rim positions = %d, want 48", name, len(rim))
		}
		for k, ns := range rim {
			if len(ns) != 2 {
				t.Fatalf("%s rim position %v has %d normals %v, want 2 (sharp cap + side)", name, k, len(ns), ns)
			}
		}
	}
}

func TestShadeOctagonalRod60SmoothVs30Faceted(t *testing.T) {
	base := octagonRodSolid(t).ToMesh()
	// At default 30°, 45° side faces stay faceted (every rim corner has 3 distinct normals: cap + 2 side walls).
	at30 := base.Shade(csg.ShadingSmooth, 0)
	rim30 := uniqueNormalsAt(at30, func(p math3d.Vec3) bool { return math.Abs(float64(p.Z)) > 0.1 })
	if len(rim30) != 16 {
		t.Fatalf("30deg rod corners = %d, want 16", len(rim30))
	}
	for k, ns := range rim30 {
		if len(ns) != 3 {
			t.Fatalf("30deg rod corner %v has %d normals %v, want 3 (faceted)", k, len(ns), ns)
		}
	}

	// At 60°, 45° side faces merge into 1 smooth side normal while 90° caps stay sharp (2 distinct normals per rim corner).
	at60 := base.Shade(csg.ShadingSmooth, 60)
	rim60 := uniqueNormalsAt(at60, func(p math3d.Vec3) bool { return math.Abs(float64(p.Z)) > 0.1 })
	for k, ns := range rim60 {
		if len(ns) != 2 {
			t.Fatalf("60deg rod corner %v has %d normals %v, want 2 (smooth side + sharp cap)", k, len(ns), ns)
		}
		hasCap, hasSide := false, false
		for _, n := range ns {
			if math.Abs(float64(n.Z)) > 0.999 {
				hasCap = true
			} else if math.Abs(float64(n.Z)) < 1e-4 {
				hasSide = true
			}
		}
		if !hasCap || !hasSide {
			t.Fatalf("60deg rod corner %v normals = %v, want one cap (±Z) and one side (Z=0)", k, ns)
		}
	}
}

func TestShadeFlatSixSegmentCylinder(t *testing.T) {
	cyl, err := csg.Cylinder(1, 2, 6)
	if err != nil {
		t.Fatalf("Cylinder: %v", err)
	}
	base := cyl.ToMesh()
	flat := base.Shade(csg.ShadingFlat, 0)
	if err := flat.Mesh.Validate(); err != nil {
		t.Fatalf("flat Validate: %v", err)
	}
	triCount := len(base.Mesh.Indices) / 3
	if len(flat.Mesh.Positions) != triCount*3 || len(flat.Mesh.Indices) != triCount*3 {
		t.Fatalf("flat cylinder: verts=%d indices=%d, want %d unshared corners", len(flat.Mesh.Positions), len(flat.Mesh.Indices), triCount*3)
	}
	// Collect distinct horizontal side face normals: must be exactly 6 flat faces.
	var sideNormals []math3d.Vec3
	for ti := range triCount {
		i0, i1, i2 := flat.Mesh.Indices[ti*3], flat.Mesh.Indices[ti*3+1], flat.Mesh.Indices[ti*3+2]
		n0, n1, n2 := flat.Mesh.Normals[i0], flat.Mesh.Normals[i1], flat.Mesh.Normals[i2]
		if n0 != n1 || n1 != n2 {
			t.Fatalf("flat tri %d has non-uniform normals %v, %v, %v", ti, n0, n1, n2)
		}
		if math.Abs(float64(n0.Y)) < 0.5 {
			seen := false
			for _, s := range sideNormals {
				if s.ApproxEqual(n0, 1e-4) {
					seen = true
					break
				}
			}
			if !seen {
				sideNormals = append(sideNormals, n0)
			}
		}
	}
	if len(sideNormals) != 6 {
		t.Fatalf("flat 6-segment cylinder has %d distinct side normals, want 6", len(sideNormals))
	}
	if _, err := csg.EncodeGLB(flat, csg.GLBOptions{Name: "hex"}); err != nil {
		t.Fatalf("EncodeGLB(flat): %v", err)
	}
}

func TestShadeBooleanBoxMinusCylinder(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	box = box.WithMaterial(0)
	cyl, err := csg.Cylinder(0.5, 3, 24)
	if err != nil {
		t.Fatal(err)
	}
	cyl = cyl.WithMaterial(1)
	diff, err := box.Subtract(cyl)
	if err != nil {
		t.Fatalf("Subtract: %v", err)
	}
	base := diff.ToMesh()
	smooth := base.Shade(csg.ShadingSmooth, csg.DefaultSmoothAngle)
	if err := smooth.Mesh.Validate(); err != nil {
		t.Fatalf("smooth boolean Validate: %v", err)
	}
	if !slices.Equal(smooth.MaterialIDs, base.MaterialIDs) {
		t.Fatal("Shade altered MaterialIDs")
	}
	if subs := smooth.SubMeshes(); len(subs) != 2 {
		t.Fatalf("SubMeshes = %d, want 2 materials preserved", len(subs))
	}

	// Box outer corners (±1, ±1, ±1) must stay sharp (3 orthogonal normals).
	corners := uniqueNormalsAt(smooth, func(p math3d.Vec3) bool {
		return math.Abs(float64(p.X)) > 0.99 && math.Abs(float64(p.Y)) > 0.99 && math.Abs(float64(p.Z)) > 0.99
	})
	if len(corners) != 8 {
		t.Fatalf("box corners = %d, want 8", len(corners))
	}
	for k, ns := range corners {
		if len(ns) != 3 {
			t.Fatalf("box corner %v has %d normals %v, want 3 sharp faces", k, len(ns), ns)
		}
	}

	// Hole rim vertices (Y = ±1, on the cylinder's 24-vertex circle r ≈ 0.5): must stay sharp with 2 normals (box ±Y cap and smooth inward radial hole wall).
	rim := uniqueNormalsAt(smooth, func(p math3d.Vec3) bool {
		r := math.Hypot(float64(p.X), float64(p.Z))
		return math.Abs(float64(p.Y)) > 0.99 && math.Abs(r-0.5) < 1e-3
	})
	if len(rim) < 48 {
		t.Fatalf("hole rim positions = %d, want at least 48 (24 top + 24 bottom)", len(rim))
	}
	for k, ns := range rim {
		if len(ns) != 2 {
			t.Fatalf("hole rim position %v has %d normals %v, want 2 (sharp rim + smooth wall)", k, len(ns), ns)
		}
		hasCap, hasWall := false, false
		for _, n := range ns {
			if math.Abs(float64(n.Y)) > 0.999 {
				hasCap = true
			} else if math.Abs(float64(n.Y)) < 1e-3 {
				hasWall = true
			}
		}
		if !hasCap || !hasWall {
			t.Fatalf("hole rim position %v normals = %v, want one ±Y cap and one horizontal wall", k, ns)
		}
	}

	// Hole wall interior vertices (|Y| < 0.99, on the cylinder wall r ≈ 0.5): must each have 1 smooth inward radial normal.
	wall := uniqueNormalsAt(smooth, func(p math3d.Vec3) bool {
		r := math.Hypot(float64(p.X), float64(p.Z))
		return math.Abs(float64(p.Y)) < 0.99 && r < 0.55
	})
	for k, ns := range wall {
		if len(ns) != 1 {
			t.Fatalf("hole wall position %v has %d normals %v, want 1 smooth normal", k, len(ns), ns)
		}
		if math.Abs(float64(ns[0].Y)) > 1e-3 {
			t.Fatalf("hole wall position %v normal = %v, want horizontal inward radial", k, ns[0])
		}
	}
}

func TestShadeAutoByteIdenticalAndNonMutating(t *testing.T) {
	base := vaseSolid(t).ToMesh()
	glbBase, err := csg.EncodeGLB(base, csg.GLBOptions{Name: "vase"})
	if err != nil {
		t.Fatal(err)
	}
	auto := base.Shade(csg.ShadingAuto, 45)
	glbAuto, err := csg.EncodeGLB(auto, csg.GLBOptions{Name: "vase"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(glbBase, glbAuto) {
		t.Fatal("ShadingAuto changed GLB bytes")
	}

	// Verify Shade(smooth) does not mutate base.
	origNrm := slices.Clone(base.Mesh.Normals)
	_ = base.Shade(csg.ShadingSmooth, 45)
	if !slices.Equal(base.Mesh.Normals, origNrm) {
		t.Fatal("Shade mutated receiver mesh")
	}
}

func TestShadePreservesExtendedVertexAttributes(t *testing.T) {
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: 0, Z: -1}, {X: 1, Y: 0, Z: -1}, {X: 1, Y: 0, Z: 1}, {X: -1, Y: 0, Z: 1}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:       []math3d.Vec2{{X: 0}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Colors:    []core.Color{core.RGB(0xff0000), core.RGB(0x00ff00), core.RGB(0x0000ff), core.RGB(0xffffff)},
		Tangents:  []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: -1}, {Z: 1, W: 1}, {X: -1, W: -1}},
		UV2s:      []math3d.Vec2{{X: .1, Y: .2}, {X: .3, Y: .4}, {X: .5, Y: .6}, {X: .7, Y: .8}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	base := csg.Result{Mesh: mesh, MaterialIDs: []int{4, 9}}
	for _, mode := range []csg.ShadingMode{csg.ShadingFlat, csg.ShadingSmooth} {
		got := base.Shade(mode, 45)
		if err := got.Mesh.Validate(); err != nil {
			t.Fatalf("mode %s Validate: %v", mode, err)
		}
		if len(got.Mesh.Colors) != len(got.Mesh.Positions) || len(got.Mesh.Tangents) != len(got.Mesh.Positions) || len(got.Mesh.UV2s) != len(got.Mesh.Positions) {
			t.Fatalf("mode %s dropped extended attributes: positions=%d colors=%d tangents=%d uv2=%d", mode, len(got.Mesh.Positions), len(got.Mesh.Colors), len(got.Mesh.Tangents), len(got.Mesh.UV2s))
		}
		for corner, origIdx := range mesh.Indices {
			newIdx := got.Mesh.Indices[corner]
			if got.Mesh.Colors[newIdx] != mesh.Colors[origIdx] {
				t.Fatalf("mode %s corner %d color = %v, want %v", mode, corner, got.Mesh.Colors[newIdx], mesh.Colors[origIdx])
			}
			if got.Mesh.Tangents[newIdx] != mesh.Tangents[origIdx] {
				t.Fatalf("mode %s corner %d tangent = %v, want %v", mode, corner, got.Mesh.Tangents[newIdx], mesh.Tangents[origIdx])
			}
			if got.Mesh.UV2s[newIdx] != mesh.UV2s[origIdx] {
				t.Fatalf("mode %s corner %d UV2 = %v, want %v", mode, corner, got.Mesh.UV2s[newIdx], mesh.UV2s[origIdx])
			}
		}
	}
}

func TestShadeSmoothAngleEdgeCases(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	base := box.ToMesh()

	// Positive subnormal degrees must stay sharp rather than underflowing DegToRad to 0 (unlimited).
	subnormal := base.Shade(csg.ShadingSmooth, math.SmallestNonzeroFloat32)
	for k, ns := range uniqueNormalsAt(subnormal, func(math3d.Vec3) bool { return true }) {
		if len(ns) != 3 {
			t.Fatalf("subnormal angle corner %v has %d normals, want 3 sharp normals", k, len(ns))
		}
	}

	// Non-positive and non-finite angles fall back to DefaultSmoothAngle (30°), keeping 90° box corners sharp.
	for name, deg := range map[string]float32{
		"zero":     0,
		"negative": -45,
		"nan":      float32(math.NaN()),
		"posInf":   float32(math.Inf(1)),
		"negInf":   float32(math.Inf(-1)),
	} {
		res := base.Shade(csg.ShadingSmooth, deg)
		for k, ns := range uniqueNormalsAt(res, func(math3d.Vec3) bool { return true }) {
			if len(ns) != 3 {
				t.Fatalf("%s angle (%v) corner %v has %d normals, want 3 sharp normals", name, deg, k, len(ns))
			}
		}
	}

	// 180° and values > 180° (clamped) weld all 3 orthogonal faces at each box corner into 1 normal.
	for _, deg := range []float32{180, 270} {
		res := base.Shade(csg.ShadingSmooth, deg)
		corners := uniqueNormalsAt(res, func(math3d.Vec3) bool { return true })
		if len(corners) != 8 {
			t.Fatalf("angle %v corners = %d, want 8", deg, len(corners))
		}
		for k, ns := range corners {
			if len(ns) != 1 {
				t.Fatalf("angle %v corner %v has %d normals, want 1 smooth normal", deg, k, len(ns))
			}
		}
	}
}
