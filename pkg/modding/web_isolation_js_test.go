//go:build js

package modding_test

import (
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestWebSandboxCapabilitiesAndIframeIsolation(t *testing.T) {
	caps := modding.SandboxCapabilities()
	if caps.CanInterrupt {
		t.Fatal("expected CanInterrupt == false on GOOS=js")
	}
	if caps.MemoryQuota {
		t.Fatal("expected MemoryQuota == false on GOOS=js")
	}

	fsys := fstest.MapFS{
		"isolated/mod.yaml": {Data: []byte("manifestVersion: 1\nid: isolated\nname: Isolated\nversion: 1.0.0\nentry: mod.js\n")},
		"isolated/mod.js":   {Data: []byte(`export function origin() { return String(window.origin); }`)},
	}

	if !caps.WebIsolated {
		var loadErr error
		var state modding.ModState
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			if _, err := mgr.DiscoverFS(fsys); err != nil {
				t.Fatalf("DiscoverFS: %v", err)
			}
			loadErr = mgr.Load("isolated")
			info, _ := mgr.Info("isolated")
			state = info.State
			return core.View{}
		})
		if !errors.Is(loadErr, modding.ErrWebUnisolated) || !errors.Is(loadErr, tsx.ErrUnisolated) || state != modding.StateFailed {
			t.Fatalf("without iframe support: Load = %v, state = %v; want ErrWebUnisolated wrapping tsx.ErrUnisolated and failed", loadErr, state)
		}
		return
	}

	var mgr *modding.Manager
	var loadErr error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		loadErr = mgr.Load("isolated")
		return core.View{}
	})
	if loadErr != nil {
		t.Fatalf("Load without WebUnisolated failed on DOM web host: %v", loadErr)
	}

	var got any
	var callErr error
	done := false
	app.Post(func() {
		mgr.Call("isolated", "origin", nil, func(res any, err error) {
			got, callErr, done = res, err, true
		})
	})
	app.WaitUntil(5*time.Second, func() bool { return done })
	if callErr != nil || got != "null" {
		t.Fatalf("isolated mod origin = (%v, %v), want opaque origin \"null\"", got, callErr)
	}
}
