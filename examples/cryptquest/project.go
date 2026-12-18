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

// gameYAML is CryptQuest's project file, which holds its settings: window, virtual resolution, input map and export presets.
//
//go:embed game.yaml
var gameYAML []byte

// touchLayoutYAML is CryptQuest's on-screen touch controls: a floating stick on the left and Attack and Use buttons at the bottom right.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// varsYAML holds CryptQuest's editable gameplay tuning values (hero HP, movement/enemy speeds, detection ranges, dialogue speed).
//
//go:embed vars.yaml
var varsYAML []byte

type cryptQuestConfig struct {
	project     *project.File
	viewport    screen.Viewport
	touchLayout input.TouchLayout
	varsDoc     *flow.VarsDoc

	playerMaxHP           int
	playerSpeed           float32
	enemyPatrolSpeed      float32
	enemyChaseSpeed       float32
	senseRadius           float32
	sightRadius           float32
	loseAggroRadius       float32
	typewriterCharsPerSec float64
}

var playgroundOverlay = assets.WebOverlay("cryptquest")

var activeConfig = mustLoadInitialConfig()

// gameProject is the parsed game.yaml (with any playground overlay applied).
var gameProject = activeConfig.project

// gameViewport maps the window onto the virtual resolution game.yaml sets.
var gameViewport = activeConfig.viewport

// VirtualWidth and VirtualHeight are the virtual canvas size in game points.
var (
	VirtualWidth  = gameViewport.Width
	VirtualHeight = gameViewport.Height
)

// touchLayout is the parsed controls.touch.yaml (with any playground overlay applied).
var touchLayout = activeConfig.touchLayout

// Gameplay tuning values loaded from vars.yaml (with any playground overlay applied).
var (
	playerDefaultMaxHP    = activeConfig.playerMaxHP
	playerSpeed           = activeConfig.playerSpeed
	enemyPatrolSpeed      = activeConfig.enemyPatrolSpeed
	enemyChaseSpeed       = activeConfig.enemyChaseSpeed
	senseRadius           = activeConfig.senseRadius
	sightRadius           = activeConfig.sightRadius
	loseAggroRadius       = activeConfig.loseAggroRadius
	typewriterCharsPerSec = activeConfig.typewriterCharsPerSec
)

func mustLoadInitialConfig() cryptQuestConfig {
	cfg, applied, err := loadCryptQuestConfig(playgroundOverlay)
	if err != nil && playgroundOverlay != nil {
		assets.ReportWebOverlay("cryptquest", nil, err)
		cfg, _, err = loadCryptQuestConfig(nil)
		if err != nil {
			panic(fmt.Sprintf("cryptquest: embedded config invalid: %v", err))
		}
		return cfg
	}
	if err != nil {
		panic(fmt.Sprintf("cryptquest: config invalid: %v", err))
	}
	assets.ReportWebOverlay("cryptquest", applied, nil)
	return cfg
}

func loadCryptQuestConfig(overlay fs.FS) (cryptQuestConfig, []string, error) {
	var applied []string

	projBytes, ok := assets.ReadOverlayFile(overlay, project.FileName, gameYAML)
	if ok {
		applied = append(applied, project.FileName)
	}
	proj, err := project.Parse(projBytes)
	if err != nil {
		return cryptQuestConfig{}, nil, loaderr.WithFile(err, project.FileName)
	}
	vp, _ := proj.Viewport()

	touchBytes, ok := assets.ReadOverlayFile(overlay, "controls.touch.yaml", touchLayoutYAML)
	if ok {
		applied = append(applied, "controls.touch.yaml")
	}
	layout, err := input.ParseTouchLayout(touchBytes)
	if err != nil {
		return cryptQuestConfig{}, nil, loaderr.WithFile(err, "controls.touch.yaml")
	}

	varsBytes, ok := assets.ReadOverlayFile(overlay, flow.VarsFileName, varsYAML)
	if ok {
		applied = append(applied, flow.VarsFileName)
	}
	varsDoc, err := flow.ParseVars(varsBytes)
	if err != nil {
		return cryptQuestConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}
	varsStore, err := flow.NewVars(varsDoc)
	if err != nil {
		return cryptQuestConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}

	cfg := cryptQuestConfig{
		project:               proj,
		viewport:              vp,
		touchLayout:           layout,
		varsDoc:               varsDoc,
		playerMaxHP:           varIntRange(varsStore, "player_max_hp", 5, 1, 100),
		playerSpeed:           varFloat32Range(varsStore, "player_speed", 68, 5, 600),
		enemyPatrolSpeed:      varFloat32Range(varsStore, "enemy_patrol_speed", 34, 1, 600),
		enemyChaseSpeed:       varFloat32Range(varsStore, "enemy_chase_speed", 48, 1, 600),
		senseRadius:           varFloat32Range(varsStore, "sense_radius_tiles", 5.0, 0.5, 64) * TileSize,
		sightRadius:           varFloat32Range(varsStore, "sight_radius_tiles", 8.0, 0.5, 64) * TileSize,
		loseAggroRadius:       varFloat32Range(varsStore, "lose_aggro_radius_tiles", 10.5, 0.5, 64) * TileSize,
		typewriterCharsPerSec: varFloat64Range(varsStore, "typewriter_chars_per_sec", 48.0, 1.0, 1000.0),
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
	f := varFloat64Range(v, name, float64(fallback), float64(minVal), float64(maxVal))
	f32 := float32(f)
	if math.IsNaN(float64(f32)) || math.IsInf(float64(f32), 0) {
		return fallback
	}
	return max(minVal, min(maxVal, f32))
}

func varFloat64Range(v *flow.Vars, name string, fallback, minVal, maxVal float64) float64 {
	if v == nil {
		return fallback
	}
	f, err := v.Float(name)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return fallback
	}
	return max(minVal, min(maxVal, f))
}
