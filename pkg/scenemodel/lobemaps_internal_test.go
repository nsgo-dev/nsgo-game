package scenemodel

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"regexp"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// webGPUStageBindingLimit is WebGPU's default maxSampledTexturesPerShaderStage and maxSamplersPerShaderStage, which the web backend's device keeps.
const webGPUStageBindingLimit = 16

var (
	wgslTextureDecl = regexp.MustCompile(`(?m)^@group\(\d+\) @binding\(\d+\) var \w+: texture_`)
	wgslSamplerDecl = regexp.MustCompile(`(?m)^@group\(\d+\) @binding\(\d+\) var \w+: sampler`)
)

// TestLobeMappedFeatureShadersCompile turns every feature shader variant into its lobe-mapped variant, with and without a specular layer, a normal map and lit decals, and checks that it compiles within NSGo's source limit and within WebGPU's 16 sampled textures and 16 samplers per stage.
func TestLobeMappedFeatureShadersCompile(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, colored := range []bool{false, true} {
				for _, v := range []int{0, 1, 2, 3} {
					normal, specLayer := v&1 != 0, v&2 != 0
					name := fmt.Sprintf("fallback=%v linear=%v colored=%v normal=%v speclayer=%v", fallback, linear, colored, normal, specLayer)
					src, _ := featureLitShader(fallback, linear, colored)
					src, err := lobeMappedFeaturesWGSL(src, normal)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					if specLayer {
						if src, err = specularLayerFeaturesWGSL(src); err != nil {
							t.Fatalf("%s: %v", name, err)
						}
					}
					if normal {
						if src, err = normalMappedFeaturesWGSL(src, colored); err != nil {
							t.Fatalf("%s: %v", name, err)
						}
					}
					want := fmt.Sprintf("@group(3) @binding(%d) var lobe_maps_tex", lobeMapBinding(normal))
					if !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(src) {
						t.Errorf("%s: no %q", name, want)
					}
					decals, err := withSceneDecalsWGSL(src)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					for variant, s := range map[string]string{"": src, " with lit decals": decals} {
						if len(s) > litDecalShaderSizeLimit {
							t.Errorf("%s%s: %d bytes, over NSGo's %d", name, variant, len(s), litDecalShaderSizeLimit)
						}
						if _, err := gpu.CompileWGSL(s); err != nil {
							t.Errorf("%s%s: %v", name, variant, err)
						}
						tex, samp := len(wgslTextureDecl.FindAllString(s, -1)), len(wgslSamplerDecl.FindAllString(s, -1))
						if tex < 7 || samp < 7 {
							t.Fatalf("%s%s: counted %d textures and %d samplers, fewer than the material group's own", name, variant, tex, samp)
						}
						if tex > webGPUStageBindingLimit || samp > webGPUStageBindingLimit {
							t.Errorf("%s%s: %d textures and %d samplers, over WebGPU's %d per stage", name, variant, tex, samp, webGPUStageBindingLimit)
						}
					}
				}
			}
		}
	}
}

