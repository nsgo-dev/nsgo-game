package lightbake_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// quadsImage returns the issue's 2x2 texture: red, green on the top row, blue, white below.
func quadsImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{G: 255, A: 255})
	img.SetNRGBA(0, 1, color.NRGBA{B: 255, A: 255})
	img.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	return img
}

// renderBothRGB path-traces (direct light only) and rasterizes built from a top-down orthographic camera over the 4 m plane, returning both linear images.
func renderBothRGB(t *testing.T, built *scenemodel.Built, w, h int) (traced, raster func(x, y int) math3d.Vec3) {
	t.Helper()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	return tr.At, rasterLinear(t, built, cam, w, h)
}

// rgbDiff returns the mean and the 99th percentile of the largest channel difference per pixel between a and b over w x h pixels.
func rgbDiff(a, b func(x, y int) math3d.Vec3, w, h int) (mean, p99 float64) {
	var ds []float64
	for y := range h {
		for x := range w {
			d := a(x, y).Sub(b(x, y))
			m := math.Max(math.Abs(float64(d.X)), math.Max(math.Abs(float64(d.Y)), math.Abs(float64(d.Z))))
			ds = append(ds, m)
			mean += m
		}
	}
	mean /= float64(len(ds))
	// A partial selection of the 99th percentile.
	k := len(ds) * 99 / 100
	for i := range ds {
		for j := i + 1; j < len(ds); j++ {
			if ds[j] < ds[i] {
				ds[i], ds[j] = ds[j], ds[i]
			}
		}
		if i == k {
			break
		}
	}
	return mean, ds[k]
}

// TestRenderCameraClampedLinearSamplerMatchesRasterizer renders issue #3802's repro, the 2x2 texture clamped (repeat: false) and bilinear at UV scale 2, and checks the path tracer draws the rasterizer's single clamped, blended quad rather than a hard-edged 2x2 repeat.
func TestRenderCameraClampedLinearSamplerMatchesRasterizer(t *testing.T) {
	mfs := fstest.MapFS{
		"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/q.png\nroughness: 1\nrepeat: false\nfilter: linear\nuv: {scale: [2, 2]}\n")},
		"textures/q.png":                {Data: encodePNG(t, quadsImage())},
	}
	const w, h = 64, 64
	traced, raster := renderBothRGB(t, buildTestScene(t, fmt.Sprintf(texturedPlaneSceneYAML, "", -1.2, 0.3), mfs), w, h)
	mean, p99 := rgbDiff(traced, raster, w, h)
	t.Logf("pixel (21, 21): pathtrace %v, raster %v; pixel (21, 10): pathtrace %v, raster %v; largest channel difference mean %.4f, 99th percentile %.4f", traced(21, 21), raster(21, 21), traced(21, 10), raster(21, 10), mean, p99)
	if !(mean <= 0.01) || !(p99 <= 0.05) {
		t.Errorf("largest channel difference mean %.4f, 99th percentile %.4f, want at most 0.01 and 0.05", mean, p99)
	}
}

// TestRenderCameraNearestSamplerKeepsHardEdges renders the 2x2 texture repeated twice with filter: nearest, as the base color and as an emission map on a black surface: the path tracer must match the rasterizer and show only the four texel colors, with no blend between them.
func TestRenderCameraNearestSamplerKeepsHardEdges(t *testing.T) {
	for _, tc := range []struct{ name, material string }{
		{"base color", "type: material\nversion: 1\ntexture: textures/q.png\nroughness: 1\nfilter: nearest\nuv: {scale: [2, 2]}\n"},
		{"emission", "type: material\nversion: 1\nbaseColor: '#000000'\nroughness: 1\nemissive: '#ffffff'\nemissiveMap: {texture: textures/q.png}\nfilter: nearest\nuv: {scale: [2, 2]}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mfs := fstest.MapFS{
				"materials/plane.material.yaml": {Data: []byte(tc.material)},
				"textures/q.png":                {Data: encodePNG(t, quadsImage())},
			}
			const w, h = 64, 64
			traced, raster := renderBothRGB(t, buildTestScene(t, fmt.Sprintf(texturedPlaneSceneYAML, "", -1.2, 0.3), mfs), w, h)
			mean, p99 := rgbDiff(traced, raster, w, h)
			// A blended pixel has two channels lit, or white's channels unequal; a pure texel lights one channel or all three equally.
			blended := 0
			for y := range h {
				for x := range w {
					c := traced(x, y)
					lit := 0
					for _, v := range []float32{c.X, c.Y, c.Z} {
						if v > 0.02 {
							lit++
						}
					}
					if lit == 2 || (lit == 3 && (math.Abs(float64(c.X-c.Y)) > 0.02 || math.Abs(float64(c.Y-c.Z)) > 0.02)) {
						blended++
					}
				}
			}
			t.Logf("nearest %s: largest channel difference mean %.4f, 99th percentile %.4f; %d blended pixels", tc.name, mean, p99, blended)
			if !(mean <= 0.01) || !(p99 <= 0.05) {
				t.Errorf("largest channel difference mean %.4f, 99th percentile %.4f, want at most 0.01 and 0.05", mean, p99)
			}
			// Pixels straddling a texel edge average both sides over their samples; anything more is filtering.
			if blended > 4*w {
				t.Errorf("%d pixels blend two texels, want only the edge pixels (at most %d)", blended, 4*w)
			}
		})
	}
}

