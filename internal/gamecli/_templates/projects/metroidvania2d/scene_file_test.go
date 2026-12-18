package main

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestScenesAreCanonical checks that game.yaml autoloads one scene per area, the main scene first, and that every scene file is in the form sceneformat.Encode writes, so the editor's load and save changes nothing.
func TestScenesAreCanonical(t *testing.T) {
	paths, err := scenePaths()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"scenes/hollow.scene.yaml", "scenes/deep.scene.yaml"}; !slices.Equal(paths, want) {
		t.Fatalf("game.yaml autoloads %q, want %q", paths, want)
	}
	for _, path := range paths {
		src, err := projectFiles.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: path})
		if err != nil {
			t.Fatal(err)
		}
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out, src) {
			t.Errorf("%s is not canonical; sceneformat.Encode writes:\n%s", path, out)
		}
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
		t.Errorf("checked %d scenes and %d tilesets, want the area scenes and their tileset", report.Scenes, report.Tilesets)
	}
	for _, p := range report.Problems {
		t.Error(p)
	}
}
