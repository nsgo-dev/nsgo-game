package resource_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestMaterialMapsRoundTripAndValidation(t *testing.T) {
	data := []byte(`type: material
version: 1
baseColor: '#ffffff'
transmission: 0.8
ior: 1.5
normalMap:
  texture: textures/wall_normal.png
  scale: 0.7
ormMap: textures/wall_orm.png
emissiveMap:
  texture: textures/runes.png
  strength: 2
alpha:
  mode: cutout
  cutoff: 0.5
cull: back
depth:
  write: auto
  test: true
uv:
  scale: [4, 4]
  offset: [0, 0]
  triplanar: true
filter: linearMipmap
repeat: true
vertexColors: true
shading: pbr
toon:
  bands: 3
  rim: 0.4
  faceShadow:
    texture: textures/face_sdf.png
    forward: [0, 0, 1]
    right: [-1, 0, 0]
    node: Head
    smoothness: 0.05
`)
	r, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if r.Transmission != 0.8 || r.IOR != 1.5 || r.NormalMap == nil || r.NormalMap.Texture != "textures/wall_normal.png" || r.Alpha.Mode != "cutout" || !r.UV.Triplanar {
		t.Fatalf("fields not decoded: %#v", r)
	}
	encoded, err := resource.Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := resource.ParseAs[*resource.Material](encoded)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) == "" || r2.EmissiveMap == nil || r2.Toon.Bands != 3 {
		t.Fatalf("round trip lost fields: %s", encoded)
	}
	if f := r2.Toon.FaceShadow; f == nil || f.Texture != "textures/face_sdf.png" || f.Forward == nil || *f.Forward != [3]float32{0, 0, 1} || f.Right == nil || *f.Right != [3]float32{-1, 0, 0} || f.Node != "Head" || f.Smoothness != 0.05 {
		t.Fatalf("round trip face shadow = %+v, want the file's", r2.Toon.FaceShadow)
	}
	again, err := resource.Encode(r2)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(encoded) {
		t.Fatalf("second encode differs:\n%s\nfirst:\n%s", again, encoded)
	}
}

// TestMaterialAcceptsBoundaryToonControls checks that the inclusive ends of toon.smoothness and toon.threshold, and a valid toon.shadowColor, parse.
func TestMaterialAcceptsBoundaryToonControls(t *testing.T) {
	for _, extra := range []string{
		"toon:\n  smoothness: 0.5\n  threshold: -1\n",
		"toon:\n  smoothness: 0\n  threshold: 0.999\n  shadowColor: \"#6a7fb0\"\n  shadowColorKeyOnly: true\n",
		"toon:\n  specular: \"#ffffff\"\n  specularSize: 1\n  specularSmoothness: 0.5\n  specularStrands: true\n",
		"toon:\n  specular: \"#ffe0c0\"\n  specularSize: 0\n  specularSmoothness: 0\n",
		"toon:\n  faceShadow:\n    texture: textures/face_sdf.png\n",
		"toon:\n  faceShadow:\n    texture: textures/face_sdf.png\n    forward: [1, 0, 0]\n    right: [0, 0, 2]\n    node: Head\n    smoothness: 0.5\n",
	} {
		if _, err := resource.Parse([]byte("type: material\nversion: 1\n" + extra)); err != nil {
			t.Fatalf("Parse(%q) = %v, want nil", extra, err)
		}
	}
}

func TestMaterialMapsRejectUnknownAndBadPaths(t *testing.T) {
	if _, err := resource.Parse([]byte("type: material\nversion: 1\nnormalMap:\n  texture: ../bad.png\n")); err == nil {
		t.Fatal("expected invalid texture path")
	}
	if _, err := resource.Parse([]byte("type: material\nversion: 1\nshading: wire\n")); err == nil {
		t.Fatal("expected invalid shading")
	}
	if _, err := resource.Parse([]byte("type: material\nversion: 1\nunknown: true\n")); err == nil {
		t.Fatal("expected unknown field")
	}
}

func TestMaterialAcceptsBoundaryTransmissionAndIOR(t *testing.T) {
	for _, extra := range []string{"transmission: 0\nior: 1\n", "transmission: 1\nior: 1\n"} {
		if _, err := resource.Parse([]byte("type: material\nversion: 1\n" + extra)); err != nil {
			t.Fatalf("Parse(%q) = %v, want nil", extra, err)
		}
	}
}

