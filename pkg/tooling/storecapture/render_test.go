package storecapture_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo/core"
)

func makeTestAtlas(t *testing.T) *sprite.Atlas {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 240, G: 180, B: 40, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	atlasJSON := `{"frames":{"hero":{"frame":{"x":0,"y":0,"w":16,"h":16}}}}`
	a, err := sprite.LoadAtlas(core.ImageSource{Data: pngBuf.Bytes()}, []byte(atlasJSON))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRenderTwoShotPlanWithExampleSceneAndRecordingIsDeterministic(t *testing.T) {
	projectDir := t.TempDir()

	// Copy real example scene from examples/fieldmedic/scenes/ward.scene.yaml.
	wardSrc, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "fieldmedic", "scenes", "ward.scene.yaml"))
	if err != nil {
		t.Fatalf("read example scene: %v", err)
	}
	writeFile(t, projectDir, "scenes/ward.scene.yaml", wardSrc)

	// Add a second playable scene with a sprite and an eight_direction component driven by a replay recording.
	playScene := `version: 1
name: Arena
virtualWidth: 320
virtualHeight: 180
backgroundColor: '#1b263b'
layers:
  - name: actors
    space: world
    objects:
      - id: hero
        name: Hero
        x: 40
        "y": 90
        sprite:
          atlas: actors
          frame: hero
        components:
          eight_direction:
            maxSpeed: 120
            acceleration: 800
            deceleration: 1000
            directions: 8
`
	writeFile(t, projectDir, "scenes/arena.scene.yaml", []byte(playScene))

	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       42,
		Rate:       60,
		TotalSteps: 60,
		Actions:    []string{"right"},
		Events: []replay.StepEvent{
			{Step: 0, Press: []int{0}},
			{Step: 30, Release: []int{0}},
		},
	}
	recBytes, err := rec.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, projectDir, "recordings/hero.replay.yaml", recBytes)

	planText := `version: 1
shots:
  - name: ward_cover
    scene: scenes/ward.scene.yaml
    frame: 10
    output: cover
    sizes:
      - preset: minigame_share
      - preset: itch_cover
  - name: arena_action
    scene: scenes/arena.scene.yaml
    recording: recordings/hero.replay.yaml
    time: 0.5
    output: play/arena
    sizes:
      - width: 320
        height: 180
`
	plan, err := storecapture.Decode([]byte(planText))
	if err != nil {
		t.Fatal(err)
	}

	assets := sceneformat.AtlasMap{"actors": makeTestAtlas(t)}
	var recordedSteps []int
	var heroFinalX float32
	stepHook := func(shot storecapture.Shot, step int, _ time.Duration, sc *sceneformat.BuiltScene, input replay.ActionSource) error {
		if shot.Name == "arena_action" {
			recordedSteps = append(recordedSteps, step)
			if bo := sc.Object("hero"); bo != nil && bo.Doc != nil {
				heroFinalX = bo.Doc.X
			}
			if step == 1 && (input == nil || !input.Pressed("right")) {
				t.Errorf("step 1: expected replay action 'right' to be pressed")
			}
		}
		return nil
	}

	out1 := filepath.Join(t.TempDir(), "media1")
	out2 := filepath.Join(t.TempDir(), "media2")

	if err := storecapture.Render(context.Background(), *plan, out1,
		storecapture.WithProjectDir(projectDir),
		storecapture.WithAssets(assets),
		storecapture.WithStepFunc(stepHook),
	); err != nil {
		t.Fatalf("first Render: %v", err)
	}
	if len(recordedSteps) != 30 {
		t.Fatalf("arena_action ran %d steps for time: 0.5 at 60 Hz, want 30", len(recordedSteps))
	}
	if !(heroFinalX > 40) {
		t.Fatalf("hero X = %v after 30 steps pressing 'right', want > 40", heroFinalX)
	}

	// Render a second time into a fresh output directory and verify every PNG is byte-identical.
	if err := storecapture.Render(context.Background(), *plan, out2,
		storecapture.WithProjectDir(projectDir),
		storecapture.WithAssets(assets),
	); err != nil {
		t.Fatalf("second Render: %v", err)
	}

	if err := storecapture.Check(*plan, projectDir, out1); err != nil {
		t.Fatalf("Check(out1): %v", err)
	}
	if err := storecapture.Check(*plan, projectDir, out2); err != nil {
		t.Fatalf("Check(out2): %v", err)
	}

	for _, img := range plan.Images() {
		b1, err := os.ReadFile(filepath.Join(out1, filepath.FromSlash(img.Path)))
		if err != nil {
			t.Fatalf("read out1 %s: %v", img.Path, err)
		}
		b2, err := os.ReadFile(filepath.Join(out2, filepath.FromSlash(img.Path)))
		if err != nil {
			t.Fatalf("read out2 %s: %v", img.Path, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("%s differed between two deterministic renders (%d vs %d bytes)", img.Path, len(b1), len(b2))
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(b1))
		if err != nil {
			t.Fatalf("decode %s: %v", img.Path, err)
		}
		if cfg.Width != img.Size.Width || cfg.Height != img.Size.Height {
			t.Fatalf("%s size = %dx%d, want %dx%d", img.Path, cfg.Width, cfg.Height, img.Size.Width, img.Size.Height)
		}
	}
}

