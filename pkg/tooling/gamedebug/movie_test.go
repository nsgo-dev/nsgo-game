//go:build !release

package gamedebug

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func renderDeterministicSceneRGBA(step int, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 16, G: 24, B: 38, A: 255}
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, bg)
		}
	}
	// Deterministic moving marker whose position and tint depend solely on step.
	bx := (step * 3) % (w - 4)
	by := (step * 2) % (h - 4)
	fg := color.RGBA{
		R: uint8((step*7 + 40) & 0xff),
		G: uint8((step*11 + 80) & 0xff),
		B: uint8((step*13 + 120) & 0xff),
		A: 255,
	}
	for dy := range 4 {
		for dx := range 4 {
			img.SetRGBA(bx+dx, by+dy, fg)
		}
	}
	return img
}

func TestRecordMovie120FramesAt30FPSByteIdentical(t *testing.T) {
	recordOnce := func(dir string) MovieManifest {
		t.Helper()
		loop := &gameloop.Loop{Rate: 60}
		steps := 0
		draws := 0
		loop.Update = func(dt time.Duration) {
			if dt != time.Second/60 {
				t.Errorf("unexpected fixed dt = %v", dt)
			}
			steps++
		}
		loop.Draw = func(alpha float64) {
			if alpha != 0 {
				t.Errorf("unexpected draw alpha = %v, want 0", alpha)
			}
			draws++
		}

		sess, err := StartMovie(nil, loop, MovieOptions{
			Dir:    dir,
			FPS:    30,
			Frames: 120,
			Seed:   99537266,
			Replay: "runs/demo.replay.yaml",
			Capture: func(_ context.Context) (*image.RGBA, error) {
				return renderDeterministicSceneRGBA(steps, 32, 24), nil
			},
		})
		if err != nil {
			t.Fatalf("StartMovie: %v", err)
		}
		manifest, err := sess.Wait()
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
		if steps != 240 {
			t.Fatalf("steps = %d, want 240", steps)
		}
		if draws != 120 {
			t.Fatalf("draws = %d, want 120", draws)
		}
		if loop.Paused {
			t.Fatal("loop remained paused after movie completion")
		}
		if manifest.Frames != 120 || manifest.Steps != 240 {
			t.Fatalf("manifest counts = (%d frames, %d steps), want (120, 240)", manifest.Frames, manifest.Steps)
		}
		if manifest.FPS != 30 || manifest.Rate != 60 {
			t.Fatalf("manifest fps/rate = (%d, %d), want (30, 60)", manifest.FPS, manifest.Rate)
		}
		if manifest.Size != (MovieSize{Width: 32, Height: 24}) {
			t.Fatalf("manifest size = %+v, want 32x24", manifest.Size)
		}
		if manifest.Seed != 99537266 || manifest.Replay != "runs/demo.replay.yaml" {
			t.Fatalf("manifest seed/replay = (%d, %q)", manifest.Seed, manifest.Replay)
		}
		if manifest.Audio != MovieAudioVideoOnly {
			t.Fatalf("manifest audio = %q, want %q", manifest.Audio, MovieAudioVideoOnly)
		}
		return manifest
	}

	dirA := filepath.Join(t.TempDir(), "run-a")
	dirB := filepath.Join(t.TempDir(), "run-b")
	manA := recordOnce(dirA)
	manB := recordOnce(dirB)
	if manA != manB {
		t.Fatalf("manifests differ: %+v vs %+v", manA, manB)
	}

	rawA, err := os.ReadFile(filepath.Join(dirA, "movie.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rawB, err := os.ReadFile(filepath.Join(dirB, "movie.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rawA, rawB) {
		t.Fatalf("movie.yaml differs across runs:\nA:\n%s\nB:\n%s", rawA, rawB)
	}

	for frame := 1; frame <= 120; frame++ {
		name := fmt.Sprintf("frame-%06d.png", frame)
		pA, err := os.ReadFile(filepath.Join(dirA, name))
		if err != nil {
			t.Fatalf("read A %s: %v", name, err)
		}
		pB, err := os.ReadFile(filepath.Join(dirB, name))
		if err != nil {
			t.Fatalf("read B %s: %v", name, err)
		}
		if !bytes.Equal(pA, pB) {
			t.Fatalf("%s differs across two deterministic runs", name)
		}
		if frame == 1 || frame == 120 {
			cfg, err := png.DecodeConfig(bytes.NewReader(pA))
			if err != nil {
				t.Fatalf("decode %s: %v", name, err)
			}
			if cfg.Width != 32 || cfg.Height != 24 {
				t.Fatalf("%s dimensions = %dx%d, want 32x24", name, cfg.Width, cfg.Height)
			}
		}
	}

	if _, err := os.Stat(filepath.Join(dirA, MovieAudioWAVFile)); !os.IsNotExist(err) {
		t.Fatalf("video-only recording should not write %s", MovieAudioWAVFile)
	}
}

func TestRecordMovieSlowCaptureNeverDropsFrames(t *testing.T) {
	dir := t.TempDir()
	loop := &gameloop.Loop{Rate: 60}
	var steps int
	var inFlight atomic.Int32
	var capturedSteps []int

	loop.Update = func(_ time.Duration) { steps++ }

	// Simulate rendering 2x slower than real time (35ms per 60fps frame = 16.67ms).
	const wantFrames = 8
	sess, err := StartMovie(nil, loop, MovieOptions{
		Dir:    dir,
		FPS:    60,
		Frames: wantFrames,
		Capture: func(_ context.Context) (*image.RGBA, error) {
			if prev := inFlight.Add(1); prev != 1 {
				t.Errorf("overlapping capture detected (%d in flight)", prev)
			}
			defer inFlight.Add(-1)

			cur := steps
			time.Sleep(35 * time.Millisecond)
			if steps != cur {
				t.Errorf("loop stepped during slow capture: before=%d after=%d", cur, steps)
			}
			capturedSteps = append(capturedSteps, cur)
			return renderDeterministicSceneRGBA(cur, 16, 16), nil
		},
	})
	if err != nil {
		t.Fatalf("StartMovie: %v", err)
	}
	manifest, err := sess.Wait()
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if manifest.Frames != wantFrames || manifest.Steps != wantFrames {
		t.Fatalf("manifest = %+v, want %d frames and %d steps", manifest, wantFrames, wantFrames)
	}
	if len(capturedSteps) != wantFrames {
		t.Fatalf("captured %d frames, want %d", len(capturedSteps), wantFrames)
	}
	for i, s := range capturedSteps {
		if s != i+1 {
			t.Fatalf("frame %d captured at step %d, want %d (dropped or skipped frame)", i+1, s, i+1)
		}
		name := filepath.Join(dir, fmt.Sprintf("frame-%06d.png", i+1))
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("missing frame %s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("corrupt PNG %s: %v", name, err)
		}
		if img.Bounds().Dx() != 16 || img.Bounds().Dy() != 16 {
			t.Fatalf("frame %d size = %v, want 16x16", i+1, img.Bounds())
		}
	}
}

func TestRecordMovieUntilStopAndRestorePaused(t *testing.T) {
	dir := t.TempDir()
	loop := &gameloop.Loop{Rate: 60, Paused: false}
	steps := 0
	loop.Update = func(_ time.Duration) { steps++ }

	reached := make(chan struct{})
	var signalled atomic.Bool

	stop, err := RecordMovie(nil, loop, MovieOptions{
		Dir:    dir,
		FPS:    30,
		Frames: 0, // record until stop()
		Capture: func(_ context.Context) (*image.RGBA, error) {
			return renderDeterministicSceneRGBA(steps, 16, 12), nil
		},
		OnFrame: func(frame int) {
			if frame >= 5 && signalled.CompareAndSwap(false, true) {
				close(reached)
			}
		},
	})
	if err != nil {
		t.Fatalf("RecordMovie: %v", err)
	}
	if !loop.Paused {
		t.Fatal("RecordMovie did not pause loop")
	}

	<-reached
	if err := stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// Idempotent second stop.
	if err := stop(); err != nil {
		t.Fatalf("second stop: %v", err)
	}
	if loop.Paused {
		t.Fatal("stop did not restore loop.Paused to false")
	}

	manifest, err := LoadMovieManifest(dir)
	if err != nil {
		t.Fatalf("LoadMovieManifest: %v", err)
	}
	if manifest.Frames < 5 {
		t.Fatalf("frames = %d, want >= 5", manifest.Frames)
	}
	if manifest.Steps != manifest.Frames*2 {
		t.Fatalf("steps = %d, want %d", manifest.Steps, manifest.Frames*2)
	}
}

func TestRecordMovieRefusesNonDividingRates(t *testing.T) {
	loop := &gameloop.Loop{Rate: 60}
	capFn := func(_ context.Context) (*image.RGBA, error) {
		return renderDeterministicSceneRGBA(0, 8, 8), nil
	}
	for _, fps := range []int{0, -30, 24, 45, 120} {
		if _, err := RecordMovie(nil, loop, MovieOptions{
			Dir:     t.TempDir(),
			FPS:     fps,
			Frames:  1,
			Capture: capFn,
		}); err == nil {
			t.Fatalf("RecordMovie(rate=60, fps=%d) succeeded, want error", fps)
		}
	}
}

func TestRecordMovieOfflineAudioWAV(t *testing.T) {
	recordWithAudio := func(dir string) ([]byte, MovieManifest) {
		t.Helper()
		loop := &gameloop.Loop{Rate: 60}
		steps := 0
		loop.Update = func(_ time.Duration) { steps++ }

		mixer := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
		sampleIdx := 0

		sess, err := StartMovie(nil, loop, MovieOptions{
			Dir:             dir,
			FPS:             30,
			Frames:          10,
			AudioSampleRate: mixer.SampleRate(),
			AudioChannels:   mixer.Channels(),
			Capture: func(_ context.Context) (*image.RGBA, error) {
				return renderDeterministicSceneRGBA(steps, 16, 16), nil
			},
			Audio: func(dst []float32) error {
				src := make([]float32, len(dst))
				for i := 0; i < len(src); i += 2 {
					v := float32(0.25 * math.Sin(2*math.Pi*440*float64(sampleIdx)/48000))
					src[i] = v
					src[i+1] = v
					sampleIdx++
				}
				mixer.Mix(dst, src, "master")
				return nil
			},
		})
		if err != nil {
			t.Fatalf("StartMovie: %v", err)
		}
		manifest, err := sess.Wait()
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
		wavBytes, err := os.ReadFile(filepath.Join(dir, MovieAudioWAVFile))
		if err != nil {
			t.Fatalf("read audio.wav: %v", err)
		}
		return wavBytes, manifest
	}

	wavA, manA := recordWithAudio(t.TempDir())
	wavB, manB := recordWithAudio(t.TempDir())
	if !bytes.Equal(wavA, wavB) {
		t.Fatal("audio.wav differs across two deterministic runs")
	}
	if manA != manB {
		t.Fatalf("manifests differ: %+v vs %+v", manA, manB)
	}
	if manA.Audio != MovieAudioWAVFile || manA.AudioSampleRate != 48000 || manA.AudioChannels != 2 {
		t.Fatalf("unexpected audio manifest fields: %+v", manA)
	}

	samples, sr, ch, err := sound.DecodeWAV(wavA)
	if err != nil {
		t.Fatalf("DecodeWAV: %v", err)
	}
	// 10 frames at 30 fps = 1/3 second = 16000 stereo frames = 32000 interleaved samples.
	if sr != 48000 || ch != 2 || len(samples) != 16000*2 {
		t.Fatalf("decoded WAV = (%d samples, %d Hz, %d ch), want (32000, 48000, 2)", len(samples), sr, ch)
	}
}

func TestRecordMovieOnLiveScopeStopFromEngineGoroutine(t *testing.T) {
	dir := t.TempDir()
	loop := &gameloop.Loop{Rate: 60}
	steps := 0
	loop.Update = func(_ time.Duration) { steps++ }

	var sess *MovieSession
	frameReached := make(chan struct{})
	var signalled atomic.Bool

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop.Run(cx)
		var err error
		sess, err = StartMovie(cx, loop, MovieOptions{
			Dir:    dir,
			FPS:    30,
			Frames: 0,
			Capture: func(_ context.Context) (*image.RGBA, error) {
				time.Sleep(5 * time.Millisecond)
				return renderDeterministicSceneRGBA(steps, 16, 16), nil
			},
			OnFrame: func(frame int) {
				if frame >= 3 && signalled.CompareAndSwap(false, true) {
					close(frameReached)
				}
			},
		})
		if err != nil {
			t.Errorf("StartMovie on live scope: %v", err)
		}
		return core.View{Style: core.Style{Width: core.Pt(64), Height: core.Pt(64)}}
	})

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		select {
		case <-frameReached:
			goto reached
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for live-scope movie frames")
reached:

	// Call Stop directly on the engine goroutine to verify it never deadlocks.
	var stopMan MovieManifest
	var stopErr error
	app.Post(func() {
		stopMan, stopErr = sess.Stop()
	})
	app.Settle()

	if stopErr != nil {
		t.Fatalf("Stop on engine goroutine: %v", stopErr)
	}
	if stopMan.Frames < 3 {
		t.Fatalf("frames = %d, want >= 3", stopMan.Frames)
	}
	if _, err := LoadMovieManifest(dir); err != nil {
		t.Fatalf("LoadMovieManifest: %v", err)
	}
}

