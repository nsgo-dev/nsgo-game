package gametest

import (
	"image"
	"image/color"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y/flash"
	"github.com/nsgo-dev/nsgo/core"
)

func solid(c color.RGBA) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}
func strobe(n, halfPeriod int, dark, light color.RGBA) []image.Image {
	frames := make([]image.Image, n)
	for i := range frames {
		if i/halfPeriod%2 == 0 {
			frames[i] = solid(dark)
		} else {
			frames[i] = solid(light)
		}
	}
	return frames
}

func TestAnalyzePhotosensitivityFlashes(t *testing.T) {
	black, white := color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	// halfPeriod is the frames each state lasts at 60 Hz; one flash is a dark-light-dark cycle.
	for _, tc := range []struct {
		name       string
		halfPeriod int
		unsafe     bool
	}{
		{"2 Hz", 15, false},
		{"3 Hz", 10, false},
		{"5 Hz", 6, true},
		{"7.5 Hz", 4, true},
	} {
		r := AnalyzePhotosensitivity(strobe(120, tc.halfPeriod, black, white), PhotosensitivityOptions{FrameRate: 60})
		if (len(r.Failures) > 0) != tc.unsafe {
			t.Fatalf("%s strobe failures=%+v", tc.name, r.Failures)
		}
		if tc.unsafe && r.Failures[0].Kind != "flash" {
			t.Fatalf("%s strobe failure kind = %q", tc.name, r.Failures[0].Kind)
		}
	}
}

func TestAnalyzePhotosensitivityIgnoresBrightFlicker(t *testing.T) {
	// Both states are above 0.8 relative luminance, so the change is not a flash however fast it is.
	r := AnalyzePhotosensitivity(strobe(120, 2, color.RGBA{240, 240, 240, 255}, color.RGBA{255, 255, 255, 255}), PhotosensitivityOptions{})
	if len(r.Failures) != 0 {
		t.Fatalf("bright flicker failures=%+v", r.Failures)
	}
}

func TestAnalyzePhotosensitivityCountsARampAsOneChange(t *testing.T) {
	// A fade from black to white over 10 frames and back, twice a second, is two flashes a second.
	frames := make([]image.Image, 120)
	for i := range frames {
		step := i % 30
		if step > 15 {
			step = 30 - step
		}
		v := uint8(min(255, step*255/10))
		frames[i] = solid(color.RGBA{v, v, v, 255})
	}
	if r := AnalyzePhotosensitivity(frames, PhotosensitivityOptions{}); len(r.Failures) != 0 {
		t.Fatalf("ramp failures=%+v", r.Failures)
	}
}

func TestAnalyzePhotosensitivityReportsPatternsAfterAFlash(t *testing.T) {
	frames := strobe(60, 4, color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255})
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			if x%2 == 1 {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	frames = append(frames, img)
	r := AnalyzePhotosensitivity(frames, PhotosensitivityOptions{})
	if len(r.Failures) != 2 || r.Failures[0].Kind != "flash" || r.Failures[1].Kind != "pattern" || r.Failures[1].FirstFrame != 60 {
		t.Fatalf("report=%+v", r)
	}
}

