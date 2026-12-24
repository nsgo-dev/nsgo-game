package lightbake_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildTestScene parses sceneYAML and builds it with mfs.
func buildTestScene(t *testing.T, sceneYAML string, mfs fstest.MapFS) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// rasterLinear rasterizes built from cam into linear HDR radiance.
func rasterLinear(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) func(x, y int) math3d.Vec3 {
	t.Helper()
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	ra, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	return func(x, y int) math3d.Vec3 {
		c := ra.At(x, y)
		return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
	}
}

// blockMean averages at over the (2r+1)^2 pixels around the pixel cam projects p to.
func blockMean(t *testing.T, cam *scene3d.Camera, w, h, r int, p math3d.Vec3, at func(x, y int) math3d.Vec3) math3d.Vec3 {
	t.Helper()
	s, _, ok := cam.WorldToScreen(p, float32(w), float32(h))
	if !ok {
		t.Fatalf("%v is off screen", p)
	}
	var sum math3d.Vec3
	for y := int(s.Y) - r; y <= int(s.Y)+r; y++ {
		for x := int(s.X) - r; x <= int(s.X)+r; x++ {
			sum = sum.Add(at(x, y))
		}
	}
	return sum.Scale(1 / float32((2*r+1)*(2*r+1)))
}

// unlitBoxSceneYAML is a red box (materials/box.material.yaml) on a white floor under a sun behind it and a black sky, without tone mapping. The floor has IOR 1, so it reflects nothing specularly and every red tint on it is diffuse bounce light.
const unlitBoxSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: box, "y": -0.1, scaleX: 8, scaleY: 0.2, scaleZ: 8, material: materials/floor.material.yaml}
      - {id: box, mesh: box, "y": 0.5, material: materials/box.material.yaml}
      - id: sun
        rotX: -0.7
        rotY: 2.6
        light: {kind: directional, intensity: 2}
      - id: cam
        "y": 2
        posZ: 4
        rotX: -0.4
        camera: {fov: 50, current: true}
