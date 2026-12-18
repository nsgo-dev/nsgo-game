package main

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestBackgroundSceneLoadAndSwitchWhenLoaded exercises assets.Group.AddScene,
// assets.LoadingScreen, scene.Manager.SwitchWhenLoaded, and scene.Manager.Reload
// end-to-end against Field Medic's scenes/ward.scene.yaml.
func TestBackgroundSceneLoadAndSwitchWhenLoaded(t *testing.T) {
	gate := make(chan struct{})
	var (
		assetsMgr  *assets.Manager
		wardGroup  *assets.Group
		sceneMgr   *scene.Manager
		wardEnters int
		wardExits  int
	)

	titleCtrl := &scene.Controller{
		View: func(*core.Scope) core.Node {
			return core.Text{TestID: "title-screen", Content: "Field Medic"}
		},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		assetsMgr = assets.NewManager(cx, assets.WithReadAsset(func(ctx context.Context, uri string) ([]byte, error) {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return fs.ReadFile(sceneFiles, uri)
		}))
		wardGroup = assetsMgr.Group("ward").AddScene("ward", "scenes/ward.scene.yaml", nil)

		sceneMgr = scene.NewManager(cx)
		sceneMgr.LoadingView = func(_ *core.Scope, g scene.Loader) core.Node {
			return assets.LoadingScreen{
				Manager: assetsMgr,
				Group:   g.Name(),
				Title:   "Loading ward…",
				TestID:  "ward-loading-screen",
			}
		}
		sceneMgr.Switch(titleCtrl, nil)
		return sceneMgr.View(scene.HostOptions{})
	})

	if !app.Exists("id:title-screen") {
		t.Fatal("title screen not mounted")
	}

	// SwitchWhenLoaded starts loading scenes/ward.scene.yaml in the background and
	// mounts assets.LoadingScreen after DefaultLoadingShowDelay.
	app.Post(func() {
		sceneMgr.SwitchWhenLoaded(wardGroup, func() *scene.Controller {
			built, ok := wardGroup.Scene("ward")
			if !ok || built == nil {
				t.Fatal("wardGroup.Scene(ward) missing when next ran")
			}
			return &scene.Controller{
				Enter: func(*core.Scope) { wardEnters++ },
				Exit:  func() { wardExits++ },
				View: func(*core.Scope) core.Node {
					return core.Text{TestID: "ward-loaded", Content: built.Doc.Name}
				},
			}
		}, scene.Fade(100*time.Millisecond, core.RGB(0x05070D)))
	})
	app.Advance(assets.DefaultLoadingShowDelay + 50*time.Millisecond)
	app.Settle()

	if !sceneMgr.Loading() || sceneMgr.LoadingGroup() != wardGroup {
		t.Fatalf("expected SwitchWhenLoaded to wait on wardGroup (Loading=%v)", sceneMgr.Loading())
	}
	if !app.Exists("id:ward-loading-screen") {
		t.Fatal("expected assets.LoadingScreen to appear while ward scene loads")
	}

	// Unblock scene read; SwitchWhenLoaded switches to the built ward scene.
	close(gate)
	app.WaitUntil(2*time.Second, func() bool {
		return !sceneMgr.Loading() && wardGroup.Done() && wardEnters == 1
	})
	app.Advance(150 * time.Millisecond)
	app.Settle()

	if app.Exists("id:ward-loading-screen") {
		t.Fatal("loading screen stayed mounted after ward scene loaded")
	}
	if !app.Exists("id:ward-loaded") {
		t.Fatal("loaded ward view not mounted")
	}
	built, ok := wardGroup.Scene("ward")
	if !ok || built == nil || built.Object("ada") == nil {
		t.Fatalf("built ward scene missing object ada: %v, %v", built, ok)
	}

	// Reload exits and re-enters the active ward controller.
	app.Post(func() {
		sceneMgr.Reload(nil)
	})
	app.Settle()
	if wardExits != 1 || wardEnters != 2 {
		t.Fatalf("after Reload: wardExits=%d wardEnters=%d, want 1, 2", wardExits, wardEnters)
	}
}
