package resource_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

const gltfFieldsMaterial = `type: material
version: 1
texture: textures/c.png
textureUV: {uvSet: 1, scale: [2, 2], rotation: 0.5}
clearcoatNormalMap: {texture: textures/ccn.png, scale: 0.5}
ormMap: textures/orm.png
ormMapUV: {offset: [0.5, 0]}
normalMap: {texture: textures/n.png, uvSet: 1, uv: {scale: [4, 4]}}
anisotropy: {strength: 0.5, map: {texture: textures/a.png}}
specular: {factor: 0.5, color: '#ff8800', map: {texture: textures/s.png}, colorMap: {texture: textures/sc.png}}
volume: {thickness: 0.2, thicknessMap: {texture: textures/t.png}, attenuationColor: '#88ff88', attenuationDistance: 3}
`

// TestMaterialGLTFFieldsRoundTripAndClone checks that the per-texture UVs, clear coat normal, anisotropy, specular and volume fields save and load unchanged, and that Clone shares no pointer with the original (#5066).
func TestMaterialGLTFFieldsRoundTripAndClone(t *testing.T) {
	m, err := resource.ParseAs[*resource.Material]([]byte(gltfFieldsMaterial))
	if err != nil {
		t.Fatal(err)
	}
	if m.TextureUV.UVSet != 1 || m.TextureUV.Scale != [2]float32{2, 2} || m.TextureUV.Rotation != 0.5 || m.NormalMap.UV.Scale != [2]float32{4, 4} || *m.Volume.AttenuationDistance != 3 {
		t.Fatalf("decoded %+v %+v %+v", m.TextureUV, m.NormalMap, m.Volume)
	}
	data, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(m, again) {
		t.Fatalf("round trip changed the material:\n%s", data)
	}
	var paths []string
	for _, l := range m.LayerMaps() {
		paths = append(paths, l.Map.Texture)
	}
	if want := []string{"textures/ccn.png", "textures/a.png", "textures/s.png", "textures/sc.png", "textures/t.png"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("LayerMaps = %v, want %v", paths, want)
	}
	c := resource.Clone(m)
	c.TextureUV.UVSet, c.ORMMapUV.UVSet = 0, 1
	c.NormalMap.UV.Rotation = 1
	c.ClearcoatNormalMap.Texture, c.Anisotropy.Map.Texture, c.Specular.Map.Texture, c.Specular.ColorMap.Texture, c.Volume.ThicknessMap.Texture = "x", "x", "x", "x", "x"
	*c.Specular.Factor, *c.Volume.AttenuationDistance = 1, 9
	if !reflect.DeepEqual(m, again) {
		t.Fatal("changing the clone changed the original")
	}
}

// TestMaterialGLTFFieldsRefuseBadValues checks the field each invalid value is reported at (#5066).
func TestMaterialGLTFFieldsRefuseBadValues(t *testing.T) {
	for _, tc := range []struct{ extra, field string }{
		{"texture: t.png\ntextureUV: {uvSet: 2}\n", "textureUV.uvSet"},
		{"texture: t.png\ntextureUV: {scale: [.inf, 1]}\n", "textureUV.scale[0]"},
		{"ormMap: t.png\normMapUV: {uvSet: -1}\n", "ormMapUV.uvSet"},
		{"normalMap: {texture: t.png, uvSet: 2}\n", "normalMap.uvSet"},
		{"emissiveMap: {texture: t.png, uv: {rotation: .nan}}\n", "emissiveMap.uv.rotation"},
		{"uv: {triplanar: true}\nnormalMap: {texture: t.png, uvSet: 1}\n", "normalMap.uvSet"},
		{"clearcoatMap: {texture: t.png, uvSet: 1}\n", "clearcoatMap.uvSet"},
		{"clearcoatNormalMap: {texture: t.png, uv: {scale: [2, 2]}}\n", "clearcoatNormalMap.uv"},
		{"clearcoatNormalMap: {texture: t.png, strength: 1}\n", "clearcoatNormalMap.strength"},
		{"anisotropy: {map: {texture: t.png, scale: 1}}\n", "anisotropy.map.scale"},
		{"specular: {factor: 1.5}\n", "specular.factor"},
		{"specular: {color: nope}\n", "specular.color"},
		{"volume: {thickness: -1}\n", "volume.thickness"},
		{"volume: {attenuationDistance: 0}\n", "volume.attenuationDistance"},
		{"volume: {attenuationDistance: -2}\n", "volume.attenuationDistance"},
		{"volume: {attenuationColor: nope}\n", "volume.attenuationColor"},
		{"shader: s.wgsl\nvolume: {thickness: 1}\n", "volume"},
		{"shader: s.wgsl\nspecular: {factor: 1}\n", "specular"},
	} {
		_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != tc.field {
			t.Errorf("%q: Parse = %v, want an error at %s", tc.extra, err, tc.field)
		}
	}
}
