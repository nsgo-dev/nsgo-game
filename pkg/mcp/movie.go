//go:build !release

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	schemaMovieStart = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"dir": {
				"type": "string",
				"description": "Relative output directory under Config.MovieDir (or Config.ScreenshotDir) for frame-000001.png and movie.yaml (default \"movie\")."
			},
			"fps": {
				"type": "integer",
				"minimum": 1,
				"description": "Output frames per second; must divide the game loop's fixed step rate (defaults to the loop's step rate)."
			},
			"frames": {
				"type": "integer",
				"minimum": 0,
				"description": "Stop automatically after this many frames, or 0 to record until game_movie_stop (default 0)."
			},
			"seed": {
				"type": "integer",
				"minimum": 0,
				"description": "Deterministic RNG seed recorded in movie.yaml."
			},
			"replay": {
				"type": "string",
				"description": "Optional replay file path recorded in movie.yaml."
			}
		}
	}`)

	schemaMovieStop = json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"properties": {}
	}`)
)

func (b *Bridge) movieTools() []automation.Tool {
	return []automation.Tool{
		{
			Name:        ToolMovieStart,
			Description: "Start deterministic fixed-rate movie recording (PNG image sequence + movie.yaml, and audio.wav when offline audio is configured), pausing real-time loop progression so slow frames are never dropped.",
			InputSchema: schemaMovieStart,
			Handler:     b.handleMovieStart,
		},
		{
			Name:        ToolMovieStop,
			Description: "Stop the active movie recording, flush movie.yaml (and optional audio.wav), restore the game loop's pause state, and return the recorded manifest summary.",
			InputSchema: schemaMovieStop,
			Handler:     b.handleMovieStop,
		},
	}
}

type movieStartArgs struct {
	Dir    string  `json:"dir"`
	FPS    *int    `json:"fps"`
	Frames *int    `json:"frames"`
	Seed   *uint64 `json:"seed"`
	Replay string  `json:"replay"`
}

func (b *Bridge) handleMovieStart(_ context.Context, raw json.RawMessage) (any, error) {
	args, err := decodeArgs[movieStartArgs](raw)
	if err != nil {
		return nil, err
	}
	if b.movieSess != nil && b.movieSess.Status().Active {
		return nil, ErrMovieAlreadyRecording
	}
	loop, err := b.requireLoop()
	if err != nil {
		return nil, err
	}

	baseDir := strings.TrimSpace(b.cfg.MovieDir)
	if baseDir == "" {
		baseDir = strings.TrimSpace(b.cfg.ScreenshotDir)
	}
	if baseDir == "" {
		return nil, errors.New("mcp: movie output directory requested but neither Config.MovieDir nor Config.ScreenshotDir is configured")
	}

	relDir := strings.TrimSpace(args.Dir)
	if relDir == "" {
		relDir = "movie"
	}
	cleanRel, absDir, err := prepareConfinedMovieDir(baseDir, relDir)
	if err != nil {
		return nil, err
	}

	rate := loop.StepRate()
	fps := rate
	if args.FPS != nil {
		fps = *args.FPS
	}
	if fps <= 0 {
		return nil, fmt.Errorf("mcp: movie fps must be positive (got %d)", fps)
	}
	if rate%fps != 0 {
		return nil, fmt.Errorf("mcp: loop rate %d is not divisible by movie fps %d", rate, fps)
	}

	frames := 0
	if args.Frames != nil {
		frames = *args.Frames
	}
	if frames < 0 {
		return nil, fmt.Errorf("mcp: movie frames must be non-negative (got %d)", frames)
	}

	var seed uint64
	switch {
	case args.Seed != nil:
		seed = *args.Seed
	case b.hasLastSeed:
		seed = b.lastSeed
	case b.cfg.Replay != nil && b.cfg.Replay.cfg.SeedFunc != nil:
		seed = b.cfg.Replay.cfg.SeedFunc()
	}

	beforeCapture, captureFn, err := b.movieCaptureCallbacks()
	if err != nil {
		return nil, err
	}

	replayPath := filepath.ToSlash(strings.TrimSpace(args.Replay))
	opts := gamedebug.MovieOptions{
		Dir:             absDir,
		FPS:             fps,
		Frames:          frames,
		BeforeCapture:   beforeCapture,
		Capture:         captureFn,
		Target:          b.cfg.MovieTarget,
		Seed:            seed,
		Replay:          replayPath,
		Audio:           b.cfg.MovieAudio,
		AudioSampleRate: b.cfg.MovieAudioSampleRate,
		AudioChannels:   b.cfg.MovieAudioChannels,
	}

	var scope *core.Scope
	if b.Attached() {
		scope = b.sub
	}
	sess, err := gamedebug.StartMovie(scope, loop, opts)
	if err != nil {
		return nil, fmt.Errorf("mcp: start movie: %w", err)
	}

	b.movieSess = sess
	b.movieRelDir = cleanRel
	st := sess.Status()
	return MovieStartResult{
		Recording:     true,
		Dir:           cleanRel,
		FPS:           fps,
		Rate:          rate,
		StepsPerFrame: rate / fps,
		TargetFrames:  frames,
		Seed:          seed,
		Replay:        replayPath,
		Audio:         st.Audio,
	}, nil
}

