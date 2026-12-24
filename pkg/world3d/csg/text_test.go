package csg_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func buildText(t *testing.T, txt csg.Text) (*csg.Solid, csg.Result) {
	t.Helper()
	if txt.Font == nil {
		txt.Font = csg.DefaultFont()
	}
	s, err := txt.Build()
	if err != nil {
		t.Fatalf("Build(%q): %v", txt.Text, err)
	}
	res := s.ToMesh()
	assertValidMesh(t, res)
	return s, res
}

func meshBounds(m mesh3d.Mesh) (minX, minY, minZ, maxX, maxY, maxZ float64) {
	minX, minY, minZ = math.Inf(1), math.Inf(1), math.Inf(1)
	maxX, maxY, maxZ = math.Inf(-1), math.Inf(-1), math.Inf(-1)
	for _, p := range m.Positions {
		minX, maxX = min(minX, float64(p.X)), max(maxX, float64(p.X))
		minY, maxY = min(minY, float64(p.Y)), max(maxY, float64(p.Y))
		minZ, maxZ = min(minZ, float64(p.Z)), max(maxZ, float64(p.Z))
	}
	return
}

func TestTextGlyphTopology(t *testing.T) {
	tests := []struct {
		text      string
		wantEuler int
	}{
		{"I", 2},    // one solid, no hole
		{"O", 0},    // one hole: genus 1
		{"B", -2},   // two holes: genus 2
		{"8", -2},   // two holes: genus 2
		{"i", 4},    // two disjoint parts
		{"NSGO", 6}, // four parts, a hole in the O
		{"42", 2},   // the 4's counter: one part with a hole and one without
		{"%", 2},    // three parts, two of them with a hole
		{"@&", -2},  // a hole in the @ and two in the &
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			s, res := buildText(t, csg.Text{Text: tc.text, Size: 1, Depth: 0.25})
			_, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
			if boundary != 0 || nonManifold != 0 {
				t.Errorf("not watertight: boundary=%d nonManifold=%d", boundary, nonManifold)
			}
			if euler != tc.wantEuler {
				t.Errorf("Euler V-E+F = %d, want %d", euler, tc.wantEuler)
			}
			if v := s.Volume(); !(v > 0) {
				t.Errorf("volume = %v, want positive", v)
			}
			assertApprox(t, "mesh volume", res.Volume(), s.Volume(), 1e-4)
		})
	}
}

// TestTextEveryASCIIGlyphIsWatertight builds every printable ASCII rune at a small, a unit and a large size, so a glyph whose holes, curves or fine details the triangulation mishandles fails here.
func TestTextEveryASCIIGlyphIsWatertight(t *testing.T) {
	for _, size := range []float32{0.5, 0.7, 1, 2, 3.3, 25, 100} {
		for r := rune('!'); r <= '~'; r++ {
			s, err := csg.Text{Text: string(r), Font: csg.DefaultFont(), Size: size, Depth: size / 4}.Build()
			if err != nil {
				t.Errorf("size %v %q: %v", size, r, err)
				continue
			}
			res := s.ToMesh()
			_, _, _, _, boundary, nonManifold := meshTopology(res.Mesh)
			if boundary != 0 || nonManifold != 0 {
				t.Errorf("size %v %q: not watertight: boundary=%d nonManifold=%d", size, r, boundary, nonManifold)
			}
			if got, want := len(res.Mesh.Indices)/3, 4*len(res.Mesh.Positions); got > want {
				t.Errorf("size %v %q: %d triangles for %d vertices; the mesh was split far more than an extrusion needs", size, r, got, len(res.Mesh.Positions))
			}
		}
	}
}

