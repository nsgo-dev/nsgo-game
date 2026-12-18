//go:build !release

package gamedebug

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// Environment variables set by `game dev -movie` so a running development game
// can start deterministic movie capture automatically via DevMovieOptions.
const (
	MovieDirEnv    = "NSGO_GAME_MOVIE_DIR"
	MovieFPSEnv    = "NSGO_GAME_MOVIE_FPS"
	MovieFramesEnv = "NSGO_GAME_MOVIE_FRAMES"
	MovieReplayEnv = "NSGO_GAME_MOVIE_REPLAY"
)

// MovieManifestVersion is the movie.yaml schema version written and read by
// this package.
const MovieManifestVersion = 1

const (
	// MovieAudioVideoOnly is recorded in movie.yaml when no offline audio
	// callback was supplied and only PNG frames were written.
	MovieAudioVideoOnly = "video-only"
	// MovieAudioWAVFile is the file name written beside the image sequence and
	// recorded in movie.yaml when offline audio samples are captured.
	MovieAudioWAVFile = "audio.wav"

	defaultMovieAudioSampleRate = 48000
	defaultMovieAudioChannels   = 2
)

// MovieSize records the pixel dimensions of captured movie frames in movie.yaml.
type MovieSize struct {
	Width  int `yaml:"width"`
	Height int `yaml:"height"`
}

// MovieManifest is the deterministic YAML manifest written to movie.yaml beside
// the captured frame-000001.png sequence so a run can be inspected and reproduced.
type MovieManifest struct {
	Version         int       `yaml:"version"`
	FPS             int       `yaml:"fps"`
	Rate            int       `yaml:"rate"`
	Frames          int       `yaml:"frames"`
	Steps           int       `yaml:"steps"`
	Size            MovieSize `yaml:"size"`
	Seed            uint64    `yaml:"seed"`
	Replay          string    `yaml:"replay,omitempty"`
	Audio           string    `yaml:"audio"`
	AudioSampleRate int       `yaml:"audioSampleRate,omitempty"`
	AudioChannels   int       `yaml:"audioChannels,omitempty"`
}

// MovieOptions configures fixed-rate deterministic movie capture.
type MovieOptions struct {
	// Dir is the output directory where frame-000001.png, movie.yaml, and
	// optional audio.wav are written through os.Root.
	Dir string
	// FPS is the output frame rate in frames per second. Loop.StepRate() must
	// be divisible by FPS; each output frame runs Loop.StepRate()/FPS fixed
	// updates.
	FPS int
	// Frames stops recording automatically after this many frames, or 0 to
	// record until stop() is called (or cx is disposed).
	Frames int
	// Capture optionally returns the rendered frame for each output frame.
	// When nil, RecordMovie captures Target (or the scope's owning surface when
	// Target is nil) via cx.Capture.
	Capture func(ctx context.Context) (*image.RGBA, error)
	// BeforeCapture optionally runs right after Loop.StepNow on the simulation
	// goroutine (the engine goroutine when cx is non-nil) and before Capture
	// runs, allowing callers to snapshot engine-owned state for off-thread
	// rasterization.
	BeforeCapture func() error
	// Target optionally selects the NSGo surface/view captured by cx.Capture
	// when Capture is nil.
	Target *core.Ref
	// Seed records the deterministic RNG seed in movie.yaml.
	Seed uint64
	// Replay records the slash-separated replay file path in movie.yaml.
	Replay string
	// Audio optionally pulls interleaved float32 samples in [-1, 1] for each
	// output frame to write audio.wav beside the image sequence (for example
	// driven by sound.SoftwareMixer). When nil, recording writes video only
	// and movie.yaml records audio: video-only.
	Audio func(dst []float32) error
	// AudioSampleRate sets the sample rate in Hz when Audio is set (default 48000).
	AudioSampleRate int
	// AudioChannels sets the channel count when Audio is set (default 2).
	AudioChannels int
	// OnFrame optionally runs after each frame is written to disk.
	OnFrame func(frame int)
	// OnDone optionally runs once when recording finishes with the final
	// manifest and any error.
	OnDone func(MovieManifest, error)
}

// MovieStatus describes the live progress of an active or completed MovieSession.
type MovieStatus struct {
	Active bool
	Frames int
	Steps  int
	Dir    string
	FPS    int
	Rate   int
	Audio  string
}

type moviePhase uint8

