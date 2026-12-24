package lightbake_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// texturedPlaneSceneYAML is a 4 m plane with materials/plane.material.yaml under one directional light; %s is extra objects and %g the light's rotX and rotY.
const texturedPlaneSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: plane
        mesh: plane
        scaleX: 4
        scaleZ: 4
        material: materials/plane.material.yaml
%s      - id: sun
        rotX: %g
        rotY: %g
        light:
          kind: directional
          intensity: 3
`

// renderBoth path-traces (direct light only) and rasterizes the scene sceneYAML builds with mfs from a top-down orthographic camera whose square view is the plane, returning both linear images' luminance.
func renderBoth(t *testing.T, sceneYAML string, mfs fstest.MapFS, w, h int) (traced, raster func(x, y int) float32) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	ra, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	lum := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	return func(x, y int) float32 { return lum(tr.At(x, y)) }, func(x, y int) float32 {
		c := ra.At(x, y)
		return lum(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
	}
}

// ridgesNormalMap returns an n x n tangent-space normal map of ridges running along V, ridges periods across U, with slopes reaching about 0.6.
func ridgesNormalMap(n, ridges int) *image.NRGBA {
	nm := image.NewNRGBA(image.Rect(0, 0, n, n))
	for x := range n {
		// Height sin(2 pi ridges x / n) at amplitude 0.35 texel widths per ridge period, so slopes reach about 0.6.
		slope := 0.6 * math.Cos(2*math.Pi*float64(ridges)*(float64(x)+0.5)/float64(n))
		v := math3d.Vec3{X: float32(-slope), Z: 1}.Norm()
		c := color.NRGBA{R: uint8(math.Round(float64(v.X*0.5+0.5) * 255)), G: 128, B: uint8(math.Round(float64(v.Z*0.5+0.5) * 255)), A: 255}
		for y := range n {
			nm.SetNRGBA(x, y, c)
		}
	}
	return nm
}

// columnProfile returns the mean of at over each of a w x h image's columns.
func columnProfile(at func(x, y int) float32, w, h int) []float64 {
	p := make([]float64, w)
	for x := range w {
		for y := range h {
			p[x] += float64(at(x, y)) / float64(h)
		}
	}
	return p
}

func meanStd(p []float64) (mean, std float64) {
	for _, v := range p {
		mean += v
	}
	mean /= float64(len(p))
	for _, v := range p {
		std += (v - mean) * (v - mean)
	}
	return mean, math.Sqrt(std / float64(len(p)))
}

// correlation returns the Pearson correlation of a and b.
func correlation(a, b []float64) float64 {
	am, as := meanStd(a)
	bm, bs := meanStd(b)
	var cov float64
	for i := range a {
		cov += (a[i] - am) * (b[i] - bm)
	}
	return cov / float64(len(a)) / (as * bs)
}

// TestRenderCameraNormalMapMatchesRasterizer lights a plane whose normal map carries ridges running along Z with a grazing light from +X, and checks that the path-traced relief, the luminance profile across the ridges, matches the rasterizer's, as does the mean luminance.
func TestRenderCameraNormalMapMatchesRasterizer(t *testing.T) {
	const n, ridges = 64, 4
	mfs := fstest.MapFS{
		"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#c0c0c0'\nroughness: 0.8\nnormalMap:\n  texture: textures/ridges.png\n")},
		"textures/ridges.png":           {Data: encodePNG(t, ridgesNormalMap(n, ridges))},
	}
	const w, h = 128, 128
	// The light travels toward -X, 20 degrees above the horizon.
	scene := fmt.Sprintf(texturedPlaneSceneYAML, "", -0.349, 1.5708)
	traced, raster := renderBoth(t, scene, mfs, w, h)
	tp, rp := columnProfile(traced, w, h), columnProfile(raster, w, h)
	tm, ts := meanStd(tp)
	rm, rs := meanStd(rp)
	corr := correlation(tp, rp)
	t.Logf("mean luminance: pathtrace %.4f, raster %.4f (%+.1f%%); relief (std/mean): pathtrace %.3f, raster %.3f; profile correlation %.4f", tm, rm, 100*(tm/rm-1), ts/tm, rs/rm, corr)
	if !(rs/rm > 0.2) {
		t.Fatalf("raster relief %.3f: the normal map does not show", rs/rm)
	}
	if d := tm/rm - 1; !(d <= 0.05) || !(d >= -0.05) {
		t.Errorf("mean luminance: pathtrace %.4f, raster %.4f, want within 5%%", tm, rm)
	}
	if d := (ts/tm)/(rs/rm) - 1; !(d <= 0.1) || !(d >= -0.1) {
		t.Errorf("relief: pathtrace %.3f, raster %.3f, want within 10%%", ts/tm, rs/rm)
	}
	if !(corr >= 0.98) {
		t.Errorf("luminance profile correlation %.4f, want at least 0.98", corr)
	}
}

// TestRenderCameraMetallicRoughnessTextureMatchesRasterizer renders a plane whose metallic map is metal on its -X half and dielectric on its +X half, and checks that both halves match the rasterizer and differ from each other.
func TestRenderCameraMetallicRoughnessTextureMatchesRasterizer(t *testing.T) {
	metal := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			v := uint8(0)
			if x < 4 {
				v = 255
			}
			metal.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	mfs := fstest.MapFS{
		"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#d09050'\nmetallic: 1\nroughness: 0.3\nmetallicMap: textures/metal.png\nfilter: nearest\n")},
		"textures/metal.png":            {Data: encodePNG(t, metal)},
	}
	const w, h = 64, 64
	// The light comes from 15 degrees off the vertical toward +Z, so the top-down view sees the GGX lobe's flank.
	traced, raster := renderBoth(t, fmt.Sprintf(texturedPlaneSceneYAML, "", -1.309, 0.0), mfs, w, h)
	half := func(at func(x, y int) float32, x0 int) float64 {
		var s float64
		for y := 4; y < h-4; y++ {
			for x := x0 + 4; x < x0+w/2-4; x++ {
				s += float64(at(x, y))
			}
		}
		return s / float64((h-8)*(w/2-8))
	}
	tMetal, tDiel := half(traced, 0), half(traced, w/2)
	rMetal, rDiel := half(raster, 0), half(raster, w/2)
	t.Logf("metal half: pathtrace %.4f, raster %.4f (%+.1f%%); dielectric half: pathtrace %.4f, raster %.4f (%+.1f%%)", tMetal, rMetal, 100*(tMetal/rMetal-1), tDiel, rDiel, 100*(tDiel/rDiel-1))
	if r := tMetal / tDiel; !(r <= 0.8) && !(r >= 1.25) {
		t.Fatalf("path-traced halves %.4f and %.4f: want two distinct regions", tMetal, tDiel)
	}
	for _, c := range []struct {
		name   string
		tr, ra float64
	}{{"metal", tMetal, rMetal}, {"dielectric", tDiel, rDiel}} {
		if d := c.tr/c.ra - 1; !(d <= 0.05) || !(d >= -0.05) {
			t.Errorf("%s half: pathtrace %.4f, raster %.4f, want within 5%%", c.name, c.tr, c.ra)
		}
	}
}

// TestRenderCameraAlphaMaskCastsCutoutShadow hangs a quad whose base color texture is a checkerboard of opaque and transparent squares, alpha masked, over the plane under a light from straight above, and checks that its shadow on the plane is the checkerboard: light under the cut-out squares and shadow under the opaque ones.
func TestRenderCameraAlphaMaskCastsCutoutShadow(t *testing.T) {
	check := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			a := uint8(0)
			if (x+y)%2 == 0 {
				a = 255
			}
			check.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
		}
	}
	mfs := fstest.MapFS{
		"materials/plane.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#c0c0c0'\nroughness: 1\n")},
		"materials/mask.material.yaml":  {Data: []byte("type: material\nversion: 1\ntexture: textures/check.png\nfilter: nearest\nroughness: 1\ndoubleSided: true\nalpha:\n  mode: cutout\n")},
		"textures/check.png":            {Data: encodePNG(t, check)},
	}
	mask := `      - id: mask
        mesh: plane
        "y": 1
        scaleX: 2
        scaleZ: 2
        material: materials/mask.material.yaml
