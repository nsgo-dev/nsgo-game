package gamecli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestDepsCommandListsSceneDependencies(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeFile("game.yaml", "version: 2\nname: Demo\n")
	writeFile("sprites/hero.json", `{"frames":{"idle":{"frame":{"x":0,"y":0,"w":16,"h":16},"sourceSize":{"w":16,"h":16}}},"meta":{"image":"hero.png","scale":"1"}}`)
	writeFile("sprites/hero.png", "PNG")
	writeFile("tiles/ground.tileset.yaml", "version: 1\ntileWidth: 16\ntileHeight: 16\nimage: tiles/ground.png\ncolumns: 2\ntileCount: 4\n")
	writeFile("tiles/ground.png", "PNG")
	writeFile("prefabs/enemy.scene.yaml", `version: 2
layers:
  - name: actors
    objects:
      - id: body
        sprite: {atlas: hero, frame: idle}
`)
	writeFile("scenes/level1.scene.yaml", `version: 2
layers:
  - name: terrain
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tilesetFile: tiles/ground.tileset.yaml
      tileLayers:
        - name: main
          rows: ["0 1"]
  - name: actors
    objects:
      - id: hero
        sprite: {atlas: hero, frame: idle}
        particles: {file: fx/dust.particles.yaml}
      - id: foe
        scene: prefabs/enemy.scene.yaml
`)

	scenePath := filepath.Join(dir, "scenes", "level1.scene.yaml")

	// Plain text output.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"deps", scenePath}, a); code != 0 {
		t.Fatalf("deps exit %d (stderr: %s)", code, stderr)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr)
	}
	wantLines := []string{
		"atlas\tsprites/hero",
		"image\ttiles/ground.png",
		"particles\tfx/dust.particles.yaml",
		"scene\tprefabs/enemy.scene.yaml",
		"tileset\ttiles/ground.tileset.yaml",
	}
	gotLines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if !slices.Equal(gotLines, wantLines) {
		t.Fatalf("deps output =\n%s\nwant:\n%s", stdout.String(), strings.Join(wantLines, "\n"))
	}

	// JSON output with -in flag and relative scene path.
	a2, stdout2, stderr2 := newTestApp(t)
	if code := run([]string{"deps", "-in", dir, "-json", "scenes/level1.scene.yaml"}, a2); code != 0 {
		t.Fatalf("deps -json exit %d (stderr: %s)", code, stderr2)
	}
	var gotJSON []sceneformat.Dependency
	if err := json.Unmarshal(stdout2.Bytes(), &gotJSON); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, stdout2)
	}
	wantJSON := []sceneformat.Dependency{
		{Kind: "atlas", Path: "sprites/hero"},
		{Kind: "image", Path: "tiles/ground.png"},
		{Kind: "particles", Path: "fx/dust.particles.yaml"},
		{Kind: "scene", Path: "prefabs/enemy.scene.yaml"},
		{Kind: "tileset", Path: "tiles/ground.tileset.yaml"},
	}
	if !slices.Equal(gotJSON, wantJSON) {
		t.Fatalf("deps -json = %v, want %v", gotJSON, wantJSON)
	}
}

func TestDepsCommandUsageAndMissingFile(t *testing.T) {
	a, _, stderr := newTestApp(t)
	if code := run([]string{"deps"}, a); code != 2 {
		t.Fatalf("deps with no args exit %d, want 2 (stderr: %s)", code, stderr)
	}

	a2, _, stderr2 := newTestApp(t)
	if code := run([]string{"deps", filepath.Join(t.TempDir(), "missing.scene.yaml")}, a2); code != 1 {
		t.Fatalf("deps missing scene exit %d, want 1 (stderr: %s)", code, stderr2)
	}
}
