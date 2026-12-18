package main

import (
	_ "embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
)

// gameYAML is SlideGem's project file, which holds its settings: window, virtual resolution, audio bus and export presets. The board's 36 cell bindings follow its layout, so they stay in code (bindCellActions).
//
//go:embed game.yaml
var gameYAML []byte

// varsYAML holds SlideGem's editable gameplay tuning values (starting moves, scoring, animation timings, default seed).
//
//go:embed vars.yaml
var varsYAML []byte

type slideGemConfig struct {
	project  *project.File
	viewport screen.Viewport
	varsDoc  *flow.VarsDoc

	initialMoves int
	swapDuration time.Duration
	popDuration  time.Duration
	defaultSeed  uint64
}

var playgroundOverlay = assets.WebOverlay("slidegem")

var activeConfig = mustLoadInitialConfig()

// gameProject is the parsed game.yaml (with any playground overlay applied).
var gameProject = activeConfig.project

// gameViewport maps the window onto the virtual resolution game.yaml sets.
var gameViewport = activeConfig.viewport

// VirtualWidth and VirtualHeight define SlideGem's portrait-friendly virtual canvas, as game.yaml sets it.
var (
	VirtualWidth  = gameViewport.Width
	VirtualHeight = gameViewport.Height
)

// Gameplay tuning values loaded from vars.yaml (with any playground overlay applied).
var (
	// InitialMoves is the starting move budget for each puzzle run.
	InitialMoves = activeConfig.initialMoves
	swapDuration = activeConfig.swapDuration
	popDuration  = activeConfig.popDuration
	defaultSeed  = activeConfig.defaultSeed
)

func mustLoadInitialConfig() slideGemConfig {
	cfg, applied, err := loadSlideGemConfig(playgroundOverlay)
	if err != nil && playgroundOverlay != nil {
		assets.ReportWebOverlay("slidegem", nil, err)
		cfg, _, err = loadSlideGemConfig(nil)
		if err != nil {
			panic(fmt.Sprintf("slidegem: embedded config invalid: %v", err))
		}
		return cfg
	}
	if err != nil {
		panic(fmt.Sprintf("slidegem: config invalid: %v", err))
	}
	assets.ReportWebOverlay("slidegem", applied, nil)
	return cfg
}

func loadSlideGemConfig(overlay fs.FS) (slideGemConfig, []string, error) {
	var applied []string

	projBytes, ok := assets.ReadOverlayFile(overlay, project.FileName, gameYAML)
	if ok {
		applied = append(applied, project.FileName)
	}
	proj, err := project.Parse(projBytes)
	if err != nil {
		return slideGemConfig{}, nil, loaderr.WithFile(err, project.FileName)
	}
	vp, _ := proj.Viewport()

	varsBytes, ok := assets.ReadOverlayFile(overlay, flow.VarsFileName, varsYAML)
	if ok {
		applied = append(applied, flow.VarsFileName)
	}
	varsDoc, err := flow.ParseVars(varsBytes)
	if err != nil {
		return slideGemConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}
	varsStore, err := flow.NewVars(varsDoc)
	if err != nil {
		return slideGemConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}

	cfg := slideGemConfig{
		project:      proj,
		viewport:     vp,
		varsDoc:      varsDoc,
		initialMoves: varIntRange(varsStore, "initial_moves", 25, 1, 999),
		swapDuration: time.Duration(varIntRange(varsStore, "swap_duration_ms", 135, 16, 2000)) * time.Millisecond,
		popDuration:  time.Duration(varIntRange(varsStore, "pop_duration_ms", 180, 16, 2000)) * time.Millisecond,
		defaultSeed:  uint64(varIntRange(varsStore, "default_seed", 20260303, 1, 1<<31-1)),
	}
	return cfg, applied, nil
}

func varIntRange(v *flow.Vars, name string, fallback, minVal, maxVal int) int {
	if v == nil {
		return fallback
	}
	n, err := v.Int(name)
	if err != nil {
		return fallback
	}
	return max(minVal, min(maxVal, n))
}
