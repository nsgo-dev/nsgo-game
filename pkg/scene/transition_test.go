package scene_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var (
	sceneShaderProbeOnce sync.Once
	sceneShaderProbeOK   bool
	sceneShaderProbeErr  error
)

// supportsWindowlessCanvasShaders probes whether nsgotest.Render executes Kage DrawShader ops on this OS.
// Workaround for https://github.com/nsgo-dev/nsgo/issues/3447: macOS executes DrawShader in nsgotest.Render,
// while Linux/Windows windowless rendering leaves canvas shaders unset.
func supportsWindowlessCanvasShaders(t *testing.T) bool {
	t.Helper()
	sceneShaderProbeOnce.Do(func() {
		prog, err := core.CompileShader(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	return vec4(1, 0, 0, 1)
}
`)
		if err != nil {
			if errors.Is(err, errors.ErrUnsupported) {
				return
			}
			sceneShaderProbeErr = err
			return
		}
		d := core.NewDrawing(nil)
		d.DrawShader(prog.Paint(nil), 0, 0, 4, 4)
		img, err := nsgotest.Render(d, core.Size{Width: 4, Height: 4}, 1)
		if err != nil {
			if !errors.Is(err, nsgotest.ErrNoPlayer) {
				sceneShaderProbeErr = err
			}
			return
		}
		c := img.RGBAAt(2, 2)
		sceneShaderProbeOK = c.R > 200 && c.A > 200
	})
	if sceneShaderProbeErr != nil {
		t.Fatalf("probe windowless canvas shader support: %v", sceneShaderProbeErr)
	}
	if !sceneShaderProbeOK && runtime.GOOS == "darwin" {
		if _, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 { return vec4(1) }
`); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatal("nsgotest.Render failed to execute DrawShader on macOS")
		}
	}
	return sceneShaderProbeOK
}

func renderTransitionDrawing(t *testing.T, d *core.Drawing, w, h int) *image.RGBA {
	t.Helper()
	img, err := nsgotest.Render(d, core.Size{Width: core.Points(w), Height: core.Points(h)}, 1)
	if err == nil {
		return img
	}
	if !errors.Is(err, nsgotest.ErrNoPlayer) {
		t.Fatalf("nsgotest.Render: %v", err)
	}
	soft, sErr := softraster.RenderRGBA(d, w, h, 0)
	if sErr != nil {
		t.Fatalf("softraster.RenderRGBA: %v", sErr)
	}
	return soft
}

func assertPixelNear(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, tol uint8, label string) {
	t.Helper()
	got := img.RGBAAt(x, y)
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol || diff(got.A, want.A) > tol {
		t.Errorf("%s at (%d,%d) = %v, want %v (tol %d)", label, x, y, got, want, tol)
	}
}

func solidDraw(c core.Color, w, h float32) func(*core.Drawing) {
	return func(d *core.Drawing) {
		d.SetFillColor(c).FillRect(0, 0, w, h)
	}
}

func markedDraw(bg, marker core.Color, w, h, mx, my, mw, mh float32) func(*core.Drawing) {
	return func(d *core.Drawing) {
		d.SetFillColor(bg).FillRect(0, 0, w, h)
		d.SetFillColor(marker).FillRect(mx, my, mw, mh)
	}
}

func TestSlideTransitionPixels(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	yellow := color.RGBA{R: 255, G: 255, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	cyan := color.RGBA{R: 0, G: 255, B: 255, A: 255}

	// Old scene has a yellow marker at top-left (2..8, 2..8) and another at bottom-right (30..36, 12..18).
	drawOld := func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
		d.SetFillColor(core.RGB(0xffff00)).FillRect(2, 2, 6, 6)
		d.SetFillColor(core.RGB(0xffff00)).FillRect(30, 12, 6, 6)
	}
	// New scene has cyan markers at top-left (2..8, 2..8) and bottom-right (30..36, 12..18)
	// so every direction verifies both stationary old and shifted new markers.
	drawNew := func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, w, h)
		d.SetFillColor(core.RGB(0x00ffff)).FillRect(2, 2, 6, 6)
		d.SetFillColor(core.RGB(0x00ffff)).FillRect(30, 12, 6, 6)
	}
	size := core.Size{Width: w, Height: h}

	cases := []struct {
		name               string
		dir                scene.Direction
		oldStayX, oldStayY int
		oldStayCol         color.RGBA
		newMarkX, newMarkY int
		newBgX, newBgY     int
	}{
		// At p=0.5 on 40x20:
		// DirectionLeft: old stationary; new translated (+20, 0), cyan top-left marker moves to (22..28, 2..8).
		{"left", scene.DirectionLeft, 5, 5, yellow, 25, 5, 35, 15},
		// DirectionRight: old stationary; new translated (-20, 0), cyan bottom-right marker moves to (10..16, 12..18).
		{"right", scene.DirectionRight, 33, 15, yellow, 13, 15, 5, 5},
		// DirectionUp: old stationary; new translated (0, +10), cyan top-left marker moves to (2..8, 12..18).
		{"up", scene.DirectionUp, 5, 5, yellow, 5, 15, 35, 15},
		// DirectionDown: old stationary; new translated (0, -10), cyan bottom-right marker moves to (30..36, 2..8).
		{"down", scene.DirectionDown, 33, 15, yellow, 33, 5, 5, 5},
		// Unknown direction defaults to DirectionLeft.
		{"unknown_defaults_left", scene.Direction(99), 5, 5, yellow, 25, 5, 35, 15},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := scene.Slide(200*time.Millisecond, tc.dir)

			// p = 0: 100% old.
			d0 := core.NewDrawing(nil)
			tr.Draw(d0, size, 0, drawOld, drawNew)
			img0 := renderTransitionDrawing(t, d0, w, h)
			assertPixelNear(t, img0, 5, 5, yellow, 2, "p=0 old marker")
			assertPixelNear(t, img0, 20, 10, red, 2, "p=0 old bg")

			// p = 0.5: old stationary, new slides in.
			dMid := core.NewDrawing(nil)
			tr.Draw(dMid, size, 0.5, drawOld, drawNew)
			for _, pair := range []struct {
				label string
				img   *image.RGBA
			}{
				{"native", renderTransitionDrawing(t, dMid, w, h)},
				{"softraster", func() *image.RGBA { img, _ := softraster.Rasterize(dMid, w, h, 0); return img }()},
			} {
				assertPixelNear(t, pair.img, tc.oldStayX, tc.oldStayY, tc.oldStayCol, 2, pair.label+" old stationary")
				assertPixelNear(t, pair.img, tc.newMarkX, tc.newMarkY, cyan, 2, pair.label+" new shifted marker")
				assertPixelNear(t, pair.img, tc.newBgX, tc.newBgY, blue, 2, pair.label+" new region")
			}

			// p = 1: 100% new.
			d1 := core.NewDrawing(nil)
			tr.Draw(d1, size, 1, drawOld, drawNew)
			img1 := renderTransitionDrawing(t, d1, w, h)
			assertPixelNear(t, img1, 5, 5, cyan, 2, "p=1 new marker")
			assertPixelNear(t, img1, 20, 10, blue, 2, "p=1 new bg")
		})
	}
}

func TestPushTransitionPixels(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	yellow := color.RGBA{R: 255, G: 255, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	cyan := color.RGBA{R: 0, G: 255, B: 255, A: 255}

	// Old scene: red with yellow marker centered at (17..23, 7..13).
	drawOld := markedDraw(core.RGB(0xff0000), core.RGB(0xffff00), w, h, 17, 7, 6, 6)
	// New scene: blue with cyan marker centered at (17..23, 7..13).
	drawNew := markedDraw(core.RGB(0x0000ff), core.RGB(0x00ffff), w, h, 17, 7, 6, 6)
	size := core.Size{Width: w, Height: h}

	cases := []struct {
		name                 string
		dir                  scene.Direction
		oldBgX, oldBgY       int
		oldShiftX, oldShiftY int
		newBgX, newBgY       int
		newShiftX, newShiftY int
	}{
		// At p=0.25 on 40x20:
		// Left: old shifted (-10, 0) -> center marker at (7..13, 7..13), new shifted (+30, 0) -> covers x=[30,40).
		{"left", scene.DirectionLeft, 25, 10, 10, 10, 35, 10, 35, 10},
		// Right: old shifted (+10, 0) -> center marker at (27..33, 7..13), new shifted (-30, 0) -> covers x=[0,10).
		{"right", scene.DirectionRight, 15, 10, 30, 10, 5, 10, 5, 10},
		// Up: old shifted (0, -5) -> center marker at (17..23, 2..8), new shifted (0, +15) -> covers y=[15,20).
		{"up", scene.DirectionUp, 5, 10, 20, 5, 20, 17, 20, 17},
		// Down: old shifted (0, +5) -> center marker at (17..23, 12..18), new shifted (0, -15) -> covers y=[0,5).
		{"down", scene.DirectionDown, 5, 10, 20, 15, 20, 2, 20, 2},
		// Unknown direction defaults to DirectionLeft.
		{"unknown_defaults_left", scene.Direction(99), 25, 10, 10, 10, 35, 10, 35, 10},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := scene.Push(200*time.Millisecond, tc.dir)

			// p = 0: 100% old.
			d0 := core.NewDrawing(nil)
			tr.Draw(d0, size, 0, drawOld, drawNew)
			img0 := renderTransitionDrawing(t, d0, w, h)
			assertPixelNear(t, img0, 20, 10, yellow, 2, "p=0 old center")

			// p = 0.25: BOTH scenes shift simultaneously with zero transparent seam.
			d25 := core.NewDrawing(nil)
			tr.Draw(d25, size, 0.25, drawOld, drawNew)
			for _, pair := range []struct {
				label string
				img   *image.RGBA
			}{
				{"native", renderTransitionDrawing(t, d25, w, h)},
				{"softraster", func() *image.RGBA { img, _ := softraster.Rasterize(d25, w, h, 0); return img }()},
			} {
				assertPixelNear(t, pair.img, tc.oldShiftX, tc.oldShiftY, yellow, 2, pair.label+" shifted old marker")
				assertPixelNear(t, pair.img, tc.oldBgX, tc.oldBgY, red, 2, pair.label+" old bg")
				assertPixelNear(t, pair.img, tc.newBgX, tc.newBgY, blue, 2, pair.label+" new bg")
				for y := range h {
					for x := range w {
						if a := pair.img.RGBAAt(x, y).A; a != 255 {
							t.Fatalf("%s Push seam/gap at (%d,%d): alpha=%d, want 255", pair.label, x, y, a)
						}
					}
				}
			}

			// p = 1: 100% new.
			d1 := core.NewDrawing(nil)
			tr.Draw(d1, size, 1, drawOld, drawNew)
			img1 := renderTransitionDrawing(t, d1, w, h)
			assertPixelNear(t, img1, 20, 10, cyan, 2, "p=1 new center")
			assertPixelNear(t, img1, 5, 5, blue, 2, "p=1 new bg")
		})
	}
}

