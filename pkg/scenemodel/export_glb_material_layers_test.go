package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// materialLayerColors gives every specular, anisotropy and iridescence texture slot its own solid color, so a round trip that swaps two slots' images fails.
var materialLayerColors = map[string]color.NRGBA{
	"specular":              {R: 10, G: 20, B: 30, A: 200},
	"specular color":        {R: 250, G: 128, B: 64, A: 255},
	"anisotropy":            {R: 255, G: 128, B: 180, A: 255},
	"iridescence":           {R: 220, G: 0, B: 0, A: 255},
	"iridescence thickness": {R: 0, G: 90, B: 0, A: 255},
}

// materialLayerMaps returns m's specular, anisotropy and iridescence textures by the names materialLayerColors uses.
func materialLayerMaps(m *scenemodel.Material) map[string]*scenemodel.Texture {
	return map[string]*scenemodel.Texture{
		"specular": m.SpecularTexture, "specular color": m.SpecularColorTexture,
		"anisotropy":  m.AnisotropyTexture,
		"iridescence": m.IridescenceTexture, "iridescence thickness": m.IridescenceThicknessTexture,
	}
}

// addSolidGLTFTexture appends a 2 by 2 PNG of c to doc as a data URI image and a texture without a sampler, returning a reference to it.
func addSolidGLTFTexture(t *testing.T, doc *gltf.Document, name string, c color.NRGBA) *gltf.TextureRef {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	doc.Images = append(doc.Images, gltf.Image{Name: name, URI: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), MimeType: "image/png", BufferView: -1})
	doc.Textures = append(doc.Textures, gltf.Texture{Sampler: -1, Source: len(doc.Images) - 1, BasisSource: -1, WebPSource: -1})
	return &gltf.TextureRef{TextureIndex: len(doc.Textures) - 1, Scale: 1, Strength: 1}
}

// buildMaterialLayersScene builds the crate with every material carrying KHR_materials_specular, KHR_materials_anisotropy, KHR_materials_iridescence and KHR_materials_dispersion (over transmission and a volume, which dispersion needs), each texture slot a distinct solid image.
func buildMaterialLayersScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := gltf.Load(crateGLB(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]*gltf.TextureRef{}
	for _, name := range []string{"specular", "specular color", "anisotropy", "iridescence", "iridescence thickness"} {
		refs[name] = addSolidGLTFTexture(t, doc, name, materialLayerColors[name])
	}
	for i := range doc.Materials {
		m := &doc.Materials[i]
		m.Specular = &gltf.Specular{Factor: 0.6, Texture: refs["specular"], ColorFactor: math3d.Vec3{X: 1.5, Y: 0.8, Z: 0.25}, ColorTexture: refs["specular color"]}
		m.Anisotropy = &gltf.Anisotropy{Strength: 0.7, Rotation: 1.25, Texture: refs["anisotropy"]}
		m.Iridescence = &gltf.Iridescence{Factor: 0.9, Texture: refs["iridescence"], IOR: 1.6, ThicknessMinimum: 120, ThicknessMaximum: 380, ThicknessTexture: refs["iridescence thickness"]}
		m.Dispersion = &gltf.Dispersion{Dispersion: 0.25}
		m.Transmission = &gltf.Transmission{Factor: 1}
		m.Volume = &gltf.Volume{ThicknessFactor: 0.5, AttenuationDistance: float32(math.Inf(1)), AttenuationColor: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "crate", Model: "models/crate.glb"}}}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"models/crate.glb": doc}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// TestGLTFMaterialLayersImportAndExportRoundTrip checks that Build carries KHR_materials_specular, anisotropy, iridescence and dispersion with their textures into Material, anisotropy into the renderer's feature uniform, that ExportGLB writes all four back, and that the exported file loads and builds to the same factors and the same pixels in the same slots.
