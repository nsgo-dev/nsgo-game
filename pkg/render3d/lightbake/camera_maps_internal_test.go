package lightbake

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// halvesImage returns an 8x1 NRGBA image whose left four texels are left and right four are right.
func halvesImage(left, right color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 1))
	for x := range 8 {
		c := left
		if x >= 4 {
			c = right
		}
		img.SetNRGBA(x, 0, c)
	}
	return img
}

// pixelAtU returns the radiance of the middle-row pixel of a frontCamera render of cameraQuad(1), which fills the view with U along +X, at texture coordinate u.
func pixelAtU(img *CameraImage, u float32) math3d.Vec3 {
	x := int(u * float32(img.Width))
	return img.At(min(x, img.Width-1), img.Height/2)
}

func TestRenderCameraSamplesEmissiveTextureWithUVTransform(t *testing.T) {
	tex := halvesImage(color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 188, G: 0, B: 0, A: 255})
	mat := Material{Emissive: math3d.Vec3{X: 2, Y: 2, Z: 2}, EmissiveTexture: tex}
	render := func(m Material) *CameraImage {
		t.Helper()
		// cameraQuad(1) fills frontCamera's 2 m view exactly, U running along +X.
		scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: m}}}
		img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 16, Height: 16, Samples: 1})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	img := render(mat)
	red := render3d.SRGBToLinearChannel(188.0 / 255)
	if got := pixelAtU(img, 0.15); !(relErr(got.X, 2) <= 1e-3) || !(relErr(got.Y, 2) <= 1e-3) {
		t.Errorf("white half = %v, want the emissive factor (2, 2, 2)", got)
	}
	if got := pixelAtU(img, 0.85); !(relErr(got.X, 2*red) <= 1e-3) || got.Y != 0 {
		t.Errorf("red half = %v, want (%v, 0, 0)", got, 2*red)
	}
	// Offsetting U by half a repeat swaps the halves.
	mat.UVTransform = render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: [2]float32{0.5, 0}}
	img = render(mat)
	if got := pixelAtU(img, 0.15); !(relErr(got.X, 2*red) <= 1e-3) || got.Y != 0 {
		t.Errorf("with uv offset 0.5, left half = %v, want the red texel", got)
	}
}

func TestRenderCameraOcclusionTextureDimsSkyLightOnly(t *testing.T) {
	occ := halvesImage(color.NRGBA{R: 255, A: 255}, color.NRGBA{R: 64, A: 255})
	sky := Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Intensity: 1}
	render := func(lights []StaticLight, strength float32) *CameraImage {
		t.Helper()
		scene := &Scene{
			Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1, OcclusionTexture: occ, OcclusionStrength: strength}}},
			Lights: lights,
			Sky:    sky,
		}
		img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 16, Height: 16, Samples: 256, Bounces: 1, Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	img := render(nil, 1)
	open, occluded := pixelAtU(img, 0.15), pixelAtU(img, 0.85)
	want := float32(64.0/255) * open.Y
	t.Logf("sky-lit plane: unoccluded %.4f, occlusion 64/255 %.4f", open.Y, occluded.Y)
	if !(relErr(occluded.Y, want) <= 0.06) {
		t.Errorf("sky light under occlusion 64/255 = %.4f, want %.4f", occluded.Y, want)
	}
	half := pixelAtU(render(nil, 0.5), 0.85)
	if want := (1 + 0.5*(64.0/255-1)) * open.Y; !(relErr(half.Y, want) <= 0.06) {
		t.Errorf("occlusionStrength 0.5: sky light %.4f, want %.4f", half.Y, want)
	}
	// A directional light is direct light, which occlusion never dims.
	sky.Enabled = false
	sun := []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 2}}
	lit := render(sun, 1)
	if a, b := pixelAtU(lit, 0.15), pixelAtU(lit, 0.85); !(relErr(b.Y, a.Y) <= 1e-4) {
		t.Errorf("directional light: unoccluded %.4f, occluded %.4f, want equal", a.Y, b.Y)
	}
}

