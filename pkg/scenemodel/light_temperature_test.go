package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// temperatureLightsDoc has a shadow-casting directional, point and spot light, all white at 2700 K, plus a non-shadow point light that is orange at 2700 K (a clustered local light) and a non-shadow point light with no temperature. Each light has a distinct intensity so the tests can find it.
func temperatureLightsDoc() *sceneformat.SceneDoc {
	k := sceneformat.Float32(2700)
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.9, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#ffffff", Temperature: k, Intensity: sceneformat.Float32(1), Shadows: true}},
				{ID: "lamp", Y: 2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ffffff", Temperature: k, Intensity: sceneformat.Float32(2), Range: 6, Shadows: true}},
				{ID: "spot", Y: 3, RotX: -1.2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightSpot, Color: "#ffffff", Temperature: k, Intensity: sceneformat.Float32(3), Range: 8, Shadows: true}},
				{ID: "orange", X: 2, Y: 1, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ff8040", Temperature: k, Intensity: sceneformat.Float32(4), Range: 5}},
				{ID: "plain", X: -2, Y: 1, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ff8040", Intensity: sceneformat.Float32(5), Range: 5}},
			},
		}},
	}
}

func srgbHexToLinear(r, g, b uint8) math3d.Vec3 {
	return math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(r) / 255),
		Y: render3d.SRGBToLinearChannel(float32(g) / 255),
		Z: render3d.SRGBToLinearChannel(float32(b) / 255),
	}
}

func assertLightColor(t *testing.T, what string, got, want math3d.Vec3) {
	t.Helper()
	for i, p := range [][2]float32{{got.X, want.X}, {got.Y, want.Y}, {got.Z, want.Z}} {
		if !(math.Abs(float64(p[0]-p[1])) <= 1e-6) {
			t.Errorf("%s color = %v, want %v (channel %d)", what, got, want, i)
			return
		}
	}
}

func TestLightTemperatureTintsEverySceneLightPath(t *testing.T) {
	built, err := scenemodel.Build(temperatureLightsDoc(), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	warm := render3d.BlackbodyColor(2700)
	orange := srgbHexToLinear(0xff, 0x80, 0x40)
	warmOrange := math3d.Vec3{X: orange.X * warm.X, Y: orange.Y * warm.Y, Z: orange.Z * warm.Z}
	want := map[float32]math3d.Vec3{1: warm, 2: warm, 3: warm, 4: warmOrange, 5: orange}

	check := func(api string, rig render3d.LightRig, local []render3d.ClusterLight) {
		t.Helper()
		seen := 0
		for _, l := range rig.Directional {
			assertLightColor(t, api+" directional", l.Color, want[l.Intensity])
			seen++
		}
		for _, l := range rig.Point {
			assertLightColor(t, api+" point", l.Color, want[l.Intensity])
			seen++
		}
		for _, l := range rig.Spot {
			assertLightColor(t, api+" spot", l.Color, want[l.Intensity])
			seen++
		}
		for _, l := range local {
			assertLightColor(t, api+" clustered", l.Color, want[l.Intensity])
			seen++
		}
		if seen != len(want) {
			t.Errorf("%s returned %d lights, want %d", api, seen, len(want))
		}
	}
	check("LightRig", built.LightRig(), nil)
	check("LightRigNear", built.LightRigNear(math3d.Vec3{}), nil)
	rig, local := built.SceneLights()
	check("SceneLights", rig, local)

	dir, point, spot := built.ShadowLights()
	if dir == nil || point == nil || spot == nil {
		t.Fatalf("ShadowLights = %v, %v, %v, want all three", dir, point, spot)
	}
	assertLightColor(t, "ShadowLights directional", dir.Color, warm)
	assertLightColor(t, "ShadowLights point", point.Color, warm)
	assertLightColor(t, "ShadowLights spot", spot.Color, warm)
}

// TestLightWithoutTemperatureKeepsItsColor checks that a light with no temperature produces exactly the linear color of its CSS color, bit for bit.
func TestLightWithoutTemperatureKeepsItsColor(t *testing.T) {
	doc := temperatureLightsDoc()
	for i := range doc.Layers[0].Objects {
		doc.Layers[0].Objects[i].Light.Temperature = nil
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	white := srgbHexToLinear(0xff, 0xff, 0xff)
	orange := srgbHexToLinear(0xff, 0x80, 0x40)
	rig, local := built.SceneLights()
	for _, l := range rig.Point {
		if want := map[bool]math3d.Vec3{true: white, false: orange}[l.Intensity < 4]; l.Color != want {
			t.Errorf("point light %v color = %v, want %v", l.Intensity, l.Color, want)
		}
	}
	for _, l := range local {
		if l.Color != orange {
			t.Errorf("clustered light %v color = %v, want %v", l.Intensity, l.Color, orange)
		}
	}
}

// lightTemperatureSceneYAML is the repro scene from issue #3231: a warm 2700 K key on the left and a cool 9000 K fill on the right over a white sphere and plane.
const lightTemperatureSceneYAML = `version: 4
name: Temperature
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.2
        posZ: 3
        rotX: -0.3
        camera:
          fov: 45
          current: true
      - id: key
        x: -1.5
        "y": 2
        posZ: 1.5
        light:
          kind: point
          intensity: 6
          range: 8
          temperature: 2700
      - id: fill
        x: 1.5
        "y": 2
        posZ: 1.5
        light:
          kind: point
          intensity: 4
          range: 8
          temperature: 9000
      - id: ground
        scaleX: 4
        scaleZ: 4
        mesh: plane
      - id: ball
        "y": 0.5
        mesh: sphere
`

// TestLightTemperatureRendersWarmKeyAndCoolFill renders the issue's repro scene on the software device and compares it with testdata/golden/light_temperature.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestLightTemperatureRendersWarmKeyAndCoolFill(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(lightTemperatureSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}
	img := renderSceneWithCamera(t, built, w, h, cam)
	assertReference(t, gametest.GoldenPath("", "light_temperature"), img)

	// The ground under the key is red-dominant and warmer (more red than blue) than the ground under the fill, which the stronger key still reaches.
	px := func(p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		return int((clip.X/clip.W + 1) / 2 * w), int((1 - clip.Y/clip.W) / 2 * h)
	}
	lx, ly := px(math3d.Vec3{X: -1.3, Z: 0.3})
	rx, ry := px(math3d.Vec3{X: 1.3, Z: 0.3})
	for _, p := range [][2]int{{lx, ly}, {rx, ry}} {
		if p[0] < 0 || p[0] >= w || p[1] < 0 || p[1] >= h {
			t.Fatalf("ground sample %v is outside the %dx%d image", p, w, h)
		}
	}
	left, right := img.RGBAAt(lx, ly), img.RGBAAt(rx, ry)
	if int(left.R)-int(left.B) <= int(right.R)-int(right.B) {
		t.Errorf("ground under the 2700 K key %v is not warmer than under the 9000 K fill %v", left, right)
	}
	if left.R <= left.B {
		t.Errorf("ground under the 2700 K key %v should be red-dominant", left)
	}
}
