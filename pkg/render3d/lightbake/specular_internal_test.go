package lightbake

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"

	"github.com/nsgo-dev/nsgo/gpu"
)

func specular(factor, r, g, b float32) MaterialSpecular {
	return MaterialSpecular{Enabled: true, Factor: factor, Color: math3d.Vec3{X: r, Y: g, Z: b}}
}

// allSpecular returns scene with s on every material.
func allSpecular(scene *Scene, s MaterialSpecular) *Scene {
	for i := range scene.Meshes {
		scene.Meshes[i].Material.Specular = s
	}
	return scene
}

// layeredCorner is probedCorner with sheen, anisotropy and a half-metallic, half-transmissive box, so every lobe is in view.
func layeredCorner() *Scene {
	s := probedCorner()
	s.Meshes[0].Material.Sheen = render3d.SheenFeature{Color: [3]float32{0.5, 0.4, 0.3}, Roughness: 0.4}
	s.Meshes[1].Material.Roughness, s.Meshes[1].Material.Anisotropy = 0.4, render3d.AnisotropyFeature{Strength: 0.7, Rotation: 0.3}
	s.Meshes = append(s.Meshes, StaticMesh{Object: "semi", Mesh: closedBoxMesh(0.2, 0.2, 0.2), World: math3d.Translate(math3d.Vec3{X: -0.6, Y: 0.2, Z: 1.3}), Material: Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.5, Z: 0.2}, Metallic: 0.5, Roughness: 0.3, Transmission: 0.4, IOR: 1.3}})
	return s
}

// constantImage returns a 2x2 image of color c.
func constantImage(c color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.SetNRGBA(i%2, i/2, c)
	}
	return img
}

// everyLobe turns on the options that add code paths of their own.
func everyLobe() CameraRenderOptions {
	return CameraRenderOptions{Width: 40, Height: 30, Samples: 8, Bounces: 3, Seed: 7, Caustics: &CausticsOptions{Photons: 20000}, TransmissiveShadows: true, RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}}
}

// imageDifference returns the summed distance between a and b's pixels as a share of a's summed radiance.
func imageDifference(t *testing.T, a, b *CameraImage) float32 {
	t.Helper()
	var total, delta float32
	for i, c := range a.Pix {
		total += c.Len()
		delta += c.Sub(b.Pix[i]).Len()
	}
	if !(total > 0) {
		t.Fatal("black image")
	}
	return delta / total
}

// reflectedAlbedo integrates s's reflection times the cosine over the hemisphere around +Z for a view at theta. It runs over the half vector h, at (pi/2) x^2 from the normal, where a narrow highlight stays round at any view; the incoming directions then weigh 4 (v.h).
func reflectedAlbedo(s *surface, theta float64) math3d.Vec3 {
	n := math3d.Vec3{Z: 1}
	v := math3d.Vec3{X: float32(math.Sin(theta)), Z: float32(math.Cos(theta))}
	const nTheta, nPhi = 500, 180
	var sum [3]float64
	for i := range nTheta {
		x0, x1 := float64(i)/nTheta, float64(i+1)/nTheta
		th0, th1 := math.Pi/2*x0*x0, math.Pi/2*x1*x1
		th := 0.5 * (th0 + th1)
		solid := (math.Cos(th0) - math.Cos(th1)) * 2 * math.Pi / nPhi
		for j := range nPhi {
			phi := (float64(j) + 0.5) / nPhi * 2 * math.Pi
			h := math3d.Vec3{X: float32(math.Sin(th) * math.Cos(phi)), Y: float32(math.Sin(th) * math.Sin(phi)), Z: float32(math.Cos(th))}
			vh := v.Dot(h)
			l := h.Scale(2 * vh).Sub(v)
			if vh <= 0 || l.Z <= 0 {
				continue
			}
			f, w := s.evalReflect(n, v, l), solid*float64(4*vh*l.Z)
			sum[0] += float64(f.X) * w
			sum[1] += float64(f.Y) * w
			sum[2] += float64(f.Z) * w
		}
	}
	return math3d.Vec3{X: float32(sum[0]), Y: float32(sum[1]), Z: float32(sum[2])}
}