// TestRenderCameraIgnoresOcclusionMaps renders a plane under an occlusion map with IgnoreOcclusionMaps exactly as one without a map.
func TestRenderCameraIgnoresOcclusionMaps(t *testing.T) {
	occ := halvesImage(color.NRGBA{R: 255, A: 255}, color.NRGBA{A: 255})
	scene := func(tex image.Image) *Scene {
		return &Scene{
			Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1, OcclusionTexture: tex, OcclusionStrength: 1}}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Intensity: 1},
		}
	}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	for _, tc := range []struct {
		name string
		opts CameraRenderOptions
	}{
		{"CPU", CameraRenderOptions{}},
		{"RayQuery", CameraRenderOptions{GPUDevice: sr.Device(), GPUWaiter: sr}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.opts
			o.Width, o.Height, o.Samples, o.Bounces, o.Seed = 8, 8, 8, 1, 5
			want := renderPaths(t, scene(nil), frontCamera(), o).Pix
			mapped := scene(occ)
			if got := renderPaths(t, mapped, frontCamera(), o).Pix; slices.Equal(got, want) {
				t.Fatal("the occlusion map changes nothing by default")
			}
			o.IgnoreOcclusionMaps = true
			if got := renderPaths(t, mapped, frontCamera(), o).Pix; !slices.Equal(got, want) {
				t.Errorf("with IgnoreOcclusionMaps pixels = %v, want those without a map %v", got, want)
			}
			if mapped.Meshes[0].Material.OcclusionTexture == nil {
				t.Error("IgnoreOcclusionMaps changed the caller's scene")
			}
		})
	}
}

func TestRenderCameraAlphaBlendLetsLightThroughByAlpha(t *testing.T) {
	// A blended quad at z = 1 over a lit floor at z = 0, both facing the camera and the light: the floor's shadow keeps 1 - alpha of the light, and the camera sees alpha of the quad over the rest.
	floor := Material{BaseColor: math3d.Vec3One(), Roughness: 1, IOR: 1}
	for _, alpha := range []float32{0.25, 0.7} {
		cover := Material{BaseColor: math3d.Vec3{}, Roughness: 1, IOR: 1, AlphaMode: render3d.AlphaBlend, Alpha: alpha, DoubleSided: true}
		scene := &Scene{
			Meshes: []StaticMesh{
				{Object: "floor", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: floor},
				{Object: "cover", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: cover},
			},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: math.Pi}},
		}
		img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 16, Height: 16, Samples: 1024, DirectOnly: true, Seed: 2})
		if err != nil {
			t.Fatal(err)
		}
		bare := img.At(1, 1).Y // outside the cover: lit floor, albedo 1 under irradiance pi
		center := img.At(8, 8).Y
		// The black cover hides alpha of the floor, and the floor behind it gets 1 - alpha of the light.
		want := (1 - alpha) * (1 - alpha) * bare
		t.Logf("alpha %.2f: bare floor %.4f, through the cover %.4f (want %.4f)", alpha, bare, center, want)
		if !(math.Abs(float64(center-want)) <= 0.03) {
			t.Errorf("alpha %.2f: floor through the cover %.4f, want %.4f", alpha, center, want)
		}
	}
}