func TestRenderFailsWhenOutputDoesNotMatchPresetSize(t *testing.T) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "scenes/title.scene.yaml", []byte("version: 1\nname: Title\nvirtualWidth: 320\nvirtualHeight: 180\n"))

	plan, err := storecapture.Decode([]byte(`version: 1
shots:
  - name: title
    scene: scenes/title.scene.yaml
    output: title
    sizes:
      - preset: minigame_share
`))
	if err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "media")
	err = storecapture.Render(context.Background(), *plan, out,
		storecapture.WithProjectDir(projectDir),
		storecapture.WithCapture(func(_ context.Context, _ storecapture.Shot, _ storecapture.Size, _ *sceneformat.BuiltScene, _ int) ([]byte, error) {
			// Return a wrongly sized 640x480 PNG (4:3 instead of 1280x720 16:9).
			return pngOf(t, 640, 480), nil
		}),
	)
	if err == nil {
		t.Fatal("Render accepted an image that does not match its preset size")
	}
	msg := err.Error()
	if !strings.Contains(msg, "640x480") || !strings.Contains(msg, "1280x720") || !strings.Contains(msg, "aspect ratio") {
		t.Fatalf("error = %q, want actual size, target size, and aspect ratio mismatch", msg)
	}
	if _, statErr := os.Stat(filepath.Join(out, "title-1280x720.png")); !os.IsNotExist(statErr) {
		t.Fatalf("mismatched PNG should not have been written to disk")
	}
}

func TestValidateCover(t *testing.T) {
	for _, ok := range []storecapture.Size{
		{Width: 1280, Height: 720},
		{Width: 960, Height: 540},
		{Width: 1920, Height: 1080},
	} {
		if err := storecapture.ValidateCover(ok); err != nil {
			t.Errorf("ValidateCover(%+v) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []storecapture.Size{
		{Width: 640, Height: 360},   // smaller than 960x540
		{Width: 960, Height: 500},   // smaller than 540 height
		{Width: 1280, Height: 1000}, // > 5% off 16:9
		{Width: 1000, Height: 1000}, // 1:1, > 5% off 16:9
	} {
		if err := storecapture.ValidateCover(bad); err == nil {
			t.Errorf("ValidateCover(%+v) = nil, want error", bad)
		}
	}
}

func TestRunSupportsShotFilterAndCheckOnly(t *testing.T) {
	projectDir := t.TempDir()
	writeFile(t, projectDir, "scenes/a.scene.yaml", []byte("version: 1\nname: A\nvirtualWidth: 32\nvirtualHeight: 16\nbackgroundColor: '#112233'\n"))
	writeFile(t, projectDir, "scenes/b.scene.yaml", []byte("version: 1\nname: B\nvirtualWidth: 32\nvirtualHeight: 16\nbackgroundColor: '#332211'\n"))
	writeFile(t, projectDir, storecapture.DefaultPlanPath, []byte(`version: 1
shots:
  - name: first
    scene: scenes/a.scene.yaml
    output: first
    sizes:
      - width: 32
        height: 16
  - name: second
    scene: scenes/b.scene.yaml
    output: second
    sizes:
      - width: 32
        height: 16
`))

	res, err := storecapture.Run(context.Background(), storecapture.RunOptions{
		ProjectDir: projectDir,
		ShotName:   "first",
	})
	if err != nil {
		t.Fatalf("Run(-shot first): %v", err)
	}
	if !res.Rendered || len(res.Images) != 1 || res.Images[0].Shot != "first" {
		t.Fatalf("Run result = %+v, want 1 rendered image for 'first'", res)
	}
	if _, err := os.Stat(filepath.Join(projectDir, "store", "media", "first-32x16.png")); err != nil {
		t.Fatalf("first image missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(projectDir, "store", "media", "second-32x16.png")); !os.IsNotExist(err) {
		t.Fatalf("second image should not have been rendered when ShotName=first")
	}

	// CheckOnly fails for the whole plan (second is missing), passes for first.
	if _, err := storecapture.Run(context.Background(), storecapture.RunOptions{
		ProjectDir: projectDir,
		CheckOnly:  true,
	}); err == nil || !strings.Contains(err.Error(), "second-32x16.png") {
		t.Fatalf("Run(CheckOnly all) = %v, want missing second-32x16.png", err)
	}
	if checkRes, err := storecapture.Run(context.Background(), storecapture.RunOptions{
		ProjectDir: projectDir,
		ShotName:   "first",
		CheckOnly:  true,
	}); err != nil || checkRes.Rendered {
		t.Fatalf("Run(CheckOnly first) = %+v, %v", checkRes, err)
	}
}
