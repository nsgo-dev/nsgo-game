package scenemodel_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	pbrMapsSize  = 128
	pbrMapsCells = 8
	pbrMapsTex   = 64
)

// pbrMapsImage returns a pbrMapsTex-square image whose texel (x, y) has the color f gives its 8x8 checker cell.
func pbrMapsImage(f func(cx, cy int) color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, pbrMapsTex, pbrMapsTex))
	cell := pbrMapsTex / pbrMapsCells
	for y := range pbrMapsTex {
		for x := range pbrMapsTex {
			img.SetNRGBA(x, y, f(x/cell, y/cell))
		}
	}
	return img
}

// pbrMapsFS is the issue's repro project: a checker ORM map alternating rough dielectric and smooth metal cells, the same checker as separate metallic and roughness maps, an emissive map lit on one row of cells, an ORM map occluding the right half, and the material files that use them.
func pbrMapsFS(t *testing.T) fstest.MapFS {
	t.Helper()
	smoothMetal := func(cx, cy int) bool { return (cx+cy)%2 == 1 }
	png := func(img image.Image) *fstest.MapFile {
		var b strings.Builder
		writePNG(t, &b, img)
		return &fstest.MapFile{Data: []byte(b.String())}
	}
	gray := func(v uint8) color.NRGBA { return color.NRGBA{R: v, G: v, B: v, A: 255} }
	material := func(body string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("type: material\nversion: 1\n" + body)}
	}
	return fstest.MapFS{
		"textures/panel_orm.png": png(pbrMapsImage(func(cx, cy int) color.NRGBA {
			if smoothMetal(cx, cy) {
				return color.NRGBA{R: 255, G: 20, B: 255, A: 255}
			}
			return color.NRGBA{R: 255, G: 255, B: 0, A: 255}
		})),
		"textures/panel_metallic.png": png(pbrMapsImage(func(cx, cy int) color.NRGBA {
			if smoothMetal(cx, cy) {
				return gray(255)
			}
			return gray(0)
		})),
		"textures/panel_roughness.png": png(pbrMapsImage(func(cx, cy int) color.NRGBA {
			if smoothMetal(cx, cy) {
				return gray(20)
			}
			return gray(255)
		})),
		"textures/small_roughness.png": png(image.NewGray(image.Rect(0, 0, 32, 32))),
		"textures/panel_emissive.png": png(pbrMapsImage(func(cx, cy int) color.NRGBA {
			if cy == 3 {
				return gray(255)
			}
			return gray(0)
		})),
		"textures/half_ao.png": png(pbrMapsImage(func(cx, cy int) color.NRGBA {
			if cx >= pbrMapsCells/2 {
				return color.NRGBA{R: 0, G: 255, B: 0, A: 255}
			}
			return color.NRGBA{R: 255, G: 255, B: 0, A: 255}
		})),
		"materials/panel.material.yaml":       material("baseColor: '#ffffff'\nmetallic: 1\nroughness: 1\nemissive: '#ffffff'\normMap: textures/panel_orm.png\nemissiveMap:\n  texture: textures/panel_emissive.png\n"),
		"materials/split.material.yaml":       material("baseColor: '#ffffff'\nmetallic: 1\nroughness: 1\nemissive: '#ffffff'\nmetallicMap: textures/panel_metallic.png\nroughnessMap: textures/panel_roughness.png\nemissiveMap:\n  texture: textures/panel_emissive.png\n"),
		"materials/plain.material.yaml":       material("baseColor: '#ffffff'\nmetallic: 1\nroughness: 1\nemissive: '#ffffff'\n"),
		"materials/mismatch.material.yaml":    material("metallicMap: textures/panel_metallic.png\nroughnessMap: textures/small_roughness.png\n"),
		"materials/glow.material.yaml":        material("baseColor: '#000000'\nemissive: '#ffffff'\nemissiveMap:\n  texture: textures/panel_emissive.png\n"),
		"materials/glow_strong.material.yaml": material("baseColor: '#000000'\nemissiveMap:\n  texture: textures/panel_emissive.png\n  strength: 3\n"),
		"materials/glow_unlit.material.yaml":  material("baseColor: '#000000'\nunlit: true\nemissive: '#ffffff'\nemissiveMap:\n  texture: textures/panel_emissive.png\n"),
		"materials/ao.material.yaml":          material("baseColor: '#ffffff'\nroughness: 1\normMap: textures/half_ao.png\n"),
		"materials/ao_none.material.yaml":     material("baseColor: '#ffffff'\nroughness: 1\n"),
	}
}