func TestIrisTransitionPixels(t *testing.T) {
	const w, h = 48, 48
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	drawOld := solidDraw(core.RGB(0xff0000), w, h)
	drawNew := solidDraw(core.RGB(0x0000ff), w, h)
	size := core.Size{Width: w, Height: h}

	t.Run("out_normalized_center", func(t *testing.T) {
		tr := scene.Iris(200*time.Millisecond, core.Point{X: 0.5, Y: 0.5}, true)

		d0 := core.NewDrawing(nil)
		tr.Draw(d0, size, 0, drawOld, drawNew)
		img0 := renderTransitionDrawing(t, d0, w, h)
		assertPixelNear(t, img0, 24, 24, red, 2, "p=0 center")
		assertPixelNear(t, img0, 0, 0, red, 2, "p=0 corner")

		// At p=0.5: maxR = hypot(24,24)+1 ≈ 34.94, r ≈ 17.47.
		// Center (24,24) dist=0 < r -> blue.
		// Diagonal (10,10) dist=hypot(14,14)=19.8 > r -> red (proves circular clip, not 35x35 square!).
		// Cardinal (24,10) dist=14 < r -> blue!
		// Farthest corner (0,0) dist=33.9 > r -> red!
		dMid := core.NewDrawing(nil)
		tr.Draw(dMid, size, 0.5, drawOld, drawNew)
		imgMid := renderTransitionDrawing(t, dMid, w, h)
		assertPixelNear(t, imgMid, 24, 24, blue, 2, "p=0.5 center inside circle")
		assertPixelNear(t, imgMid, 24, 10, blue, 2, "p=0.5 cardinal inside circle")
		assertPixelNear(t, imgMid, 10, 10, red, 2, "p=0.5 diagonal outside circle (circular, not square)")
		assertPixelNear(t, imgMid, 0, 0, red, 2, "p=0.5 corner outside circle")
		for y := range h {
			for x := range w {
				if a := imgMid.RGBAAt(x, y).A; a != 255 {
					t.Fatalf("Iris out seam at (%d,%d): alpha=%d", x, y, a)
				}
			}
		}

		// p=0.999 must cover farthest corners too.
		dNear1 := core.NewDrawing(nil)
		tr.Draw(dNear1, size, 0.999, drawOld, drawNew)
		imgNear1 := renderTransitionDrawing(t, dNear1, w, h)
		assertPixelNear(t, imgNear1, 0, 0, blue, 2, "p=0.999 top-left corner")
		assertPixelNear(t, imgNear1, w-1, h-1, blue, 2, "p=0.999 bottom-right corner")

		d1 := core.NewDrawing(nil)
		tr.Draw(d1, size, 1, drawOld, drawNew)
		img1 := renderTransitionDrawing(t, d1, w, h)
		assertPixelNear(t, img1, 0, 0, blue, 2, "p=1 corner")
		assertPixelNear(t, img1, 24, 24, blue, 2, "p=1 center")
	})

	t.Run("in_screen_space_center", func(t *testing.T) {
		// Screen-space center near top-left (10, 10); farthest corner is (48, 48).
		tr := scene.Iris(200*time.Millisecond, core.Point{X: 10, Y: 10}, false)

		d0 := core.NewDrawing(nil)
		tr.Draw(d0, size, 0, drawOld, drawNew)
		img0 := renderTransitionDrawing(t, d0, w, h)
		assertPixelNear(t, img0, 47, 47, red, 2, "p=0 farthest corner")

		// At p=0.5: closing inward toward (10, 10).
		// Center (10,10) stays old (red); farthest corner (46,46) is now new (blue).
		dMid := core.NewDrawing(nil)
		tr.Draw(dMid, size, 0.5, drawOld, drawNew)
		imgMid := renderTransitionDrawing(t, dMid, w, h)
		assertPixelNear(t, imgMid, 10, 10, red, 2, "p=0.5 center remains old")
		assertPixelNear(t, imgMid, 46, 46, blue, 2, "p=0.5 farthest corner revealed as new")

		d1 := core.NewDrawing(nil)
		tr.Draw(d1, size, 1, drawOld, drawNew)
		img1 := renderTransitionDrawing(t, d1, w, h)
		assertPixelNear(t, img1, 10, 10, blue, 2, "p=1 center is new")
		assertPixelNear(t, img1, 47, 47, blue, 2, "p=1 corner is new")
	})

	t.Run("non_finite_center_falls_back_to_center", func(t *testing.T) {
		nan := core.Points(math.NaN())
		tr := scene.Iris(200*time.Millisecond, core.Point{X: nan, Y: 0}, true)
		dMid := core.NewDrawing(nil)
		tr.Draw(dMid, size, 0.5, drawOld, drawNew)
		imgMid := renderTransitionDrawing(t, dMid, w, h)
		assertPixelNear(t, imgMid, 24, 24, blue, 2, "NaN center defaults to canvas center")
		assertPixelNear(t, imgMid, 0, 0, red, 2, "NaN center corner stays old at p=0.5")
	})

	t.Run("off_canvas_center_covers_farthest_corner", func(t *testing.T) {
		// Off-canvas screen-space center (-10, -10): farthest corner is (48, 48), maxR = hypot(58, 58)+1 ≈ 83.
		tr := scene.Iris(200*time.Millisecond, core.Point{X: -10, Y: -10}, true)
		dMid := core.NewDrawing(nil)
		tr.Draw(dMid, size, 0.5, drawOld, drawNew)
		imgMid := renderTransitionDrawing(t, dMid, w, h)
		assertPixelNear(t, imgMid, 2, 2, blue, 2, "off-canvas Iris near corner inside")
		assertPixelNear(t, imgMid, 46, 46, red, 2, "off-canvas Iris far corner outside")

		dNear1 := core.NewDrawing(nil)
		tr.Draw(dNear1, size, 0.999, drawOld, drawNew)
		imgNear1 := renderTransitionDrawing(t, dNear1, w, h)
		assertPixelNear(t, imgNear1, w-1, h-1, blue, 2, "off-canvas Iris p=0.999 reaches farthest corner")
	})
}

func TestClockWipeTransitionPixels(t *testing.T) {
	const w, h = 48, 48
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	drawOld := solidDraw(core.RGB(0xff0000), w, h)
	drawNew := solidDraw(core.RGB(0x0000ff), w, h)
	size := core.Size{Width: w, Height: h}

	// Start at -pi/2 (12 o'clock), sweeping clockwise:
	// Q1 (top-right: x=36, y=12), Q2 (bottom-right: x=36, y=36),
	// Q3 (bottom-left: x=12, y=36), Q4 (top-left: x=12, y=12).
	tr := scene.ClockWipe(400*time.Millisecond, -math.Pi/2)

	check := func(p float64, q1, q2, q3, q4 color.RGBA) {
		t.Helper()
		d := core.NewDrawing(nil)
		tr.Draw(d, size, p, drawOld, drawNew)
		img := renderTransitionDrawing(t, d, w, h)
		assertPixelNear(t, img, 36, 12, q1, 2, "Q1 top-right")
		assertPixelNear(t, img, 36, 36, q2, 2, "Q2 bottom-right")
		assertPixelNear(t, img, 12, 36, q3, 2, "Q3 bottom-left")
		assertPixelNear(t, img, 12, 12, q4, 2, "Q4 top-left")
		for y := range h {
			for x := range w {
				if a := img.RGBAAt(x, y).A; a != 255 {
					t.Fatalf("ClockWipe p=%v seam/gap at (%d,%d): alpha=%d", p, x, y, a)
				}
			}
		}
	}

	check(0, red, red, red, red)
	check(0.25, blue, red, red, red)
	check(0.5, blue, blue, red, red)
	check(0.75, blue, blue, blue, red)
	check(1, blue, blue, blue, blue)

	// Non-finite startAngle defaults cleanly to 0 (3 o'clock): at p=0.25, Q2 (bottom-right) is blue.
	trNaN := scene.ClockWipe(200*time.Millisecond, math.NaN())
	d := core.NewDrawing(nil)
	trNaN.Draw(d, size, 0.25, drawOld, drawNew)
	img := renderTransitionDrawing(t, d, w, h)
	assertPixelNear(t, img, 36, 36, blue, 2, "NaN startAngle -> 0, Q2 bottom-right")
	assertPixelNear(t, img, 12, 12, red, 2, "NaN startAngle -> 0, Q4 top-left")

	// Huge finite startAngle (1e10) must normalize modulo 2*pi so float32 arc sweep doesn't collapse to 0!
	trHuge := scene.ClockWipe(200*time.Millisecond, 1e10)
	dHuge := core.NewDrawing(nil)
	trHuge.Draw(dHuge, size, 0.5, drawOld, drawNew)
	imgHuge := renderTransitionDrawing(t, dHuge, w, h)
	blueCount, redCount := 0, 0
	for y := range h {
		for x := range w {
			px := imgHuge.RGBAAt(x, y)
			if px.B > 200 && px.R < 55 {
				blueCount++
			} else if px.R > 200 && px.B < 55 {
				redCount++
			}
		}
	}
	if blueCount < w*h/3 || redCount < w*h/3 {
		t.Fatalf("large startAngle=1e10 at p=0.5 had blue=%d red=%d (of %d), want ~50/50 sweep", blueCount, redCount, w*h)
	}
}