func TestMovieManifestRoundTripAndValidation(t *testing.T) {
	want := MovieManifest{
		Version:         MovieManifestVersion,
		FPS:             30,
		Rate:            60,
		Frames:          120,
		Steps:           240,
		Size:            MovieSize{Width: 640, Height: 360},
		Seed:            42,
		Replay:          "replays/boss.replay.yaml",
		Audio:           MovieAudioWAVFile,
		AudioSampleRate: 48000,
		AudioChannels:   2,
	}
	raw1, err := EncodeMovieManifest(want)
	if err != nil {
		t.Fatalf("EncodeMovieManifest: %v", err)
	}
	got, err := ParseMovieManifest(raw1)
	if err != nil {
		t.Fatalf("ParseMovieManifest: %v", err)
	}
	if got != want {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
	raw2, err := EncodeMovieManifest(got)
	if err != nil {
		t.Fatalf("second EncodeMovieManifest: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip encode not byte-identical:\n1:\n%s\n2:\n%s", raw1, raw2)
	}

	invalid := []struct {
		name string
		yaml string
	}{
		{"unknown field", string(raw1) + "extra: true\n"},
		{"trailing document", string(raw1) + "---\nversion: 1\n"},
		{"bad version", strings.Replace(string(raw1), "version: 1", "version: 2", 1)},
		{"non-dividing rate", strings.Replace(string(raw1), "fps: 30", "fps: 24", 1)},
		{"mismatched steps", strings.Replace(string(raw1), "steps: 240", "steps: 241", 1)},
		{"video-only with sample rate", strings.Replace(string(raw1), "audio: audio.wav", "audio: video-only", 1)},
		{"unknown audio mode", strings.Replace(string(raw1), "audio: audio.wav", "audio: mp3", 1)},
		{"backslash replay path", strings.Replace(string(raw1), "replays/boss.replay.yaml", `replays\boss.replay.yaml`, 1)},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseMovieManifest([]byte(tc.yaml)); err == nil {
				t.Fatalf("ParseMovieManifest(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestDevMovieOptionsFromEnv(t *testing.T) {
	t.Setenv(MovieDirEnv, "")
	t.Setenv(MovieFPSEnv, "")
	t.Setenv(MovieFramesEnv, "")
	t.Setenv(MovieReplayEnv, "")

	if _, ok, err := DevMovieOptions(); err != nil || ok {
		t.Fatalf("unset env = (ok=%v, err=%v), want (false, nil)", ok, err)
	}

	t.Setenv(MovieDirEnv, "/tmp/movie-out")
	t.Setenv(MovieFPSEnv, "30")
	t.Setenv(MovieFramesEnv, "120")
	t.Setenv(MovieReplayEnv, "runs/clear.replay.yaml")

	opts, ok, err := DevMovieOptions()
	if err != nil || !ok {
		t.Fatalf("DevMovieOptions = (ok=%v, err=%v)", ok, err)
	}
	if opts.Dir != filepath.Clean("/tmp/movie-out") || opts.FPS != 30 || opts.Frames != 120 || opts.Replay != "runs/clear.replay.yaml" {
		t.Fatalf("DevMovieOptions = %+v", opts)
	}

	t.Setenv(MovieFPSEnv, "nope")
	if _, _, err := DevMovieOptions(); err == nil {
		t.Fatal("invalid MovieFPSEnv should fail")
	}
}
