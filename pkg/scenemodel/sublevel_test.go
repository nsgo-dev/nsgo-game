package scenemodel_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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

// TestBuiltSubLevelSharesMeshMaterialIDsAndCountsWithoutLeaking loads and unloads a sub-level whose objects repeat the root scene's box and default material and add a sphere and a material file of their own: the sub-level shares the root's IDs for the same geometry and material, as Part.MeshID and Part.MaterialID promise, and gets fresh ones for the rest. The IDs and counts stay the same over every reload, since an unloaded object's IDs stay reserved rather than going to other geometry a Renderer may have cached under them.
func TestBuiltSubLevelSharesMeshMaterialIDsAndCountsWithoutLeaking(t *testing.T) {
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
        material: materials/red.material.yaml
        x: 4
`)},
		"materials/red.material.yaml": {Data: []byte("type: material\nversion: 1\nname: red\nbaseColor: \"#ff0000\"\n")},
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
	if built.Meshes != 1 || built.Materials != 1 {
		t.Fatalf("initial counts = (%d, %d), want (1, 1)", built.Meshes, built.Materials)
	}
	part := func(id string) scenemodel.Part {
		t.Helper()
		for _, d := range built.Drawables {
			if d.Object == id {
				if len(d.Parts) != 1 {
					t.Fatalf("%q has %d parts, want 1", id, len(d.Parts))
				}
				return d.Parts[0]
			}
		}
		t.Fatalf("no drawable for %q", id)
		return scenemodel.Part{}
	}
	base := part("base_box")

	var firstA, firstB scenemodel.Part
	for cycle := range 3 {
		if err := built.SetDataLayer("extra", sceneformat.DataLayerActive); err != nil {
			t.Fatalf("cycle %d load: %v", cycle, err)
		}
		// No MeshID or MaterialID may name two different meshes or materials across the root scene and the sub-level.
		meshOf := make(map[uint32]*math3d.Vec3)
		matOf := make(map[uint32]math3d.Vec4)
		for _, d := range built.Drawables {
			for _, p := range d.Parts {
				if int(p.MeshID) >= built.Meshes || int(p.MaterialID) >= built.Materials {
					t.Fatalf("cycle %d: %q IDs (%d, %d) out of range for counts (%d, %d)", cycle, d.Object, p.MeshID, p.MaterialID, built.Meshes, built.Materials)
				}
				geom := &p.Mesh.Positions[0]
				if prev, ok := meshOf[p.MeshID]; ok && prev != geom {
					t.Fatalf("cycle %d: MeshID %d names two meshes, one of them %q's", cycle, p.MeshID, d.Object)
				}
				meshOf[p.MeshID] = geom
				if prev, ok := matOf[p.MaterialID]; ok && prev != p.Material.BaseColor {
					t.Fatalf("cycle %d: MaterialID %d names two materials, one of them %q's", cycle, p.MaterialID, d.Object)
				}
				matOf[p.MaterialID] = p.Material.BaseColor
			}
		}
		if built.Meshes != 2 || built.Materials != 2 || len(meshOf) != 2 || len(matOf) != 2 {
			t.Fatalf("cycle %d loaded: counts (%d, %d), distinct IDs (%d, %d), want 2 of each", cycle, built.Meshes, built.Materials, len(meshOf), len(matOf))
		}
		a, b := part("crate_a"), part("crate_b")
		if a.MeshID != base.MeshID || a.MaterialID != base.MaterialID {
			t.Fatalf("cycle %d: crate_a IDs (%d, %d), want base_box's (%d, %d) for the same box and default material", cycle, a.MeshID, a.MaterialID, base.MeshID, base.MaterialID)
		}
		if b.MeshID == base.MeshID || b.MaterialID == base.MaterialID {
			t.Fatalf("cycle %d: crate_b IDs (%d, %d) reuse base_box's (%d, %d) for a different mesh and material", cycle, b.MeshID, b.MaterialID, base.MeshID, base.MaterialID)
		}
		if cycle == 0 {
			firstA, firstB = a, b
		} else if a.MeshID != firstA.MeshID || a.MaterialID != firstA.MaterialID || b.MeshID != firstB.MeshID || b.MaterialID != firstB.MaterialID {
			t.Fatalf("cycle %d: reloaded IDs crate_a (%d, %d) crate_b (%d, %d), want the first load's (%d, %d) (%d, %d)", cycle, a.MeshID, a.MaterialID, b.MeshID, b.MaterialID, firstA.MeshID, firstA.MaterialID, firstB.MeshID, firstB.MaterialID)
		}
		if err := built.SetDataLayer("extra", sceneformat.DataLayerUnloaded); err != nil {
			t.Fatalf("cycle %d unload: %v", cycle, err)
		}
		if built.Meshes != 2 || built.Materials != 2 {
			t.Fatalf("cycle %d after unload: counts = (%d, %d), want the reserved (2, 2)", cycle, built.Meshes, built.Materials)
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