`
	const w, h = 64, 64
	doc, err := sceneformat.Parse(fmt.Appendf(nil, texturedPlaneSceneYAML, mask, -1.5707963, 0.0))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	// Look at the plane from below the mask's level, so the camera sees the shadow, not the mask.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 0.5}, 4, 1, 0.01, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	traced, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Seed: 4})
	if err != nil {
		t.Fatal(err)
	}
	lum := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	at := func(p math3d.Vec3) float32 {
		s, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("%v is off screen", p)
		}
		return lum(traced.At(int(s.X), int(s.Y)))
	}
	bare := at(math3d.Vec3{X: 1.6, Z: 1.6})
	// The mask spans -1..1 in X and Z in four 0.5 m squares per side; check each square's center.
	var opaque, cut int
	for iz := range 4 {
		for ix := range 4 {
			p := math3d.Vec3{X: -0.75 + 0.5*float32(ix), Z: -0.75 + 0.5*float32(iz)}
			v := at(p) / bare
			if v < 0.05 {
				opaque++
			} else if v > 0.95 {
				cut++
			} else {
				t.Errorf("square (%d, %d) at %v gets %.3f of the bare plane's light, want full light or full shadow", ix, iz, p, v)
			}
			if ix > 0 {
				prev := at(math3d.Vec3{X: p.X - 0.5, Z: p.Z}) / bare
				if (prev < 0.5) == (v < 0.5) {
					t.Errorf("squares (%d, %d) and (%d, %d) both %s: want a checkerboard", ix-1, iz, ix, iz, map[bool]string{true: "shadowed", false: "lit"}[v < 0.5])
				}
			}
		}
	}
	t.Logf("cut-out shadow: %d shadowed and %d lit squares", opaque, cut)
	if opaque != 8 || cut != 8 {
		t.Errorf("%d shadowed and %d lit squares, want 8 of each", opaque, cut)
	}
}
