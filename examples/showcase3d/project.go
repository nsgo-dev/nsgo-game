package main

import (
	"embed"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// gameYAML is Showcase 3D's project file, holding its window size, appearance and export presets.
//
//go:embed game.yaml
var gameYAML []byte

// gameProject is the parsed game.yaml.
var gameProject = project.MustParse(gameYAML)

// touchLayoutYAML is the on-screen touch layout: a floating move stick on the left half and a floating camera stick on the right.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// touchLayout is the parsed controls.touch.yaml.
var touchLayout = mustParseTouchLayout(touchLayoutYAML)

func mustParseTouchLayout(data []byte) input.TouchLayout {
	l, err := input.ParseTouchLayout(data)
	if err != nil {
		panic(fmt.Sprintf("showcase3d: controls.touch.yaml: %v", err))
	}
	return l
}

// levelScenePath is the scene file the town square is built from, by its path from the project root.
const levelScenePath = "assets/square.scene.yaml"

// The particle definitions the renderer simulates on the GPU, by their paths from the project root.
const (
	firefliesPath = "assets/fx/fireflies.particles3d.yaml"
	embersPath    = "assets/fx/embers.particles3d.yaml"
)

// projectFiles holds the level's scene file, the material and particle files, and the Kenney glTF models and color maps the scene names (CC0-1.0, see CREDITS.md), at their paths from the project root, as scenemodel.Assets reads them.
//
//go:embed assets
var projectFiles embed.FS

// The environment variables that set the game up for recording a video.
const (
	// attractEnv starts the game in attract mode with the HUD hidden, when set to anything but "" or "0".
	attractEnv = "SHOWCASE3D_ATTRACT"
	// attractAtEnv starts the attract mode's take that many seconds in, such as "40" for the lanterns at dusk, for a screenshot of one moment.
	attractAtEnv = "SHOWCASE3D_ATTRACT_AT"
	// windowEnv sizes the window in points, such as "1920x1080", overriding game.yaml's window size.
	windowEnv = "SHOWCASE3D_WINDOW"
)

// startInAttract reports whether attractEnv asks the game to start in attract mode.
func startInAttract() bool {
	v := os.Getenv(attractEnv)
	return v != "" && v != "0"
}

// attractStartStep is the step of the take attractAtEnv asks to start at, 0 when it is unset or not a number of seconds within a take.
func attractStartStep() int {
	s, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(attractAtEnv)), 64)
	if err != nil || s <= 0 || s >= attractLength.Seconds() {
		return 0
	}
	return int(s * stepRate)
}

// recordWindowSize parses windowEnv, reporting false when it is unset or not WIDTHxHEIGHT with both at least 320.
func recordWindowSize() (width, height int, ok bool) {
	return parseWindowSize(os.Getenv(windowEnv))
}

func parseWindowSize(v string) (width, height int, ok bool) {
	ws, hs, found := strings.Cut(strings.ToLower(strings.TrimSpace(v)), "x")
	if !found {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(ws)
	h, err2 := strconv.Atoi(hs)
	if err1 != nil || err2 != nil || w < 320 || h < 320 {
		return 0, 0, false
	}
	return w, h, true
}