// TestSobolSamplerSpreadsBlendedCoverage looks at a glowing wall through a faint pane with a few triangles to each pixel: at opacity alpha the pane must stop close to that share of every pixel's samples, far closer than independent choices would, without changing the mean.
func TestSobolSamplerSpreadsBlendedCoverage(t *testing.T) {
	const samples = 64
	glow := Material{Emissive: math3d.Vec3One(), Roughness: 1, IOR: 1}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	for _, alpha := range []float32{0.06, 0.4} {
		pane := Material{Roughness: 1, IOR: 1, AlphaMode: render3d.AlphaBlend, Alpha: alpha, DoubleSided: true}
		scene := &Scene{Meshes: []StaticMesh{
			{Object: "wall", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: glow},
			{Object: "pane", Mesh: patchMesh(20, flatPatch(1.5)), World: math3d.Translate(math3d.Vec3{Z: 1}), Material: pane},
		}}
		for _, tc := range []struct {
			name string
			opts CameraRenderOptions
		}{
			{"CPU", CameraRenderOptions{Width: 16, Height: 16}},
			// The software device is slow.
			{"RayQuery", CameraRenderOptions{Width: 5, Height: 5, GPUDevice: sr.Device(), GPUWaiter: sr}},
		} {
			spread := func(sampler CameraSampler) (mean, deviation float64) {
				o := tc.opts
				o.Samples, o.DirectOnly, o.Seed, o.Sampler = samples, true, 3, sampler
				pix := renderPaths(t, scene, frontCamera(), o).Pix
				for _, p := range pix {
					mean += float64(p.Y) / float64(len(pix))
				}
				for _, p := range pix {
					d := float64(p.Y) - float64(1-alpha)
					deviation += d * d / float64(len(pix))
				}
				return mean, math.Sqrt(deviation)
			}
			chance := math.Sqrt(float64(alpha*(1-alpha)) / samples)
			mean, got := spread(CameraSamplerSobol)
			_, independent := spread(CameraSamplerIndependent)
			t.Logf("alpha %.2f on %s: mean %.4f, deviation %.4f, %.4f with independent samples, %.4f by chance", alpha, tc.name, mean, got, independent, chance)
			if !(math.Abs(mean-float64(1-alpha)) <= 0.004) {
				t.Errorf("alpha %.2f on %s: mean %.4f, want %.4f", alpha, tc.name, mean, 1-alpha)
			}
			if !(got <= 0.4*chance) {
				t.Errorf("alpha %.2f on %s: pixels deviate by %.4f, want less than 0.4 of the %.4f of independent choices", alpha, tc.name, got, chance)
			}
		}
	}
}

func TestRenderCameraWithoutMapsKeepsMaterialsUntouched(t *testing.T) {
	scene := cornerScene()
	maps := make(map[cameraTexKey]*rgbaTexture)
	for i := range scene.Meshes {
		if cm := newCameraMaps(&scene.Meshes[i].Material, false, math3d.Mat4Identity(), maps); cm != nil {
			t.Fatalf("mesh %q: camera maps %+v for a material with no textures beyond the base color and no alpha", scene.Meshes[i].Object, cm)
		}
	}
	// The identity transform written out is still the identity.
	m := Material{UVTransform: render3d.IdentityUVTransform()}
	if cm := newCameraMaps(&m, false, math3d.Mat4Identity(), maps); cm != nil {
		t.Fatal("identity UV transform made camera maps")
	}
}

// TestDecodeKTX2TexturesNamesTheTexture checks that a KTX2 texture the tracer cannot decode fails with an error naming its slot and texture, instead of rendering untextured.
func TestDecodeKTX2TexturesNamesTheTexture(t *testing.T) {
	bad := func(name string) *scenemodel.Texture {
		return &scenemodel.Texture{Name: name, KTX2: &scenemodel.KTX2Data{Bytes: []byte("not a ktx2 file")}}
	}
	for _, tc := range []struct {
		slot string
		name string
		set  func(*scenemodel.Part, *scenemodel.Texture)
		get  func(*Material) image.Image
	}{
		{"emissive", "textures/glow.ktx2", func(p *scenemodel.Part, tex *scenemodel.Texture) { p.Material.EmissiveTexture = tex }, func(m *Material) image.Image { return m.EmissiveTexture }},
		{"specular", "textures/spec.ktx2", func(p *scenemodel.Part, tex *scenemodel.Texture) { p.Material.SpecularTexture = tex }, func(m *Material) image.Image { return m.SpecularTexture }},
		{"specular color", "textures/spec_color.ktx2", func(p *scenemodel.Part, tex *scenemodel.Texture) { p.Material.SpecularColorTexture = tex }, func(m *Material) image.Image { return m.SpecularColorTexture }},
		{"iridescence", "textures/irid.ktx2", func(p *scenemodel.Part, tex *scenemodel.Texture) { p.Material.IridescenceTexture = tex }, func(m *Material) image.Image { return m.IridescenceTexture }},
		{"iridescence thickness", "textures/irid_thickness.ktx2", func(p *scenemodel.Part, tex *scenemodel.Texture) { p.Material.IridescenceThicknessTexture = tex }, func(m *Material) image.Image { return m.IridescenceThicknessTexture }},
	} {
		var p scenemodel.Part
		tc.set(&p, bad(tc.name))
		var mat Material
		err := decodeKTX2Textures(&mat, &p, map[*scenemodel.Texture]image.Image{})
		want := tc.slot + " texture " + tc.name
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("decodeKTX2Textures error = %v, want one naming %s", err, want)
		}
		if tc.get(&mat) != nil {
			t.Fatalf("%s: an undecodable KTX2 texture left an image", tc.slot)
		}
	}
}

