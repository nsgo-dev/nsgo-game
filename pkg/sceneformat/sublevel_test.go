package sceneformat_test

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestDataLayerSubLevelRoundTripAndValidation(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Courtyard
dataLayers:
  - name: geo
    file: levels/courtyard_geo.scene.yaml
  - name: lighting
    state: unloaded
    file: levels/courtyard_lighting.layer.yaml
  - name: editor_notes
    editorOnly: true
    file: levels/courtyard_notes.layer.yaml
layers:
  - name: main
    objects:
      - id: player
        x: 10
        y: 20
connections:
  - from: lever
    event: pulled
    to: door
    handler: open
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !doc.RefersToScenes() {
		t.Fatal("RefersToScenes = false, want true for scene with file-backed data layers")
	}
	if len(doc.DataLayers) != 3 || doc.DataLayers[0].File != "levels/courtyard_geo.scene.yaml" || doc.DataLayers[1].File != "levels/courtyard_lighting.layer.yaml" || !doc.DataLayers[2].EditorOnly {
		t.Fatalf("parsed DataLayers = %+v", doc.DataLayers)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reparsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	encoded2, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Fatalf("round-trip mismatch:\n--- first ---\n%s\n--- second ---\n%s", encoded, encoded2)
	}

	// Unknown field in dataLayers must be rejected.
	badUnknown := strings.Replace(raw, "    file: levels/courtyard_geo.scene.yaml", "    file: levels/courtyard_geo.scene.yaml\n    extraBogus: true", 1)
	if _, err := sceneformat.Parse([]byte(badUnknown)); err == nil {
		t.Fatal("expected unknown field in DataLayerDoc to fail Parse")
	}

	// Invalid file path (parent traversal) must be rejected.
	badPath := strings.Replace(raw, "levels/courtyard_geo.scene.yaml", "../escape.scene.yaml", 1)
	if _, err := sceneformat.Parse([]byte(badPath)); err == nil {
		t.Fatal("expected invalid sub-level file path to fail Parse")
	}

	// Duplicate file referenced by two data layers in the same scene must be rejected.
	badDupFile := strings.Replace(raw, "levels/courtyard_lighting.layer.yaml", "levels/courtyard_geo.scene.yaml", 1)
	if _, err := sceneformat.Parse([]byte(badDupFile)); err == nil {
		t.Fatal("expected duplicate sub-level file across two data layers to fail Parse")
	}
}

func TestResolveSubLevelsSharedWorldSpaceAndCrossConnections(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/root.scene.yaml": {Data: []byte(`version: 4
name: Dungeon
dataLayers:
  - name: geo
    file: levels/geo.scene.yaml
  - name: gameplay
    file: levels/gameplay.layer.yaml
  - name: lighting
    state: unloaded
    file: levels/lighting.layer.yaml
layers:
  - name: main
    objects:
      - id: player
        x: 0
        y: 0
connections:
  - from: lever
    event: pulled
    to: door
    handler: open
  - from: player
    event: stepped
    to: torch_1
    handler: ignite
`)},
		"levels/geo.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: door
        x: 100
        y: 50
        components:
          door:
            open: false
`)},
		"levels/gameplay.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: lever
        x: 40
        y: 50
        components:
          lever:
            target: door
