package resource_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestMaterialHeightMapDefaults(t *testing.T) {
	m, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nheightMap:\n  texture: textures/bricks_height.png\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.HeightMap.EffectiveScale(); got != resource.DefaultHeightScale {
		t.Fatalf("EffectiveScale() = %v, want %v", got, resource.DefaultHeightScale)
	}
	if lo, hi := m.HeightMap.EffectiveLayers(); lo != resource.DefaultHeightMinLayers || hi != resource.DefaultHeightMaxLayers {
		t.Fatalf("EffectiveLayers() = %d, %d, want the defaults", lo, hi)
	}
	// A minimum above the default maximum raises the unset maximum to it.
	if lo, hi := (&resource.HeightMap{MinLayers: 40}).EffectiveLayers(); lo != 40 || hi != 40 {
		t.Fatalf("EffectiveLayers(min 40) = %d, %d, want 40, 40", lo, hi)
	}
	zero := float32(0)
	if got := (&resource.HeightMap{Scale: &zero}).EffectiveScale(); got != 0 {
		t.Fatalf("EffectiveScale(0) = %v, want 0", got)
	}
}

func TestMaterialHeightMapValidation(t *testing.T) {
	cases := []struct{ name, extra, field string }{
		{"no texture", "heightMap:\n  scale: 0.1\n", "heightMap.texture"},
		{"absolute texture", "heightMap:\n  texture: /abs/height.png\n", "heightMap.texture"},
		{"negative scale", "heightMap:\n  texture: h.png\n  scale: -0.1\n", "heightMap.scale"},
		{"NaN scale", "heightMap:\n  texture: h.png\n  scale: .nan\n", "heightMap.scale"},
		{"negative min layers", "heightMap:\n  texture: h.png\n  minLayers: -1\n", "heightMap.minLayers"},
		{"too many min layers", "heightMap:\n  texture: h.png\n  minLayers: 129\n", "heightMap.minLayers"},
		{"too many max layers", "heightMap:\n  texture: h.png\n  maxLayers: 129\n", "heightMap.maxLayers"},
		{"max below min", "heightMap:\n  texture: h.png\n  minLayers: 16\n  maxLayers: 12\n", "heightMap.maxLayers"},
		{"max below default min", "heightMap:\n  texture: h.png\n  maxLayers: 4\n", "heightMap.maxLayers"},
		{"shader with heightMap", "shader: shaders/custom.wgsl\nheightMap:\n  texture: h.png\n", "heightMap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}
}

func TestCloneMaterialDeepCopiesHeightMap(t *testing.T) {
	scale := float32(0.04)
	orig := &resource.Material{
		Header:    resource.NewHeader(resource.KindMaterial),
		HeightMap: &resource.HeightMap{Texture: "h.png", Scale: &scale, MinLayers: 4, MaxLayers: 16},
	}
	cp := resource.Clone(orig)
	if cp.HeightMap == orig.HeightMap || cp.HeightMap.Scale == orig.HeightMap.Scale {
		t.Fatal("Clone shares the height map with the original")
	}
	*cp.HeightMap.Scale = 0.2
	cp.HeightMap.MaxLayers = 32
	if *orig.HeightMap.Scale != 0.04 || orig.HeightMap.MaxLayers != 16 {
		t.Fatalf("editing the clone changed the original: %+v", orig.HeightMap)
	}
}