`

// TestRenderCameraUnlitMaterial checks that an unlit red box path-traces as the flat #ff0000 the rasterizer draws, still casts a shadow, and, unlike a lit red box, puts no red light on the white floor beside it.
func TestRenderCameraUnlitMaterial(t *testing.T) {
	const w, h = 128, 96
	// top looks straight down, where the IOR 1 floor has no specular lobe at all, so any red on it can only be diffuse bounce light.
	top := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 4, 1, 0.1, 50)
	top.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	render := func(unlit bool) (*scenemodel.Built, *scene3d.Camera, *image.RGBA, func(x, y int) math3d.Vec3, func(x, y int) math3d.Vec3) {
		mfs := fstest.MapFS{
			"materials/box.material.yaml":   {Data: fmt.Appendf(nil, "type: material\nversion: 1\nbaseColor: '#ff0000'\nroughness: 1\nunlit: %v\n", unlit)},
			"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\nior: 1\n")},
		}
		built := buildTestScene(t, unlitBoxSceneYAML, mfs)
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("no active camera")
		}
		tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, Bounces: 2, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		down, err := lightbake.RenderCamera(built, top, lightbake.CameraRenderOptions{Width: h, Height: h, Samples: 128, Bounces: 2, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		return built, cam, tr.ToneMap(built.Environment.ToneMap), tr.At, down.At
	}
	built, cam, img, traced, unlitDown := render(true)
	_, _, _, _, litDown := render(false)

	// The box's front face, as the rasterizer draws it and as the path tracer does.
	front := math3d.Vec3{Y: 0.5, Z: 0.5}
	s, _, _ := cam.WorldToScreen(front, w, h)
	px := img.RGBAAt(int(s.X), int(s.Y))
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	ra, err := ir.Render(cam)
	if err != nil {
		t.Fatal(err)
	}
	rx := ra.RGBAAt(int(s.X), int(s.Y))
	t.Logf("unlit box front face: pathtrace %v, raster %v", px, rx)
	for k, pair := range [][2]uint8{{px.R, rx.R}, {px.G, rx.G}, {px.B, rx.B}} {
		if d := int(pair[0]) - int(pair[1]); d > 3 || d < -3 {
			t.Errorf("unlit box channel %d: pathtrace %d, raster %d, want within 3", k, pair[0], pair[1])
		}
	}
	if px.R < 250 || px.G > 3 || px.B > 3 {
		t.Errorf("unlit box front face %v, want #ff0000", px)
	}

	// Its shadow: the floor point the sun's ray through the box's center reaches.
	var sun *scenemodel.Light
	for _, l := range built.Lights {
		sun = l
	}
	dir := sun.Node.WorldTransform().Rot.Norm().RotateVec3(math3d.Vec3Forward())
	center := math3d.Vec3{Y: 0.5}
	shadow := center.Add(dir.Scale(-center.Y / dir.Y))
	lit := math3d.Vec3{X: 1.5, Z: 1.5}
	lum := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	sl, ll := lum(blockMean(t, cam, w, h, 1, shadow, traced)), lum(blockMean(t, cam, w, h, 1, lit, traced))
	t.Logf("floor luminance: in the box's shadow at %v %.4f, in the sun at %v %.4f", shadow, sl, lit, ll)
	if !(sl < 0.3*ll) {
		t.Errorf("floor in the unlit box's shadow %.4f, want under 30%% of the sunlit floor's %.4f", sl, ll)
	}

	// The sunlit floor beside the box, seen from above: red over green.
	beside := math3d.Vec3{X: -0.7, Z: 0.2}
	redOverGreen := func(at func(x, y int) math3d.Vec3) float32 {
		c := blockMean(t, top, h, h, 2, beside, at)
		return c.X / c.Y
	}
	unlitRG, litRG := redOverGreen(unlitDown), redOverGreen(litDown)
	t.Logf("white floor beside the box, red/green: unlit box %.4f, lit red box %.4f", unlitRG, litRG)
	if !(litRG > 1.02) {
		t.Fatalf("a lit red box bounces red/green %.4f onto the floor: the scene cannot show a red bounce", litRG)
	}
	if !(unlitRG < 1.0001) {
		t.Errorf("unlit box bounces red/green %.4f onto the white floor, want none", unlitRG)
	}
}

// TestRenderCameraVertexColorsMatchRasterizer path-traces a white glTF quad with red, green, blue and white COLOR_0 corners beside an alpha-masked one whose vertex alpha is below the cutoff, and checks both against the rasterizer: the same colors on the first, the background through the second.
func TestRenderCameraVertexColorsMatchRasterizer(t *testing.T) {
	colored := testQuad(2, 2)
	colored.colors = []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}}
	colored.material = map[string]any{"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "metallicFactor": 0, "roughnessFactor": 1}}
	masked := testQuad(2, 2)
	masked.colors = []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 0.2}, {X: 1, Y: 1, Z: 1, W: 0.2}, {X: 1, Y: 1, Z: 1, W: 0.2}, {X: 1, Y: 1, Z: 1, W: 0.2}}
	masked.material = map[string]any{"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "metallicFactor": 0, "roughnessFactor": 1}, "alphaMode": "MASK", "alphaCutoff": 0.5}
	mfs := fstest.MapFS{
		"colored.gltf":                  {Data: gltfJSON(t, colored)},
		"masked.gltf":                   {Data: gltfJSON(t, masked)},
		"materials/green.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#00ff00'\nunlit: true\n")},
	}
	// No environment: its ambient term lights the rasterizer's surfaces but not direct-only path tracing.
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: colored, model: colored.gltf, x: -1.2}
      - {id: masked, model: masked.gltf, x: 1.2}
      - {id: wall, mesh: plane, x: 1.2, posZ: -1, rotX: 1.5707963, scaleX: 2, scaleZ: 2, material: materials/green.material.yaml}
      - id: sun
        light: {kind: directional, intensity: 2}
`, mfs)
	const w, h = 128, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.4, 2, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 2})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)

	// Colored quad: per-channel correlation and mean over its interior.
	var tc, rc [3][]float64
	for y := 6; y < h-6; y++ {
		for x := 6; x < w/2-6; x++ {
			a, b := tr.At(x, y), raster(x, y)
			for k, v := range [3][2]float32{{a.X, b.X}, {a.Y, b.Y}, {a.Z, b.Z}} {
				tc[k] = append(tc[k], float64(v[0]))
				rc[k] = append(rc[k], float64(v[1]))
			}
		}
	}
	for k, name := range []string{"red", "green", "blue"} {
		tm, _ := meanStd(tc[k])
		rm, _ := meanStd(rc[k])
		corr := correlation(tc[k], rc[k])
		t.Logf("colored quad %s: mean pathtrace %.4f, raster %.4f; correlation %.4f", name, tm, rm, corr)
		if d := tm/rm - 1; !(math.Abs(d) <= 0.05) {
			t.Errorf("colored quad %s mean: pathtrace %.4f, raster %.4f, want within 5%%", name, tm, rm)
		}
		if !(corr >= 0.98) {
			t.Errorf("colored quad %s correlation %.4f, want at least 0.98", name, corr)
		}
	}

	// Masked quad: vertex alpha 0.2 is below the cutoff, so both renderers show the green wall through it.
	sky := math3d.Vec3{Y: 1}
	tm := blockMean(t, cam, w, h, 3, math3d.Vec3{X: 1.2}, tr.At)
	rm := blockMean(t, cam, w, h, 3, math3d.Vec3{X: 1.2}, raster)
	t.Logf("masked quad center: pathtrace %v, raster %v", tm, rm)
	if !(tm.Sub(sky).Len() <= 0.05) || !(rm.Sub(sky).Len() <= 0.05) {
		t.Errorf("masked quad center: pathtrace %v, raster %v, want the wall %v through it", tm, rm, sky)
	}
}