// TestSpecularDefaultsRenderSameBits checks that spelling out Factor 1 and a white Color, or leaving Enabled off beside other values, renders the bits of materials that never mention them, on the CPU with every option and through the GPU lighting pass, which keeps running.
func TestSpecularDefaultsRenderSameBits(t *testing.T) {
	o := everyLobe()
	plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
	assertImagesBitIdentical(t, plain, renderProbes(t, allSpecular(layeredCorner(), specular(1, 1, 1, 1)), cornerCamera(), o))
	assertImagesBitIdentical(t, plain, renderProbes(t, allSpecular(layeredCorner(), MaterialSpecular{Factor: 0.5, Color: math3d.Vec3{X: 3}}), cornerCamera(), o))

	hw := openTestGPU(t)
	o = CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 1, Hardware: hw, HardwareShadows: true, HardwareShading: true}
	plain = renderProbes(t, layeredCorner(), cornerCamera(), o)
	explicit := renderProbes(t, allSpecular(layeredCorner(), specular(1, 1, 1, 1)), cornerCamera(), o)
	assertImagesBitIdentical(t, plain, explicit)
	if explicit.HardwareLightSamples == 0 {
		t.Error("default specular inputs turned the GPU lighting pass off")
	}
}

// TestSpecularNearDefaultsMatchDefaults checks the code for active specular inputs against the code for none: a factor a millionth below 1 takes the first through every lobe, layer, normal map, glass interior, caustic photon, shadow ray and random walk, with nearly the same numbers and the same random stream.
func TestSpecularNearDefaultsMatchDefaults(t *testing.T) {
	o := everyLobe()
	plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
	near := renderProbes(t, allSpecular(layeredCorner(), specular(1-1e-6, 1, 1, 1)), cornerCamera(), o)
	if d := imageDifference(t, plain, near); !(d <= 0.01) {
		t.Errorf("images differ by %v of their radiance", d)
	}
}

// TestSpecularEvaluationMatchesEvaluatePBR compares evalSpecular at the defaults with render3d.EvaluatePBR, which it re-derives, for each layer.
func TestSpecularEvaluationMatchesEvaluatePBR(t *testing.T) {
	base := math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.1}
	sheen := render3d.SheenFeature{Color: [3]float32{0.2, 0.9, 0.5}, Roughness: 0.3}
	n := math3d.Vec3{Z: 1}
	for name, m := range map[string]Material{
		"plastic":     {BaseColor: base, Roughness: 0.3},
		"half metal":  {BaseColor: base, Metallic: 0.5, Roughness: 0.5, IOR: 1.8},
		"coated":      {BaseColor: base, Roughness: 0.6, Clearcoat: 0.7, ClearcoatRoughness: 0.2},
		"sheen":       {BaseColor: base, Roughness: 0.2, Sheen: sheen, Clearcoat: 0.5, ClearcoatRoughness: 0.4},
		"brushed":     {BaseColor: base, Roughness: 0.4, Anisotropy: render3d.AnisotropyFeature{Strength: 0.8, Rotation: 0.6}},
		"translucent": {BaseColor: base, Roughness: 0.4, Transmission: 0.3, Subsurface: render3d.SubsurfaceFeature{Amount: 0.6, Color: [3]float32{1, 1, 1}}},
	} {
		rng := newTexelRNG(1, 2, 3, 4)
		for range 2000 {
			v := sampleCosineHemisphere(n, rng.float32(), rng.float32())
			l := sampleCosineHemisphere(n, rng.float32(), rng.float32())
			s := newSurface(&m, base, n.Dot(v))
			want := s.evalReflect(n, v, l)
			s.tintSpecular(specular(1, 1, 1, 1), m.IOR, n.Dot(v))
			if got := s.evalReflect(n, v, l); !(got.Sub(want).Len() <= 1e-4*want.Len()+1e-5) {
				t.Fatalf("%s: v %v, l %v: %v, want EvaluatePBR's %v", name, v, l, got, want)
			}
		}
	}
}

