package scenemodel_test

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
)

// label3DSentence is longer than one world unit at an em of 0.25, and has no punctuation, so the glyph centers of one line stay well within half a line of each other.
const label3DSentence = "the quick brown fox jumps over the lazy dog"

// label3DPadEms is how far, in ems, each glyph quad reaches past the glyph's outline: scenemodel generates label fonts with a distance field spread of 8 atlas pixels at 64 pixels per em.
const label3DPadEms = 8.0 / 64

// labelLine is the extent, in the label's plane and world units, of one line's glyph quads.
type labelLine struct {
	x0, x1, y0, y1 float32
	cy             float32
}

// labelBox builds a scene holding one fixed-facing label3d with the given record fields and returns its Value and its quads, laid out without a camera.
func labelBox(t *testing.T, fields string) (*scenemodel.Label3D, []text.WorldQuad) {
	t.Helper()
	return labelBoxOn(t, "", fields)
}

func labelBoxOn(t *testing.T, transform, fields string) (*scenemodel.Label3D, []text.WorldQuad) {
	t.Helper()
	src := "version: 4\nname: Box\nlayers:\n  - name: level\n    objects:\n      - id: sign\n" + transform + "        label3d: {" + fields + "}\n"
	built := buildBillboardScene(t, src)
	if len(built.Labels3D) != 1 {
		t.Fatalf("built %d labels, want 1", len(built.Labels3D))
	}
	l := built.Labels3D[0]
	lab, ok := l.Value()
	if !ok {
		t.Fatal("Value reported no label")
	}
	quads := lab.AppendQuads(nil, nil)
	if len(quads) == 0 {
		t.Fatal("label laid out no glyphs")
	}
	return l, quads
}

// labelLines groups quads, which face +Z with the identity rotation, into lines from top to bottom: a new line starts where a glyph's center drops more than splitGap below the previous one's.
func labelLines(quads []text.WorldQuad, splitGap float32) []labelLine {
	type box struct{ x0, x1, y0, y1, cy float32 }
	boxes := make([]box, 0, len(quads))
	for _, q := range quads {
		cx, cy := -q.Size.X*q.Pivot.X, -q.Size.Y*q.Pivot.Y
		boxes = append(boxes, box{cx - q.Size.X/2, cx + q.Size.X/2, cy - q.Size.Y/2, cy + q.Size.Y/2, cy})
	}
	slices.SortStableFunc(boxes, func(a, b box) int {
		switch {
		case a.cy > b.cy:
			return -1
		case a.cy < b.cy:
			return 1
		}
		return 0
	})
	var lines []labelLine
	var prev float32
	for i, b := range boxes {
		if i == 0 || prev-b.cy > splitGap {
			lines = append(lines, labelLine{x0: b.x0, x1: b.x1, y0: b.y0, y1: b.y1})
		}
		ln := &lines[len(lines)-1]
		ln.x0, ln.x1 = min(ln.x0, b.x0), max(ln.x1, b.x1)
		ln.y0, ln.y1 = min(ln.y0, b.y0), max(ln.y1, b.y1)
		prev = b.cy
	}
	for i := range lines {
		lines[i].cy = (lines[i].y0 + lines[i].y1) / 2
	}
	return lines
}

func spread(vs []float32) float32 {
	return slices.Max(vs) - slices.Min(vs)
}

