// Package capturetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package capturetest checks in tests that a store capture plan's shots still reproduce their committed images, for games that draw through their own code rather than a scene, such as the project templates' gallery covers.
package capturetest

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo/core"
)

// GalleryTolerance is the share of a gallery cover's pixels that may differ from its capture before AssertGalleryCover reports drift. It absorbs the floating-point differences between CPU architectures, such as fused multiply-adds on arm64, and nothing a person would see.
const GalleryTolerance = 0.001

// GalleryGame is a game that draws through its own code rather than a scene, as the project templates do, for AssertGalleryCover to capture its gallery shot. Its functions run on the test's goroutine, so they may drive an nsgotest.App and fail the test. Exactly one of Draw and Image is set.
type GalleryGame struct {
	// Step advances the game one fixed step of dt. input is the shot's input recording, or nil when it has none. It returns an error wrapping storecapture.ErrRunEnded once the run is over, such as on a game over, so a shot whose frame comes later fails.
	Step func(step int, dt time.Duration, input replay.ActionSource) error
	// Draw returns what a 2D canvas game shows at size, in points of one pixel each: the game alone, without debug overlays or editor UI. Mutually exclusive with Image.
	Draw func(size storecapture.Size) *core.Drawing
	// Image returns an already-rasterized image of what the game shows at size, such as a 3D gpu.View read back with nsgotest.App.GPUReadPixels. Mutually exclusive with Draw.
	Image func(size storecapture.Size) image.Image
	// Render configures the 2D rasterizer when Draw is set, such as the background behind the drawing.
	Render gametest.RenderOptions
}

// AssertGalleryCover renders the storecapture.GalleryShot of the capture plan at storecapture.DefaultPlanPath under project through storecapture.Render, drawing it with game, and compares the image with the one committed under storecapture.DefaultMediaDir. It fails t when they differ in more than GalleryTolerance of their pixels, writing <cover>.got.png and <cover>.diff.png beside the cover (or under GOLDEN_DIFF_DIR), and when the shot is missing, its frame is blank or the run ends before it. With -update-golden or UPDATE_GOLDEN=1 it writes the capture as the cover instead.
func AssertGalleryCover(t testing.TB, project string, game GalleryGame) {
	t.Helper()
	if game.Step == nil || (game.Draw == nil) == (game.Image == nil) {
		t.Fatal("capturetest: GalleryGame needs Step and exactly one of Draw or Image")
	}
	planPath := filepath.Join(project, filepath.FromSlash(storecapture.DefaultPlanPath))
	plan, err := storecapture.LoadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	shot, err := plan.FilterShot(storecapture.GalleryShot)
	if err != nil {
		t.Fatalf("%s: %v", planPath, err)
	}
	img := shot.Images()[0]
	cover := filepath.Join(project, filepath.FromSlash(storecapture.DefaultMediaDir), filepath.FromSlash(img.Path))

	// storecapture.Render runs a shot on a goroutine of its own; calls carries each of game's functions to the test's goroutine, which runs them while it waits for the render to finish. When one of them fails the test, its goroutine exits and closes stop, so onTest reports false and the render stops instead of waiting forever for a goroutine that is gone.
	calls := make(chan func())
	stop := make(chan struct{})
	defer close(stop)
	onTest := func(f func()) bool {
		ran := make(chan struct{})
		select {
		case calls <- func() {
			defer close(ran)
			f()
		}:
		case <-stop:
			return false
		}
		<-ran
		return true
	}
	errStopped := errors.New("capturetest: the test stopped")
	out := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- storecapture.Render(context.Background(), shot, out,
			storecapture.WithProjectDir(project),
			storecapture.WithStepFunc(func(_ storecapture.Shot, step int, dt time.Duration, _ *sceneformat.BuiltScene, input replay.ActionSource) error {
				if p, ok := input.(*replay.Player); ok && p == nil {
					input = nil
				}
				var err error
				if !onTest(func() { err = game.Step(step, dt, input) }) {
					return errStopped
				}
				return err
			}),
			storecapture.WithCapture(func(_ context.Context, _ storecapture.Shot, size storecapture.Size, _ *sceneformat.BuiltScene, _ int) ([]byte, error) {
				var frame image.Image
				if game.Image != nil {
					if !onTest(func() { frame = game.Image(size) }) {
						return nil, errStopped
					}
					if frame == nil {
						return nil, errors.New("capturetest: Image returned nil")
					}
				} else {
					var d *core.Drawing
					if !onTest(func() { d = game.Draw(size) }) {
						return nil, errStopped
					}
					frame = gametest.RenderOps(size.Width, size.Height, d, game.Render)
				}
				var b bytes.Buffer
				if err := png.Encode(&b, frame); err != nil {
					return nil, err
				}
				return b.Bytes(), nil
			}),
		)
	}()
	for running := true; running; {
		select {
		case f := <-calls:
			f()
		case err = <-done:
			running = false
		}
	}
	if err != nil {
		t.Fatalf("%s: %v", planPath, err)
	}
	captured, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(img.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if gametest.ShouldUpdateGolden() {
		if err := os.MkdirAll(filepath.Dir(cover), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cover, captured, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := png.Decode(bytes.NewReader(captured))
	if err != nil {
		t.Fatal(err)
	}
	want, err := gametest.ReadPNG(cover)
	if err != nil {
		t.Fatalf("gallery cover %s: %v (capture it with -update-golden or UPDATE_GOLDEN=1)", cover, err)
	}
	diff, mismatched := gametest.DiffImage(got, want)
	gotPath, diffPath := failurePaths(cover)
	limit := int(GalleryTolerance * float64(img.Size.Width*img.Size.Height))
	if mismatched <= limit {
		_ = os.Remove(gotPath)
		_ = os.Remove(diffPath)
		return
	}
	if err := gametest.WritePNG(gotPath, got); err != nil {
		t.Errorf("write %s: %v", gotPath, err)
	}
	if err := gametest.WritePNG(diffPath, diff); err != nil {
		t.Errorf("write %s: %v", diffPath, err)
	}
	t.Fatalf("gallery cover %s differs from its capture in %d pixels, more than %d (got=%s diff=%s); if the change is intended, re-run with -update-golden or UPDATE_GOLDEN=1", cover, mismatched, limit, gotPath, diffPath)
}

// failurePaths returns where AssertGalleryCover writes the capture and the diff of a drifted cover: <cover>.got.png and <cover>.diff.png beside it, or in GOLDEN_DIFF_DIR when that is set, as gametest.AssertGoldenAt does.
func failurePaths(cover string) (gotPath, diffPath string) {
	dir := filepath.Dir(cover)
	if env := strings.TrimSpace(os.Getenv("GOLDEN_DIFF_DIR")); env != "" {
		dir = env
	}
	base := strings.TrimSuffix(filepath.Base(cover), ".png")
	return filepath.Join(dir, base+".got.png"), filepath.Join(dir, base+".diff.png")
}
