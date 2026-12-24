package resource_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// TestMaterialLayerMapsToonRampAndRimRoundTrip checks that the toon ramp and rim controls, the clearcoat, transmission and sheen maps and a map's repeat decode and save back unchanged (#4233).
func TestMaterialLayerMapsToonRampAndRimRoundTrip(t *testing.T) {
	data := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: material
version: 1
clearcoat: 1
clearcoatRoughness: 0.2
clearcoatMap:
  texture: textures/flakes.png
  repeat: true
clearcoatRoughnessMap:
  texture: textures/wear.png
transmission: 0.5
transmissionMap:
  texture: textures/glass_mask.png
  repeat: false
normalMap:
  texture: textures/detail_normal.png
  repeat: true
repeat: false
shading: toon
toon:
  rim: 0.6
  rimColor: '#ff4040'
  rimThreshold: 0.5
  rimSmoothness: 0
  ramp: textures/skin_ramp.png
sheen:
  color: '#ffffff'
  colorMap:
    texture: textures/weave.png
  roughnessMap:
    texture: textures/weave_rough.png
`)
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if m.ClearcoatMap == nil || m.ClearcoatMap.Texture != "textures/flakes.png" || m.ClearcoatMap.Repeat == nil || !*m.ClearcoatMap.Repeat {
		t.Fatalf("clearcoatMap = %+v, want textures/flakes.png repeating", m.ClearcoatMap)
	}
	if m.TransmissionMap == nil || m.TransmissionMap.Repeat == nil || *m.TransmissionMap.Repeat {
		t.Fatalf("transmissionMap = %+v, want clamped", m.TransmissionMap)
	}
	if m.Sheen == nil || m.Sheen.ColorMap == nil || m.Sheen.RoughnessMap == nil || m.ClearcoatRoughnessMap == nil {
		t.Fatalf("layer maps = %+v / %+v, want all set", m.Sheen, m.ClearcoatRoughnessMap)
	}
	if m.Toon.Ramp != "textures/skin_ramp.png" || m.Toon.RimColor != "#ff4040" || m.Toon.EffectiveRimThreshold() != 0.5 || m.Toon.RimSmoothness == nil || m.Toon.EffectiveRimSmoothness() != 0 {
		t.Fatalf("toon = %+v, want the file's ramp and rim", m.Toon)
	}
	encoded, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != string(data) {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", encoded, data)
	}
	plain := resource.ToonSettings{}
	if plain.EffectiveRimThreshold() != resource.DefaultToonRimThreshold || plain.EffectiveRimSmoothness() != resource.DefaultToonRimSmoothness {
		t.Fatalf("unset rim edge = %v, %v, want the defaults", plain.EffectiveRimThreshold(), plain.EffectiveRimSmoothness())
	}
}

// TestMaterialLayerMapsAndToonRimRefuseBadValues checks the field each invalid new control is reported at.
func TestMaterialLayerMapsAndToonRimRefuseBadValues(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"bad ramp path", "toon:\n  ramp: ../ramp.png\n", "toon.ramp"},
		{"bad rim color", "toon:\n  rimColor: notacolor\n", "toon.rimColor"},
		{"rim threshold above 1", "toon:\n  rimThreshold: 1.5\n", "toon.rimThreshold"},
		{"NaN rim threshold", "toon:\n  rimThreshold: .nan\n", "toon.rimThreshold"},
		{"rim smoothness above 0.5", "toon:\n  rimSmoothness: 0.6\n", "toon.rimSmoothness"},
		{"unknown ramp range", "toon:\n  rampRange: half\n", "toon.rampRange"},
		{"rim lighting mix above 1", "toon:\n  rimLightingMix: 1.5\n", "toon.rimLightingMix"},
		{"negative rim smoothness", "toon:\n  rimSmoothness: -0.1\n", "toon.rimSmoothness"},
		{"clearcoat map without texture", "clearcoatMap:\n  repeat: true\n", "clearcoatMap.texture"},
		{"clearcoat map scale", "clearcoatMap:\n  texture: textures/c.png\n  scale: 2\n", "clearcoatMap.scale"},
		{"clearcoat roughness map strength", "clearcoatRoughnessMap:\n  texture: textures/c.png\n  strength: 2\n", "clearcoatRoughnessMap.strength"},
		{"bad transmission map path", "transmissionMap:\n  texture: /abs.png\n", "transmissionMap.texture"},
		{"bad sheen color map path", "sheen:\n  colorMap:\n    texture: ../x.png\n", "sheen.colorMap.texture"},
		{"sheen roughness map scale", "sheen:\n  roughnessMap:\n    texture: textures/r.png\n    scale: 1\n", "sheen.roughnessMap.scale"},
		{"shader with clearcoat map", "shader: shaders/x.wgsl\nclearcoatMap:\n  texture: textures/c.png\n", "clearcoatMap"},
		{"shader with transmission map", "shader: shaders/x.wgsl\ntransmissionMap:\n  texture: textures/c.png\n", "transmissionMap"},
	} {
		_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != tc.field {
			t.Fatalf("%s: Parse = %v, want a *loaderr.Error at %s", tc.name, err, tc.field)
		}
	}
	if _, err := resource.Parse([]byte("type: material\nversion: 1\ntoon:\n  rimThreshold: 0\n  rimSmoothness: 0.5\n")); err != nil {
		t.Fatalf("boundary rim edge: %v", err)
	}
}

// TestCloneMaterialDeepCopiesLayerMapsAndToonRim checks that Clone gives the copy its own layer maps, map repeat and toon rim edge.
func TestCloneMaterialDeepCopiesLayerMapsAndToonRim(t *testing.T) {
	on, edge, soft := true, float32(0.5), float32(0.1)
	orig := &resource.Material{
		Header:          resource.NewHeader(resource.KindMaterial),
		ClearcoatMap:    &resource.TextureMap{Texture: "c.png", Repeat: &on},
		TransmissionMap: &resource.TextureMap{Texture: "t.png"},
		Sheen:           &resource.SheenSettings{ColorMap: &resource.TextureMap{Texture: "s.png"}},
		Toon:            resource.ToonSettings{RimThreshold: &edge, RimSmoothness: &soft, Ramp: "r.png"},
	}
	cp := resource.Clone(orig)
	if cp.ClearcoatMap == orig.ClearcoatMap || cp.ClearcoatMap.Repeat == orig.ClearcoatMap.Repeat || cp.TransmissionMap == orig.TransmissionMap || cp.Sheen.ColorMap == orig.Sheen.ColorMap || cp.Toon.RimThreshold == orig.Toon.RimThreshold || cp.Toon.RimSmoothness == orig.Toon.RimSmoothness {
		t.Fatal("Clone shares a layer map or toon rim control with the original")
	}
	if *cp.ClearcoatMap.Repeat != true || cp.Sheen.ColorMap.Texture != "s.png" || *cp.Toon.RimThreshold != 0.5 || cp.Toon.Ramp != "r.png" {
		t.Fatalf("Clone = %+v, want the original's values", cp)
	}
}
