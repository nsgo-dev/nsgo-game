package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestPartitionCommandWritesDeterministicFragments(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 1\nname: Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sceneFile := filepath.Join(scenesDir, "world.scene.yaml")
	sceneYAML := `version: 4
name: World
partition:
  cellSize: 100
  loadRadius: 1
  unloadRadius: 2
dataLayers:
  - name: editor_notes
    editorOnly: true
layers:
  - name: world
    objects:
      - id: spawn
        x: 10
        y: 10
        alwaysLoaded: true
      - id: tree_a
        x: 50
        y: 50
      - id: tree_b
        x: 250
        y: 50
      - id: dev_pin
        x: 20
        y: 20
        dataLayers:
          - editor_notes
`
	if err := os.WriteFile(sceneFile, []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"partition", "-in", dir, sceneFile}, a); code != 0 {
		t.Fatalf("partition exit %d, stderr=%s", code, stderr)
	}
	if !strings.Contains(stdout.String(), "2 cells") {
		t.Fatalf("stdout = %q, want '2 cells'", stdout.String())
	}

	outDir := filepath.Join(dir, ".game", "partition", "scenes", "world")
	manifestBytes, err := os.ReadFile(filepath.Join(outDir, sceneformat.DefaultPartitionManifestFile))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	m, err := sceneformat.ParsePartitionManifest(manifestBytes)
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if len(m.Cells) != 2 {
		t.Fatalf("manifest cells = %d, want 2", len(m.Cells))
	}
	for _, c := range m.Cells {
		for _, id := range c.ObjectIDs {
			if id == "dev_pin" {
				t.Fatal("editorOnly object dev_pin leaked into partitioned cell")
			}
		}
	}

	// Verify explicit -out works too.
	customOut := filepath.Join(dir, "custom_out")
	a2, _, stderr2 := newTestApp(t)
	if code := run([]string{"partition", "-in", dir, "-out", customOut, sceneFile}, a2); code != 0 {
		t.Fatalf("partition -out exit %d, stderr=%s", code, stderr2)
	}
	if _, err := os.Stat(filepath.Join(customOut, "always_loaded.scene.yaml")); err != nil {
		t.Fatalf("missing always_loaded.scene.yaml in custom -out: %v", err)
	}

	// Verify non-partitioned scene fails with clear error.
	plainScene := filepath.Join(scenesDir, "plain.scene.yaml")
	if err := os.WriteFile(plainScene, []byte("version: 4\nlayers:\n  - name: world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a3, _, stderr3 := newTestApp(t)
	if code := run([]string{"partition", "-in", dir, plainScene}, a3); code != 1 {
		t.Fatalf("partition non-partitioned scene exit %d, want 1", code)
	}
	if !strings.Contains(stderr3.String(), "no partition section") {
		t.Fatalf("stderr = %q, want 'no partition section'", stderr3.String())
	}
}

func TestPartitionProjectScenesHelper(t *testing.T) {
	dir := t.TempDir()
	scenesDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(scenesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scenesDir, "overworld.scene.yaml"), []byte(`version: 4
partition:
  cellSize: 64
  loadRadius: 1
  unloadRadius: 2
layers:
  - name: world
    objects:
      - id: rock
        x: 10
        y: 10
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scenesDir, "title.scene.yaml"), []byte("version: 4\nlayers:\n  - name: ui\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := partitionProjectScenes(dir, &out); err != nil {
		t.Fatalf("partitionProjectScenes: %v", err)
	}
	if !strings.Contains(out.String(), "scenes/overworld.scene.yaml") {
		t.Fatalf("output = %q, want scenes/overworld.scene.yaml", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".game", "partition", "scenes", "overworld", sceneformat.DefaultPartitionManifestFile)); err != nil {
		t.Fatalf("missing generated manifest: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".game", "partition", "scenes", "title")); err == nil {
		t.Fatal("non-partitioned title scene should not generate partition output")
	}
}

func TestReleasePartitionSizesModelObjectsLikePartitionScene(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml": "version: 1\nname: Test\n",
		// A building 96 units square, three 32-unit cells wide.
		"models/castle.obj": "o Castle\nv -48 0 -48\nv 48 0 -48\nv 48 20 48\nv -48 20 48\nf 1 2 3\nf 1 3 4\n",
		"scenes/world.scene.yaml": `version: 4
partition:
  cellSize: 32
  loadRadius: 1
  unloadRadius: 2
  plane: xz
  grids:
    - name: far
      cellSize: 128
      loadRadius: 1
      unloadRadius: 2
layers:
  - name: world
    objects:
      - id: castle
        x: 16
        posZ: 16
        model: models/castle.obj
      - id: rock
        x: 80
        posZ: 16
`,
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := partitionProjectScenes(dir, nil); err != nil {
		t.Fatalf("partitionProjectScenes: %v", err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(dir, ".game", "partition", "scenes", "world", sceneformat.DefaultPartitionManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	m, err := sceneformat.ParsePartitionManifest(manifestBytes)
	if err != nil {
		t.Fatal(err)
	}
	released := make(map[string]sceneformat.CellKey)
	for _, c := range m.Cells {
		for _, id := range c.ObjectIDs {
			released[id] = c.Key()
		}
	}
	if want := (sceneformat.CellKey{Grid: "far"}); released["castle"] != want {
		t.Fatalf("released castle cell = %+v, want %+v", released["castle"], want)
	}

	data, err := os.ReadFile(filepath.Join(dir, "scenes", "world.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Resolver: sceneformat.FSAssets{FS: os.DirFS(dir)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Assignments) != len(released) {
		t.Fatalf("PartitionScene assigned %d objects, release %d", len(res.Assignments), len(released))
	}
	for id, a := range res.Assignments {
		if a.AlwaysLoaded || a.Key() != released[id] {
			t.Fatalf("PartitionScene put %q in %+v, release in %+v", id, a, released[id])
		}
	}
}