func TestAnalyzePhotosensitivityStripePattern(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			if x%2 == 0 {
				img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	r := AnalyzePhotosensitivity([]image.Image{img}, PhotosensitivityOptions{})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "pattern" {
		t.Fatalf("report=%+v", r)
	}
}

func TestAnalyzePhotosensitivityHorizontalStripePattern(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := 0; y < 20; y++ {
		c := color.RGBA{0, 0, 0, 255}
		if y%2 == 1 {
			c = color.RGBA{255, 255, 255, 255}
		}
		for x := 0; x < 20; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	r := AnalyzePhotosensitivity([]image.Image{img}, PhotosensitivityOptions{})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "pattern" {
		t.Fatalf("horizontal stripes report=%+v", r)
	}
}

func TestAnalyzePhotosensitivityRedFlashIsoLuminant(t *testing.T) {
	// Mid-gray (128,128,128) has relative luminance ~0.2159 and pure red (255,0,0)
	// has relative luminance ~0.2126 (delta ~0.003 << 0.1), so luminance-only checks
	// miss it; red-flash analysis must flag 5 Hz and pass 2 Hz.
	gray := color.RGBA{128, 128, 128, 255}
	red := color.RGBA{255, 0, 0, 255}

	r5 := AnalyzePhotosensitivity(strobe(120, 6, gray, red), PhotosensitivityOptions{FrameRate: 60})
	if len(r5.Failures) != 1 || r5.Failures[0].Kind != "red_flash" {
		t.Fatalf("5 Hz iso-luminant red strobe report=%+v, want single red_flash failure", r5)
	}
	if !strings.Contains(r5.Failures[0].String(), "red_flash") {
		t.Fatalf("failure string = %q", r5.Failures[0].String())
	}

	r2 := AnalyzePhotosensitivity(strobe(120, 15, gray, red), PhotosensitivityOptions{FrameRate: 60})
	if !r2.OK() {
		t.Fatalf("2 Hz red strobe report=%+v, want OK", r2)
	}
}

func TestAnalyzePhotosensitivityAreaThreshold(t *testing.T) {
	black := color.RGBA{0, 0, 0, 255}
	white := color.RGBA{255, 255, 255, 255}
	bg := color.RGBA{96, 96, 96, 255}

	partialStrobe := func(patchW, patchH int) []image.Image {
		frames := make([]image.Image, 120)
		for i := range frames {
			img := image.NewRGBA(image.Rect(0, 0, 20, 20))
			c := black
			if (i/6)%2 == 1 {
				c = white
			}
			for y := 0; y < 20; y++ {
				for x := 0; x < 20; x++ {
					if x < patchW && y < patchH {
						img.SetRGBA(x, y, c)
					} else {
						img.SetRGBA(x, y, bg)
					}
				}
			}
			frames[i] = img
		}
		return frames
	}

	// 10% of screen area (10x4 out of 20x20 = 40/400 = 10%) and exactly 25% (10x10) stay within the default limit of 25%.
	for _, size := range [][2]int{{10, 4}, {10, 10}} {
		if r := AnalyzePhotosensitivity(partialStrobe(size[0], size[1]), PhotosensitivityOptions{FrameRate: 60}); !r.OK() {
			t.Fatalf("%dx%d area strobe failures=%+v, want OK", size[0], size[1], r.Failures)
		}
	}
	// 30% of screen area (11x11 out of 20x20 = 121/400) exceeds it.
	r := AnalyzePhotosensitivity(partialStrobe(11, 11), PhotosensitivityOptions{FrameRate: 60})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "flash" || r.Failures[0].Area != 121.0/400 || r.Failures[0].Flashes != 5 {
		t.Fatalf("30%% area strobe report=%+v, want flash failure", r)
	}
	// A 20% limit, XAG 118's, fails the quarter.
	r = AnalyzePhotosensitivity(partialStrobe(10, 10), PhotosensitivityOptions{FrameRate: 60, Area: 0.2})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "flash" || r.Analysis.AreaLimit != 0.2 {
		t.Fatalf("25%% area strobe under a 20%% limit report=%+v, want flash failure", r)
	}
	// On a desktop the 10% patch fills more than a quarter of a 10 degree field, a third of the frame across.
	r = AnalyzePhotosensitivity(partialStrobe(10, 4), PhotosensitivityOptions{FrameRate: 60, Viewing: flash.ViewingDesktop})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "flash" || !strings.Contains(r.Failures[0].Summary, "10-degree field") {
		t.Fatalf("10%% area strobe on desktop report=%+v, want flash failure", r)
	}

	// Out-of-phase split screen: left 25% dark->light while right 25% light->dark
	// keeps mean frame luminance constant, but 50% of screen area strobes at 5 Hz.
	split := make([]image.Image, 120)
	for i := range split {
		img := image.NewRGBA(image.Rect(0, 0, 20, 20))
		left, right := black, white
		if (i/6)%2 == 1 {
			left, right = white, black
		}
		for y := 0; y < 20; y++ {
			for x := 0; x < 20; x++ {
				switch {
				case x < 5:
					img.SetRGBA(x, y, left)
				case x >= 15:
					img.SetRGBA(x, y, right)
				default:
					img.SetRGBA(x, y, bg)
				}
			}
		}
		split[i] = img
	}
	rSplit := AnalyzePhotosensitivity(split, PhotosensitivityOptions{FrameRate: 60})
	if len(rSplit.Failures) != 1 || rSplit.Failures[0].Kind != "flash" {
		t.Fatalf("out-of-phase split-screen strobe report=%+v, want flash failure", rSplit)
	}
}

func TestPhotosensitivityStreamingAndGoldenIntegration(t *testing.T) {
	ps := NewPhotosensitivity(PhotosensitivityOptions{FrameRate: 60})
	for i := range 60 {
		var d core.Drawing
		c := core.RGB(0x101010)
		if (i/15)%2 == 1 { // 2 Hz safe
			c = core.RGB(0xf0f0f0)
		}
		d.SetFillColor(c).FillRect(0, 0, 16, 16)
		ps.AddDrawing(16, 16, &d)
	}
	if ps.FrameCount() != 60 {
		t.Fatalf("FrameCount = %d, want 60", ps.FrameCount())
	}
	ps.Assert(t)

	// Verify AssertGoldenAt records frames into Photosensitivity while comparing goldens.
	goldenPath := filepath.Join(t.TempDir(), "frame.png")
	frame := solid(color.RGBA{80, 120, 160, 255})
	if _, _, err := CompareGolden(frame, goldenPath, true); err != nil {
		t.Fatal(err)
	}
	psGolden := NewPhotosensitivity(PhotosensitivityOptions{FrameRate: 60})
	psGolden.AssertGoldenAt(t, goldenPath, frame)
	if psGolden.FrameCount() != 1 || !psGolden.Report().OK() {
		t.Fatalf("psGolden frameCount=%d report=%+v", psGolden.FrameCount(), psGolden.Report())
	}
}

func TestPhotosensitivityEdgeCases(t *testing.T) {
	// Non-finite or non-positive FrameRate defaults safely to 60 Hz.
	black := color.RGBA{0, 0, 0, 255}
	white := color.RGBA{255, 255, 255, 255}
	for _, fps := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -30, 0} {
		r := AnalyzePhotosensitivity(strobe(120, 6, black, white), PhotosensitivityOptions{FrameRate: fps})
		if len(r.Failures) != 1 || r.Failures[0].Kind != "flash" {
			t.Fatalf("FrameRate=%v on 5 Hz strobe report=%+v, want flash failure", fps, r)
		}
	}

	// Nil and zero-sized frames must not panic: leading ones are skipped and later ones repeat the frame on screen. A frame whose size differs from the first is an error failure at its own index.
	ps := NewPhotosensitivity(PhotosensitivityOptions{FrameRate: 60})
	ps.Add(nil)
	ps.Add(image.NewRGBA(image.Rect(0, 0, 0, 0)))
	ps.Add(image.NewRGBA(image.Rect(0, 0, 128, 128)))
	ps.Add(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	ps.Add(nil)
	ps.Add(image.NewRGBA(image.Rect(0, 0, 16, 8)))
	r := ps.Report()
	if ps.FrameCount() != 6 || r.Analysis.Frames != 4 || len(r.Failures) != 2 {
		t.Fatalf("edge-case stream frameCount=%d report=%+v", ps.FrameCount(), r)
	}
	for i, frame := range []int{3, 5} {
		if f := r.Failures[i]; f.Kind != "error" || f.FirstFrame != frame || f.LastFrame != frame || !strings.Contains(f.Summary, "the first frame is 128x128") {
			t.Fatalf("failure %d = %+v, want an error at frame %d", i, f, frame)
		}
	}

	// Invalid options other than the frame rate are reported, not silently replaced.
	bad := AnalyzePhotosensitivity(strobe(10, 6, black, white), PhotosensitivityOptions{Area: 2})
	if len(bad.Failures) != 1 || bad.Failures[0].Kind != "error" || !strings.Contains(bad.Failures[0].Summary, "area") {
		t.Fatalf("invalid area report=%+v, want an error failure", bad)
	}
}

func TestAnalyzePhotosensitivityReportsEveryWindow(t *testing.T) {
	black, white := color.RGBA{0, 0, 0, 255}, color.RGBA{255, 255, 255, 255}
	// Two seconds of 5 Hz strobe, two seconds still, two more of strobe, after two leading nil frames: two flash failures, in the caller's frame indices.
	frames := []image.Image{nil, nil}
	frames = append(frames, strobe(120, 6, black, white)...)
	frames = append(frames, strobe(120, 120, black, black)...)
	frames = append(frames, strobe(120, 6, black, white)...)
	r := AnalyzePhotosensitivity(frames, PhotosensitivityOptions{})
	if len(r.Failures) != 2 || r.Failures[0].Kind != "flash" || r.Failures[1].Kind != "flash" {
		t.Fatalf("report=%+v, want two flash failures", r.Failures)
	}
	if f := r.Failures[0]; f.FirstFrame != 2 || f.LastFrame < 121 || f.LastFrame >= 242 {
		t.Fatalf("first failure %+v", f)
	}
	if f := r.Failures[1]; f.FirstFrame <= r.Failures[0].LastFrame || f.LastFrame != len(frames)-1 || f.Flashes != 5 || f.Area != 1 {
		t.Fatalf("second failure %+v", f)
	}
}

func TestAnalyzePhotosensitivityRedFlashFollowsWCAG22(t *testing.T) {
	// Two reds of one chromaticity whose luminance differs by 0.09: WCAG 2.0's red excess changes by 0.42, WCAG 2.2's u'v' chromaticity not at all.
	frames := strobe(120, 6, color.RGBA{255, 0, 0, 255}, color.RGBA{200, 0, 0, 255})
	if r := AnalyzePhotosensitivity(frames, PhotosensitivityOptions{}); !r.OK() {
		t.Fatalf("WCAG 2.2 report=%+v, want OK", r)
	}
	r := AnalyzePhotosensitivity(frames, PhotosensitivityOptions{Red: flash.RedWCAG20})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "red_flash" {
		t.Fatalf("WCAG 2.0 report=%+v, want a red_flash failure", r)
	}
}

func TestAnalyzePhotosensitivityLowContrastPattern(t *testing.T) {
	// 2-px stripes of relative luminance 0.20 and 0.35 differ by 0.15: a pattern under BT.1702, missed by a 0.5 step between neighbours.
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{124, 124, 124, 255}
			if x/2%2 == 1 {
				c = color.RGBA{160, 160, 160, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	r := AnalyzePhotosensitivity([]image.Image{img}, PhotosensitivityOptions{})
	if len(r.Failures) != 1 || r.Failures[0].Kind != "pattern" || !strings.Contains(r.Failures[0].Summary, "10 light-dark stripe pairs, stationary") {
		t.Fatalf("report=%+v, want a stationary pattern failure", r)
	}
	if r := AnalyzePhotosensitivity([]image.Image{img}, PhotosensitivityOptions{SkipPatterns: true}); !r.OK() {
		t.Fatalf("SkipPatterns report=%+v, want OK", r)
	}
}