// TestLabel3DWrapsToWidthAndAligns checks that a label3d with width: 1 breaks a sentence longer than one world unit into several lines, each within the 1-unit box centered on the node, and places them as align asks: flush with the box's left or right edge, or centered on it.
func TestLabel3DWrapsToWidthAndAligns(t *testing.T) {
	const size = 0.25
	pad := float32(size * label3DPadEms)
	// bearing is the most a line's first or last glyph's side bearing sets its outline in from the box edge, and overhang the most a negative side bearing, as a j's, lets it reach past the edge.
	const bearing, overhang = 0.03, 0.02

	_, unbounded := labelBox(t, `text: "`+label3DSentence+`", size: 0.25`)
	if lines := labelLines(unbounded, size*0.6); len(lines) != 1 || !(lines[0].x1-lines[0].x0-2*pad >= 2) {
		t.Fatalf("label without width laid out %d lines, %+v, want one line over 2 units wide", len(lines), lines)
	}

	for _, align := range []string{"", "left", "center", "right"} {
		t.Run("align_"+align, func(t *testing.T) {
			fields := `text: "` + label3DSentence + `", size: 0.25, width: 1`
			if align != "" {
				fields += ", align: " + align
			}
			_, quads := labelBox(t, fields)
			if len(quads) != len(unbounded) {
				t.Fatalf("wrapped label has %d glyphs, want the %d of the unbounded one", len(quads), len(unbounded))
			}
			lines := labelLines(quads, size*0.6)
			if len(lines) < 3 {
				t.Fatalf("width 1 laid out %d lines, want the sentence on several", len(lines))
			}
			var lefts, rights, mids, widths []float32
			for i, ln := range lines {
				l, r := ln.x0+pad, ln.x1-pad
				if !(l >= -0.5-overhang) || !(r <= 0.5+overhang) {
					t.Errorf("line %d spans [%.3f, %.3f], want it within [-0.5, 0.5]", i, l, r)
				}
				lefts, rights, mids, widths = append(lefts, l), append(rights, r), append(mids, (l+r)/2), append(widths, r-l)
			}
			if !(spread(widths) >= 0.1) {
				t.Fatalf("line widths %v are too alike to tell the alignments apart", widths)
			}
			switch align {
			case "left":
				for i, l := range lefts {
					if !(l <= -0.5+bearing) {
						t.Errorf("left-aligned line %d starts at %.3f, want it at the box's left edge -0.5", i, l)
					}
				}
			case "right":
				for i, r := range rights {
					if !(r >= 0.5-bearing) {
						t.Errorf("right-aligned line %d ends at %.3f, want it at the box's right edge 0.5", i, r)
					}
				}
			default:
				for i, m := range mids {
					if !(m >= -bearing) || !(m <= bearing) {
						t.Errorf("centered line %d has its middle at %.3f, want it on the node at 0", i, m)
					}
				}
			}
		})
	}
}

// TestLabel3DWidthFollowsNodeScale checks that width, like size, is in the node's units: a node scaled 2 along X wraps the same text to a box 2 world units wide.
func TestLabel3DWidthFollowsNodeScale(t *testing.T) {
	const size = 0.25
	pad := float32(size * label3DPadEms)
	fields := `text: "` + label3DSentence + `", size: 0.25, width: 1`
	_, narrow := labelBox(t, fields)
	_, wide := labelBoxOn(t, "        scaleX: 2\n", fields)
	nl, wl := labelLines(narrow, size*0.6), labelLines(wide, size*0.6)
	if len(wl) >= len(nl) {
		t.Fatalf("scaleX 2 laid out %d lines, want fewer than the %d at scale 1", len(wl), len(nl))
	}
	var widest float32
	for i, ln := range wl {
		l, r := ln.x0+pad, ln.x1-pad
		if !(l >= -1-0.02) || !(r <= 1+0.02) {
			t.Errorf("line %d spans [%.3f, %.3f], want it within [-1, 1]", i, l, r)
		}
		widest = max(widest, r-l)
	}
	if !(widest > 1) {
		t.Errorf("widest line at scaleX 2 is %.3f units, want it past the unscaled 1-unit box", widest)
	}
}

// TestLabel3DFitShrinksIntoBox checks that fit: shrink scales a string too long for its width and height down uniformly until it stays inside the box, and leaves a string that already fits at size.
func TestLabel3DFitShrinksIntoBox(t *testing.T) {
	const size = 0.25
	pad := float32(size * label3DPadEms)
	long := strings.Repeat(label3DSentence+" ", 2)

	_, unfit := labelBox(t, `text: "`+long+`", size: 0.25, width: 1`)
	ul := labelLines(unfit, size*0.6)
	if top, bottom := ul[0].y1-pad, ul[len(ul)-1].y0+pad; !(top-bottom > 0.4) {
		t.Fatalf("unfitted text is %.3f units tall, want it taller than the 0.4-unit box", top-bottom)
	}

	l, fit := labelBox(t, `text: "`+long+`", size: 0.25, width: 1, height: 0.4, fit: shrink`)
	if len(fit) != len(unfit) {
		t.Fatalf("fitted label has %d glyphs, want %d", len(fit), len(unfit))
	}
	ratio := fit[0].Size.Y / unfit[0].Size.Y
	if !(ratio < 0.9) || !(ratio >= 0.1-1e-4) {
		t.Fatalf("fit scaled the glyphs by %.3f, want them shrunk, to no less than 0.1", ratio)
	}
	for i := range fit {
		if r := fit[i].Size.Y / unfit[i].Size.Y; !(math.Abs(float64(r-ratio)) <= 1e-3) || !(math.Abs(float64(fit[i].Size.X/unfit[i].Size.X-ratio)) <= 1e-3) {
			t.Fatalf("glyph %d scaled by %.4f x %.4f, want every glyph scaled uniformly by %.4f", i, fit[i].Size.X/unfit[i].Size.X, r, ratio)
		}
	}
	fpad := pad * ratio
	for i, q := range fit {
		cx, cy := -q.Size.X*q.Pivot.X, -q.Size.Y*q.Pivot.Y
		x0, x1 := cx-q.Size.X/2+fpad, cx+q.Size.X/2-fpad
		y0, y1 := cy-q.Size.Y/2+fpad, cy+q.Size.Y/2-fpad
		if !(x0 >= -0.5-0.005) || !(x1 <= 0.5+0.005) || !(y0 >= -0.2-0.005) || !(y1 <= 0.2+0.005) {
			t.Errorf("glyph %d covers [%.3f, %.3f] x [%.3f, %.3f], want it inside the 1 x 0.4 box centered on the node", i, x0, x1, y0, y1)
		}
	}
	if lab, _ := l.Value(); !lab.Options.FitToBox || lab.Options.MaxWidth != 1 || lab.Options.MaxHeight != 0.4 {
		t.Errorf("fitted Value options = %+v, want FitToBox in a 1 x 0.4 box", lab.Options)
	}

	_, short := labelBox(t, `text: "Hi", size: 0.25, width: 1`)
	_, shortFit := labelBox(t, `text: "Hi", size: 0.25, width: 1, height: 0.4, fit: shrink`)
	if !slices.Equal(short, shortFit) {
		t.Errorf("short text with fit: shrink = %+v, want it at size as without fit %+v", shortFit, short)
	}

	// A height alone shrinks the unwrapped lines to it.
	_, tall := labelBox(t, `text: "A\nB\nC\nD", size: 0.25`)
	_, squat := labelBox(t, `text: "A\nB\nC\nD", size: 0.25, height: 0.4, fit: shrink`)
	if !(squat[0].Size.Y < tall[0].Size.Y*0.9) {
		t.Errorf("four lines in a 0.4-unit height kept glyph height %.3f, want it shrunk from %.3f", squat[0].Size.Y, tall[0].Size.Y)
	}
}