// TestSpecularMatteKeepsDiffuseShare checks that a surface FilterGlossy makes matte keeps the diffuse light its specular inputs leave it: with factor 0 nothing is taken by the dropped reflection, so plastic is Lambertian, and at the defaults a surface without sheen, whose isolation evalMatte only approximates, gets evalMatte's result.
func TestSpecularMatteKeepsDiffuseShare(t *testing.T) {
	base := math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.1}
	n := math3d.Vec3{Z: 1}
	rng := newTexelRNG(5, 6, 7, 8)
	for range 500 {
		v := sampleCosineHemisphere(n, rng.float32(), rng.float32())
		l := sampleCosineHemisphere(n, rng.float32(), rng.float32())
		m := Material{BaseColor: base, Roughness: 0.3, Specular: specular(0, 1, 1, 1)}
		s := newSurface(&m, base, n.Dot(v))
		s.dropGlossy()
		want := base.Scale(invPi)
		if got := s.evalReflect(n, v, l); !(got.Sub(want).Len() <= 1e-5) {
			t.Fatalf("factor 0: v %v, l %v: %v, want Lambert's %v", v, l, got, want)
		}
		coated := Material{BaseColor: base, Roughness: 0.4, Transmission: 0.2, Clearcoat: 0.5, ClearcoatRoughness: 0.2}
		plain := newSurface(&coated, base, n.Dot(v))
		plain.dropGlossy()
		want = plain.evalReflect(n, v, l)
		tinted := newSurface(&coated, base, n.Dot(v))
		tinted.tintSpecular(specular(1, 1, 1, 1), coated.IOR, n.Dot(v))
		tinted.dropGlossy()
		if got := tinted.evalReflect(n, v, l); !(got.Sub(want).Len() <= 1e-4*want.Len()+1e-5) {
			t.Fatalf("defaults: v %v, l %v: %v, want evalMatte's %v", v, l, got, want)
		}
	}
}

// TestSpecularBoundary checks the reflectance of a smooth boundary: the formula of KHR_materials_specular at normal and grazing incidence, clamping, and total internal reflection.
func TestSpecularBoundary(t *testing.T) {
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
	if p, tint := specular(0.5, 1, 0.5, 0).boundary(1, 1.5, 1.5); !near(p, 0.02) || !near(tint.X, 1) || !near(tint.Y, 0.5) || !near(tint.Z, 0) {
		t.Errorf("normal incidence reflects %v of color %v, want 0.02 of (1, 0.5, 0)", p, tint)
	}
	if p, tint := specular(0.5, 1, 0.5, 0).boundary(1e-5, 1.5, 1.5); !near(p, 0.5) || !(tint.Sub(math3d.Vec3One()).Len() <= 1e-3) {
		t.Errorf("grazing incidence reflects %v of color %v, want 0.5 of white", p, tint)
	}
	if p, tint := specular(1, 100, 100, 100).boundary(0.7, 1.5, 1.5); p != 1 || tint != math3d.Vec3One() {
		t.Errorf("F0 past 1 reflects %v of color %v, want 1 of white", p, tint)
	}
	if p, _ := specular(0, 1, 1, 1).boundary(0.3, 1.5, 1.5); p != 0 {
		t.Errorf("factor 0 reflects %v, want 0", p)
	}
	if p, tint := specular(0, 0, 0, 0).boundary(0.3, 1/1.5, 1.5); p != 1 || tint != math3d.Vec3One() {
		t.Errorf("past the critical angle %v of color %v reflects, want all of it", p, tint)
	}
}

