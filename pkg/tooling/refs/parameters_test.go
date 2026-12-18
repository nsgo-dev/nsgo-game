package refs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestSceneParameterAssetRefsMoveAndBindRename(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", "version: 2\nid: dev.example.demo\nname: Demo\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")
	write("models/bot.glb", "glb")
	write("models/alt.glb", "glb")
	write("scenes/enemy.scene.yaml", `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
  - name: meshFile
    type: asset
    default: models/bot.glb
    bind:
      - object: body
        field: model
layers:
  - name: main
    objects:
      - id: body
        model: models/bot.glb
        components:
          mover:
            speed: 3.5
`)
	write("scenes/level.scene.yaml", `version: 4
layers:
  - name: main
    objects:
      - id: e1
        scene: scenes/enemy.scene.yaml
        parameters:
          meshFile: models/alt.glb
`)

	proj, err := refs.Scan(os.DirFS(dir))
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.ParameterBinds) != 2 {
		t.Fatalf("ParameterBinds = %d, want 2 (%+v)", len(proj.ParameterBinds), proj.ParameterBinds)
	}
	if broken := proj.BrokenParameterBinds(); len(broken) != 0 {
		t.Fatalf("unexpected broken binds: %+v", broken)
	}

	// Moving an asset referenced by an instance parameter updates the instance's parameter value.
	movePlan, err := refs.PlanMove(os.DirFS(dir), "models/alt.glb", "models/boss.glb")
	if err != nil {
		t.Fatalf("PlanMove alt.glb: %v", err)
	}
	if err := movePlan.Apply(dir); err != nil {
		t.Fatalf("Apply move alt.glb: %v", err)
	}
	levelBytes, err := os.ReadFile(filepath.Join(dir, "scenes/level.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(levelBytes), "meshFile: models/boss.glb") {
		t.Fatalf("level.scene.yaml not updated:\n%s", levelBytes)
	}

	// Moving an asset referenced by a parameter default updates the declaration's default too.
	movePlan2, err := refs.PlanMove(os.DirFS(dir), "models/bot.glb", "models/drone.glb")
	if err != nil {
		t.Fatalf("PlanMove bot.glb: %v", err)
	}
	if err := movePlan2.Apply(dir); err != nil {
		t.Fatalf("Apply move bot.glb: %v", err)
	}
	enemyBytes, err := os.ReadFile(filepath.Join(dir, "scenes/enemy.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(enemyBytes), "default: models/drone.glb") {
		t.Fatalf("enemy.scene.yaml default not updated:\n%s", enemyBytes)
	}

	// Renaming inner object "body" to "chassis" updates both parameter bindings in place.
	renamePlan, err := refs.PlanRenameSceneObject(os.DirFS(dir), "scenes/enemy.scene.yaml", "body", "chassis")
	if err != nil {
		t.Fatalf("PlanRenameSceneObject: %v", err)
	}
	if len(renamePlan.UpdatedParameterBinds) != 2 {
		t.Fatalf("UpdatedParameterBinds = %d, want 2", len(renamePlan.UpdatedParameterBinds))
	}
	if err := renamePlan.Apply(dir); err != nil {
		t.Fatalf("Apply rename: %v", err)
	}
	enemyAfter, err := os.ReadFile(filepath.Join(dir, "scenes/enemy.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(enemyAfter), "object: body") || !strings.Contains(string(enemyAfter), "object: chassis") || !strings.Contains(string(enemyAfter), "id: chassis") {
		t.Fatalf("enemy.scene.yaml after rename:\n%s", enemyAfter)
	}
}

func TestBrokenParameterBindsFlagsMissingObject(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/broken.scene.yaml": {Data: []byte(`version: 4
parameters:
  - name: speed
    type: float
    default: 2.0
    bind:
      - object: gone
        field: x
layers:
  - name: main
    objects:
      - id: body
`)},
	}
	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatal(err)
	}
	broken := proj.BrokenParameterBinds()
	if len(broken) != 1 || broken[0].Object != "gone" || broken[0].Parameter != "speed" {
		t.Fatalf("BrokenParameterBinds = %+v, want 1 broken bind for gone", broken)
	}
}
