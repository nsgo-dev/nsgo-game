package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/rooms"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// The game's data files, embedded so the game runs the same on every target without reading files at run time. Edit them and rebuild; the tests check that each one is valid and canonical.
var (
	// projectFiles holds the scenes and the tilesets they name, by their paths from the project root as the scenes write them. The level is the main scene game.yaml autoloads: its tiles, its tileset, the player start with the lives a run starts with, the sparks, the lamp and the beacon, in the format levelFromScene describes.
	//
	//go:embed scenes tilesets
	projectFiles embed.FS
	// roomsYAML splits the level into rooms, each with its own camera bounds and the transition the camera plays on entering it, in package rooms' format.
	//
	//go:embed data/rooms.yaml
	roomsYAML []byte
	// playerYAML tunes the player's controller: run speed, jump, gravity, coyote time and jump buffering, in package platformer's format.
	//
	//go:embed data/player.yaml
	playerYAML []byte
)

// gameData is the parsed contents of the data files.
type gameData struct {
	level  *Level
	rooms  *rooms.Map
	player platformer.Config
	// scene is the level scene the level was read from.
	scene *sceneformat.SceneDoc
}

// levelScenePath returns the path of the main scene game.yaml autoloads, the level.
func levelScenePath() (string, error) {
	if a := Project.Autoload; a != nil {
		for _, s := range a.Scenes {
			if s.Name == a.MainScene {
				return s.Path, nil
			}
		}
	}
	return "", errors.New("game.yaml: autoload names no main scene")
}

// loadData parses the embedded data files.
func loadData() (gameData, error) {
	path, err := levelScenePath()
	if err != nil {
		return gameData{}, err
	}
	src, err := fs.ReadFile(projectFiles, path)
	if err != nil {
		return gameData{}, err
	}
	scene, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: path})
	if err != nil {
		return gameData{}, err
	}
	lvl, err := levelFromScene(scene, projectFiles)
	if err != nil {
		return gameData{}, fmt.Errorf("%s: %w", path, err)
	}
	rm, err := rooms.Parse(roomsYAML)
	if err != nil {
		return gameData{}, fmt.Errorf("data/rooms.yaml: %w", err)
	}
	cfg, err := platformer.ParseConfig(playerYAML)
	if err != nil {
		return gameData{}, fmt.Errorf("data/player.yaml: %w", err)
	}
	return gameData{level: lvl, rooms: rm, player: cfg, scene: scene}, nil
}

// mustLoadData is loadData for data embedded in the binary, which the tests keep valid.
func mustLoadData() gameData {
	d, err := loadData()
	if err != nil {
		panic(err)
	}
	return d
}
