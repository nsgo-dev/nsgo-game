package editor

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrPlayMovieNotPlaying reports attempting to record a Play-mode movie while Play mode is inactive.
var ErrPlayMovieNotPlaying = errors.New("editor: start Play mode before recording a movie")

// ErrPlayMovieRecording reports starting a Play-mode movie while one is already active.
var ErrPlayMovieRecording = errors.New("editor: Play movie recording is already active")

// PlayMovieOptions configures deterministic fixed-rate movie recording in local Play mode.
type PlayMovieOptions struct {
	// Dir overrides the output directory for frame-000001.png and movie.yaml.
	// When empty, a numbered subdirectory under Editor.PlayMovieDir (or
	// `<project>/captures`) is used.
	Dir string
	// FPS sets the output frame rate (must divide PlayRateHz). Defaults to
	// Editor.PlayMovieFPS or PlayRateHz when <= 0.
	FPS int
	// Frames stops recording automatically after this many frames, or 0 to
	// record until StopPlayMovie is called.
	Frames int
	// Replay overrides the replay file path recorded in movie.yaml; defaults
	// to PlayReplayPath() when empty.
	Replay string
	// Audio optionally pulls interleaved float32 samples per output frame to
	// write audio.wav beside the image sequence.
	Audio           func(dst []float32) error
	AudioSampleRate int
	AudioChannels   int
}

type playMovieState struct {
	mu           sync.Mutex
	sess         *gamedebug.MovieSession
	activeSeq    int
	activeDone   bool
	dir          string
	frames       int
	seq          int
	lastManifest gamedebug.MovieManifest
	hasLast      bool
}

// PlayMovieRecording reports whether local Play mode is currently recording a deterministic movie.
func (e *Editor) PlayMovieRecording() bool {
	if e == nil {
		return false
	}
	e.playMovie.mu.Lock()
	sess := e.playMovie.sess
	e.playMovie.mu.Unlock()
	return sess != nil && sess.Status().Active
}

// PlayMovieFrames returns the number of movie frames written so far in the current (or last) Play movie recording.
func (e *Editor) PlayMovieFrames() int {
	if e == nil {
		return 0
	}
	e.playMovie.mu.Lock()
	defer e.playMovie.mu.Unlock()
	if e.playMovie.sess != nil {
		return e.playMovie.sess.Status().Frames
	}
	return e.playMovie.frames
}

// PlayMovieDirPath returns the output directory of the current or most recent Play movie recording.
func (e *Editor) PlayMovieDirPath() string {
	if e == nil {
		return ""
	}
	e.playMovie.mu.Lock()
	defer e.playMovie.mu.Unlock()
	return e.playMovie.dir
}

// LastPlayMovie returns the manifest of the most recently completed Play movie recording.
func (e *Editor) LastPlayMovie() (gamedebug.MovieManifest, bool) {
	if e == nil {
		return gamedebug.MovieManifest{}, false
	}
	e.playMovie.mu.Lock()
	defer e.playMovie.mu.Unlock()
	return e.playMovie.lastManifest, e.playMovie.hasLast
}

// TogglePlayMovie starts a Play-mode movie recording when idle or stops the active recording.
func (e *Editor) TogglePlayMovie() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.PlayMovieRecording() {
		_, err := e.StopPlayMovie()
		return err
	}
	return e.StartPlayMovie(PlayMovieOptions{})
}

