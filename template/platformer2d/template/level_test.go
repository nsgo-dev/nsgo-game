package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/rooms"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// TestDataFilesAreCanonical checks that each data file and the tileset parse and are in the form their encoders write, so a load and save changes nothing and a review shows only real edits. TestLevelSceneIsCanonical checks the level scene.
func TestDataFilesAreCanonical(t *testing.T) {
	d, err := loadData()
	if err != nil {
		t.Fatal(err)
	}
	roomMap, err := rooms.Encode(d.rooms)
	if err != nil {
		t.Fatal(err)
	}
	player, err := platformer.EncodeConfig(d.player)
	if err != nil {
		t.Fatal(err)
	}
	const tilesetPath = "tilesets/terrain.tileset.yaml"
	tilesetYAML, err := projectFiles.ReadFile(tilesetPath)
	if err != nil {
		t.Fatal(err)
	}
	set, err := tilemap.ParseTileset(tilesetYAML)
	if err != nil {
		t.Fatal(err)
	}
	tileset, err := tilemap.EncodeTileset(set)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		name      string
		got, want []byte
	}{
		{"data/rooms.yaml", roomMap, roomsYAML},
		{"data/player.yaml", player, playerYAML},
		{tilesetPath, tileset, tilesetYAML},
	} {
		if !bytes.Equal(f.got, f.want) {
			t.Errorf("%s is not canonical; its canonical form is:\n%s", f.name, f.got)
		}
	}
}

// TestRoomsCoverTheLevel checks that every column of the level is in exactly one room, so the camera always has bounds and never shows two rooms at once.
func TestRoomsCoverTheLevel(t *testing.T) {
	d := mustLoadData()
	width := len(d.level.rows()[0]) * d.level.TileSize
	height := float32(len(d.level.rows()) * d.level.TileSize)
	for x := d.level.TileSize / 2; x < width; x += d.level.TileSize {
		n := 0
		for _, r := range d.rooms.Rooms {
			if float32(x) >= r.X && float32(x) < r.X+r.Width {
				n++
			}
		}
		if n != 1 {
			t.Errorf("x %d is in %d rooms, want 1", x, n)
		}
	}
	for _, r := range d.rooms.Rooms {
		if r.Y != 0 || r.Height != height {
			t.Errorf("room %q spans y %v to %v, want the level's 0 to %v", r.ID, r.Y, r.Y+r.Height, height)
		}
	}
}

// validScene is a small level scene over the template's tileset: grass and dirt, spikes and a ledge, with the player, a spark, a lamp and the beacon above them.
const validScene = `version: 2
name: Test
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 7
      height: 2
      tilesetFile: tilesets/terrain.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - 0 . . . . . 0
            - 1 0 3 2 0 0 1
  - name: actors
    objects:
      - id: player_spawn
        x: 16
        properties: {kind: player, lives: 3}
      - id: spark_1
        x: 32
        properties: {kind: spark}
      - id: lamp
        x: 48
        properties: {kind: checkpoint}
      - id: beacon
        x: 80
        properties: {kind: goal}
`

// levelFromYAML parses src as a scene and reads the level from it over the template's files.
func levelFromYAML(src string) (*Level, error) {
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		return nil, err
	}
	return levelFromScene(doc, projectFiles)
}

func TestLevelFromSceneReadsTilesAndObjects(t *testing.T) {
	l, err := levelFromYAML(validScene)
	if err != nil {
		t.Fatal(err)
	}
	if want := "#PoC.G#\n##^=###\n"; l.Tiles != want {
		t.Errorf("tiles = %q, want %q", l.Tiles, want)
	}
	if l.Name != "Test" || l.TileSize != 16 || l.Lives != 3 {
		t.Errorf("name %q, tile size %d, lives %d, want Test, 16 and 3", l.Name, l.TileSize, l.Lives)
	}
	if l.startX == nil || *l.startX != 16 {
		t.Errorf("start x = %v, want the player object's 16", l.startX)
	}
	if l.terrain == nil || len(l.terrain.Layers) != 1 || l.terrain.Layers[0].Name != "ground" {
		t.Fatalf("terrain = %+v, want the scene's one tile layer", l.terrain)
	}
	if got := l.terrain.TileFlagsAt(3, 1); got != physics.TileOneWay {
		t.Errorf("the ledge's flags = %v, want one-way", got)
	}
	if _, err := levelFromYAML(strings.Replace(validScene, "1 0 3 2 0 0 1", "1 2 3 2 0 0 1", 1)); err != nil {
		t.Errorf("a level starting on a ledge: %v", err)
	}
}

func TestLevelFromSceneRefusesAnOffsetTilemap(t *testing.T) {
	src := strings.Replace(strings.Replace(validScene, "version: 2", "version: 3", 1), "      tileWidth: 16\n", "      offsetX: 8\n      tileWidth: 16\n", 1)
	if _, err := levelFromYAML(src); err == nil || !strings.Contains(err.Error(), "offset by (8, 0)") {
		t.Fatalf("error = %v, want one naming the offset", err)
	}
}

func TestLevelFromSceneRefusesInvalidLevels(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"no name", "name: Test", "name: ' '", "name is empty"},
		{"tile size", "tileWidth: 16\n      tileHeight: 16", "tileWidth: 2\n      tileHeight: 2", "2 points"},
		{"tall tiles", "tileHeight: 16", "tileHeight: 32", "want square tiles"},
		{"unknown tile", "1 0 3 2 0 0 1", "1 0 3 2 0 9 1", "places tile 9 in column 5, row 1"},
		{"missing tileset", "tilesets/terrain.tileset.yaml", "tilesets/rock.tileset.yaml", "rock.tileset.yaml"},
		{"unknown kind", "kind: spark", "kind: coin", `kind "coin" is not`},
		{"no kind", "{kind: spark}", "{color: red}", `kind "" is not`},
		{"outside", "x: 80", "x: 112", "outside the 7 by 2 tile level"},
		{"on a tile", "x: 80", "x: 96", "already holds a solid tile"},
		{"no lives", "{kind: player, lives: 3}", "{kind: player}", "lives <nil> is not a whole number"},
		{"lives", "lives: 3", "lives: 0", "lives 0"},
		{"no start", "{kind: player, lives: 3}", "{kind: spark}", "0 player objects"},
		{"two goals", "{kind: checkpoint}", "{kind: goal}", "2 goal objects"},
		{"start in the air", "1 0 3 2 0 0 1", "1 . 3 2 0 0 1", "the player in column 1, row 0 has no solid or one-way tile under it"},
		{"two objects in a tile", "x: 48", "x: 32\n        \"y\": 0", "already holds a spark"},
		{"lamp in the air", "1 0 3 2 0 0 1", "1 0 3 . 0 0 1", "a checkpoint in column 3, row 0 has no solid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(validScene, tc.from) {
				t.Fatalf("validScene has no %q", tc.from)
			}
			_, err := levelFromYAML(strings.Replace(validScene, tc.from, tc.to, 1))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