// pbrMapsScene is a unit box drawn with material, facing a camera at +Z, lit by a sun from the camera's upper left when sun is set and by the environment env.
func pbrMapsScene(material string, sun bool, env *sceneformat.EnvironmentDoc) *sceneformat.SceneDoc {
	objs := []sceneformat.ObjectDoc{{ID: "panel", Mesh: sceneformat.MeshBox, Material: material}}
	if sun {
		objs = append(objs, sceneformat.ObjectDoc{ID: "sun", RotX: -0.35, RotY: -0.3, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3)}})
	}
	return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "PanelTest", Environment: env, Layers: []sceneformat.LayerDoc{{Name: "level", Objects: objs}}}
}

// pbrMapsSky is a gradient sky lighting the scene through image-based light, with a dim ambient fill.
func pbrMapsSky() *sceneformat.EnvironmentDoc {
	return &sceneformat.EnvironmentDoc{
		Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#3a6fc0", Horizon: "#d8e0e8", Ground: "#403830"},
		AmbientColor:     "#ffffff",
		AmbientIntensity: sceneformat.Float32(0.1),
		IBLIntensity:     sceneformat.Float32(0.8),
	}
}

// pbrMapsAmbient lights the scene with a white ambient fill only.
func pbrMapsAmbient() *sceneformat.EnvironmentDoc {
	return &sceneformat.EnvironmentDoc{AmbientColor: "#ffffff", AmbientIntensity: sceneformat.Float32(0.6)}
}

func pbrMapsCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.2}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// buildPBRMaps builds doc against the repro project.
func buildPBRMaps(t *testing.T, doc *sceneformat.SceneDoc) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(pbrMapsFS(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderPBRMaps draws built from cam with the scene's own lights and environment in shading, on the uniform-buffer fallback path when fallback is set.
func renderPBRMaps(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, shading scenemodel.Shading, fallback bool) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(pbrMapsSize, pbrMapsSize, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "pbr-maps", ClusterConfig: render3d.ClusterConfig{ForceFallback: fallback}})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "pbr-maps",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x10141c))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func luma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

// panelCells returns the mean luma of the middle 4x4 pixels of each checker cell of the box's front face, indexed [row][column] in the image's orientation.
func panelCells(img *image.RGBA, cam *scene3d.Camera) [pbrMapsCells][pbrMapsCells]float64 {
	var out [pbrMapsCells][pbrMapsCells]float64
	for row := range pbrMapsCells {
		for col := range pbrMapsCells {
			p := math3d.Vec3{X: -0.5 + (float32(col)+0.5)/pbrMapsCells, Y: 0.5 - (float32(row)+0.5)/pbrMapsCells, Z: 0.5}
			clip := cam.ViewProj().MulVec4(p.Vec4(1))
			cx := int((clip.X/clip.W + 1) / 2 * pbrMapsSize)
			cy := int((1 - clip.Y/clip.W) / 2 * pbrMapsSize)
			sum := 0.0
			for y := cy - 2; y < cy+2; y++ {
				for x := cx - 2; x < cx+2; x++ {
					sum += luma(img.RGBAAt(x, y))
				}
			}
			out[row][col] = sum / 16
		}
	}
	return out
}

