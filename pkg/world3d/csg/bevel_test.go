package csg_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func TestPolygonBevelWatertightAndVolume(t *testing.T) {
	square := []math3d.Vec2{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}}
	concaveL := []math3d.Vec2{{X: 0, Y: 0}, {X: 3, Y: 0}, {X: 3, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 3}, {X: 0, Y: 3}}
	hole := []math3d.Vec2{{X: -0.4, Y: -0.4}, {X: 0.4, Y: -0.4}, {X: 0.4, Y: 0.4}, {X: -0.4, Y: 0.4}}

	cases := []struct {
		name      string
		poly      csg.Polygon
		wantEuler int
	}{
		{
			name: "square chamfer",
			poly: csg.Polygon{
				Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
				BevelThickness: 0.2, BevelSize: 0.2, BevelSegments: 1,
			},
			wantEuler: 2,
		},
		{
			name: "square rounded",
			poly: csg.Polygon{
				Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
				BevelThickness: 0.2, BevelSize: 0.2, BevelSegments: 4,
			},
			wantEuler: 2,
		},
		{
			name: "square inset offset",
			poly: csg.Polygon{
				Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
				BevelThickness: 0.15, BevelSize: 0.15, BevelSegments: 3, BevelOffset: -0.15,
			},
			wantEuler: 2,
		},
		{
			name: "square positive offset",
			poly: csg.Polygon{
				Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
				BevelThickness: 0.15, BevelSize: 0.15, BevelSegments: 3, BevelOffset: 0.1,
			},
			wantEuler: 2,
		},
		{
			name: "concave L rounded",
			poly: csg.Polygon{
				Points: concaveL, Mode: csg.PolygonDepth, Depth: 0.8,
				BevelThickness: 0.1, BevelSize: 0.1, BevelSegments: 3,
			},
			wantEuler: 2,
		},
		{
			name: "square with hole beveled",
			poly: csg.Polygon{
				Points: square, Holes: [][]math3d.Vec2{hole}, Mode: csg.PolygonDepth, Depth: 1.0,
				BevelThickness: 0.1, BevelSize: 0.1, BevelSegments: 3,
			},
			wantEuler: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := tc.poly.Build()
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			res := s.ToMesh()
			assertValidMesh(t, res)
			if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != tc.wantEuler {
				t.Errorf("euler=%d boundary=%d nonManifold=%d, want %d/0/0", euler, boundary, nonManifold, tc.wantEuler)
			}
			if !(s.Volume() > 0) || !(res.Volume() > 0) {
				t.Errorf("volumes solid=%v mesh=%v, want > 0", s.Volume(), res.Volume())
			}
			// Z bounds match ±(Depth/2 + BevelThickness).
			b := res.Mesh.Bounds()
			wantHalfZ := tc.poly.Depth*0.5 + tc.poly.BevelThickness
			if !(math.Abs(float64(b.Max.Z-wantHalfZ)) <= 1e-4) || !(math.Abs(float64(b.Min.Z+wantHalfZ)) <= 1e-4) {
				t.Errorf("Z bounds = [%v, %v], want [%v, %v]", b.Min.Z, b.Max.Z, -wantHalfZ, wantHalfZ)
			}
		})
	}
}

func TestPolygonBevelBooleanAndDeterminism(t *testing.T) {
	square := []math3d.Vec2{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}}
	beveled, err := csg.Polygon{
		Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
		BevelThickness: 0.15, BevelSize: 0.15, BevelSegments: 2,
	}.Build()
	if err != nil {
		t.Fatal(err)
	}
	cutter, err := csg.Cylinder(0.3, 3.0, 12)
	if err != nil {
		t.Fatal(err)
	}
	cutter = cutter.Transform(math3d.RotateX(math.Pi / 2))
	diff, err := csg.Apply(csg.OpSubtract, beveled, cutter)
	if err != nil {
		t.Fatalf("Apply subtract: %v", err)
	}
	res := diff.ToMesh()
	assertValidMesh(t, res)
	if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("boolean euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}

	// Deterministic GLB bytes.
	var first []byte
	for i := range 3 {
		s, err := csg.Polygon{
			Points: square, Mode: csg.PolygonDepth, Depth: 1.0,
			BevelThickness: 0.15, BevelSize: 0.15, BevelSegments: 3,
		}.Build()
		if err != nil {
			t.Fatal(err)
		}
		glb, err := csg.EncodeGLB(s.ToMesh(), csg.GLBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = glb
		} else if !bytes.Equal(glb, first) {
			t.Fatalf("run %d GLB differs from run 0", i)
		}
	}
}

