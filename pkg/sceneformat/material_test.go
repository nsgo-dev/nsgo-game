package sceneformat_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// materialResolver resolves atlases from a map and materials from a shared resource.Library.
type materialResolver struct {
	sceneformat.AtlasMap
	*resource.Library
}

const stoneMaterialV1 = "type: material\nversion: 1\nopacity: 0.5\n"

const stoneMaterialV2 = "type: material\nversion: 1\nopacity: 0.25\nblend: multiply\n"

func sceneUsingMaterial(name, objectID string, alpha float32) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    name,
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:       objectID,
				Alpha:    sceneformat.Float32(alpha),
				Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
				Material: "materials/stone.material.yaml",
			}},
		}},
	}
}

func TestMaterialFileSharedByTwoScenesChangesBothWhenEdited(t *testing.T) {
	lib := resource.NewLibrary(fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(stoneMaterialV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}

	cave, err := sceneformat.Build(sceneUsingMaterial("Cave", "cave_wall", 1), resolver)
	if err != nil {
		t.Fatalf("Build cave: %v", err)
	}
	keep, err := sceneformat.Build(sceneUsingMaterial("Keep", "keep_wall", 0.8), resolver)
	if err != nil {
		t.Fatalf("Build keep: %v", err)
	}
	caveWall, keepWall := cave.Object("cave_wall"), keep.Object("keep_wall")
	if caveWall.Material == nil || caveWall.Material != keepWall.Material {
		t.Fatal("the two scenes do not share one material value")
	}
	if caveWall.Sprite.Alpha != 0.5 || keepWall.Sprite.Alpha != 0.4 {
		t.Fatalf("alpha before the edit = %v, %v; want 0.5, 0.4", caveWall.Sprite.Alpha, keepWall.Sprite.Alpha)
	}

	if loaded, err := lib.Reload("materials/stone.material.yaml", []byte(stoneMaterialV2)); !loaded || err != nil {
		t.Fatalf("Reload = %v, %v", loaded, err)
	}
	cave.SyncMaterials()
	keep.SyncMaterials()
	if caveWall.Sprite.Alpha != 0.25 || keepWall.Sprite.Alpha != 0.2 {
		t.Fatalf("alpha after the edit = %v, %v; want 0.25, 0.2", caveWall.Sprite.Alpha, keepWall.Sprite.Alpha)
	}
	if caveWall.Sprite.Blend != core.CompositeMultiply || keepWall.Sprite.Blend != core.CompositeMultiply {
		t.Fatalf("blend after the edit = %v, %v; want multiply", caveWall.Sprite.Blend, keepWall.Sprite.Blend)
	}
}

func TestMaterialReferenceValidationAndResolution(t *testing.T) {
	doc := sceneUsingMaterial("Cave", "wall", 1)
	doc.Layers[0].Objects[0].Material = "../stone.material.yaml"
	if _, err := sceneformat.Encode(doc); err == nil || !strings.Contains(err.Error(), "material") {
		t.Fatalf("Encode accepted a material path outside the project: %v", err)
	}

	doc = sceneUsingMaterial("Cave", "wall", 1)
	if _, err := sceneformat.Build(doc, caveResolver); err == nil || !strings.Contains(err.Error(), "MaterialResolver") {
		t.Fatalf("Build without a MaterialResolver: %v", err)
	}
	lib := resource.NewLibrary(fstest.MapFS{})
	if _, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib}); err == nil || !strings.Contains(err.Error(), "stone.material.yaml") {
		t.Fatalf("Build with a missing material file: %v", err)
	}

	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "material: materials/stone.material.yaml\n") {
		t.Fatalf("Encode did not write the material reference:\n%s", raw)
	}
	back, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Encode(back)
	if err != nil || string(again) != string(raw) {
		t.Fatalf("material reference did not round-trip: %v\n%s", err, again)
	}
}

