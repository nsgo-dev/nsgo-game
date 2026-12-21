package fog_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fog"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestFogMaskTemporalInterpolationExponentialAndLinear(t *testing.T) {
	t.Run("exponential_transitions", func(t *testing.T) {
		f := fog.New(6, 4, 16, 16)
		mask := fog.NewFogMask(f, fog.MaskOptions{
			FadeMode:  fog.FadeExponential,
			FadeSpeed: 4.0,
		})

		scout := f.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 1})
		f.Update()

		// Step slightly: cell (1,1) should be partially faded from Unseen (alpha 255) toward Visible (alpha 0).
		if !mask.Step(0.1) {
			t.Fatal("first Step should report change")
		}
		v1 := mask.VisibilityAt(blue, 1, 1)
		if !(v1 > 0.1 && v1 < 0.9) {
			t.Fatalf("after 0.1s visibility = %v, want strictly between 0.1 and 0.9", v1)
		}
		src1 := mask.ImageSource(blue)
		a1 := src1.Pixels.RGBAAt(1, 1).A
		if a1 == 0 || a1 == 255 {
			t.Fatalf("expected intermediate fog alpha during fade-in, got %d", a1)
		}
		// Unseen corner stays fully opaque.
		if got := src1.Pixels.RGBAAt(5, 3).A; got != 255 {
			t.Fatalf("unseen corner alpha = %d, want 255", got)
		}

		// Second step moves monotonically closer to Visible (alpha drops).
		mask.Step(0.1)
		v2 := mask.VisibilityAt(blue, 1, 1)
		src2 := mask.ImageSource(blue)
		if !(v2 > v1) || src2.Pixels.RGBAAt(1, 1).A >= a1 || src2.Version <= src1.Version {
			t.Fatalf("second Step did not progress monotonically: v %v->%v, alpha %d->%d, ver %d->%d",
				v1, v2, a1, src2.Pixels.RGBAAt(1, 1).A, src1.Version, src2.Version)
		}

		// Large finite dt snaps cleanly to settled target (0 alpha on visible cell).
		mask.Step(1000.0)
		if mask.VisibilityAt(blue, 1, 1) != 1 || mask.ImageSource(blue).Pixels.RGBAAt(1, 1).A != 0 {
			t.Fatalf("large dt did not snap to visible: vis=%v alpha=%d",
				mask.VisibilityAt(blue, 1, 1), mask.ImageSource(blue).Pixels.RGBAAt(1, 1).A)
		}
		// Once settled with no fog changes, Step returns false and does not bump texture version.
		settledVer := mask.ImageSource(blue).Version
		if mask.Step(0.5) {
			t.Fatal("settled mask should report no change")
		}
		if mask.ImageSource(blue).Version != settledVer {
			t.Fatal("settled mask bumped ImageSource.Version unnecessarily")
		}

		// Moving scout away transitions (1,1) smoothly from Visible (alpha 0) to Explored (alpha ~140).
		f.Move(scout, 4, 2)
		f.Update()
		mask.Step(0.1)
		midAlpha := mask.ImageSource(blue).Pixels.RGBAAt(1, 1).A
		if !(midAlpha > 0 && midAlpha < 140) {
			t.Fatalf("Visible->Explored mid-transition alpha = %d, want in (0, 140)", midAlpha)
		}
		mask.Step(1000.0)
		exploredAlpha := mask.ImageSource(blue).Pixels.RGBAAt(1, 1).A
		if absDiffU8(exploredAlpha, 140) > 1 {
			t.Fatalf("settled Explored alpha = %d, want ~140", exploredAlpha)
		}
	})

	t.Run("linear_mode_exact_rate", func(t *testing.T) {
		f := fog.New(3, 1, 16, 16)
		mask := fog.NewFogMask(f, fog.MaskOptions{
			FadeMode:  fog.FadeLinear,
			FadeSpeed: 2.0, // 0.5s full transition
		})
		f.AddSource(fog.Source{Team: blue, Col: 0, Row: 0, Radius: 0})
		f.Update()

		mask.Step(0.25)
		if got := mask.VisibilityAt(blue, 0, 0); math.Abs(float64(got-0.5)) > 1e-4 {
			t.Fatalf("linear fade after 0.25s at speed 2 = %v, want 0.5", got)
		}
		mask.Step(0.25)
		if got := mask.VisibilityAt(blue, 0, 0); got != 1.0 {
			t.Fatalf("linear fade after 0.50s = %v, want 1.0", got)
		}
	})
}

