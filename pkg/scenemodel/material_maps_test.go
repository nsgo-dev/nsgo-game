package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestBuildKeepsGLTFMaterialMaps gives the crate's Wood material every glTF PBR map and checks that Build carries each one and its scale or strength into the part's Material, sharing the decoded texture with the base color slot that names the same image and sampler.
func TestBuildKeepsGLTFMaterialMaps(t *testing.T) {
	doc, err := gltf.Load(crateGLB(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	wood := -1
	for i := range doc.Materials {
		if doc.Materials[i].Name == "Wood" {
			wood = i
		}
	}
	if wood < 0 {
		t.Fatal("crate fixture has no Wood material")
	}
	gm := &doc.Materials[wood]
	gm.MetallicRoughnessTexture = &gltf.TextureRef{TextureIndex: 0}
	gm.NormalTexture = &gltf.TextureRef{TextureIndex: 0, Scale: 0.5}
	gm.OcclusionTexture = &gltf.TextureRef{TextureIndex: 0, Strength: 0.25}
	gm.EmissiveTexture = &gltf.TextureRef{TextureIndex: 0}

	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	var m *scenemodel.Material
	for _, d := range built.Drawables {
		if d.Node.Name == "Crate" {
			m = &d.Parts[0].Material
		}
	}
	if m == nil {
		t.Fatalf("drawables = %+v, want one for the Crate node", built.Drawables)
	}
	base := m.BaseColorTexture
	if base == nil {
		t.Fatal("Wood lost its base color texture")
	}
	for name, tex := range map[string]*scenemodel.Texture{"metallic-roughness": m.MetallicRoughnessTexture, "normal": m.NormalTexture, "occlusion": m.OcclusionTexture, "emissive": m.EmissiveTexture} {
		if tex != base {
			t.Errorf("%s texture = %p, want the shared base color texture %p", name, tex, base)
		}
	}
	if m.NormalScale != 0.5 || m.OcclusionStrength != 0.25 {
		t.Errorf("NormalScale, OcclusionStrength = %v, %v; want 0.5, 0.25", m.NormalScale, m.OcclusionStrength)
	}

	gm.NormalTexture = &gltf.TextureRef{TextureIndex: len(doc.Textures)}
	if _, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}}); err == nil {
		t.Fatal("Build accepted a normal texture index out of range")
	}
}
