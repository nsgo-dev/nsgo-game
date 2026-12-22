package sceneformat_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestScriptRoundTripDeterminismAndValidation(t *testing.T) {
	src := `version: 4
name: script-scene
layers:
  - name: actors
    objects:
      - id: guard
        x: 10
        y: 20
        script:
          path: scripts/patrol.tsx
          props:
            active: true
            speed: 120.0
            patrolCount: 3
            label: guard
            waypoints:
              - 0.0
              - 100.5
            nested:
              mode: aggressive
              ratio: 2.0
      - id: turret
        script:
          path: scripts/turret.ts
          enabled: false
          props:
            cooldown: 0.5
      - id: helper
        components:
          script:
            path: scripts/helper.js
            enabled: true
            props:
              tag: support
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse valid script scene: %v", err)
	}
	guard := &doc.Layers[0].Objects[0]
	if guard.Script == nil || guard.Script.Path != "scripts/patrol.tsx" || !guard.Script.EffectiveEnabled() {
		t.Fatalf("guard.Script = %+v", guard.Script)
	}
	if _, ok := guard.Script.Props["speed"].(float64); !ok {
		t.Fatalf("guard speed prop type = %T, want float64", guard.Script.Props["speed"])
	}
	turret := &doc.Layers[0].Objects[1]
	if turret.Script == nil || turret.Script.EffectiveEnabled() {
		t.Fatalf("turret.Script enabled = %v, want false", turret.Script.EffectiveEnabled())
	}

	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse encoded: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("Encode is not deterministic:\n--- first ---\n%s\n--- second ---\n%s", enc1, enc2)
	}
	if _, ok := doc2.Layers[0].Objects[0].Script.Props["speed"].(float64); !ok {
		t.Fatalf("round-tripped whole-number float prop became %T, want float64", doc2.Layers[0].Objects[0].Script.Props["speed"])
	}

	// Clone isolation.
	cloned := doc.Clone()
	*cloned.Layers[0].Objects[1].Script.Enabled = true
	cloned.Layers[0].Objects[0].Script.Props["label"] = "mutated"
	cloned.Layers[0].Objects[0].Script.Props["nested"].(map[string]any)["mode"] = "passive"
	if doc.Layers[0].Objects[1].Script.EffectiveEnabled() {
		t.Fatal("Clone shared Script.Enabled pointer")
	}
	if doc.Layers[0].Objects[0].Script.Props["label"] != "guard" {
		t.Fatal("Clone shared Script.Props map")
	}
	if doc.Layers[0].Objects[0].Script.Props["nested"].(map[string]any)["mode"] != "aggressive" {
		t.Fatal("Clone shared nested Script.Props map")
	}

	// ExtractScript works for both ObjectDoc.Script and components.script.
	s1, ok, err := sceneformat.ExtractScript(&doc.Layers[0].Objects[0])
	if err != nil || !ok || s1.Path != "scripts/patrol.tsx" {
		t.Fatalf("ExtractScript(guard) = (%+v, %v, %v)", s1, ok, err)
	}
	s3, ok, err := sceneformat.ExtractScript(&doc.Layers[0].Objects[2])
	if err != nil || !ok || s3.Path != "scripts/helper.js" || !s3.EffectiveEnabled() {
		t.Fatalf("ExtractScript(helper) = (%+v, %v, %v)", s3, ok, err)
	}

	// Dependencies includes both ObjectDoc.Script and components.script paths.
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	wantDeps := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyScript, Path: "scripts/helper.js"},
		{Kind: sceneformat.DependencyScript, Path: "scripts/patrol.tsx"},
		{Kind: sceneformat.DependencyScript, Path: "scripts/turret.ts"},
	}
	if !slices.Equal(deps, wantDeps) {
		t.Fatalf("Dependencies = %+v, want %+v", deps, wantDeps)
	}
}

func TestScriptValidationRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "unknown field in script",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.ts\n          bogus: 1\n",
		},
		{
			name: "empty path",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: \"\"\n",
		},
		{
			name: "absolute path",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: /scripts/a.ts\n",
		},
		{
			name: "parent escape path",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: ../scripts/a.ts\n",
		},
		{
			name: "unsupported extension",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.go\n",
		},
		{
			name: "declaration file rejected",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/types.d.ts\n",
		},
		{
			name: "non-finite float prop",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.ts\n          props:\n            speed: .nan\n",
		},
		{
			name: "infinite float prop",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.ts\n          props:\n            speed: .inf\n",
		},
		{
			name: "both script and components.script",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.ts\n        components:\n          script:\n            path: scripts/b.ts\n",
		},
		{
			name: "unknown field in components.script",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        components:\n          script:\n            path: scripts/a.ts\n            extra: true\n",
		},
		{
			name: "bad path in components.script",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        components:\n          script:\n            path: ../escape.js\n",
		},
		{
			name: "timestamp prop rejected",
			yaml: "version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        script:\n          path: scripts/a.ts\n          props:\n            when: 2026-12-22\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("Parse accepted invalid script YAML (%s)", tc.name)
			}
		})
	}

	if err := sceneformat.ValidateScriptProps(map[string]any{"x": math.NaN()}); err == nil {
		t.Fatal("ValidateScriptProps accepted NaN")
	}
	if err := sceneformat.ValidateScriptProps(map[string]any{"when": time.Now()}); err == nil {
		t.Fatal("ValidateScriptProps accepted time.Time")
	}
	if sceneformat.ValidScriptPath(".ts") || sceneformat.ValidScriptPath("scripts/.tsx") || sceneformat.ValidScriptPath("C:/a.ts") {
		t.Fatal("ValidScriptPath accepted invalid path")
	}
}

type scriptSceneMap map[string]*sceneformat.SceneDoc

func (m scriptSceneMap) Scene(p string) (*sceneformat.SceneDoc, error) {
	d, ok := m[p]
	if !ok {
		return nil, errors.New("scene not found: " + p)
	}
	return d, nil
}

func TestScriptResolveOverrideMergeAndSchema(t *testing.T) {
	prefab := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "enemy-prefab",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID: "body",
				Script: &sceneformat.ScriptDoc{
					Path:    "scripts/enemy.tsx",
					Enabled: sceneformat.Bool(true),
					Props:   map[string]any{"speed": 80.0, "hp": 10},
				},
			}},
		}},
	}
	level := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "level1",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "boss",
				Scene: "prefabs/enemy.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{
					"body": {
						Script: &sceneformat.ScriptDoc{
							Path:    "scripts/boss.tsx",
							Enabled: sceneformat.Bool(true),
							Props:   map[string]any{"speed": 140.0, "hp": 50},
						},
					},
				},
			}},
		}},
	}

	resolved, err := sceneformat.ResolveWith(level, scriptSceneMap{"prefabs/enemy.scene.yaml": prefab}, sceneformat.ResolveOptions{
		Components: sceneformat.ScriptComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ResolveWith: %v", err)
	}
	body := &resolved.Layers[0].Objects[0].Children[0]
	if body.ID != "boss/body" || body.Script == nil || body.Script.Path != "scripts/boss.tsx" || body.Script.Props["hp"] != 50 {
		t.Fatalf("resolved body script = %+v", body.Script)
	}

	// Three-way merge combines edits to different script props cleanly and flags conflicts on same key.
	base := prefab.Clone()
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[0].Script.Props["speed"] = 120.0
	theirs.Layers[0].Objects[0].Script.Props["hp"] = 25

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts on disjoint script props: %+v", res.Conflicts)
	}
	mergedScript := res.Doc.Layers[0].Objects[0].Script
	if mergedScript.Props["speed"] != 120.0 || mergedScript.Props["hp"] != 25 {
		t.Fatalf("merged script props = %+v", mergedScript.Props)
	}

	oursC := base.Clone()
	theirsC := base.Clone()
	oursC.Layers[0].Objects[0].Script.Path = "scripts/a.ts"
	theirsC.Layers[0].Objects[0].Script.Path = "scripts/b.ts"
	resC, err := sceneformat.Merge(base, oursC, theirsC)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if !resC.HasConflicts() {
		t.Fatal("expected conflict on script.path")
	}

	// Schema includes script and components.script.
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("Marshal schema: %v", err)
	}
	s := string(raw)
	for _, want := range []string{`"ScriptDoc"`, `"script"`, `"props"`} {
		if !strings.Contains(s, want) {
			t.Errorf("SceneSchema missing %s", want)
		}
	}
}

type fakeScriptBinder struct {
	bound    []string
	unbound  []entities.Entity
	failID   string
	failWith error
}

func (f *fakeScriptBinder) BindEntityScript(_ *entities.World, _ entities.Entity, objectID, layer, scriptPath string, enabled bool, _ map[string]any) error {
	if objectID == f.failID {
		return f.failWith
	}
	f.bound = append(f.bound, layer+"/"+objectID+"="+scriptPath)
	return nil
}

func (f *fakeScriptBinder) UnbindEntityScript(_ *entities.World, e entities.Entity) {
	f.unbound = append(f.unbound, e)
}

func TestSpawnEntitiesWithScriptsAndRollback(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "a",
					Script: &sceneformat.ScriptDoc{Path: "scripts/a.ts"},
				},
				{
					ID:     "b",
					Script: &sceneformat.ScriptDoc{Path: "scripts/b.tsx"},
				},
			},
		}},
	}

	w := entities.NewWorld()
	binder := &fakeScriptBinder{}
	spawned, err := sceneformat.SpawnEntitiesWith(doc, w, sceneformat.SpawnOptions{Scripts: binder})
	if err != nil {
		t.Fatalf("SpawnEntitiesWith: %v", err)
	}
	if len(spawned) != 2 {
		t.Fatalf("spawned = %d, want 2", len(spawned))
	}
	if want := []string{"world/a=scripts/a.ts", "world/b=scripts/b.tsx"}; !slices.Equal(binder.bound, want) {
		t.Fatalf("bound = %v, want %v", binder.bound, want)
	}

	// Failure on second script rolls back both entities and unbinds the first script.
	w2 := entities.NewWorld()
	failing := &fakeScriptBinder{failID: "b", failWith: errors.New("compile error")}
	if _, err := sceneformat.SpawnEntitiesWith(doc, w2, sceneformat.SpawnOptions{Scripts: failing}); err == nil {
		t.Fatal("expected SpawnEntitiesWith error")
	}
	if w2.Count() != 0 {
		t.Fatalf("world kept %d entities after script bind rollback, want 0", w2.Count())
	}
	if len(failing.unbound) != 1 {
		t.Fatalf("UnbindEntityScript called %d times, want 1", len(failing.unbound))
	}
}

func TestScriptInstancePoolBindFreeAndRollback(t *testing.T) {
	baseDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	prefab := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "enemy",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "body",
					Script: &sceneformat.ScriptDoc{Path: "scripts/enemy.ts", Props: map[string]any{"hp": 10}},
				},
				{
					ID:     "weapon",
					Script: &sceneformat.ScriptDoc{Path: "scripts/weapon.ts"},
				},
			},
		}},
	}

	w := entities.NewWorld()
	binder := &fakeScriptBinder{}
	pool, err := built.NewInstancePool(prefab, nil, sceneformat.InstanceOptions{
		Layer:   "world",
		World:   w,
		Scripts: binder,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}

	inst1, err := pool.Spawn(10, 20)
	if err != nil {
		t.Fatalf("pool.Spawn 1: %v", err)
	}
	if len(binder.bound) != 2 {
		t.Fatalf("bound = %v, want 2 entries", binder.bound)
	}

	if !pool.Free(inst1) {
		t.Fatal("pool.Free(inst1) = false, want true")
	}
	if len(binder.unbound) != 2 {
		t.Fatalf("unbound after Free = %d, want 2", len(binder.unbound))
	}

	// Re-spawning from the recycled slot rebinds both scripts cleanly.
	inst2, err := pool.Spawn(30, 40)
	if err != nil {
		t.Fatalf("pool.Spawn 2: %v", err)
	}
	if len(binder.bound) != 4 {
		t.Fatalf("bound after respawn = %d, want 4", len(binder.bound))
	}
	if !pool.Free(inst2) {
		t.Fatal("pool.Free(inst2) = false, want true")
	}

	// Script bind failure on second node rolls back entities and unbinds the first node.
	w2 := entities.NewWorld()
	failing := &fakeScriptBinder{failID: "enemy#1/weapon", failWith: errors.New("script boom")}
	pool2, err := built.NewInstancePool(prefab, nil, sceneformat.InstanceOptions{
		Layer:   "world",
		World:   w2,
		Scripts: failing,
	})
	if err != nil {
		t.Fatalf("NewInstancePool 2: %v", err)
	}
	if _, err := pool2.Spawn(0, 0); err == nil {
		t.Fatal("expected pool2.Spawn error on failing script")
	}
	if w2.Count() != 0 {
		t.Fatalf("world kept %d entities after pool rollback, want 0", w2.Count())
	}
	if len(failing.unbound) != 1 {
		t.Fatalf("UnbindEntityScript called %d times on rollback, want 1", len(failing.unbound))
	}
}

func TestScriptCloneDeepCopiesTypedSlices(t *testing.T) {
	flags := []bool{true, false}
	ids := []int64{10, 20}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "hero",
				Script: &sceneformat.ScriptDoc{
					Path: "scripts/hero.ts",
					Props: map[string]any{
						"flags": flags,
						"ids":   ids,
					},
				},
			}},
		}},
	}
	cloned := doc.Layers[0].Objects[0].Script.Clone()
	flags[0] = false
	ids[1] = 999
	if got := cloned.Props["flags"].([]bool); got[0] != true {
		t.Fatalf("cloned []bool aliased original: %v", got)
	}
	if got := cloned.Props["ids"].([]int64); got[1] != 20 {
		t.Fatalf("cloned []int64 aliased original: %v", got)
	}
}

func TestScriptComponentWholeFloatRoundTrip(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:  4,
		Inherits: "base.scene.yaml",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "a",
				Components: map[string]any{
					sceneformat.ScriptComponentName: map[string]any{
						"path": "scripts/a.ts",
						"props": map[string]any{
							"speed":  float64(3),
							"nested": map[string]any{"rate": float64(5)},
						},
					},
				},
			}},
		}},
		Overrides: map[string]sceneformat.ObjectOverride{
			"a": {
				Components: map[string]any{
					sceneformat.ScriptComponentName: map[string]any{
						"path": "scripts/a.ts",
						"props": map[string]any{
							"speed": float64(7),
						},
					},
				},
			},
		},
	}
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	comp := parsed.Layers[0].Objects[0].Components[sceneformat.ScriptComponentName].(map[string]any)
	props := comp["props"].(map[string]any)
	if _, ok := props["speed"].(float64); !ok {
		t.Fatalf("object components.script.props.speed decoded as %T (%v), want float64", props["speed"], props["speed"])
	}
	nested := props["nested"].(map[string]any)
	if _, ok := nested["rate"].(float64); !ok {
		t.Fatalf("object components.script.props.nested.rate decoded as %T (%v), want float64", nested["rate"], nested["rate"])
	}
	ovComp := parsed.Overrides["a"].Components[sceneformat.ScriptComponentName].(map[string]any)
	ovProps := ovComp["props"].(map[string]any)
	if _, ok := ovProps["speed"].(float64); !ok {
		t.Fatalf("override components.script.props.speed decoded as %T (%v), want float64", ovProps["speed"], ovProps["speed"])
	}
}

func TestSpawnConnectedWithBindsScripts(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "guard", Script: &sceneformat.ScriptDoc{Path: "scripts/guard.ts"}},
				{ID: "crate"},
			},
		}},
	}
	w := entities.NewWorld()
	binder := &fakeScriptBinder{}
	spawned, sig, err := sceneformat.SpawnConnectedWith(doc, w, sceneformat.SpawnOptions{Components: sceneformat.NewComponentRegistry(), Scripts: binder}, nil)
	if err != nil {
		t.Fatalf("SpawnConnectedWith: %v", err)
	}
	if sig == nil || len(spawned) != 2 {
		t.Fatalf("SpawnConnectedWith = (%d entities, signals %v), want 2 entities and signals", len(spawned), sig)
	}
	if want := []string{"world/guard=scripts/guard.ts"}; !slices.Equal(binder.bound, want) {
		t.Fatalf("bound = %v, want %v", binder.bound, want)
	}
}

func TestScriptStreamerBindsAndUnbindsStreamedObjects(t *testing.T) {
	atlas := makeStreamTestAtlas("tile")
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Partition: &sceneformat.Partition{
			CellSize:     100,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "director", X: 50, Y: 50, AlwaysLoaded: true, Script: &sceneformat.ScriptDoc{Path: "scripts/director.ts"}},
				{ID: "guard", X: 950, Y: 50, Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "tile"}, Script: &sceneformat.ScriptDoc{Path: "scripts/guard.ts"}},
			},
		}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{Source: "scenes/scripted.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	binder := &fakeScriptBinder{}
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:   res,
		Resolver: sceneformat.AtlasMap{"main": atlas},
		World:    entities.NewWorld(),
		Scripts:  binder,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if want := []string{"world/director=scripts/director.ts"}; !slices.Equal(binder.bound, want) {
		t.Fatalf("bound after NewStreamer = %v, want %v", binder.bound, want)
	}

	st.Update([]sceneformat.StreamingSource{{X: 950, Y: 50, Wait: true}})
	if st.Scene().Object("guard") == nil {
		t.Fatal("guard cell did not load")
	}
	if want := []string{"world/director=scripts/director.ts", "world/guard=scripts/guard.ts"}; !slices.Equal(binder.bound, want) {
		t.Fatalf("bound after cell load = %v, want %v", binder.bound, want)
	}

	st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50, Wait: true}})
	if st.Scene().Object("guard") != nil {
		t.Fatal("guard cell did not unload")
	}
	if len(binder.unbound) != 1 {
		t.Fatalf("UnbindEntityScript calls after cell unload = %d, want 1", len(binder.unbound))
	}
}