// TestLobeTexturesFollowTheShadedLobes checks that Renderer samples a lobe texture only for a lobe it shades: a sheen map needs a sheen color, subsurface maps an amount, a thickness map a solid subsurface, and none of them a transmissive part.
func TestLobeTexturesFollowTheShadedLobes(t *testing.T) {
	tex := func(name string) *Texture { return &Texture{Name: name, Image: image.NewNRGBA(image.Rect(0, 0, 1, 1))} }
	sheenC, sheenR, ss, ssC, thick, mask := tex("sheen color"), tex("sheen roughness"), tex("subsurface"), tex("subsurface color"), tex("thickness"), tex("tint mask")
	spec, specC, irid, iridT := tex("specular"), tex("specular color"), tex("iridescence"), tex("iridescence thickness")
	all := Material{SheenColorTexture: sheenC, SheenRoughnessTexture: sheenR, SubsurfaceTexture: ss, SubsurfaceColorTexture: ssC, ThicknessTexture: thick, SpecularTexture: spec, SpecularColorTexture: specC, IridescenceTexture: irid, IridescenceThicknessTexture: iridT}
	sheen := render3d.SheenFeature{Color: [3]float32{1, 1, 1}, Roughness: 0.5}
	thin := render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 1, 1}}
	solid := thin
	solid.Radius = 0.1
	for _, tc := range []struct {
		name   string
		edit   func(m *Material)
		want   [lobeTexCount]*Texture
		layers [lobeLayerCount]int
	}{
		{"no lobes", func(m *Material) { m.Rim.Amount = 0.5 }, [lobeTexCount]*Texture{}, [lobeLayerCount]int{-1, -1, -1, -1, -1, -1, -1}},
		{"sheen", func(m *Material) { m.Sheen = sheen }, [lobeTexCount]*Texture{sheenC, sheenR, nil, nil, nil}, [lobeLayerCount]int{0, -1, -1, -1, -1, -1, -1}},
		{"thin subsurface", func(m *Material) { m.Subsurface = thin }, [lobeTexCount]*Texture{nil, nil, ss, ssC, nil}, [lobeLayerCount]int{-1, 0, -1, -1, -1, -1, -1}},
		{"solid subsurface", func(m *Material) { m.Subsurface = solid }, [lobeTexCount]*Texture{nil, nil, ss, ssC, thick}, [lobeLayerCount]int{-1, 0, 1, -1, -1, -1, -1}},
		{"both", func(m *Material) { m.Sheen, m.Subsurface = sheen, solid }, [lobeTexCount]*Texture{sheenC, sheenR, ss, ssC, thick}, [lobeLayerCount]int{0, 1, 2, -1, -1, -1, -1}},
		{"tint mask", func(m *Material) { m.TintMaskTexture = mask }, [lobeTexCount]*Texture{lobeTexTintMask: mask}, [lobeLayerCount]int{-1, -1, -1, 0, -1, -1, -1}},
		{"both and a tint mask", func(m *Material) { m.Sheen, m.Subsurface, m.TintMaskTexture = sheen, solid, mask }, [lobeTexCount]*Texture{sheenC, sheenR, ss, ssC, thick, mask}, [lobeLayerCount]int{0, 1, 2, 3, -1, -1, -1}},
		{"transmissive", func(m *Material) { m.Sheen, m.Subsurface, m.TintMaskTexture, m.Transmission = sheen, solid, mask, 1 }, [lobeTexCount]*Texture{}, [lobeLayerCount]int{-1, -1, -1, -1, -1, -1, -1}},
		{"specular maps without a specular layer", func(m *Material) {
			m.Rim.Amount, m.Specular = 0.5, MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}}
			m.SpecularTexture, m.SpecularColorTexture = nil, nil
			m.Iridescence = MaterialIridescence{Factor: 1}
		}, [lobeTexCount]*Texture{}, [lobeLayerCount]int{-1, -1, -1, -1, -1, -1, -1}},
		{"specular and film", func(m *Material) {
			m.Specular = MaterialSpecular{Enabled: true, Factor: 0.5, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}}
			m.Iridescence = MaterialIridescence{Factor: 1, ThicknessMinimum: 100, ThicknessMaximum: 400}
		}, [lobeTexCount]*Texture{lobeTexSpecular: spec, lobeTexSpecularColor: specC, lobeTexIridescence: irid, lobeTexIridescenceThickness: iridT}, [lobeLayerCount]int{-1, -1, -1, -1, 0, 1, 2}},
		{"film without specular", func(m *Material) {
			m.Iridescence = MaterialIridescence{Factor: 1, ThicknessMaximum: 400}
		}, [lobeTexCount]*Texture{lobeTexIridescence: irid, lobeTexIridescenceThickness: iridT}, [lobeLayerCount]int{-1, -1, -1, -1, -1, 0, 1}},
		{"specular without a film", func(m *Material) {
			m.Specular = MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 1}}
			m.Iridescence = MaterialIridescence{Factor: 1}
		}, [lobeTexCount]*Texture{lobeTexSpecular: spec, lobeTexSpecularColor: specC}, [lobeLayerCount]int{-1, -1, -1, -1, 0, -1, -1}},
		{"transmissive specular", func(m *Material) {
			m.Specular, m.Transmission = MaterialSpecular{Enabled: true, Factor: 0.5}, 1
		}, [lobeTexCount]*Texture{}, [lobeLayerCount]int{-1, -1, -1, -1, -1, -1, -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := all
			tc.edit(&m)
			got := lobeTextures(&m)
			if got != tc.want {
				t.Errorf("lobeTextures = %v, want %v", got, tc.want)
			}
			if layers, _ := lobeLayerSources(got); layers != tc.layers {
				t.Errorf("layers = %v, want %v", layers, tc.layers)
			}
			if drawsLobeMaps(&m) != (tc.want != [lobeTexCount]*Texture{} || drawsSpecularLayer(&m)) {
				t.Errorf("drawsLobeMaps = %v", drawsLobeMaps(&m))
			}
		})
	}
}

// TestLobeMapPixelsKeepStraightColor checks that resampling keeps the color of texels whose alpha is 0, which a packed sheen roughness or subsurface amount may be, and interpolates between texel centers.
func TestLobeMapPixelsKeepStraightColor(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 0})
	img.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 100, B: 250, A: 255})
	if got := lobeMapPixels(img, 2, 1); string(got) != string(img.Pix) {
		t.Errorf("same size = %v, want %v", got, img.Pix)
	}
	got := lobeMapPixels(img, 4, 1)
	want := []byte{200, 100, 50, 0, 150, 100, 100, 64, 50, 100, 200, 191, 0, 100, 250, 255}
	if string(got) != string(want) {
		t.Errorf("4x1 = %v, want %v", got, want)
	}
}