const (
	moviePhaseIdle moviePhase = iota
	moviePhaseCapturingScope
	moviePhaseWriting
	moviePhaseFinished
)

// MovieSession controls an active fixed-rate movie recording started by StartMovie.
type MovieSession struct {
	cx            *core.Scope
	loop          *gameloop.Loop
	opts          MovieOptions
	rate          int
	stepsPerFrame int
	prevPaused    bool
	audioMode     string
	audioRate     int
	audioCh       int

	ctx    context.Context
	cancel context.CancelFunc
	doneCh chan struct{}

	mu           sync.Mutex
	root         *os.Root
	phase        moviePhase
	stopping     bool
	writeDone    chan struct{}
	frames       int
	steps        int
	width        int
	height       int
	audioSamples []float64
	manifest     MovieManifest
	err          error
}

// RecordMovie pauses l's real-time clock and captures deterministic frames at
// opts.FPS into opts.Dir (through os.Root) until opts.Frames have been written
// or stop is called. Each frame steps l by Loop.StepRate()/opts.FPS fixed
// updates, waits for capture and disk write to finish before starting the next
// frame, writes frame-000001.png (and audio.wav when opts.Audio is set), and
// writes movie.yaml when finished.
//
// When cx is non-nil, call RecordMovie on the engine goroutine; simulation
// steps and default cx.Capture calls run on the engine goroutine while PNG
// encoding and disk writes run off-thread so slow captures never drop frames or
// freeze the UI. When cx is nil, opts.Capture is required and frames run in a
// dedicated goroutine.
func RecordMovie(cx *core.Scope, l *gameloop.Loop, opts MovieOptions) (stop func() error, err error) {
	sess, err := StartMovie(cx, l, opts)
	if err != nil {
		return nil, err
	}
	return func() error {
		_, err := sess.Stop()
		return err
	}, nil
}

