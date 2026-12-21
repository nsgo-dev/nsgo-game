package scenemodel_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// solidLobeTexture returns a 4 by 4 texture of c with mipmaps, as a glTF texture with a default sampler builds.
func solidLobeTexture(name string, c color.NRGBA) *scenemodel.Texture {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return &scenemodel.Texture{Name: name, Image: img, Sampler: render3d.SamplerLinearRepeat(), Mipmaps: true}
}

func srgb8(v uint8) float32 { return render3d.SRGBToLinearChannel(float32(v) / 255) }

// checkLobeMapGolden renders the lobe material with maps set on it and without them on the GPU view (full and NoGPUCompute) and the software renderer, checks the maps change the picture on each, matches the CPU reference of the material with its lobes scaled as the maps scale them at the given surface normals, and compares the GPU view's image with the golden.
func checkLobeMapGolden(t *testing.T, golden, lobeMat string, maps func(*scenemodel.Material), scaled func(*render3d.PBRMaterial), rig render3d.LightRig, normals []math3d.Vec3) {
	t.Helper()
	const w, h = 96, 72
	unmapped := buildLobeSphere(t, lobeMat)
	mapped := buildLobeSphere(t, lobeMat)
	maps(&mapped.Drawables[0].Parts[0].Material)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.8}, math3d.DegToRad(40), float32(w)/h, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	mat := mapped.Drawables[0].Parts[0].Material
	cpuMat := render3d.PBRMaterial{BaseColor: mat.BaseColor.XYZ(), Metallic: mat.Metallic, Roughness: mat.Roughness, Sheen: mat.Sheen, Subsurface: mat.Subsurface, Curvature: lobeSphereCurvature}
	scaled(&cpuMat)

	if n := pixelsDiffering(renderLobesSoftware(t, mapped, cam, rig, w, h), renderLobesSoftware(t, unmapped, cam, rig, w, h), 6); n < 60 {
		t.Errorf("software renderer: %d pixels differ by more than 6 from the material without maps, want at least 60", n)
	}
	var fullImg *image.RGBA
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{{"full", nil}, {"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}}} {
		t.Run(prof.name, func(t *testing.T) {
			img := renderFeatureApp(t, mapped, cam, &rig, w, h, prof.opts...)
			if fullImg == nil {
				fullImg = img
			} else if d := featureMaxPixelDiff(fullImg, img); d > 1 {
				t.Errorf("full vs NoGPUCompute max channel diff = %d, want <= 1", d)
			}
			if n := pixelsDiffering(img, renderFeatureApp(t, unmapped, cam, &rig, w, h, prof.opts...), 6); n < 60 {
				t.Errorf("%d pixels differ by more than 6 from the material without maps, want at least 60", n)
			}
			for _, n := range normals {
				p := n.Scale(0.5)
				px, py := projectToPixel(cam, p, w, h)
				want := render3d.ShadePoint(p, n, cam.Pos.Sub(p).Norm(), cpuMat, rig)
				checkChannelClose(t, fmt.Sprintf("normal %.2f", n), img.RGBAAt(px, py), want, 6)
			}
			assertReference(t, gametest.GoldenPath("", golden), img)
		})
	}
}

// TestMaterialSheenMapsGoldenAndCPUParity tints the sheen by a sheen color map and halves its roughness by the alpha of a sheen roughness map whose color is black, so only its alpha may count.
func TestMaterialSheenMapsGoldenAndCPUParity(t *testing.T) {
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 0.5, Y: -0.4, Z: -0.7681146}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2},
			{Direction: math3d.Vec3{X: 0.6, Y: -0.3, Z: 0.7416198}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.95, Z: 0.9}, Intensity: 3},
		},
	}
	tint := color.NRGBA{R: 255, G: 96, B: 40, A: 255}
	checkLobeMapGolden(t, "material_sheen_maps", "baseColor: '#2a2f4a'\nroughness: 0.8\nsheen:\n  color: '#ffffff'\n  roughness: 0.8\n",
		func(m *scenemodel.Material) {
			m.SheenColorTexture = solidLobeTexture("sheen color", tint)
			m.SheenRoughnessTexture = solidLobeTexture("sheen roughness", gocolorAlpha(128))
		},
		func(m *render3d.PBRMaterial) {
			m.Sheen.Color = [3]float32{m.Sheen.Color[0] * srgb8(tint.R), m.Sheen.Color[1] * srgb8(tint.G), m.Sheen.Color[2] * srgb8(tint.B)}
			m.Sheen.Roughness *= 128.0 / 255
		},
		rig, []math3d.Vec3{{Z: 1}, math3d.Vec3{X: -0.45, Y: 0.3, Z: 0.84}.Norm()})
}

