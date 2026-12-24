package fog_test

import (
	"encoding/json"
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
		if got := mask.VisibilityAt(blue, 0, 0); !(math.Abs(float64(got-0.5)) <= 1e-4) {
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

	// DrawSoft ignores a FogMask attached to a different Fog receiver.
	f1 := fog.New(4, 4, 16, 16)
	f2 := fog.New(4, 4, 16, 16)
	m2 := fog.NewFogMask(f2, fog.MaskOptions{})
	m2.Snap()
	var mismatch core.Drawing
	f1.DrawSoft(&mismatch, blue, nil, m2)
	if len(mismatch.Ops) != 0 {
		t.Fatalf("mismatched DrawSoft emitted %d ops, want 0", len(mismatch.Ops))
	}
}

func TestFogMaskProjectedAlignmentDefaultScale(t *testing.T) {
	configs := []struct {
		name        string
		w, h        int
		tw, th      float32
		orientation tilemap.Orientation
		axis        tilemap.StaggerAxis
		index       tilemap.StaggerIndex
		hexSide     float32
	}{
		{"iso_5x5", 5, 5, 48, 24, tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 0},
		{"iso_20x4_nonsquare", 20, 4, 32, 16, tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 0},
		{"staggered_y_odd", 6, 5, 48, 24, tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerOdd, 0},
		{"staggered_x_even", 6, 5, 48, 24, tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerEven, 0},
		{"hex_pointy_odd", 6, 5, 32, 36, tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 18},
		{"hex_flat_even", 6, 5, 36, 32, tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 18},
	}

	bg := color.RGBA{R: 120, G: 200, B: 140, A: 255}
	for _, tc := range configs {
		t.Run(tc.name, func(t *testing.T) {
			m := tilemap.New(tc.w, tc.h, tc.tw, tc.th)
			m.Orientation = tc.orientation
			m.StaggerAxis = tc.axis
			m.StaggerIndex = tc.index
			m.HexSideLength = tc.hexSide

			f := fog.NewFromTilemap(m, 0)
			scout := f.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 1})
			f.Update()
			f.Move(scout, tc.w/2, tc.h/2)
			f.Update()

			// Default Scale: 0, BlurRadius: 0 — verify every single tile center renders accurately.
			mask := fog.NewFogMask(f, fog.MaskOptions{})
			mask.Snap()

			wb := m.WorldBounds()
			const pad = 8
			rw := int(math.Ceil(float64(wb.Size.Width))) + pad*2
			rh := int(math.Ceil(float64(wb.Size.Height))) + pad*2
			tx := float32(pad) - float32(wb.Origin.X)
			ty := float32(pad) - float32(wb.Origin.Y)

			var d core.Drawing
			d.Save()
			d.Translate(tx, ty)
			f.DrawSoft(&d, blue, nil, mask)
			d.Restore()

			img := gametest.RenderOps(rw, rh, &d, gametest.RenderOptions{Background: bg})
			for row := range tc.h {
				for col := range tc.w {
					center := m.TileToWorld(col, row)
					px := int(math.Floor(float64(center.X) + float64(tx)))
					py := int(math.Floor(float64(center.Y) + float64(ty)))
					got := img.RGBAAt(px, py)
					switch f.State(blue, col, row) {
					case fog.Visible:
						if got != bg {
							t.Fatalf("%s visible (%d,%d) pixel (%d,%d) = %+v, want backdrop %+v", tc.name, col, row, px, py, got, bg)
						}
					case fog.Explored:
						// Default Explored is 0.55 black over bg -> G ~ 200 * 0.45 = 90.
						if got.G < 65 || got.G > 115 {
							t.Fatalf("%s explored (%d,%d) pixel (%d,%d) = %+v, want dimmed backdrop", tc.name, col, row, px, py, got)
						}
					case fog.Unseen:
						if got != (color.RGBA{R: 0, G: 0, B: 0, A: 255}) {
							t.Fatalf("%s unseen (%d,%d) pixel (%d,%d) = %+v, want opaque black", tc.name, col, row, px, py, got)
						}
					}
				}
			}
			// Exterior corner pixel outside the projected silhouette must remain untouched backdrop.
			if got := img.RGBAAt(1, 1); got != bg {
				t.Fatalf("%s exterior corner = %+v, want backdrop %+v", tc.name, got, bg)
			}
		})
	}
}

