package main

import (
	"bytes"
	_ "embed"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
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
		"vars.yaml": []byte("version: 1\nvars:\n  - name: initial_moves\n    kind: int\n    default: 42\n    min: 5\n    max: 99\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	cfg, applied, err := loadSlideGemConfig(ov)
	if err != nil {
		t.Fatalf("loadSlideGemConfig(overlay): %v", err)
	}
	if len(applied) != 1 || applied[0] != "vars.yaml" {
		t.Fatalf("applied = %v, want [vars.yaml]", applied)
	}
	if cfg.initialMoves != 42 {
		t.Fatalf("initialMoves = %d, want 42", cfg.initialMoves)
	}

	badOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 2\nvars: []\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	_, _, err = loadSlideGemConfig(badOv)
	if le, ok := loaderr.As(err); !ok || le.File != "vars.yaml" || le.Line == 0 {
		t.Fatalf("expected *loaderr.Error with file and line, got %v", err)
	}

	extremeOv, err := assets.NewOverlayFS(map[string][]byte{
		"vars.yaml": []byte("version: 1\nvars:\n  - name: initial_moves\n    kind: int\n    default: -10\n  - name: swap_duration_ms\n    kind: int\n    default: 0\n  - name: default_seed\n    kind: int\n    default: -3\n"),
	})
	if err != nil {
		t.Fatalf("NewOverlayFS: %v", err)
	}
	extremeCfg, _, err := loadSlideGemConfig(extremeOv)
	if err != nil {
		t.Fatalf("loadSlideGemConfig(extreme): %v", err)
	}
	if extremeCfg.initialMoves < 1 || extremeCfg.swapDuration <= 0 || extremeCfg.defaultSeed < 1 {
		t.Fatalf("extreme values were not clamped safely: %+v", extremeCfg)
	}
}

func TestInitialMovesDrivesTheBoardMoveBudget(t *testing.T) {
	if got := NewBoard(1).MovesLeft(); got != InitialMoves {
		t.Fatalf("NewBoard MovesLeft = %d, want InitialMoves %d from vars.yaml", got, InitialMoves)
	}
}