func TestGLTFMaterialLayersImportAndExportRoundTrip(t *testing.T) {
	built := buildMaterialLayersScene(t)
	wantSpecular := scenemodel.MaterialSpecular{Enabled: true, Factor: 0.6, Color: math3d.Vec3{X: 1.5, Y: 0.8, Z: 0.25}}
	wantIridescence := scenemodel.MaterialIridescence{Factor: 0.9, IOR: 1.6, ThicknessMinimum: 120, ThicknessMaximum: 380}
	checkMaterial := func(stage string, m *scenemodel.Material) {
		t.Helper()
		if m.Specular != wantSpecular {
			t.Errorf("%s: Specular = %+v, want %+v", stage, m.Specular, wantSpecular)
		}
		if m.Anisotropy.Strength != 0.7 || m.Anisotropy.Rotation != 1.25 {
			t.Errorf("%s: Anisotropy = %+v, want strength 0.7 rotation 1.25", stage, m.Anisotropy)
		}
		if u := m.FeatureUniform(); u.AnisotropyStrength != 0.7 || u.AnisotropyRotation != 1.25 {
			t.Errorf("%s: FeatureUniform = %+v, want the glTF anisotropy", stage, u)
		}
		if m.Iridescence != wantIridescence {
			t.Errorf("%s: Iridescence = %+v, want %+v", stage, m.Iridescence, wantIridescence)
		}
		if m.Dispersion != 0.25 {
			t.Errorf("%s: Dispersion = %v, want 0.25", stage, m.Dispersion)
		}
		for name, tex := range materialLayerMaps(m) {
			if tex == nil || tex.Image == nil {
				t.Fatalf("%s: no %s texture", stage, name)
			}
			want := materialLayerColors[name]
			if got := color.NRGBAModel.Convert(tex.Image.At(tex.Image.Bounds().Min.X, tex.Image.Bounds().Min.Y)).(color.NRGBA); got != want {
				t.Errorf("%s: %s texture = %v, want %v", stage, name, got, want)
			}
		}
	}
	for _, d := range built.Drawables {
		for i := range d.Parts {
			checkMaterial("Build", &d.Parts[i].Material)
		}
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
	for _, ext := range []string{"KHR_materials_specular", "KHR_materials_anisotropy", "KHR_materials_iridescence", "KHR_materials_dispersion"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Errorf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	if len(loaded.Materials) == 0 {
		t.Fatal("exported no materials")
	}
	for _, m := range loaded.Materials {
		if sp := m.Specular; sp == nil || sp.Factor != 0.6 || sp.ColorFactor != wantSpecular.Color || sp.Texture == nil || sp.ColorTexture == nil {
			t.Errorf("material %q specular = %+v", m.Name, sp)
		}
		if an := m.Anisotropy; an == nil || an.Strength != 0.7 || an.Rotation != 1.25 || an.Texture == nil {
			t.Errorf("material %q anisotropy = %+v", m.Name, an)
		}
		if ir := m.Iridescence; ir == nil || ir.Factor != 0.9 || ir.IOR != 1.6 || ir.ThicknessMinimum != 120 || ir.ThicknessMaximum != 380 || ir.Texture == nil || ir.ThicknessTexture == nil {
			t.Errorf("material %q iridescence = %+v", m.Name, ir)
		}
		if dp := m.Dispersion; dp == nil || dp.Dispersion != 0.25 {
			t.Errorf("material %q dispersion = %+v", m.Name, dp)
		}
	}

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	for _, d := range rt.Drawables {
		for i := range d.Parts {
			checkMaterial("rebuilt", &d.Parts[i].Material)
		}
	}
}

// TestExportGLBMaterialLayersFromCode checks the materials ExportGLB writes for the new fields when parts are built in code: defaults omitted where glTF has them, a negative anisotropy turned a quarter turn, nothing for materials that leave the fields unset, and errors for values glTF cannot hold.
func TestExportGLBMaterialLayersFromCode(t *testing.T) {
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	t.Run("negative anisotropy", func(t *testing.T) {
		built := singleTriangleScene(t, scenemodel.Material{Name: "brushed", BaseColor: white, Roughness: 0.4, Anisotropy: render3d.AnisotropyFeature{Strength: -0.5, Rotation: 0.25}})
		loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		an := loaded.Materials[0].Anisotropy
		if an == nil || an.Strength != 0.5 || an.Rotation != float32(0.25+math.Pi/2) || an.Texture != nil {
			t.Fatalf("anisotropy = %+v, want strength 0.5 rotation 0.25+pi/2", an)
		}
	})
	t.Run("anisotropy tangents", func(t *testing.T) {
		// glTF requires a tangent space for KHR_materials_anisotropy, so a code-built part without tangents is written with MikkTSpace tangents from its UVs, or the fallback tangent of each normal without UVs.
		for _, tc := range []struct {
			name string
			uvs  bool
			want math3d.Vec4
		}{{"uvs", true, math3d.Vec4{X: 1, W: -1}}, {"no uvs", false, math3d.Vec4{X: 1, W: 1}}} {
			t.Run(tc.name, func(t *testing.T) {
				built := singleTriangleScene(t, scenemodel.Material{Name: "brushed", BaseColor: white, Roughness: 0.4, Anisotropy: render3d.AnisotropyFeature{Strength: 0.5}})
				if !tc.uvs {
					built.Drawables[0].Parts[0].Mesh.UVs = nil
				}
				loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
				if err != nil {
					t.Fatal(err)
				}
				tangents := loaded.Meshes[0].Primitives[0].Tangents
				if len(tangents) != 3 {
					t.Fatalf("TANGENT has %d values, want 3", len(tangents))
				}
				for i, tg := range tangents {
					if !(math.Abs(float64(tg.X-tc.want.X)) <= 1e-5) || !(math.Abs(float64(tg.Y)) <= 1e-5) || !(math.Abs(float64(tg.Z)) <= 1e-5) || tg.W != tc.want.W {
						t.Errorf("tangent %d = %+v, want %+v", i, tg, tc.want)
					}
				}
			})
		}
	})
	t.Run("specular black", func(t *testing.T) {
		built := singleTriangleScene(t, scenemodel.Material{Name: "matte", BaseColor: white, Roughness: 1, Specular: scenemodel.MaterialSpecular{Enabled: true}})
		loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		if sp := loaded.Materials[0].Specular; sp == nil || sp.Factor != 0 || sp.ColorFactor != (math3d.Vec3{}) {
			t.Fatalf("specular = %+v, want factor 0 and black", sp)
		}
	})
	t.Run("iridescence default IOR", func(t *testing.T) {
		built := singleTriangleScene(t, scenemodel.Material{Name: "film", BaseColor: white, Roughness: 1, Iridescence: scenemodel.MaterialIridescence{Factor: 1, ThicknessMaximum: 300}})
		loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		if ir := loaded.Materials[0].Iridescence; ir == nil || ir.Factor != 1 || ir.IOR != 1.3 || ir.ThicknessMinimum != 0 || ir.ThicknessMaximum != 300 {
			t.Fatalf("iridescence = %+v, want factor 1, IOR 1.3 and 0 to 300 nm", ir)
		}
	})
	t.Run("unset", func(t *testing.T) {
		built := singleTriangleScene(t, scenemodel.Material{Name: "plain", BaseColor: white, Roughness: 1, Anisotropy: render3d.AnisotropyFeature{Rotation: 1}})
		data := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		if m := loaded.Materials[0]; len(m.Extensions) != 0 || len(loaded.ExtensionsUsed) != 0 {
			t.Fatalf("extensions = %v, used %v, want none", m.Extensions, loaded.ExtensionsUsed)
		}
	})
	for _, tc := range []struct {
		name string
		mat  scenemodel.Material
	}{
		{"specular texture without specular", scenemodel.Material{SpecularTexture: solidLobeTexture("s", materialLayerColors["specular"])}},
		{"specular factor above 1", scenemodel.Material{Specular: scenemodel.MaterialSpecular{Enabled: true, Factor: 1.5}}},
		{"specular color negative", scenemodel.Material{Specular: scenemodel.MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: -1}}}},
		{"anisotropy strength above 1", scenemodel.Material{Anisotropy: render3d.AnisotropyFeature{Strength: 2}}},
		{"anisotropy rotation NaN", scenemodel.Material{Anisotropy: render3d.AnisotropyFeature{Strength: 0.5, Rotation: float32(math.NaN())}}},
		{"iridescence IOR below 1", scenemodel.Material{Iridescence: scenemodel.MaterialIridescence{Factor: 1, IOR: 0.5}}},
		{"iridescence thickness negative", scenemodel.Material{Iridescence: scenemodel.MaterialIridescence{Factor: 1, ThicknessMinimum: -1}}},
		{"dispersion negative", scenemodel.Material{Dispersion: -0.1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.mat.BaseColor, tc.mat.Roughness = white, 1
			built := singleTriangleScene(t, tc.mat)
			if err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
				t.Fatal("ExportGLB accepted the material")
			}
		})
	}
}

