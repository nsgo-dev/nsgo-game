package assets_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestNewOverlayFSAndReadOverlayFile(t *testing.T) {
	ov, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml":           []byte("version: 1\n"),
		"resources/level.tmj": []byte(`{"width":10}`),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}

	got, ok := assets.ReadOverlayFile(ov, "vars.yaml", []byte("fallback"))
	if !ok || string(got) != "version: 1\n" {
		t.Fatalf("ReadOverlayFile(vars.yaml) = (%q, %v), want (%q, true)", got, ok, "version: 1\n")
	}

	// Returned slice must be an independent copy.
	got[0] = 'X'
	again, ok := assets.ReadOverlayFile(ov, "vars.yaml", nil)
	if !ok || string(again) != "version: 1\n" {
		t.Fatalf("overlay mutated through returned slice: %q", again)
	}

	// Missing file falls back.
	fb, ok := assets.ReadOverlayFile(ov, "missing.yaml", []byte("default"))
	if ok || string(fb) != "default" {
		t.Fatalf("ReadOverlayFile(missing) = (%q, %v), want (%q, false)", fb, ok, "default")
	}

	// Invalid paths are refused safely.
	for _, bad := range []string{"", "../secret", "a/../vars.yaml", "/etc/passwd", `a\b`, "a\x00b"} {
		if _, err := assets.NewOverlayFS(map[string][]byte{bad: []byte("x")}); err == nil {
			t.Errorf("NewOverlayFS accepted invalid path %q", bad)
		}
		if data, ok := assets.ReadOverlayFile(ov, bad, []byte("safe")); ok || string(data) != "safe" {
			t.Errorf("ReadOverlayFile(%q) = (%q, %v), want fallback", bad, data, ok)
		}
	}
}

func TestWithOverlayOverridesBaseFSAndFallsThrough(t *testing.T) {
	base := fstest.MapFS{
		"level1.tmj": &fstest.MapFile{Data: []byte("base-level")},
		"other.txt":  &fstest.MapFile{Data: []byte("base-other")},
	}
	ov, err := assets.NewOverlayFS(map[string][]byte{
		"resources/level1.tmj": []byte("overlay-level"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}

	var (
		gotLevel []byte
		gotOther []byte
		loadErr  error
		done     bool
	)

	// The completion callback is delivered on the UI loop, which only runs while the test drives it, so wait with app.WaitUntil rather than blocking on a channel.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := assets.NewManager(cx, assets.WithFS(base), assets.WithOverlay(ov))
		mgr.Group("g").
			AddBytes("level", "asset:level1.tmj").
			AddBytes("other", "asset:other.txt")
		mgr.LoadGroup("g", func(err error) {
			if err == nil {
				gotLevel, _ = mgr.Bytes("level")
				gotOther, _ = mgr.Bytes("other")
			}
			loadErr = err
			done = true
		})
		return core.View{}
	})

	app.WaitUntil(5*time.Second, func() bool { return done })
	if loadErr != nil {
		t.Fatalf("LoadGroup: %v", loadErr)
	}

	if string(gotLevel) != "overlay-level" {
		t.Fatalf("level = %q, want %q", gotLevel, "overlay-level")
	}
	if string(gotOther) != "base-other" {
		t.Fatalf("other = %q, want %q", gotOther, "base-other")
	}
}
