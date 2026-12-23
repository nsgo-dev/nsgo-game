package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestLightLinearColorPrecisionAndExportGLB(t *testing.T) {
	const sceneYAML = `version: 4
environment:
  hemisphere:
    skyColorLinear: [0.8123, 0.4417, 0.1009]
    groundColorLinear: [0.0213, 0.0157, 0.0089]
layers:
  - name: world
    objects:
      - id: box
        mesh: box
      - id: sun_tuple
        light:
          kind: directional
          colorLinear: [0.8123, 0.4417, 0.1009]
          intensity: 2
      - id: bulb_css
        "y": 2
        light:
          kind: point
          color: "color(srgb-linear 0.8123 0.4417 0.1009)"
          intensity: 3
          range: 10
      - id: hemi_obj
        light:
          kind: hemisphere
          colorLinear: [0.7123, 0.6417, 0.5009]
          groundColorLinear: [0.0513, 0.0417, 0.0309]
      - id: legacy_hex
        x: 2
        light:
          kind: point
          color: "#ffffff"
`
	built := buildYAML(t, sceneYAML, nil)

	want := math3d.Vec3{X: 0.8123, Y: 0.4417, Z: 0.1009}
	wantEnvGround := math3d.Vec3{X: 0.0213, Y: 0.0157, Z: 0.0089}
	wantHemiSky := math3d.Vec3{X: 0.7123, Y: 0.6417, Z: 0.5009}
	wantHemiGround := math3d.Vec3{X: 0.0513, Y: 0.0417, Z: 0.0309}

	if built.Environment.Hemisphere.SkyColor != want {
		t.Fatalf("Environment.Hemisphere.SkyColor = %v, want %v", built.Environment.Hemisphere.SkyColor, want)
	}
	if built.Environment.Hemisphere.GroundColor != wantEnvGround {
		t.Fatalf("Environment.Hemisphere.GroundColor = %v, want %v", built.Environment.Hemisphere.GroundColor, wantEnvGround)
	}

	rig := built.LightRig()
	if len(rig.Directional) != 1 || rig.Directional[0].Color != want {
		t.Fatalf("LightRig directional color = %+v, want %v", rig.Directional, want)
	}
	if len(rig.Point) != 2 || rig.Point[0].Color != want {
		t.Fatalf("LightRig point[0] color = %+v, want %v", rig.Point, want)
	}
	if rig.Point[1].Color != math3d.Vec3One() {
		t.Fatalf("LightRig legacy hex point[1] color = %v, want (1, 1, 1)", rig.Point[1].Color)
	}
	if rig.Hemisphere.SkyColor != wantHemiSky || rig.Hemisphere.GroundColor != wantHemiGround {
		t.Fatalf("LightRig hemisphere = sky %v ground %v, want sky %v ground %v",
			rig.Hemisphere.SkyColor, rig.Hemisphere.GroundColor, wantHemiSky, wantHemiGround)
	}

	// ExportGLB KHR_lights_punctual must preserve exact float32 precision without 8-bit sRGB quantization.
	glb := exportBytes(t, built, scenemodel.ExportOptions{Lights: true})
	loaded, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	byName := map[string]gltf.Light{}
	for _, l := range loaded.Lights {
		byName[l.Name] = l
	}
	wantArr := [3]float32{0.8123, 0.4417, 0.1009}
	for _, name := range []string{"sun_tuple", "bulb_css"} {
		gl, ok := byName[name]
		if !ok {
			t.Fatalf("exported GLB missing light %q", name)
		}
		if gl.Color != wantArr {
			t.Fatalf("exported KHR_lights_punctual %q color = %v, want exact %v", name, gl.Color, wantArr)
		}
	}
	if gl := byName["legacy_hex"]; gl.Color != [3]float32{1, 1, 1} {
		t.Fatalf("exported legacy_hex color = %v, want [1 1 1]", gl.Color)
	}

	// Ensure LightDoc with colorLinear still passes Validate after Build.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "pt",
				Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, ColorLinear: &wantArr},
			}},
		}},
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}