// TestLabel3DLineSpacingMultipliesLineHeight checks that lineSpacing multiplies the distance between consecutive lines, and that 1 lays the lines out as an omitted lineSpacing does.
func TestLabel3DLineSpacingMultipliesLineHeight(t *testing.T) {
	const size = 0.25
	gap := func(fields string) float32 {
		t.Helper()
		_, quads := labelBox(t, `text: "H\nH", size: 0.25`+fields)
		if len(quads) != 2 {
			t.Fatalf("laid out %d glyphs, want 2", len(quads))
		}
		return -quads[0].Size.Y*quads[0].Pivot.Y - -quads[1].Size.Y*quads[1].Pivot.Y
	}
	base := gap("")
	if !(base > size) {
		t.Fatalf("line gap %.3f, want more than the em %.2f", base, size)
	}
	if one := gap(", lineSpacing: 1"); one != base {
		t.Errorf("lineSpacing 1 gap = %v, want the default %v", one, base)
	}
	if double := gap(", lineSpacing: 2"); !(math.Abs(float64(double-2*base)) <= 1e-4) {
		t.Errorf("lineSpacing 2 gap = %.4f, want twice the default %.4f", double, 2*base)
	}
	if tight := gap(", lineSpacing: 0.5"); !(math.Abs(float64(tight-base/2)) <= 1e-4) {
		t.Errorf("lineSpacing 0.5 gap = %.4f, want half the default %.4f", tight, base/2)
	}
}

// TestLabel3DDefaultBoxFieldsRenderUnchanged checks that spelling out the defaults (align: center, fit: none, lineSpacing: 1) renders byte for byte as a label that omits them, and that neither asks render3d for a box.
func TestLabel3DDefaultBoxFieldsRenderUnchanged(t *testing.T) {
	const head = "version: 4\nname: Defaults\nlayers:\n  - name: level\n    objects:\n      - id: sign\n"
	bare := buildBillboardScene(t, head+"        label3d: {text: \"Two\\nlines\", size: 0.8, outline: '#202020'}\n")
	explicit := buildBillboardScene(t, head+"        label3d: {text: \"Two\\nlines\", size: 0.8, outline: '#202020', align: center, fit: none, lineSpacing: 1}\n")
	lab, _ := bare.Labels3D[0].Value()
	if o := lab.Options; o.Align != text.AlignCenter || o.MaxWidth != 0 || o.MaxHeight != 0 || o.FitToBox || o.LineSpacing != 0 {
		t.Errorf("bare label options = %+v, want centered, unbounded, unfitted lines at the font's spacing", o)
	}
	a, b := renderBillboards(t, bare, 0), renderBillboards(t, explicit, 0)
	if !bytes.Equal(a.Pix, b.Pix) {
		t.Errorf("label with explicit default box fields differs from the bare label in %d pixels", countChanged(a, b))
	}
}