// TestLobeMapsCompileOnlyForMappedParts draws a rim part and then sheen parts with a sheen color map, one of them normal-mapped, and checks that the lobe-mapped layouts and pipelines exist only once mapped parts are drawn, that the software GPU draws them without error, and that the array holds one sheen layer named in the feature uniform.
func TestLobeMapsCompileOnlyForMappedParts(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {current: true}
      - id: ball
        mesh: sphere
        material: materials/m.material.yaml
      - id: bumpy
        mesh: sphere
        x: 1.2
        material: materials/n.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	var flat bytes.Buffer
	nm := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(nm.Pix); i += 4 {
		nm.Pix[i], nm.Pix[i+1], nm.Pix[i+2], nm.Pix[i+3] = 128, 128, 255, 255
	}
	if err := png.Encode(&flat, nm); err != nil {
		t.Fatal(err)
	}
	build := func(material string) *Built {
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fstest.MapFS{
			"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\n" + material)},
			"materials/n.material.yaml": {Data: []byte("type: material\nversion: 1\nnormalMap: {texture: textures/flat_n.png, scale: 1}\n" + material)},
			"textures/flat_n.png":       {Data: flat.Bytes()},
		}))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	draw := func(r *Renderer) {
		t.Helper()
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}

	rim := build("rim: {amount: 0.5}\nsheen: {color: '#ffffff'}\n")
	rimR, err := NewRenderer(nil, sr.Device(), rim, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rimR.Close() })
	if ids := preparedPipelines(t, rimR, rim); ids["ball"] != featurePipelineBit || ids["bumpy"] != featurePipelineBit|normalMapPipelineBit {
		t.Fatalf("pipelines = %v, want ball=%d and bumpy=%d", ids, featurePipelineBit, featurePipelineBit|normalMapPipelineBit)
	}
	draw(rimR)
	if rimR.featureLobeTexLayout != nil || rimR.featureLobeNormalTexLayout != nil {
		t.Error("a part without lobe maps created a lobe-mapped layout")
	}
	for v := range rimR.featureLobePipes {
		for i, p := range rimR.featureLobePipes[v] {
			if p != nil {
				t.Fatalf("a part without lobe maps compiled featureLobePipes[%d][%d]", v, i)
			}
		}
	}

	mapped := build("sheen: {color: '#ffffff'}\n")
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range img.Pix {
		img.Pix[i] = 128
	}
	for _, d := range mapped.Drawables {
		d.Parts[0].Material.SheenColorTexture = &Texture{Name: "sheen", Image: img, Sampler: render3d.SamplerLinearRepeat()}
	}
	mappedR, err := NewRenderer(nil, sr.Device(), mapped, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mappedR.Close() })
	if ids := preparedPipelines(t, mappedR, mapped); ids["ball"] != featurePipelineBit || ids["bumpy"] != featurePipelineBit|normalMapPipelineBit {
		t.Fatalf("pipelines = %v, want ball=%d and bumpy=%d", ids, featurePipelineBit, featurePipelineBit|normalMapPipelineBit)
	}
	draw(mappedR)
	if mappedR.featureLobeTexLayout == nil || mappedR.featureLobePipes[featurePipeVariant(false, false)][0] == nil {
		t.Fatal("a lobe-mapped part did not create its layout and pipelines")
	}
	if mappedR.featureLobeNormalTexLayout == nil || mappedR.featureLobePipes[featurePipeVariant(false, true)][0] == nil {
		t.Fatal("a normal-mapped lobe-mapped part did not create its layout and pipelines")
	}
	if mappedR.featurePipes[0] != nil || mappedR.featureNormalPipes[0] != nil {
		t.Error("lobe-mapped parts compiled the plain feature pipelines too")
	}
	var lm *lobeMapArray
	for _, sm := range mappedR.materials {
		if sm != nil && sm.lobeMaps != nil {
			lm = sm.lobeMaps
		}
	}
	if lm == nil {
		t.Fatal("no material holds lobe maps")
	}
	if lm.layers != [lobeLayerCount]float32{1, 0, 0, 0} {
		t.Errorf("layers = %v, want the sheen in layer 1 alone", lm.layers)
	}
	if lm.bytes == 0 || mappedR.residentTextureBytes < lm.bytes {
		t.Errorf("resident texture bytes %d do not count the %d-byte lobe map array", mappedR.residentTextureBytes, lm.bytes)
	}
}