func TestMaterialMapsRefuseNonFiniteControls(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"transmission above 1", "transmission: 2\n", "transmission"},
		{"invalid ior", "ior: 0.5\n", "ior"},
		{"negative transmission", "transmission: -0.1\n", "transmission"},
		{"NaN transmission", "transmission: .nan\n", "transmission"},
		{"infinite transmission", "transmission: .inf\n", "transmission"},
		{"negative ior", "ior: -1\n", "ior"},
		{"NaN ior", "ior: .nan\n", "ior"},
		{"infinite ior", "ior: .inf\n", "ior"},
		{"NaN normal scale", "normalMap:\n  texture: textures/n.png\n  scale: .nan\n", "normalMap.scale"},
		{"negative emission strength", "emissiveMap:\n  texture: textures/e.png\n  strength: -1\n", "emissiveMap.strength"},
		{"negative emissive strength", "emissive: '#ffd28a'\nemissiveStrength: -0.5\n", "emissiveStrength"},
		{"NaN emissive strength", "emissive: '#ffd28a'\nemissiveStrength: .nan\n", "emissiveStrength"},
		{"infinite emissive strength", "emissive: '#ffd28a'\nemissiveStrength: .inf\n", "emissiveStrength"},
		{"NaN toon bands", "toon:\n  bands: .nan\n", "toon.bands"},
		{"toon rim above 1", "toon:\n  rim: 2\n", "toon.rim"},
		{"NaN toon smoothness", "toon:\n  smoothness: .nan\n", "toon.smoothness"},
		{"toon smoothness above 0.5", "toon:\n  smoothness: 0.6\n", "toon.smoothness"},
		{"negative toon smoothness", "toon:\n  smoothness: -0.1\n", "toon.smoothness"},
		{"toon threshold of 1", "toon:\n  threshold: 1\n", "toon.threshold"},
		{"toon threshold below -1", "toon:\n  threshold: -1.5\n", "toon.threshold"},
		{"NaN toon threshold", "toon:\n  threshold: .nan\n", "toon.threshold"},
		{"invalid toon shadow color", "toon:\n  shadowColor: notacolor\n", "toon.shadowColor"},
		{"invalid toon specular", "toon:\n  specular: notacolor\n", "toon.specular"},
		{"toon specular size above 1", "toon:\n  specularSize: 1.5\n", "toon.specularSize"},
		{"NaN toon specular size", "toon:\n  specularSize: .nan\n", "toon.specularSize"},
		{"toon specular smoothness above 0.5", "toon:\n  specularSmoothness: 0.6\n", "toon.specularSmoothness"},
		{"negative toon specular smoothness", "toon:\n  specularSmoothness: -0.1\n", "toon.specularSmoothness"},
		{"face shadow without texture", "toon:\n  faceShadow:\n    smoothness: 0.1\n", "toon.faceShadow.texture"},
		{"face shadow texture outside the project", "toon:\n  faceShadow:\n    texture: ../face.png\n", "toon.faceShadow.texture"},
		{"zero face shadow forward", "toon:\n  faceShadow:\n    texture: f.png\n    forward: [0, 0, 0]\n", "toon.faceShadow.forward"},
		{"NaN face shadow right", "toon:\n  faceShadow:\n    texture: f.png\n    right: [.nan, 0, 0]\n", "toon.faceShadow.right"},
		{"face shadow right along forward", "toon:\n  faceShadow:\n    texture: f.png\n    forward: [0, 0, 1]\n    right: [0, 0, -3]\n", "toon.faceShadow.right"},
		{"face shadow right along the default forward", "toon:\n  faceShadow:\n    texture: f.png\n    right: [0, 0, 1]\n", "toon.faceShadow.right"},
		{"face shadow smoothness above 0.5", "toon:\n  faceShadow:\n    texture: f.png\n    smoothness: 0.6\n", "toon.faceShadow.smoothness"},
		{"infinite uv offset", "uv:\n  offset: [0, .inf]\n", "uv.offset[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
}

// TestMaterialMapsRefuseORMWithSeparateMaps checks that ormMap cannot be combined with metallicMap or roughnessMap, since it already holds both, while the separate maps together are accepted.
func TestMaterialMapsRefuseORMWithSeparateMaps(t *testing.T) {
	for _, field := range []string{"metallicMap", "roughnessMap"} {
		_, err := resource.Parse([]byte("type: material\nversion: 1\normMap: textures/orm.png\n" + field + ": textures/m.png\n"))
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != field {
			t.Errorf("ormMap with %s: Parse error = %v, want a *loaderr.Error for field %s", field, err, field)
		}
	}
	if _, err := resource.Parse([]byte("type: material\nversion: 1\nmetallicMap: textures/m.png\nroughnessMap: textures/r.png\n")); err != nil {
		t.Errorf("metallicMap with roughnessMap: %v", err)
	}
}

// TestMaterialEmissiveStrengthRoundTripAndDefault checks that emissiveStrength decodes, survives an encode and parse unchanged, accepts 0, and defaults to 1 when omitted.
func TestMaterialEmissiveStrengthRoundTripAndDefault(t *testing.T) {
	data := []byte("type: material\nversion: 1\nemissive: '#ffd28a'\nemissiveStrength: 2.5\n")
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if m.EmissiveStrength == nil || *m.EmissiveStrength != 2.5 || m.EffectiveEmissiveStrength() != 2.5 {
		t.Fatalf("EmissiveStrength = %v, want 2.5", m.EmissiveStrength)
	}
	encoded, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.ParseAs[*resource.Material](encoded)
	if err != nil {
		t.Fatalf("parse encoded: %v\n%s", err, encoded)
	}
	if !strings.Contains(string(encoded), "emissive: '#ffd28a'\nemissiveStrength: 2.5\n") || again.EmissiveStrength == nil || *again.EmissiveStrength != 2.5 {
		t.Fatalf("round trip lost emissiveStrength:\n%s", encoded)
	}
	zero, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nemissive: '#ffd28a'\nemissiveStrength: 0\n"))
	if err != nil {
		t.Fatalf("emissiveStrength 0: %v", err)
	}
	if zero.EmissiveStrength == nil || zero.EffectiveEmissiveStrength() != 0 {
		t.Fatalf("emissiveStrength 0 decoded as %v, want an explicit 0", zero.EmissiveStrength)
	}
	plain, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\nemissive: '#ffd28a'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if plain.EmissiveStrength != nil || plain.EffectiveEmissiveStrength() != 1 {
		t.Fatalf("omitted emissiveStrength = %v (effective %v), want nil and 1", plain.EmissiveStrength, plain.EffectiveEmissiveStrength())
	}
}