// TestRenderCameraTransmissionTexture path-traces a glass slab whose transmission texture is black on its left half and white on its right, in front of an unlit green wall: the left half is an opaque white surface, the right half shows the wall through it.
func TestRenderCameraTransmissionTexture(t *testing.T) {
	split := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	split.SetNRGBA(0, 0, color.NRGBA{A: 255})
	split.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	slab := testBox(true)
	slab.material = map[string]any{
		"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "metallicFactor": 0, "roughnessFactor": 0.05},
		"extensions": map[string]any{"KHR_materials_transmission": map[string]any{
			"transmissionFactor":  1,
			"transmissionTexture": map[string]any{"index": 0},
		}},
	}
	slab.extensions = []string{"KHR_materials_transmission"}
	slab.images = [][]byte{encodePNG(t, split)}
	mfs := fstest.MapFS{
		"slab.gltf":                     {Data: gltfJSON(t, slab)},
		"materials/green.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#00ff00'\nunlit: true\n")},
	}
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: slab, model: slab.gltf, scaleX: 2, scaleZ: 0.2}
      - {id: wall, mesh: plane, posZ: -2, rotX: 1.5707963, scaleX: 10, scaleZ: 10, material: materials/green.material.yaml}
      - id: sun
        rotX: -0.6
        rotY: 0.3
        light: {kind: directional, intensity: 2}
