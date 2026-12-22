package scenemodel_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSceneModelVisibilityParentHandOff renders an HLOD cell: a red proxy fading in over [20, 24] from its centre, and two green houses it replaces, 3 units either side of it (#4086).
func TestSceneModelVisibilityParentHandOff(t *testing.T) {
	const yamlSrc = `version: 4
name: hlod_cell
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.6
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.0
      - id: proxy
        mesh: box
        modulate: "#ff0000"
        scaleX: 12
        scaleY: 4
        scaleZ: 0.2
        visibilityRange:
          begin: 20
          beginMargin: 4
          fade: dependencies
      - id: house_a
        mesh: box
        modulate: "#00ff00"
        x: -3
        scaleX: 6
        scaleY: 4
        scaleZ: 0.2
        visibilityRange:
          fade: dependencies
          parent: proxy
      - id: house_b
        mesh: box
        modulate: "#00ff00"
        x: 3
        scaleX: 6
        scaleY: 4
        scaleZ: 0.2
        visibilityRange:
          fade: dependencies
          parent: proxy
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		if d.Object == "house_a" {
			want := render3d.VisibilityRange{End: 24, EndMargin: 4, Fade: render3d.VisibilityFadeDependencies}
			if d.VisibilityRange != want {
				t.Fatalf("house_a range = %+v, want the end band derived from the proxy's begin band %+v", d.VisibilityRange, want)
			}
		}
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "hlod"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	// The camera looks down -Z from above house_b and sees both houses, so house_b is z away and house_a about 6 units further at these distances, while the proxy's centre is sqrt(9 + z^2) away.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{}, 14, 1, 0.1, 60)
	at := func(proxyDist float32) {
		z := float32(math.Sqrt(float64(proxyDist*proxyDist - 9)))
		cam.Pos = math3d.Vec3{X: 3, Z: z}
		cam.LookAt(math3d.Vec3{X: 3}, math3d.Vec3Up())
	}
	for _, tc := range []struct {
		proxyDist     float32
		proxy, houses bool
	}{
		{19, false, true},
		{19.9, false, true},
		{20.5, true, true},
		{23.5, true, true},
		{24.1, true, false},
		{30, true, false},
	} {
		at(tc.proxyDist)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if r.Visible("proxy") != tc.proxy || r.Visible("house_a") != tc.houses || r.Visible("house_b") != tc.houses {
			t.Fatalf("proxy distance %v: proxy %v house_a %v house_b %v, want proxy %v houses %v", tc.proxyDist, r.Visible("proxy"), r.Visible("house_a"), r.Visible("house_b"), tc.proxy, tc.houses)
		}
	}

	// At proxy distance 23 the proxy fades in at 0.75 and the houses out at 0.25, in complementary pixels: no background shows through.
	at(23)
	img := renderSceneWithShadows(t, r, sr, cam)
	proxyPx, housePx := 0, 0
	for y := 24; y < 40; y++ {
		for x := 24; x < 40; x++ {
			c := img.RGBAAt(x, y)
			isProxy, isHouse := c.R > 100 && c.G < 60, c.G > 100 && c.R < 60
			if isProxy == isHouse {
				t.Fatalf("pixel (%d,%d) = %v, want exactly one of the proxy and house_b", x, y, c)
			}
			if isProxy != render3d.VisibilityDitherKeepInverted(0.75, true, x, y) {
				t.Fatalf("pixel (%d,%d) proxy %v, want render3d.VisibilityDitherKeepInverted(0.75)", x, y, isProxy)
			}
			if isProxy {
				proxyPx++
			} else {
				housePx++
			}
		}
	}
	if proxyPx != 192 || housePx != 64 {
		t.Fatalf("proxy %d house %d pixels, want 192 and 64", proxyPx, housePx)
	}
}