`)},
		"levels/lighting.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: lights
    objects:
      - id: torch_1
        x: 80
        y: 20
        components:
          torch: {}
`)},
	}

	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "open", Kind: sceneformat.FieldBool, Default: false},
		},
		Handlers: []sceneformat.Handler{{Name: "open"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "lever",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
		},
		Events: []sceneformat.Event{{Name: "pulled"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name:     "torch",
		Handlers: []sceneformat.Handler{{Name: "ignite"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "hero",
		Events: []sceneformat.Event{{Name: "stepped"}},
	}); err != nil {
		t.Fatal(err)
	}

	rootDoc, err := sceneformat.Parse(fsys["levels/root.scene.yaml"].Data)
	if err != nil {
		t.Fatalf("Parse root: %v", err)
	}
	rootDoc.Layers[0].Objects[0].Components = map[string]any{"hero": map[string]any{}}

	resolved, err := sceneformat.ResolveWith(rootDoc, sceneformat.FSScenes{FS: fsys}, sceneformat.ResolveOptions{Components: reg})
	if err != nil {
		t.Fatalf("ResolveWith: %v", err)
	}
	if resolved.RefersToScenes() {
		t.Fatal("resolved scene must not still refer to external scenes")
	}

	// Verify objects exist in shared world space WITHOUT ID prefixing and carry their sub-level dataLayer.
	byID := map[string]*sceneformat.ObjectDoc{}
	layerOf := map[string]string{}
	for li := range resolved.Layers {
		l := &resolved.Layers[li]
		sceneformat.WalkObjects(l.Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			layerOf[o.ID] = l.Name
			return true
		})
	}
	for _, want := range []struct {
		id, layer, dl string
	}{
		{"player", "main", ""},
		{"door", "main", "geo"},
		{"lever", "main", "gameplay"},
		{"torch_1", "lights", "lighting"},
	} {
		o := byID[want.id]
		if o == nil {
			t.Fatalf("missing composed object %q; got %v", want.id, byID)
		}
		if layerOf[want.id] != want.layer {
			t.Errorf("object %q layer = %q, want %q", want.id, layerOf[want.id], want.layer)
		}
		if want.dl == "" {
			if len(o.DataLayers) != 0 {
				t.Errorf("persistent object %q DataLayers = %v, want empty", want.id, o.DataLayers)
			}
		} else if len(o.DataLayers) != 1 || o.DataLayers[0] != want.dl {
			t.Errorf("object %q DataLayers = %v, want [%q]", want.id, o.DataLayers, want.dl)
		}
	}

	// Validate cross-sublevel connections bind cleanly on the resolved scene.
	if err := sceneformat.ValidateConnections(resolved, reg); err != nil {
		t.Fatalf("ValidateConnections: %v", err)
	}
}

func TestResolveSubLevelsRejectsDuplicatesAndCycles(t *testing.T) {
	t.Run("duplicate_id_across_sublevels", func(t *testing.T) {
		fsys := fstest.MapFS{
			"levels/a.scene.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: crate_1\n")},
			"levels/b.scene.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: crate_1\n")},
		}
		root := &sceneformat.SceneDoc{
			Version: 4,
			DataLayers: []sceneformat.DataLayerDoc{
				{Name: "a", File: "levels/a.scene.yaml"},
				{Name: "b", File: "levels/b.scene.yaml"},
			},
		}
		_, err := sceneformat.Resolve(root, sceneformat.FSScenes{FS: fsys})
		if err == nil || !strings.Contains(err.Error(), "duplicate object id") {
			t.Fatalf("Resolve err = %v, want duplicate object id error", err)
		}
	})

	t.Run("duplicate_id_with_persistent_root", func(t *testing.T) {
		fsys := fstest.MapFS{
			"levels/a.scene.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: player\n")},
		}
		root := &sceneformat.SceneDoc{
			Version:    4,
			DataLayers: []sceneformat.DataLayerDoc{{Name: "a", File: "levels/a.scene.yaml"}},
			Layers:     []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "player"}}}},
		}
		_, err := sceneformat.Resolve(root, sceneformat.FSScenes{FS: fsys})
		if err == nil || !strings.Contains(err.Error(), "duplicate object id") {
			t.Fatalf("Resolve err = %v, want duplicate object id error", err)
		}
	})

	t.Run("cross_sublevel_cycle", func(t *testing.T) {
		fsys := fstest.MapFS{
			"levels/a.scene.yaml": {Data: []byte("version: 4\ndataLayers:\n  - name: b\n    file: levels/b.scene.yaml\n")},
			"levels/b.scene.yaml": {Data: []byte("version: 4\ndataLayers:\n  - name: a\n    file: levels/a.scene.yaml\n")},
		}
		root := &sceneformat.SceneDoc{
			Version:    4,
			DataLayers: []sceneformat.DataLayerDoc{{Name: "a", File: "levels/a.scene.yaml"}},
		}
		_, err := sceneformat.Resolve(root, sceneformat.FSScenes{FS: fsys})
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("Resolve err = %v, want scene cycle error", err)
		}
	})
}

func TestBuildSetDataLayerPartitionAndStreamerWithSubLevels(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/geo.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: wall
        x: 50
        y: 50
`)},
		"levels/quest.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: chest
        x: 80
        y: 50
        components:
          chest: {}
`)},
		"levels/notes.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: designer_note
        x: 10
        y: 10
