package sceneformat_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLightColorLinearRoundTripAndValidation(t *testing.T) {
	yamlSrc := `version: 4
environment:
  hemisphere:
    skyColorLinear: [0.8123, 0.4417, 0.1009]
    groundColorLinear: [0.0213, 0.0157, 0.0089]
layers:
  - name: world
    objects:
      - id: key
        light:
          kind: point
          colorLinear: [0.8123, 0.4417, 0.1009]
          intensity: 2
      - id: css_linear
        light:
          kind: directional
          color: "color(srgb-linear 0.8123 0.4417 0.1009)"
      - id: hemi
        light:
          kind: hemisphere
          colorLinear: [0.7123, 0.8417, 0.9009]
          groundColorLinear: [0.0513, 0.0417, 0.0309]
      - id: legacy
        light:
          kind: point
          color: "#ff8040"
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := [3]float32{0.8123, 0.4417, 0.1009}
	wantEnvGround := [3]float32{0.0213, 0.0157, 0.0089}
	wantHemiSky := [3]float32{0.7123, 0.8417, 0.9009}
	wantHemiGround := [3]float32{0.0513, 0.0417, 0.0309}

	if doc.Environment.Hemisphere.SkyColorLinear == nil || *doc.Environment.Hemisphere.SkyColorLinear != want {
		t.Fatalf("env hemisphere SkyColorLinear = %v, want %v", doc.Environment.Hemisphere.SkyColorLinear, want)
	}
	if doc.Environment.Hemisphere.GroundColorLinear == nil || *doc.Environment.Hemisphere.GroundColorLinear != wantEnvGround {
		t.Fatalf("env hemisphere GroundColorLinear = %v, want %v", doc.Environment.Hemisphere.GroundColorLinear, wantEnvGround)
	}
	objs := doc.Layers[0].Objects
	if objs[0].Light.ColorLinear == nil || *objs[0].Light.ColorLinear != want {
		t.Fatalf("key ColorLinear = %v, want %v", objs[0].Light.ColorLinear, want)
	}
	if objs[1].Light.Color != "color(srgb-linear 0.8123 0.4417 0.1009)" {
		t.Fatalf("css_linear Color = %q", objs[1].Light.Color)
	}
	if objs[2].Light.ColorLinear == nil || *objs[2].Light.ColorLinear != wantHemiSky {
		t.Fatalf("hemi ColorLinear = %v, want %v", objs[2].Light.ColorLinear, wantHemiSky)
	}
	if objs[2].Light.GroundColorLinear == nil || *objs[2].Light.GroundColorLinear != wantHemiGround {
		t.Fatalf("hemi GroundColorLinear = %v, want %v", objs[2].Light.GroundColorLinear, wantHemiGround)
	}

	// Clone independence.
	cloned := doc.Clone()
	(*cloned.Layers[0].Objects[0].Light.ColorLinear)[0] = 0
	if (*doc.Layers[0].Objects[0].Light.ColorLinear)[0] != 0.8123 {
		t.Fatal("LightDoc.Clone aliased ColorLinear")
	}
	(*cloned.Environment.Hemisphere.SkyColorLinear)[0] = 0
	if (*doc.Environment.Hemisphere.SkyColorLinear)[0] != 0.8123 {
		t.Fatal("HemisphereDoc.Clone aliased SkyColorLinear")
	}

	// Deterministic Encode/Parse round-trip.
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	if *doc2.Layers[0].Objects[0].Light.ColorLinear != want {
		t.Fatalf("round-trip ColorLinear = %v, want %v", *doc2.Layers[0].Objects[0].Light.ColorLinear, want)
	}
	if *doc2.Layers[0].Objects[2].Light.GroundColorLinear != wantHemiGround {
		t.Fatalf("round-trip GroundColorLinear = %v, want %v", *doc2.Layers[0].Objects[2].Light.GroundColorLinear, wantHemiGround)
	}

	// LightmapSceneHash reacts to ColorLinear / GroundColorLinear / SkyColorLinear changes.
	h0 := sceneformat.LightmapSceneHash(doc)
	mod := doc.Clone()
	(*mod.Layers[0].Objects[0].Light.ColorLinear)[0] = 0.8124
	if h1 := sceneformat.LightmapSceneHash(mod); h1 == h0 {
		t.Fatal("LightmapSceneHash ignored LightDoc.ColorLinear change")
	}
	mod2 := doc.Clone()
	(*mod2.Layers[0].Objects[2].Light.GroundColorLinear)[2] = 0.0310
	if h2 := sceneformat.LightmapSceneHash(mod2); h2 == h0 {
		t.Fatal("LightmapSceneHash ignored LightDoc.GroundColorLinear change")
	}
	mod3 := doc.Clone()
	(*mod3.Environment.Hemisphere.SkyColorLinear)[1] = 0.4418
	if h3 := sceneformat.LightmapSceneHash(mod3); h3 == h0 {
		t.Fatal("LightmapSceneHash ignored HemisphereDoc.SkyColorLinear change")
	}
}

func TestLightColorLinearValidationErrors(t *testing.T) {
	fieldCases := map[string]struct {
		yaml string
		path string
	}{
		"both color and colorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, color: '#ffffff', colorLinear: [1, 1, 1]}\n",
			path: "layers.0.objects.0.light.colorLinear",
		},
		"negative colorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, colorLinear: [0.5, -0.01, 0.5]}\n",
			path: "layers.0.objects.0.light.colorLinear.1",
		},
		"nan colorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, colorLinear: [.nan, 0.5, 0.5]}\n",
			path: "layers.0.objects.0.light.colorLinear.0",
		},
		"inf colorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, colorLinear: [0.5, 0.5, .inf]}\n",
			path: "layers.0.objects.0.light.colorLinear.2",
		},
		"both groundColor and groundColorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: hemisphere, groundColor: '#222222', groundColorLinear: [0.1, 0.1, 0.1]}\n",
			path: "layers.0.objects.0.light.groundColorLinear",
		},
		"groundColorLinear on point light": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, groundColorLinear: [0.1, 0.1, 0.1]}\n",
			path: "layers.0.objects.0.light.groundColorLinear",
		},
		"negative groundColorLinear": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: hemisphere, groundColorLinear: [0.1, 0.1, -0.1]}\n",
			path: "layers.0.objects.0.light.groundColorLinear.2",
		},
		"negative color(srgb-linear)": {
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, color: 'color(srgb-linear -0.1 0.5 0.5)'}\n",
			path: "layers.0.objects.0.light.color",
		},
		"env hemisphere both skyColor and skyColorLinear": {
			yaml: "version: 4\nenvironment:\n  hemisphere: {skyColor: '#ffffff', skyColorLinear: [1, 1, 1]}\n",
			path: "environment.hemisphere.skyColorLinear",
		},
		"env hemisphere both groundColor and groundColorLinear": {
			yaml: "version: 4\nenvironment:\n  hemisphere: {groundColor: '#222222', groundColorLinear: [0.1, 0.1, 0.1]}\n",
			path: "environment.hemisphere.groundColorLinear",
		},
		"env hemisphere negative skyColorLinear": {
			yaml: "version: 4\nenvironment:\n  hemisphere: {skyColorLinear: [0.5, -0.5, 0.5]}\n",
			path: "environment.hemisphere.skyColorLinear.1",
		},
	}
	for name, tc := range fieldCases {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse error = %v, want FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.path {
				t.Fatalf("FieldError path = %s, want %s (%v)", got, tc.path, err)
			}
		})
	}

	// Non-3-element YAML sequences must be rejected.
	for name, seq := range map[string]string{
		"empty":  "[]",
		"two":    "[0.5, 0.5]",
		"four":   "[0.5, 0.5, 0.5, 0.5]",
		"scalar": "0.5",
	} {
		t.Run("bad tuple "+name, func(t *testing.T) {
			src := "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        light: {kind: point, colorLinear: " + seq + "}\n"
			if _, err := sceneformat.Parse([]byte(src)); err == nil {
				t.Fatalf("Parse accepted colorLinear: %s", seq)
			}
		})
	}
}