`, mfs)
	const w, h = 128, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1.4, 2, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, Bounces: 4, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	opaque := blockMean(t, cam, w, h, 4, math3d.Vec3{X: -0.5, Z: 0.1}, tr.At)
	clear := blockMean(t, cam, w, h, 4, math3d.Vec3{X: 0.5, Z: 0.1}, tr.At)
	t.Logf("slab: opaque half %v, transmissive half %v", opaque, clear)
	if !(opaque.X > 0.3 && opaque.Y < 1.5*opaque.X) {
		t.Errorf("opaque half %v, want a lit white surface, not the green wall through it", opaque)
	}
	if !(clear.Y > 0.5 && clear.Y > 4*clear.X) {
		t.Errorf("transmissive half %v, want the green wall seen through it", clear)
	}
}

// TestRenderCameraTriplanarMatchesRasterizer path-traces a UV-less glTF box under a triplanar checker material, turned to show three faces, and checks that the texture lands where the rasterizer puts it.
func TestRenderCameraTriplanarMatchesRasterizer(t *testing.T) {
	checker := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	palette := []color.NRGBA{{R: 230, G: 40, B: 40, A: 255}, {R: 40, G: 200, B: 60, A: 255}, {R: 50, G: 70, B: 230, A: 255}, {R: 240, G: 230, B: 60, A: 255}}
	for y := range 4 {
		for x := range 4 {
			checker.SetNRGBA(x, y, palette[(x+2*y)%4])
		}
	}
	mfs := fstest.MapFS{
		"box.gltf":                    {Data: gltfJSON(t, func() testGLTF { g := testBox(false); g.material = map[string]any{}; return g }())},
		"textures/checker.png":        {Data: encodePNG(t, checker)},
		"materials/tri.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/checker.png\nroughness: 1\nuv: {triplanar: true, scale: [1.5, 1.5]}\n")},
	}
	built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: box, model: box.gltf, rotY: 0.6, rotX: 0.45, scaleX: 1.6, scaleY: 1.6, scaleZ: 1.6, material: materials/tri.material.yaml}
      - id: sun
        rotX: -0.5
        rotY: 0.3
        light: {kind: directional, intensity: 2}
      - id: fill
        rotX: 0.4
        rotY: -0.9
        light: {kind: directional, intensity: 1}
`, mfs)
	const w, h = 128, 128
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 6}, 3.4, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	tr, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 9})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	var tc, rc [3][]float64
	for y := range h {
		for x := range w {
			a, b := tr.At(x, y), raster(x, y)
			if b.Len() < 1e-3 && a.Len() < 1e-3 {
				continue
			}
			for k, v := range [3][2]float32{{a.X, b.X}, {a.Y, b.Y}, {a.Z, b.Z}} {
				tc[k] = append(tc[k], float64(v[0]))
				rc[k] = append(rc[k], float64(v[1]))
			}
		}
	}
	if len(tc[0]) < 2000 {
		t.Fatalf("box covers %d pixels: not in view", len(tc[0]))
	}
	for k, name := range []string{"red", "green", "blue"} {
		corr := correlation(tc[k], rc[k])
		tm, _ := meanStd(tc[k])
		rm, _ := meanStd(rc[k])
		t.Logf("triplanar box %s: mean pathtrace %.4f, raster %.4f; correlation %.4f", name, tm, rm, corr)
		if !(corr >= 0.9) {
			t.Errorf("triplanar box %s correlation %.4f with the rasterizer, want at least 0.9", name, corr)
		}
		if d := tm/rm - 1; !(math.Abs(d) <= 0.08) {
			t.Errorf("triplanar box %s mean: pathtrace %.4f, raster %.4f, want within 8%%", name, tm, rm)
		}
	}
}

// TestRenderCameraGLTFSpecular checks that RenderCamera reads KHR_materials_specular (factors and textures) from a glTF model through scenemodel.Build: default values match a material without the extension bit-for-bit, factor 0 removes the specular highlight while keeping full diffuse energy, colorFactor tints the highlight, and specularTexture/specularColorTexture match their scalar equivalents.
func TestRenderCameraGLTFSpecular(t *testing.T) {
	const w, h = 16, 16
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 1.2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Seed: 11}

	renderQuad := func(base [4]float32, roughness float32, specExt map[string]any, images [][]byte) *lightbake.CameraImage {
		t.Helper()
		q := testQuad(2, 2)
		mat := map[string]any{
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": base,
				"metallicFactor":  0,
				"roughnessFactor": roughness,
			},
		}
		if specExt != nil {
			mat["extensions"] = map[string]any{"KHR_materials_specular": specExt}
			q.extensions = []string{"KHR_materials_specular"}
		}
		q.material = mat
		q.images = images
		mfs := fstest.MapFS{"quad.gltf": {Data: gltfJSON(t, q)}}
		built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: quad, model: quad.gltf}
      - id: sun
        light: {kind: directional, intensity: 3}