// TestPartMaterialSpecular checks that partMaterial copies KHR_materials_specular factors, textures and samplers from scenemodel.Material, for both opaque and transmissive parts, and leaves them zero when unset.
func TestPartMaterialSpecular(t *testing.T) {
	var plain scenemodel.Part
	if m := partMaterial(&plain); m.Specular != (MaterialSpecular{}) || m.SpecularTexture != nil || m.SpecularColorTexture != nil || m.Samplers.Specular != nil || m.Samplers.SpecularColor != nil {
		t.Fatalf("unset specular copied as %+v", m)
	}
	specImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	colImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	specSampler := render3d.SamplerOptions{MagFilter: gpu.FilterNearest, AddressU: gpu.AddressClampToEdge}
	colSampler := render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressV: gpu.AddressMirrorRepeat}
	p := scenemodel.Part{
		Material: scenemodel.Material{
			Transmission: 1,
			Specular: scenemodel.MaterialSpecular{
				Enabled: true,
				Factor:  0.4,
				Color:   math3d.Vec3{X: 1, Y: 0.5, Z: 0.25},
			},
			SpecularTexture:      &scenemodel.Texture{Image: specImg, Sampler: specSampler},
			SpecularColorTexture: &scenemodel.Texture{Image: colImg, Sampler: colSampler},
		},
	}
	m := partMaterial(&p)
	want := MaterialSpecular{Enabled: true, Factor: 0.4, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.25}}
	if m.Specular != want {
		t.Fatalf("Specular = %+v, want %+v", m.Specular, want)
	}
	if m.SpecularTexture != specImg || m.SpecularColorTexture != colImg {
		t.Fatalf("specular textures not copied")
	}
	if m.Samplers.Specular == nil || *m.Samplers.Specular != specSampler {
		t.Fatalf("Samplers.Specular = %+v, want %+v", m.Samplers.Specular, specSampler)
	}
	if m.Samplers.SpecularColor == nil || *m.Samplers.SpecularColor != colSampler {
		t.Fatalf("Samplers.SpecularColor = %+v, want %+v", m.Samplers.SpecularColor, colSampler)
	}
}