// StartMovie starts a fixed-rate deterministic movie recording session and
// returns a MovieSession for inspecting progress, waiting for completion, or
// stopping early.
func StartMovie(cx *core.Scope, l *gameloop.Loop, opts MovieOptions) (*MovieSession, error) {
	if l == nil {
		return nil, errors.New("gamedebug: nil loop")
	}
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return nil, errors.New("gamedebug: movie output directory is empty")
	}
	if opts.FPS <= 0 {
		return nil, errors.New("gamedebug: movie FPS must be positive")
	}
	if opts.Frames < 0 {
		return nil, errors.New("gamedebug: movie Frames must be non-negative")
	}
	if opts.Capture == nil && cx == nil {
		return nil, errors.New("gamedebug: movie mode requires either MovieOptions.Capture or a live core.Scope")
	}
	if cx != nil && cx.Disposed() {
		return nil, errors.New("gamedebug: movie mode requires a live core.Scope")
	}
	rate := l.StepRate()
	if rate%opts.FPS != 0 {
		return nil, fmt.Errorf("gamedebug: loop rate %d is not divisible by movie FPS %d", rate, opts.FPS)
	}

	audioMode := MovieAudioVideoOnly
	audioRate := 0
	audioCh := 0
	if opts.Audio != nil {
		audioMode = MovieAudioWAVFile
		audioRate = opts.AudioSampleRate
		if audioRate <= 0 {
			audioRate = defaultMovieAudioSampleRate
		}
		audioCh = opts.AudioChannels
		if audioCh <= 0 {
			audioCh = defaultMovieAudioChannels
		}
	}

	opts.Dir = filepath.Clean(dir)
	opts.Replay = filepath.ToSlash(strings.TrimSpace(opts.Replay))

	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("gamedebug: create movie output directory: %w", err)
	}
	root, err := os.OpenRoot(opts.Dir)
	if err != nil {
		return nil, fmt.Errorf("gamedebug: open movie output root: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	prevPaused := l.Paused
	l.SetPaused(true)

	s := &MovieSession{
		cx:            cx,
		loop:          l,
		opts:          opts,
		rate:          rate,
		stepsPerFrame: rate / opts.FPS,
		prevPaused:    prevPaused,
		audioMode:     audioMode,
		audioRate:     audioRate,
		audioCh:       audioCh,
		ctx:           ctx,
		cancel:        cancel,
		doneCh:        make(chan struct{}),
		root:          root,
		phase:         moviePhaseIdle,
	}

	if cx != nil {
		cx.Run(func() {
			cx.Cleanup(func() {
				_, _ = s.Stop()
			})
		})
		cx.Post(s.stepOnEngine)
	} else {
		go s.runHeadless()
	}

	return s, nil
}

// Done returns a channel that closes once the session finishes writing all
// frames, optional audio.wav, and movie.yaml.
func (s *MovieSession) Done() <-chan struct{} {
	if s == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return s.doneCh
}

// Wait blocks until the recording finishes (after reaching MovieOptions.Frames,
// being stopped, or failing) and returns the final MovieManifest and error.
func (s *MovieSession) Wait() (MovieManifest, error) {
	if s == nil {
		return MovieManifest{}, errors.New("gamedebug: nil movie session")
	}
	<-s.doneCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manifest, s.err
}

// Status returns a snapshot of the session's live progress.
func (s *MovieSession) Status() MovieStatus {
	if s == nil {
		return MovieStatus{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return MovieStatus{
		Active: s.phase != moviePhaseFinished,
		Frames: s.frames,
		Steps:  s.steps,
		Dir:    s.opts.Dir,
		FPS:    s.opts.FPS,
		Rate:   s.rate,
		Audio:  s.audioMode,
	}
}

// Stop stops the recording cleanly, writes movie.yaml (and audio.wav when audio
// was captured), restores the loop's prior Paused state, and returns the final
// MovieManifest and any error. It is safe to call from the engine goroutine or
// any other goroutine, and safe to call more than once.
func (s *MovieSession) Stop() (MovieManifest, error) {
	if s == nil {
		return MovieManifest{}, nil
	}
	s.mu.Lock()
	if s.phase == moviePhaseFinished {
		s.mu.Unlock()
		<-s.doneCh
		s.mu.Lock()
		m, err := s.manifest, s.err
		s.mu.Unlock()
		return m, err
	}
	s.stopping = true
	p := s.phase
	wd := s.writeDone
	s.mu.Unlock()

	s.cancel()

	if s.cx == nil {
		<-s.doneCh
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.manifest, s.err
	}

	// When cx != nil, never block waiting for cx.Post / cx.Capture callbacks on
	// the engine goroutine (Stop may be called on the engine goroutine itself).
	// Waiting only for an in-flight off-thread writeDone and finalize's doneCh
	// cannot deadlock because neither waits synchronously on the engine goroutine.
	if p == moviePhaseWriting && wd != nil {
		<-wd
	}
	s.finalize(nil, false)
	<-s.doneCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manifest, s.err
}

func (s *MovieSession) runHeadless() {
	var runErr error
	for frame := 1; ; frame++ {
		s.mu.Lock()
		if s.stopping || s.phase == moviePhaseFinished {
			s.mu.Unlock()
			break
		}
		wd := make(chan struct{})
		s.phase = moviePhaseWriting
		s.writeDone = wd
		s.mu.Unlock()

		ran := s.loop.StepNow(s.stepsPerFrame)
		if s.opts.BeforeCapture != nil {
			if err := s.opts.BeforeCapture(); err != nil {
				s.clearWriteDone(wd)
				runErr = fmt.Errorf("gamedebug: prepare capture frame %d: %w", frame, err)
				break
			}
		}

		frameAudio, err := s.pullAudioFrame(frame)
		if err != nil {
			s.clearWriteDone(wd)
			runErr = fmt.Errorf("gamedebug: capture audio frame %d: %w", frame, err)
			break
		}

		img, err := s.opts.Capture(s.ctx)
		if err != nil {
			s.clearWriteDone(wd)
			if s.isStopping() && errors.Is(err, context.Canceled) {
				break
			}
			runErr = fmt.Errorf("gamedebug: capture frame %d: %w", frame, err)
			break
		}

		pngData, w, h, err := encodeMoviePNG(img, frame)
		if err != nil {
			s.clearWriteDone(wd)
			runErr = err
			break
		}
		if err := s.writeFrame(frame, ran, w, h, pngData, frameAudio); err != nil {
			s.clearWriteDone(wd)
			runErr = err
			break
		}
		s.clearWriteDone(wd)

		if s.opts.OnFrame != nil {
			s.opts.OnFrame(frame)
		}
		if s.opts.Frames > 0 && frame >= s.opts.Frames {
			break
		}
	}
	s.finalize(runErr, true)
}

func (s *MovieSession) stepOnEngine() {
	s.mu.Lock()
	if s.stopping || s.phase == moviePhaseFinished {
		s.mu.Unlock()
		s.finalize(nil, true)
		return
	}
	if s.cx.Disposed() {
		s.mu.Unlock()
		s.finalize(nil, true)
		return
	}
	nextFrame := s.frames + 1
	s.mu.Unlock()

	ran := s.loop.StepNow(s.stepsPerFrame)
	if s.opts.BeforeCapture != nil {
		if err := s.opts.BeforeCapture(); err != nil {
			s.finalize(fmt.Errorf("gamedebug: prepare capture frame %d: %w", nextFrame, err), true)
			return
		}
	}
	frameAudio, err := s.pullAudioFrame(nextFrame)
	if err != nil {
		s.finalize(fmt.Errorf("gamedebug: capture audio frame %d: %w", nextFrame, err), true)
		return
	}

	if s.opts.Capture != nil {
		wd := make(chan struct{})
		s.mu.Lock()
		if s.stopping || s.phase == moviePhaseFinished {
			s.mu.Unlock()
			s.finalize(nil, true)
			return
		}
		s.phase = moviePhaseWriting
		s.writeDone = wd
		s.mu.Unlock()

		go func() {
			img, capErr := s.opts.Capture(s.ctx)
			if capErr != nil {
				s.clearWriteDone(wd)
				if s.isStopping() && errors.Is(capErr, context.Canceled) {
					s.finalize(nil, false)
					return
				}
				s.finalize(fmt.Errorf("gamedebug: capture frame %d: %w", nextFrame, capErr), false)
				return
			}
			pngData, w, h, encErr := encodeMoviePNG(img, nextFrame)
			if encErr != nil {
				s.clearWriteDone(wd)
				s.finalize(encErr, false)
				return
			}
			if writeErr := s.writeFrame(nextFrame, ran, w, h, pngData, frameAudio); writeErr != nil {
				s.clearWriteDone(wd)
				s.finalize(writeErr, false)
				return
			}
			s.finishEngineWrite(wd, nextFrame)
		}()
		return
	}

	s.mu.Lock()
	if s.stopping || s.phase == moviePhaseFinished {
		s.mu.Unlock()
		s.finalize(nil, true)
		return
	}
	s.phase = moviePhaseCapturingScope
	s.mu.Unlock()

	s.cx.Capture(s.opts.Target, func(rawPNG []byte, capErr error) {
		s.mu.Lock()
		if s.stopping || s.phase == moviePhaseFinished {
			s.mu.Unlock()
			return
		}
		if capErr != nil {
			s.mu.Unlock()
			s.finalize(fmt.Errorf("gamedebug: capture frame %d: %w", nextFrame, capErr), true)
			return
		}
		wd := make(chan struct{})
		s.phase = moviePhaseWriting
		s.writeDone = wd
		s.mu.Unlock()

		go func() {
			cfg, decErr := png.DecodeConfig(bytes.NewReader(rawPNG))
			if decErr != nil {
				s.clearWriteDone(wd)
				s.finalize(fmt.Errorf("gamedebug: decode captured frame %d: %w", nextFrame, decErr), false)
				return
			}
			if cfg.Width <= 0 || cfg.Height <= 0 {
				s.clearWriteDone(wd)
				s.finalize(fmt.Errorf("gamedebug: captured frame %d has empty dimensions %dx%d", nextFrame, cfg.Width, cfg.Height), false)
				return
			}
			if writeErr := s.writeFrame(nextFrame, ran, cfg.Width, cfg.Height, rawPNG, frameAudio); writeErr != nil {
				s.clearWriteDone(wd)
				s.finalize(writeErr, false)
				return
			}
			s.finishEngineWrite(wd, nextFrame)
		}()
	})
}

func (s *MovieSession) finishEngineWrite(wd chan struct{}, frame int) {
	s.mu.Lock()
	wasStopping := s.stopping
	reachedLimit := s.opts.Frames > 0 && s.frames >= s.opts.Frames
	if !wasStopping && !reachedLimit && s.phase != moviePhaseFinished {
		s.phase = moviePhaseIdle
	}
	if s.writeDone == wd {
		s.writeDone = nil
	}
	s.mu.Unlock()
	close(wd)

	if wasStopping || reachedLimit {
		if s.opts.OnFrame != nil {
			s.postOrCall(func() { s.opts.OnFrame(frame) })
		}
		s.finalize(nil, false)
		return
	}
	// Scope.Post is safe from worker goroutines and skips the callback when the scope
	// has already been disposed; reading Scope.Disposed here would race disposal.
	s.cx.Post(func() {
		if s.opts.OnFrame != nil {
			s.opts.OnFrame(frame)
		}
		s.stepOnEngine()
	})
}

func (s *MovieSession) clearWriteDone(wd chan struct{}) {
	s.mu.Lock()
	if s.writeDone == wd {
		s.writeDone = nil
	}
	if s.phase == moviePhaseWriting {
		s.phase = moviePhaseIdle
	}
	s.mu.Unlock()
	close(wd)
}

func (s *MovieSession) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

func (s *MovieSession) pullAudioFrame(frame int) ([]float32, error) {
	if s.opts.Audio == nil {
		return nil, nil
	}
	prev := (int64(frame-1) * int64(s.audioRate)) / int64(s.opts.FPS)
	curr := (int64(frame) * int64(s.audioRate)) / int64(s.opts.FPS)
	count := int(curr-prev) * s.audioCh
	if count <= 0 {
		return nil, nil
	}
	buf := make([]float32, count)
	if err := s.opts.Audio(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func (s *MovieSession) writeFrame(frame, ran, w, h int, pngData []byte, frameAudio []float32) error {
	s.mu.Lock()
	root := s.root
	if s.phase == moviePhaseFinished || root == nil {
		s.mu.Unlock()
		return nil
	}
	if s.width > 0 && (s.width != w || s.height != h) {
		s.mu.Unlock()
		return fmt.Errorf("gamedebug: frame %d size %dx%d does not match previous %dx%d", frame, w, h, s.width, s.height)
	}
	s.mu.Unlock()

	name := fmt.Sprintf("frame-%06d.png", frame)
	if err := root.WriteFile(name, pngData, 0o644); err != nil {
		return fmt.Errorf("gamedebug: write %s: %w", name, err)
	}

	s.mu.Lock()
	if s.phase != moviePhaseFinished {
		s.frames++
		s.steps += ran
		if s.width == 0 {
			s.width = w
			s.height = h
		}
		if len(frameAudio) > 0 {
			for _, v := range frameAudio {
				s.audioSamples = append(s.audioSamples, float64(v))
			}
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *MovieSession) finalize(runErr error, onEngine bool) {
	s.mu.Lock()
	if s.phase == moviePhaseFinished {
		s.mu.Unlock()
		return
	}
	s.phase = moviePhaseFinished
	root := s.root
	s.root = nil

	audioMode := s.audioMode
	if audioMode == MovieAudioWAVFile && (s.frames == 0 || len(s.audioSamples) == 0) {
		audioMode = MovieAudioVideoOnly
	}
	manifest := MovieManifest{
		Version: MovieManifestVersion,
		FPS:     s.opts.FPS,
		Rate:    s.rate,
		Frames:  s.frames,
		Steps:   s.steps,
		Size:    MovieSize{Width: s.width, Height: s.height},
		Seed:    s.opts.Seed,
		Replay:  s.opts.Replay,
		Audio:   audioMode,
	}
	if audioMode == MovieAudioWAVFile {
		manifest.AudioSampleRate = s.audioRate
		manifest.AudioChannels = s.audioCh
	}
	audioSamples := s.audioSamples
	s.audioSamples = nil
	s.mu.Unlock()

	var writeErr error
	if root != nil {
		if runErr == nil && manifest.Audio == MovieAudioWAVFile && len(audioSamples) > 0 {
			wavData, err := sound.EncodeWAV(audioSamples, s.audioRate, s.audioCh)
			if err != nil {
				writeErr = fmt.Errorf("gamedebug: encode %s: %w", MovieAudioWAVFile, err)
			} else if err := root.WriteFile(MovieAudioWAVFile, wavData, 0o644); err != nil {
				writeErr = fmt.Errorf("gamedebug: write %s: %w", MovieAudioWAVFile, err)
			}
		}
		if runErr == nil && writeErr == nil {
			yamlData, err := EncodeMovieManifest(manifest)
			if err != nil {
				writeErr = err
			} else if err := root.WriteFile("movie.yaml", yamlData, 0o644); err != nil {
				writeErr = fmt.Errorf("gamedebug: write movie.yaml: %w", err)
			}
		}
		if closeErr := root.Close(); closeErr != nil && runErr == nil && writeErr == nil {
			writeErr = closeErr
		}
	}

	finalErr := runErr
	if finalErr == nil {
		finalErr = writeErr
	}

	s.cancel()

	if s.cx == nil || onEngine {
		s.loop.SetPaused(s.prevPaused)
	} else {
		// Scope.Post is safe from worker goroutines and skips the callback when the
		// scope has already been disposed.
		s.cx.Post(func() {
			s.loop.SetPaused(s.prevPaused)
		})
	}

	s.mu.Lock()
	s.manifest = manifest
	s.err = finalErr
	s.mu.Unlock()

	close(s.doneCh)

	if s.opts.OnDone != nil {
		if s.cx == nil || onEngine {
			s.opts.OnDone(manifest, finalErr)
		} else {
			s.postOrCall(func() { s.opts.OnDone(manifest, finalErr) })
		}
	}
}

func (s *MovieSession) postOrCall(fn func()) {
	if s.cx == nil {
		fn()
		return
	}
	// Scope.Post is safe from worker goroutines and skips the callback when the
	// scope has already been disposed.
	s.cx.Post(fn)
}

func encodeMoviePNG(img *image.RGBA, frame int) ([]byte, int, int, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, 0, 0, fmt.Errorf("gamedebug: capture frame %d returned empty image", frame)
	}
	b := img.Bounds()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, 0, 0, fmt.Errorf("gamedebug: encode frame %d PNG: %w", frame, err)
	}
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

// DevMovieOptions reads MovieOptions from the environment variables set by
// `game dev -movie` (MovieDirEnv, MovieFPSEnv, MovieFramesEnv, MovieReplayEnv).
// It returns (MovieOptions{}, false, nil) when MovieDirEnv is unset.
func DevMovieOptions() (MovieOptions, bool, error) {
	dir := strings.TrimSpace(os.Getenv(MovieDirEnv))
	if dir == "" {
		return MovieOptions{}, false, nil
	}
	fps := 60
	if raw := strings.TrimSpace(os.Getenv(MovieFPSEnv)); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return MovieOptions{}, false, fmt.Errorf("gamedebug: invalid %s=%q: must be a positive integer", MovieFPSEnv, raw)
		}
		fps = v
	}
	frames := 0
	if raw := strings.TrimSpace(os.Getenv(MovieFramesEnv)); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return MovieOptions{}, false, fmt.Errorf("gamedebug: invalid %s=%q: must be a non-negative integer", MovieFramesEnv, raw)
		}
		frames = v
	}
	replayPath := filepath.ToSlash(strings.TrimSpace(os.Getenv(MovieReplayEnv)))
	return MovieOptions{
		Dir:    filepath.Clean(dir),
		FPS:    fps,
		Frames: frames,
		Replay: replayPath,
	}, true, nil
}

// EncodeMovieManifest validates m and encodes it as canonical deterministic
// YAML for movie.yaml.
func EncodeMovieManifest(m MovieManifest) ([]byte, error) {
	if err := validateMovieManifest(m); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&m); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("gamedebug: encode movie.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gamedebug: close movie.yaml encoder: %w", err)
	}
	return buf.Bytes(), nil
}

