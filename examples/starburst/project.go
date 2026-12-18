package main

import (
	_ "embed"
	"fmt"
	"io/fs"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
)

// gameYAML is Starburst's project file, which holds its settings: window, virtual resolution, input map and export presets.
//
//go:embed game.yaml
var gameYAML []byte

// touchLayoutYAML is Starburst's on-screen touch controls: floating twin sticks for movement and aim/fire, and a round Nova button above the aim stick.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// varsYAML holds Starburst's editable gameplay tuning values (ship HP, speed, fire rate, Nova blast, spawn and enemy scales).
//
//go:embed vars.yaml
var varsYAML []byte

type starburstConfig struct {
	project     *project.File
	viewport    screen.Viewport
	touchLayout input.TouchLayout
	varsDoc     *flow.VarsDoc

	playerMaxHP     int
	playerAccel     float32
	playerMaxSpeed  float32
	playerFireRate  float32
	novaCooldownSec float32
	novaBlastRadius float32
	orbMagnetRadius float32
	spawnRateScale  float32
	enemySpeedScale float32
}

var playgroundOverlay = assets.WebOverlay("starburst")

var activeConfig = mustLoadInitialConfig()

// gameProject is the parsed game.yaml (with any playground overlay applied).
var gameProject = activeConfig.project

// gameViewport maps the window onto the virtual resolution game.yaml sets.
var gameViewport = activeConfig.viewport

// VirtualWidth and VirtualHeight define Starburst's crisp 16:9 pixel-art canvas, as game.yaml sets it.
var (
	VirtualWidth  = gameViewport.Width
	VirtualHeight = gameViewport.Height
)

// touchLayout is the parsed controls.touch.yaml (with any playground overlay applied).
var touchLayout = activeConfig.touchLayout

// Gameplay tuning values loaded from vars.yaml (with any playground overlay applied).
var (
	playerMaxHP     = activeConfig.playerMaxHP
	playerAccel     = activeConfig.playerAccel
	playerMaxSpeed  = activeConfig.playerMaxSpeed
	playerFireRate  = activeConfig.playerFireRate
	novaCooldownSec = activeConfig.novaCooldownSec
	novaBlastRadius = activeConfig.novaBlastRadius
	orbMagnetRadius = activeConfig.orbMagnetRadius
	spawnRateScale  = activeConfig.spawnRateScale
	enemySpeedScale = activeConfig.enemySpeedScale
)

func mustLoadInitialConfig() starburstConfig {
	cfg, applied, err := loadStarburstConfig(playgroundOverlay)
	if err != nil && playgroundOverlay != nil {
		assets.ReportWebOverlay("starburst", nil, err)
		cfg, _, err = loadStarburstConfig(nil)
		if err != nil {
			panic(fmt.Sprintf("starburst: embedded config invalid: %v", err))
		}
		return cfg
	}
	if err != nil {
		panic(fmt.Sprintf("starburst: config invalid: %v", err))
	}
	assets.ReportWebOverlay("starburst", applied, nil)
	return cfg
}

func loadStarburstConfig(overlay fs.FS) (starburstConfig, []string, error) {
	var applied []string

	projBytes, ok := assets.ReadOverlayFile(overlay, project.FileName, gameYAML)
	if ok {
		applied = append(applied, project.FileName)
	}
	proj, err := project.Parse(projBytes)
	if err != nil {
		return starburstConfig{}, nil, loaderr.WithFile(err, project.FileName)
	}
	vp, _ := proj.Viewport()

	touchBytes, ok := assets.ReadOverlayFile(overlay, "controls.touch.yaml", touchLayoutYAML)
	if ok {
		applied = append(applied, "controls.touch.yaml")
	}
	layout, err := input.ParseTouchLayout(touchBytes)
	if err != nil {
		return starburstConfig{}, nil, loaderr.WithFile(err, "controls.touch.yaml")
	}

	varsBytes, ok := assets.ReadOverlayFile(overlay, flow.VarsFileName, varsYAML)
	if ok {
		applied = append(applied, flow.VarsFileName)
	}
	varsDoc, err := flow.ParseVars(varsBytes)
	if err != nil {
		return starburstConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}
	varsStore, err := flow.NewVars(varsDoc)
	if err != nil {
		return starburstConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}

	cfg := starburstConfig{
		project:         proj,
		viewport:        vp,
		touchLayout:     layout,
		varsDoc:         varsDoc,
		playerMaxHP:     varIntRange(varsStore, "player_max_hp", 5, 1, 100),
		playerAccel:     varFloat32Range(varsStore, "player_accel", 840, 50, 5000),
		playerMaxSpeed:  varFloat32Range(varsStore, "player_max_speed", 168, 20, 1000),
		playerFireRate:  varFloat32Range(varsStore, "player_fire_rate", 0.11, 0.02, 5),
		novaCooldownSec: varFloat32Range(varsStore, "nova_cooldown_sec", 3.5, 0.1, 60),
		novaBlastRadius: varFloat32Range(varsStore, "nova_blast_radius", 92, 10, 600),
		orbMagnetRadius: varFloat32Range(varsStore, "orb_magnet_radius", 68, 1, 600),
		spawnRateScale:  varFloat32Range(varsStore, "spawn_rate_scale", 1, 0.05, 10),
		enemySpeedScale: varFloat32Range(varsStore, "enemy_speed_scale", 1, 0.05, 10),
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

func varFloat32Range(v *flow.Vars, name string, fallback, minVal, maxVal float32) float32 {
	if v == nil {
		return fallback
	}
	f, err := v.Float(name)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return fallback
	}
	f32 := float32(f)
	if math.IsNaN(float64(f32)) || math.IsInf(float64(f32), 0) {
		return fallback
	}
	return max(minVal, min(maxVal, f32))
}
