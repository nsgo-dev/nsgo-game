package scenemodel_test

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type docMapResolver map[string]*gltf.Document

func (m docMapResolver) Model(path string) (*gltf.Document, error) {
	return m[path], nil
}

func makeTriMesh(name string) gltf.Mesh {
	return gltf.Mesh{
		Name: name,
		Primitives: []gltf.Primitive{{
			Mode: gltf.ModeTriangles,
			Positions: []math3d.Vec3{
				{X: 0, Y: 0, Z: 0},
				{X: 1, Y: 0, Z: 0},
				{X: 0, Y: 1, Z: 0},
			},
			Material: -1,
		}},
	}
}

func TestBuiltModelsExposesDocumentAndNodes(t *testing.T) {
	// Real Khronos fixture with rigid-node animation ("Wheels").
	khronosDir := filepath.Join("..", "gltf", "testdata", "khronos", "CesiumMilkTruck", "glTF")
	gltfBytes, err := os.ReadFile(filepath.Join(khronosDir, "CesiumMilkTruck.gltf"))
	if err != nil {
		t.Fatalf("read CesiumMilkTruck.gltf: %v", err)
	}
	binBytes, err := os.ReadFile(filepath.Join(khronosDir, "CesiumMilkTruck_data.bin"))
	if err != nil {
		t.Fatalf("read CesiumMilkTruck_data.bin: %v", err)
	}
	fsys := fstest.MapFS{
		"models/CesiumMilkTruck.gltf":     {Data: gltfBytes},
		"models/CesiumMilkTruck_data.bin": {Data: binBytes},
		"materials/flat.material.yaml":    {Data: []byte("type: material\nversion: 1\nbaseColor: \"#ffffff\"\nroughness: 1\n")},
	}
	assets := scenemodel.NewAssets(fsys)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "truck", Model: "models/CesiumMilkTruck.gltf", Material: "materials/flat.material.yaml"},
				{ID: "box", Mesh: "box"},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(doc, sc.Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if _, ok := built.Models["box"]; ok {
		t.Fatal("primitive object box should not be in Built.Models")
	}
	m := built.Models["truck"]
	if m == nil {
		t.Fatal("Built.Models[truck] is nil")
	}
	if m.Doc == nil {
		t.Fatal("Built.Models[truck].Doc is nil")
	}
	if len(m.Nodes) != len(m.Doc.Nodes) {
		t.Fatalf("len(Nodes) = %d, want %d", len(m.Nodes), len(m.Doc.Nodes))
	}
	if len(m.Doc.Animations) == 0 || m.Doc.Animations[0].Name != "Wheels" {
		t.Fatalf("unexpected animations on CesiumMilkTruck: %+v", m.Doc.Animations)
	}
	for _, ch := range m.Doc.Animations[0].Channels {
		ni := ch.TargetNode
		if m.Nodes[ni] == nil {
			t.Fatalf("animated glTF node %d (%q) is nil in Built.Models[truck].Nodes", ni, m.Doc.Nodes[ni].Name)
		}
		if m.Nodes[ni].Name != m.Doc.Nodes[ni].Name {
			t.Fatalf("Nodes[%d].Name = %q, want %q", ni, m.Nodes[ni].Name, m.Doc.Nodes[ni].Name)
		}
	}
}