func TestDissolveTransitionPixelsAndMasks(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	drawOld := solidDraw(core.RGB(0xff0000), w, h)
	drawNew := solidDraw(core.RGB(0x0000ff), w, h)
	size := core.Size{Width: w, Height: h}

	// Build a horizontal luma gradient mask with mismatched dimensions (10x1) and non-zero Min bounds!
	fullGrad := image.NewGray(image.Rect(0, 0, 14, 3))
	for x := range 10 {
		v := uint8(math.Round(float64(x) / 9.0 * 255.0))
		fullGrad.SetGray(x+2, 1, color.Gray{Y: v})
	}
	subGrad := fullGrad.SubImage(image.Rect(2, 1, 12, 2))

	// Alpha mask variant to verify *image.Alpha handling.
	alphaGrad := image.NewAlpha(image.Rect(0, 0, 10, 1))
	for x := range 10 {
		v := uint8(math.Round(float64(x) / 9.0 * 255.0))
		alphaGrad.SetAlpha(x, 0, color.Alpha{A: v})
	}

	canShade := supportsWindowlessCanvasShaders(t)

	for _, tc := range []struct {
		name    string
		mask    image.Image
		feather float64
		softMid bool
	}{
		{"subimage_hard_zero", subGrad, 0, false},
		{"subimage_hard_neg", subGrad, -0.5, false},
		{"subimage_hard_nan", subGrad, math.NaN(), false},
		{"subimage_soft", subGrad, 0.3, true},
		{"alpha_soft", alphaGrad, 0.3, true},
		{"inf_feather_clamped", subGrad, math.Inf(1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := scene.Dissolve(200*time.Millisecond, tc.mask, tc.feather)

			// p=0 and p=1 always fast-path directly to old/new on all platforms.
			d0 := core.NewDrawing(nil)
			tr.Draw(d0, size, 0, drawOld, drawNew)
			assertPixelNear(t, renderTransitionDrawing(t, d0, w, h), 20, 10, red, 2, "p=0")

			d1 := core.NewDrawing(nil)
			tr.Draw(d1, size, 1, drawOld, drawNew)
			assertPixelNear(t, renderTransitionDrawing(t, d1, w, h), 20, 10, blue, 2, "p=1")

			// Mid-transition at p=0.5.
			dMid := core.NewDrawing(nil)
			tr.Draw(dMid, size, 0.5, drawOld, drawNew)
			if !canShade {
				// Still verify DrawShader op (or crossfade fallback on nsgo_noshader) was recorded cleanly.
				if len(dMid.Ops) == 0 {
					t.Fatal("Dissolve recorded 0 ops at p=0.5")
				}
				return
			}
			imgMid := renderTransitionDrawing(t, dMid, w, h)
			// Far left (luma=0) must be blue (new), far right (luma=1) must be red (old).
			assertPixelNear(t, imgMid, 1, 10, blue, 4, "left edge new")
			assertPixelNear(t, imgMid, w-2, 10, red, 4, "right edge old")
			if tc.softMid {
				// Center pixel (luma ~0.5) must be a soft blend containing both red and blue!
				midPx := imgMid.RGBAAt(w/2, h/2)
				if midPx.R < 40 || midPx.B < 40 || midPx.A < 250 {
					t.Errorf("soft feather center pixel = %v, want blended red+blue", midPx)
				}
			}
		})
	}

	t.Run("seeded_noise_nil_and_empty_mask", func(t *testing.T) {
		tr1 := scene.Dissolve(200*time.Millisecond, nil, 0.1)
		tr2 := scene.Dissolve(200*time.Millisecond, image.NewGray(image.Rectangle{}), 0.1)

		d0 := core.NewDrawing(nil)
		tr1.Draw(d0, size, 0, drawOld, drawNew)
		assertPixelNear(t, renderTransitionDrawing(t, d0, w, h), 10, 10, red, 2, "noise p=0")

		d1 := core.NewDrawing(nil)
		tr1.Draw(d1, size, 1, drawOld, drawNew)
		assertPixelNear(t, renderTransitionDrawing(t, d1, w, h), 10, 10, blue, 2, "noise p=1")

		dA := core.NewDrawing(nil)
		tr1.Draw(dA, size, 0.5, drawOld, drawNew)
		dB := core.NewDrawing(nil)
		tr2.Draw(dB, size, 0.5, drawOld, drawNew)

		if !canShade {
			if len(dA.Ops) == 0 || len(dB.Ops) == 0 {
				t.Fatal("noise dissolve recorded 0 ops")
			}
			return
		}
		imgA := renderTransitionDrawing(t, dA, w, h)
		imgB := renderTransitionDrawing(t, dB, w, h)
		if !reflect.DeepEqual(imgA.Pix, imgB.Pix) {
			t.Fatal("seeded noise dissolve is not deterministic between nil and empty mask")
		}
		oldLike, newLike := 0, 0
		for y := range h {
			for x := range w {
				px := imgA.RGBAAt(x, y)
				if px.R > 200 && px.B < 55 {
					oldLike++
				} else if px.B > 200 && px.R < 55 {
					newLike++
				}
			}
		}
		if oldLike < 100 || newLike < 100 {
			t.Fatalf("noise dissolve at p=0.5 had oldLike=%d newLike=%d (of %d), want balanced mix", oldLike, newLike, w*h)
		}
	})

	t.Run("typed_nil_mask_and_near_boundary_feather", func(t *testing.T) {
		var typedNil *image.Gray
		trNil := scene.Dissolve(200*time.Millisecond, typedNil, 0.2)
		dNil := core.NewDrawing(nil)
		trNil.Draw(dNil, size, 0.5, drawOld, drawNew)
		if len(dNil.Ops) == 0 {
			t.Fatal("typed-nil mask Dissolve recorded 0 ops")
		}
		if canShade {
			dRef := core.NewDrawing(nil)
			scene.Dissolve(200*time.Millisecond, nil, 0.2).Draw(dRef, size, 0.5, drawOld, drawNew)
			if !reflect.DeepEqual(renderTransitionDrawing(t, dNil, w, h).Pix, renderTransitionDrawing(t, dRef, w, h).Pix) {
				t.Fatal("typed-nil mask Dissolve differed from nil mask")
			}

			// Near-boundary check with feather=0.25 on left-to-right gradient (m=0 at x=0, m=1 at x=w-1):
			// At p=0.001, even m=0 pixel is still overwhelmingly old red;
			// at p=0.999, even m=1 pixel is almost completely new blue!
			trSoft := scene.Dissolve(200*time.Millisecond, subGrad, 0.25)
			dLo := core.NewDrawing(nil)
			trSoft.Draw(dLo, size, 0.001, drawOld, drawNew)
			imgLo := renderTransitionDrawing(t, dLo, w, h)
			assertPixelNear(t, imgLo, 0, 10, red, 5, "p=0.001 m=0 near-old")
			assertPixelNear(t, imgLo, w-1, 10, red, 2, "p=0.001 m=1 pure old")

			dHi := core.NewDrawing(nil)
			trSoft.Draw(dHi, size, 0.999, drawOld, drawNew)
			imgHi := renderTransitionDrawing(t, dHi, w, h)
			assertPixelNear(t, imgHi, 0, 10, blue, 2, "p=0.999 m=0 pure new")
			assertPixelNear(t, imgHi, w-1, 10, blue, 5, "p=0.999 m=1 near-new")
		}
	})
}

