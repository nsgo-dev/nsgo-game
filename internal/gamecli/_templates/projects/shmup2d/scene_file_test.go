package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestStageSceneIsCanonical checks that game.yaml autoloads scenes/stage1.scene.yaml as the main scene and that the file is in the form sceneformat.Encode writes, so the editor's load and save changes nothing.
func TestStageSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "stage1" || len(a.Scenes) != 1 || a.Scenes[0].Name != "stage1" || a.Scenes[0].Path != "scenes/stage1.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene stage1 at scenes/stage1.scene.yaml", a)
	}
	src, err := sceneFS.ReadFile("scenes/stage1.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: "scenes/stage1.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("scenes/stage1.scene.yaml is not canonical; sceneformat.Encode writes:\n%s", out)
	}
}

// TestApplyStageSceneRefusesBrokenScenes checks that applyStageScene rejects malformed stage scenes and names the object at fault.
func TestApplyStageSceneRefusesBrokenScenes(t *testing.T) {
	stageYAML := readData(t, "stage.yaml")
	sceneSrc, err := sceneFS.ReadFile("scenes/stage1.scene.yaml")
	if err != nil {
		t.Fatal(err)
	}
	loadBase := func(t *testing.T) *stageFile {
		t.Helper()
		s, err := parseStage(stageYAML)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	parseScene := func(t *testing.T) *sceneformat.SceneDoc {
		t.Helper()
		doc, err := sceneformat.ParseWith(sceneSrc, sceneformat.ParseOptions{File: "scenes/stage1.scene.yaml"})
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
		{"unknown kind", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[0].Properties["kind"] = "turret" }, "not player, wave or boss"},
		{"no player", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects = d.Layers[0].Objects[1:] }, "0 player objects"},
		{"unknown enemy", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[1].Properties["enemy"] = "carrier" }, `no enemy "carrier"`},
		{"waves out of order", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[2].Properties["at"] = "1s" }, "before wave 0"},
		{"unknown drop", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[1].Properties["drop"] = "shield" }, `drop "shield"`},
		{"too many in wave", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[1].Properties["count"] = 1001 }, "count 1001"},
		{"wave past end of time", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[1].Properties["every"] = "1000000h" }, "later than a time can hold"},
		{"boss before last wave", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Objects[len(d.Layers[0].Objects)-1].Properties["at"] = "30s"
		}, "not after the last wave"},
		{"boss non-positive y", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[len(d.Layers[0].Objects)-1].Y = 0 }, "y 0 is not above 0"},
		{"no boss", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects = d.Layers[0].Objects[:len(d.Layers[0].Objects)-1] }, "0 boss objects"},
		{"inherited scene", func(d *sceneformat.SceneDoc) { d.Inherits = "scenes/base.scene.yaml" }, "inherits"},
		{"instanced object", func(d *sceneformat.SceneDoc) { d.Layers[0].Objects[0].Scene = "scenes/other.scene.yaml" }, "instances"},
		{"object with children", func(d *sceneformat.SceneDoc) {
			d.Layers[0].Objects[0].Children = []sceneformat.ObjectDoc{{ID: "child"}}
		}, "children"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parseScene(t)
			tc.edit(doc)
			err := applyStageScene(loadBase(t), doc)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("applyStageScene = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

// TestProjectPassesAssetCheck checks the stage scene as game check does.
func TestProjectPassesAssetCheck(t *testing.T) {
	if _, err := os.Stat(project.FileName); err != nil {
		t.Skipf("the project directory is not readable here: %v", err)
	}
	report, err := assetcheck.Check(os.DirFS("."))
	if err != nil {
		t.Fatal(err)
	}
	if report.Scenes == 0 {
		t.Errorf("checked %d scenes, want the stage scene", report.Scenes)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
