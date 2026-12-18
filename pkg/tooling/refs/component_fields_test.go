package refs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func componentRefsRegistry() *sceneformat.ComponentRegistry {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve"},
			{Name: "spawnScene", Kind: sceneformat.FieldScene},
			{Name: "tint", Kind: sceneformat.FieldColor},
		},
	})
	return reg
}

func TestPlanMoveAndPlanIndexRewriteComponentSceneAndResourceFields(t *testing.T) {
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

	write("curves/door.curve.yaml", "type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n  - time: 1\n    value: 1\n")
	write("scenes/enemy.scene.yaml", "version: 2\nlayers:\n  - name: actors\n    objects:\n      - id: slime\n")
	write("scenes/room.scene.yaml", `version: 2
layers:
  - name: actors
    objects:
      - id: switch_2
      - id: door
        components:
          door:
            target: switch_2
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
            tint: "#ffcc00"
`)

	// 1. PlanMove WITHOUT a registry (CLI `game mv`) still rewrites component scene and resource paths.
	pl1, err := refs.PlanMove(os.DirFS(dir), "curves/door.curve.yaml", "curves/doors/heavy.curve.yaml")
	if err != nil {
		t.Fatalf("PlanMove curve: %v", err)
	}
	if err := pl1.Apply(dir); err != nil {
		t.Fatalf("Apply curve move: %v", err)
	}
	roomData, err := os.ReadFile(filepath.Join(dir, "scenes/room.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(roomData), "openCurve: curves/doors/heavy.curve.yaml") {
		t.Fatalf("room.scene.yaml did not update openCurve:\n%s", roomData)
	}
	if !strings.Contains(string(roomData), "target: switch_2") || !strings.Contains(string(roomData), `tint: "#ffcc00"`) {
		t.Fatalf("room.scene.yaml unexpectedly altered target/tint:\n%s", roomData)
	}

	// 2. PlanMoveWith WITH ComponentRegistry rewrites FieldScene as well.
	reg := componentRefsRegistry()
	pl2, err := refs.PlanMoveWith(os.DirFS(dir), "scenes/enemy.scene.yaml", "scenes/mobs/enemy.scene.yaml", refs.ScanOptions{Components: reg})
	if err != nil {
		t.Fatalf("PlanMoveWith scene: %v", err)
	}
	if err := pl2.Apply(dir); err != nil {
		t.Fatalf("Apply scene move: %v", err)
	}
	roomData, err = os.ReadFile(filepath.Join(dir, "scenes/room.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(roomData), "spawnScene: scenes/mobs/enemy.scene.yaml") {
		t.Fatalf("room.scene.yaml did not update spawnScene:\n%s", roomData)
	}

	// 3. PlanIndex assigns UIDs, then moving files outside tools and running PlanIndex repairs both component fields.
	idxPlan, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{Components: reg})
	if err != nil {
		t.Fatalf("initial PlanIndex: %v", err)
	}
	if err := idxPlan.Apply(dir); err != nil {
		t.Fatalf("Apply initial PlanIndex: %v", err)
	}

	// Move both files manually on disk without `game mv`.
	if err := os.MkdirAll(filepath.Join(dir, "assets/curves"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "curves/doors/heavy.curve.yaml"), filepath.Join(dir, "assets/curves/heavy.curve.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "scenes/mobs/enemy.scene.yaml"), filepath.Join(dir, "scenes/boss_enemy.scene.yaml")); err != nil {
		t.Fatal(err)
	}

	// Repair via PlanIndex (without registry too, simulating `game index` on CLI!).
	repairPlan, err := refs.PlanIndex(os.DirFS(dir), refs.IndexOptions{})
	if err != nil {
		t.Fatalf("repair PlanIndex: %v", err)
	}
	if len(repairPlan.Updated) < 2 {
		t.Fatalf("repairPlan.Updated = %+v, want at least 2 updated refs", repairPlan.Updated)
	}
	if err := repairPlan.Apply(dir); err != nil {
		t.Fatalf("Apply repairPlan: %v", err)
	}
	roomData, err = os.ReadFile(filepath.Join(dir, "scenes/room.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(roomData), "openCurve: assets/curves/heavy.curve.yaml") {
		t.Fatalf("PlanIndex did not repair openCurve:\n%s", roomData)
	}
	if !strings.Contains(string(roomData), "spawnScene: scenes/boss_enemy.scene.yaml") {
		t.Fatalf("PlanIndex did not repair spawnScene:\n%s", roomData)
	}
}

func TestNilRegistryFallbackSkipsNonResourceFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml":              "version: 1\nid: dev.example.test\nname: test\nappVersion: 0.1.0\nwindow:\n  width: 320\n  height: 180\n",
		"README.md":              "# readme\n",
		"notes/info.txt":         "hello\n",
		"items/sword.item.yaml":  "version: 1\nkind: rpg.item\ndata:\n  power: 5\n",
		"sprites/hero.png":       "\x89PNG\r\n\x1a\n",
		"scenes/room.scene.yaml": "version: 1\nlayers:\n  - name: actors\n    objects:\n      - id: npc\n        components:\n          info:\n            doc: README.md\n            manifest: game.yaml\n            notes: notes/info.txt\n            target: enemy_1/body\n            item: items/sword.item.yaml\n            icon: sprites/hero.png\n",
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Moving README.md or notes/info.txt without a ComponentRegistry must NOT rewrite arbitrary string fields.
	pl, err := refs.PlanMove(os.DirFS(dir), "README.md", "notes/README.md")
	if err != nil {
		t.Fatalf("PlanMove(README.md): %v", err)
	}
	if len(pl.Updated) != 0 {
		t.Fatalf("PlanMove(README.md) falsely updated refs: %+v", pl.Updated)
	}
	plTxt, err := refs.PlanMove(os.DirFS(dir), "notes/info.txt", "notes/archive.txt")
	if err != nil {
		t.Fatalf("PlanMove(notes/info.txt): %v", err)
	}
	if len(plTxt.Updated) != 0 {
		t.Fatalf("PlanMove(notes/info.txt) falsely updated refs: %+v", plTxt.Updated)
	}

	// Moving custom resource YAML and PNG assets without a ComponentRegistry MUST still rewrite them.
	plItem, err := refs.PlanMove(os.DirFS(dir), "items/sword.item.yaml", "items/weapons/sword.item.yaml")
	if err != nil {
		t.Fatalf("PlanMove(sword.item.yaml): %v", err)
	}
	if len(plItem.Updated) != 1 || plItem.Updated[0].Field != refs.FieldComponentResource {
		t.Fatalf("PlanMove(sword.item.yaml) Updated = %+v, want 1 FieldComponentResource", plItem.Updated)
	}
	plIcon, err := refs.PlanMove(os.DirFS(dir), "sprites/hero.png", "sprites/actors/hero.png")
	if err != nil {
		t.Fatalf("PlanMove(hero.png): %v", err)
	}
	if len(plIcon.Updated) != 1 || plIcon.Updated[0].Field != refs.FieldComponentResource {
		t.Fatalf("PlanMove(hero.png) Updated = %+v, want 1 FieldComponentResource", plIcon.Updated)
	}
}

func TestPlanMoveRewritesComponentFieldsInOverridesAndPrefabs(t *testing.T) {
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
	write("curves/door.curve.yaml", "type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n  - time: 1\n    value: 1\n")
	write("scenes/enemy.scene.yaml", "version: 2\nlayers:\n  - name: actors\n    objects:\n      - id: slime\n")
	write("scenes/base.scene.yaml", "version: 2\nlayers:\n  - name: actors\n    objects:\n      - id: door\n")
	write("scenes/derived.scene.yaml", `version: 2
inherits: scenes/base.scene.yaml
overrides:
  door:
    components:
      door:
        openCurve: curves/door.curve.yaml
        spawnScene: scenes/enemy.scene.yaml
`)
	write("scenes/level.scene.yaml", `version: 2
layers:
  - name: actors
    objects:
      - id: gate
        scene: scenes/base.scene.yaml
        overrides:
          door:
            components:
              door:
                openCurve: curves/door.curve.yaml
                spawnScene: scenes/enemy.scene.yaml
`)
	write("prefabs/door.prefab.yaml", `version: 1
name: Door
components:
  door:
    openCurve: curves/door.curve.yaml
    spawnScene: scenes/enemy.scene.yaml
`)

	reg := componentRefsRegistry()
	plCurve, err := refs.PlanMoveWith(os.DirFS(dir), "curves/door.curve.yaml", "curves/iron.curve.yaml", refs.ScanOptions{Components: reg})
	if err != nil {
		t.Fatalf("PlanMoveWith curve: %v", err)
	}
	if len(plCurve.Updated) != 3 {
		t.Fatalf("curve move updated %d refs (%+v), want 3 (derived override, instance override, prefab)", len(plCurve.Updated), plCurve.Updated)
	}
	if err := plCurve.Apply(dir); err != nil {
		t.Fatalf("Apply curve move: %v", err)
	}

	plScene, err := refs.PlanMoveWith(os.DirFS(dir), "scenes/enemy.scene.yaml", "scenes/boss.scene.yaml", refs.ScanOptions{Components: reg})
	if err != nil {
		t.Fatalf("PlanMoveWith scene: %v", err)
	}
	if len(plScene.Updated) != 3 {
		t.Fatalf("scene move updated %d refs (%+v), want 3 (derived override, instance override, prefab)", len(plScene.Updated), plScene.Updated)
	}
	if err := plScene.Apply(dir); err != nil {
		t.Fatalf("Apply scene move: %v", err)
	}

	for _, rel := range []string{"scenes/derived.scene.yaml", "scenes/level.scene.yaml", "prefabs/door.prefab.yaml"} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "openCurve: curves/iron.curve.yaml") || !strings.Contains(string(data), "spawnScene: scenes/boss.scene.yaml") {
			t.Errorf("%s was not rewritten:\n%s", rel, data)
		}
	}
}
