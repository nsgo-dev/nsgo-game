package scenemodel_test

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// runtimeEnvSceneYAML is a small lit scene whose sky, fog and exposure the runtime environment tests change; the %s verbs take the sky block, fog color, fog density and exposure.
const runtimeEnvSceneYAML = `version: 4
name: runtime-environment
environment:
  sky: %s
  iblIntensity: 0
  ambientColor: '#a8b8d0'
  ambientIntensity: 0.3
  fog:
    mode: exp
    color: '%s'
    density: %s
  tonemapping: aces
  exposure: %s
layers:
  - name: world
    objects:
      - id: cam
        y: 1.5
        posZ: 6
        rotX: -0.1
        camera:
          fov: 60
          near: 0.1
          far: 60
          current: true
      - id: sun
        rotX: -0.7
        rotY: -0.4
        light:
          kind: directional
          color: '#fff0d8'
          intensity: 2
      - id: floor
        y: -0.1
        posZ: -4
        scaleX: 20
        scaleY: 0.2
        scaleZ: 20
        mesh: box
      - id: block
        y: 0.8
        posZ: -2
        mesh: box
`

func runtimeEnvDoc(t *testing.T, sky, fogColor, density, exposure string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse(fmt.Appendf(nil, runtimeEnvSceneYAML, sky, fogColor, density, exposure))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// TestRendererFollowsRuntimeEnvironmentChanges checks that a renderer created for one scene draws what a fresh renderer draws for another once the game copies the other scene's gradient sky (SetGradientSky), fog and exposure into the first scene's environment, on both the direct and the HDR tone map paths.
func TestRendererFollowsRuntimeEnvironmentChanges(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dayNight [2]string
	}{
		{"gradient sky", [2]string{"{kind: gradient, zenith: '#3a6fd8', horizon: '#bcd6f2', ground: '#30302a', rotation: [0.3, 0, 0]}", "{kind: gradient, zenith: '#050a1a', horizon: '#c06040', ground: '#30302a', rotation: [0.3, 0, 0]}"}},
		{"color sky", [2]string{"{kind: color, color: '#8fb0e0'}", "{kind: color, color: '#8fb0e0'}"}},
	} {
		for _, hdr := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s hdr=%v", tc.name, hdr), func(t *testing.T) {
				opts := scenemodel.RenderImageOptions{Width: 48, Height: 32, HDR: hdr}
				day := runtimeEnvDoc(t, tc.dayNight[0], "#b8c8d8", "0.02", "1")
				// The night scene shares the day scene's sky ground and rotation, which SetGradientSky keeps.
				nightDoc := runtimeEnvDoc(t, tc.dayNight[1], "#121a2b", "0.08", "2.5")
				built := buildDoc(t, day, nil)
				night := buildDoc(t, nightDoc, nil)

				ir, err := scenemodel.NewImageRenderer(built, opts)
				if err != nil {
					t.Fatalf("NewImageRenderer: %v", err)
				}
				defer ir.Close()
				before, err := ir.RenderSceneCamera()
				if err != nil {
					t.Fatalf("RenderSceneCamera: %v", err)
				}

				env := &built.Environment
				if env.SkyKind == sceneformat.SkyGradient {
					if err := env.SetGradientSky(night.Environment.SkyZenith, night.Environment.SkyHorizon); err != nil {
						t.Fatalf("SetGradientSky: %v", err)
					}
				}
				env.Fog = night.Environment.Fog
				env.ToneMap.Exposure = night.Environment.ToneMap.Exposure
				after, err := ir.RenderSceneCamera()
				if err != nil {
					t.Fatalf("RenderSceneCamera after the change: %v", err)
				}

				want := renderImage(t, nightDoc, nil, opts)
				if bytes.Equal(before.Pix, want.Pix) {
					t.Fatal("the day and night scenes render alike; the test cannot tell whether the renderer followed the change")
				}
				if !bytes.Equal(after.Pix, want.Pix) {
					d, x, y := maxChannelDiff(after, want)
					t.Fatalf("after changing the environment the renderer differs from a fresh night render by %d at (%d, %d)", d, x, y)
				}
			})
		}
	}
}