// ParseMovieManifest decodes and validates a movie.yaml document, refusing
// unknown fields, unsupported versions, inconsistent counts, and trailing YAML
// documents.
func ParseMovieManifest(data []byte) (MovieManifest, error) {
	const fixManifest = "regenerate movie.yaml by recording again, or correct the YAML fields"
	if len(bytes.TrimSpace(data)) == 0 {
		return MovieManifest{}, loaderr.Locate(loaderr.Errorf("", fixManifest, "gamedebug: parse movie.yaml: empty document"), "", data, "")
	}
	// Check version before strict decode so a file of another version reports its version field directly.
	var probe struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return MovieManifest{}, loaderr.Locate(fmt.Errorf("gamedebug: parse movie.yaml: %w", err), "", data, fixManifest)
	}
	if probe.Version != MovieManifestVersion {
		return MovieManifest{}, loaderr.Locate(
			loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of movie.yaml", MovieManifestVersion), "gamedebug: unsupported movie.yaml version %d (want %d)", probe.Version, MovieManifestVersion),
			"", data, "",
		)
	}

	var m MovieManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return MovieManifest{}, loaderr.Locate(fmt.Errorf("gamedebug: parse movie.yaml: %w", err), "", data, fixManifest)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return MovieManifest{}, loaderr.Locate(
				loaderr.Errorf("", "keep a single YAML document in movie.yaml and remove any --- separator", "gamedebug: movie.yaml must contain a single YAML document"),
				"", data, "",
			)
		}
		return MovieManifest{}, loaderr.Locate(fmt.Errorf("gamedebug: parse movie.yaml trailing data: %w", err), "", data, fixManifest)
	}
	if err := validateMovieManifest(m); err != nil {
		return MovieManifest{}, loaderr.Locate(err, "", data, "")
	}
	return m, nil
}