// checkerContrast returns the mean luma of the two checker parities of cells, leaving out rows 3 and 4, where the emissive stripe may be.
func checkerContrast(cells [pbrMapsCells][pbrMapsCells]float64) (even, odd float64) {
	n := 0
	for row := range pbrMapsCells {
		if row == 3 || row == 4 {
			continue
		}
		for col := range pbrMapsCells {
			if (row+col)%2 == 0 {
				even += cells[row][col]
				n++
			} else {
				odd += cells[row][col]
			}
		}
	}
	return even / float64(n), odd / float64(n)
}

// assertStripeOnly checks that exactly one of the middle cell rows glows and every row outside them is dark, as the emissive map has it.
func assertStripeOnly(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	cells := panelCells(img, pbrMapsCamera())
	var rows [pbrMapsCells]float64
	for row := range pbrMapsCells {
		for col := range pbrMapsCells {
			rows[row] += cells[row][col] / pbrMapsCells
		}
	}
	lit := 0
	for row, l := range rows {
		if math.IsNaN(l) {
			t.Errorf("%s: row %d luma is NaN", name, row)
			continue
		}
		switch {
		case row == 3 || row == 4:
			if l > 200 {
				lit++
			} else if !(l <= 10) {
				t.Errorf("%s: row %d luma %.1f is neither the stripe nor dark", name, row, l)
			}
		case l > 10:
			t.Errorf("%s: row %d luma %.1f glows outside the emissive map's stripe", name, row, l)
		}
	}
	if lit != 1 {
		t.Errorf("%s: %d middle rows glow (row lumas %.1f), want the emissive map's one stripe", name, lit, rows)
	}
}

// TestRendererSamplesORMMap renders the repro panel under a sun and a sky: the smooth metal and rough dielectric cells of its ORM map must answer the light differently, a box without maps must not, and the render must match testdata/golden/pbr_maps.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestRendererSamplesORMMap(t *testing.T) {
	cam := pbrMapsCamera()
	img := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/panel.material.yaml", true, pbrMapsSky())), cam, scenemodel.ShadingLit, false)
	assertReference(t, gametest.GoldenPath("", "pbr_maps"), img)

	even, odd := checkerContrast(panelCells(img, cam))
	if !(math.Abs(even-odd) >= 40) {
		t.Errorf("checker parities luma %.1f and %.1f, want the ORM map's metal and dielectric cells at least 40 apart", even, odd)
	}
	plain := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/plain.material.yaml", true, pbrMapsSky())), cam, scenemodel.ShadingLit, false)
	if e, o := checkerContrast(panelCells(plain, cam)); !(math.Abs(e-o) <= 4) {
		t.Errorf("a box without maps shows a checker: parities %.1f and %.1f", e, o)
	}
}

// TestRendererSamplesOcclusionMapOnAmbientOnly lights the box with ambient light only: the half its ORM map occludes must go dark, while the same material without the map stays evenly lit.
func TestRendererSamplesOcclusionMapOnAmbientOnly(t *testing.T) {
	cam := pbrMapsCamera()
	halves := func(img *image.RGBA) (left, right float64) {
		cells := panelCells(img, cam)
		for row := range pbrMapsCells {
			for col := range pbrMapsCells {
				if col < pbrMapsCells/2 {
					left += cells[row][col]
				} else {
					right += cells[row][col]
				}
			}
		}
		n := float64(pbrMapsCells * pbrMapsCells / 2)
		return left / n, right / n
	}
	for _, fallback := range []bool{false, true} {
		img := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/ao.material.yaml", false, pbrMapsAmbient())), cam, scenemodel.ShadingLit, fallback)
		l, r := halves(img)
		if !(min(l, r) <= 2) || !(max(l, r) >= 60) {
			t.Errorf("fallback %v: halves luma %.1f and %.1f, want the occluded half black and the other lit", fallback, l, r)
		}
		none := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/ao_none.material.yaml", false, pbrMapsAmbient())), cam, scenemodel.ShadingLit, fallback)
		if l0, r0 := halves(none); !(math.Abs(l0-r0) <= 1) || !(math.Abs(max(l, r)-l0) <= 1) {
			t.Errorf("fallback %v: without the map halves are %.1f and %.1f, want both equal to the unoccluded half %.1f", fallback, l0, r0, max(l, r))
		}
	}
}

