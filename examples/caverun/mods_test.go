//go:build !js && !android && !ios

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
)

func TestCaveRunModSDKAndSampleMod(t *testing.T) {
	kitDir := t.TempDir()
	surface := caveRunModSurface()
	if err := modding.WriteSDK(kitDir, surface); err != nil {
		t.Fatalf("WriteSDK: %v", err)
	}

	sampleDir := filepath.Join(kitDir, "sample-mod")
	checkRep, err := modding.CheckModDir(sampleDir, modding.CheckOptions{Surface: &surface})
	if err != nil {
		t.Fatalf("CheckModDir(sample-mod): %v", err)
	}
	if !checkRep.OK() {
		t.Fatalf("Cave Run sample mod failed check: %+v", checkRep.Diagnostics)
	}

	testRep, err := modtest.RunFile(filepath.Join(sampleDir, modtest.DefaultTestFile), modtest.RunOptions{})
	if err != nil {
		t.Fatalf("modtest.RunFile(sample-mod): %v", err)
	}
	if !testRep.OK() {
		t.Fatalf("Cave Run sample mod tests failed:\n%s", testRep.String())
	}

	// Verify HandleSDKEnv writes the kit when NSGO_MOD_SDK_OUT is set.
	envKit := filepath.Join(t.TempDir(), "env-kit")
	t.Setenv(modding.EnvModSDKOut, envKit)
	handled, err := modding.HandleSDKEnv(surface)
	if err != nil || !handled {
		t.Fatalf("HandleSDKEnv = (%v, %v), want (true, nil)", handled, err)
	}
	if _, err := os.Stat(filepath.Join(envKit, modding.KitManifestFile)); err != nil {
		t.Fatalf("HandleSDKEnv did not write %s: %v", modding.KitManifestFile, err)
	}
}

func TestCaveRunLoadsDevModAndReactsToGemEvent(t *testing.T) {
	kitDir := t.TempDir()
	if err := modding.WriteSDK(kitDir, caveRunModSurface()); err != nil {
		t.Fatalf("WriteSDK: %v", err)
	}
	sampleDir := filepath.Join(kitDir, "sample-mod")
	t.Setenv(modding.EnvModDevDir, sampleDir)
	t.Setenv(modding.EnvModDevWatch, "")

	app, g := startCaveRun(t)

	if g == nil || g.mods == nil || g.mods.mgr == nil {
		t.Fatal("Cave Run mod manager not initialized")
	}
	info, ok := g.mods.mgr.Info("com.caverun.bonus-gems")
	if !ok || info.State != modding.StateLoaded {
		t.Fatalf("sample mod info = (%+v, %v), want StateLoaded", info, ok)
	}

	// Emit gem_collected to verify the live bridge grants +50 bonus score and spawns a popup.
	app.Post(func() {
		g.level.score = 100
		popupsBefore := len(g.level.popups)
		g.emitModEvent("gem_collected", map[string]any{"value": 100, "gems": 1, "score": 100})
		if g.level.score != 150 {
			t.Errorf("score after bonus-gems mod = %d, want 150", g.level.score)
		}
		if len(g.level.popups) != popupsBefore+1 {
			t.Errorf("popups = %d, want %d", len(g.level.popups), popupsBefore+1)
		}
	})
	app.Settle()
}