// TestSpecularSphereHighlight lights a sphere from beside the camera. With factor 0 it shows no highlight at any roughness and as much diffuse light as Lambert's law gives; a color tints the highlight and not the diffuse light around it.
func TestSpecularSphereHighlight(t *testing.T) {
	const size, intensity = 48, 3
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 0.6, 1, 0.1, 10)
	toLight := math3d.Vec3{X: 0.5, Y: 0.4, Z: 1}.Norm()
	render := func(base math3d.Vec3, roughness float32, s MaterialSpecular) *CameraImage {
		return renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(0.5, 48, 32), World: math3d.Mat4Identity(), Material: Material{BaseColor: base, Roughness: roughness, Specular: s}}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: toLight.Scale(-1), Color: math3d.Vec3One(), Intensity: intensity}},
		}, cam, CameraRenderOptions{Width: size, Height: size, Samples: 4, DirectOnly: true})
	}
	peak := func(img *CameraImage) (at int) {
		for i, c := range img.Pix {
			if c.Y > img.Pix[at].Y {
				at = i
			}
		}
		return at
	}
	gray := math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	const lambert = 0.5 * intensity / math.Pi
	plain, none := render(gray, 0.2, MaterialSpecular{}), render(gray, 0.2, specular(0, 1, 1, 1))
	highlight := peak(plain)
	if !(plain.Pix[highlight].Y > 1.5*lambert) {
		t.Fatalf("the default highlight is %v, want well above the diffuse %v", plain.Pix[highlight].Y, lambert)
	}
	if top := none.Pix[peak(none)].Y; !(relErr(top, lambert) <= 0.01) {
		t.Errorf("factor 0 peaks at %v, want the diffuse %v", top, lambert)
	}
	rough := render(gray, 1, specular(0, 1, 1, 1))
	for i, c := range none.Pix {
		if !(c.Sub(rough.Pix[i]).Len() <= 1e-5) {
			t.Fatalf("factor 0: pixel %d is %v at roughness 0.2 and %v at 1, want no trace of the specular lobe", i, c, rough.Pix[i])
		}
	}

	// A black base shows the reflection alone.
	tint := math3d.Vec3{X: 1, Y: 0.5, Z: 0.1}
	white, tinted := render(math3d.Vec3{}, 0.2, MaterialSpecular{}).Pix[highlight], render(math3d.Vec3{}, 0.2, specular(1, tint.X, tint.Y, tint.Z)).Pix[highlight]
	if want := mulVec3(white, tint); !(relErr(tinted.X, want.X) <= 0.01) || !(relErr(tinted.Y, want.Y) <= 0.01) || !(relErr(tinted.Z, want.Z) <= 0.01) {
		t.Errorf("tinted highlight = %v, want %v", tinted, want)
	}
	// Away from the highlight the diffuse light stays gray: the base loses the largest channel's share on every channel.
	img := render(gray, 0.2, specular(1, 1, 0, 0))
	for y := range size {
		for x := range size / 4 {
			if c := img.At(x, y); !(math.Abs(float64(c.X-c.Z)) <= 0.01*lambert) {
				t.Fatalf("pixel (%d, %d) = %v, want gray diffuse light", x, y, c)
			}
		}
	}
}

