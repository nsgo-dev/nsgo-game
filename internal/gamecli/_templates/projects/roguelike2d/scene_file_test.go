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

// TestVaultSceneIsCanonical checks that game.yaml autoloads scenes/vault.scene.yaml as the main scene and that the scene and dungeon tileset are in the form sceneformat.Encode and tilemap.EncodeTileset write, so the editor's load and save changes nothing.
func TestVaultSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "vault" || len(a.Scenes) != 1 || a.Scenes[0].Name != "vault" || a.Scenes[0].Path != "scenes/vault.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene vault at scenes/vault.scene.yaml", a)
	}
	src, err := sceneFS.ReadFile("scenes/vault.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: "scenes/vault.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("scenes/vault.scene.yaml is not canonical; sceneformat.Encode writes:\n%s", out)
	}
	tsSrc, err := sceneFS.ReadFile(dungeonTilesetPath)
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
		t.Fatalf("%s is not canonical; tilemap.EncodeTileset writes:\n%s", dungeonTilesetPath, tsOut)
	}
}

// TestFloorFromSceneRefusesBrokenScenes checks that floorFromScene rejects malformed dungeon scenes and names the tile or object at fault.
func TestFloorFromSceneRefusesBrokenScenes(t *testing.T) {
	d, err := parseDungeon(dungeonYAML)
	if err != nil {
		t.Fatal(err)
	}
	sceneSrc, err := sceneFS.ReadFile("scenes/vault.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	parseScene := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: "scenes/vault.scene.yaml"})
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
		{"no tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap = nil }, "no layer has a tilemap"},
		{"two tilemaps", func(d *sceneformat.SceneDoc) { d.Layers[1].Tilemap = d.Layers[0].Tilemap }, "both have a tilemap"},
		{"offset tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.OffsetX = 10 }, "offset"},
		{"wrong tile size", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TileWidth = 16; d.Layers[0].Tilemap.TileHeight = 16 }, "want 10 by 10"},
		{"tile out of range", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileLayers[0].Rows[0] = "9" + d.Layers[0].Tilemap.TileLayers[0].Rows[0][1:]
		}, "does not have"},
		{"unknown kind", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Properties["kind"] = "trap" }, "not start, exit, guardian, monster or item"},
		{"start on wall", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = 0; d.Layers[1].Objects[0].Y = 0 }, "stands on a wall"},
		{"outside floor", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = -10 }, "outside"},
		{"no start", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects = d.Layers[1].Objects[1:] }, "0 start objects"},
		{"exit too close", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects[1].X = 50
			d.Layers[1].Objects[1].Y = 100
			d.Layers[1].Objects[2].X = 50
			d.Layers[1].Objects[2].Y = 100
		}, "want at least 10"},
		{"guardian off exit", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[2].X = 300 }, "must stand on the exit"},
		{"unknown monster", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[2].Properties["monster"] = "dragon" }, `unknown monster "dragon"`},
		{"inherited scene", func(d *sceneformat.SceneDoc) { d.Inherits = "scenes/base.scene.yaml" }, "inherits"},
		{"instanced object", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Scene = "scenes/other.scene.yaml" }, "instances"},
		{"object with children", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects[0].Children = []sceneformat.ObjectDoc{{ID: "child"}}
		}, "children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseScene(t)
			tc.edit(doc)
			_, err := floorFromScene(doc, sceneFS, d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("floorFromScene = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// TestProjectPassesAssetCheck checks the vault scene, the dungeon tileset and its image as game check does.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes == 0 || report.Tilesets == 0 {
		t.Errorf("checked %d scenes and %d tilesets, want the vault scene and dungeon tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
