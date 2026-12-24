package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	smokeMinNonBlankRatio = 0.02
	smokeMinFrameDiff     = 0.001
)

// TestMobileSmoke runs Star Catcher (ch09-ship) on a real platform target (such
// as ios_simulator or android): launches the app, presses Start, touches the
// right half of the game view, advances ~1 second, verifies the rendered frames
// are non-blank and change as the basket moves right, and saves a screenshot
// under .nsgo/test/screenshots/<target>.
func TestMobileSmoke(t *testing.T) {
	if nsgotest.Target() == "" {
		t.Skip("mobile smoke test runs only under nsgo test -target")
	}

	var s *starCatcher
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = newStarCatcher(cx, 1)
		return s.view()
	})
	if s == nil {
		t.Fatal("starCatcher instance was not initialized")
	}

	app.Find("title")
	app.Press("role:button Start")
	app.Find("hud")
	app.Advance(100 * time.Millisecond)

	var startLane int
	var startX float32
	var phaseVal phase
	app.Post(func() {
		phaseVal = s.phase.GetUntracked()
		startLane = s.world.basketLane
		startX = s.world.basketX
	})
	app.Settle()

	if phaseVal != phasePlaying {
		t.Fatalf("phase after pressing Start = %v, want phasePlaying", phaseVal)
	}

	beforeImg := decodeSmokePNG(t, "before", app.CapturePNG())
	beforeRatio := assertSmokeFrameNonBlank(t, "before", beforeImg)

	viewBounds := app.Find("id:game-view").Bounds()
	if !(viewBounds.Size.Width > 0) || !(viewBounds.Size.Height > 0) {
		t.Fatalf("game-view has empty bounds %+v", viewBounds)
	}
	rightTouch := core.Point{
		X: viewBounds.Size.Width * 0.75,
		Y: viewBounds.Size.Height * 0.65,
	}

	// Touch the right half of the game view to step the basket right, then
	// advance to roughly one second of active gameplay.
	app.LongPressAt("id:game-view", rightTouch)
	app.Advance(300 * time.Millisecond)

	var movedLane int
	var movedX float32
	app.Post(func() {
		phaseVal = s.phase.GetUntracked()
		movedLane = s.world.basketLane
		movedX = s.world.basketX
	})
	app.Settle()

	if phaseVal != phasePlaying {
		t.Fatalf("phase after touch input = %v, want phasePlaying", phaseVal)
	}
	if movedLane <= startLane || !(movedX > startX+2) {
		t.Fatalf("touch input on right half did not move the basket: lane %d->%d, x %.1f->%.1f (touch=%+v)",
			startLane, movedLane, startX, movedX, rightTouch)
	}

	afterImg := decodeSmokePNG(t, "after", app.CapturePNG())
	afterRatio := assertSmokeFrameNonBlank(t, "after", afterImg)
	diff := smokeFrameDiffRatio(beforeImg, afterImg)
	if !(diff >= smokeMinFrameDiff) {
		t.Fatalf("captured frame barely changed after touch input (diff=%.4f, want >= %.4f)", diff, smokeMinFrameDiff)
	}
	t.Logf("ch09-ship smoke ok on %s: lane %d->%d x %.1f->%.1f nonBlank=%.3f/%.3f diff=%.4f",
		nsgotest.Target(), startLane, movedLane, startX, movedX, beforeRatio, afterRatio, diff)

	app.Screenshot("ch09-ship-smoke")
}

func decodeSmokePNG(t *testing.T, label string, raw []byte) image.Image {
	t.Helper()
	if len(raw) == 0 {
		t.Fatalf("%s capture returned empty PNG", label)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("%s capture is not a valid PNG: %v", label, err)
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		t.Fatalf("%s capture has empty bounds %v", label, b)
	}
	return img
}

func assertSmokeFrameNonBlank(t *testing.T, label string, img image.Image) float64 {
	t.Helper()
	ratio := smokeNonDominantRatio(img)
	if !(ratio >= smokeMinNonBlankRatio) {
		t.Fatalf("%s frame looks blank or uniform (non-dominant pixel share %.4f < %.4f)", label, ratio, smokeMinNonBlankRatio)
	}
	return ratio
}

func smokeNonDominantRatio(img image.Image) float64 {
	b := img.Bounds()
	stepX := max(1, b.Dx()/320)
	stepY := max(1, b.Dy()/320)

	type bucket struct{ r, g, b uint8 }
	counts := make(map[bucket]int, 64)
	var dominant bucket
	maxCount := 0
	total := 0

	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			k := bucket{c.R >> 3, c.G >> 3, c.B >> 3}
			counts[k]++
			if counts[k] > maxCount {
				maxCount = counts[k]
				dominant = k
			}
			total++
		}
	}
	if total == 0 {
		return 0
	}
	domR := int(dominant.r<<3) + 4
	domG := int(dominant.g<<3) + 4
	domB := int(dominant.b<<3) + 4

	differing := 0
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
			if absInt(int(c.R)-domR)+absInt(int(c.G)-domG)+absInt(int(c.B)-domB) > 24 {
				differing++
			}
		}
	}
	return float64(differing) / float64(total)
}

func smokeFrameDiffRatio(a, b image.Image) float64 {
	ba, bb := a.Bounds(), b.Bounds()
	if ba.Dx() != bb.Dx() || ba.Dy() != bb.Dy() || ba.Dx() == 0 || ba.Dy() == 0 {
		return 1
	}
	stepX := max(1, ba.Dx()/320)
	stepY := max(1, ba.Dy()/320)
	total, changed := 0, 0
	for y := 0; y < ba.Dy(); y += stepY {
		for x := 0; x < ba.Dx(); x += stepX {
			ca := color.RGBAModel.Convert(a.At(ba.Min.X+x, ba.Min.Y+y)).(color.RGBA)
			cb := color.RGBAModel.Convert(b.At(bb.Min.X+x, bb.Min.Y+y)).(color.RGBA)
			if absInt(int(ca.R)-int(cb.R))+absInt(int(ca.G)-int(cb.G))+absInt(int(ca.B)-int(cb.B)) > 18 {
				changed++
			}
			total++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(changed) / float64(total)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestFrameBlankCheckHelpers(t *testing.T) {
	solid := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			solid.SetRGBA(x, y, color.RGBA{R: 2, G: 6, B: 23, A: 255})
		}
	}
	if r := smokeNonDominantRatio(solid); r != 0 {
		t.Fatalf("solid frame non-dominant ratio = %.4f, want 0", r)
	}

	scene := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			c := color.RGBA{R: 11, G: 16, B: 38, A: 255}
			if y >= 75 {
				c = color.RGBA{R: 30, G: 41, B: 59, A: 255}
			}
			scene.SetRGBA(x, y, c)
		}
	}
	if r := smokeNonDominantRatio(scene); !(r >= smokeMinNonBlankRatio) {
		t.Fatalf("scene frame ratio = %.4f, want >= %.4f", r, smokeMinNonBlankRatio)
	}
	if d := smokeFrameDiffRatio(solid, scene); !(d >= smokeMinFrameDiff) {
		t.Fatalf("frame diff ratio = %.4f, want >= %.4f", d, smokeMinFrameDiff)
	}
}