func TestEnvironmentSetGradientSky(t *testing.T) {
	built := buildDoc(t, runtimeEnvDoc(t, "{kind: gradient, zenith: '#3a6fd8', horizon: '#bcd6f2', ground: '#30302a'}", "#b8c8d8", "0.02", "1"), nil)
	env := &built.Environment
	if env.SkyZenith == (math3d.Vec3{}) || env.SkyHorizon == (math3d.Vec3{}) || env.SkyCubemap == nil {
		t.Fatalf("gradient sky built without zenith %+v, horizon %+v or cubemap", env.SkyZenith, env.SkyHorizon)
	}
	built0 := env.SkyCubemap
	if err := env.SetGradientSky(env.SkyZenith, env.SkyHorizon); err != nil || env.SkyCubemap != built0 {
		t.Fatalf("SetGradientSky with the current colors: err %v, cubemap replaced %v", err, env.SkyCubemap != built0)
	}

	// Re-baking with another scene's colors gives that scene's cubemap when the ground and rotation match.
	other := buildDoc(t, runtimeEnvDoc(t, "{kind: gradient, zenith: '#050a1a', horizon: '#c06040', ground: '#30302a'}", "#b8c8d8", "0.02", "1"), nil).Environment
	zenith, horizon := other.SkyZenith, other.SkyHorizon
	if err := env.SetGradientSky(zenith, horizon); err != nil {
		t.Fatalf("SetGradientSky: %v", err)
	}
	if env.SkyCubemap == built0 || env.SkyZenith != zenith || env.SkyHorizon != horizon {
		t.Fatalf("SetGradientSky left zenith %+v horizon %+v and the old cubemap %v", env.SkyZenith, env.SkyHorizon, env.SkyCubemap == built0)
	}
	if !reflect.DeepEqual(env.SkyCubemap, other.SkyCubemap) {
		t.Fatal("SetGradientSky's cubemap differs from the one Build bakes for the same colors")
	}

	nan := float32(math.NaN())
	for _, bad := range []math3d.Vec3{{X: -0.1}, {Y: nan}, {Z: float32(math.Inf(1))}} {
		if err := env.SetGradientSky(bad, horizon); err == nil {
			t.Errorf("SetGradientSky(zenith %+v) = nil, want an error", bad)
		}
		if err := env.SetGradientSky(zenith, bad); err == nil {
			t.Errorf("SetGradientSky(horizon %+v) = nil, want an error", bad)
		}
	}

	colorSky := buildDoc(t, runtimeEnvDoc(t, "{kind: color, color: '#8fb0e0'}", "#b8c8d8", "0.02", "1"), nil)
	if err := colorSky.Environment.SetGradientSky(zenith, horizon); err == nil {
		t.Error("SetGradientSky on a color sky = nil, want an error")
	}
	var nilEnv *scenemodel.Environment
	if err := nilEnv.SetGradientSky(zenith, horizon); err == nil {
		t.Error("SetGradientSky on a nil environment = nil, want an error")
	}
}

// TestSetGradientSkyWithSkyUpdate checks that a gradient sky with sky.update, whose renderer uploads the sky with a generated mip chain and re-bakes it for image-based lighting, keeps the colors SetGradientSky set and prepares frames without error.
func TestSetGradientSkyWithSkyUpdate(t *testing.T) {
	const day = "{kind: gradient, zenith: '#3a6fd8', horizon: '#bcd6f2', ground: '#30302a', update: automatic}"
	const night = "{kind: gradient, zenith: '#050a1a', horizon: '#c06040', ground: '#30302a', update: automatic}"
	withIBL := func(doc *sceneformat.SceneDoc) *sceneformat.SceneDoc {
		one := float32(1)
		doc.Environment.IBLIntensity = &one
		return doc
	}
	built := buildDoc(t, withIBL(runtimeEnvDoc(t, day, "#b8c8d8", "0.02", "1")), nil)
	want := buildDoc(t, withIBL(runtimeEnvDoc(t, night, "#b8c8d8", "0.02", "1")), nil).Environment
	if !(built.Environment.IBLIntensity > 0) {
		t.Fatalf("IBLIntensity = %v, want > 0 so sky.update re-bakes the sky", built.Environment.IBLIntensity)
	}

	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 32, Height: 24})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	if _, err := ir.RenderSceneCamera(); err != nil {
		t.Fatalf("RenderSceneCamera: %v", err)
	}
	env := &built.Environment
	if err := env.SetGradientSky(want.SkyZenith, want.SkyHorizon); err != nil {
		t.Fatalf("SetGradientSky: %v", err)
	}
	for i := range 2 {
		if _, err := ir.RenderSceneCamera(); err != nil {
			t.Fatalf("RenderSceneCamera %d after SetGradientSky: %v", i, err)
		}
	}
	if env.SkyZenith != want.SkyZenith || env.SkyHorizon != want.SkyHorizon {
		t.Fatalf("after re-baking the sky, zenith %+v horizon %+v, want %+v %+v", env.SkyZenith, env.SkyHorizon, want.SkyZenith, want.SkyHorizon)
	}
	if !reflect.DeepEqual(env.SkyCubemap.Faces, want.SkyCubemap.Faces) {
		t.Fatal("sky.update re-baked the sky with the document's colors instead of SetGradientSky's")
	}
}
