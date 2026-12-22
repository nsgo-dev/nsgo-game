package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// TestClearBuiltinShadingAllowsShader pins that the Material Editor's Shader field clears every built-in field resource.Material.Validate refuses next to a shader, so setting a shader on a fully built-in material is never rejected.
func TestClearBuiltinShadingAllowsShader(t *testing.T) {
	scale := float32(0.08)
	roughness := float32(0.4)
	m := resource.Material{
		Header:       resource.Header{Type: resource.KindMaterial, Version: 1},
		Texture:      "textures/bricks.png",
		Metallic:     0.5,
		Roughness:    &roughness,
		Emissive:     "#ff0000",
		NormalMap:    &resource.TextureMap{Texture: "textures/bricks_normal.png"},
		ORMMap:       "textures/bricks_orm.png",
		EmissiveMap:  &resource.TextureMap{Texture: "textures/bricks_emissive.png"},
		HeightMap:    &resource.HeightMap{Texture: "textures/bricks_height.png", Scale: &scale},
		Bevel:        &resource.BevelSettings{Radius: 0.05},
		VertexColors: true,
		DepthLayer:   1,

		AmbientOcclusion: &resource.AmbientOcclusionSettings{Radius: 0.5},
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate before shader: %v", err)
	}
	m.Shader = "shaders/custom.wgsl"
	clearBuiltinShading(&m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate after clearBuiltinShading: %v", err)
	}
	if m.HeightMap != nil {
		t.Fatalf("HeightMap = %+v, want nil", m.HeightMap)
	}
	if m.DepthLayer != 0 {
		t.Fatalf("DepthLayer = %v, want 0", m.DepthLayer)
	}
}