func TestMaterialOnNestedChildMultipliesItsWorldAlpha(t *testing.T) {
	lib := resource.NewLibrary(fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(stoneMaterialV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := sceneUsingMaterial("Cave", "wall", 0.8)
	wall := &doc.Layers[0].Objects[0]
	wall.Children = []sceneformat.ObjectDoc{{
		ID:       "moss",
		Alpha:    sceneformat.Float32(0.5),
		Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
		Material: "materials/stone.material.yaml",
	}}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	moss := built.Object("moss")
	if moss.Material == nil || moss.Material != built.Object("wall").Material {
		t.Fatal("the nested child does not share its material with its parent")
	}
	// 0.8 (wall) * 0.5 (moss) * 0.5 (material opacity).
	if !near(moss.Sprite.Alpha, 0.2) {
		t.Fatalf("moss alpha = %v, want 0.2", moss.Sprite.Alpha)
	}
	if loaded, err := lib.Reload("materials/stone.material.yaml", []byte(stoneMaterialV2)); !loaded || err != nil {
		t.Fatalf("Reload = %v, %v", loaded, err)
	}
	built.SyncMaterials()
	if !near(moss.Sprite.Alpha, 0.1) || moss.Sprite.Blend != core.CompositeMultiply {
		t.Fatalf("moss after the edit = alpha %v blend %v, want 0.1 multiply", moss.Sprite.Alpha, moss.Sprite.Blend)
	}
}

func TestLocalMaterialRoundTripValidationAndOverride(t *testing.T) {
	doc := sceneUsingMaterial("Cave", "enemy", 1)
	doc.Layers[0].Objects[0].LocalMaterial = true

	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !strings.Contains(string(raw), "localMaterial: true\n") {
		t.Fatalf("Encode omitted localMaterial:\n%s", raw)
	}
	back, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	again, err := sceneformat.Encode(back)
	if err != nil || string(again) != string(raw) {
		t.Fatalf("round-trip mismatch: %v\n%s", err, again)
	}

	// localMaterial without material is refused.
	bad := sceneUsingMaterial("Cave", "enemy", 1)
	bad.Layers[0].Objects[0].Material = ""
	bad.Layers[0].Objects[0].LocalMaterial = true
	if err := sceneformat.Validate(bad); err == nil || !strings.Contains(err.Error(), "localMaterial") {
		t.Fatalf("Validate accepted localMaterial without material: %v", err)
	}

	// ObjectOverride.LocalMaterial resolves on instanced scenes.
	prefab := sceneUsingMaterial("Enemy", "body", 1)
	prefabRaw, err := sceneformat.Encode(prefab)
	if err != nil {
		t.Fatalf("Encode prefab: %v", err)
	}
	trueVal := true
	falseVal := false
	level := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Level",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:        "enemy_local",
					Scene:     "prefabs/enemy.scene.yaml",
					Overrides: map[string]sceneformat.ObjectOverride{"body": {LocalMaterial: &trueVal}},
				},
				{
					ID:        "enemy_shared",
					Scene:     "prefabs/enemy.scene.yaml",
					Overrides: map[string]sceneformat.ObjectOverride{"body": {LocalMaterial: &falseVal}},
				},
			},
		}},
	}
	scenes := mapScenes{"prefabs/enemy.scene.yaml": string(prefabRaw)}
	resolved, err := sceneformat.Resolve(level, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	localBody := resolved.Layers[0].Objects[0].Children[0]
	sharedBody := resolved.Layers[0].Objects[1].Children[0]
	if !localBody.LocalMaterial {
		t.Fatal("override did not set LocalMaterial = true")
	}
	if sharedBody.LocalMaterial {
		t.Fatal("override did not keep LocalMaterial = false")
	}

	// Clearing material while setting localMaterial via override fails validation during Resolve.
	empty := ""
	badOverride := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "BadOverride",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "e",
				Scene: "prefabs/enemy.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{
					"body": {Material: &empty, LocalMaterial: &trueVal},
				},
			}},
		}},
	}
	if _, err := sceneformat.Resolve(badOverride, scenes); err == nil || !strings.Contains(err.Error(), "localMaterial") {
		t.Fatalf("Resolve accepted cleared material with localMaterial override: %v", err)
	}

	// 3-way merge preserves LocalMaterial changes on ObjectDoc and ObjectOverride.
	base := sceneUsingMaterial("Merge", "enemy", 1)
	ours := sceneUsingMaterial("Merge", "enemy", 1)
	ours.Layers[0].Objects[0].LocalMaterial = true
	theirs := sceneUsingMaterial("Merge", "enemy", 1)
	theirs.Layers[0].Objects[0].X = 42
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", res.Conflicts)
	}
	if !res.Doc.Layers[0].Objects[0].LocalMaterial || res.Doc.Layers[0].Objects[0].X != 42 {
		t.Fatalf("merged object = %+v, want LocalMaterial=true X=42", res.Doc.Layers[0].Objects[0])
	}
}