// TestSpecularWhiteFurnace puts a white dielectric in a uniform white sky. What the plane reflects matches the integral of the BSDF, so sampling is unbiased, and seen from up to 45 degrees it does not exceed the light that arrives. Seen at a grazing angle glTF's layering returns more than arrives with or without the extension, since the base loses Schlick's term at the half vector and not at the view angle; there no input returns more than a black color at factor 1, where the base loses the least.
func TestSpecularWhiteFurnace(t *testing.T) {
	inputs := []MaterialSpecular{specular(0, 1, 1, 1), specular(0.3, 1, 1, 1), specular(0.7, 0.2, 1, 0.5), specular(1, 0, 0, 0), specular(1, 8, 4, 2), specular(1, 100, 100, 100)}
	for _, roughness := range []float32{0.15, 0.5, 1} {
		for _, theta := range []float64{0, math.Pi / 4, 1.4} {
			view := math3d.Vec3{X: float32(math.Sin(theta)), Z: float32(math.Cos(theta))}
			cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.002, 1, 0.1, 10)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
			mat := Material{BaseColor: math3d.Vec3One(), Roughness: roughness}
			limit := float32(1.005)
			if theta > 1 {
				worst := mat
				worst.Specular = specular(1, 0, 0, 0)
				s := newSurface(&worst, worst.BaseColor, view.Z)
				limit = max(limit, maxChannel(reflectedAlbedo(&s, theta))+1e-4)
			}
			for _, spec := range inputs {
				mat.Specular = spec
				s := newSurface(&mat, mat.BaseColor, view.Z)
				want := reflectedAlbedo(&s, theta)
				if !(maxChannel(want) <= limit) {
					t.Errorf("roughness %v, %.0f degrees, %+v reflects %v of the light, want at most %v", roughness, theta*180/math.Pi, spec, want, limit)
				}
				if spec.Factor == 0 && !(want.Sub(math3d.Vec3One()).Len() <= 5e-3) {
					t.Errorf("roughness %v, factor 0 reflects %v, want all light back", roughness, want)
				}
				img := renderProbes(t, &Scene{
					Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: mat}},
					Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
				}, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 14, Bounces: 1, Seed: 3})
				if got := img.Pix[0]; !(got.Sub(want).Len() <= 0.03) {
					t.Errorf("roughness %v, %.0f degrees, %+v: rendered %v, want the BSDF's integral %v", roughness, theta*180/math.Pi, spec, got, want)
				}
			}
		}
	}
}

// TestSpecularGlassFurnace looks at a clear glass ball in a uniform white sky: reflection, refraction and the way back out never return more than arrives, and with factor 0 the ball disappears where nothing reflects inside it.
func TestSpecularGlassFurnace(t *testing.T) {
	for _, spec := range []MaterialSpecular{{}, specular(0, 1, 1, 1), specular(0.5, 1, 1, 1), specular(1, 0.1, 1, 0.4), specular(1, 10, 10, 10)} {
		img := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(0.5, 32, 24), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1, IOR: 1.5, Specular: spec}}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}, scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 0.3, 1, 0.1, 10), CameraRenderOptions{Width: 8, Height: 8, Samples: 256, Bounces: 12, Seed: 3})
		var mean math3d.Vec3
		for _, c := range img.Pix {
			mean = mean.Add(c.Scale(1.0 / 64))
		}
		if !(maxChannel(mean) <= 1.005) || !(min(mean.X, mean.Y, mean.Z) > 0.85) {
			t.Errorf("%+v returns %v, want nearly all of 1 and no more", spec, mean)
		}
		if spec.Enabled && spec.Factor == 0 && !(mean.X >= 0.985) {
			t.Errorf("factor 0 returns %v, want 1 but for microfacet masking", mean)
		}
	}
}

// TestSpecularGlassExit looks out of a clear glass box from inside, head-on in a white sky. Each face reflects the share p of the light, tinted, and lets the rest out untinted, so one bounce sees 1 - p and two add what the opposite face lets out of the reflection.
func TestSpecularGlassExit(t *testing.T) {
	spec := specular(1, 10, 1, 0)
	const p = 0.4
	for bounces, want := range map[int]math3d.Vec3{1: {X: 1 - p, Y: 1 - p, Z: 1 - p}, 2: {X: (1 - p) * (1 + p), Y: (1 - p) * (1 + 0.1*p), Z: 1 - p}} {
		img := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "box", Mesh: closedBoxMesh(1, 1, 1), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, Specular: spec}}},
			Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3One()},
		}, scene3d.NewOrthographicCamera(math3d.Vec3{}, 0.01, 1, 0.1, 10), CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 14, Bounces: bounces, Seed: 5})
		// The share is a coin toss per sample, with a standard error of 0.004.
		if got := img.Pix[0]; !(got.Sub(want).Len() <= 0.025) {
			t.Errorf("%d bounces see %v, want %v", bounces, got, want)
		}
	}
}