// TestRendererSeparateMetallicRoughnessMapsMatchORM renders a material with separate metallicMap and roughnessMap and checks it is pixel-equal to the equivalent ormMap.
func TestRendererSeparateMetallicRoughnessMapsMatchORM(t *testing.T) {
	cam := pbrMapsCamera()
	orm := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/panel.material.yaml", true, pbrMapsSky())), cam, scenemodel.ShadingLit, false)
	split := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/split.material.yaml", true, pbrMapsSky())), cam, scenemodel.ShadingLit, false)
	plain := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene("materials/plain.material.yaml", true, pbrMapsSky())), cam, scenemodel.ShadingLit, false)
	if string(orm.Pix) != string(split.Pix) {
		t.Error("metallicMap and roughnessMap render differently from the equivalent ormMap")
	}
	if string(orm.Pix) == string(plain.Pix) {
		t.Error("ormMap renders exactly like the material without maps")
	}
}

// TestBuildRejectsMismatchedMetallicRoughnessMaps checks that metallicMap and roughnessMap of different sizes fail Build with a FieldError at the scene's material field that wraps one at the material file's roughnessMap.
func TestBuildRejectsMismatchedMetallicRoughnessMaps(t *testing.T) {
	_, err := scenemodel.Build(pbrMapsScene("materials/mismatch.material.yaml", false, nil), scene3d.NewScene().Root(), scenemodel.NewAssets(pbrMapsFS(t)))
	var outer *sceneformat.FieldError
	if !errors.As(err, &outer) {
		t.Fatalf("Build error = %v, want a *sceneformat.FieldError", err)
	}
	if got := strings.Join(outer.Path, "."); got != "layers.0.objects.0.material" {
		t.Errorf("FieldError.Path = %q, want layers.0.objects.0.material", got)
	}
	var inner *sceneformat.FieldError
	if !errors.As(outer.Err, &inner) || strings.Join(inner.Path, ".") != "roughnessMap" {
		t.Fatalf("material file error = %v, want a FieldError at roughnessMap", outer.Err)
	}
	if !strings.Contains(err.Error(), "32x32") || !strings.Contains(err.Error(), "64x64") {
		t.Errorf("error %q does not give both sizes", err)
	}
}

// TestRendererEmissiveMapLimitsEmission checks that an emissive map, with and without strength and on unlit materials, makes only its lit texels glow, in ShadingLit and ShadingUnlit and on the fallback path.
func TestRendererEmissiveMapLimitsEmission(t *testing.T) {
	for _, mat := range []string{"materials/glow.material.yaml", "materials/glow_strong.material.yaml", "materials/glow_unlit.material.yaml"} {
		for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
			for _, fallback := range []bool{false, true} {
				img := renderPBRMaps(t, buildPBRMaps(t, pbrMapsScene(mat, false, nil)), pbrMapsCamera(), shading, fallback)
				assertStripeOnly(t, mat+" "+shading.String()+map[bool]string{true: " fallback"}[fallback], img)
			}
		}
	}
}

// TestRendererFallbackSamplesSameMaps checks that the uniform-buffer fallback shaders render the repro panel like the storage-buffer ones.
func TestRendererFallbackSamplesSameMaps(t *testing.T) {
	built := buildPBRMaps(t, pbrMapsScene("materials/panel.material.yaml", true, pbrMapsSky()))
	full := renderPBRMaps(t, built, pbrMapsCamera(), scenemodel.ShadingLit, false)
	fb := renderPBRMaps(t, built, pbrMapsCamera(), scenemodel.ShadingLit, true)
	worst := 0
	for i := range full.Pix {
		worst = max(worst, int(full.Pix[i])-int(fb.Pix[i]), int(fb.Pix[i])-int(full.Pix[i]))
	}
	if worst > 2 {
		t.Errorf("fallback render differs from the storage-buffer one by up to %d per channel, want at most 2", worst)
	}
}

