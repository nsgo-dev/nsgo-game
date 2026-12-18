package sceneformat_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestFogVolumeRoundTripValidationAndMerge(t *testing.T) {
	yamlSrc := `version: 4
name: fog-volumes
layers:
  - name: world
    objects:
      - id: swamp-mist
        x: 2
        y: 1
        posZ: -5
        scaleX: 10
        scaleY: 3
        scaleZ: 8
        fogVolume:
          shape: box
          density: 0.3
          color: '#9aa'
          emission: '#000'
          heightFalloff: 0.5
          edgeFade: 0.2
          anisotropy: 0.35
      - id: portal-glow
        scaleX: 4
        scaleY: 4
        scaleZ: 4
        fogVolume:
          shape: ellipsoid
          density: 0.6
          color: '#5577cc'
          emission: '#220044'
          edgeFade: 0.25
      - id: shaft-column
        scaleX: 3
        scaleY: 6
        scaleZ: 3
        fogVolume:
          shape: cylinder
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Deterministic round-trip through Encode -> Parse -> Encode.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("non-deterministic round-trip:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	fv0 := doc2.Layers[0].Objects[0].FogVolume
	if fv0 == nil || fv0.EffectiveShape() != sceneformat.FogVolumeBox || fv0.EffectiveDensity() != 0.3 ||
		fv0.EffectiveColor() != "#9aa" || fv0.EffectiveEmission() != "#000" ||
		fv0.HeightFalloff != 0.5 || fv0.EdgeFade != 0.2 || fv0.Anisotropy != 0.35 {
		t.Fatalf("unexpected swamp-mist FogVolume: %+v", fv0)
	}
	fv2 := doc2.Layers[0].Objects[2].FogVolume
	if fv2 == nil || fv2.EffectiveShape() != sceneformat.FogVolumeCylinder || fv2.EffectiveDensity() != sceneformat.DefaultFogVolumeDensity ||
		fv2.EffectiveColor() != "#ffffff" || fv2.EffectiveEmission() != "#000000" {
		t.Fatalf("unexpected shaft-column defaults: %+v", fv2)
	}

	// Unknown field inside fogVolume must be refused (KnownFields(true)).
	badUnknown := strings.Replace(yamlSrc, "edgeFade: 0.2", "edgeFade: 0.2\n          bogusField: 1", 1)
	if _, err := sceneformat.Parse([]byte(badUnknown)); err == nil {
		t.Fatal("expected Parse to reject unknown field inside fogVolume")
	}

	// Version 3 rejects fogVolume.
	v3 := strings.Replace(yamlSrc, "version: 4", "version: 3", 1)
	if _, err := sceneformat.Parse([]byte(v3)); err == nil {
		t.Fatal("expected version 3 scene to reject fogVolume")
	}

	// Validation error cases.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	invalidCases := []struct {
		name string
		fv   sceneformat.FogVolumeDoc
	}{
		{"bad shape", sceneformat.FogVolumeDoc{Shape: "cone"}},
		{"neg density", sceneformat.FogVolumeDoc{Density: sceneformat.Float32(-0.1)}},
		{"nan density", sceneformat.FogVolumeDoc{Density: &nan}},
		{"inf density", sceneformat.FogVolumeDoc{Density: &inf}},
		{"bad color", sceneformat.FogVolumeDoc{Color: "not-a-color"}},
		{"bad emission", sceneformat.FogVolumeDoc{Emission: "###"}},
		{"neg falloff", sceneformat.FogVolumeDoc{HeightFalloff: -1}},
		{"nan falloff", sceneformat.FogVolumeDoc{HeightFalloff: nan}},
		{"neg edgeFade", sceneformat.FogVolumeDoc{EdgeFade: -0.1}},
		{"anisotropy > 1", sceneformat.FogVolumeDoc{Anisotropy: 1.5}},
		{"anisotropy < -1", sceneformat.FogVolumeDoc{Anisotropy: -1.5}},
		{"nan anisotropy", sceneformat.FogVolumeDoc{Anisotropy: nan}},
	}
	for _, tc := range invalidCases {
		obj := &sceneformat.ObjectDoc{ID: "bad", FogVolume: &tc.fv}
		if err := sceneformat.CheckObjectFogVolume(obj); err == nil {
			t.Errorf("%s: CheckObjectFogVolume succeeded, want error", tc.name)
		}
	}

	// 3-way merge combines independent field edits cleanly.
	base := doc2
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[0].FogVolume.Density = sceneformat.Float32(0.8)
	theirs.Layers[0].Objects[0].FogVolume.EdgeFade = 0.45
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	merged := res.Doc.Layers[0].Objects[0].FogVolume
	if merged.EffectiveDensity() != 0.8 || merged.EdgeFade != 0.45 {
		t.Fatalf("merged FogVolume = %+v, want density=0.8 edgeFade=0.45", merged)
	}
}