func TestShaderTransitionPixelsAndFallbacks(t *testing.T) {
	const w, h = 32, 16
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	drawOld := solidDraw(core.RGB(0xff0000), w, h)
	drawNew := solidDraw(core.RGB(0x0000ff), w, h)
	size := core.Size{Width: w, Height: h}

	// Nil program gracefully falls back to crossfade on every build.
	t.Run("nil_program_crossfade_fallback", func(t *testing.T) {
		tr := scene.ShaderTransition(200*time.Millisecond, nil, nil)
		d0 := core.NewDrawing(nil)
		tr.Draw(d0, size, 0, drawOld, drawNew)
		assertPixelNear(t, renderTransitionDrawing(t, d0, w, h), 16, 8, red, 2, "nil prog p=0")

		dMid := core.NewDrawing(nil)
		tr.Draw(dMid, size, 0.5, drawOld, drawNew)
		midPx := renderTransitionDrawing(t, dMid, w, h).RGBAAt(16, 8)
		if midPx.R < 50 || midPx.B < 100 {
			t.Errorf("nil prog crossfade p=0.5 pixel = %v, want red+blue blend", midPx)
		}

		d1 := core.NewDrawing(nil)
		tr.Draw(d1, size, 1, drawOld, drawNew)
		assertPixelNear(t, renderTransitionDrawing(t, d1, w, h), 16, 8, blue, 2, "nil prog p=1")
	})

	prog, err := core.CompileShader(`package main

var Progress float
var ExtraGreen float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1))
	uv := clamp(pos/sz, vec2(0), vec2(0.999999))
	oldC := image0At(uv * image0Size())
	newC := image1At(uv * image1Size())
	c := mix(oldC, newC, clamp(Progress, 0, 1))
	return vec4(c.r, clamp(c.g+ExtraGreen, 0, 1), c.b, 1)
}
`)
	if errors.Is(err, errors.ErrUnsupported) {
		return
	}
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	// Shader without Progress uniform must not panic when uniforms is nil.
	noProgShader, err := core.CompileShader(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1))
	uv := clamp(pos/sz, vec2(0), vec2(0.999999))
	return image1At(uv * image1Size())
}
`)
	if err != nil {
		t.Fatalf("CompileShader no-Progress: %v", err)
	}
	dNoProg := core.NewDrawing(nil)
	scene.ShaderTransition(200*time.Millisecond, noProgShader, nil).Draw(dNoProg, size, 0.5, drawOld, drawNew)
	if !hasOpKind(dNoProg, core.DrawShader) {
		t.Fatal("ShaderTransition without Progress did not emit DrawShader")
	}

	// Custom shader with both auto-populated Progress and custom ExtraGreen uniform.
	var seenProgress []float64
	tr := scene.ShaderTransition(200*time.Millisecond, prog, func(p float64) core.Uniforms {
		seenProgress = append(seenProgress, p)
		return core.Uniforms{"ExtraGreen": p * 0.5}
	})

	canShade := supportsWindowlessCanvasShaders(t)
	for _, tc := range []struct {
		p    float64
		want color.RGBA
	}{
		{0.0, color.RGBA{R: 255, G: 0, B: 0, A: 255}},
		{0.5, color.RGBA{R: 128, G: 64, B: 128, A: 255}},
		{1.0, color.RGBA{R: 0, G: 128, B: 255, A: 255}},
	} {
		d := core.NewDrawing(nil)
		tr.Draw(d, size, tc.p, drawOld, drawNew)
		if !hasOpKind(d, core.DrawShader) {
			t.Fatalf("p=%v: missing DrawShader op", tc.p)
		}
		if canShade {
			img := renderTransitionDrawing(t, d, w, h)
			assertPixelNear(t, img, 16, 8, tc.want, 6, "custom shader transition")
		}
	}
	if !reflect.DeepEqual(seenProgress, []float64{0, 0.5, 1}) {
		t.Fatalf("uniforms callback progress samples = %v, want [0 0.5 1]", seenProgress)
	}

	// Verify ShaderTransition never mutates caller's Uniforms map and preserves caller's explicit "Progress" override.
	callerMap := core.Uniforms{"ExtraGreen": 0.0}
	dNoMut := core.NewDrawing(nil)
	scene.ShaderTransition(200*time.Millisecond, prog, func(float64) core.Uniforms {
		return callerMap
	}).Draw(dNoMut, size, 0.5, drawOld, drawNew)
	if _, mutated := callerMap["Progress"]; mutated {
		t.Fatal("ShaderTransition mutated caller's Uniforms map by inserting Progress")
	}

	dOverride := core.NewDrawing(nil)
	scene.ShaderTransition(200*time.Millisecond, prog, func(float64) core.Uniforms {
		return core.Uniforms{"Progress": 1.0, "ExtraGreen": 0.0}
	}).Draw(dOverride, size, 0.0, drawOld, drawNew)
	if canShade {
		assertPixelNear(t, renderTransitionDrawing(t, dOverride, w, h), 16, 8, blue, 4, "explicit Progress override")
	}
}

func TestTransitionsGuardNonFiniteCanvasSizes(t *testing.T) {
	nan := core.Points(math.NaN())
	inf := core.Points(math.Inf(1))
	badSizes := []core.Size{
		{Width: nan, Height: 20},
		{Width: 20, Height: nan},
		{Width: inf, Height: 20},
		{Width: 20, Height: inf},
		{Width: 0, Height: 20},
		{Width: -10, Height: 20},
	}
	drawOld := solidDraw(core.RGB(0xff0000), 20, 20)
	drawNew := solidDraw(core.RGB(0x0000ff), 20, 20)

	transitions := []*scene.Transition{
		scene.Fade(200*time.Millisecond, core.RGB(0x000000)),
		scene.Wipe(200*time.Millisecond, scene.DirectionLeft),
		scene.Slide(200*time.Millisecond, scene.DirectionLeft),
		scene.Push(200*time.Millisecond, scene.DirectionLeft),
		scene.Iris(200*time.Millisecond, core.Point{X: 0.5, Y: 0.5}, true),
		scene.ClockWipe(200*time.Millisecond, 0),
		scene.Dissolve(200*time.Millisecond, nil, 0.2),
		scene.ShaderTransition(200*time.Millisecond, nil, nil),
	}
	for _, tr := range transitions {
		for _, sz := range badSizes {
			d := core.NewDrawing(nil)
			tr.Draw(d, sz, 0.5, drawOld, drawNew)
			for _, op := range d.Ops {
				if math.IsNaN(float64(op.X)) || math.IsNaN(float64(op.Y)) || math.IsNaN(float64(op.W)) || math.IsNaN(float64(op.H)) ||
					math.IsInf(float64(op.X), 0) || math.IsInf(float64(op.Y), 0) || math.IsInf(float64(op.W), 0) || math.IsInf(float64(op.H), 0) {
					t.Fatalf("non-finite DrawOp %+v emitted for size %+v", op, sz)
				}
			}
		}
	}
}

func hasOpKind(d *core.Drawing, kind core.DrawKind) bool {
	for _, op := range d.Ops {
		if op.Kind == kind {
			return true
		}
	}
	return false
}

func TestManagerPushPopWithTransitionLifecycleAndTransparency(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	green := color.RGBA{R: 0, G: 255, B: 0, A: 255}

	var (
		mgr       *scene.Manager
		events    []string
		baseTicks int
		ovTicks   int
		baseLoop  int
		ovLoop    int
		ovScope   *core.Scope
		baseScope *core.Scope
	)

	base := &scene.Controller{
		Enter: func(cx *core.Scope) {
			baseScope = cx
			events = append(events, "base:enter")
			cx.Cleanup(func() { events = append(events, "base:cleanup") })
			l := &gameloop.Loop{Rate: 60, Update: func(time.Duration) { baseLoop++ }}
			l.Run(cx)
		},
		Pause:  func() { events = append(events, "base:pause") },
		Resume: func() { events = append(events, "base:resume") },
		Exit:   func() { events = append(events, "base:exit") },
		Update: func(time.Duration) { baseTicks++ },
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
		},
	}

	overlay := &scene.Controller{
		Transparent: true,
		Enter: func(cx *core.Scope) {
			ovScope = cx
			events = append(events, "ov:enter")
			cx.Cleanup(func() { events = append(events, "ov:cleanup") })
			l := &gameloop.Loop{Rate: 60, Update: func(time.Duration) { ovLoop++ }}
			l.Run(cx)
		},
		Exit:   func() { events = append(events, "ov:exit") },
		Update: func(time.Duration) { ovTicks++ },
		Draw: func(d *core.Drawing, _ float64) {
			// Overlay draws green box ONLY in right half (20..40, 0..20) leaving left half transparent!
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(20, 0, 20, h)
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Switch(base, nil)
		return core.Canvas{
			TestID: "stage",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
		}
	})

	// Push transparent overlay with Crossfade: base pauses, overlay enters, base stays visible & un-dimmed!
	app.Post(func() { mgr.PushWithTransition(overlay, scene.Crossfade(200*time.Millisecond)) })
	app.Settle()

	if !mgr.Transitioning() || mgr.Depth() != 2 || mgr.Current() != overlay {
		t.Fatalf("after PushWithTransition: transitioning=%v depth=%d cur==ov:%v",
			mgr.Transitioning(), mgr.Depth(), mgr.Current() == overlay)
	}

	// Halfway through PushWithTransition (p=0.5):
	// Left half (where overlay is transparent) MUST be full bright red (255,0,0,255) with zero dimming!
	// Right half MUST be 50/50 red+green blend!
	app.Advance(100 * time.Millisecond)
	midPush := renderTransitionDrawing(t, app.Find("stage").Drawing, w, h)
	assertPixelNear(t, midPush, 5, 10, red, 2, "mid-push base left stays full red")
	assertPixelNear(t, midPush, 30, 10, color.RGBA{R: 128, G: 128, B: 0, A: 255}, 4, "mid-push overlay blends 50%")

	// Update ticks overlay, not base.
	app.Post(func() { mgr.Update(16 * time.Millisecond) })
	app.Settle()
	if ovTicks != 1 || baseTicks != 0 {
		t.Fatalf("mid-push updates: ov=%d base=%d, want 1, 0", ovTicks, baseTicks)
	}

	// Finish PushWithTransition: base MUST still be alive and not exited!
	app.Advance(120 * time.Millisecond)
	if mgr.Transitioning() || baseScope.Disposed() {
		t.Fatalf("after push finished: transitioning=%v baseDisposed=%v", mgr.Transitioning(), baseScope.Disposed())
	}
	afterPush := renderTransitionDrawing(t, app.Find("stage").Drawing, w, h)
	assertPixelNear(t, afterPush, 5, 10, red, 2, "after push base visible")
	assertPixelNear(t, afterPush, 30, 10, green, 2, "after push overlay visible")

	// PopWithTransition using Slide(DirectionRight): overlay slides out right while base stays stationary red!
	var popped *scene.Controller
	app.Post(func() { popped = mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)) })
	app.Settle()
	if popped != overlay {
		t.Fatalf("PopWithTransition returned %v, want overlay", popped)
	}
	if !mgr.Transitioning() || mgr.Depth() != 1 || mgr.Current() != base {
		t.Fatalf("during pop: transitioning=%v depth=%d cur==base:%v", mgr.Transitioning(), mgr.Depth(), mgr.Current() == base)
	}

	// Mid-pop (p=0.5): overlay NOT exited/disposed yet, base NOT resumed yet, base.Update paused.
	app.Advance(100 * time.Millisecond)
	if ovScope.Disposed() {
		t.Fatal("overlay scope disposed prematurely mid-pop")
	}
	app.Post(func() { mgr.Update(16 * time.Millisecond) })
	app.Settle()
	if baseTicks != 0 {
		t.Fatalf("base ticked %d times while still paused during PopWithTransition", baseTicks)
	}
	// Overlay's box (20..40) translated +20 right -> now at (40..60), clipped off; test at p=0.25 earlier or verify base stays red.
	midPop := renderTransitionDrawing(t, app.Find("stage").Drawing, w, h)
	assertPixelNear(t, midPop, 5, 10, red, 2, "mid-pop base stays red")

	// Complete PopWithTransition: overlay exits & disposes, its loop stops, base resumes!
	app.Advance(120 * time.Millisecond)
	if mgr.Transitioning() || !ovScope.Disposed() {
		t.Fatalf("after pop completed: transitioning=%v ovDisposed=%v", mgr.Transitioning(), ovScope.Disposed())
	}
	savedOvLoop := ovLoop
	app.Advance(100 * time.Millisecond)
	if ovLoop != savedOvLoop {
		t.Fatalf("popped overlay loop kept ticking after PopWithTransition: %d -> %d", savedOvLoop, ovLoop)
	}
	if baseLoop == 0 {
		t.Fatal("base loop stopped unexpectedly")
	}
	app.Post(func() { mgr.Update(16 * time.Millisecond) })
	app.Settle()
	if baseTicks != 1 {
		t.Fatalf("base did not resume Update after PopWithTransition: ticks=%d", baseTicks)
	}

	wantEvents := []string{
		"base:enter",
		"base:pause",
		"ov:enter",
		"ov:exit",
		"ov:cleanup",
		"base:resume",
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("lifecycle events = %v, want %v", events, wantEvents)
	}
}

func TestManagerPushPopWithTransitionEdgeCasesAndInterruptions(t *testing.T) {
	makeCtrl := func(name string, events *[]string, scopes map[string]*core.Scope) *scene.Controller {
		return &scene.Controller{
			Transparent: true,
			Enter: func(cx *core.Scope) {
				scopes[name] = cx
				*events = append(*events, name+":enter")
				cx.Cleanup(func() { *events = append(*events, name+":cleanup") })
			},
			Pause:  func() { *events = append(*events, name+":pause") },
			Resume: func() { *events = append(*events, name+":resume") },
			Exit:   func() { *events = append(*events, name+":exit") },
		}
	}

	t.Run("noop_and_sync_equivalents", func(t *testing.T) {
		var nilMgr *scene.Manager
		nilMgr.PushWithTransition(&scene.Controller{}, scene.Crossfade(100*time.Millisecond))
		if got := nilMgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond)); got != nil {
			t.Fatalf("nil Manager.PopWithTransition = %v, want nil", got)
		}

		var mgr *scene.Manager
		var events []string
		scopes := map[string]*core.Scope{}
		a := makeCtrl("A", &events, scopes)
		b := makeCtrl("B", &events, scopes)

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			return core.View{}
		})

		app.Post(func() {
			// Empty stack PopWithTransition -> no-op.
			if got := mgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond)); got != nil {
				t.Errorf("empty PopWithTransition = %v, want nil", got)
			}
			// nil next PushWithTransition -> no-op.
			mgr.PushWithTransition(nil, scene.Crossfade(100*time.Millisecond))
			if mgr.Depth() != 0 || mgr.Transitioning() {
				t.Errorf("nil PushWithTransition mutated manager: depth=%d trans=%v", mgr.Depth(), mgr.Transitioning())
			}

			// Push base A with non-positive duration -> synchronous.
			mgr.PushWithTransition(a, scene.Crossfade(-50*time.Millisecond))
			if mgr.Depth() != 1 || mgr.Transitioning() {
				t.Errorf("negative duration push: depth=%d trans=%v", mgr.Depth(), mgr.Transitioning())
			}

			// Single-element stack PopWithTransition -> safe no-op!
			if got := mgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond)); got != nil {
				t.Errorf("single-stack PopWithTransition = %v, want nil", got)
			}
			if mgr.Depth() != 1 || mgr.Current() != a || mgr.Transitioning() {
				t.Errorf("single-stack PopWithTransition mutated base: depth=%d trans=%v", mgr.Depth(), mgr.Transitioning())
			}

			// Push B with nil tr -> synchronous.
			mgr.PushWithTransition(b, nil)
			if mgr.Depth() != 2 || mgr.Transitioning() {
				t.Errorf("nil tr push: depth=%d trans=%v", mgr.Depth(), mgr.Transitioning())
			}

			// PopWithTransition with 0 duration -> synchronous.
			if got := mgr.PopWithTransition(scene.Crossfade(0)); got != b {
				t.Errorf("zero-dur PopWithTransition = %v, want B", got)
			}
			if mgr.Depth() != 1 || mgr.Transitioning() || !scopes["B"].Disposed() {
				t.Errorf("after zero-dur pop: depth=%d trans=%v bDisposed=%v", mgr.Depth(), mgr.Transitioning(), scopes["B"].Disposed())
			}
		})
		app.Settle()

		want := []string{"A:enter", "A:pause", "B:enter", "B:exit", "B:cleanup", "A:resume"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("interruptions_zero_double_pause_zero_orphans", func(t *testing.T) {
		var mgr *scene.Manager
		var events []string
		scopes := map[string]*core.Scope{}
		a := makeCtrl("A", &events, scopes)
		b := makeCtrl("B", &events, scopes)
		c := makeCtrl("C", &events, scopes)
		d := makeCtrl("D", &events, scopes)

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(a, nil)
			return core.View{}
		})

		// 1. PushWithTransition(B) interrupted mid-flight by PopWithTransition -> clean!
		app.Post(func() { mgr.PushWithTransition(b, scene.Slide(200*time.Millisecond, scene.DirectionUp)) })
		app.Settle()
		app.Advance(80 * time.Millisecond)
		app.Post(func() {
			if got := mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionDown)); got != b {
				t.Errorf("PopWithTransition interrupting PushWithTransition returned %v, want B", got)
			}
		})
		app.Settle()
		app.Advance(80 * time.Millisecond)

		// 2. PopWithTransition(B) interrupted mid-flight by PushWithTransition(C):
		// B must exit & dispose, A must resume once and pause once (NEVER double-paused!), C enters!
		app.Post(func() { mgr.PushWithTransition(c, scene.Crossfade(200*time.Millisecond)) })
		app.Settle()
		if !scopes["B"].Disposed() {
			t.Fatal("B scope not disposed when PushWithTransition interrupted PopWithTransition")
		}
		app.Advance(80 * time.Millisecond)

		// 3. PushWithTransition(C) interrupted mid-flight by Switch(D, nil):
		// C and A must both exit & dispose, D enters!
		app.Post(func() { mgr.Switch(d, nil) })
		app.Settle()
		if !scopes["C"].Disposed() || !scopes["A"].Disposed() || mgr.Transitioning() || mgr.Current() != d {
			t.Fatalf("after Switch interrupt: cDisposed=%v aDisposed=%v trans=%v cur==D:%v",
				scopes["C"].Disposed(), scopes["A"].Disposed(), mgr.Transitioning(), mgr.Current() == d)
		}

		// 4. Double-tap PopWithTransition while popping C2 off [D, C2]:
		// First finishes pop (C2 exits, D resumes); second sees depth==1 and safely no-ops!
		c2 := makeCtrl("C2", &events, scopes)
		app.Post(func() {
			mgr.PushWithTransition(c2, nil)
			mgr.PopWithTransition(scene.Crossfade(200 * time.Millisecond))
		})
		app.Settle()
		app.Advance(80 * time.Millisecond)
		app.Post(func() {
			if got := mgr.PopWithTransition(scene.Crossfade(200 * time.Millisecond)); got != nil {
				t.Errorf("second PopWithTransition on 1-base stack returned %v, want nil", got)
			}
		})
		app.Settle()
		if !scopes["C2"].Disposed() || scopes["D"].Disposed() || mgr.Depth() != 1 || mgr.Current() != d || mgr.Transitioning() {
			t.Fatalf("after double-tap PopWithTransition: c2Disp=%v dDisp=%v depth=%d trans=%v",
				scopes["C2"].Disposed(), scopes["D"].Disposed(), mgr.Depth(), mgr.Transitioning())
		}

		want := []string{
			"A:enter",
			"A:pause", "B:enter", // PushWithTransition(B)
			"B:exit", "B:cleanup", "A:resume", // PopWithTransition(B) finished by PushWithTransition(C)
			"A:pause", "C:enter", // PushWithTransition(C)
			"C:exit", "C:cleanup", "A:exit", "A:cleanup", "D:enter", // Switch(D)
			"D:pause", "C2:enter", // Push(C2)
			"C2:exit", "C2:cleanup", "D:resume", // Double-tap PopWithTransition finishes first pop & no-ops second
		}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("interruption lifecycle = %v,\nwant %v", events, want)
		}
	})

	t.Run("parent_scope_disposal_mid_pop_skips_resume", func(t *testing.T) {
		var events []string
		scopes := map[string]*core.Scope{}
		a := makeCtrl("A", &events, scopes)
		b := makeCtrl("B", &events, scopes)
		var shown *core.Signal[bool]
		var mgr *scene.Manager

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			shown = core.NewSignal(cx, true)
			return core.Show{
				When: shown.Get,
				Then: func(scx *core.Scope) core.Node {
					mgr = scene.NewManager(scx)
					mgr.Switch(a, nil)
					mgr.Push(b)
					return core.View{}
				},
			}
		})

		app.Post(func() { mgr.PopWithTransition(scene.Crossfade(300 * time.Millisecond)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)

		app.Post(func() { shown.Set(false) })
		app.Settle()

		if !scopes["A"].Disposed() || !scopes["B"].Disposed() {
			t.Fatalf("scopes not disposed on parent cleanup: A=%v B=%v", scopes["A"].Disposed(), scopes["B"].Disposed())
		}
		// Parent Scope.Dispose cleans up child scopes before running the Manager's cleanup (Exit),
		// and A:resume must NEVER fire during teardown!
		want := []string{"A:enter", "A:pause", "B:enter", "B:cleanup", "A:cleanup", "B:exit", "A:exit"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("parent disposal mid-pop events = %v, want %v", events, want)
		}
	})

	t.Run("nonfinite_curve_and_clear_mid_transition", func(t *testing.T) {
		var mgr *scene.Manager
		var events []string
		scopes := map[string]*core.Scope{}
		a := makeCtrl("A", &events, scopes)
		b := makeCtrl("B", &events, scopes)

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(a, nil)
			return core.Canvas{
				TestID: "stage",
				Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
				Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
			}
		})

		tr := scene.Slide(200*time.Millisecond, scene.DirectionLeft)
		tr.Curve = core.Curve{X1: float32(math.NaN()), Y1: 0, X2: 1, Y2: 1}
		app.Post(func() { mgr.PushWithTransition(b, tr) })
		app.Settle()
		app.Advance(100 * time.Millisecond)

		p := mgr.TransitionProgress()
		if math.IsNaN(p) || p < 0 || p > 1 {
			t.Fatalf("TransitionProgress with NaN curve = %v, want clamped [0,1]", p)
		}
		// Clearing via Switch(nil, nil) mid-PushWithTransition disposes both B and A cleanly.
		app.Post(func() { mgr.Switch(nil, nil) })
		app.Settle()
		if mgr.Transitioning() || mgr.Depth() != 0 || !scopes["A"].Disposed() || !scopes["B"].Disposed() {
			t.Fatalf("after clear mid-transition: trans=%v depth=%d aDisp=%v bDisp=%v",
				mgr.Transitioning(), mgr.Depth(), scopes["A"].Disposed(), scopes["B"].Disposed())
		}
	})

	t.Run("reentrant_callbacks", func(t *testing.T) {
		var mgr *scene.Manager
		var events []string
		scopes := map[string]*core.Scope{}
		a := makeCtrl("A", &events, scopes)
		c := makeCtrl("C", &events, scopes)

		// B.Enter immediately calls PopWithTransition!
		b := &scene.Controller{
			Enter: func(cx *core.Scope) {
				scopes["B"] = cx
				events = append(events, "B:enter")
				cx.Cleanup(func() { events = append(events, "B:cleanup") })
				mgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond))
			},
			Exit: func() { events = append(events, "B:exit") },
		}

		// D.Exit re-entrantly pushes C onto A (A is already paused and must NOT be double-paused or resumed under C!).
		d := &scene.Controller{
			Enter: func(cx *core.Scope) {
				scopes["D"] = cx
				events = append(events, "D:enter")
				cx.Cleanup(func() { events = append(events, "D:cleanup") })
			},
			Exit: func() {
				events = append(events, "D:exit")
				mgr.Push(c)
			},
		}

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(a, nil)
			return core.View{}
		})

		app.Post(func() { mgr.PushWithTransition(b, scene.Crossfade(200*time.Millisecond)) })
		app.Settle()
		app.Advance(120 * time.Millisecond)
		if mgr.Transitioning() || mgr.Current() != a || !scopes["B"].Disposed() {
			t.Fatalf("after reentrant Enter->PopWithTransition: trans=%v cur==A:%v bDisp=%v",
				mgr.Transitioning(), mgr.Current() == a, scopes["B"].Disposed())
		}

		app.Post(func() {
			mgr.Push(d)
			mgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond))
		})
		app.Settle()
		app.Advance(120 * time.Millisecond)
		if mgr.Current() != c || mgr.Depth() != 2 || !scopes["D"].Disposed() {
			t.Fatalf("after reentrant Exit->Push: cur==C:%v depth=%d dDisp=%v",
				mgr.Current() == c, mgr.Depth(), scopes["D"].Disposed())
		}

		// Now pop C -> A must finally resume!
		app.Post(func() { mgr.Pop() })
		app.Settle()

		want := []string{
			"A:enter",
			"A:pause", "B:enter", "B:exit", "B:cleanup", "A:resume",
			"A:pause", "D:enter", "D:exit", "C:enter", "D:cleanup",
			"C:exit", "C:cleanup", "A:resume",
		}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("reentrant lifecycle = %v,\nwant %v", events, want)
		}
	})
}

func TestManagerViewAllNewTransitions2DAnd3D(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}

	make2D := func(c core.Color) *scene.Controller {
		return &scene.Controller{
			Draw: func(d *core.Drawing, _ float64) {
				d.SetFillColor(c).FillRect(0, 0, w, h)
			},
		}
	}

	prog, progErr := core.CompileShader(`package main
