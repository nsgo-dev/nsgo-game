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

// TestFarmSceneIsCanonical checks that game.yaml autoloads scenes/farm.scene.yaml as the main scene and that the scene and its tileset are in the form sceneformat.Encode and tilemap.EncodeTileset write, so the editor's load and save changes nothing.
func TestFarmSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "farm" || len(a.Scenes) != 1 || a.Scenes[0].Name != "farm" || a.Scenes[0].Path != "scenes/farm.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene farm at scenes/farm.scene.yaml", a)
	}
	src, err := sceneFS.ReadFile("scenes/farm.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: "scenes/farm.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("scenes/farm.scene.yaml is not canonical; sceneformat.Encode writes:\n%s", out)
	}
	const tilesetPath = "tilesets/farm.tileset.yaml"
	tsSrc, err := sceneFS.ReadFile(tilesetPath)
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

// TestFarmFromSceneRefusesBrokenScenes checks that farmFromScene rejects malformed farm scenes and names the tile or object at fault.
func TestFarmFromSceneRefusesBrokenScenes(t *testing.T) {
	sceneSrc, err := sceneFS.ReadFile("scenes/farm.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	parseScene := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: "scenes/farm.scene.yaml"})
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
		{"offset tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.OffsetX = 16 }, "offset"},
		{"wrong tile size", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TileHeight = 32 }, "want 16 by 16"},
		{"tile out of range", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileLayers[0].Rows[0] = "99" + d.Layers[0].Tilemap.TileLayers[0].Rows[0][1:]
		}, "does not have"},
		{"unknown kind", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Properties["kind"] = "barn" }, "not start, bed, bin, workbench or counter"},
		{"outside map", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = -16 }, "outside"},
		{"start on fence", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = 0; d.Layers[1].Objects[0].Y = 0 }, "not walkable"},
		{"two beds", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects = append(d.Layers[1].Objects, sceneformat.ObjectDoc{
				ID: "extra_bed", X: 16, Y: 16, Properties: map[string]any{"kind": "bed"},
			})
		}, "needs exactly one 'B' tile"},
		{"inherited scene", func(d *sceneformat.SceneDoc) { d.Inherits = "scenes/base.scene.yaml" }, "inherits"},
		{"instanced object", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Scene = "scenes/other.scene.yaml" }, "instances"},
		{"object with children", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects[0].Children = []sceneformat.ObjectDoc{{ID: "child"}}
		}, "children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseScene(t)
			tc.edit(doc)
			_, err := farmFromScene(doc, sceneFS)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("farmFromScene = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// TestProjectPassesAssetCheck checks the farm scene, the tileset and its image as game check does.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes == 0 || report.Tilesets == 0 {
		t.Errorf("checked %d scenes and %d tilesets, want the farm scene and tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
