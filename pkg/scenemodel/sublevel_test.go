package scenemodel_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBuiltSetDataLayerSubLevelLifecycle(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/geo.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        x: 0
        y: 0
        posZ: 0
`)},
		"levels/lighting.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp_mesh
        mesh: sphere
        x: 3
        y: 2
        posZ: 0
      - id: key_light
        x: 3
        y: 4
        posZ: 0
        light:
          kind: point
          color: "#ffeecc"
          intensity: 4
          range: 12
`)},
	}

	rootDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Hall",
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "geo", File: "levels/geo.scene.yaml"},
			{Name: "lighting", State: sceneformat.DataLayerUnloaded, File: "levels/lighting.layer.yaml"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero", Mesh: sceneformat.MeshCapsule, X: 0, Y: 1, PosZ: 0},
				},
			},
		},
	}

	rootNode := scene3d.NewNode("root")
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.BuildWith(rootDoc, rootNode, assets, scenemodel.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}

	// Persistent hero + active geo sub-level floor are present; unloaded lighting sub-level is absent.
	if built.Objects["hero"] == nil || built.Objects["floor"] == nil {
		t.Fatalf("expected hero and floor in Built.Objects, got %v", built.Objects)
	}
	if built.Objects["lamp_mesh"] != nil || built.Objects["key_light"] != nil {
		t.Fatal("unloaded lighting sub-level objects must not be built initially")
	}
	if len(built.Lights) != 0 {
		t.Fatalf("len(built.Lights) = %d, want 0 while lighting sub-level is unloaded", len(built.Lights))
	}

	// Transition lighting -> loaded: instanced in Built.Objects with Enabled=false.
	if err := built.SetDataLayer("lighting", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	lampNode := built.Objects["lamp_mesh"]
	if lampNode == nil {
		t.Fatal("lamp_mesh not instanced after SetDataLayer(loaded)")
	}
	if lampNode.Enabled {
		t.Fatalf("loaded lamp_mesh should have Enabled=false, got Enabled=%v", lampNode.Enabled)
	}
	if len(built.Lights) != 1 {
		t.Fatalf("len(built.Lights) = %d, want 1 after loading lighting sub-level", len(built.Lights))
	}

	// Transition lighting -> active: Visible=true & Enabled=true.
	if err := built.SetDataLayer("lighting", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if !lampNode.Visible || !lampNode.Enabled {
		t.Fatalf("active lamp_mesh should have Visible=true Enabled=true, got Visible=%v Enabled=%v", lampNode.Visible, lampNode.Enabled)
	}
	if built.EffectiveDataLayerState("lighting") != sceneformat.DataLayerActive {
		t.Fatalf("EffectiveDataLayerState = %q, want active", built.EffectiveDataLayerState("lighting"))
	}

	// Transition lighting -> unloaded: detached from scene3d tree and removed from Built collections.
	if err := built.SetDataLayer("lighting", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatalf("SetDataLayer(unloaded): %v", err)
	}
	if built.Objects["lamp_mesh"] != nil || built.Objects["key_light"] != nil {
		t.Fatal("lighting sub-level objects still present after unload")
	}
	if len(built.Lights) != 0 {
		t.Fatalf("len(built.Lights) = %d, want 0 after unload", len(built.Lights))
	}
	if lampNode.Parent() != nil {
		t.Fatal("unloaded lamp_mesh node still attached to parent")
	}
	if built.Objects["floor"] == nil || built.Objects["hero"] == nil {
		t.Fatal("unloading lighting must not affect geo or persistent root objects")
	}

	// Reloading lighting restores objects cleanly.
	if err := built.SetDataLayer("lighting", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active reload): %v", err)
	}
	if built.Objects["lamp_mesh"] == nil || !built.Objects["lamp_mesh"].Visible || len(built.Lights) != 1 {
		t.Fatalf("reloaded lighting sub-level invalid: node=%v lights=%d", built.Objects["lamp_mesh"], len(built.Lights))
	}

	// Unknown layer or invalid state returns an error.
	if err := built.SetDataLayer("nope", sceneformat.DataLayerActive); err == nil {
		t.Fatal("expected error for unknown data layer")
	}
	if err := built.SetDataLayer("lighting", sceneformat.DataLayerState("bogus")); err == nil {
		t.Fatal("expected error for invalid data layer state")
	}
}

func TestBuiltSetDataLayerParentInheritance(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "quest", State: sceneformat.DataLayerActive},
			{Name: "quest_props", Parent: "quest", State: sceneformat.DataLayerActive},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "prop", Mesh: sceneformat.MeshBox, DataLayers: []string{"quest_props"}},
				},
			},
		},
	}

	rootNode := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, rootNode, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Objects["prop"] == nil || !built.Objects["prop"].Visible {
		t.Fatal("prop should be active initially")
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(quest=loaded): %v", err)
	}
	if built.EffectiveDataLayerState("quest_props") != sceneformat.DataLayerLoaded {
		t.Fatalf("child effective state = %q, want loaded", built.EffectiveDataLayerState("quest_props"))
	}
	if built.Objects["prop"].Enabled {
		t.Fatal("child prop should be disabled when parent data layer is loaded")
	}
	if err := built.SetDataLayer("quest", sceneformat.DataLayerUnloaded); err != nil {
		t.Fatalf("SetDataLayer(quest=unloaded): %v", err)
	}
	if built.Objects["prop"] != nil {
		t.Fatal("child prop should be unloaded when parent data layer is unloaded")
	}
}

