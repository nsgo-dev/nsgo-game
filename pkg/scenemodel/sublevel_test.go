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