// TestSpecularLightSamplingMatchesBSDFSampling lights a glossy tinted plane by an emissive panel. With no bounce light sampling carries the whole estimate, with one the two strategies share it by the power heuristic, and both must agree, with and without a normal map.
func TestSpecularLightSamplingMatchesBSDFSampling(t *testing.T) {
	tilt := constantImage(color.NRGBA{R: 170, G: 128, B: 240, A: 255})
	for name, normal := range map[string]image.Image{"flat": nil, "normal-mapped": tilt} {
		mesh := cameraQuad(4)
		mesh.Tangents = make([]math3d.Vec4, len(mesh.Positions))
		for i := range mesh.Tangents {
			mesh.Tangents[i] = math3d.Vec4{X: 1, W: 1}
		}
		scene := &Scene{Meshes: []StaticMesh{
			{Object: "plane", Mesh: mesh, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Roughness: 0.3, NormalTexture: normal, NormalScale: 1, Specular: specular(0.8, 9, 5, 1)}},
			{Object: "panel", Mesh: cameraQuad(0.6), World: math3d.Translate(math3d.Vec3{X: 1.2, Z: 1.5}).Mul(math3d.RotateY(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 3, Y: 3, Z: 3}}},
		}}
		view := math3d.Vec3{X: -0.6, Z: 0.8}
		cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.02, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		mean := func(bounces int) (c math3d.Vec3) {
			o := CameraRenderOptions{Width: 4, Height: 4, Samples: 1 << 13, Bounces: bounces, Seed: 9}
			if bounces == 0 {
				o.DirectOnly = true
			}
			for _, p := range renderProbes(t, scene, cam, o).Pix {
				c = c.Add(p.Scale(1.0 / 16))
			}
			return c
		}
		light, both := mean(0), mean(1)
		if !(light.X > 0.05) || !(relErr(both.X, light.X) <= 0.03) || !(relErr(both.Y, light.Y) <= 0.03) || !(relErr(both.Z, light.Z) <= 0.03) {
			t.Errorf("%s: light sampling gives %v, with BSDF sampling %v", name, light, both)
		}
	}
}

// TestSpecularTextures checks that specularTexture's alpha scales the factor and specularColorTexture's sRGB color the color, on the surface and on the way out of glass, by comparing with the scalars they multiply to, and that the textures take part when the scalars are the defaults.
func TestSpecularTextures(t *testing.T) {
	alpha := constantImage(color.NRGBA{R: 9, G: 200, B: 30, A: 102})
	tint := constantImage(color.NRGBA{R: 255, G: 128, B: 0, A: 7})
	ensureSRGB8LUT()
	for _, transmission := range []float32{0, 1} {
		render := func(edit func(*Material)) *CameraImage {
			m := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.3, Transmission: transmission, IOR: 2}
			edit(&m)
			return renderProbes(t, &Scene{
				Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(0.5, 24, 16), World: math3d.Mat4Identity(), Material: m}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}},
				Sky:    Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3One(), Horizon: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
			}, frontCamera(), CameraRenderOptions{Width: 24, Height: 24, Samples: 8, Bounces: 3})
		}
		textured := render(func(m *Material) {
			m.Specular, m.SpecularTexture, m.SpecularColorTexture = specular(1, 1, 1, 1), alpha, tint
		})
		scalar := render(func(m *Material) { m.Specular = specular(102.0/255, 1, srgb8ToLinearLUT[128], 0) })
		if d := imageDifference(t, scalar, textured); !(d <= 1e-3) {
			t.Errorf("transmission %v: textures and scalars differ by %v", transmission, d)
		}
		if d := imageDifference(t, scalar, render(func(*Material) {})); !(d >= 1e-3) {
			t.Errorf("transmission %v: the inputs changed the render by only %v", transmission, d)
		}
	}
}

