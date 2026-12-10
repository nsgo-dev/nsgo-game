package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// buildToonSphereWith builds the toon repro sphere with the toon block toon (indented for the block's keys).
func buildToonSphereWith(t *testing.T, toon string) *scenemodel.Built {
	t.Helper()
	fsys := fstest.MapFS{
		"materials/cel.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  " + toon)},
	}
	doc, err := sceneformat.Parse([]byte(toonSphereSceneYAML("#243040", 0.35)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// toonColors clusters the pixels of img that are not the clear color within tolerance tol and returns how many pixels fall near each cluster.
func toonColors(img *image.RGBA, tol int) map[color.RGBA]int {
	clearCol := color.RGBA{R: 0x10, G: 0x14, B: 0x1c, A: 255}
	out := map[color.RGBA]int{}
	for y := range renderHeight {
		for x := range renderWidth {
			c := img.RGBAAt(x, y)
			if nearRGBA(c, clearCol, 1) {
				continue
			}
			found := false
			for k := range out {
				if nearRGBA(c, k, tol) {
					out[k]++
					found = true
					break
				}
			}
			if !found {
				out[c] = 1
			}
		}
	}
	return out
}

// countNear returns how many pixels of img lie within tol of c.
func countNear(img *image.RGBA, c color.RGBA, tol int) int {
	n := 0
	for y := range renderHeight {
		for x := range renderWidth {
			if nearRGBA(img.RGBAAt(x, y), c, tol) {
				n++
			}
		}
	}
	return n
}

func TestMaterialFromFileToonControls(t *testing.T) {
	threshold := float32(0.1)
	m := scenemodel.MaterialFromFile(&resource.Material{Shading: "toon", Toon: resource.ToonSettings{Bands: 2, Smoothness: 0.2, Threshold: &threshold, ShadowColor: "#808080"}})
	if m.Toon.Bands != 2 || m.Toon.Smoothness != 0.2 || m.Toon.Threshold == nil || *m.Toon.Threshold != 0.1 {
		t.Fatalf("MaterialFromFile toon = %+v, want bands 2, smoothness 0.2, threshold 0.1", m.Toon)
	}
	gray := float32(0.21586)
	if d := m.Toon.ShadowColor.Sub(math3d.Vec3{X: gray, Y: gray, Z: gray}); d.Len() > 1e-4 {
		t.Fatalf("MaterialFromFile shadow color = %v, want linear %v", m.Toon.ShadowColor, gray)
	}
	threshold = 0.5
	if *m.Toon.Threshold != 0.1 {
		t.Fatal("MaterialFromFile shares the file's threshold instead of copying it")
	}
	if m := scenemodel.MaterialFromFile(&resource.Material{Shading: "toon"}); m.Toon.Threshold != nil || m.Toon.ShadowColor != (math3d.Vec3{}) || m.Toon.Smoothness != 0 {
		t.Fatalf("MaterialFromFile without toon controls = %+v, want them unset", m.Toon)
	}
}

// TestToonControlsGolden renders the repro sphere with two bands, the first edge moved onto the terminator, a shadow color and soft edges, checks it against testdata/golden/toon_controls.png, and checks each control: the darkest band takes the shadow color's share of the light as render3d.EvaluateToon's ShadowColor does, the moved edge lights more of the sphere than the default edge at N·L = 0.5, and smoothness turns the two flat bands into a blend. UPDATE_GOLDEN=1 rewrites the reference.
func TestToonControlsGolden(t *testing.T) {
	built := buildToonSphereWith(t, "bands: 2\n  threshold: 0\n  smoothness: 0.15\n  shadowColor: '#7080c0'\n")
	img := renderToonScene(t, built, scenemodel.ShadingLit)
	assertReference(t, gametest.GoldenPath("", "toon_controls"), img)

	rig, _ := built.SceneLights()
	dl := rig.Directional[0]
	toLight := dl.Direction.Norm().Scale(-1)
	mat := built.Drawables[0].Parts[0].Material
	ref := render3d.ToonMaterial{
		BaseColorFactor: [4]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z, 1},
		ShadowColor:     [3]float32{mat.Toon.ShadowColor.X, mat.Toon.ShadowColor.Y, mat.Toon.ShadowColor.Z},
		Bands:           2,
	}
	in := render3d.ToonEvalInput{ToLight: toLight, ViewDir: math3d.Vec3{Z: 1}, LightColor: dl.Color.Scale(dl.Intensity), AmbientColor: rig.Ambient.Color.Scale(rig.Ambient.Intensity)}
	in.Normal = toLight.Scale(-1)
	dark := srgbRGBAFromLinear(render3d.EvaluateToon(ref, in))
	in.Normal = toLight
	lit := srgbRGBAFromLinear(render3d.EvaluateToon(ref, in))
	if n := countNear(img, dark, 3); n < 300 {
		t.Fatalf("pixels in the shadow-colored darkest band %v = %d, want at least 300", dark, n)
	}
	litPixels := countNear(img, lit, 3)

	plain := renderToonScene(t, buildToonSphereWith(t, "bands: 2\n"), scenemodel.ShadingLit)
	plainLit := countNear(plain, lit, 3)
	if litPixels < plainLit*3/2 {
		t.Fatalf("lit pixels with the edge on the terminator = %d, with the default edge at N·L 0.5 = %d; want at least half again as many", litPixels, plainLit)
	}
	if n := len(toonColors(plain, 2)); n != 2 {
		t.Fatalf("hard two-band sphere has %d colors, want 2", n)
	}
	if n := len(toonColors(img, 2)); n < 8 {
		t.Fatalf("soft two-band sphere has %d colors, want a blend of at least 8 across its edge", n)
	}
}

// TestToonCastShadowLeavesNoBandRing renders a three-band toon floor whose top band a sphere's soft-filtered cast shadow cuts into, and checks the shadow drops the floor straight from its band to the darkest one, as toonBand caps a band by the thresholded shadow. When the shadow visibility multiplied N·L before banding, the penumbra's falling visibility stepped through the middle band, drawing a ring of it around every cast shadow, and shadow-map noise on lit surfaces cut stripes of it into the top band.
func TestToonCastShadowLeavesNoBandRing(t *testing.T) {
	built := buildToonShadowScene(t, "bands: 3\n")
	img := renderToonScene(t, built, scenemodel.ShadingLit)

	rig, _ := built.SceneLights()
	dl := rig.Directional[0]
	toLight := dl.Direction.Norm().Scale(-1)
	mat := built.Drawables[0].Parts[0].Material
	ref := render3d.ToonMaterial{BaseColorFactor: [4]float32{mat.BaseColor.X, mat.BaseColor.Y, mat.BaseColor.Z, 1}, Bands: 3}
	in := render3d.ToonEvalInput{ToLight: toLight, ViewDir: math3d.Vec3{Y: 1}, LightColor: dl.Color.Scale(dl.Intensity), AmbientColor: rig.Ambient.Color.Scale(rig.Ambient.Intensity)}
	// A normal at N·L = 0.5 lies in the middle of three bands.
	side := toLight.Cross(math3d.Vec3{X: 1}).Norm()
	in.Normal = toLight.Scale(0.5).Add(side.Scale(float32(math.Sqrt(0.75))))
	middle := srgbRGBAFromLinear(render3d.EvaluateToon(ref, in))
	in.Normal = math3d.Vec3{Y: 1}
	floorLit := srgbRGBAFromLinear(render3d.EvaluateToon(ref, in))
	in.Normal = math3d.Vec3{Y: -1}
	floorDark := srgbRGBAFromLinear(render3d.EvaluateToon(ref, in))
	if nearRGBA(middle, floorLit, 10) || nearRGBA(middle, floorDark, 10) {
		t.Fatalf("test setup: middle band %v is not distinct from the floor's lit %v and dark %v bands", middle, floorLit, floorDark)
	}
	if lit, dark := countNear(img, floorLit, 3), countNear(img, floorDark, 3); lit < 500 || dark < 80 {
		t.Fatalf("floor pixels lit = %d, shadowed = %d; want at least 500 and 80", lit, dark)
	}
	if ring := countNear(img, middle, 3); ring > 8 {
		t.Fatalf("%d floor pixels draw the middle band %v around the cast shadow, want at most the few the edge blends through", ring, middle)
	}
}