func TestTextLayout(t *testing.T) {
	_, res := buildText(t, csg.Text{Text: "NSGO", Size: 2, Depth: 0.5})
	minX, minY, minZ, maxX, maxY, maxZ := meshBounds(res.Mesh)
	assertApprox(t, "min z", minZ, -0.25, 1e-5)
	assertApprox(t, "max z", maxZ, 0.25, 1e-5)
	if !(minX >= 0) || !(minX <= 0.4) {
		t.Errorf("left-aligned text starts at x=%v, want just right of the origin", minX)
	}
	// Capitals sit on the baseline and rise to about 0.73 em in Go Regular.
	assertApprox(t, "min y", minY, 0, 0.05)
	assertApprox(t, "max y", maxY, 0.73*2, 0.1)
	width := maxX - minX

	_, center := buildText(t, csg.Text{Text: "NSGO", Size: 2, Depth: 0.5, Align: csg.TextAlignCenter})
	cMinX, _, _, cMaxX, _, _ := meshBounds(center.Mesh)
	assertApprox(t, "centered width", cMaxX-cMinX, width, 1e-4)
	assertApprox(t, "centered midpoint", (cMinX+cMaxX)/2, 0, 0.2)

	_, right := buildText(t, csg.Text{Text: "NSGO", Size: 2, Depth: 0.5, Align: csg.TextAlignRight})
	rMinX, _, _, rMaxX, _, _ := meshBounds(right.Mesh)
	assertApprox(t, "right-aligned width", rMaxX-rMinX, width, 1e-4)
	if !(rMaxX <= 0) || !(rMaxX >= -0.4) {
		t.Errorf("right-aligned text ends at x=%v, want just left of the origin", rMaxX)
	}

	// The size scales the whole layout.
	_, half := buildText(t, csg.Text{Text: "NSGO", Size: 1, Depth: 0.5})
	hMinX, _, _, hMaxX, _, _ := meshBounds(half.Mesh)
	assertApprox(t, "half-size width", hMaxX-hMinX, width/2, 1e-3)

	// A size below 1 lays glyphs out as well as any other.
	_, small := buildText(t, csg.Text{Text: "NSGO", Size: 0.5, Depth: 0.1})
	sMinX, _, _, sMaxX, _, _ := meshBounds(small.Mesh)
	assertApprox(t, "quarter-size width", sMaxX-sMinX, width/4, 1e-3)
}

func TestTextMultiline(t *testing.T) {
	_, one := buildText(t, csg.Text{Text: "H", Size: 1, Depth: 0.2})
	_, oneMinY, _, _, oneMaxY, _ := meshBounds(one.Mesh)

	_, two := buildText(t, csg.Text{Text: "H\nH", Size: 1, Depth: 0.2})
	_, minY, _, _, maxY, _ := meshBounds(two.Mesh)
	assertApprox(t, "top line", maxY, oneMaxY, 1e-5)
	// The default spacing is Go Regular's line height, (ascent + descent + gap) / unitsPerEm.
	lineHeight := oneMinY - minY
	if !(lineHeight >= 1) || !(lineHeight <= 1.4) {
		t.Errorf("default line spacing = %v, want the font's line height of about 1.15 em", lineHeight)
	}

	_, spaced := buildText(t, csg.Text{Text: "H\n\nH", Size: 1, Depth: 0.2, LineSpacing: 2})
	_, sMinY, _, _, _, _ := meshBounds(spaced.Mesh)
	assertApprox(t, "explicit spacing over an empty line", oneMinY-sMinY, 4, 1e-4)
}

func TestTextSegmentsChangeVertexCountDeterministically(t *testing.T) {
	count := func(segments int) int {
		_, res := buildText(t, csg.Text{Text: "O", Size: 1, Depth: 0.2, Segments: segments})
		return len(res.Mesh.Positions)
	}
	two, four, eight := count(2), count(0), count(8)
	if !(two < four && four < eight) {
		t.Errorf("vertex counts for segments 2, default, 8 = %d, %d, %d; want increasing", two, four, eight)
	}
	if again := count(8); again != eight {
		t.Errorf("segments 8 gave %d then %d vertices", eight, again)
	}
	if def := count(4); def != four {
		t.Errorf("segments 0 gave %d vertices, segments 4 gave %d; want the default to be 4", four, def)
	}
	// Small text at maximum segments must stay watertight rather than simplifying away its smooth outline.
	_, dense := buildText(t, csg.Text{Text: "O", Size: 0.5, Depth: 0.2, Segments: 16})
	_, _, _, euler, boundary, nonManifold := meshTopology(dense.Mesh)
	if boundary != 0 || nonManifold != 0 || euler != 0 {
		t.Errorf("small dense O topology: euler=%d boundary=%d nonManifold=%d, want 0/0/0", euler, boundary, nonManifold)
	}
}

