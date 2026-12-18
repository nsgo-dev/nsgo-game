package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestLevelSceneIsCanonical checks that game.yaml autoloads scenes/level1.scene.yaml as the main scene and that the file is in the form sceneformat.Encode writes, so the editor's load and save changes nothing.
func TestLevelSceneIsCanonical(t *testing.T) {
	if a := Project.Autoload; a == nil || a.MainScene != "level1" || len(a.Scenes) != 1 || a.Scenes[0].Name != "level1" || a.Scenes[0].Path != "scenes/level1.scene.yaml" {
		t.Fatalf("game.yaml autoload = %+v, want main scene level1 at scenes/level1.scene.yaml", a)
	}
	src, err := projectFiles.ReadFile("scenes/level1.scene.yaml")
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
}

// TestProjectPassesAssetCheck checks the scenes, the tileset and its image as game check does, so the editor opens the level with every tile and object in place. It reads the project directory, which a test run on a device does not have.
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
