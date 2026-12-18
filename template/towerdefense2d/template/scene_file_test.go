package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestLevelSceneIsCanonical checks that game.yaml autoloads scenes/level1.scene.yaml as the main scene and that the scene and its tileset are in the form sceneformat.Encode and tilemap.EncodeTileset write, so the editor's load and save changes nothing.
func TestLevelSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "level1" || len(a.Scenes) != 1 || a.Scenes[0].Name != "level1" || a.Scenes[0].Path != "scenes/level1.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene level1 at scenes/level1.scene.yaml", a)
	}
	src, err := dataFS.ReadFile("scenes/level1.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: "scenes/level1.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("scenes/level1.scene.yaml is not canonical; sceneformat.Encode writes:\n%s", out)
	}
	const tilesetPath = "tilesets/ground.tileset.yaml"
	tsSrc, err := dataFS.ReadFile(tilesetPath)
	if err != nil {
		t.Fatal(err)
	}
	set, err := tilemap.ParseTileset(tsSrc)
	if err != nil {
		t.Fatal(err)
	}
	tsOut, err := tilemap.EncodeTileset(set)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tsOut, tsSrc) {
		t.Fatalf("%s is not canonical; tilemap.EncodeTileset writes:\n%s", tilesetPath, tsOut)
	}
}

// TestApplyLevelSceneRefusesInvalidScenes checks that applyLevelScene rejects broken level scenes and names the tile or object at fault.
func TestApplyLevelSceneRefusesInvalidScenes(t *testing.T) {
	baseYAML, err := dataFS.ReadFile("data/level.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sceneSrc, err := dataFS.ReadFile("scenes/level1.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	loadBase := func(t *testing.T) *Level {
		t.Helper()
		l, err := ParseLevel(baseYAML)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	parseScene := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: "scenes/level1.scene.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	for _, tc := range []struct {
		name string
		edit func(doc *sceneformat.SceneDoc)
		want string
	}{
		{"empty name", func(d *sceneformat.SceneDoc) { d.Name = " " }, "name is empty"},
		{"no tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap = nil }, "no layer has a tilemap"},
		{"two tilemaps", func(d *sceneformat.SceneDoc) { d.Layers[1].Tilemap = d.Layers[0].Tilemap }, "both have a tilemap"},
		{"offset tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.OffsetX = 16 }, "offset"},
		{"non-square tiles", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TileHeight = 16 }, "square tiles"},
		{"huge tiles", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileWidth = 300
			d.Layers[0].Tilemap.TileHeight = 300
		}, "between 4 and 256"},
		{"missing tileset", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TilesetFile = "tilesets/none.tileset.yaml" }, "none.tileset.yaml"},
		{"tile out of range", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileLayers[0].Rows[0] = "99 1 0 1 0 1 0 1 0 1 0 1 0 1 0"
		}, "does not have"},
		{"unknown object kind", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Properties["kind"] = "tower" }, "not spawn or gate"},
		{"spawn outside map", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = -32 }, "outside"},
		{"spawn on grass", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = 64; d.Layers[1].Objects[0].Y = 0 }, "road tile"},
		{"two spawns", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[1].Properties["kind"] = "spawn" }, "2 spawn and 0 gate"},
		{"cut road", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileLayers[0].Rows[2] = "0 1 0 1 0 1 0 1 0 1 0 1 0 1 0"
		}, "no road"},
		{"inherited scene", func(d *sceneformat.SceneDoc) { d.Inherits = "scenes/base.scene.yaml" }, "inherits"},
		{"instanced object", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Scene = "scenes/other.scene.yaml" }, "instances"},
		{"object with children", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects[0].Children = []sceneformat.ObjectDoc{{ID: "child"}}
		}, "children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseScene(t)
			tc.edit(doc)
			err := applyLevelScene(loadBase(t), doc, dataFS)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("applyLevelScene = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// TestProjectPassesAssetCheck checks the level scene, the tileset and its image as game check does, so the editor opens the level with every tile and object in place.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes == 0 || report.Tilesets == 0 {
		t.Errorf("checked %d scenes and %d tilesets, want the level and its tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
