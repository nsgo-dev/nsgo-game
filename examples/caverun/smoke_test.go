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
	// smokeMaxMoveHolds bounds how many d-pad holds the smoke test gives a slow (software-emulated) device to move the player.
	smokeMaxMoveHolds = 5
)

// TestMobileSmoke runs Cave Run on a real platform target (such as ios_simulator
// or android): launches the app, waits for level resources, presses Play, sends
// native touch input to the on-screen d-pad, advances ~1 second, verifies the
// rendered frames are non-blank and change as the explorer moves, and saves a
// screenshot under .nsgo/test/screenshots/<target>.
func TestMobileSmoke(t *testing.T) {
	if nsgotest.Target() == "" {
		t.Skip("mobile smoke test runs only under nsgo test -target")
	}

	var g *caveRun
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWithHook(cx, func(c *caveRun) { g = c })
	})
	if g == nil {
		t.Fatal("caveRun instance was not initialized")
	}

	deadline := time.Now().Add(15 * time.Second)
	var loaded bool
	var loadErr error
	for time.Now().Before(deadline) {
		app.Post(func() {
			loaded = g.levelLoaded.GetUntracked()
			loadErr = g.levelErr.GetUntracked()
		})
		app.Settle()
		if loaded || loadErr != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if loadErr != nil {
		t.Fatalf("level group failed to load from resources: %v", loadErr)
	}
	if !loaded {
		t.Fatal("level group did not finish loading from resources")
	}

	if !app.Exists("id:title-menu") {
		t.Fatal("expected id:title-menu on launch")
	}
	app.Press("id:start-btn")
	app.Advance(300 * time.Millisecond)

	var phase gamePhase
	var startX float32
	var rightPoint core.Point
	app.Post(func() {
		phase = g.phase.GetUntracked()
		if g.level != nil && g.level.playerBody != nil {
			startX = g.level.playerBody.Bounds().X
		}
		for _, c := range g.touch.Controls() {
			if c.ID == "move" {
				f := c.Frame
				rightPoint = core.Point{
					X: f.Origin.X + f.Size.Width/2 + f.Size.Width*0.35,
					Y: f.Origin.Y + f.Size.Height/2,
				}
				break
			}
		}
	})
	app.Settle()

	if phase != phasePlaying {
		t.Fatalf("phase after pressing Start = %v, want phasePlaying", phase)
	}
	if rightPoint == (core.Point{}) {
		t.Fatal("touch d-pad control \"move\" had an empty frame")
	}

	beforeImg := decodeSmokePNG(t, "before", app.CapturePNG())
	beforeRatio := assertSmokeFrameNonBlank(t, "before", beforeImg)

	// Hold a native touch on the right side of the d-pad while advancing the simulation (~700ms hold inside LongPressAt + 300ms follow-through ≈ 1s). A software-emulated Android device (TCG) can run only a frame or two of the game in that wall-clock window, so hold again, up to smokeMaxMoveHolds times, until the player has moved or the phase changes.
	var movedX float32
	for range smokeMaxMoveHolds {
		app.LongPressAt("id:game-view", rightPoint)
		app.Advance(300 * time.Millisecond)

		app.Post(func() {
			phase = g.phase.GetUntracked()
			if g.level != nil && g.level.playerBody != nil {
				movedX = g.level.playerBody.Bounds().X
			}
		})
		app.Settle()
		if phase != phasePlaying || movedX > startX+2 {
			break
		}
	}

	if phase != phasePlaying {
		t.Fatalf("phase after touch input = %v, want phasePlaying", phase)
	}
	if !(movedX > startX+2) {
		t.Fatalf("touch input on d-pad did not move the player: startX=%.1f movedX=%.1f (point=%+v)", startX, movedX, rightPoint)
	}

	afterImg := decodeSmokePNG(t, "after", app.CapturePNG())
	afterRatio := assertSmokeFrameNonBlank(t, "after", afterImg)
	diff := smokeFrameDiffRatio(beforeImg, afterImg)
	if !(diff >= smokeMinFrameDiff) {
		t.Fatalf("captured frame barely changed after touch input (diff=%.4f, want >= %.4f)", diff, smokeMinFrameDiff)
	}
	t.Logf("caverun smoke ok on %s: x %.1f->%.1f nonBlank=%.3f/%.3f diff=%.4f",
		nsgotest.Target(), startX, movedX, beforeRatio, afterRatio, diff)

	app.Screenshot("caverun-smoke")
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

// smokeNonDominantRatio returns the share of sampled pixels whose RGB differs
// noticeably from the frame's dominant color bucket. A solid-color frame or one
// showing only a tiny system status bar stays well below smokeMinNonBlankRatio.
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
			solid.SetRGBA(x, y, color.RGBA{R: 11, G: 13, B: 23, A: 255})
		}
	}
	if r := smokeNonDominantRatio(solid); r != 0 {
		t.Fatalf("solid frame non-dominant ratio = %.4f, want 0", r)
	}

	// Simulate a tiny status bar (0.5% of pixels) over a blank frame: still rejected.
	statusOnly := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			c := color.RGBA{R: 11, G: 13, B: 23, A: 255}
			if y == 0 && x < 50 {
				c = color.RGBA{R: 255, G: 255, B: 255, A: 255}
			}
			statusOnly.SetRGBA(x, y, c)
		}
	}
	if r := smokeNonDominantRatio(statusOnly); !(r < smokeMinNonBlankRatio) {
		t.Fatalf("status-bar-only frame ratio = %.4f, want < %.4f", r, smokeMinNonBlankRatio)
	}

	// Non-blank rendered frame with distinct artwork region passes and differs from solid.
	scene := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			c := color.RGBA{R: 11, G: 13, B: 23, A: 255}
			if x >= 20 && x < 70 && y >= 20 && y < 70 {
				c = color.RGBA{R: 56, G: 217, B: 217, A: 255}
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
	if d := smokeFrameDiffRatio(scene, scene); d != 0 {
		t.Fatalf("identical frame diff ratio = %.4f, want 0", d)
	}
}
