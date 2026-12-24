package main

import (
	"bytes"
	_ "embed"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

//go:embed nsgo.yaml
var nsgoYAML []byte

// TestProjectFileIsValidAndCanonical checks that game.yaml is in the form game project fmt writes, that nsgo.yaml agrees with it and that its autoloads load, as game project check and game project -check sync do.
func TestProjectFileIsValidAndCanonical(t *testing.T) {
	fsys := fstest.MapFS{project.FileName: {Data: gameYAML}, project.NSGoFileName: {Data: nsgoYAML}}
	if _, err := project.Check(fsys); err != nil {
		t.Fatal(err)
	}
	if canonical, err := project.Encode(gameProject); err != nil || !bytes.Equal(canonical, gameYAML) {
		t.Fatalf("game.yaml is not canonical (%v); run game project fmt:\n%s", err, canonical)
	}
}

// TestTouchLayoutIsCanonical checks that controls.touch.yaml is in the form input.EncodeTouchLayout writes, so a layout the game saves for the player starts from the same text.
func TestTouchLayoutIsCanonical(t *testing.T) {
	canonical, err := input.EncodeTouchLayout(touchLayout)
	if err != nil || !bytes.Equal(canonical, touchLayoutYAML) {
		t.Fatalf("controls.touch.yaml is not canonical (%v); write it as input.EncodeTouchLayout does:\n%s", err, canonical)
	}
}

func TestRootTitlesTheWindowFromTheProject(t *testing.T) {
	app := nsgotest.Start(t, Root)
	if app.Title != gameProject.Title() {
		t.Fatalf("window title = %q, want %q", app.Title, gameProject.Title())
	}
}

func TestVarsIsCanonicalAndOverlayOverridesConfig(t *testing.T) {
	canonical, err := flow.EncodeVars(activeConfig.varsDoc)
	if err != nil || !bytes.Equal(canonical, varsYAML) {
		t.Fatalf("vars.yaml is not canonical (%v):\n%s", err, canonical)
	}

	ov, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 1\nvars:\n  - name: player_max_hp\n    kind: int\n    default: 10\n    min: 1\n    max: 20\n  - name: spawn_rate_scale\n    kind: float\n    default: 2\n    min: 0.25\n    max: 3\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	cfg, applied, err := loadStarburstConfig(ov)
	if err != nil {
		t.Fatalf("loadStarburstConfig(overlay): %v", err)
	}
	if len(applied) != 1 || applied[0] != "vars.yaml" {
		t.Fatalf("applied = %v, want [vars.yaml]", applied)
	}
	if cfg.playerMaxHP != 10 || cfg.spawnRateScale != 2 {
		t.Fatalf("overlay values = (hp=%d, spawn=%v), want (10, 2)", cfg.playerMaxHP, cfg.spawnRateScale)
	}

	badOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 2\nvars: []\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	_, _, err = loadStarburstConfig(badOv)
	if le, ok := loaderr.As(err); !ok || le.File != "vars.yaml" || le.Line == 0 {
		t.Fatalf("expected *loaderr.Error with file and line, got %v", err)
	}

	extremeOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 1\nvars:\n  - name: player_max_hp\n    kind: int\n    default: 0\n  - name: nova_cooldown_sec\n    kind: float\n    default: 0\n  - name: orb_magnet_radius\n    kind: float\n    default: -5\n  - name: spawn_rate_scale\n    kind: float\n    default: 1e300\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	extremeCfg, _, err := loadStarburstConfig(extremeOv)
	if err != nil {
		t.Fatalf("loadStarburstConfig(extreme): %v", err)
	}
	if extremeCfg.playerMaxHP < 1 || !(extremeCfg.novaCooldownSec > 0) || !(extremeCfg.orbMagnetRadius > 0) || !(extremeCfg.spawnRateScale > 0) {
		t.Fatalf("extreme values were not clamped safely: %+v", extremeCfg)
	}
}