// LoadMovieManifest reads and parses movie.yaml from dir through os.Root.
func LoadMovieManifest(dir string) (MovieManifest, error) {
	if strings.TrimSpace(dir) == "" {
		return MovieManifest{}, errors.New("gamedebug: movie directory is empty")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return MovieManifest{}, err
	}
	defer root.Close()
	data, err := root.ReadFile("movie.yaml")
	if err != nil {
		return MovieManifest{}, err
	}
	m, err := ParseMovieManifest(data)
	if err != nil {
		return MovieManifest{}, loaderr.WithFile(err, filepath.Join(dir, "movie.yaml"))
	}
	return m, nil
}

func validateMovieManifest(m MovieManifest) error {
	if m.Version != MovieManifestVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of movie.yaml", MovieManifestVersion), "gamedebug: unsupported movie.yaml version %d (want %d)", m.Version, MovieManifestVersion)
	}
	if m.FPS <= 0 {
		return loaderr.Errorf("fps", "set fps to a positive integer that divides rate", "gamedebug: movie.yaml fps %d must be positive", m.FPS)
	}
	if m.Rate <= 0 {
		return loaderr.Errorf("rate", "set rate to a positive fixed simulation step rate", "gamedebug: movie.yaml rate %d must be positive", m.Rate)
	}
	if m.Rate%m.FPS != 0 {
		return loaderr.Errorf("fps", fmt.Sprintf("choose an fps that evenly divides rate (%d)", m.Rate), "gamedebug: movie.yaml rate %d is not divisible by fps %d", m.Rate, m.FPS)
	}
	if m.Frames < 0 {
		return loaderr.Errorf("frames", "set frames to a non-negative integer", "gamedebug: movie.yaml frames %d must be non-negative", m.Frames)
	}
	wantSteps := m.Frames * (m.Rate / m.FPS)
	if m.Steps != wantSteps {
		return loaderr.Errorf("steps", fmt.Sprintf("set steps to %d (frames * rate / fps)", wantSteps), "gamedebug: movie.yaml steps %d does not match frames*rate/fps (%d)", m.Steps, wantSteps)
	}
	if m.Size.Width < 0 || m.Size.Height < 0 {
		return loaderr.Errorf("size", "set size.width and size.height to non-negative pixel dimensions", "gamedebug: movie.yaml size %dx%d must be non-negative", m.Size.Width, m.Size.Height)
	}
	if m.Frames > 0 && (m.Size.Width <= 0 || m.Size.Height <= 0) {
		return loaderr.Errorf("size", "set positive size.width and size.height when frames > 0", "gamedebug: movie.yaml size %dx%d must be positive when frames > 0", m.Size.Width, m.Size.Height)
	}
	if strings.ContainsAny(m.Replay, "\\\x00") {
		return loaderr.Errorf("replay", "use forward slashes in replay paths", "gamedebug: movie.yaml replay path %q must use forward slashes", m.Replay)
	}
	switch m.Audio {
	case MovieAudioVideoOnly:
		if m.AudioSampleRate != 0 || m.AudioChannels != 0 {
			return loaderr.Errorf("audio", "remove audioSampleRate and audioChannels for video-only, or set audio: audio.wav", "gamedebug: movie.yaml audioSampleRate and audioChannels require audio: audio.wav")
		}
	case MovieAudioWAVFile:
		if m.AudioSampleRate <= 0 || m.AudioChannels <= 0 {
			return loaderr.Errorf("audio", "set positive audioSampleRate and audioChannels when audio is audio.wav", "gamedebug: movie.yaml audioSampleRate and audioChannels must be positive when audio is audio.wav")
		}
	default:
		return loaderr.Errorf("audio", fmt.Sprintf("set audio to %q or %q", MovieAudioVideoOnly, MovieAudioWAVFile), "gamedebug: unsupported movie.yaml audio mode %q", m.Audio)
	}
	return nil
}