// TestRenderCameraMirroredRepeatSampler maps the 2x2 texture over UV 0..2 on a glTF quad whose sampler mirrors (MIRRORED_REPEAT): the second repeat is the first mirrored, as the rasterizer draws it.
func TestRenderCameraMirroredRepeatSampler(t *testing.T) {
	q := testQuad(4, 4)
	for i := range q.uvs {
		q.uvs[i] = q.uvs[i].Scale(2)
	}
	q.material = map[string]any{"pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 0}, "metallicFactor": 0, "roughnessFactor": 1}}
	q.images = [][]byte{encodePNG(t, quadsImage())}
	q.sampler = map[string]any{"magFilter": 9728, "minFilter": 9728, "wrapS": 33648, "wrapT": 33648}
	mfs := fstest.MapFS{"q.gltf": {Data: gltfJSON(t, q)}}
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: q, model: q.gltf, rotX: -1.5707963}
      - id: sun
        rotX: -1.2
        rotY: 0.3
        light: {kind: directional, intensity: 3}
`, mfs)
	const w, h = 64, 64
	traced, raster := renderBothRGB(t, built, w, h)
	mean, p99 := rgbDiff(traced, raster, w, h)
	// Texel columns across U: red, green | green, red (mirrored), so the leftmost and rightmost quarters are both red on the top row.
	left, right := traced(4, 4), traced(w-5, 4)
	t.Logf("mirrored repeat: top-left %v, top-right %v; largest channel difference mean %.4f, 99th percentile %.4f", left, right, mean, p99)
	if !(mean <= 0.01) || !(p99 <= 0.05) {
		t.Errorf("largest channel difference mean %.4f, 99th percentile %.4f, want at most 0.01 and 0.05", mean, p99)
	}
	if !(left.X > 0.1 && left.X > 20*left.Y && right.X > 0.1 && right.X > 20*right.Y) {
		t.Errorf("top corners %v and %v, want both red (the mirror of the first repeat)", left, right)
	}
}

// TestRenderCameraCutoutTexelIsStraightAlpha shades a white texel with alpha 0.6 on an alpha-cutout material (cutoff 0.5): it passes the cutoff and must shade as white, like an opaque white texel, not 0.6-premultiplied.
func TestRenderCameraCutoutTexelIsStraightAlpha(t *testing.T) {
	lum := func(alpha uint8) float32 {
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 255, B: 255, A: alpha})
		mfs := fstest.MapFS{
			"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/a.png\nroughness: 1\nalpha: {mode: cutout, cutoff: 0.5}\n")},
			"textures/a.png":                {Data: encodePNG(t, img)},
		}
		traced, _ := renderBothRGB(t, buildTestScene(t, fmt.Sprintf(texturedPlaneSceneYAML, "", -1.2, 0.3), mfs), 16, 16)
		c := traced(8, 8)
		return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z
	}
	translucent, opaque := lum(153), lum(255)
	t.Logf("white texel: alpha 0.6 %.4f, alpha 1 %.4f", translucent, opaque)
	if d := translucent/opaque - 1; !(math.Abs(float64(d)) < 0.01) {
		t.Errorf("white texel at alpha 0.6 shades %.4f, want the opaque texel's %.4f", translucent, opaque)
	}
}

// TestRenderCameraKTX2BaseColor textures a plane with a red KTX2 base color and checks it path-traces red, as the rasterizer draws it, instead of untextured white.
func TestRenderCameraKTX2BaseColor(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	data, err := ktx2.Encode(img, ktx2.Options{Format: ktx2.FormatRGBA8, SRGB: true})
	if err != nil {
		t.Fatal(err)
	}
	mfs := fstest.MapFS{
		"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/red.ktx2\nroughness: 1\n")},
		"textures/red.ktx2":             {Data: data},
	}
	built := buildTestScene(t, fmt.Sprintf(texturedPlaneSceneYAML, "", -1.2, 0.3), mfs)
	const w, h = 16, 16
	traced, raster := renderBothRGB(t, built, w, h)
	tc, rc := traced(8, 8), raster(8, 8)
	t.Logf("KTX2 base color: pathtrace %v, raster %v", tc, rc)
	if d := tc.Sub(rc); !(math.Abs(float64(d.X)) <= 0.01) || !(math.Abs(float64(d.Y)) <= 0.01) || !(math.Abs(float64(d.Z)) <= 0.01) {
		t.Errorf("KTX2-textured plane: pathtrace %v, raster %v, want within 0.01", tc, rc)
	}
	if !(tc.X > 5*tc.Y) {
		t.Errorf("KTX2-textured plane %v, want red", tc)
	}
}