// StartPlayMovie begins deterministic fixed-rate movie capture on the active Play-mode loop via gamedebug.StartMovie.
func (e *Editor) StartPlayMovie(opts PlayMovieOptions) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if !e.playing || e.playLoop == nil {
		return ErrPlayMovieNotPlaying
	}

	e.playMovie.mu.Lock()
	if e.playMovie.sess != nil && e.playMovie.sess.Status().Active {
		e.playMovie.mu.Unlock()
		return ErrPlayMovieRecording
	}
	e.playMovie.seq++
	seq := e.playMovie.seq
	e.playMovie.activeSeq = seq
	e.playMovie.activeDone = false
	e.playMovie.mu.Unlock()

	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		base := strings.TrimSpace(e.PlayMovieDir)
		if base == "" && e.ProjectPath != "" {
			base = filepath.Join(filepath.Dir(e.ProjectPath), "captures")
		}
		if base == "" {
			base = filepath.Join(os.TempDir(), "nsgo-game-movie")
		}
		dir = filepath.Join(base, fmt.Sprintf("movie-%03d", seq))
	}

	fps := opts.FPS
	if fps <= 0 {
		fps = e.PlayMovieFPS
	}
	if fps <= 0 {
		fps = e.PlayRateHz()
	}

	replayPath := strings.TrimSpace(opts.Replay)
	if replayPath == "" {
		replayPath = e.playReplayPath
	}

	var beforeCapture func() error
	captureFn := e.PlayMovieCapture
	if captureFn == nil {
		var snapMu sync.Mutex
		var snapDrawing core.Drawing
		var snapW, snapH int

		beforeCapture = func() error {
			w, h := e.CanvasSize()
			if w <= 0 || h <= 0 {
				w, h = e.ViewportSize()
			}
			var d core.Drawing
			e.DrawViewport(&d, core.Size{Width: core.Points(w), Height: core.Points(h)})
			pw, ph := int(math.Round(float64(w))), int(math.Round(float64(h)))
			if pw <= 0 {
				pw = 640
			}
			if ph <= 0 {
				ph = 360
			}
			snapMu.Lock()
			snapDrawing = d
			snapW, snapH = pw, ph
			snapMu.Unlock()
			return nil
		}
		captureFn = func(_ context.Context) (*image.RGBA, error) {
			snapMu.Lock()
			d := snapDrawing
			pw, ph := snapW, snapH
			snapMu.Unlock()
			return gamemcp.RenderRGBA(&d, pw, ph, 0)
		}
	}

	mopts := gamedebug.MovieOptions{
		Dir:             dir,
		FPS:             fps,
		Frames:          opts.Frames,
		BeforeCapture:   beforeCapture,
		Capture:         captureFn,
		Seed:            e.PlaySeed,
		Replay:          replayPath,
		Audio:           opts.Audio,
		AudioSampleRate: opts.AudioSampleRate,
		AudioChannels:   opts.AudioChannels,
		OnFrame: func(frame int) {
			e.playMovie.mu.Lock()
			if e.playMovie.activeSeq == seq {
				e.playMovie.frames = frame
			}
			e.playMovie.mu.Unlock()
			e.notify()
		},
		OnDone: func(manifest gamedebug.MovieManifest, err error) {
			e.playMovie.mu.Lock()
			if e.playMovie.activeSeq == seq {
				e.playMovie.sess = nil
				e.playMovie.activeDone = true
				e.playMovie.frames = manifest.Frames
			}
			if err == nil {
				e.playMovie.lastManifest = manifest
				e.playMovie.hasLast = true
			}
			e.playMovie.mu.Unlock()
			if err != nil {
				e.reportStatusError("Movie recording failed: " + err.Error())
			} else {
				e.Status = formatPlayMovieSavedStatus(manifest, dir)
			}
			e.notify()
		},
	}

	sess, err := gamedebug.StartMovie(e.scope, e.playLoop, mopts)
	if err != nil {
		e.playMovie.mu.Lock()
		if e.playMovie.activeSeq == seq {
			e.playMovie.activeDone = true
		}
		e.playMovie.mu.Unlock()
		return err
	}

	e.playMovie.mu.Lock()
	alreadyDone := e.playMovie.activeSeq == seq && e.playMovie.activeDone
	e.playMovie.dir = dir
	if !alreadyDone && e.playMovie.activeSeq == seq {
		e.playMovie.sess = sess
		e.playMovie.frames = 0
	}
	e.playMovie.mu.Unlock()

	if !alreadyDone {
		e.Status = fmt.Sprintf("Recording movie at %d fps to %s", fps, dir)
		e.notify()
	}
	return nil
}

// StopPlayMovie stops the active Play-mode movie recording, writes movie.yaml, and returns the completed manifest.
func (e *Editor) StopPlayMovie() (gamedebug.MovieManifest, error) {
	if e == nil {
		return gamedebug.MovieManifest{}, nil
	}
	e.playMovie.mu.Lock()
	sess := e.playMovie.sess
	dir := e.playMovie.dir
	e.playMovie.sess = nil
	e.playMovie.mu.Unlock()
	if sess == nil {
		return gamedebug.MovieManifest{}, nil
	}

	manifest, err := sess.Stop()
	e.playMovie.mu.Lock()
	e.playMovie.frames = manifest.Frames
	if err == nil {
		e.playMovie.lastManifest = manifest
		e.playMovie.hasLast = true
	}
	e.playMovie.mu.Unlock()

	if err != nil {
		e.reportStatusError("Movie recording failed: " + err.Error())
		return manifest, err
	}
	e.Status = formatPlayMovieSavedStatus(manifest, dir)
	e.notify()
	return manifest, nil
}

func formatPlayMovieSavedStatus(manifest gamedebug.MovieManifest, dir string) string {
	if manifest.Audio == gamedebug.MovieAudioWAVFile {
		return fmt.Sprintf("Saved %d movie frames + audio.wav to %s", manifest.Frames, dir)
	}
	return fmt.Sprintf("Saved %d movie frames to %s (video only)", manifest.Frames, dir)
}