`)},
	}

	root := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "World",
		Partition: &sceneformat.Partition{
			CellSize:     256,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "geo", File: "levels/geo.scene.yaml"},
			{Name: "quest", State: sceneformat.DataLayerUnloaded, File: "levels/quest.layer.yaml"},
			{Name: "notes", EditorOnly: true, File: "levels/notes.layer.yaml"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:           "player",
						AlwaysLoaded: true,
						X:            0,
						Y:            0,
						Components:   map[string]any{"hero": map[string]any{}},
					},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "player", Event: "interact", To: "chest", Handler: "open"},
		},
	}

	// 1. Standalone Build + SetDataLayer + cross-sublevel connection activation.
	reg := sceneformat.NewComponentRegistry()
	opened := 0
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "hero",
		Events: []sceneformat.Event{{Name: "interact"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(sceneformat.ComponentType{
		Name: "chest",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(sceneformat.Call) { opened++ },
		}},
	}); err != nil {
		t.Fatal(err)
	}

	resolver := sceneformat.FSAssets{FS: fsys}
	built, err := sceneformat.Build(root, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Objects["wall"] == nil {
		t.Fatal("active sub-level object wall missing after Build")
	}
	if built.Objects["chest"] != nil {
		t.Fatal("unloaded sub-level object chest should not be instanced at Build")
	}
	sig, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect on BuiltScene with initially unloaded sub-level: %v", err)
	}
	built.Signals = sig

	if err := built.SetDataLayer("quest", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	if built.Objects["chest"] == nil || built.Objects["chest"].Active() {
		t.Fatalf("chest should be instanced and inactive when loaded: %v", built.Objects["chest"])
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if !built.Objects["chest"].Active() {
		t.Fatal("chest should be active")
	}
	sig.Emit("player", "interact", nil)
	if opened != 1 {
		t.Fatalf("cross-sublevel connection handler calls = %d, want 1", opened)
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatalf("SetDataLayer(unloaded): %v", err)
	}
	if built.Objects["chest"] != nil {
		t.Fatal("chest should be removed when unloaded")
	}

	// 1b. Calling SetDataLayer(active) before Connect must still bind the
	// cross-sublevel connection via built.Doc.Connections.
	openedBefore := 0
	regBefore := sceneformat.NewComponentRegistry()
	if err := regBefore.Register(sceneformat.ComponentType{
		Name:   "hero",
		Events: []sceneformat.Event{{Name: "interact"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := regBefore.Register(sceneformat.ComponentType{
		Name: "chest",
		Handlers: []sceneformat.Handler{{
			Name: "open",
			Func: func(sceneformat.Call) { openedBefore++ },
		}},
	}); err != nil {
		t.Fatal(err)
	}
	builtBefore, err := sceneformat.Build(root, resolver)
	if err != nil {
		t.Fatalf("Build (SetDataLayer before Connect): %v", err)
	}
	if err := builtBefore.SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active) before Connect: %v", err)
	}
	sigBefore, err := sceneformat.Connect(builtBefore.Doc, regBefore, builtBefore)
	if err != nil {
		t.Fatalf("Connect after SetDataLayer(active): %v", err)
	}
	sigBefore.Emit("player", "interact", nil)
	if openedBefore != 1 {
		t.Fatalf("cross-sublevel handler calls when SetDataLayer ran before Connect = %d, want 1", openedBefore)
	}

	// 2. PartitionScene skips editorOnly sub-level cleanly and preserves runtime sub-levels.
	partRes, err := sceneformat.PartitionScene(root, sceneformat.PartitionOptions{
		Source: "levels/root.scene.yaml",
		Scenes: sceneformat.FSScenes{FS: fsys},
	})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if _, hasNote := partRes.Assignments["designer_note"]; hasNote {
		t.Fatal("editorOnly sub-level object designer_note must be excluded by PartitionScene")
	}
	for _, dl := range partRes.Manifest.DataLayers {
		if dl.Name == "notes" {
			t.Fatal("editorOnly sub-level notes must be excluded from PartitionManifest.DataLayers")
		}
		if dl.File != "" {
			t.Errorf("partitioned DataLayer %q should have empty File, got %q", dl.Name, dl.File)
		}
	}

	// 3. Streamer loads cells and toggles file-backed sub-levels via SetDataLayer.
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		Result:     partRes,
		Resolver:   resolver,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("NewStreamer: %v", err)
	}
	defer st.Close()

	st.Update([]sceneformat.StreamingSource{{X: 50, Y: 50}})
	if st.Scene().Objects["wall"] == nil {
		t.Fatal("streamer did not load wall from geo sub-level cell")
	}
	if st.Scene().Objects["chest"] != nil {
		t.Fatal("unloaded quest sub-level object chest should not spawn before SetDataLayer")
	}
	if err := st.SetDataLayer("quest", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("Streamer.SetDataLayer(active): %v", err)
	}
	if st.Scene().Objects["chest"] == nil || !st.Scene().Objects["chest"].Active() {
		t.Fatal("streamer did not activate chest from quest sub-level")
	}
	if err := st.SetDataLayer("quest", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatalf("Streamer.SetDataLayer(unloaded): %v", err)
	}
	if st.Scene().Objects["chest"] != nil {
		t.Fatal("streamer did not unload chest")
	}
}
