package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

// dataFS holds the game's data files, each YAML that a designer edits without touching Go: the stage balance (stage.yaml), the bullet patterns (patterns.yaml) and the explosion particles (explosion.yaml).
//
//go:embed data/*.yaml
var dataFS embed.FS

// sceneFS holds the stage scenes, by their paths from the project root as game.yaml writes them.
//
//go:embed scenes
var sceneFS embed.FS

// gameData is everything the game loads once at startup to start a run.
type gameData struct {
	stage     *stageFile
	patterns  *bullets.File
	explosion particles.Config
	atlas     *sprite.Atlas
}

// stageScenePath returns the path of the main scene game.yaml autoloads.
func stageScenePath() (string, error) {
	if a := Project.Autoload; a != nil {
		for _, s := range a.Scenes {
			if s.Name == a.MainScene {
				return s.Path, nil
			}
		}
	}
	return "", errors.New("game.yaml: autoload names no main scene")
}

// loadData reads and checks the stage scene and data files and paints the atlas.
func loadData() (*gameData, error) {
	stageYAML, err := dataFS.ReadFile("data/stage.yaml")
	if err != nil {
		return nil, err
	}
	stage, err := parseStage(stageYAML)
	if err != nil {
		return nil, fmt.Errorf("data/stage.yaml: %w", err)
	}
	scenePath, err := stageScenePath()
	if err != nil {
		return nil, err
	}
	sceneSrc, err := fs.ReadFile(sceneFS, scenePath)
	if err != nil {
		return nil, err
	}
	sceneDoc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: scenePath})
	if err != nil {
		return nil, err
	}
	if err := applyStageScene(stage, sceneDoc); err != nil {
		return nil, fmt.Errorf("%s: %w", scenePath, err)
	}
	patternsYAML, err := dataFS.ReadFile("data/patterns.yaml")
	if err != nil {
		return nil, err
	}
	patterns, err := bullets.Parse(patternsYAML)
	if err != nil {
		return nil, fmt.Errorf("data/patterns.yaml: %w", err)
	}
	explosion, err := particles.LoadConfigFS(dataFS, "data/explosion.yaml")
	if err != nil {
		return nil, fmt.Errorf("data/explosion.yaml: %w", err)
	}
	return &gameData{stage: stage, patterns: patterns, explosion: explosion, atlas: makeAtlas()}, nil
}

// newRun starts a run of the stage on a playfield of width by height points.
func (d *gameData) newRun(width, height float32) (*world, error) {
	return newWorld(d.stage, d.patterns, d.atlas, d.explosion, width, height)
}
