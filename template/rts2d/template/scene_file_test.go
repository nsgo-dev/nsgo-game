package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestBattlefieldSceneIsCanonical checks that game.yaml autoloads scenes/skirmish.scene.yaml as the main scene and that the scene and its tileset are in the form sceneformat.Encode and tilemap.EncodeTileset write, so the editor's load and save changes nothing.
func TestBattlefieldSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "skirmish" || len(a.Scenes) != 1 || a.Scenes[0].Name != "skirmish" || a.Scenes[0].Path != "scenes/skirmish.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene skirmish at scenes/skirmish.scene.yaml", a)
	}
	src, err := projectFiles.ReadFile("scenes/skirmish.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: "scenes/skirmish.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("scenes/skirmish.scene.yaml is not canonical; sceneformat.Encode writes:\n%s", out)
	}
	const tilesetPath = "tilesets/terrain.tileset.yaml"
	tsSrc, err := projectFiles.ReadFile(tilesetPath)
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

// TestBattleMapFromSceneRefusesBrokenScenes checks that battleMapFromScene and fits reject malformed battlefield scenes and name the tile or object at fault.
func TestBattleMapFromSceneRefusesBrokenScenes(t *testing.T) {
	sceneSrc, err := projectFiles.ReadFile("scenes/skirmish.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := parseRules(readData(t, "rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	fp, err := placement.Parse(readData(t, "footprints.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	parseScene := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: "scenes/skirmish.scene.yaml"})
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
		{"offset tilemap", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.OffsetX = 12 }, "offset"},
		{"non-square tiles", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TileHeight = 16 }, "square tiles"},
		{"missing tileset", func(d *sceneformat.SceneDoc) { d.Layers[0].Tilemap.TilesetFile = "tilesets/none.tileset.yaml" }, "none.tileset.yaml"},
		{"tile out of range", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Tilemap.TileLayers[0].Rows[0] = "9" + d.Layers[0].Tilemap.TileLayers[0].Rows[0][1:]
		}, "does not have"},
		{"unknown kind", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Properties["kind"] = "tower" }, "not hq, pad or crystal"},
		{"bad side", func(d *sceneformat.SceneDoc) {
			for i := range d.Layers[1].Objects {
				if d.Layers[1].Objects[i].ID == "player_hq" {
					d.Layers[1].Objects[i].Properties["side"] = "neutral"
				}
			}
		}, "not player or opponent"},
		{"outside map", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = -12 }, "outside"},
		{"on rock", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].X = 22 * 12; d.Layers[1].Objects[0].Y = 1 * 12 }, "stands on rock"},
		{"two player hqs", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects = append(d.Layers[1].Objects, sceneformat.ObjectDoc{
				ID: "extra_hq", X: 0, Y: 0, Properties: map[string]any{"kind": "hq", "side": "player"},
			})
		}, "2 A headquarters"},
		{"inherited scene", func(d *sceneformat.SceneDoc) { d.Inherits = "scenes/base.scene.yaml" }, "inherits"},
		{"instanced object", func(d *sceneformat.SceneDoc) { d.Layers[1].Objects[0].Scene = "scenes/other.scene.yaml" }, "instances"},
		{"object with children", func(d *sceneformat.SceneDoc) {
			d.Layers[1].Objects[0].Children = []sceneformat.ObjectDoc{{ID: "child"}}
		}, "children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseScene(t)
			tc.edit(doc)
			_, err := battleMapFromScene(doc, projectFiles)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("battleMapFromScene = %v, want error containing %q", err, tc.want)
			}
		})
	}

	// A headquarters needs ground under its whole footprint.
	doc := parseScene(t)
	row := strings.Fields(doc.Layers[0].Tilemap.TileLayers[0].Rows[18])
	row[3] = "1"
	doc.Layers[0].Tilemap.TileLayers[0].Rows[18] = strings.Join(row, " ")
	m, err := battleMapFromScene(doc, projectFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.fits(r, fp); err == nil || !strings.Contains(err.Error(), "needs ground") {
		t.Fatalf("a headquarters on rock: error %v", err)
	}

	// A build pad whose barracks footprint overlaps the headquarters is refused.
	doc = parseScene(t)
	doc.Layers[1].Objects = append(doc.Layers[1].Objects, sceneformat.ObjectDoc{
		ID: "bad_pad", X: 3 * 12, Y: 17 * 12, Properties: map[string]any{"kind": "pad", "side": "player"},
	})
	m, err = battleMapFromScene(doc, projectFiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.fits(r, fp); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("a pad over the headquarters: error %v", err)
	}
}

// TestProjectPassesAssetCheck checks the battlefield scene, the tileset and its image as game check does.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes == 0 || report.Tilesets == 0 {
		t.Errorf("checked %d scenes and %d tilesets, want the battlefield and its tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
