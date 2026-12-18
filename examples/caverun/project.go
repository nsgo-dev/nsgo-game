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

// gameYAML is Cave Run's project file, which holds its settings: window, virtual resolution, input map, audio buses, autoloaded level and export presets.
//
//go:embed game.yaml
var gameYAML []byte

// touchLayoutYAML is Cave Run's on-screen touch controls: a d-pad at the bottom left and a large jump button at the bottom right.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// varsYAML holds Cave Run's editable gameplay tuning values (hearts, movement physics, slime speed scale, clear bonus).
//
//go:embed vars.yaml
var varsYAML []byte

type caveRunConfig struct {
	project     *project.File
	viewport    screen.Viewport
	touchLayout input.TouchLayout
	varsDoc     *flow.VarsDoc
	vars        *flow.Vars

	maxHearts       int
	playerMoveSpeed float32
	playerGroundAcc float32
	playerAirAcc    float32
	playerFriction  float32
	playerGravity   float32
	playerMaxFall   float32
	playerJumpVel   float32
	slimeSpeedScale float32
	heartClearBonus int
}

// playgroundOverlay holds any edited files injected by the website playground before startup.
var playgroundOverlay = assets.WebOverlay("caverun")

var activeConfig = mustLoadInitialConfig()

// gameProject is the parsed game.yaml (with any playground overlay applied).
var gameProject = activeConfig.project

// gameViewport maps the window onto the virtual resolution game.yaml sets.
var gameViewport = activeConfig.viewport

// virtualWidth and virtualHeight are the virtual canvas size in game points.
var (
	virtualWidth  = gameViewport.Width
	virtualHeight = gameViewport.Height
)

// touchLayout is the parsed controls.touch.yaml (with any playground overlay applied).
var touchLayout = activeConfig.touchLayout

// Gameplay tuning values loaded from vars.yaml (with any playground overlay applied).
var (
	maxHearts       = activeConfig.maxHearts
	playerMoveSpeed = activeConfig.playerMoveSpeed
	playerGroundAcc = activeConfig.playerGroundAcc
	playerAirAcc    = activeConfig.playerAirAcc
	playerFriction  = activeConfig.playerFriction
	playerGravity   = activeConfig.playerGravity
	playerMaxFall   = activeConfig.playerMaxFall
	playerJumpVel   = activeConfig.playerJumpVel
	slimeSpeedScale = activeConfig.slimeSpeedScale
	heartClearBonus = activeConfig.heartClearBonus
)

func mustLoadInitialConfig() caveRunConfig {
	cfg, applied, err := loadCaveRunConfig(playgroundOverlay)
	if err != nil && playgroundOverlay != nil {
		// Report the overlay load error to the host page and fall back to embedded defaults so the build never panics.
		assets.ReportWebOverlay("caverun", nil, err)
		cfg, _, err = loadCaveRunConfig(nil)
		if err != nil {
			panic(fmt.Sprintf("caverun: embedded config invalid: %v", err))
		}
		return cfg
	}
	if err != nil {
		panic(fmt.Sprintf("caverun: config invalid: %v", err))
	}
	assets.ReportWebOverlay("caverun", applied, nil)
	return cfg
}

func loadCaveRunConfig(overlay fs.FS) (caveRunConfig, []string, error) {
	var applied []string

	projBytes, ok := assets.ReadOverlayFile(overlay, project.FileName, gameYAML)
	if ok {
		applied = append(applied, project.FileName)
	}
	proj, err := project.Parse(projBytes)
	if err != nil {
		return caveRunConfig{}, nil, loaderr.WithFile(err, project.FileName)
	}
	vp, _ := proj.Viewport()

	touchBytes, ok := assets.ReadOverlayFile(overlay, "controls.touch.yaml", touchLayoutYAML)
	if ok {
		applied = append(applied, "controls.touch.yaml")
	}
	layout, err := input.ParseTouchLayout(touchBytes)
	if err != nil {
		return caveRunConfig{}, nil, loaderr.WithFile(err, "controls.touch.yaml")
	}

	varsBytes, ok := assets.ReadOverlayFile(overlay, flow.VarsFileName, varsYAML)
	if ok {
		applied = append(applied, flow.VarsFileName)
	}
	varsDoc, err := flow.ParseVars(varsBytes)
	if err != nil {
		return caveRunConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}
	varsStore, err := flow.NewVars(varsDoc)
	if err != nil {
		return caveRunConfig{}, nil, loaderr.WithFile(err, flow.VarsFileName)
	}

	cfg := caveRunConfig{
		project:         proj,
		viewport:        vp,
		touchLayout:     layout,
		varsDoc:         varsDoc,
		vars:            varsStore,
		maxHearts:       varIntRange(varsStore, "max_hearts", 3, 1, 20),
		playerMoveSpeed: varFloat32Range(varsStore, "player_move_speed", 98, 10, 600),
		playerGroundAcc: varFloat32Range(varsStore, "player_ground_acc", 960, 50, 5000),
		playerAirAcc:    varFloat32Range(varsStore, "player_air_acc", 680, 50, 5000),
		playerFriction:  varFloat32Range(varsStore, "player_friction", 1150, 50, 5000),
		playerGravity:   varFloat32Range(varsStore, "player_gravity", 720, 50, 4000),
		playerMaxFall:   varFloat32Range(varsStore, "player_max_fall", 320, 50, 2000),
		playerJumpVel:   varFloat32Range(varsStore, "player_jump_vel", -284, -1000, -40),
		slimeSpeedScale: varFloat32Range(varsStore, "slime_speed_scale", 1, 0.05, 10),
		heartClearBonus: varIntRange(varsStore, "heart_clear_bonus", 50, 0, 10000),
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