func TestPolygonBevelInvalidInputs(t *testing.T) {
	square := []math3d.Vec2{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}}
	hole := []math3d.Vec2{{X: -0.3, Y: -0.3}, {X: 0.3, Y: -0.3}, {X: 0.3, Y: 0.3}, {X: -0.3, Y: 0.3}}
	nan := float32(math.NaN())

	cases := []struct {
		name string
		poly csg.Polygon
	}{
		{"negative thickness", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: -0.1, BevelSize: 0.1}},
		{"negative size", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1, BevelSize: -0.1}},
		{"NaN offset", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1, BevelSize: 0.1, BevelOffset: nan}},
		{"negative segments", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1, BevelSize: 0.1, BevelSegments: -1}},
		{"only thickness", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1}},
		{"only size", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelSize: 0.1}},
		{"offset without bevel", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelOffset: 0.1}},
		{"spin mode with bevel", csg.Polygon{Points: []math3d.Vec2{{X: 1, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 1}, {X: 1, Y: 1}}, Mode: csg.PolygonSpin, BevelThickness: 0.1, BevelSize: 0.1}},
		{"inset collapses polygon", csg.Polygon{Points: square, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1, BevelSize: 0.1, BevelOffset: -1.5}},
		{"expansion collapses hole", csg.Polygon{Points: square, Holes: [][]math3d.Vec2{hole}, Mode: csg.PolygonDepth, Depth: 1, BevelThickness: 0.1, BevelSize: 0.4}},
	}
	for _, tc := range cases {
		if _, err := tc.poly.Build(); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", tc.name, err)
		}
	}
}

func TestTextBevelWatertight(t *testing.T) {
	f := csg.DefaultFont()
	cases := []struct {
		name      string
		text      csg.Text
		wantEuler int
	}{
		{
			name: "solid glyph H chamfer",
			text: csg.Text{
				Text: "H", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.03, BevelSize: 0.02, BevelSegments: 1,
			},
			wantEuler: 2,
		},
		{
			name: "holed glyph O rounded",
			text: csg.Text{
				Text: "O", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.03, BevelSize: 0.02, BevelSegments: 3,
			},
			wantEuler: 0,
		},
		{
			name: "double-holed glyph B beveled",
			text: csg.Text{
				Text: "B", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.02, BevelSize: 0.015, BevelSegments: 2,
			},
			wantEuler: -2,
		},
		{
			name: "word NSGO beveled",
			text: csg.Text{
				Text: "NSGO", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.025, BevelSize: 0.015, BevelSegments: 2,
			},
			// N(2) + S(2) + G(2) + O(0) = 6.
			wantEuler: 6,
		},
		{
			name: "inset bevel offset",
			text: csg.Text{
				Text: "L", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.02, BevelSize: 0.02, BevelSegments: 2, BevelOffset: -0.02,
			},
			wantEuler: 2,
		},
		{
			name: "curved and sharp glyphs AMW80",
			text: csg.Text{
				Text: "AMW80", Font: f, Size: 2, Depth: 0.4,
				BevelThickness: 0.02, BevelSize: 0.01, BevelSegments: 2,
			},
			// A(0) + M(2) + W(2) + 8(-2) + 0(-2, slashed zero in Go Regular) = 0.
			wantEuler: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := tc.text.Build()
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			res := s.ToMesh()
			assertValidMesh(t, res)
			if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != tc.wantEuler {
				t.Errorf("euler=%d boundary=%d nonManifold=%d, want %d/0/0", euler, boundary, nonManifold, tc.wantEuler)
			}
			if !(s.Volume() > 0) || !(res.Volume() > 0) {
				t.Errorf("volumes solid=%v mesh=%v, want > 0", s.Volume(), res.Volume())
			}
		})
	}
}