func TestFogMaskUnmarshalResizeAndProjectionMutation(t *testing.T) {
	// 1. FogMask created on a 0x0 Fog, then UnmarshalJSON loads an 8x8 Fog in place.
	fZero := fog.New(0, 0, 16, 16)
	mZero := fog.NewFogMask(fZero, fog.MaskOptions{FadeSpeed: 10})
	if w, h := mZero.MaskSize(); w != 0 || h != 0 {
		t.Fatalf("initial 0x0 mask size = %dx%d, want 0x0", w, h)
	}

	src8 := fog.New(8, 8, 16, 16)
	src8.AddSource(fog.Source{Team: blue, Col: 3, Row: 3, Radius: 2})
	src8.Update()
	raw8, err := json.Marshal(src8)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw8, fZero); err != nil {
		t.Fatal(err)
	}
	if w, h := mZero.MaskSize(); w != 8 || h != 8 {
		t.Fatalf("after 0x0->8x8 UnmarshalJSON, MaskSize = %dx%d, want 8x8", w, h)
	}
	mZero.Snap()
	if mZero.VisibilityAt(blue, 3, 3) != 1 || mZero.ImageSource(blue).Pixels.RGBAAt(3, 3).A != 0 {
		t.Fatal("0x0->8x8 resized mask failed to Snap visible cell")
	}

	// 2. FogMask created on a 4x4 Fog, stepped & settled, then UnmarshalJSON loads a 12x12 Fog in place.
	fSmall := fog.New(4, 4, 16, 16)
	fSmall.AddSource(fog.Source{Team: blue, Col: 1, Row: 1, Radius: 1})
	fSmall.Update()
	mSmall := fog.NewFogMask(fSmall, fog.MaskOptions{FadeSpeed: 10})
	mSmall.Snap()

	src12 := fog.New(12, 12, 16, 16)
	src12.AddSource(fog.Source{Team: blue, Col: 10, Row: 10, Radius: 1})
	src12.Update()
	raw12, err := json.Marshal(src12)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw12, fSmall); err != nil {
		t.Fatal(err)
	}
	if !mSmall.Step(10.0) {
		t.Fatal("Step after 4x4->12x12 UnmarshalJSON should report change")
	}
	if mSmall.VisibilityAt(blue, 10, 10) != 1 || mSmall.ExploredAt(blue, 10, 10) != 1 {
		t.Fatal("4x4->12x12 resized mask lost visibility at (10,10)")
	}
	if w, h := mSmall.MaskSize(); w != 12 || h != 12 {
		t.Fatalf("4x4->12x12 MaskSize = %dx%d, want 12x12", w, h)
	}

	// 3. Mutating Fog's exported projection fields after FogMask is settled invalidates and re-bakes both team and unseen masks.
	fMut := fog.New(5, 5, 32, 16)
	fMut.AddSource(fog.Source{Team: blue, Col: 2, Row: 2, Radius: 1})
	fMut.Update()
	mMut := fog.NewFogMask(fMut, fog.MaskOptions{})
	mMut.Snap()
	verBefore := mMut.ImageSource(blue).Version
	unseenBefore := mMut.ImageSource(red).Version

	fMut.Orientation = tilemap.OrientationIsometric
	mw, mh := mMut.MaskSize()
	if mw != 20 || mh != 20 {
		t.Fatalf("after switching to isometric, MaskSize = %dx%d, want 20x20", mw, mh)
	}
	// Settled team and unseen team both re-bake automatically with the new silhouette!
	srcAfter := mMut.ImageSource(blue)
	unseenAfter := mMut.ImageSource(red)
	if srcAfter.Version == verBefore || unseenAfter.Version == unseenBefore {
		t.Fatal("projection mutation did not invalidate cached team/unseen textures")
	}
	// Exterior corner (0,0) of isometric diamond silhouette must now be transparent (alpha 0) on both baked & unseen!
	if srcAfter.Pixels.RGBAAt(0, 0).A != 0 || unseenAfter.Pixels.RGBAAt(0, 0).A != 0 {
		t.Fatalf("isometric exterior corner alphas = (%d, %d), want (0, 0)",
			srcAfter.Pixels.RGBAAt(0, 0).A, unseenAfter.Pixels.RGBAAt(0, 0).A)
	}
}
