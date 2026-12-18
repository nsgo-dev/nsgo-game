package main

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/quest"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/vn"
)

// TestContentLoads checks that every data file loads and that the files agree with each other and with the art.
func TestContentLoads(t *testing.T) {
	if _, err := loadContent(); err != nil {
		t.Fatal(err)
	}
}

// TestDataFilesAreCanonical checks that each YAML data file is in the form its package writes, so that loading and saving one, as the editor and tools do, changes nothing.
func TestDataFilesAreCanonical(t *testing.T) {
	for name, encode := range map[string]func([]byte) ([]byte, error){
		worldFile: func(b []byte) ([]byte, error) {
			w, err := ParseWorld(b)
			if err != nil {
				return nil, err
			}
			return EncodeWorld(w)
		},
		rpgFile: func(b []byte) ([]byte, error) {
			db, err := rpgdata.Parse(b)
			if err != nil {
				return nil, err
			}
			return rpgdata.Encode(db)
		},
		itemsFile: func(b []byte) ([]byte, error) {
			c, err := inventory.Parse(b)
			if err != nil {
				return nil, err
			}
			return c.Encode()
		},
		statsFile: func(b []byte) ([]byte, error) {
			f, err := stats.Parse(b)
			if err != nil {
				return nil, err
			}
			return stats.Encode(f)
		},
		questsFile: func(b []byte) ([]byte, error) {
			q, err := quest.Parse(b)
			if err != nil {
				return nil, err
			}
			return quest.Encode(q)
		},
		castFile: func(b []byte) ([]byte, error) {
			c, err := vn.ParseCast(b)
			if err != nil {
				return nil, err
			}
			return vn.EncodeCast(c)
		},
	} {
		src, err := dataFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := encode(src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(got, src) {
			t.Errorf("%s is not in canonical form; it should read:\n%s", name, got)
		}
	}
}

// validWorld returns a small world file that parses, with one map, for tests to break one field of.
func validWorld() string {
	return `version: 2
foes:
  - id: slime
    art: slime
maps:
  - id: a
    scene: scenes/a.scene.yaml
`
}

func TestParseWorldRoundTrips(t *testing.T) {
	w, err := ParseWorld([]byte(validWorld()))
	if err != nil {
		t.Fatal(err)
	}
	out, err := EncodeWorld(w)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != validWorld() {
		t.Fatalf("EncodeWorld wrote\n%s\nwant\n%s", out, validWorld())
	}
}

func TestParseWorldRefusesBrokenWorlds(t *testing.T) {
	for _, tc := range []struct {
		name, old, new, want string
	}{
		{"version", "version: 2", "version: 1", "version 1"},
		{"unknown field", "version: 2", "version: 2\ntileSize: 16", "field tileSize not found"},
		{"foe without art", "art: slime", "art: \"\"", "needs an id and art"},
		{"foe kind twice", "art: slime\n", "art: slime\n  - id: slime\n    art: boar\n", `foe kind "slime" is defined twice`},
		{"no maps", "maps:\n  - id: a\n    scene: scenes/a.scene.yaml\n", "maps: []\n", "no maps"},
		{"map without id", "id: a", "id: \"\"", "map 0 has no id"},
		{"map twice", "scene: scenes/a.scene.yaml\n", "scene: scenes/a.scene.yaml\n  - id: a\n    scene: scenes/b.scene.yaml\n", `map "a" is defined twice`},
		{"scene twice", "scene: scenes/a.scene.yaml\n", "scene: scenes/a.scene.yaml\n  - id: b\n    scene: scenes/a.scene.yaml\n", `maps "a" and "b" both use scenes/a.scene.yaml`},
		{"not a scene", "scenes/a.scene.yaml", "data/a.yaml", "must be a .scene.yaml file"},
		{"scene above the project", "scenes/a.scene.yaml", "../a.scene.yaml", "must be a .scene.yaml file"},
		{"second document", "scene: scenes/a.scene.yaml\n", "scene: scenes/a.scene.yaml\n---\nversion: 2\n", "second"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(validWorld(), tc.old, tc.new, 1)
			if src == validWorld() {
				t.Fatalf("%q is not in the world", tc.old)
			}
			_, err := ParseWorld([]byte(src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWorld = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// validMapScene is the scene of validWorld's map over the template's tileset: a 4 by 4 grass field walled by trees with an opening on the right, a start, an entry, an exit back to the entry, and a slime patrolling down one tile.
const validMapScene = `version: 2
name: A
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 4
      height: 4
      tilesetFile: tilesets/overworld.tileset.yaml
      tileLayers:
        - name: ground
          rows:
            - 4 4 4 4
            - 4 0 0 4
            - 4 0 0 0
            - 4 4 4 4
  - name: actors
    objects:
      - id: start
        x: 16
        "y": 16
        properties: {kind: start}
      - id: back
        x: 16
        "y": 16
        properties: {kind: entry}
      - id: out
        x: 48
        "y": 32
        properties: {kind: exit, map: a, entry: back}
      - id: s
        x: 32
        "y": 16
        properties: {kind: foe, foe: slime}
      - id: s-turn
        x: 32
        "y": 32
        properties: {kind: waypoint, patrol: s}
`

// worldFromScene reads validWorld with scene as its map's scene, over the template's tileset.
func worldFromScene(t *testing.T, scene string) (*World, error) {
	t.Helper()
	file, err := ParseWorld([]byte(validWorld()))
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"scenes/a.scene.yaml": {Data: []byte(scene)}}
	for _, p := range []string{"tilesets/overworld.tileset.yaml", "tilesets/overworld.png"} {
		data, err := sceneFS.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[p] = &fstest.MapFile{Data: data}
	}
	return loadWorld(file, files)
}

func TestLoadWorldReadsTilesAndObjects(t *testing.T) {
	w, err := worldFromScene(t, validMapScene)
	if err != nil {
		t.Fatal(err)
	}
	m := w.Map("a")
	if w.TileSize != 16 || w.Start != (Place{Map: "a", At: Cell{1, 1}}) || m == nil || m.Name != "A" || m.Scene != "scenes/a.scene.yaml" {
		t.Fatalf("world = tile size %d, start %v, map %+v", w.TileSize, w.Start, m)
	}
	if width, height := m.Size(); width != 4 || height != 4 {
		t.Fatalf("map size = %d by %d, want 4 by 4", width, height)
	}
	for c, solid := range map[Cell]bool{{0, 0}: true, {1, 1}: false, {3, 1}: true, {3, 2}: false} {
		if w.solidAt(m, c) != solid {
			t.Errorf("solidAt(%v) = %v, want %v", c, !solid, solid)
		}
	}
	if want := []Exit{{ID: "out", At: Cell{3, 2}, To: Place{Map: "a", At: Cell{1, 1}}}}; !reflect.DeepEqual(m.Exits, want) {
		t.Errorf("exits = %+v, want %+v", m.Exits, want)
	}
	if want := []Foe{{ID: "s", Kind: "slime", At: Cell{2, 1}, Patrol: []Cell{{2, 2}}}}; !reflect.DeepEqual(m.Foes, want) {
		t.Errorf("foes = %+v, want %+v", m.Foes, want)
	}
}

func TestLoadWorldRefusesBrokenMaps(t *testing.T) {
	const actors = "  - name: actors\n    objects:\n"
	person := func(id string, x, y int) string {
		return fmt.Sprintf("      - id: %s\n        x: %d\n        \"y\": %d\n        properties: {kind: person, art: %s, node: N}\n", id, x, y, id)
	}
	for _, tc := range []struct {
		name, old, new, want string
	}{
		{"tile the tileset lacks", "- 4 0 0 0", "- 4 0 0 10", "places tile 10 in column 3, row 2"},
		{"unknown kind", "{kind: foe, foe: slime}", "{kind: ghost, foe: slime}", `kind "ghost" is not start`},
		{"no kind", "{kind: foe, foe: slime}", "{foe: slime}", `object "s": kind "" is not start`},
		{"missing property", "{kind: foe, foe: slime}", "{kind: foe}", `foe "s" needs a foe property`},
		{"exit to an unknown map", "map: a,", "map: b,", `exit "out" leads to map "b"`},
		{"exit to an unknown entry", "entry: back}", "entry: front}", `exit "out" leads to entry "front"`},
		{"no start", "{kind: start}", "{kind: entry}", "0 start objects, want 1"},
		{"two starts", actors, actors + "      - id: start-2\n        x: 32\n        \"y\": 32\n        properties: {kind: start}\n", "2 start objects, want 1"},
		{"start on a tree", "      - id: start\n        x: 16", "      - id: start\n        x: 0", "the start at [0 1] is on a solid tile"},
		{"foe outside", "x: 32\n        \"y\": 16", "x: 144\n        \"y\": 16", "foe s at [9 1] is outside the map"},
		{"unknown foe kind", "foe: slime}", "foe: ghost}", `kind "ghost", which is not in data/world.yaml's foes`},
		{"waypoint of no foe", "patrol: s}", "patrol: t}", `waypoint "s-turn" is on the patrol of "t"`},
		{"waypoint on a tree", "x: 32\n        \"y\": 32", "x: 0\n        \"y\": 32", "a waypoint of foe s at [0 2] is on a solid tile"},
		{"patrol through a tree", "x: 32\n        \"y\": 32", "x: 48\n        \"y\": 32", "the patrol of foe s at [3 1] is on a solid tile"},
		{"patrol through a still foe", actors, actors + "      - id: t\n        x: 32\n        \"y\": 32\n        properties: {kind: foe, foe: slime}\n", `foe "t" stands still`},
		{"two foes on a tile", actors, actors + "      - id: t\n        x: 32\n        \"y\": 16\n        properties: {kind: foe, foe: slime}\n", `foe "s" starts on [2 1] with foe "t"`},
		{"two people on a tile", actors, actors + person("p", 16, 32) + person("q", 16, 32), `with "p"`},
		{"foe on a person", actors, actors + person("p", 32, 16), `foe s at [2 1] is where person "p" stands`},
		{"exit into a person", actors, actors + person("p", 48, 32), `exit out at [3 2] is where person "p" stands`},
		{"start on a person", actors, actors + person("p", 16, 16), `the start at [1 1] is where person "p" stands`},
		{"patrol through a person", actors, actors + person("p", 32, 32), `the patrol of foe s at [2 2] is where person "p" stands`},
		{"item under a person", actors, actors + person("p", 16, 32) + "      - id: i\n        x: 16\n        \"y\": 32\n        properties: {kind: item, item: potion}\n", `item i at [1 2] is where person "p" stands`},
		{"item count", actors, actors + "      - id: i\n        x: 16\n        \"y\": 32\n        properties: {kind: item, item: potion, count: 0}\n", `item "i": count 0 is not a whole number of at least 1`},
		{"bench on a tree", actors, actors + "      - id: b\n        x: 50\n        \"y\": 2\n        properties: {kind: bench}\n", "bench b at [3 0] is on a solid tile"},
		{"object with children", actors, actors + "      - id: b\n        properties: {kind: bench}\n        children:\n          - id: p\n            properties: {kind: person, art: p, node: N}\n", `object "b" instances a scene or has children`},
		{"instanced object", actors, actors + "      - id: b\n        scene: scenes/bench.scene.yaml\n        properties: {kind: bench}\n", `object "b" instances a scene or has children`},
		{"inherited scene", "name: A\n", "name: A\ninherits: scenes/base.scene.yaml\n", "the scene inherits scenes/base.scene.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(validMapScene, tc.old, tc.new, 1)
			if src == validMapScene {
				t.Fatalf("%q is not in the scene", tc.old)
			}
			_, err := worldFromScene(t, src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("loadWorld = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// TestLoadWorldRefusesAnOffsetTilemap checks that a map's tilemap sits at the scene's origin, where the objects' positions count from; an offset needs scene format version 3.
func TestLoadWorldRefusesAnOffsetTilemap(t *testing.T) {
	src := strings.NewReplacer("version: 2", "version: 3", "tileHeight: 16\n", "tileHeight: 16\n      offsetX: 8\n").Replace(validMapScene)
	_, err := worldFromScene(t, src)
	if err == nil || !strings.Contains(err.Error(), "offset by (8, 0)") {
		t.Fatalf("loadWorld = %v, want an error about the offset", err)
	}
}

// emptyListWorlds returns worlds that write an explicit empty list of foe kinds, or leave it out, which EncodeWorld writes differently, so the round trip has to load both forms as the same WorldFile.
func emptyListWorlds() []string {
	kinds := "foes:\n  - id: slime\n    art: slime\n"
	return []string{
		strings.Replace(validWorld(), kinds, "foes: []\n", 1),
		strings.Replace(validWorld(), kinds, "", 1),
	}
}

func TestParseWorldLoadsEmptyListsAsNone(t *testing.T) {
	for i, src := range emptyListWorlds() {
		if src == validWorld() {
			t.Fatalf("world %d changes nothing", i)
		}
		w, err := ParseWorld([]byte(src))
		if err != nil {
			t.Fatalf("world %d: %v\n%s", i, err, src)
		}
		out, err := EncodeWorld(w)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParseWorld(out)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(again, w) {
			t.Fatalf("world %d: the round trip changed it:\n%s", i, out)
		}
		if strings.Contains(string(out), "[]") {
			t.Fatalf("world %d: EncodeWorld wrote an empty list:\n%s", i, out)
		}
	}
}

// FuzzParseWorld checks that ParseWorld never panics and that every world it accepts encodes to a form that parses back to the same world and encodes the same again.
func FuzzParseWorld(f *testing.F) {
	f.Add([]byte(validWorld()))
	for _, src := range emptyListWorlds() {
		f.Add([]byte(src))
	}
	if src, err := dataFS.ReadFile(worldFile); err == nil {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		w, err := ParseWorld(data)
		if err != nil {
			return
		}
		out, err := EncodeWorld(w)
		if err != nil {
			t.Fatalf("EncodeWorld of a parsed world: %v", err)
		}
		again, err := ParseWorld(out)
		if err != nil {
			t.Fatalf("ParseWorld of EncodeWorld's output: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(again, w) {
			t.Fatalf("the round trip changed the world:\n%s", out)
		}
		if out2, _ := EncodeWorld(again); !bytes.Equal(out, out2) {
			t.Fatalf("EncodeWorld is not stable:\n%s\n---\n%s", out, out2)
		}
	})
}