func TestTextBevelInvalidInputs(t *testing.T) {
	f := csg.DefaultFont()
	cases := []struct {
		name string
		text csg.Text
	}{
		{"negative thickness", csg.Text{Text: "A", Font: f, Size: 1, Depth: 0.2, BevelThickness: -0.01, BevelSize: 0.01}},
		{"only size", csg.Text{Text: "A", Font: f, Size: 1, Depth: 0.2, BevelSize: 0.01}},
		{"excessive bevel collapses glyph hole", csg.Text{Text: "O", Font: f, Size: 1, Depth: 0.2, BevelThickness: 0.05, BevelSize: 0.5}},
		{"excessive negative offset collapses stem", csg.Text{Text: "I", Font: f, Size: 1, Depth: 0.2, BevelThickness: 0.02, BevelSize: 0.02, BevelOffset: -0.3}},
	}
	for _, tc := range cases {
		if _, err := tc.text.Build(); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", tc.name, err)
		}
	}
}

func TestBevelReviewRegressions(t *testing.T) {
	// 1. Off-origin beveled polygon with hole and non-zero BevelOffset stays watertight in float64.
	const ox, oy = float32(1000), float32(1000)
	farOuter := []math3d.Vec2{
		{X: ox - 2, Y: oy - 2}, {X: ox + 2, Y: oy - 2},
		{X: ox + 2, Y: oy + 2}, {X: ox - 2, Y: oy + 2},
	}
	farHole := []math3d.Vec2{
		{X: ox - 0.5, Y: oy - 0.5}, {X: ox + 0.5, Y: oy - 0.5},
		{X: ox + 0.5, Y: oy + 0.5}, {X: ox - 0.5, Y: oy + 0.5},
	}
	farSolid, err := csg.Polygon{
		Points: farOuter, Holes: [][]math3d.Vec2{farHole}, Mode: csg.PolygonDepth, Depth: 1.0,
		BevelThickness: 0.12, BevelSize: 0.12, BevelSegments: 3, BevelOffset: 0.05,
	}.Build()
	if err != nil {
		t.Fatalf("off-origin beveled polygon with hole: %v", err)
	}
	farRes := farSolid.ToMesh()
	assertValidMesh(t, farRes)
	if _, _, _, euler, boundary, nonManifold := meshTopology(farRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("off-origin beveled polygon with hole: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}

	// 2. Acute / spike corner hitting bevelMiterLimit stays watertight.
	spike := []math3d.Vec2{{X: 0, Y: 0}, {X: 4, Y: 0.1}, {X: 0, Y: 0.2}, {X: -1, Y: 0.1}}
	spikeSolid, err := csg.Polygon{
		Points: spike, Mode: csg.PolygonDepth, Depth: 0.5,
		BevelThickness: 0.02, BevelSize: 0.02, BevelSegments: 2,
	}.Build()
	if err != nil {
		t.Fatalf("acute spike beveled polygon: %v", err)
	}
	spikeRes := spikeSolid.ToMesh()
	assertValidMesh(t, spikeRes)
	if _, _, _, euler, boundary, nonManifold := meshTopology(spikeRes.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
		t.Errorf("acute spike beveled polygon: euler=%d boundary=%d nonManifold=%d, want 2/0/0", euler, boundary, nonManifold)
	}

	// 3. CSG OpUnion and OpIntersection on beveled Text stay watertight.
	f := csg.DefaultFont()
	beveledText, err := csg.Text{
		Text: "H", Font: f, Size: 2, Depth: 0.4,
		BevelThickness: 0.025, BevelSize: 0.015, BevelSegments: 2,
	}.Build()
	if err != nil {
		t.Fatalf("beveled text H: %v", err)
	}
	bar, err := csg.Box(math3d.Vec3{X: 3, Y: 0.4, Z: 0.8})
	if err != nil {
		t.Fatal(err)
	}
	bar = bar.Transform(math3d.Translate(math3d.Vec3{X: 0.7, Y: 0.7, Z: 0}))
	for _, op := range []csg.Op{csg.OpUnion, csg.OpIntersection} {
		out, err := csg.Apply(op, beveledText, bar)
		if err != nil {
			t.Fatalf("beveled text %v: %v", op, err)
		}
		res := out.ToMesh()
		assertValidMesh(t, res)
		if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler <= 0 {
			t.Errorf("beveled text %v: euler=%d boundary=%d nonManifold=%d, want >0/0/0", op, euler, boundary, nonManifold)
		}
	}
}