// damagedHelmetDir is render3d's copy of Khronos' DamagedHelmet, whose material has metallic-roughness, occlusion and emissive textures.
var damagedHelmetDir = filepath.Join("..", "render3d", "testdata", "damagedhelmet", "glTF")

// buildHelmet places DamagedHelmet with model: in a scene lit by the environment env and, when sun is set, a sun.
func buildHelmet(t *testing.T, sun bool, env *sceneformat.EnvironmentDoc) (*scenemodel.Built, *scene3d.Camera) {
	t.Helper()
	if _, err := os.Stat(damagedHelmetDir); err != nil {
		t.Skipf("DamagedHelmet fixture: %v", err)
	}
	doc := pbrMapsScene("", sun, env)
	doc.Layers[0].Objects[0] = sceneformat.ObjectDoc{ID: "helmet", Model: "DamagedHelmet.gltf"}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(damagedHelmetDir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.8, Y: 0.1, Z: 3.1}, math3d.DegToRad(42), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return built, cam
}

// helmetMaterial returns the material of the helmet's one part.
func helmetMaterial(t *testing.T, built *scenemodel.Built) *scenemodel.Material {
	t.Helper()
	for _, d := range built.Drawables {
		if len(d.Parts) == 0 {
			continue
		}
		m := &d.Parts[0].Material
		if m.MetallicRoughnessTexture == nil || m.OcclusionTexture == nil || m.EmissiveTexture == nil {
			t.Fatalf("helmet material lacks a map: %+v", m)
		}
		return m
	}
	t.Fatal("helmet has no part")
	return nil
}

func meanLuma(img *image.RGBA) float64 {
	sum := 0.0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			sum += luma(img.RGBAAt(x, y))
		}
	}
	return sum / float64(img.Bounds().Dx()*img.Bounds().Dy())
}

// TestRendererSamplesGLTFMaterialMaps places DamagedHelmet with model: and checks its glTF maps: the emissive texture limits the glow, occlusion strength below 1 lands between none and full, and the lit render matches testdata/golden/pbr_maps_helmet.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestRendererSamplesGLTFMaterialMaps(t *testing.T) {
	built, cam := buildHelmet(t, true, pbrMapsSky())
	helmetMaterial(t, built)
	assertReference(t, gametest.GoldenPath("", "pbr_maps_helmet"), renderPBRMaps(t, built, cam, scenemodel.ShadingLit, false))

	white := func(img *image.RGBA) int {
		n := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] >= 250 && img.Pix[i+1] >= 250 && img.Pix[i+2] >= 250 {
				n++
			}
		}
		return n
	}
	unlit, _ := buildHelmet(t, false, nil)
	withMap := white(renderPBRMaps(t, unlit, cam, scenemodel.ShadingUnlit, false))
	helmetMaterial(t, unlit).EmissiveTexture = nil
	withoutMap := white(renderPBRMaps(t, unlit, cam, scenemodel.ShadingUnlit, false))
	if withoutMap < 2000 || withMap*4 > withoutMap {
		t.Errorf("unlit white pixels: %d with the emissive texture, %d without; want the texture to limit the glow to a small part", withMap, withoutMap)
	}

	var lumas [3]float64
	for i, strength := range []float32{0, 0.5, 1} {
		ambient, _ := buildHelmet(t, false, pbrMapsAmbient())
		m := helmetMaterial(t, ambient)
		m.Emissive = math3d.Vec3{}
		m.OcclusionStrength = strength
		lumas[i] = meanLuma(renderPBRMaps(t, ambient, cam, scenemodel.ShadingLit, false))
	}
	if !(lumas[0] > lumas[1]+0.2 && lumas[1] > lumas[2]+0.2) {
		t.Errorf("mean luma under ambient light at occlusion strength 0, 0.5, 1 = %.2f, want strictly decreasing", lumas)
	}
}