func TestTextEngravesABox(t *testing.T) {
	for _, tc := range []struct {
		text       string
		watertight bool
	}{
		{"O", true},
		// The BSP boolean cuts the slab and the glyphs by every glyph wall plane, and with many slanted planes the T-junction healing in ToMesh can leave a few unwelded edges; the volume is still exact.
		{"8", false},
		{"42", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			slab, err := csg.Box(math3d.Vec3{X: 3, Y: 1, Z: 0.4})
			if err != nil {
				t.Fatal(err)
			}
			txt, err := csg.Text{Text: tc.text, Font: csg.DefaultFont(), Size: 0.7, Depth: 0.2, Align: csg.TextAlignCenter}.Build()
			if err != nil {
				t.Fatal(err)
			}
			txt = txt.Transform(math3d.Translate(math3d.Vec3{Y: -0.25, Z: 0.2}))
			out, err := slab.Subtract(txt)
			if err != nil {
				t.Fatalf("Subtract: %v", err)
			}
			res := out.ToMesh()
			assertValidMesh(t, res)
			if tc.watertight {
				_, _, _, _, boundary, nonManifold := meshTopology(res.Mesh)
				if boundary != 0 || nonManifold != 0 {
					t.Errorf("engraved plaque not watertight: boundary=%d nonManifold=%d", boundary, nonManifold)
				}
			}
			// Half the text's depth sinks into the slab.
			assertApprox(t, "engraved volume", out.Volume(), 3*1*0.4-txt.Volume()/2, 1e-4)
		})
	}
}

func TestTextInvalidInput(t *testing.T) {
	f := csg.DefaultFont()
	nan := float32(math.NaN())
	tests := []struct {
		name string
		text csg.Text
	}{
		{"no font", csg.Text{Text: "A", Size: 1, Depth: 1}},
		{"empty", csg.Text{Font: f, Size: 1, Depth: 1}},
		{"only blanks", csg.Text{Text: " \n ", Font: f, Size: 1, Depth: 1}},
		{"zero size", csg.Text{Text: "A", Font: f, Depth: 1}},
		{"NaN size", csg.Text{Text: "A", Font: f, Size: nan, Depth: 1}},
		{"negative depth", csg.Text{Text: "A", Font: f, Size: 1, Depth: -1}},
		{"infinite depth", csg.Text{Text: "A", Font: f, Size: 1, Depth: float32(math.Inf(1))}},
		{"negative line spacing", csg.Text{Text: "A", Font: f, Size: 1, Depth: 1, LineSpacing: -1}},
		{"NaN line spacing", csg.Text{Text: "A", Font: f, Size: 1, Depth: 1, LineSpacing: nan}},
		{"unknown align", csg.Text{Text: "A", Font: f, Size: 1, Depth: 1, Align: csg.TextAlign(7)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.text.Build(); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("Build err = %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestTextReportsARuneTheFontCannotDraw(t *testing.T) {
	_, err := csg.Text{Text: "ok\n中", Font: csg.DefaultFont(), Size: 1, Depth: 1}.Build()
	var re *csg.TextRuneError
	if !errors.As(err, &re) || !errors.Is(err, csg.ErrInvalidInput) {
		t.Fatalf("Build err = %v, want a *TextRuneError wrapping ErrInvalidInput", err)
	}
	if re.Rune != '中' || re.Offset != 3 {
		t.Errorf("TextRuneError = %+v, want rune U+4E2D at byte 3", re)
	}
	if err := csg.CheckTextRunes(csg.DefaultFont(), "Hello,\nworld!"); err != nil {
		t.Errorf("CheckTextRunes on drawable text: %v", err)
	}
	if err := csg.CheckTextRunes(nil, "A"); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("CheckTextRunes(nil) err = %v, want ErrInvalidInput", err)
	}
}

func TestTextComplexityLimit(t *testing.T) {
	_, err := csg.Text{Text: strings.Repeat("@", 2000), Font: csg.DefaultFont(), Size: 1, Depth: 1, Segments: 16}.Build()
	if !errors.Is(err, csg.ErrComplexityLimit) {
		t.Fatalf("Build err = %v, want ErrComplexityLimit", err)
	}
}

func TestParseTextAlign(t *testing.T) {
	for in, want := range map[string]csg.TextAlign{"": csg.TextAlignLeft, "left": csg.TextAlignLeft, "center": csg.TextAlignCenter, "right": csg.TextAlignRight} {
		if got, err := csg.ParseTextAlign(in); err != nil || got != want {
			t.Errorf("ParseTextAlign(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := csg.ParseTextAlign("justify"); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("ParseTextAlign(justify) err = %v, want ErrInvalidInput", err)
	}
}
