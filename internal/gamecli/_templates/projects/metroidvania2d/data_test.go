package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo-game/pkg/rooms"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/worldmap"
)

// TestDataFilesAreCanonical checks that each data file is in the form its package's encoder writes, so a tool that loads and saves one changes nothing.
func TestDataFilesAreCanonical(t *testing.T) {
	d := mustLoadData()
	for _, c := range []struct {
		name   string
		src    []byte
		encode func() ([]byte, error)
	}{
		{"data/rooms.yaml", roomsYAML, func() ([]byte, error) { return rooms.Encode(d.rooms) }},
		{"data/worldmap.yaml", worldmapYAML, func() ([]byte, error) { return worldmap.Encode(d.worldmap) }},
		{"data/abilities.yaml", abilitiesYAML, func() ([]byte, error) { return encodeAbilities(d.abilities) }},
		{"data/player.yaml", playerYAML, func() ([]byte, error) { return platformer.EncodeConfig(d.player) }},
	} {
		out, err := c.encode()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !bytes.Equal(out, c.src) {
			t.Errorf("%s is not canonical; its encoder writes:\n%s", c.name, out)
		}
	}
}

// TestRoomsAndMapDescribeTheSameRooms checks that every camera room of data/rooms.yaml has a map room with the same id and bounds in data/worldmap.yaml and the other way round, since the two formats describe the same rooms, and that the rooms tile the whole world.
func TestRoomsAndMapDescribeTheSameRooms(t *testing.T) {
	d := mustLoadData()
	wm, err := worldmap.New(d.worldmap)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.rooms.Rooms) != len(wm.Rooms()) {
		t.Fatalf("data/rooms.yaml has %d rooms and data/worldmap.yaml %d", len(d.rooms.Rooms), len(wm.Rooms()))
	}
	for _, r := range d.rooms.Rooms {
		m, ok := wm.Room(r.ID)
		if !ok {
			t.Errorf("data/worldmap.yaml has no room %q", r.ID)
			continue
		}
		if b := m.Bounds; b.X != r.X || b.Y != r.Y || b.W != r.Width || b.H != r.Height {
			t.Errorf("room %q: map bounds %+v, camera bounds (%g, %g) %gx%g", r.ID, b, r.X, r.Y, r.Width, r.Height)
		}
	}
	tile := float32(d.level.TileSize)
	rows := d.level.rows()
	area := float32(0)
	for _, r := range d.rooms.Rooms {
		area += r.Width * r.Height
	}
	if want := float32(len(rows[0])) * float32(len(rows)) * tile * tile; area != want {
		t.Errorf("the rooms cover %g square points of the %g square point world", area, want)
	}
	if got := len(wm.Areas()); got != 2 {
		t.Errorf("the map has %d areas, want 2", got)
	}
}

// TestDataAgree checks what loadData's check does and that breaking each link between the files is reported.
func TestDataAgree(t *testing.T) {
	d := mustLoadData()
	if err := d.check(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		mutate func(d *gameData)
		want   string
	}{
		{"a gate requiring an unknown ability", func(d *gameData) { setObject(d, "shrine_gate", func(o *object) { o.Requires = "glide" }) }, "requires ability"},
		{"an ability object no ability names", func(d *gameData) { d.abilities.Abilities[0].Pickup = "spark_1" }, "pickup"},
		{"a map revealing an unknown area", func(d *gameData) { setObject(d, "hollow_map", func(o *object) { o.Area = "sky" }) }, "reveals area"},
		{"a save point without its marker", func(d *gameData) { setObject(d, "entry_save", func(o *object) { o.Col++ }) }, "save point"},
		{"a camera room the map places elsewhere", func(d *gameData) { d.rooms.Rooms[0].X += 16 }, "data/rooms.yaml puts it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := mustLoadData()
			c.mutate(&d)
			if err := d.check(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("check() = %v, want an error about %q", err, c.want)
			}
		})
	}
}

// setObject changes the object with id in d's level.
func setObject(d *gameData, id string, change func(*object)) {
	objs := append([]object(nil), d.level.Objects...)
	for i := range objs {
		if objs[i].ID == id {
			change(&objs[i])
		}
	}
	lvl := *d.level
	lvl.Objects = objs
	d.level = &lvl
}

