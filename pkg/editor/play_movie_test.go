package editor_test

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPlayBarMovieButtonRecordsAndWritesManifest(t *testing.T) {
	movieBase := t.TempDir()
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "MovieTest",
		Layers: []sceneformat.LayerDoc{
			{Name: "actors"},
		},
	}
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.PlayMovieDir = movieBase
	ed.PlayMovieFPS = 30
	ed.PlaySeed = 12345
	// Four frames' worth of captures, then the fifth blocks until Stop cancels it, so the headless Settle that Press and the waits run can quiesce.
	ed.PlayMovieCapture = gatedMovieCapture(4, 24, 16, color.RGBA{R: 30, G: 120, B: 200, A: 255})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800))
	app.Settle()

	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
		}
	})
	app.Settle()

	if !app.Exists("id:play-movie-btn") {
		t.Fatal("play-movie-btn not found in Play mode bar")
	}

	// Start movie recording from the Play bar button.
	app.Press("id:play-movie-btn")
	waitForCondition(t, 5*time.Second, "movie frames recorded", func() bool {
		app.Settle()
		return ed.PlayMovieRecording() && ed.PlayMovieFrames() >= 4
	})

	// Stop recording from the same Play bar button.
	app.Press("id:play-movie-btn")
	waitForCondition(t, 5*time.Second, "movie stopped", func() bool {
		app.Settle()
		return !ed.PlayMovieRecording()
	})

	manifest, ok := ed.LastPlayMovie()
	if !ok {
		t.Fatal("LastPlayMovie returned ok=false after stopping")
	}
	if manifest.Frames < 4 || manifest.FPS != 30 || manifest.Rate != 60 || manifest.Steps != manifest.Frames*2 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	if manifest.Seed != 12345 || manifest.Audio != gamedebug.MovieAudioVideoOnly {
		t.Fatalf("unexpected manifest seed/audio: %+v", manifest)
	}

	outDir := ed.PlayMovieDirPath()
	loaded, err := gamedebug.LoadMovieManifest(outDir)
	if err != nil {
		t.Fatalf("LoadMovieManifest(%q): %v", outDir, err)
	}
	if loaded != manifest {
		t.Fatalf("loaded manifest = %+v, want %+v", loaded, manifest)
	}
	if _, err := os.Stat(filepath.Join(outDir, "frame-000001.png")); err != nil {
		t.Fatalf("missing frame-000001.png: %v", err)
	}

	app.Post(func() {
		_ = ed.Stop()
	})
	app.Settle()
}

// gatedMovieCapture returns a Play movie capture that fills a w×h frame with c for the first frames calls and then blocks until the session's context is canceled. An unbounded recording posts its next frame as soon as the previous one is written, so a headless nsgotest Settle, which runs until no posts or batches are left, never returns while it is active; gating the capture bounds how many frames are recorded before the test stops it.
func gatedMovieCapture(frames, w, h int, c color.RGBA) func(context.Context) (*image.RGBA, error) {
	gate := make(chan struct{}, frames)
	for range frames {
		gate <- struct{}{}
	}
	return func(ctx context.Context) (*image.RGBA, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetRGBA(x, y, c)
			}
		}
		return img, nil
	}
}

func TestRemotePlayBarMovieActionCallsMCP(t *testing.T) {
	movieRoot := t.TempDir()
	loop := &gameloop.Loop{Rate: 60}
	steps := 0
	loop.Update = func(_ time.Duration) { steps++ }

	bridge := gamemcp.New(gamemcp.Config{
		Loop:     loop,
		MovieDir: movieRoot,
		CaptureFrame: func(_ context.Context) (*image.RGBA, error) {
			return image.NewRGBA(image.Rect(0, 0, 16, 16)), nil
		},
	})

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	defer ed.Close()

	srv := editor.NewRemoteBridgeServer(bridge, nil)
	ct, st := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()

	if err := ed.ConnectRemote(ctx, ct); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}

	if err := ed.RemoteStartMovie("remote-clip", 30, 0); err != nil {
		t.Fatalf("RemoteStartMovie: %v", err)
	}
	if !ed.RemoteSnapshot().MovieRecording {
		t.Fatal("RemoteSnapshot().MovieRecording = false after RemoteStartMovie")
	}

	// Wait until at least one PNG frame has landed on disk.
	waitForCondition(t, 5*time.Second, "remote movie frame written", func() bool {
		_, err := os.Stat(filepath.Join(movieRoot, "remote-clip", "frame-000001.png"))
		return err == nil
	})

	stopRes, err := ed.RemoteStopMovie()
	if err != nil {
		t.Fatalf("RemoteStopMovie: %v", err)
	}
	if ed.RemoteSnapshot().MovieRecording {
		t.Fatal("RemoteSnapshot().MovieRecording = true after RemoteStopMovie")
	}
	if !stopRes.Stopped || stopRes.Frames < 1 || stopRes.FPS != 30 {
		t.Fatalf("unexpected remote stop result: %+v", stopRes)
	}
	if _, err := gamedebug.LoadMovieManifest(filepath.Join(movieRoot, "remote-clip")); err != nil {
		t.Fatalf("LoadMovieManifest: %v", err)
	}
}