func TestLocalMaterialBuildIsolationAndHotReload(t *testing.T) {
	matV1 := "type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\n"
	matV2 := "type: material\nversion: 1\nbaseColor: '#00ff00'\nopacity: 0.8\nblend: multiply\nroughness: 0.4\nemissive: '#220000'\n"
	matV3 := "type: material\nversion: 1\nbaseColor: '#0000ff'\nopacity: 0.9\nblend: screen\nroughness: 0.2\nemissive: '#440000'\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/enemy.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Arena",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:            "enemy_local",
					Sprite:        &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
					Material:      "materials/enemy.material.yaml",
					LocalMaterial: true,
				},
				{
					ID:       "enemy_shared",
					Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"},
					Material: "materials/enemy.material.yaml",
				},
				{
					ID:            "enemy_nosprite",
					Material:      "materials/enemy.material.yaml",
					LocalMaterial: true,
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	localObj := built.Object("enemy_local")
	sharedObj := built.Object("enemy_shared")
	noSpriteObj := built.Object("enemy_nosprite")

	sharedMat, err := lib.Material("materials/enemy.material.yaml")
	if err != nil {
		t.Fatalf("lib.Material: %v", err)
	}
	if sharedObj.Material != sharedMat {
		t.Fatal("shared object does not share Library's material pointer")
	}
	if localObj.Material == sharedMat || noSpriteObj.Material == sharedMat || localObj.Material == noSpriteObj.Material {
		t.Fatal("localMaterial objects did not receive distinct cloned material pointers")
	}

	// Flash enemy_local red and lower its opacity in place; shared and other local copy stay untouched.
	localObj.Material.BaseColor = "#ff0000"
	*localObj.Material.Opacity = 0.2
	built.SyncMaterials()
	if sharedMat.BaseColor != "#ffffff" || sharedMat.EffectiveOpacity() != 0.5 {
		t.Fatalf("mutating local material affected shared material: %+v", sharedMat)
	}
	if !near(localObj.Sprite.Alpha, 0.2) || !near(sharedObj.Sprite.Alpha, 0.5) {
		t.Fatalf("sprite alphas = (%v, %v), want (0.2, 0.5)", localObj.Sprite.Alpha, sharedObj.Sprite.Alpha)
	}

	// Hot reload v2: enemy_local keeps its modified BaseColor and Opacity, while picking up Blend, Roughness, Emissive.
	if loaded, err := lib.Reload("materials/enemy.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload v2 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if localObj.Material.BaseColor != "#ff0000" {
		t.Errorf("local BaseColor overwritten by reload: got %q, want #ff0000", localObj.Material.BaseColor)
	}
	if !near(localObj.Material.EffectiveOpacity(), 0.2) {
		t.Errorf("local Opacity overwritten by reload: got %v, want 0.2", localObj.Material.EffectiveOpacity())
	}
	if localObj.Material.Blend != "multiply" {
		t.Errorf("local Blend not updated by reload: got %q, want multiply", localObj.Material.Blend)
	}
	if localObj.Material.Roughness == nil || !near(*localObj.Material.Roughness, 0.4) {
		t.Errorf("local Roughness not updated by reload: got %v, want 0.4", localObj.Material.Roughness)
	}
	if localObj.Material.Roughness == sharedMat.Roughness {
		t.Error("local Roughness shares pointer with shared material after reload")
	}
	if localObj.Material.Emissive != "#220000" {
		t.Errorf("local Emissive not updated by reload: got %q, want #220000", localObj.Material.Emissive)
	}
	if !near(localObj.Sprite.Alpha, 0.2) || localObj.Sprite.Blend != core.CompositeMultiply {
		t.Errorf("local sprite after v2 = alpha %v blend %v, want 0.2 multiply", localObj.Sprite.Alpha, localObj.Sprite.Blend)
	}
	if !near(sharedObj.Sprite.Alpha, 0.8) || sharedObj.Sprite.Blend != core.CompositeMultiply {
		t.Errorf("shared sprite after v2 = alpha %v blend %v, want 0.8 multiply", sharedObj.Sprite.Alpha, sharedObj.Sprite.Blend)
	}
	if noSpriteObj.Material.BaseColor != "#00ff00" || !near(noSpriteObj.Material.EffectiveOpacity(), 0.8) || noSpriteObj.Material.Blend != "multiply" {
		t.Errorf("no-sprite local object not updated by reload: %+v", noSpriteObj.Material)
	}

	// Second edit on enemy_local, followed by a second hot reload v3.
	localObj.Material.Blend = "lighter"
	if loaded, err := lib.Reload("materials/enemy.material.yaml", []byte(matV3)); !loaded || err != nil {
		t.Fatalf("Reload v3 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if localObj.Material.Blend != "lighter" {
		t.Errorf("local Blend overwritten by v3 reload: got %q, want lighter", localObj.Material.Blend)
	}
	if localObj.Material.Emissive != "#440000" {
		t.Errorf("local Emissive not updated by v3 reload: got %q, want #440000", localObj.Material.Emissive)
	}
	if localObj.Material.Roughness == nil || !near(*localObj.Material.Roughness, 0.2) {
		t.Errorf("local Roughness not updated by v3 reload: got %v, want 0.2", localObj.Material.Roughness)
	}
}

func TestLocalMaterialHotReloadMergesPBRFactors(t *testing.T) {
	matV1 := "type: material\nversion: 1\ntransmission: 0.2\nior: 1.33\nclearcoat: 0.1\nclearcoatRoughness: 0.1\nemissive: '#ffd28a'\nemissiveStrength: 1.5\n"
	matV2 := "type: material\nversion: 1\ntransmission: 0.6\nior: 1.5\nclearcoat: 0.7\nclearcoatRoughness: 0.4\nemissive: '#ffd28a'\nemissiveStrength: 3\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "GlassScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:            "pane",
				Material:      "materials/glass.material.yaml",
				LocalMaterial: true,
			}},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	pane := built.Object("pane")
	pane.Material.ClearcoatRoughness = 0.9

	if loaded, err := lib.Reload("materials/glass.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	m := pane.Material
	if !near(m.Transmission, 0.6) || !near(m.IOR, 1.5) || !near(m.Clearcoat, 0.7) {
		t.Errorf("reloaded factors = transmission %v ior %v clearcoat %v, want 0.6 1.5 0.7", m.Transmission, m.IOR, m.Clearcoat)
	}
	if !near(m.ClearcoatRoughness, 0.9) {
		t.Errorf("clearcoatRoughness = %v, want 0.9 (locally modified)", m.ClearcoatRoughness)
	}
	if m.EmissiveStrength == nil || !near(*m.EmissiveStrength, 3) {
		t.Errorf("reloaded emissiveStrength = %v, want 3", m.EmissiveStrength)
	}
}