func (b *Bridge) handleMovieStop(_ context.Context, raw json.RawMessage) (any, error) {
	if _, err := decodeArgs[struct{}](raw); err != nil {
		return nil, err
	}
	if b.movieSess == nil {
		return nil, ErrMovieNotRecording
	}
	sess := b.movieSess
	relDir := b.movieRelDir
	b.movieSess = nil
	b.movieRelDir = ""

	manifest, err := sess.Stop()
	if err != nil {
		return nil, fmt.Errorf("mcp: stop movie: %w", err)
	}
	return MovieStopResult{
		Stopped:         true,
		Dir:             relDir,
		ManifestPath:    path.Join(relDir, "movie.yaml"),
		FPS:             manifest.FPS,
		Rate:            manifest.Rate,
		Frames:          manifest.Frames,
		Steps:           manifest.Steps,
		Width:           manifest.Size.Width,
		Height:          manifest.Size.Height,
		Seed:            manifest.Seed,
		Replay:          manifest.Replay,
		Audio:           manifest.Audio,
		AudioSampleRate: manifest.AudioSampleRate,
		AudioChannels:   manifest.AudioChannels,
	}, nil
}

func (b *Bridge) stopMovieOnCleanup() {
	if b == nil || b.movieSess == nil {
		return
	}
	sess := b.movieSess
	b.movieSess = nil
	b.movieRelDir = ""
	_, _ = sess.Stop()
}

func (b *Bridge) movieCaptureCallbacks() (func() error, func(context.Context) (*image.RGBA, error), error) {
	if b.cfg.CaptureFrame != nil {
		return nil, b.cfg.CaptureFrame, nil
	}

	_, drawnScenes, err := b.resolveScreenshotScenes("")
	if err != nil {
		return nil, nil, err
	}
	hasScene := len(drawnScenes) > 0 || (b.cfg.Scenes != nil && b.cfg.Scenes.Depth() > 0)
	hasPhysics := b.activePhysics() != nil || b.activeRigidPhysics() != nil
	if b.cfg.DrawFrame != nil || hasScene || hasPhysics {
		var mu sync.Mutex
		var snapDrawing core.Drawing
		var snapW, snapH int

		before := func() error {
			_, scenes, err := b.resolveScreenshotScenes("")
			if err != nil {
				return err
			}
			activeCam := screenshotCamera(scenes)
			vp, hasVP := b.activeViewport()
			view, err := b.inferScreenshotView(vp, hasVP, activeCam)
			if err != nil {
				return err
			}
			w := int(math.Round(float64(view.Width)))
			h := int(math.Round(float64(view.Height)))
			if err := checkScreenshotDims(w, h); err != nil {
				return err
			}
			frame := newScreenshotFrame(core.Size{Width: core.Points(w), Height: core.Points(h)}, w, h, vp, hasVP)
			var d core.Drawing
			switch {
			case b.cfg.DrawFrame != nil:
				b.cfg.DrawFrame(&d, w, h)
			case b.cfg.Scenes != nil && b.cfg.Scenes.Depth() > 0:
				b.drawManagerInto(&d, frame)
			default:
				drawScenesInto(&d, frame, scenes)
			}
			mu.Lock()
			snapDrawing = d
			snapW, snapH = w, h
			mu.Unlock()
			return nil
		}
		capture := func(_ context.Context) (*image.RGBA, error) {
			mu.Lock()
			d := snapDrawing
			w, h := snapW, snapH
			mu.Unlock()
			return RenderRGBA(&d, w, h, b.cfg.ScreenshotBackground)
		}
		return before, capture, nil
	}

	if b.Attached() {
		return nil, nil, nil
	}
	return nil, nil, errors.New("mcp: no movie capture source configured (set CaptureFrame, DrawFrame, Scene/Scenes, Physics, or attach Bridge to a live core.Scope)")
}

func sanitizeMovieDir(p string) (string, error) {
	if p == "" {
		return "", errors.New("mcp: empty movie directory")
	}
	if strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("mcp: invalid movie directory %q: contains NUL byte", p)
	}
	if strings.ContainsAny(p, "\\:") {
		return "", fmt.Errorf("mcp: invalid movie directory %q: must be a relative slash-separated path", p)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("mcp: invalid movie directory %q: absolute paths are not allowed", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("mcp: invalid movie directory %q: parent traversal is not allowed", p)
		}
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("mcp: invalid movie directory %q: path escapes MovieDir", p)
	}
	return cleaned, nil
}

func prepareConfinedMovieDir(baseDir, relDir string) (cleanRel, absDir string, err error) {
	cleanRel, err = sanitizeMovieDir(relDir)
	if err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return "", "", fmt.Errorf("mcp: create MovieDir: %w", err)
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return "", "", fmt.Errorf("mcp: open MovieDir: %w", err)
	}
	defer root.Close()

	// Create each segment inside root so symlinks cannot escape baseDir.
	cur := ""
	for _, seg := range strings.Split(cleanRel, "/") {
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if mkErr := root.Mkdir(cur, 0o755); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
			return "", "", fmt.Errorf("mcp: create movie subdir %q: %w", cur, mkErr)
		}
	}
	subRoot, err := root.OpenRoot(cleanRel)
	if err != nil {
		return "", "", fmt.Errorf("mcp: verify movie subdir %q: %w", cleanRel, err)
	}
	_ = subRoot.Close()

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", "", err
	}
	return cleanRel, filepath.Join(absBase, filepath.FromSlash(cleanRel)), nil
}