// TestSpecularGlassShadowsAndCaustics checks the two other estimates of light through glass: a straight shadow ray through a clear pane loses what each face reflects, nothing at factor 0, and caustic photons deposit no more than arrives, and more the less the glass reflects.
func TestSpecularGlassShadowsAndCaustics(t *testing.T) {
	build := func(mesh render3d.Mesh, m Material) *rayTracer {
		var tris []bvhTriangle
		mats := []Material{m, {BaseColor: math3d.Vec3One(), Roughness: 1}}
		for i, sm := range []StaticMesh{{Mesh: mesh, World: math3d.Translate(math3d.Vec3{Y: 1.25})}, {Mesh: cameraQuad(12), World: math3d.RotateX(-math.Pi / 2)}} {
			forEachWorldTriangle(sm.Mesh, sm.World, false, func(_ int, _ [3]uint32, tri bvhTriangle) {
				tri.matIdx, tri.doubleSided, tri.origIdx = i, i == 0, len(tris)
				tris = append(tris, tri)
			})
		}
		return &rayTracer{bvh: buildBVH(tris), tris: tris, materials: mats, hasTransmissive: true, lights: []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{Y: 4.25}, Color: math3d.Vec3One(), Intensity: 100}}}
	}
	glass := Material{BaseColor: math3d.Vec3One(), Roughness: 0.2, Transmission: 1, IOR: 1.5}
	incident := 100 * 2 * math.Pi * (1 - math.Cos(math.Asin(0.5/3)))
	flux := func(s MaterialSpecular) math3d.Vec3 {
		m := glass
		m.Specular = s
		var sum math3d.Vec3
		for _, p := range build(smoothUVSphere(0.5, 36, 24), m).buildCausticMap(&CausticsOptions{Photons: 20000, MaxBounces: 8}, 17, 2).photons {
			sum = sum.Add(p.flux.Scale(float32(1 / incident)))
		}
		return sum
	}
	pane := func(s MaterialSpecular) math3d.Vec3 {
		m := glass
		m.Specular = s
		return build(closedBoxMesh(1, 0.1, 1), m).shadowTransmittance(Ray{Origin: math3d.Vec3{X: 0.2, Y: 3, Z: 0.1}, Dir: math3d.Vec3{Y: -1}}, 1e-3, 2.9, false, -1)
	}
	for _, tc := range []struct {
		s    MaterialSpecular
		face float32 // what one face lets through head-on
	}{{MaterialSpecular{}, 0.96}, {specular(0, 1, 1, 1), 1}, {specular(0.5, 1, 1, 1), 0.98}, {specular(1, 1, 5, 0), 0.8}} {
		if got := pane(tc.s); !(got.Sub(math3d.Vec3One().Scale(tc.face*tc.face)).Len() <= 1e-4) {
			t.Errorf("%+v: the pane lets through %v, want %v", tc.s, got, tc.face*tc.face)
		}
		if f := flux(tc.s); !(maxChannel(f) <= 1.03) || !(f.X > 0.5) {
			t.Errorf("%+v: photons deposit %v of the arriving light, want most and at most all", tc.s, f)
		}
	}
	if none, plain := flux(specular(0, 1, 1, 1)), flux(MaterialSpecular{}); !(none.X > plain.X) {
		t.Errorf("glass that reflects nothing focuses %v, plain glass %v, want more", none.X, plain.X)
	}
}

// TestSpecularSubsurfaceEntry checks that light the reflection gives up enters a random subsurface walk.
func TestSpecularSubsurfaceEntry(t *testing.T) {
	m := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.4, Specular: specular(0, 1, 1, 1), Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 1, 1}, Radius: 0.1}}
	if s := newSurfaceWithSubsurface(&m, m.BaseColor, 0.5, true); !(relErr(s.ssEntry, 0.7) <= 1e-6) || s.pSpec != 0 {
		t.Errorf("entry share %v and specular probability %v, want 0.7 and 0", s.ssEntry, s.pSpec)
	}
}