func TestBuiltModelsSelectionAndConsumedLODs(t *testing.T) {
	// Node 0: Root (children: 1, 2, 3)
	// Node 1: Body_LOD0 (mesh 0)
	// Node 2: Body_LOD1 (mesh 0, consumed as LOD sibling of node 1)
	// Node 3: Arm (children: 4)
	// Node 4: Hand (mesh 0)
	// Node 5: UnusedInOtherScene (not in scene 0)
	gltfDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Meshes: []gltf.Mesh{makeTriMesh("Tri")},
		Nodes: []gltf.Node{
			{Name: "Root", Parent: -1, Children: []int{1, 2, 3}, Mesh: -1, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Body_LOD0", Parent: 0, Mesh: 0, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Body_LOD1", Parent: 0, Mesh: 0, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Arm", Parent: 0, Children: []int{4}, Mesh: -1, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Hand", Parent: 3, Mesh: 0, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Unused", Parent: -1, Mesh: 0, Skin: -1, Camera: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		},
	}

	resolver := docMapResolver{"models/bot.glb": gltfDoc}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "whole", Model: "models/bot.glb"},
				{ID: "armOnly", Model: "models/bot.glb", ModelNode: "Arm"},
				{ID: "meshOnly", Model: "models/bot.glb", ModelMesh: "Tri"},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(sceneDoc, sc.Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Whole model: Root(0), Body_LOD0(1), Arm(3), Hand(4) built; Body_LOD1(2) consumed; Unused(5) outside scene.
	whole := built.Models["whole"]
	if whole == nil || whole.Doc != gltfDoc {
		t.Fatalf("Built.Models[whole] = %+v", whole)
	}
	if len(whole.Nodes) != 6 {
		t.Fatalf("len(whole.Nodes) = %d, want 6", len(whole.Nodes))
	}
	for _, wantNonNil := range []int{0, 1, 3, 4} {
		if whole.Nodes[wantNonNil] == nil {
			t.Fatalf("whole.Nodes[%d] is nil, want non-nil", wantNonNil)
		}
	}
	for _, wantNil := range []int{2, 5} {
		if whole.Nodes[wantNil] != nil {
			t.Fatalf("whole.Nodes[%d] = %v, want nil", wantNil, whole.Nodes[wantNil])
		}
	}

	// modelNode: Arm(3) is drawn on the object's own node, so it maps to nil (animating it would overwrite the object's placement); Hand(4) maps to its child node; nodes 0, 1, 2, 5 outside the selection are nil.
	arm := built.Models["armOnly"]
	if arm == nil || arm.Doc != gltfDoc {
		t.Fatalf("Built.Models[armOnly] = %+v", arm)
	}
	if arm.Nodes[4] == nil || arm.Nodes[4].Name != "Hand" {
		t.Fatalf("armOnly.Nodes[4] = %v, want Hand child node", arm.Nodes[4])
	}
	for _, wantNil := range []int{0, 1, 2, 3, 5} {
		if arm.Nodes[wantNil] != nil {
			t.Fatalf("armOnly.Nodes[%d] = %v, want nil", wantNil, arm.Nodes[wantNil])
		}
	}

	// modelMesh: Doc exposed, no glTF nodes built.
	meshOnly := built.Models["meshOnly"]
	if meshOnly == nil || meshOnly.Doc != gltfDoc {
		t.Fatalf("Built.Models[meshOnly] = %+v", meshOnly)
	}
	for i, n := range meshOnly.Nodes {
		if n != nil {
			t.Fatalf("meshOnly.Nodes[%d] = %v, want nil", i, n)
		}
	}

	// BuildObject also populates Built.Models.
	objRoot := scene3d.NewNode("root")
	objBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{ID: "dyn", Model: "models/bot.glb"}, objRoot, resolver)
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	if objBuilt.Models["dyn"] == nil || objBuilt.Models["dyn"].Doc != gltfDoc || objBuilt.Models["dyn"].Nodes[3] == nil {
		t.Fatalf("BuildObject Built.Models[dyn] = %+v", objBuilt.Models["dyn"])
	}

	// BuildPrefab also populates Built.Models.
	prefabFS := fstest.MapFS{
		"prefabs/crate.scene.yaml": {Data: []byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        model: models/crate.glb\n")},
	}
	crateBytes, err := os.ReadFile(filepath.Join(projectDir, "models", "crate.glb"))
	if err != nil {
		t.Fatalf("read crate.glb: %v", err)
	}
	prefabFS["models/crate.glb"] = &fstest.MapFile{Data: crateBytes}
	prefabRoot := scene3d.NewNode("prefab")
	prefabBuilt, err := scenemodel.BuildPrefab("prefabs/crate.scene.yaml", prefabRoot, scenemodel.NewAssets(prefabFS))
	if err != nil {
		t.Fatalf("BuildPrefab: %v", err)
	}
	if prefabBuilt.Models["crate"] == nil || prefabBuilt.Models["crate"].Doc == nil {
		t.Fatalf("BuildPrefab Built.Models[crate] = %+v", prefabBuilt.Models["crate"])
	}
}