// TestPartMaterialIridescence checks that partMaterial copies KHR_materials_iridescence factors, textures and samplers from scenemodel.Material, for both opaque and transmissive parts, and leaves them zero when unset.
func TestPartMaterialIridescence(t *testing.T) {
	var plain scenemodel.Part
	if m := partMaterial(&plain); m.Iridescence != (MaterialIridescence{}) || m.IridescenceTexture != nil || m.IridescenceThicknessTexture != nil || m.Samplers.Iridescence != nil || m.Samplers.IridescenceThickness != nil {
		t.Fatalf("unset iridescence copied as %+v", m)
	}
	iridImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	thickImg := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	iridSampler := render3d.SamplerOptions{MagFilter: gpu.FilterNearest, AddressU: gpu.AddressClampToEdge}
	thickSampler := render3d.SamplerOptions{MagFilter: gpu.FilterLinear, AddressV: gpu.AddressMirrorRepeat}
	p := scenemodel.Part{
		Material: scenemodel.Material{
			Transmission: 1,
			Iridescence: scenemodel.MaterialIridescence{
				Factor:           0.75,
				IOR:              1.6,
				ThicknessMinimum: 120,
				ThicknessMaximum: 480,
			},
			IridescenceTexture:          &scenemodel.Texture{Image: iridImg, Sampler: iridSampler},
			IridescenceThicknessTexture: &scenemodel.Texture{Image: thickImg, Sampler: thickSampler},
		},
	}
	m := partMaterial(&p)
	want := MaterialIridescence{Factor: 0.75, IOR: 1.6, ThicknessMinimum: 120, ThicknessMaximum: 480}
	if m.Iridescence != want {
		t.Fatalf("Iridescence = %+v, want %+v", m.Iridescence, want)
	}
	if m.IridescenceTexture != iridImg || m.IridescenceThicknessTexture != thickImg {
		t.Fatalf("iridescence textures not copied")
	}
	if m.Samplers.Iridescence == nil || *m.Samplers.Iridescence != iridSampler {
		t.Fatalf("Samplers.Iridescence = %+v, want %+v", m.Samplers.Iridescence, iridSampler)
	}
	if m.Samplers.IridescenceThickness == nil || *m.Samplers.IridescenceThickness != thickSampler {
		t.Fatalf("Samplers.IridescenceThickness = %+v, want %+v", m.Samplers.IridescenceThickness, thickSampler)
	}
}

// TestEnsureValidReflection checks the shading-normal correction over many view directions and tilted normals: a normal whose mirror reflection already clears the surface is returned bit for bit, and any other comes back unit length, between it and the geometric normal, with the reflection at least min(0.9 v·ng, 0.01) above the surface.
func TestEnsureValidReflection(t *testing.T) {
	ng := math3d.Vec3{Y: 1}
	rng := newTexelRNG(3, 1, 0, 0)
	corrected := 0
	for range 20000 {
		v := sampleCosineHemisphere(ng, rng.float32(), rng.float32())
		n := sampleCosineHemisphere(ng, rng.float32(), rng.float32())
		if v.Dot(ng) < 1e-3 || n.Dot(v) <= 0 {
			continue
		}
		got := ensureValidReflection(ng, v, n)
		threshold := min(0.9*v.Dot(ng), 0.01)
		if n.Scale(2*n.Dot(v)).Sub(v).Dot(ng) >= threshold {
			if got != n {
				t.Fatalf("v %v, n %v: valid normal changed to %v", v, n, got)
			}
			continue
		}
		corrected++
		if l := got.Len(); !(math.Abs(float64(l-1)) <= 1e-4) {
			t.Fatalf("v %v, n %v: corrected normal %v has length %v", v, n, got, l)
		}
		if r := got.Scale(2 * got.Dot(v)).Sub(v).Dot(ng); !(r >= threshold-1e-4) {
			t.Fatalf("v %v, n %v: corrected normal %v reflects to height %v, want at least %v", v, n, got, r, threshold)
		}
		if !(got.Cross(n).Dot(ng.Cross(n)) >= -1e-5) || !(got.Dot(ng) >= n.Dot(ng)-1e-5) {
			t.Fatalf("v %v, n %v: corrected normal %v is not bent toward ng", v, n, got)
		}
	}
	if corrected < 100 {
		t.Fatalf("only %d of the sampled normals needed correction", corrected)
	}
}

// TestPartMaterialDispersion checks that partMaterial copies KHR_materials_dispersion for transmissive parts, and not for opaque ones, whose bakes the RayQuery path would otherwise refuse.
func TestPartMaterialDispersion(t *testing.T) {
	for _, tc := range []struct{ transmission, dispersion, want float32 }{{0, 0, 0}, {1, 0, 0}, {1, 0.55, 0.55}, {0.5, 2, 2}, {0, 0.55, 0}} {
		p := scenemodel.Part{Material: scenemodel.Material{Transmission: tc.transmission, Dispersion: tc.dispersion}}
		if got := partMaterial(&p).Dispersion; got != tc.want {
			t.Errorf("transmission %v, dispersion %v: copied %v, want %v", tc.transmission, tc.dispersion, got, tc.want)
		}
	}
}
