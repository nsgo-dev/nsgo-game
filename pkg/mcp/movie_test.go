//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMovieStartAndStopTools(t *testing.T) {
	movieRoot := t.TempDir()
	loop := &gameloop.Loop{Rate: 60}
	steps := 0
	loop.Update = func(_ time.Duration) { steps++ }

	bridge := mcp.New(mcp.Config{
		Loop:     loop,
		MovieDir: movieRoot,
		CaptureFrame: func(_ context.Context) (*image.RGBA, error) {
			img := image.NewRGBA(image.Rect(0, 0, 20, 12))
			c := color.RGBA{R: uint8(steps * 10), G: 100, B: 200, A: 255}
			for y := range 12 {
				for x := range 20 {
					img.SetRGBA(x, y, c)
				}
			}
			return img, nil
		},
	})

	startRaw, err := bridge.CallTool(context.Background(), mcp.ToolMovieStart, json.RawMessage(`{
		"dir": "clips/intro",
		"fps": 30,
		"frames": 6,
		"seed": 77,
		"replay": "runs/intro.replay.yaml"
	}`))
	if err != nil {
		t.Fatalf("game_movie_start: %v", err)
	}
	var startRes mcp.MovieStartResult
	if err := json.Unmarshal(startRaw, &startRes); err != nil {
		t.Fatal(err)
	}
	if !startRes.Recording || startRes.Dir != "clips/intro" || startRes.FPS != 30 || startRes.StepsPerFrame != 2 || startRes.Audio != gamedebug.MovieAudioVideoOnly {
		t.Fatalf("unexpected start result: %+v", startRes)
	}

	// Wait until all 6 frames have landed on disk, then call game_movie_stop.
	deadline := time.Now().Add(5 * time.Second)
	manifestFile := filepath.Join(movieRoot, "clips", "intro", "movie.yaml")
	for time.Now().Before(deadline) {
		if _, err := os.Stat(manifestFile); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	stopRaw, err := bridge.CallTool(context.Background(), mcp.ToolMovieStop, nil)
	if err != nil {
		t.Fatalf("game_movie_stop: %v", err)
	}
	var stopRes mcp.MovieStopResult
	if err := json.Unmarshal(stopRaw, &stopRes); err != nil {
		t.Fatal(err)
	}
	if !stopRes.Stopped || stopRes.Frames != 6 || stopRes.Steps != 12 || stopRes.Width != 20 || stopRes.Height != 12 || stopRes.Seed != 77 || stopRes.Replay != "runs/intro.replay.yaml" {
		t.Fatalf("unexpected stop result: %+v", stopRes)
	}

	// Second stop fails cleanly.
	if _, err := bridge.CallTool(context.Background(), mcp.ToolMovieStop, nil); err == nil {
		t.Fatal("second game_movie_stop succeeded, want error")
	}
}

func TestMovieToolsSoftwareRasterizerAndValidation(t *testing.T) {
	movieRoot := t.TempDir()
	loop := &gameloop.Loop{Rate: 60}
	steps := 0
	loop.Update = func(_ time.Duration) { steps++ }

	bridge := mcp.New(mcp.Config{
		Loop:                 loop,
		ScreenshotDir:        movieRoot, // MovieDir falls back to ScreenshotDir
		ScreenshotBackground: core.RGB(0x102030),
		DrawFrame: func(d *core.Drawing, w, h int) {
			d.SetFillColor(core.RGB(0x22c55e))
			d.FillRect(float32(steps%w), 2, 4, 4)
		},
		ViewSizeFunc: func() core.Size {
			return core.Size{Width: 24, Height: 16}
		},
	})

	// Reject path traversal and non-dividing FPS.
	if _, err := bridge.CallTool(context.Background(), mcp.ToolMovieStart, json.RawMessage(`{"dir":"../escape","fps":30}`)); err == nil {
		t.Fatal("path traversal succeeded, want error")
	}
	if _, err := bridge.CallTool(context.Background(), mcp.ToolMovieStart, json.RawMessage(`{"dir":"bad-rate","fps":24}`)); err == nil {
		t.Fatal("non-dividing fps succeeded, want error")
	}

	if _, err := bridge.CallTool(context.Background(), mcp.ToolMovieStart, json.RawMessage(`{"dir":"soft","fps":30,"frames":4}`)); err != nil {
		t.Fatalf("game_movie_start software rasterizer: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(movieRoot, "soft", "movie.yaml")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stopRaw, err := bridge.CallTool(context.Background(), mcp.ToolMovieStop, nil)
	if err != nil {
		t.Fatalf("game_movie_stop: %v", err)
	}
	var res mcp.MovieStopResult
	if err := json.Unmarshal(stopRaw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Frames != 4 || res.Steps != 8 || res.Width != 24 || res.Height != 16 {
		t.Fatalf("unexpected software movie stop result: %+v", res)
	}
}