// TestMaterialSubsurfaceMapsGoldenAndCPUParity halves a solid subsurface's amount by the alpha of a black diffuse transmission map, tints it by a diffuse transmission color map, and makes it thin with a thickness map whose green is 0, so the sphere lights through its back as a leaf does.
func TestMaterialSubsurfaceMapsGoldenAndCPUParity(t *testing.T) {
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.03},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 1, Y: -0.2, Z: -0.15}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 3},
		},
	}
	tint := color.NRGBA{R: 60, G: 255, B: 120, A: 255}
	checkLobeMapGolden(t, "material_subsurface_maps", "baseColor: '#e8cbb4'\nroughness: 0.6\nsubsurface:\n  amount: 0.9\n  color: '#ffffff'\n  radius: 0.05\n",
		func(m *scenemodel.Material) {
			m.SubsurfaceTexture = solidLobeTexture("diffuse transmission", gocolorAlpha(128))
			m.SubsurfaceColorTexture = solidLobeTexture("diffuse transmission color", tint)
			m.ThicknessTexture = solidLobeTexture("thickness", color.NRGBA{R: 255, B: 255, A: 255})
		},
		func(m *render3d.PBRMaterial) {
			m.Subsurface.Amount *= 128.0 / 255
			m.Subsurface.Color = [3]float32{srgb8(tint.R), srgb8(tint.G), srgb8(tint.B)}
			m.Subsurface.Radius = 0
		},
		rig, []math3d.Vec3{{Z: 1}, math3d.Vec3{X: 0.3, Y: 0.1, Z: 0.95}.Norm(), math3d.Vec3{X: -0.5, Y: 0.1, Z: 0.86}.Norm()})
}

// gocolorAlpha returns black at alpha a, a map whose color must not count.
func gocolorAlpha(a uint8) color.NRGBA { return color.NRGBA{A: a} }

