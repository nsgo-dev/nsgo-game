package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/rooms"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
)

// The game's data files, embedded so the game runs the same on every target without reading files at run time. Edit them and rebuild; the tests check that each one is valid and canonical and that they agree with each other.
var (
	// projectFiles holds the scenes, one per area, and the tilesets they name, by their paths from the project root as the scenes write them. game.yaml autoloads every scene; levelFromScenes describes what they hold.
	//
	//go:embed scenes tilesets
	projectFiles embed.FS
	// roomsYAML splits the world into rooms, each with its own camera bounds and the transition the camera plays on entering it, in package rooms' format.
	//
	//go:embed data/rooms.yaml
	roomsYAML []byte
	// worldmapYAML describes the same rooms for the map: their areas, the links between them and the save point markers, in package worldmap's format.
	//
	//go:embed data/worldmap.yaml
	worldmapYAML []byte
	// abilitiesYAML lists the abilities, the pickups that grant them and the moves they enable.
	//
	//go:embed data/abilities.yaml
	abilitiesYAML []byte
	// playerYAML tunes the player's controller: run speed, jump, gravity, coyote time and jump buffering, in package platformer's format.
	//
	//go:embed data/player.yaml
	playerYAML []byte
)

// gameData is the parsed contents of the data files.
type gameData struct {
	level     *Level
	rooms     *rooms.Map
	worldmap  *worldmap.Doc
	abilities *abilitiesDoc
	player    platformer.Config
	// scenes are the area scenes the level was assembled from, in game.yaml's order.
	scenes []*sceneformat.SceneDoc
}

// scenePaths returns the paths of the scenes game.yaml autoloads, the main scene first.
func scenePaths() ([]string, error) {
	a := Project.Autoload
	if a == nil || len(a.Scenes) == 0 {
		return nil, errors.New("game.yaml: autoload names no scenes")
	}
	var paths []string
	for _, s := range a.Scenes {
		if s.Name == a.MainScene {
			paths = append([]string{s.Path}, paths...)
		} else {
			paths = append(paths, s.Path)
		}
	}
	return paths, nil
}

// loadData parses the embedded data files and checks that they agree.
func loadData() (gameData, error) {
	paths, err := scenePaths()
	if err != nil {
		return gameData{}, err
	}
	var d gameData
	for _, path := range paths {
		src, err := fs.ReadFile(projectFiles, path)
		if err != nil {
			return gameData{}, err
		}
		scene, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: path})
		if err != nil {
			return gameData{}, err
		}
		d.scenes = append(d.scenes, scene)
	}
	if d.level, err = levelFromScenes(d.scenes, projectFiles); err != nil {
		return gameData{}, err
	}
	if d.rooms, err = rooms.Parse(roomsYAML); err != nil {
		return gameData{}, fmt.Errorf("data/rooms.yaml: %w", err)
	}
	if d.worldmap, err = worldmap.Parse(worldmapYAML); err != nil {
		return gameData{}, fmt.Errorf("data/worldmap.yaml: %w", err)
	}
	if d.abilities, err = parseAbilities(abilitiesYAML); err != nil {
		return gameData{}, fmt.Errorf("data/abilities.yaml: %w", err)
	}
	if d.player, err = platformer.ParseConfig(playerYAML); err != nil {
		return gameData{}, fmt.Errorf("data/player.yaml: %w", err)
	}
	if err := d.check(); err != nil {
		return gameData{}, err
	}
	return d, nil
}

// check reports where the data files disagree: a camera room the map lacks or places elsewhere, an ability whose pickup is not an ability object, an ability object no ability names, a gate requiring an unknown ability, a map revealing an unknown area, or a save point without a save marker at its tile's center.
func (d gameData) check() error {
	wm, err := worldmap.New(d.worldmap)
	if err != nil {
		return fmt.Errorf("data/worldmap.yaml: %w", err)
	}
	for _, r := range d.rooms.Rooms {
		m, ok := wm.Room(r.ID)
		if !ok {
			return fmt.Errorf("data/worldmap.yaml: no room %q, which data/rooms.yaml has", r.ID)
		}
		if b := m.Bounds; b.X != r.X || b.Y != r.Y || b.W != r.Width || b.H != r.Height {
			return fmt.Errorf("data/worldmap.yaml: room %q is at (%g, %g) %gx%g, but data/rooms.yaml puts it at (%g, %g) %gx%g", r.ID, b.X, b.Y, b.W, b.H, r.X, r.Y, r.Width, r.Height)
		}
	}
	if len(wm.Rooms()) != len(d.rooms.Rooms) {
		return fmt.Errorf("data/worldmap.yaml has %d rooms and data/rooms.yaml %d, want the same rooms", len(wm.Rooms()), len(d.rooms.Rooms))
	}
	areas := map[string]bool{}
	for _, a := range wm.Areas() {
		areas[a] = true
	}
	objects := map[string]object{}
	for _, o := range d.level.Objects {
		objects[o.ID] = o
	}
	for _, a := range d.abilities.Abilities {
		if o, ok := objects[a.Pickup]; !ok || o.Kind != kindAbility {
			return fmt.Errorf("data/abilities.yaml: ability %s: pickup %q is not an object of kind ability in the scenes", a.ID, a.Pickup)
		}
	}
	markers := map[string]worldmap.Marker{}
	for _, m := range d.worldmap.Markers {
		markers[m.ID] = m
	}
	tile := float32(d.level.TileSize)
	for _, o := range d.level.Objects {
		switch o.Kind {
		case kindAbility:
			if d.abilities.byPickup(o.ID) == nil {
				return fmt.Errorf("data/abilities.yaml: no ability has object %q as its pickup", o.ID)
			}
		case kindGate:
			if d.abilities.ability(o.Requires) == nil {
				return fmt.Errorf("gate %q requires ability %q, which data/abilities.yaml does not have", o.ID, o.Requires)
			}
		case kindMap:
			if !areas[o.Area] {
				return fmt.Errorf("map %q reveals area %q, which data/worldmap.yaml does not have", o.ID, o.Area)
			}
		case kindSave:
			m, ok := markers[o.ID]
			x, y := (float32(o.Col)+0.5)*tile, (float32(o.Row)+0.5)*tile
			if !ok || m.Kind != kindSave || m.X != x || m.Y != y {
				return fmt.Errorf("data/worldmap.yaml: save point %q needs a marker of kind save with its id at (%g, %g), its tile's center", o.ID, x, y)
			}
		}
		if _, ok := wm.RoomAt(objectCenter(o, tile)); !ok {
			return fmt.Errorf("object %q is in no room of data/worldmap.yaml", o.ID)
		}
	}
	return nil
}

// mustLoadData is loadData for data embedded in the binary, which the tests keep valid.
func mustLoadData() gameData {
	d, err := loadData()
	if err != nil {
		panic(err)
	}
	return d
}