func TestBuiltSubLevelRemapsMeshMaterialIDsAndCountsWithoutLeaking(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/extra.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: crate_a
        mesh: box
        x: 2
      - id: crate_b
        mesh: sphere
        x: 4
`)},
	}
	rootDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "extra", State: sceneformat.DataLayerUnloaded, File: "levels/extra.layer.yaml"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "base_box", Mesh: sceneformat.MeshBox},
				},
			},
		},
	}

	built, err := scenemodel.BuildWith(rootDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	baseMeshes, baseMats := built.Meshes, built.Materials
	if baseMeshes != 1 || baseMats != 1 {
		t.Fatalf("initial counts = (%d, %d), want (1, 1)", baseMeshes, baseMats)
	}

	for cycle := range 3 {
		if err := built.SetDataLayer("extra", sceneformat.DataLayerActive); err != nil {
			t.Fatalf("cycle %d load: %v", cycle, err)
		}
		seenMesh := make(map[uint32]string)
		seenMat := make(map[uint32]string)
		for _, d := range built.Drawables {
			for _, p := range d.Parts {
				if prev, dup := seenMesh[p.MeshID]; dup && prev != d.Object {
					t.Fatalf("cycle %d: MeshID %d collided between %q and %q", cycle, p.MeshID, prev, d.Object)
				}
				seenMesh[p.MeshID] = d.Object
				if prev, dup := seenMat[p.MaterialID]; dup && prev != d.Object {
					t.Fatalf("cycle %d: MaterialID %d collided between %q and %q", cycle, p.MaterialID, prev, d.Object)
				}
				seenMat[p.MaterialID] = d.Object
			}
		}
		if built.Meshes != len(seenMesh) || built.Materials != len(seenMat) {
			t.Fatalf("cycle %d: counts (%d,%d) != distinct (%d,%d)", cycle, built.Meshes, built.Materials, len(seenMesh), len(seenMat))
		}
		if err := built.SetDataLayer("extra", sceneformat.DataLayerUnloaded); err != nil {
			t.Fatalf("cycle %d unload: %v", cycle, err)
		}
		if built.Meshes != baseMeshes || built.Materials != baseMats {
			t.Fatalf("cycle %d after unload: counts = (%d, %d), want (%d, %d)", cycle, built.Meshes, built.Materials, baseMeshes, baseMats)
		}
	}
}

func TestBuiltWithCombinesFileDataLayerWithInheritsAndObjectScene(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/base.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: base_floor
        mesh: box
`)},
		"prefabs/pillar.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: shaft
        mesh: cylinder
`)},
		"levels/decor.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lantern
        mesh: sphere
`)},
	}
	rootDoc := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "levels/base.scene.yaml",
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "decor", State: sceneformat.DataLayerActive, File: "levels/decor.layer.yaml"},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "pillar_1", Scene: "prefabs/pillar.scene.yaml"},
				},
			},
		},
	}
	built, err := scenemodel.BuildWith(rootDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildWith combined Inherits + ObjectDoc.Scene + DataLayer.File: %v", err)
	}
	for _, id := range []string{"base_floor", "pillar_1/shaft", "lantern"} {
		if built.Objects[id] == nil {
			t.Fatalf("expected %q in Built.Objects", id)
		}
	}
}

func TestBuiltSetDataLayerRestoresStateOnReconcileError(t *testing.T) {
	fsys := fstest.MapFS{
		"levels/broken.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: bad_model
        model: models/does_not_exist.glb
`)},
	}
	rootDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "broken", State: sceneformat.DataLayerUnloaded, File: "levels/broken.layer.yaml"},
		},
		Layers: []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := scenemodel.BuildWith(rootDoc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if err := built.SetDataLayer("broken", sceneformat.DataLayerActive); err == nil {
		t.Fatal("expected error loading missing model in sub-level")
	}
	if got := built.DataLayerState("broken"); got != sceneformat.DataLayerUnloaded {
		t.Fatalf("DataLayerState after failed SetDataLayer = %q, want unloaded", got)
	}
	// Retry must not hit the early-return no-op.
	if err := built.SetDataLayer("broken", sceneformat.DataLayerActive); err == nil {
		t.Fatal("expected retry SetDataLayer to return error again")
	}
	if err := built.ApplyDataLayerStates(map[string]sceneformat.DataLayerState{"broken": sceneformat.DataLayerActive}); err == nil {
		t.Fatal("expected ApplyDataLayerStates to return error")
	}
	if got := built.DataLayerState("broken"); got != sceneformat.DataLayerUnloaded {
		t.Fatalf("DataLayerState after failed ApplyDataLayerStates = %q, want unloaded", got)
	}
}