// TestAbilitiesFormat checks that data/abilities.yaml refuses what it should.
func TestAbilitiesFormat(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"an unknown field", "version: 1\nabilities:\n  - id: dash\n    name: Dash\n    pickup: ember\n    colour: red\n    enables:\n      dash_speed: 300\n      dash_time: 100ms\n", "colour"},
		{"another version", "version: 2\nabilities:\n  - id: dash\n    name: Dash\n    pickup: ember\n    enables:\n      dash_speed: 300\n      dash_time: 100ms\n", "version"},
		{"a dash without a time", "version: 1\nabilities:\n  - id: dash\n    name: Dash\n    pickup: ember\n    enables:\n      dash_speed: 300\n", "dash_time"},
		{"an ability enabling nothing", "version: 1\nabilities:\n  - id: dash\n    name: Dash\n    pickup: ember\n    enables: {}\n", "no move"},
		{"two abilities from one pickup", "version: 1\nabilities:\n  - id: a\n    name: A\n    pickup: p\n    enables:\n      air_jumps: 1\n      air_jump_speed: 200\n  - id: b\n    name: B\n    pickup: p\n    enables:\n      air_jumps: 1\n      air_jump_speed: 200\n", "pickup"},
		{"a bad duration", "version: 1\nabilities:\n  - id: dash\n    name: Dash\n    pickup: ember\n    enables:\n      dash_speed: 300\n      dash_time: soon\n", "soon"},
	} {
		if _, err := parseAbilities([]byte(c.src)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: parseAbilities = %v, want an error mentioning %q", c.name, err, c.want)
		}
	}
}

// TestStringsCoverTheData checks that strings/ has every key the game shows in every language: each ability's name and notice and each area's name.
func TestStringsCoverTheData(t *testing.T) {
	d := mustLoadData()
	wm, err := worldmap.New(d.worldmap)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{"notice.saved", "notice.map", "notice.wall", "notice.saveFailed", "notice.loadFailed"}
	for _, a := range d.abilities.Abilities {
		keys = append(keys, "ability."+a.ID, "found."+a.ID)
	}
	for _, area := range wm.Areas() {
		keys = append(keys, "area."+area)
	}
	for _, locale := range locales {
		for _, key := range keys {
			if got := gameStrings.T(locale, key); got == "" || got == key {
				t.Errorf("strings/%s.yaml has no %s", locale, key)
			}
		}
	}
}

// TestLevelRefusesBrokenScenes checks the rules levelFromScenes keeps on the scenes a designer edits.
func TestLevelRefusesBrokenScenes(t *testing.T) {
	d := mustLoadData()
	for _, c := range []struct {
		name   string
		change func(docs []*sceneformat.SceneDoc)
		want   string
	}{
		{"overlapping areas", func(docs []*sceneformat.SceneDoc) { docs[1].Layers[0].Tilemap.OffsetX = 16 * 10 }, "overlap"},
		{"an offset between tiles", func(docs []*sceneformat.SceneDoc) { docs[1].Layers[0].Tilemap.OffsetX += 3 }, "whole number of tiles"},
		{"an unknown kind", func(docs []*sceneformat.SceneDoc) { docs[0].Layers[1].Objects[1].Properties["kind"] = "chest" }, "chest"},
		{"a gate without its ability", func(docs []*sceneformat.SceneDoc) {
			for i, o := range docs[0].Layers[1].Objects {
				if o.ID == "shrine_gate" {
					delete(docs[0].Layers[1].Objects[i].Properties, "requires")
				}
			}
		}, "requires"},
		{"a reused id", func(docs []*sceneformat.SceneDoc) { docs[1].Layers[1].Objects[0].ID = "entry_save" }, "used twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			docs := make([]*sceneformat.SceneDoc, len(d.scenes))
			for i, path := range mustScenePaths(t) {
				src, err := projectFiles.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if docs[i], err = sceneformat.ParseWith(src, sceneformat.ParseOptions{File: path}); err != nil {
					t.Fatal(err)
				}
			}
			c.change(docs)
			if _, err := levelFromScenes(docs, projectFiles); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("levelFromScenes = %v, want an error mentioning %q", err, c.want)
			}
		})
	}
}

func mustScenePaths(t *testing.T) []string {
	t.Helper()
	paths, err := scenePaths()
	if err != nil {
		t.Fatal(err)
	}
	return paths
}