func TestFogMaskStepGuardsAndMultiTeamIsolation(t *testing.T) {
	f := fog.New(4, 4, 16, 16)
	f.AddSource(fog.Source{Team: blue, Col: 0, Row: 0, Radius: 1})
	f.AddSource(fog.Source{Team: red, Col: 3, Row: 3, Radius: 1})
	f.Update()

	mask := fog.NewFogMask(f, fog.MaskOptions{FadeSpeed: 5})
	// Guard non-positive, NaN, and Inf dt values.
	for _, dt := range []float64{0, -0.5, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if mask.Step(dt) {
			t.Fatalf("Step(%v) reported change, want false", dt)
		}
		if v := mask.VisibilityAt(blue, 0, 0); v != 0 || math.IsNaN(float64(v)) {
			t.Fatalf("Step(%v) corrupted visibility to %v", dt, v)
		}
	}

	// Huge finite dt snaps cleanly without overflow.
	if !mask.Step(1e300) {
		t.Fatal("Step(1e300) should snap")
	}
	if mask.VisibilityAt(blue, 0, 0) != 1 || mask.VisibilityAt(blue, 3, 3) != 0 {
		t.Fatal("blue team visibility leaked or failed to snap")
	}
	if mask.VisibilityAt(red, 3, 3) != 1 || mask.VisibilityAt(red, 0, 0) != 0 {
		t.Fatal("red team visibility leaked or failed to snap")
	}
	// Team 99 has no sources and gets a uniform opaque Unseen mask.
	unknown := mask.ImageSource(99)
	if unknown.Empty() || unknown.Pixels.RGBAAt(0, 0).A != 255 || unknown.Pixels.RGBAAt(3, 3).A != 255 {
		t.Fatalf("unknown team should receive opaque Unseen mask")
	}
}