// TestKhronosMaterialLayerSamplesRoundTrip builds the Khronos samples that use KHR_materials_specular (GlamVelvetSofa) and KHR_materials_iridescence (SunglassesKhronos), exports them, and checks every exported material keeps its source material's factors. The samples' images are not kept in testdata, so their core texture slots are cleared first.
func TestKhronosMaterialLayerSamplesRoundTrip(t *testing.T) {
	for _, tc := range []struct{ model, ext string }{
		{"GlamVelvetSofa", "KHR_materials_specular"},
		{"SunglassesKhronos", "KHR_materials_iridescence"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			src, err := gltf.LoadFS(os.DirFS("../gltf/testdata/khronos/"+tc.model+"/glTF"), tc.model+".gltf")
			if err != nil {
				t.Fatal(err)
			}
			byName := map[string]gltf.Material{}
			for i := range src.Materials {
				m := &src.Materials[i]
				m.BaseColorTexture, m.MetallicRoughnessTexture, m.NormalTexture, m.OcclusionTexture, m.EmissiveTexture = nil, nil, nil, nil, nil
				byName[m.Name] = *m
			}
			scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.gltf"}}}}}
			built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), &mapModelResolver{models: map[string]*gltf.Document{"m.gltf": src}})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			if !slices.Contains(loaded.ExtensionsUsed, tc.ext) {
				t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, tc.ext)
			}
			for _, got := range loaded.Materials {
				want, ok := byName[got.Name]
				if !ok {
					t.Fatalf("exported material %q has no source material", got.Name)
				}
				if (got.Specular == nil) != (want.Specular == nil) || got.Specular != nil && *got.Specular != *want.Specular {
					t.Errorf("material %q specular = %+v, want %+v", got.Name, got.Specular, want.Specular)
				}
				if (got.Iridescence == nil) != (want.Iridescence == nil) || got.Iridescence != nil && *got.Iridescence != *want.Iridescence {
					t.Errorf("material %q iridescence = %+v, want %+v", got.Name, got.Iridescence, want.Iridescence)
				}
			}
		})
	}
}