`, mfs)
		img, err := lightbake.RenderCamera(built, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}

	// 1. Default extension values render byte-identically to no extension.
	plain := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 0.2, nil, nil)
	explicit := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 0.2, map[string]any{
		"specularFactor":      1,
		"specularColorFactor": []float32{1, 1, 1},
	}, nil)
	for i := range plain.Pix {
		if plain.Pix[i] != explicit.Pix[i] {
			t.Fatalf("explicit default KHR_materials_specular pixel %d = %v, want bit-identical %v", i, explicit.Pix[i], plain.Pix[i])
		}
	}

	// 2. specularFactor 0 removes the specular highlight and keeps full Lambertian diffuse energy.
	noSpec := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 0.2, map[string]any{"specularFactor": 0}, nil)
	noSpecRough := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 1, map[string]any{"specularFactor": 0}, nil)
	centerPlain := plain.At(w/2, h/2)
	centerNone := noSpec.At(w/2, h/2)
	centerNoneRough := noSpecRough.At(w/2, h/2)
	const lambert = float32(0.5 * 3 / math.Pi)
	if !(centerPlain.Y > 1.5*lambert) {
		t.Fatalf("plain highlight %v, want well above diffuse %v", centerPlain.Y, lambert)
	}
	if !(math.Abs(float64(centerNone.Y-lambert))/float64(lambert) <= 0.01) {
		t.Errorf("specularFactor 0 center = %v, want Lambertian diffuse %v", centerNone.Y, lambert)
	}
	if !(centerNone.Sub(centerNoneRough).Len() <= 1e-5) {
		t.Errorf("specularFactor 0 differs with roughness: 0.2 gives %v, 1.0 gives %v", centerNone, centerNoneRough)
	}

	// 3. specularColorFactor tints the highlight on a black dielectric.
	blackPlain := renderQuad([4]float32{0, 0, 0, 1}, 0.2, nil, nil).At(w/2, h/2)
	blackTinted := renderQuad([4]float32{0, 0, 0, 1}, 0.2, map[string]any{
		"specularFactor":      1,
		"specularColorFactor": []float32{1, 0.4, 0.1},
	}, nil).At(w/2, h/2)
	wantTint := math3d.Vec3{X: blackPlain.X, Y: blackPlain.Y * 0.4, Z: blackPlain.Z * 0.1}
	if !(blackTinted.Sub(wantTint).Len() <= 1e-3*wantTint.Len()+1e-5) {
		t.Errorf("tinted highlight = %v, want %v", blackTinted, wantTint)
	}

	// 4. specularTexture (alpha) and specularColorTexture (sRGB RGB) match scalar factors.
	solidPNG := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := range 4 {
			img.SetNRGBA(i%2, i/2, c)
		}
		return encodePNG(t, img)
	}
	// sRGB 188 -> linear ~0.5029; alpha 128 -> 128/255.
	specTex := solidPNG(color.NRGBA{R: 10, G: 20, B: 30, A: 128})
	colTex := solidPNG(color.NRGBA{R: 255, G: 188, B: 0, A: 12})
	textured := renderQuad([4]float32{0, 0, 0, 1}, 0.2, map[string]any{
		"specularFactor":       1,
		"specularColorFactor":  []float32{1, 1, 1},
		"specularTexture":      map[string]any{"index": 0},
		"specularColorTexture": map[string]any{"index": 1},
	}, [][]byte{specTex, colTex}).At(w/2, h/2)
	// sRGB 188/255 linear value via IEC 61966-2-1.
	gLin := float32(math.Pow((188.0/255.0+0.055)/1.055, 2.4))
	scalar := renderQuad([4]float32{0, 0, 0, 1}, 0.2, map[string]any{
		"specularFactor":      float32(128.0 / 255.0),
		"specularColorFactor": []float32{1, gLin, 0},
	}, nil).At(w/2, h/2)
	if !(textured.Sub(scalar).Len() <= 1e-3*scalar.Len()+1e-5) {
		t.Errorf("textured specular = %v, want scalar equivalent %v", textured, scalar)
	}
}

// TestRenderCameraGLTFIridescence checks that RenderCamera reads KHR_materials_iridescence (factors and textures) from a glTF model through scenemodel.Build: factor 0 renders byte-identically to no extension, a thin film colors the specular reflection and shifts color with thickness, iridescenceTexture (R) and iridescenceThicknessTexture (G) match their scalar equivalents, and transmissive glass also receives the film.
func TestRenderCameraGLTFIridescence(t *testing.T) {
	const w, h = 16, 16
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 1.2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Seed: 13}

	renderQuad := func(base [4]float32, roughness, transmission float32, iridExt map[string]any, images [][]byte) *lightbake.CameraImage {
		t.Helper()
		q := testQuad(2, 2)
		mat := map[string]any{
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": base,
				"metallicFactor":  0,
				"roughnessFactor": roughness,
			},
		}
		exts := map[string]any{}
		var extUsed []string
		if transmission > 0 {
			exts["KHR_materials_transmission"] = map[string]any{"transmissionFactor": transmission}
			extUsed = append(extUsed, "KHR_materials_transmission")
		}
		if iridExt != nil {
			exts["KHR_materials_iridescence"] = iridExt
			extUsed = append(extUsed, "KHR_materials_iridescence")
		}
		if len(exts) > 0 {
			mat["extensions"] = exts
			q.extensions = extUsed
		}
		q.material = mat
		q.images = images
		mfs := fstest.MapFS{"quad.gltf": {Data: gltfJSON(t, q)}}
		built := buildTestScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: quad, model: quad.gltf}
      - id: sun
        light: {kind: directional, intensity: 3}
`, mfs)
		img, err := lightbake.RenderCamera(built, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}

	// 1. Default / factor 0 extension values render byte-identically to no extension.
	plain := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 0.2, 0, nil, nil)
	factorZero := renderQuad([4]float32{0.5, 0.5, 0.5, 1}, 0.2, 0, map[string]any{
		"iridescenceFactor":           0,
		"iridescenceIor":              1.8,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": 400,
	}, nil)
	for i := range plain.Pix {
		if plain.Pix[i] != factorZero.Pix[i] {
			t.Fatalf("iridescenceFactor 0 pixel %d = %v, want bit-identical %v", i, factorZero.Pix[i], plain.Pix[i])
		}
	}

	// 2. Constant thin film colors the reflection and changes hue with thickness.
	blackPlain := renderQuad([4]float32{0, 0, 0, 1}, 0.2, 0, nil, nil).At(w/2, h/2)
	film400 := renderQuad([4]float32{0, 0, 0, 1}, 0.2, 0, map[string]any{
		"iridescenceFactor":           1,
		"iridescenceIor":              2,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": 400,
	}, nil).At(w/2, h/2)
	film250 := renderQuad([4]float32{0, 0, 0, 1}, 0.2, 0, map[string]any{
		"iridescenceFactor":           1,
		"iridescenceIor":              2,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": 250,
	}, nil).At(w/2, h/2)
	// Plain black dielectric has gray specular reflection; thin film produces chromatic interference.
	if !(math.Abs(float64(blackPlain.X-blackPlain.Z)) <= 1e-4) {
		t.Fatalf("plain dielectric specular = %v, want neutral gray", blackPlain)
	}
	chroma400 := max(film400.X, film400.Y, film400.Z) - min(film400.X, film400.Y, film400.Z)
	if !(chroma400 >= 0.05) {
		t.Errorf("400 nm film reflection = %v, want chromatic interference", film400)
	}
	if !(film400.Sub(film250).Len() >= 0.1) {
		t.Errorf("400 nm (%v) and 250 nm (%v) films look too similar", film400, film250)
	}

	// 3. iridescenceTexture (R channel) and iridescenceThicknessTexture (G channel) match scalar equivalents.
	solidPNG := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := range 4 {
			img.SetNRGBA(i%2, i/2, c)
		}
		return encodePNG(t, img)
	}
	// Factor texture reads R (153/255 = 0.6); thickness texture reads G (128/255 -> 100 + (600-100)*128/255).
	factorTex := solidPNG(color.NRGBA{R: 153, G: 20, B: 30, A: 40})
	thickTex := solidPNG(color.NRGBA{R: 10, G: 128, B: 200, A: 50})
	textured := renderQuad([4]float32{0, 0, 0, 1}, 0.2, 0, map[string]any{
		"iridescenceFactor":           1,
		"iridescenceIor":              2,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": 600,
		"iridescenceTexture":          map[string]any{"index": 0},
		"iridescenceThicknessTexture": map[string]any{"index": 1},
	}, [][]byte{factorTex, thickTex}).At(w/2, h/2)
	wantThickness := float32(100 + (600-100)*(128.0/255.0))
	scalar := renderQuad([4]float32{0, 0, 0, 1}, 0.2, 0, map[string]any{
		"iridescenceFactor":           float32(153.0 / 255.0),
		"iridescenceIor":              2,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": wantThickness,
	}, nil).At(w/2, h/2)
	if !(textured.Sub(scalar).Len() <= 1e-3*scalar.Len()+1e-5) {
		t.Errorf("textured iridescence = %v, want scalar equivalent %v", textured, scalar)
	}

	// 4. Transmissive glass also receives KHR_materials_iridescence through partMaterial.
	glassPlain := renderQuad([4]float32{1, 1, 1, 1}, 0.2, 1, nil, nil).At(w/2, h/2)
	glassFilm := renderQuad([4]float32{1, 1, 1, 1}, 0.2, 1, map[string]any{
		"iridescenceFactor":           1,
		"iridescenceIor":              2,
		"iridescenceThicknessMinimum": 100,
		"iridescenceThicknessMaximum": 400,
	}, nil).At(w/2, h/2)
	if !(glassFilm.Sub(glassPlain).Len() >= 0.05) {
		t.Errorf("transmissive glass film = %v, plain = %v, want visible thin-film shift", glassFilm, glassPlain)
	}
}