var Progress float
func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1))
	uv := clamp(pos/sz, vec2(0), vec2(0.999999))
	return mix(image0At(uv*image0Size()), image1At(uv*image1Size()), clamp(Progress, 0, 1))
}
`)
	if progErr != nil && !errors.Is(progErr, errors.ErrUnsupported) {
		t.Fatalf("CompileShader: %v", progErr)
	}

	transitions := []struct {
		name string
		tr   func() *scene.Transition
	}{
		{"Slide", func() *scene.Transition { return scene.Slide(200*time.Millisecond, scene.DirectionLeft) }},
		{"Push", func() *scene.Transition { return scene.Push(200*time.Millisecond, scene.DirectionLeft) }},
		{"IrisOut", func() *scene.Transition { return scene.Iris(200*time.Millisecond, core.Point{X: 0.5, Y: 0.5}, true) }},
		{"IrisIn", func() *scene.Transition { return scene.Iris(200*time.Millisecond, core.Point{X: 0.5, Y: 0.5}, false) }},
		{"ClockWipe", func() *scene.Transition { return scene.ClockWipe(200*time.Millisecond, -math.Pi/2) }},
		{"Dissolve", func() *scene.Transition { return scene.Dissolve(200*time.Millisecond, nil, 0.2) }},
		{"Shader", func() *scene.Transition { return scene.ShaderTransition(200*time.Millisecond, prog, nil) }},
	}

	// 1. Pure 2D Manager.View parity with Manager.Draw for every new transition.
	for _, tc := range transitions {
		t.Run("2D_"+tc.name, func(t *testing.T) {
			oldC := make2D(core.RGB(0xff0000))
			newC := make2D(core.RGB(0x0000ff))

			var mgr *scene.Manager
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr = scene.NewManager(cx)
				mgr.Switch(oldC, nil)
				return mgr.View(scene.HostOptions{
					StageTestID:      "stage",
					TransitionTestID: "transition-overlay",
					Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
				})
			}, nsgotest.Size(w, h), nsgotest.ManualFrames())

			app.Post(func() { mgr.Switch(newC, tc.tr()) })
			app.Settle()
			app.Advance(100 * time.Millisecond)

			if !mgr.Transitioning() {
				t.Fatal("transition finished early")
			}
			// Entry wrappers must be hidden while transitionOverlay draws the 2D transition (zero double-draw).
			if vis := visibleSceneColors(app); len(vis) != 0 {
				t.Fatalf("visible entry canvases during pure-2D %s = %d, want 0", tc.name, len(vis))
			}
			overlay := app.Find("id:transition-overlay")
			if len(overlay.Ops) == 0 {
				t.Fatalf("transition-overlay recorded 0 ops during pure-2D %s", tc.name)
			}
			// Verify pixels match Manager.Draw directly for non-shader transitions (and shader transitions on shader-capable hosts).
			if tc.name != "Dissolve" && tc.name != "Shader" || supportsWindowlessCanvasShaders(t) {
				gotImg := renderTransitionDrawing(t, overlay.Drawing, w, h)
				wantD := core.NewDrawing(nil)
				mgr.Draw(wantD, core.Size{Width: w, Height: h}, 0)
				wantImg := renderTransitionDrawing(t, wantD, w, h)
				if !reflect.DeepEqual(gotImg.Pix, wantImg.Pix) {
					t.Errorf("Manager.View overlay pixels differ from Manager.Draw for %s", tc.name)
				}
			}

			app.Advance(120 * time.Millisecond)
			if mgr.Transitioning() || mgr.Current() != newC {
				t.Fatalf("after %s: transitioning=%v current==new:%v", tc.name, mgr.Transitioning(), mgr.Current() == newC)
			}
			if got := visibleSceneColors(app); !reflect.DeepEqual(got, []core.Color{core.RGB(0x0000ff)}) {
				t.Fatalf("visible colors after %s = %#x, want blue", tc.name, got)
			}
			_ = red
			_ = blue
		})
	}

	// 2. View-backed (3D gpu.View) PushWithTransition / PopWithTransition with Slide, Push, Crossfade, Iris.
	t.Run("3D_PushPopWithTransition_preserves_base_and_animates_transforms", func(t *testing.T) {
		var (
			mgr      *scene.Manager
			builds3D int
			clean3D  int
		)
		base3D := &scene.Controller{
			View: func(scx *core.Scope) core.Node {
				builds3D++
				scx.Cleanup(func() { clean3D++ })
				return gpu.View(scx, gpu.ViewProps{
					TestID:      "base-3d",
					Style:       core.Style{Width: core.Pct(100), Height: core.Pct(100)},
					DepthFormat: gpu.FormatDepth24Plus,
				})
			},
		}
		pause2D := &scene.Controller{
			Transparent: true,
			Draw: func(d *core.Drawing, _ float64) {
				d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, w, h)
			},
		}
		opaque2D := &scene.Controller{
			Transparent: false,
			Draw: func(d *core.Drawing, _ float64) {
				d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, w, h)
			},
		}

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(base3D, nil)
			return mgr.View(scene.HostOptions{
				StageTestID:      "stage",
				TransitionTestID: "transition-overlay",
				Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			})
		}, nsgotest.Size(w, h), nsgotest.ManualFrames())

		// Push transparent 2D pause overlay with Slide(DirectionUp):
		// 3D base stays mounted, visible, stationary (TranslateYPercent=0); pause wrapper translates from +100% -> 0!
		app.Post(func() { mgr.PushWithTransition(pause2D, scene.Slide(200*time.Millisecond, scene.DirectionUp)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)

		baseWrap := app.Find("id:base-3d").Parent
		if baseWrap.Style.Hidden || baseWrap.Style.Transform.TranslateY != 0 {
			t.Fatalf("base3D wrapper during transparent Slide push: hidden=%v ty=%v, want visible & 0",
				baseWrap.Style.Hidden, baseWrap.Style.Transform.TranslateY)
		}
		canvases := findCanvasChildren(app.Find("id:stage"), "transition-overlay")
		if len(canvases) != 1 {
			t.Fatalf("expected 1 2D pause canvas, got %d", len(canvases))
		}
		pauseWrap := canvases[0].Parent
		// TranslateYPercent = +50% of h=20 resolves to TranslateY = +10 points.
		if pauseWrap.Style.Hidden || math.Abs(float64(pauseWrap.Style.Transform.TranslateY)-float64(h)*0.5) > 0.5 {
			t.Fatalf("pause2D wrapper at mid Slide(Up) push: hidden=%v ty=%v, want visible & ~%v",
				pauseWrap.Style.Hidden, pauseWrap.Style.Transform.TranslateY, float64(h)*0.5)
		}

		app.Advance(120 * time.Millisecond)
		if mgr.Transitioning() || builds3D != 1 || clean3D != 0 {
			t.Fatalf("after Slide push: trans=%v builds=%d clean=%d", mgr.Transitioning(), builds3D, clean3D)
		}

		// Pop transparent 2D pause overlay with Slide(DirectionDown):
		// 3D base stays stationary underneath; pause wrapper slides down (+50% of h=20 -> +10pt at midpoint) and unmounts at completion!
		app.Post(func() { mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionDown)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)

		baseWrap = app.Find("id:base-3d").Parent
		if baseWrap.Style.Hidden || baseWrap.Style.Transform.TranslateY != 0 {
			t.Fatalf("base3D wrapper during transparent Slide pop: hidden=%v ty=%v", baseWrap.Style.Hidden, baseWrap.Style.Transform.TranslateY)
		}
		canvases = findCanvasChildren(app.Find("id:stage"), "transition-overlay")
		if len(canvases) != 1 {
			t.Fatalf("expected 1 outgoing pause canvas mid-pop, got %d", len(canvases))
		}
		if ty := canvases[0].Parent.Style.Transform.TranslateY; math.Abs(float64(ty)-float64(h)*0.5) > 0.5 {
			t.Fatalf("pause2D wrapper at mid Slide(Down) pop: ty=%v, want ~%v", ty, float64(h)*0.5)
		}

		app.Advance(120 * time.Millisecond)
		if mgr.Transitioning() || builds3D != 1 || clean3D != 0 {
			t.Fatalf("after Slide pop: trans=%v builds=%d clean=%d", mgr.Transitioning(), builds3D, clean3D)
		}
		if got := len(findCanvasChildren(app.Find("id:stage"), "transition-overlay")); got != 0 {
			t.Fatalf("expected 0 pause canvases after pop, got %d", got)
		}

		// Push OPAQUE 2D overlay with Push(DirectionLeft):
		// 3D base is NOT visible in new stack, so base3D translates out (-50% of w=40 -> -20pt) while opaque2D translates in (+50% -> +20pt)!
		app.Post(func() { mgr.PushWithTransition(opaque2D, scene.Push(200*time.Millisecond, scene.DirectionLeft)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)

		baseWrap = app.Find("id:base-3d").Parent
		if baseWrap.Style.Hidden || math.Abs(float64(baseWrap.Style.Transform.TranslateX)-(-float64(w)*0.5)) > 0.5 {
			t.Fatalf("base3D wrapper at mid opaque Push(Left): hidden=%v tx=%v, want visible & %v",
				baseWrap.Style.Hidden, baseWrap.Style.Transform.TranslateX, -float64(w)*0.5)
		}
		canvases = findCanvasChildren(app.Find("id:stage"), "transition-overlay")
		if len(canvases) != 1 || math.Abs(float64(canvases[0].Parent.Style.Transform.TranslateX)-float64(w)*0.5) > 0.5 {
			t.Fatalf("opaque2D wrapper at mid Push(Left): count=%d tx=%v, want 1 & +%v",
				len(canvases), canvases[0].Parent.Style.Transform.TranslateX, float64(w)*0.5)
		}

		app.Advance(120 * time.Millisecond)
		if mgr.Transitioning() || builds3D != 1 || clean3D != 0 {
			t.Fatalf("after opaque Push: trans=%v builds=%d clean=%d", mgr.Transitioning(), builds3D, clean3D)
		}
		// Base 3D must now be hidden under opaque overlay while still mounted once!
		if mounted := app.QueryMounted("id:base-3d"); len(mounted) != 1 || !mounted[0].Parent.Style.Hidden {
			t.Fatalf("base3D under opaque overlay: mounted=%d", len(mounted))
		}

		// Pop opaque 2D overlay with Iris (view-backed fallback -> smooth opacity crossfade, zero GPU rebuilds).
		app.Post(func() { mgr.PopWithTransition(scene.Iris(200*time.Millisecond, core.Point{X: 0.5, Y: 0.5}, true)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)
		baseWrap = app.Find("id:base-3d").Parent
		if op := baseWrap.Style.Opacity; math.Abs(float64(op)-0.5) > 0.05 {
			t.Fatalf("base3D opacity during view-backed Iris pop = %v, want ~0.5", op)
		}
		if baseWrap.Props.PointerEvents != core.PointerEventsNone {
			t.Fatalf("paused base3D PointerEvents during opaque PopWithTransition = %v, want PointerEventsNone", baseWrap.Props.PointerEvents)
		}
		app.Advance(120 * time.Millisecond)
		baseWrap = app.Find("id:base-3d").Parent
		if mgr.Transitioning() || builds3D != 1 || clean3D != 0 || baseWrap.Style.Hidden || baseWrap.Props.PointerEvents != core.PointerEventsAuto {
			t.Fatalf("after Iris pop: trans=%v builds=%d clean=%d hidden=%v ptr=%v",
				mgr.Transitioning(), builds3D, clean3D, baseWrap.Style.Hidden, baseWrap.Props.PointerEvents)
		}
	})
}

func TestDoubleTapPopWithTransitionRedrawsDrawAndViewAndRespectsUnrelatedSwitch(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	green := color.RGBA{R: 0, G: 255, B: 0, A: 255}

	base := &scene.Controller{
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
		},
	}
	other := &scene.Controller{
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, w, h)
		},
	}
	ov := &scene.Controller{
		Transparent: false,
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, w, h)
		},
	}

	// 1. Manager.Draw redraws immediately on double-tap PopWithTransition.
	t.Run("ManagerDraw", func(t *testing.T) {
		var mgr *scene.Manager
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(base, nil)
			mgr.Push(ov)
			return core.Canvas{
				TestID: "stage",
				Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
				Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
			}
		})

		app.Post(func() { mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)
		assertPixelNear(t, renderTransitionDrawing(t, app.Find("stage").Drawing, w, h), 30, 10, green, 2, "mid-pop overlay visible")

		// Second PopWithTransition (double-tap) finishes pop immediately and MUST redraw stage to full red!
		app.Post(func() {
			if got := mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)); got != nil {
				t.Errorf("double-tap PopWithTransition = %v, want nil", got)
			}
		})
		app.Settle()
		if mgr.Transitioning() {
			t.Fatal("transition still running after double-tap")
		}
		img := renderTransitionDrawing(t, app.Find("stage").Drawing, w, h)
		assertPixelNear(t, img, 30, 10, red, 2, "after double-tap Manager.Draw redrawn to base")

		// Stray PopWithTransition on a 1-scene stack during an active Switch must NOT snap the Switch!
		app.Post(func() { mgr.Switch(other, scene.Fade(200*time.Millisecond, core.RGB(0x000000))) })
		app.Settle()
		app.Advance(60 * time.Millisecond)
		app.Post(func() {
			if got := mgr.PopWithTransition(scene.Crossfade(100 * time.Millisecond)); got != nil {
				t.Errorf("stray PopWithTransition during 1-scene Switch = %v, want nil", got)
			}
		})
		app.Settle()
		if !mgr.Transitioning() {
			t.Fatal("stray PopWithTransition on 1-scene stack snapped an unrelated active Switch")
		}
	})

	// 2. Manager.View clears transition-overlay and restores base Visibility & PointerEventsAuto immediately on double-tap.
	t.Run("ManagerView", func(t *testing.T) {
		var mgr *scene.Manager
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = scene.NewManager(cx)
			mgr.Switch(base, nil)
			mgr.Push(ov)
			return mgr.View(scene.HostOptions{
				StageTestID:      "stage",
				TransitionTestID: "transition-overlay",
				Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			})
		}, nsgotest.Size(w, h), nsgotest.ManualFrames())

		app.Post(func() { mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)) })
		app.Settle()
		app.Advance(100 * time.Millisecond)
		if len(app.Find("id:transition-overlay").Ops) == 0 {
			t.Fatal("expected transition-overlay ops mid-pop")
		}

		app.Post(func() { mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)) })
		app.Settle()
		if ops := len(app.Find("id:transition-overlay").Ops); ops != 0 {
			t.Fatalf("transition-overlay ops after double-tap = %d, want 0", ops)
		}
		if got := visibleSceneColors(app); !reflect.DeepEqual(got, []core.Color{core.RGB(0xff0000)}) {
			t.Fatalf("visible scene colors after double-tap = %#x, want red base", got)
		}
		canvases := findCanvasChildren(app.Find("id:stage"), "transition-overlay")
		if len(canvases) != 1 || canvases[0].Parent.Style.Hidden || canvases[0].Parent.Props.PointerEvents != core.PointerEventsAuto {
			t.Fatalf("base wrapper after double-tap: count=%d hidden=%v ptr=%v",
				len(canvases), canvases[0].Parent.Style.Hidden, canvases[0].Parent.Props.PointerEvents)
		}
	})
}

func TestOpaqueOverlayPopWithTransitionSlideParity(t *testing.T) {
	const w, h = 40, 20
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	yellow := color.RGBA{R: 255, G: 255, B: 0, A: 255}
	blue := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	cyan := color.RGBA{R: 0, G: 255, B: 255, A: 255}

	base := &scene.Controller{
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
			d.SetFillColor(core.RGB(0xffff00)).FillRect(2, 2, 6, 6)
		},
	}
	opaqueOv := &scene.Controller{
		Transparent: false,
		Draw: func(d *core.Drawing, _ float64) {
			d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, w, h)
			d.SetFillColor(core.RGB(0x00ffff)).FillRect(2, 2, 6, 6)
		},
	}

	var mgr *scene.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Switch(base, nil)
		mgr.Push(opaqueOv)
		return mgr.View(scene.HostOptions{
			StageTestID:      "stage",
			TransitionTestID: "transition-overlay",
			Style:            core.Style{Width: core.Pt(w), Height: core.Pt(h)},
		})
	}, nsgotest.Size(w, h), nsgotest.ManualFrames())

	app.Post(func() { mgr.PopWithTransition(scene.Slide(200*time.Millisecond, scene.DirectionRight)) })
	app.Settle()
	app.Advance(100 * time.Millisecond)

	viewImg := renderTransitionDrawing(t, app.Find("id:transition-overlay").Drawing, w, h)
	drawD := core.NewDrawing(nil)
	mgr.Draw(drawD, core.Size{Width: w, Height: h}, 0)
	drawImg := renderTransitionDrawing(t, drawD, w, h)

	if !reflect.DeepEqual(viewImg.Pix, drawImg.Pix) {
		t.Fatal("opaque PopWithTransition(Slide) pixels differ between Manager.View and Manager.Draw")
	}
	assertPixelNear(t, drawImg, 5, 5, yellow, 2, "stationary base yellow marker revealed on left")
	assertPixelNear(t, drawImg, 15, 10, red, 2, "stationary base red revealed on left")
	assertPixelNear(t, drawImg, 25, 5, cyan, 2, "sliding-out opaque overlay cyan marker shifted +20 right")
	assertPixelNear(t, drawImg, 35, 15, blue, 2, "sliding-out opaque overlay blue on right")
}

func TestDispatchInputBlockedWhilePausedDuringPopWithTransition(t *testing.T) {
	var basePresses, baseTouches int
	baseSc := scene.NewScene(nil)
	layer := baseSc.AddLayer(scene.NewLayer("ui", scene.SpaceScreen, 0))
	d := scene.NewDrawable(nil)
	d.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 40, Height: 20}})
	d.OnPress = func(scene.HitResult, core.PressEvent) { basePresses++ }
	d.OnTouch = func(scene.HitResult, core.TouchEvent) { baseTouches++ }
	layer.AddDrawable(d)

	base := &scene.Controller{Scene: baseSc}
	ov := &scene.Controller{Transparent: true}

	var mgr *scene.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Switch(base, nil)
		mgr.Push(ov)
		return core.View{}
	})

	app.Post(func() { mgr.PopWithTransition(scene.Crossfade(200 * time.Millisecond)) })
	app.Settle()
	app.Advance(100 * time.Millisecond)

	pressEv := core.PressEvent{Position: core.Point{X: 10, Y: 10}}
	touchEv := core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 1, Position: core.Point{X: 10, Y: 10}}}}
	if mgr.DispatchPress(pressEv) || mgr.DispatchTouch(touchEv) || basePresses != 0 || baseTouches != 0 {
		t.Fatalf("paused base received input during PopWithTransition: presses=%d touches=%d", basePresses, baseTouches)
	}

	app.Advance(120 * time.Millisecond)
	if !mgr.DispatchPress(pressEv) || !mgr.DispatchTouch(touchEv) || basePresses != 1 || baseTouches != 1 {
		t.Fatalf("resumed base did not receive input: presses=%d touches=%d", basePresses, baseTouches)
	}
}

func TestThreeLevelTransparentStackAndSharedPrefixIsolation(t *testing.T) {
	const w, h = 40, 20
	var (
		mgr    *scene.Manager
		events []string
	)
	record := func(name string, transparent bool, draw func(*core.Drawing, float64)) *scene.Controller {
		return &scene.Controller{
			Transparent: transparent,
			Enter:       func(*core.Scope) { events = append(events, name+":enter") },
			Pause:       func() { events = append(events, name+":pause") },
			Resume:      func() { events = append(events, name+":resume") },
			Exit:        func() { events = append(events, name+":exit") },
			Draw:        draw,
		}
	}

	baseDraws := 0
	midDraws := 0
	topDraws := 0
	base := record("base", false, func(d *core.Drawing, _ float64) {
		baseDraws++
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, w, h)
		d.SetAlpha(0.1)
		d.Translate(100, 100)
	})
	mid := record("mid", true, func(d *core.Drawing, _ float64) {
		midDraws++
		d.Save()
		d.ResetTransform()
		d.SetAlpha(1)
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(10, 0, 10, h)
		d.Restore()
	})
	top := record("top", true, func(d *core.Drawing, _ float64) {
		topDraws++
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(25, 0, 15, h)
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Switch(base, nil)
		mgr.Push(mid)
		return core.Canvas{
			TestID: "stage",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
		}
	})

	app.Post(func() { mgr.PushWithTransition(top, scene.Slide(200*time.Millisecond, scene.DirectionLeft)) })
	app.Settle()
	app.Advance(150 * time.Millisecond)

	// Verify a single Draw pass renders each scene in the shared prefix exactly once (zero double-draw).
	baseDraws, midDraws, topDraws = 0, 0, 0
	singleD := core.NewDrawing(nil)
	app.Post(func() { mgr.Draw(singleD, core.Size{Width: w, Height: h}, 0) })
	app.Settle()
	if baseDraws != 1 || midDraws != 1 || topDraws != 1 {
		t.Fatalf("single Draw pass counts: base=%d mid=%d top=%d, want 1, 1, 1", baseDraws, midDraws, topDraws)
	}
	img75 := renderTransitionDrawing(t, singleD, w, h)
	assertPixelNear(t, img75, 5, 10, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 2, "base red")
	assertPixelNear(t, img75, 15, 10, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 2, "mid green")
	assertPixelNear(t, img75, 37, 10, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 2, "top blue isolated from base dirty state")

	app.Advance(60 * time.Millisecond)
	app.Post(func() { mgr.PopWithTransition(scene.Crossfade(200 * time.Millisecond)) })
	app.Settle()
	app.Advance(220 * time.Millisecond)

	want := []string{
		"base:enter",
		"base:pause", "mid:enter",
		"mid:pause", "top:enter",
		"top:exit", "mid:resume",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("3-level stack lifecycle = %v, want %v", events, want)
	}
}