// TestGLTFLobeTexturesImportAndExportRoundTrip gives the crate's materials every sheen, diffuse transmission and thickness texture, checks that Build carries them, that ExportGLB writes them back in their extensions, and that building the exported file reads the same pixels into the same fields.
func TestGLTFLobeTexturesImportAndExportRoundTrip(t *testing.T) {
	doc, err := gltf.Load(crateGLB(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range doc.Materials {
		doc.Materials[i].Sheen = &gltf.Sheen{ColorFactor: math3d.Vec3{X: 1, Y: 0.8, Z: 0.6}, ColorTexture: &gltf.TextureRef{TextureIndex: 0}, RoughnessFactor: 0.5, RoughnessTexture: &gltf.TextureRef{TextureIndex: 0}}
		doc.Materials[i].DiffuseTransmission = &gltf.DiffuseTransmission{Factor: 0.4, Texture: &gltf.TextureRef{TextureIndex: 0}, ColorFactor: math3d.Vec3{X: 1, Y: 1, Z: 1}, ColorTexture: &gltf.TextureRef{TextureIndex: 0}}
		doc.Materials[i].Volume = &gltf.Volume{ThicknessFactor: 0.1, ThicknessTexture: &gltf.TextureRef{TextureIndex: 0}, AttenuationDistance: 0.02}
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	lobeMaps := func(m *scenemodel.Material) map[string]*scenemodel.Texture {
		return map[string]*scenemodel.Texture{
			"sheen color": m.SheenColorTexture, "sheen roughness": m.SheenRoughnessTexture,
			"subsurface": m.SubsurfaceTexture, "subsurface color": m.SubsurfaceColorTexture, "thickness": m.ThicknessTexture,
		}
	}
	var src *scenemodel.Material
	for _, d := range built.Drawables {
		for i := range d.Parts {
			m := &d.Parts[i].Material
			for name, tex := range lobeMaps(m) {
				if tex == nil || tex.Image == nil {
					t.Fatalf("%s part: Build dropped the %s texture", d.Node.Name, name)
				}
			}
			if src == nil {
				src = m
			}
		}
	}
	if src == nil {
		t.Fatal("the crate has no parts")
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	for _, s := range report.Skipped {
		if s.Kind == "material_property" || s.Kind == "ktx2_texture" {
			t.Errorf("skipped %+v, want every material property and texture written", s)
		}
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_sheen", "KHR_materials_diffuse_transmission", "KHR_materials_volume"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	for _, m := range loaded.Materials {
		if m.Sheen == nil || m.Sheen.ColorTexture == nil || m.Sheen.RoughnessTexture == nil ||
			m.DiffuseTransmission == nil || m.DiffuseTransmission.Texture == nil || m.DiffuseTransmission.ColorTexture == nil ||
			m.Volume == nil || m.Volume.ThicknessTexture == nil {
			t.Fatalf("material %q: sheen %+v, diffuse transmission %+v, volume %+v, want every texture", m.Name, m.Sheen, m.DiffuseTransmission, m.Volume)
		}
	}

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	got := &rt.Drawables[0].Parts[0].Material
	if got.Subsurface.Radius != src.Subsurface.Radius {
		t.Errorf("radius = %v, want %v", got.Subsurface.Radius, src.Subsurface.Radius)
	}
	want := lobeMaps(src)
	for name, tex := range lobeMaps(got) {
		if tex == nil || tex.Image == nil {
			t.Fatalf("round trip dropped the %s texture", name)
		}
		if a, b := imageNRGBA(tex.Image), imageNRGBA(want[name].Image); string(a.Pix) != string(b.Pix) || a.Rect.Size() != b.Rect.Size() {
			t.Errorf("%s texture pixels changed in the round trip", name)
		}
	}
}

func imageNRGBA(img image.Image) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func TestGLBGlassVolumeRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name                string
		thickness, distance float32
		color               math3d.Vec3
		mapped, diffuse     bool
	}{
		{"tinted", .4, 2, math3d.Vec3{X: .25, Y: .64, Z: 1}, false, false},
		{"unbounded", .3, float32(math.Inf(1)), math3d.Vec3{X: 1, Y: 1, Z: 1}, true, false},
		{"thin", 0, 3, math3d.Vec3{}, true, false},
		{"combined", .6, 1.2, math3d.Vec3{X: .2, Y: .5, Z: .7}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.Load(crateGLB(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			for i := range doc.Materials {
				m := &doc.Materials[i]
				m.Transmission = &gltf.Transmission{Factor: 1}
				m.Volume = &gltf.Volume{ThicknessFactor: tc.thickness, AttenuationDistance: tc.distance, AttenuationColor: tc.color}
				if tc.mapped {
					m.Volume.ThicknessTexture = &gltf.TextureRef{TextureIndex: 0}
				}
				if tc.diffuse {
					m.DiffuseTransmission = &gltf.DiffuseTransmission{Factor: .4, ColorFactor: math3d.Vec3{X: 1, Y: 1, Z: 1}}
				}
			}
			scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "glass", Model: "glass.glb"}}}}}
			for pass := range 2 {
				built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"glass.glb": doc}})
				if err != nil {
					t.Fatal(err)
				}
				mat := built.Drawables[0].Parts[0].Material
				if (mat.Subsurface.Amount > 0) != tc.diffuse || tc.diffuse && mat.Subsurface.Radius != tc.distance {
					t.Fatalf("unexpected scattering %+v", mat.Subsurface)
				}
				data := exportBytes(t, built, scenemodel.ExportOptions{})
				doc, err = gltf.Load(data, nil)
				if err != nil {
					t.Fatal(err)
				}
				if len(doc.Materials) == 0 || !slices.Contains(doc.ExtensionsUsed, "KHR_materials_volume") {
					t.Fatalf("pass %d: lost volume", pass)
				}
				for _, m := range doc.Materials {
					v := m.Volume
					if v == nil || v.ThicknessFactor != tc.thickness || v.AttenuationColor != tc.color || v.AttenuationDistance != tc.distance || (v.ThicknessTexture != nil) != tc.mapped {
						t.Fatalf("pass %d: wrong volume %+v", pass, v)
					}
					if m.Transmission == nil || m.Transmission.Factor != 1 || (m.DiffuseTransmission != nil) != tc.diffuse {
						t.Fatalf("pass %d: transmission changed", pass)
					}
				}
			}
		})
	}
}