func TestFogMaskFeatherBlurAndDrawSoft(t *testing.T) {
	f := fog.New(8, 4, 16, 16)
	f.Origin = core.Point{X: 16, Y: 8}
	// Left half visible (cols 0..3), right half unseen (cols 4..7).
	for r := range 4 {
		f.AddSource(fog.Source{Team: blue, Col: 1, Row: r, Radius: 2})
	}
	f.Update()

	mask := fog.NewFogMask(f, fog.MaskOptions{
		Scale:      4,
		BlurRadius: 3,
	})
	mask.Snap()

	src := mask.ImageSource(blue)
	if src.Empty() {
		t.Fatal("expected non-empty ImageSource")
	}
	mw, mh := mask.MaskSize()
	if mw != 32 || mh != 16 {
		t.Fatalf("MaskSize = %dx%d, want 32x16", mw, mh)
	}

	// Far interior visible pixel (x=2, y=8) stays transparent (alpha 0),
	// far interior unseen pixel (x=30, y=8) stays opaque (alpha 255),
	// and boundary pixels around col 3..4 (x=13..18) form a smooth feathered gradient.
	if a := src.Pixels.RGBAAt(2, 8).A; a != 0 {
		t.Fatalf("deep visible pixel alpha = %d, want 0", a)
	}
	if a := src.Pixels.RGBAAt(30, 8).A; a != 255 {
		t.Fatalf("deep unseen pixel alpha = %d, want 255", a)
	}
	foundFeathered := false
	for x := 10; x < 22; x++ {
		a := src.Pixels.RGBAAt(x, 8).A
		if a > 10 && a < 245 {
			foundFeathered = true
		}
		if x > 10 && a < src.Pixels.RGBAAt(x-1, 8).A {
			t.Fatalf("non-monotonic blur across visible->unseen edge at x=%d: %d < %d", x, a, src.Pixels.RGBAAt(x-1, 8).A)
		}
	}
	if !foundFeathered {
		t.Fatal("expected feathered intermediate alpha pixels across visible/unseen boundary")
	}

	// Verify DrawSoft renders aligned with Origin onto a canvas via gametest.RenderOps.
	bg := color.RGBA{R: 80, G: 160, B: 220, A: 255}
	var d core.Drawing
	f.DrawSoft(&d, blue, nil, mask)
	img := gametest.RenderOps(160, 80, &d, gametest.RenderOptions{Background: bg})

	// Pixel before Origin (4, 4) is untouched backdrop.
	if got := img.RGBAAt(4, 4); got != bg {
		t.Fatalf("outside-origin pixel = %+v, want backdrop %+v", got, bg)
	}
	// Deep visible tile (col 0, row 1 -> world center (16+8, 8+24) = (24, 32)) shows backdrop.
	if got := img.RGBAAt(24, 32); got != bg {
		t.Fatalf("visible tile pixel = %+v, want backdrop %+v", got, bg)
	}
	// Deep unseen tile (col 7, row 1 -> world center (16+120, 8+24) = (136, 32)) is solid black.
	if got := img.RGBAAt(136, 32); got != (color.RGBA{R: 0, G: 0, B: 0, A: 255}) {
		t.Fatalf("unseen tile pixel = %+v, want black", got)
	}

	// Off-screen camera culls DrawSoft completely.
	var culled core.Drawing
	f.DrawSoft(&culled, blue, &tilemap.Camera{X: -500, Y: -500, Width: 64, Height: 64}, mask)
	if len(culled.Ops) != 0 {
		t.Fatalf("off-screen camera emitted %d ops, want 0", len(culled.Ops))
	}

	// SetStyle updates colors without losing visibility state.
	mask.SetStyle(fog.Style{Unseen: core.RGB(0x204080), Explored: core.RGBA(0x204080, 0.5)})
	tinted := mask.ImageSource(blue).Pixels.RGBAAt(30, 8)
	if tinted != (color.RGBA{R: 0x20, G: 0x40, B: 0x80, A: 255}) {
		t.Fatalf("after SetStyle unseen pixel = %+v, want (32,64,128,255)", tinted)
	}
}

func TestFogMaskZeroSizeAndProjectedAndCaps(t *testing.T) {
	// Zero-size fog and nil safety.
	empty := fog.New(0, 0, 16, 16)
	mEmpty := fog.NewFogMask(empty, fog.MaskOptions{})
	if w, h := mEmpty.MaskSize(); w != 0 || h != 0 {
		t.Fatalf("empty mask size = %dx%d, want 0x0", w, h)
	}
	var d core.Drawing
	empty.DrawSoft(&d, blue, nil, mEmpty)
	empty.DrawSoft(&d, blue, nil, nil)
	if len(d.Ops) != 0 {
		t.Fatalf("empty/nil DrawSoft emitted %d ops", len(d.Ops))
	}

	// Projected hexagonal FogMask masks exterior silhouette pixels transparent.
	hexFog := fog.New(5, 5, 32, 36)
	hexFog.Orientation = tilemap.OrientationHexagonal
	hexFog.StaggerAxis = tilemap.StaggerY
	hexFog.StaggerIndex = tilemap.StaggerOdd
	hexFog.AddSource(fog.Source{Team: blue, Col: 2, Row: 2, Radius: 1})
	hexFog.Update()

	hexMask := fog.NewFogMask(hexFog, fog.MaskOptions{Scale: 4, BlurRadius: 1})
	hexMask.Snap()
	if hexMask.ImageSource(blue).Empty() {
		t.Fatal("hex FogMask produced empty ImageSource")
	}
	hexFog.DrawSoft(&d, blue, nil, hexMask)
	if len(d.Ops) == 0 {
		t.Fatal("hex DrawSoft emitted no ops")
	}

	// FadeMode.String coverage.
	if fog.FadeExponential.String() != "exponential" || fog.FadeLinear.String() != "linear" {
		t.Fatalf("unexpected FadeMode strings: %q, %q", fog.FadeExponential.String(), fog.FadeLinear.String())
	}
}
