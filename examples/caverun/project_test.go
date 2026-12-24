package main

import (
	"bytes"
	_ "embed"
	"os"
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
	level, err := os.ReadFile("resources/level1.tmj")
	if err != nil {
		t.Fatal(err)
	}
	fsys["resources/level1.tmj"] = &fstest.MapFile{Data: level}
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
	app := nsgotest.Start(t, Root, caveRunTestMediaOptions())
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
		"vars.yaml": []byte("version: 1\nvars:\n  - name: max_hearts\n    kind: int\n    default: 6\n    min: 1\n    max: 9\n  - name: player_move_speed\n    kind: float\n    default: 180\n    min: 30\n    max: 260\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	cfg, applied, err := loadCaveRunConfig(ov)
	if err != nil {
		t.Fatalf("loadCaveRunConfig(overlay): %v", err)
	}
	if len(applied) != 1 || applied[0] != "vars.yaml" {
		t.Fatalf("applied = %v, want [vars.yaml]", applied)
	}
	if cfg.maxHearts != 6 || cfg.playerMoveSpeed != 180 {
		t.Fatalf("overlay values = (hearts=%d, speed=%v), want (6, 180)", cfg.maxHearts, cfg.playerMoveSpeed)
	}

	badOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 99\nvars: []\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	_, _, err = loadCaveRunConfig(badOv)
	le, ok := loaderr.As(err)
	if !ok || le.File != "vars.yaml" || le.Line == 0 {
		t.Fatalf("expected *loaderr.Error with file and line, got %v", err)
	}

	// Unbounded or extreme values (e.g. min/max removed by user) clamp safely without panicking or overflowing float32.
	extremeOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 1\nvars:\n  - name: max_hearts\n    kind: int\n    default: -5\n  - name: player_move_speed\n    kind: float\n    default: 1e300\n  - name: player_jump_vel\n    kind: float\n    default: 100\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	extremeCfg, _, err := loadCaveRunConfig(extremeOv)
	if err != nil {
		t.Fatalf("loadCaveRunConfig(extreme): %v", err)
	}
	if extremeCfg.maxHearts < 1 || !(extremeCfg.playerMoveSpeed > 0) || !(extremeCfg.playerJumpVel < 0) {
		t.Fatalf("extreme values were not clamped safely: %+v", extremeCfg)
	}
}