func TestLocalMaterialHotReloadMergesShaderParamsKeyByKey(t *testing.T) {
	shaderV1 := "type: material\nversion: 1\nshader: shaders/hit.wgsl\nparams:\n  float:\n    flash: 0\n    old: 1\n    rim: 0.2\n"
	shaderV2 := "type: material\nversion: 1\nshader: shaders/hit.wgsl\nparams:\n  float:\n    flash: 0.5\n    glow: 0.3\n    rim: 0.6\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/hit.material.yaml": &fstest.MapFile{Data: []byte(shaderV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ShaderScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:            "boss",
				Material:      "materials/hit.material.yaml",
				LocalMaterial: true,
			}},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	boss := built.Object("boss")
	boss.Material.Params.Scalars["flash"] = 1.0

	if loaded, err := lib.Reload("materials/hit.material.yaml", []byte(shaderV2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	got := boss.Material.Params.Scalars
	if !near(got["flash"], 1.0) {
		t.Errorf("flash = %v, want 1.0 (locally modified)", got["flash"])
	}
	if !near(got["rim"], 0.6) {
		t.Errorf("rim = %v, want 0.6 (updated by reload)", got["rim"])
	}
	if !near(got["glow"], 0.3) {
		t.Errorf("glow = %v, want 0.3 (added by reload)", got["glow"])
	}
	if _, exists := got["old"]; exists {
		t.Errorf("old key still present after reload removed it: %v", got)
	}
}

func TestLocalMaterialHotReloadSyncsTexturePrecisionAlone(t *testing.T) {
	shaderV1 := "type: material\nversion: 1\nshader: shaders/vat.wgsl\nparams:\n  texture:\n    vat: textures/anim.png\n"
	shaderV2 := "type: material\nversion: 1\nshader: shaders/vat.wgsl\nparams:\n  texture:\n    vat: textures/anim.png\n  texturePrecision:\n    vat: float\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/vat.material.yaml": &fstest.MapFile{Data: []byte(shaderV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "VATScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{{
				ID:            "crowd",
				Material:      "materials/vat.material.yaml",
				LocalMaterial: true,
			}},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	crowd := built.Object("crowd")

	if loaded, err := lib.Reload("materials/vat.material.yaml", []byte(shaderV2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	if got := crowd.Material.Params.TexturePrecision["vat"]; got != resource.TexturePrecisionFloat {
		t.Errorf("texturePrecision[vat] = %q, want %q (added by reload)", got, resource.TexturePrecisionFloat)
	}
}

func TestLocalMaterialHotReloadSyncsVertexInputsAlone(t *testing.T) {
	shaderV1 := "type: material\nversion: 1\nshader: shaders/vat.wgsl\nvertexInputs: [uv1]\n"
	shaderV2 := "type: material\nversion: 1\nshader: shaders/vat.wgsl\nvertexInputs: [uv1, color0]\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/vat.material.yaml": &fstest.MapFile{Data: []byte(shaderV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "VATScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "crowd", Material: "materials/vat.material.yaml", LocalMaterial: true},
				{ID: "other", Material: "materials/vat.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	crowd, other := built.Object("crowd"), built.Object("other")
	// Each local material owns its list, so editing one object's leaves the other's alone.
	crowd.Material.VertexInputs[0] = "custom:_EDITED"
	if got := other.Material.VertexInputs; !slices.Equal(got, []string{"uv1"}) {
		t.Fatalf("other vertexInputs = %q after editing crowd's, want [uv1]", got)
	}
	crowd.Material.VertexInputs[0] = "uv1"

	if loaded, err := lib.Reload("materials/vat.material.yaml", []byte(shaderV2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	if got, want := crowd.Material.VertexInputs, []string{"uv1", "color0"}; !slices.Equal(got, want) {
		t.Errorf("vertexInputs = %q, want %q (changed by reload)", got, want)
	}
}

func TestLocalMaterialHotReloadUpdatesAnUnmodifiedProceduralSpec(t *testing.T) {
	v1 := "type: material\nversion: 1\nprocedural:\n  kind: checker\n  colors: ['#ffffff', '#000000']\n"
	v2 := "type: material\nversion: 1\nprocedural:\n  kind: noise\n  seed: 3\n  colors: ['#ffffff', '#000000']\n"
	lib := resource.NewLibrary(fstest.MapFS{"materials/floor.material.yaml": &fstest.MapFile{Data: []byte(v1)}})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Floor",
		Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
			{ID: "kept", Material: "materials/floor.material.yaml", LocalMaterial: true},
			{ID: "edited", Material: "materials/floor.material.yaml", LocalMaterial: true},
		}}},
	}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Object("edited").Material.Procedural.Colors[1] = "#ff0000"
	if loaded, err := lib.Reload("materials/floor.material.yaml", []byte(v2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()
	if p := built.Object("kept").Material.Procedural; p == nil || p.Kind != "noise" || p.Seed != 3 {
		t.Errorf("unmodified spec after reload = %+v, want the reloaded noise", p)
	}
	if p := built.Object("edited").Material.Procedural; p == nil || p.Kind != "checker" || p.Colors[1] != "#ff0000" {
		t.Errorf("locally edited spec after reload = %+v, want the local checker kept", p)
	}
}

func TestLocalMaterialHotReloadMergesOutline(t *testing.T) {
	v1 := "type: material\nversion: 1\noutline:\n  color: '#101018'\n  width: 2\n  space: screen\n"
	v2 := "type: material\nversion: 1\noutline:\n  color: '#202030'\n  width: 4\n  space: world\n"
	v3 := "type: material\nversion: 1\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/ink.material.yaml": &fstest.MapFile{Data: []byte(v1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "OutlineScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "edited", Material: "materials/ink.material.yaml", LocalMaterial: true},
				{ID: "untouched", Material: "materials/ink.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	edited := built.Object("edited")
	untouched := built.Object("untouched")
	if edited.Material.Outline == nil || untouched.Material.Outline == nil {
		t.Fatal("expected Outline to be cloned onto local materials")
	}
	if edited.Material.Outline == untouched.Material.Outline {
		t.Fatal("local materials share Outline pointer")
	}
	edited.Material.Outline.Width = 5

	if loaded, err := lib.Reload("materials/ink.material.yaml", []byte(v2)); !loaded || err != nil {
		t.Fatalf("Reload v2: (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if edited.Material.Outline == nil {
		t.Fatal("edited Outline became nil after v2 reload")
	}
	if edited.Material.Outline.Width != 5 {
		t.Errorf("local Outline.Width = %v, want 5", edited.Material.Outline.Width)
	}
	if edited.Material.Outline.Color != "#202030" || edited.Material.Outline.Space != "world" {
		t.Errorf("edited Outline unmodified fields not updated: %+v", edited.Material.Outline)
	}
	if untouched.Material.Outline == nil || untouched.Material.Outline.Width != 4 || untouched.Material.Outline.Color != "#202030" || untouched.Material.Outline.Space != "world" {
		t.Errorf("untouched Outline after v2 = %+v", untouched.Material.Outline)
	}

	if loaded, err := lib.Reload("materials/ink.material.yaml", []byte(v3)); !loaded || err != nil {
		t.Fatalf("Reload v3: (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if untouched.Material.Outline != nil {
		t.Errorf("untouched Outline after v3 = %+v, want nil", untouched.Material.Outline)
	}
	if edited.Material.Outline == nil || edited.Material.Outline.Width != 5 {
		t.Errorf("edited Outline after v3 = %+v, want preserved local override", edited.Material.Outline)
	}
}

func TestLocalMaterialHotReloadSyncsRimBacklightAndAnisotropy(t *testing.T) {
	matV1 := "type: material\nversion: 1\nrim:\n  amount: 0.4\n  tint: 0.2\nbacklight:\n  color: '#ff9966'\n  strength: 1\nanisotropy:\n  strength: 0.5\n  rotation: 0.1\n"
	matV2 := "type: material\nversion: 1\nrim:\n  amount: 0.8\n  tint: 0.6\nbacklight:\n  color: '#b8ff66'\n  strength: 2\nanisotropy:\n  strength: -0.9\n  rotation: 0.7\n"
	matV3 := "type: material\nversion: 1\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/feat.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "FeatureScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "untouched", Material: "materials/feat.material.yaml", LocalMaterial: true},
				{ID: "edited", Material: "materials/feat.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	shared, err := lib.Material("materials/feat.material.yaml")
	if err != nil {
		t.Fatalf("lib.Material: %v", err)
	}
	untouched := built.Object("untouched")
	edited := built.Object("edited")

	// Modify one subfield on each block of edited; leave untouched alone.
	edited.Material.Rim.Amount = 0.95
	*edited.Material.Backlight.Strength = 0.5
	edited.Material.Anisotropy.Rotation = 1.25

	if loaded, err := lib.Reload("materials/feat.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload v2 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	// Untouched picks up every reloaded feature value without sharing pointers with shared.
	if untouched.Material.Rim == nil || untouched.Material.Rim == shared.Rim || !near(untouched.Material.Rim.Amount, 0.8) || !near(untouched.Material.Rim.Tint, 0.6) {
		t.Fatalf("untouched Rim = %#v, want {0.8 0.6} with distinct pointer", untouched.Material.Rim)
	}
	if untouched.Material.Backlight == nil || untouched.Material.Backlight == shared.Backlight || untouched.Material.Backlight.Strength == shared.Backlight.Strength || untouched.Material.Backlight.Color != "#b8ff66" || !near(untouched.Material.Backlight.EffectiveStrength(), 2) {
		t.Fatalf("untouched Backlight = %#v, want {#b8ff66 2} with distinct pointers", untouched.Material.Backlight)
	}
	if untouched.Material.Anisotropy == nil || untouched.Material.Anisotropy == shared.Anisotropy || !near(untouched.Material.Anisotropy.Strength, -0.9) || !near(untouched.Material.Anisotropy.Rotation, 0.7) {
		t.Fatalf("untouched Anisotropy = %#v, want {-0.9 0.7} with distinct pointer", untouched.Material.Anisotropy)
	}

	// Edited keeps its locally modified subfields while picking up unmodified reloaded subfields.
	if !near(edited.Material.Rim.Amount, 0.95) || !near(edited.Material.Rim.Tint, 0.6) {
		t.Fatalf("edited Rim = %#v, want {0.95 0.6}", edited.Material.Rim)
	}
	if edited.Material.Backlight.Color != "#b8ff66" || !near(edited.Material.Backlight.EffectiveStrength(), 0.5) {
		t.Fatalf("edited Backlight = %#v, want {#b8ff66 0.5}", edited.Material.Backlight)
	}
	if !near(edited.Material.Anisotropy.Strength, -0.9) || !near(edited.Material.Anisotropy.Rotation, 1.25) {
		t.Fatalf("edited Anisotropy = %#v, want {-0.9 1.25}", edited.Material.Anisotropy)
	}

	// Clearing all feature blocks on reload clears untouched while keeping edited's blocks intact.
	if loaded, err := lib.Reload("materials/feat.material.yaml", []byte(matV3)); !loaded || err != nil {
		t.Fatalf("Reload v3 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()
	if untouched.Material.Rim != nil || untouched.Material.Backlight != nil || untouched.Material.Anisotropy != nil {
		t.Fatalf("untouched features not cleared on v3: rim=%v bl=%v aniso=%v", untouched.Material.Rim, untouched.Material.Backlight, untouched.Material.Anisotropy)
	}
	if edited.Material.Rim == nil || edited.Material.Backlight == nil || edited.Material.Anisotropy == nil {
		t.Fatalf("edited features unexpectedly cleared on v3: rim=%v bl=%v aniso=%v", edited.Material.Rim, edited.Material.Backlight, edited.Material.Anisotropy)
	}
}

// TestLocalMaterialHotReloadMergesToonEdge checks that local copies do not share the toon threshold pointer with each other or the file, and that a reload updates toon.smoothness, toon.threshold, toon.shadowColor and the toon specular on each copy unless the object changed that field.
func TestLocalMaterialHotReloadMergesToonEdge(t *testing.T) {
	v1 := "type: material\nversion: 1\nshading: toon\ntoon:\n  bands: 3\n  smoothness: 0.1\n  threshold: 0.2\n  shadowColor: '#112233'\n  specular: '#ffffff'\n  specularSize: 0.4\n  faceShadow:\n    texture: textures/face_a.png\n    forward: [0, 0, 1]\n"
	v2 := "type: material\nversion: 1\nshading: toon\ntoon:\n  bands: 3\n  smoothness: 0.3\n  threshold: -0.4\n  shadowColor: '#6a7fb0'\n  specular: '#ffe0c0'\n  specularSize: 0.6\n  specularSmoothness: 0.2\n  specularStrands: true\n  faceShadow:\n    texture: textures/face_b.png\n    forward: [0, 0, -1]\n    node: Head\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/cel.material.yaml": &fstest.MapFile{Data: []byte(v1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ToonScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "edited", Material: "materials/cel.material.yaml", LocalMaterial: true},
				{ID: "untouched", Material: "materials/cel.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	edited := built.Object("edited").Material
	untouched := built.Object("untouched").Material
	if edited.Toon.Threshold == nil || untouched.Toon.Threshold == nil {
		t.Fatal("expected toon.threshold on local materials")
	}
	*edited.Toon.Threshold = 0.5
	edited.Toon.ShadowColor = "#000000"
	edited.Toon.SpecularSize = 0.9
	edited.Toon.FaceShadow.Smoothness = 0.1
	if untouched.Toon.FaceShadow == edited.Toon.FaceShadow || untouched.Toon.FaceShadow.Forward == edited.Toon.FaceShadow.Forward {
		t.Fatal("local copies share their face shadow")
	}
	if !near(*untouched.Toon.Threshold, 0.2) {
		t.Fatalf("untouched threshold = %v after editing another object, want 0.2 (shared pointer)", *untouched.Toon.Threshold)
	}

	if loaded, err := lib.Reload("materials/cel.material.yaml", []byte(v2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	if !near(untouched.Toon.Smoothness, 0.3) || untouched.Toon.Threshold == nil || !near(*untouched.Toon.Threshold, -0.4) || untouched.Toon.ShadowColor != "#6a7fb0" {
		t.Errorf("untouched toon after reload = %+v (threshold %v), want smoothness 0.3, threshold -0.4, shadowColor #6a7fb0", untouched.Toon, untouched.Toon.Threshold)
	}
	if !near(edited.Toon.Smoothness, 0.3) {
		t.Errorf("edited smoothness = %v, want 0.3 from the file", edited.Toon.Smoothness)
	}
	if edited.Toon.Threshold == nil || !near(*edited.Toon.Threshold, 0.5) {
		t.Errorf("edited threshold = %v, want 0.5 (locally modified)", edited.Toon.Threshold)
	}
	if edited.Toon.ShadowColor != "#000000" {
		t.Errorf("edited shadowColor = %q, want #000000 (locally modified)", edited.Toon.ShadowColor)
	}
	want := resource.ToonSettings{Specular: "#ffe0c0", SpecularSize: 0.6, SpecularSmoothness: 0.2, SpecularStrands: true}
	if got := untouched.Toon; got.Specular != want.Specular || !near(got.SpecularSize, 0.6) || !near(got.SpecularSmoothness, 0.2) || !got.SpecularStrands {
		t.Errorf("untouched toon specular after reload = %+v, want %+v", got, want)
	}
	if got := edited.Toon; got.Specular != want.Specular || !near(got.SpecularSize, 0.9) || !near(got.SpecularSmoothness, 0.2) || !got.SpecularStrands {
		t.Errorf("edited toon specular after reload = %+v, want the file's with specularSize 0.9 (locally modified)", got)
	}
	if f := untouched.Toon.FaceShadow; f == nil || f.Texture != "textures/face_b.png" || f.Forward == nil || *f.Forward != [3]float32{0, 0, -1} || f.Node != "Head" {
		t.Errorf("untouched face shadow after reload = %+v, want the file's", f)
	}
	if f := edited.Toon.FaceShadow; f == nil || f.Texture != "textures/face_a.png" || f.Smoothness != 0.1 {
		t.Errorf("edited face shadow after reload = %+v, want the local one, which merges as one value", f)
	}
}

// TestLocalMaterialHotReloadMergesToonRimRampAndLayerMaps checks that a reload that only changes toon.rimColor, toon.rimThreshold, toon.rimSmoothness, toon.ramp, a layer map or a map's repeat reaches local copies, that copies do not share those maps with each other, and that an object's own edit to one of them survives the reload (#4233).
func TestLocalMaterialHotReloadMergesToonRimRampAndLayerMaps(t *testing.T) {
	v1 := "type: material\nversion: 1\nclearcoat: 1\nclearcoatMap:\n  texture: textures/cc_a.png\ntransmission: 0.5\ntransmissionMap:\n  texture: textures/tr_a.png\nsheen:\n  colorMap:\n    texture: textures/sheen_a.png\nshading: toon\ntoon:\n  rim: 1\n  rimColor: '#ff0000'\n  rimThreshold: 0.5\n  ramp: textures/ramp_a.png\n"
	v2 := "type: material\nversion: 1\nclearcoat: 1\nclearcoatMap:\n  texture: textures/cc_b.png\n  repeat: false\nclearcoatRoughnessMap:\n  texture: textures/ccr_b.png\ntransmission: 0.5\ntransmissionMap:\n  texture: textures/tr_b.png\nsheen:\n  colorMap:\n    texture: textures/sheen_b.png\n  roughnessMap:\n    texture: textures/sheen_r_b.png\nshading: toon\ntoon:\n  rim: 1\n  rimColor: '#00ff00'\n  rimThreshold: 0.3\n  rimSmoothness: 0\n  rimLightingMix: 0.5\n  ramp: textures/ramp_b.png\n  rampRange: full\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/layers.material.yaml": &fstest.MapFile{Data: []byte(v1)},
	})
	resolver := materialResolver{AtlasMap: caveResolver, Library: lib}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "LayerScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "edited", Material: "materials/layers.material.yaml", LocalMaterial: true},
				{ID: "untouched", Material: "materials/layers.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	edited := built.Object("edited").Material
	untouched := built.Object("untouched").Material
	if edited.ClearcoatMap == untouched.ClearcoatMap || edited.TransmissionMap == untouched.TransmissionMap || edited.Sheen.ColorMap == untouched.Sheen.ColorMap || edited.Toon.RimThreshold == untouched.Toon.RimThreshold {
		t.Fatal("local copies share a layer map or the rim threshold")
	}
	edited.Toon.Ramp = "textures/ramp_local.png"
	*edited.Toon.RimThreshold = 0.9
	edited.TransmissionMap.Texture = "textures/tr_local.png"

	if loaded, err := lib.Reload("materials/layers.material.yaml", []byte(v2)); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()

	if got := untouched.Toon; got.RimColor != "#00ff00" || got.RimThreshold == nil || !near(*got.RimThreshold, 0.3) || got.RimSmoothness == nil || *got.RimSmoothness != 0 || got.Ramp != "textures/ramp_b.png" || got.RimLightingMix != 0.5 || got.RampRange != "full" {
		t.Errorf("untouched toon after reload = %+v, want the file's rim and ramp", got)
	}
	if m := untouched.ClearcoatMap; m == nil || m.Texture != "textures/cc_b.png" || m.Repeat == nil || *m.Repeat {
		t.Errorf("untouched clearcoatMap after reload = %+v, want textures/cc_b.png without repeat", m)
	}
	if m := untouched.ClearcoatRoughnessMap; m == nil || m.Texture != "textures/ccr_b.png" {
		t.Errorf("untouched clearcoatRoughnessMap after reload = %+v, want textures/ccr_b.png", m)
	}
	if m := untouched.TransmissionMap; m == nil || m.Texture != "textures/tr_b.png" {
		t.Errorf("untouched transmissionMap after reload = %+v, want textures/tr_b.png", m)
	}
	if s := untouched.Sheen; s == nil || s.ColorMap == nil || s.ColorMap.Texture != "textures/sheen_b.png" || s.RoughnessMap == nil || s.RoughnessMap.Texture != "textures/sheen_r_b.png" {
		t.Errorf("untouched sheen after reload = %+v, want the file's maps", s)
	}
	if got := edited.Toon; got.Ramp != "textures/ramp_local.png" || got.RimThreshold == nil || !near(*got.RimThreshold, 0.9) || got.RimColor != "#00ff00" {
		t.Errorf("edited toon after reload = %+v, want its own ramp and rim threshold with the file's rim color", got)
	}
	if m := edited.TransmissionMap; m == nil || m.Texture != "textures/tr_local.png" {
		t.Errorf("edited transmissionMap after reload = %+v, want its own texture", m)
	}
	if m := edited.ClearcoatMap; m == nil || m.Texture != "textures/cc_b.png" {
		t.Errorf("edited clearcoatMap after reload = %+v, want the file's", m)
	}
}

func TestLocalMaterialHotReloadSyncsSheenAndSubsurface(t *testing.T) {
	matV1 := "type: material\nversion: 1\nsheen:\n  color: '#ffffff'\n  strength: 0.3\n  roughness: 0.4\nsubsurface:\n  amount: 0.1\n  color: '#ff8866'\n  radius: 0.02\n"
	matV2 := "type: material\nversion: 1\nsheen:\n  color: '#e0e0ff'\n  strength: 0.6\n  roughness: 0.7\nsubsurface:\n  amount: 0.3\n  color: '#ffaa88'\n  radius: 0.05\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/lobes.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "LobeScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "untouched", Material: "materials/lobes.material.yaml", LocalMaterial: true},
				{ID: "edited", Material: "materials/lobes.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	untouched := built.Object("untouched")
	edited := built.Object("edited")
	*edited.Material.Sheen.Strength = 0.9
	edited.Material.Subsurface.Amount = 0.5

	if loaded, err := lib.Reload("materials/lobes.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload v2 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if s := untouched.Material.Sheen; s == nil || s.Color != "#e0e0ff" || !near(s.EffectiveStrength(), 0.6) || !near(s.EffectiveRoughness(), 0.7) || s.Strength == edited.Material.Sheen.Strength {
		t.Fatalf("untouched Sheen = %#v, want {#e0e0ff 0.6 0.7} with its own pointers", s)
	}
	if s := untouched.Material.Subsurface; s == nil || !near(s.Amount, 0.3) || s.Color != "#ffaa88" || !near(s.Radius, 0.05) {
		t.Fatalf("untouched Subsurface = %#v, want {0.3 #ffaa88 0.05}", s)
	}
	if s := edited.Material.Sheen; s.Color != "#e0e0ff" || !near(s.EffectiveStrength(), 0.9) || !near(s.EffectiveRoughness(), 0.7) {
		t.Fatalf("edited Sheen = %#v, want {#e0e0ff 0.9 0.7}", s)
	}
	if s := edited.Material.Subsurface; !near(s.Amount, 0.5) || s.Color != "#ffaa88" || !near(s.Radius, 0.05) {
		t.Fatalf("edited Subsurface = %#v, want {0.5 #ffaa88 0.05}", s)
	}
}

func TestLocalMaterialHotReloadSyncsBevelAndAmbientOcclusion(t *testing.T) {
	matV1 := "type: material\nversion: 1\nbevel:\n  radius: 0.05\n  samples: 4\nambientOcclusion:\n  radius: 0.5\n  strength: 0.5\n  color: '#102030'\n"
	matV2 := "type: material\nversion: 1\nbevel:\n  radius: 0.1\n  samples: 8\nambientOcclusion:\n  radius: 0.8\n  strength: 0.7\n  color: '#405060'\n  samples: 16\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/probes.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ProbeScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "untouched", Material: "materials/probes.material.yaml", LocalMaterial: true},
				{ID: "edited", Material: "materials/probes.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	untouched, edited := built.Object("untouched"), built.Object("edited")
	edited.Material.Bevel.Radius = 0.3
	*edited.Material.AmbientOcclusion.Strength = 0.9

	if loaded, err := lib.Reload("materials/probes.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload v2 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if b := untouched.Material.Bevel; b == nil || *b != (resource.BevelSettings{Radius: 0.1, Samples: 8}) {
		t.Errorf("untouched Bevel = %#v, want {0.1 8}", b)
	}
	if a := untouched.Material.AmbientOcclusion; a == nil || !near(a.Radius, 0.8) || !near(a.EffectiveStrength(), 0.7) || a.Color != "#405060" || a.Samples != 16 || a.Strength == edited.Material.AmbientOcclusion.Strength {
		t.Errorf("untouched AmbientOcclusion = %#v, want the file's with its own pointers", a)
	}
	if b := edited.Material.Bevel; *b != (resource.BevelSettings{Radius: 0.3, Samples: 8}) {
		t.Errorf("edited Bevel = %#v, want {0.3 8}", b)
	}
	if a := edited.Material.AmbientOcclusion; !near(a.Radius, 0.8) || !near(a.EffectiveStrength(), 0.9) || a.Color != "#405060" || a.Samples != 16 {
		t.Errorf("edited AmbientOcclusion = %#v, want the local strength and the file's other fields", a)
	}
}

func TestLocalMaterialHotReloadMergesTintMask(t *testing.T) {
	matV1 := "type: material\nversion: 1\ntintMask:\n  texture: textures/mask.png\n  colors: ['#ff0000', '#00ff00']\n"
	matV2 := "type: material\nversion: 1\ntintMask:\n  texture: textures/mask_v2.png\n  colors: ['#0000ff', '#00ff00']\n"

	lib := resource.NewLibrary(fstest.MapFS{
		"materials/dye.material.yaml": &fstest.MapFile{Data: []byte(matV1)},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "DyeScene",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "untouched", Material: "materials/dye.material.yaml", LocalMaterial: true},
				{ID: "dyed", Material: "materials/dye.material.yaml", LocalMaterial: true},
			},
		}},
	}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	untouched := built.Object("untouched")
	dyed := built.Object("dyed")
	if untouched.Material.TintMask == dyed.Material.TintMask {
		t.Fatal("two local materials share one tint mask")
	}
	dyed.Material.TintMask.Colors[0] = "#ffff00"
	if c := untouched.Material.TintMask.Colors[0]; c != "#ff0000" {
		t.Fatalf("dyeing one local material changed the other to %q", c)
	}

	if loaded, err := lib.Reload("materials/dye.material.yaml", []byte(matV2)); !loaded || err != nil {
		t.Fatalf("Reload v2 = (%v, %v)", loaded, err)
	}
	built.SyncMaterials()

	if m := untouched.Material.TintMask; m == nil || m.Texture != "textures/mask_v2.png" || !slices.Equal(m.Colors, []string{"#0000ff", "#00ff00"}) {
		t.Fatalf("untouched TintMask = %#v, want the v2 file", m)
	}
	if m := dyed.Material.TintMask; m.Texture != "textures/mask_v2.png" || !slices.Equal(m.Colors, []string{"#ffff00", "#00ff00"}) {
		t.Fatalf("dyed TintMask = %#v, want the v2 texture with its own colours kept", m)
	}
}

// effectMaterialResolver reads effect files from an FS and materials from a shared resource.Library.
type effectMaterialResolver struct {
	sceneformat.FSAssets
	lib *resource.Library
}

func (r effectMaterialResolver) Material(path string) (*resource.Material, error) {
	return r.lib.Material(path)
}

func TestEffectObjectTintFollowsMaterialOpacityHotReload(t *testing.T) {
	lib := resource.NewLibrary(fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(stoneMaterialV1)},
	})
	fsys := fstest.MapFS{
		"fx/spark.effect.yaml": &fstest.MapFile{Data: []byte("version: 1\nemitters:\n  - config:\n      rate: 100\n      lifetimeMin: 40ms\n      lifetimeMax: 40ms\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "fx",
			Objects: []sceneformat.ObjectDoc{{
				ID:        "spark",
				Particles: &sceneformat.ParticlesRef{Effect: "fx/spark.effect.yaml"},
				Material:  "materials/stone.material.yaml",
			}},
		}},
	}
	built, err := sceneformat.Build(doc, effectMaterialResolver{FSAssets: sceneformat.FSAssets{FS: fsys}, lib: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	spark := built.Object("spark")
	if spark == nil || spark.Effect == nil {
		t.Fatalf("built spark object has no effect: %+v", spark)
	}
	if got := spark.Effect.Tint; got != 0xffffff80 {
		t.Fatalf("effect Tint = %#08x, want the material's 0.5 opacity as 0xffffff80", uint32(got))
	}
	if loaded, err := lib.Reload("materials/stone.material.yaml", []byte(stoneMaterialV2)); !loaded || err != nil {
		t.Fatalf("Reload = %v, %v", loaded, err)
	}
	built.SyncMaterials()
	if got := spark.Effect.Tint; got != 0xffffff40 {
		t.Fatalf("effect Tint after the material edit = %#08x, want its 0.25 opacity as 0xffffff40", uint32(got))
	}
}

// TestLocalMaterialHotReloadMergesGLTFFields checks that a reload that only changes the per-texture UVs, the clear coat normal map, the anisotropy map, specular or volume reaches local copies, and that an object's own edit survives it (#5066).
func TestLocalMaterialHotReloadMergesGLTFFields(t *testing.T) {
	file := func(uv, tex, factor string) []byte {
		return []byte("type: material\nversion: 1\ntexture: textures/c.png\ntextureUV: {rotation: " + uv + "}\normMap: textures/o.png\normMapUV: {rotation: " + uv + "}\nnormalMap: {texture: textures/n.png, uv: {rotation: " + uv + "}}\nclearcoatNormalMap: {texture: " + tex + "}\nanisotropy: {strength: 0.5, map: {texture: " + tex + "}}\nspecular: {factor: " + factor + ", map: {texture: " + tex + "}}\nvolume: {thickness: " + factor + ", attenuationDistance: " + factor + ", thicknessMap: {texture: " + tex + "}}\n")
	}
	lib := resource.NewLibrary(fstest.MapFS{"materials/m.material.yaml": &fstest.MapFile{Data: file("0.1", "textures/a.png", "0.2")}})
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "GLTFFields", Layers: []sceneformat.LayerDoc{{Name: "actors", Objects: []sceneformat.ObjectDoc{
		{ID: "edited", Material: "materials/m.material.yaml", LocalMaterial: true},
		{ID: "untouched", Material: "materials/m.material.yaml", LocalMaterial: true},
	}}}}
	built, err := sceneformat.Build(doc, materialResolver{AtlasMap: caveResolver, Library: lib})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	edited, untouched := built.Object("edited").Material, built.Object("untouched").Material
	*edited.Specular.Factor = 0.9
	edited.Volume.Thickness = 7
	if loaded, err := lib.Reload("materials/m.material.yaml", file("0.3", "textures/b.png", "0.4")); !loaded || err != nil {
		t.Fatalf("Reload: %v, %v", loaded, err)
	}
	built.SyncMaterials()
	for _, m := range []*resource.Material{edited, untouched} {
		if m.TextureUV.Rotation != 0.3 || m.ORMMapUV.Rotation != 0.3 || m.NormalMap.UV.Rotation != 0.3 {
			t.Errorf("UVs after reload = %+v %+v %+v, want rotation 0.3", m.TextureUV, m.ORMMapUV, m.NormalMap.UV)
		}
		for _, l := range m.LayerMaps() {
			if l.Map.Texture != "textures/b.png" {
				t.Errorf("%v after reload = %q, want textures/b.png", l.Path, l.Map.Texture)
			}
		}
		if *m.Volume.AttenuationDistance != 0.4 {
			t.Errorf("attenuationDistance after reload = %v, want 0.4", *m.Volume.AttenuationDistance)
		}
	}
	if *untouched.Specular.Factor != 0.4 || untouched.Volume.Thickness != 0.4 || *edited.Specular.Factor != 0.9 || edited.Volume.Thickness != 7 {
		t.Errorf("factor and thickness = %v %v, edited %v %v, want the file's 0.4 and the object's own 0.9 and 7", *untouched.Specular.Factor, untouched.Volume.Thickness, *edited.Specular.Factor, edited.Volume.Thickness)
	}
}
