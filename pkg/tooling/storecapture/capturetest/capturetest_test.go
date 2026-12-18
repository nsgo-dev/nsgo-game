package capturetest_test

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture/capturetest"
	"github.com/nsgo-dev/nsgo/core"
)

// galleryProject writes a project whose capture plan has a sceneless gallery shot at frame, and returns its directory.
func galleryProject(t *testing.T, frame int) string {
	t.Helper()
	dir := t.TempDir()
	plan := fmt.Sprintf("version: 1\nshots:\n  - name: gallery\n    frame: %d\n    output: gallery\n    sizes:\n      - width: 1280\n        height: 720\n", frame)
	if err := os.MkdirAll(filepath.Join(dir, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(storecapture.DefaultPlanPath)), []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runner is a game whose one square moves 4 points to the right each step, drawn over a dark background.
type runner struct {
	x, steps int
	shift    int
	blank    bool
	endAt    int
}

func (r *runner) game() capturetest.GalleryGame {
	return capturetest.GalleryGame{
		Step: func(step int, _ time.Duration, input replay.ActionSource) error {
			if input != nil {
				return fmt.Errorf("input = %v, want nil for a shot without a recording", input)
			}
			r.steps++
			r.x += 4
			if r.endAt > 0 && step >= r.endAt {
				return fmt.Errorf("game over: %w", storecapture.ErrRunEnded)
			}
			return nil
		},
		Draw: func(size storecapture.Size) *core.Drawing {
			var d core.Drawing
			d.SetFillColor(core.RGB(0x101820)).FillRect(0, 0, float32(size.Width), float32(size.Height))
			if !r.blank {
				d.SetFillColor(core.RGB(0xf2aa4c)).FillRect(float32(r.x+r.shift), 300, 120, 120)
			}
			return &d
		},
		Render: gametest.RenderOptions{Background: color.RGBA{A: 255}},
	}
}

func TestAssertGalleryCoverCapturesThenReproducesTheCover(t *testing.T) {
	t.Setenv("GOLDEN_DIFF_DIR", "")
	dir := galleryProject(t, 30)
	cover := filepath.Join(dir, "store", "media", "gallery-1280x720.png")

	t.Setenv("UPDATE_GOLDEN", "1")
	r := &runner{}
	capturetest.AssertGalleryCover(t, dir, r.game())
	if r.steps != 30 {
		t.Fatalf("the game stepped %d times, want the plan's frame 30", r.steps)
	}
	data, err := os.ReadFile(cover)
	if err != nil {
		t.Fatalf("the cover was not written: %v", err)
	}
	if err := storecapture.CheckGalleryPNG(data, cover); err != nil {
		t.Fatal(err)
	}

	t.Setenv("UPDATE_GOLDEN", "")
	capturetest.AssertGalleryCover(t, dir, (&runner{}).game())

	failed, msg := runFailingSubtest(t, func(tb testing.TB) {
		capturetest.AssertGalleryCover(tb, dir, (&runner{shift: 40}).game())
	})
	if !failed || !strings.Contains(msg, "differs from its capture in") {
		t.Fatalf("a moved square: failed=%v %q, want drift reported", failed, msg)
	}
	for _, p := range []string{"gallery-1280x720.got.png", "gallery-1280x720.diff.png"} {
		if _, err := os.Stat(filepath.Join(dir, "store", "media", p)); err != nil {
			t.Errorf("drift did not leave %s beside the cover: %v", p, err)
		}
	}
}

func TestAssertGalleryCoverRefusesBlankFramesAndEndedRuns(t *testing.T) {
	t.Setenv("UPDATE_GOLDEN", "1")
	for name, c := range map[string]struct {
		game *runner
		want string
	}{
		"blank frame":   {&runner{blank: true}, "is blank"},
		"run ended":     {&runner{endAt: 12}, "the run ended at step 12, before frame 30"},
		"missing frame": {&runner{endAt: 30}, "the run ended at step 30, at frame 30"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := galleryProject(t, 30)
			failed, msg := runFailingSubtest(t, func(tb testing.TB) {
				capturetest.AssertGalleryCover(tb, dir, c.game.game())
			})
			if !failed || !strings.Contains(msg, c.want) {
				t.Fatalf("failed=%v %q, want it to fail with %q", failed, msg, c.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "store", "media", "gallery-1280x720.png")); !os.IsNotExist(err) {
				t.Fatalf("a refused capture wrote the cover (stat: %v)", err)
			}
		})
	}
}

func TestAssertGalleryCoverNeedsAGalleryShot(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan := "version: 1\nshots:\n  - name: title\n    output: title\n    sizes:\n      - preset: itch_cover\n"
	if err := os.WriteFile(filepath.Join(dir, "store", "capture.yaml"), []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
	failed, msg := runFailingSubtest(t, func(tb testing.TB) {
		capturetest.AssertGalleryCover(tb, dir, (&runner{}).game())
	})
	if !failed || !strings.Contains(msg, `shot "gallery" not found`) {
		t.Fatalf("failed=%v %q, want the missing gallery shot named", failed, msg)
	}
}

// A Step or Draw that fails the test ends the render too, rather than leaving storecapture.Render's goroutine waiting forever for the test's goroutine that is gone.
func TestAssertGalleryCoverStopsTheRenderWhenTheGameFailsTheTest(t *testing.T) {
	t.Setenv("UPDATE_GOLDEN", "1")
	dir := galleryProject(t, 30)
	steps := 0
	failed, msg := runFailingSubtest(t, func(tb testing.TB) {
		capturetest.AssertGalleryCover(tb, dir, capturetest.GalleryGame{
			Step: func(step int, _ time.Duration, _ replay.ActionSource) error {
				steps++
				if step == 5 {
					tb.Fatalf("step %d failed", step)
				}
				return nil
			},
			Draw: func(storecapture.Size) *core.Drawing { return nil },
		})
	})
	if !failed || msg != "step 5 failed" {
		t.Fatalf("failed=%v %q, want it to fail at step 5", failed, msg)
	}
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(10 * time.Second); ; {
		stacks := string(buf[:runtime.Stack(buf, true)])
		if !strings.Contains(stacks, "storecapture.Render(") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("storecapture.Render is still running after the test failed:\n%s", stacks)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if steps != 5 {
		t.Fatalf("the game stepped %d times, want none after it failed the test at step 5", steps)
	}
}

func TestAssertGalleryCoverWithImage(t *testing.T) {
	t.Setenv("GOLDEN_DIFF_DIR", "")
	dir := galleryProject(t, 5)
	makeGame := func(shift int) capturetest.GalleryGame {
		return capturetest.GalleryGame{
			Step: func(int, time.Duration, replay.ActionSource) error { return nil },
			Image: func(size storecapture.Size) image.Image {
				img := image.NewRGBA(image.Rect(0, 0, size.Width, size.Height))
				draw.Draw(img, img.Bounds(), &image.Uniform{C: color.RGBA{R: 0x10, G: 0x18, B: 0x20, A: 0xff}}, image.Point{}, draw.Src)
				draw.Draw(img, image.Rect(100+shift, 100, 260+shift, 260), &image.Uniform{C: color.RGBA{R: 0xf2, G: 0xaa, B: 0x4c, A: 0xff}}, image.Point{}, draw.Src)
				return img
			},
		}
	}

	t.Setenv("UPDATE_GOLDEN", "1")
	capturetest.AssertGalleryCover(t, dir, makeGame(0))

	t.Setenv("UPDATE_GOLDEN", "")
	capturetest.AssertGalleryCover(t, dir, makeGame(0))

	failed, msg := runFailingSubtest(t, func(tb testing.TB) {
		capturetest.AssertGalleryCover(tb, dir, makeGame(50))
	})
	if !failed || !strings.Contains(msg, "differs from its capture in") {
		t.Fatalf("shifted Image: failed=%v %q, want drift reported", failed, msg)
	}

	// Setting both Draw and Image is rejected.
	failed, msg = runFailingSubtest(t, func(tb testing.TB) {
		g := makeGame(0)
		g.Draw = func(storecapture.Size) *core.Drawing { return nil }
		capturetest.AssertGalleryCover(tb, dir, g)
	})
	if !failed || !strings.Contains(msg, "exactly one of Draw or Image") {
		t.Fatalf("both Draw and Image: failed=%v %q, want validation error", failed, msg)
	}
}

// failingTB is a testing.TB whose Fatal and Fatalf note the failure and stop the goroutine, as testing.T's do, so a test can watch AssertGalleryCover fail.
type failingTB struct {
	testing.TB
	failed bool
	msg    string
}

func (f *failingTB) Helper() {}

func (f *failingTB) Fatal(args ...any) {
	f.failed, f.msg = true, fmt.Sprint(args...)
	runtime.Goexit()
}

func (f *failingTB) Fatalf(format string, args ...any) {
	f.failed, f.msg = true, fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (f *failingTB) Errorf(format string, args ...any) {
	f.failed, f.msg = true, fmt.Sprintf(format, args...)
}

// runFailingSubtest runs fn on a goroutine of its own with a failingTB and reports whether it failed and why.
func runFailingSubtest(t *testing.T, fn func(tb testing.TB)) (failed bool, msg string) {
	t.Helper()
	tb := &failingTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(tb)
	}()
	<-done
	return tb.failed, tb.msg
}