// TestRenderCameraGLTFDispersion checks that RenderCamera reads KHR_materials_dispersion from a glTF model through scenemodel.Build: dispersion 0, and any dispersion on an opaque material, render the bits of a material without the extension, and dispersive glass splits a gray sky gradient into colors.
func TestRenderCameraGLTFDispersion(t *testing.T) {
	const w, h = 16, 16
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 0.8, Z: 2}, math3d.DegToRad(30), 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	render := func(transmission float32, dispersion any) *lightbake.CameraImage {
		t.Helper()
		q := testQuad(4, 4)
		exts := map[string]any{"KHR_materials_transmission": map[string]any{"transmissionFactor": transmission}, "KHR_materials_ior": map[string]any{"ior": 1.8}}
		q.extensions = []string{"KHR_materials_transmission", "KHR_materials_ior"}
		if dispersion != nil {
			exts["KHR_materials_dispersion"] = map[string]any{"dispersion": dispersion}
			q.extensions = append(q.extensions, "KHR_materials_dispersion")
		}
		q.material = map[string]any{"pbrMetallicRoughness": map[string]any{"metallicFactor": 0, "roughnessFactor": 0.05}, "extensions": exts}
		built := buildTestScene(t, `version: 4
environment:
  sky: {kind: gradient, zenith: "#ffffff", horizon: "#808080", ground: "#000000"}
layers:
  - name: world
    objects:
      - {id: quad, model: quad.gltf}
`, fstest.MapFS{"quad.gltf": {Data: gltfJSON(t, q)}})
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, Bounces: 2, Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	chroma := func(img *lightbake.CameraImage) float64 {
		var sum float64
		for _, c := range img.Pix {
			sum += float64(max(c.X, c.Y, c.Z) - min(c.X, c.Y, c.Z))
		}
		return sum / float64(len(img.Pix))
	}
	glass := render(1, nil)
	if !slices.Equal(render(1, 0).Pix, glass.Pix) {
		t.Error("dispersion 0 changed the render of glass")
	}
	if !slices.Equal(render(0, 5).Pix, render(0, nil).Pix) {
		t.Error("dispersion changed the render of an opaque material")
	}
	plain, split := chroma(glass), chroma(render(1, 5))
	t.Logf("mean chroma: %.4f without dispersion, %.4f with", plain, split)
	if !(plain <= 0.01) || !(split >= plain+0.02) {
		t.Errorf("mean chroma = %v without dispersion and %v with, want gray and colored", plain, split)
	}
}