// TestSpecularRendersAreDeterministic checks active inputs with every option for any worker count, and adaptive sampling with its plan replayed.
func TestSpecularRendersAreDeterministic(t *testing.T) {
	o := everyLobe()
	scene := func() *Scene { return allSpecular(layeredCorner(), specular(0.6, 4, 1, 0.3)) }
	o.Workers = 1
	one := renderProbes(t, scene(), cornerCamera(), o)
	assertAllPixelsFiniteNonNegative(t, one)
	o.Workers = 8
	assertImagesBitIdentical(t, one, renderProbes(t, scene(), cornerCamera(), o))

	o.Samples, o.AdaptiveError = 32, 0.1
	adaptive := renderProbes(t, scene(), cornerCamera(), o)
	o.AdaptiveError, o.SamplePlan = 0, adaptive.SamplePlan
	assertImagesBitIdentical(t, adaptive, renderProbes(t, scene(), cornerCamera(), o))
}

// TestCameraGPUSpecular checks that every GPU mode renders active inputs as the CPU does, the lighting pass by leaving the shading to it.
func TestCameraGPUSpecular(t *testing.T) {
	scene := func() *Scene { return allSpecular(layeredCorner(), specular(0.6, 4, 1, 0.3)) }
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 2}
	cpu := renderProbes(t, scene(), cornerCamera(), o)
	t.Run("ray query", func(t *testing.T) {
		plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
		sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
		defer sr.Close()
		o := o
		o.GPUDevice, o.GPUWaiter = sr.Device(), sr
		// The two traversals already differ this much for the default inputs at so few samples, so those set the tolerance.
		tolerance := 1.5 * imageDifference(t, plain, renderProbes(t, layeredCorner(), cornerCamera(), o))
		img := renderProbes(t, scene(), cornerCamera(), o)
		if d := imageDifference(t, cpu, img); img.HardwareReadbacks == 0 || !(d <= tolerance) {
			t.Errorf("%d readbacks, difference %v, want at most %v", img.HardwareReadbacks, d, tolerance)
		}
	})
	hw := openTestGPU(t)
	for _, shadows := range []bool{false, true} {
		o := o
		o.Hardware, o.HardwareShadows, o.HardwareShading = hw, shadows, shadows
		img := renderProbes(t, scene(), cornerCamera(), o)
		if d := imageDifference(t, cpu, img); img.HardwareReadbacks == 0 || img.HardwareLightSamples != 0 || !(d <= 0.005) {
			t.Errorf("shadows and shading %t: %d readbacks, %d GPU light samples, difference %v", shadows, img.HardwareReadbacks, img.HardwareLightSamples, d)
		}
	}
}

func TestRenderCameraRefusesInvalidSpecular(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	for name, tc := range map[string]struct {
		m    Material
		want string
	}{
		"negative factor":       {Material{Specular: specular(-0.1, 1, 1, 1)}, "specular factor"},
		"factor over 1":         {Material{Specular: specular(1.1, 1, 1, 1)}, "specular factor"},
		"NaN factor":            {Material{Specular: specular(nan, 1, 1, 1)}, "specular factor"},
		"negative color":        {Material{Specular: specular(1, 1, -1, 1)}, "specular color"},
		"infinite color":        {Material{Specular: specular(1, 1, 1, inf)}, "specular color"},
		"factor texture alone":  {Material{SpecularTexture: img}, "specular texture needs Specular.Enabled"},
		"color texture unasked": {Material{SpecularColorTexture: img}, "specular texture needs Specular.Enabled"},
	} {
		scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Part: 2, Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: tc.m}}}
		_, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1})
		if err == nil || !strings.HasPrefix(err.Error(), `lightbake: object "panel" part 2: `+tc.want) {
			t.Errorf("%s: err = %v, want one about the %s", name, err, tc.want)
		}
	}
}
