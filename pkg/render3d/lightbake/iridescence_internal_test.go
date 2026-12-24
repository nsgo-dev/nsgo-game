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

// thinFilm returns a film covering the whole surface, thickness nanometers thick.
func thinFilm(ior, thickness float32) MaterialIridescence {
	return MaterialIridescence{Factor: 1, IOR: ior, ThicknessMinimum: 100, ThicknessMaximum: thickness}
}

// allFilm returns scene with ir on every material.
func allFilm(scene *Scene, ir MaterialIridescence) *Scene {
	for i := range scene.Meshes {
		scene.Meshes[i].Material.Iridescence = ir
	}
	return scene
}

func whiteSky() Sky {
	return Sky{Enabled: true, SolidColor: math3d.Vec3One()}
}

// airyReflectance integrates the Airy reflectance of a film over a base with reflectance f0 at normal incidence over the visible spectrum, wavelength by wavelength, with Wyman, Sloan and Shirley's fits of the CIE 1931 color matching functions. Like KHR_materials_iridescence it takes the reflectance of each face from Schlick's approximation, and leaves the spectrum's mean white; unlike it, it knows nothing of Fourier transforms or orders of interference.
func airyReflectance(cosTheta, ior, thickness, f0 float64) math3d.Vec3 {
	schlick := func(f0, c float64) float64 { return f0 + (1-f0)*math.Pow(1-c, 5) }
	inside := math.Sqrt(1 - (1-cosTheta*cosTheta)/(ior*ior))
	base := (1 + math.Sqrt(f0)) / (1 - math.Sqrt(f0))
	upper := schlick(math.Pow((ior-1)/(ior+1), 2), cosTheta)
	lower := schlick(math.Pow((base-ior)/(base+ior), 2), inside)
	sign := 1.0
	if base < ior {
		sign = -1
	}
	lobe := func(x, height, center, left, right float64) float64 {
		k := right
		if x < center {
			k = left
		}
		return height * math.Exp(-0.5*(x-center)*(x-center)*k*k)
	}
	mean := upper + (1-upper)*(1-upper)*lower/(1-upper*lower)
	var sum, white [3]float64
	for l := 360.0; l <= 830; l++ {
		cross := 2 * sign * math.Sqrt(upper*lower) * math.Cos(2*math.Pi*2*ior*thickness*inside/l)
		r := (upper + lower + cross) / (1 + upper*lower + cross)
		for i, m := range [3]float64{
			lobe(l, 0.362, 442, 0.0624, 0.0374) + lobe(l, 1.056, 599.8, 0.0264, 0.0323) + lobe(l, -0.065, 501.1, 0.0490, 0.0382),
			lobe(l, 0.821, 568.8, 0.0213, 0.0247) + lobe(l, 0.286, 530.9, 0.0613, 0.0322),
			lobe(l, 1.217, 437, 0.0845, 0.0278) + lobe(l, 0.681, 459, 0.0385, 0.0725),
		} {
			sum[i] += (r - mean) * m
			white[i] += m
		}
	}
	x, y, z := sum[0]/white[0], sum[1]/white[1], sum[2]/white[2]
	channel := func(a, b, c float64) float32 { return float32(math3d.Clamp(float32(mean+a*x+b*y+c*z), 0, 1)) }
	return math3d.Vec3{X: channel(3.2404542, -1.5371385, -0.4985314), Y: channel(-0.9692660, 1.8760108, 0.0415560), Z: channel(0.0556434, -0.2040259, 1.0572252)}
}

func maxDifference(a, b math3d.Vec3) float32 {
	d := a.Sub(b)
	m := max(d.X, -d.X, d.Y, -d.Y, d.Z, -d.Z)
	if math.IsNaN(float64(m)) {
		// max propagates a NaN, which would make every "maxDifference(...) > tol" check pass, so count it as an infinite difference.
		return float32(math.Inf(1))
	}
	return m
}

// TestIridescenceOffRendersSameBits checks that a factor of 0 beside other values and textures, and a film 0 thick, render the bits of materials that never mention a film, on the CPU with every option and through the GPU lighting pass, which keeps running.
func TestIridescenceOffRendersSameBits(t *testing.T) {
	o := everyLobe()
	off := func() *Scene {
		s := allFilm(layeredCorner(), MaterialIridescence{IOR: 1.8, ThicknessMinimum: 50, ThicknessMaximum: 900})
		for i := range s.Meshes {
			img := constantImage(color.NRGBA{R: 90, G: 160, B: 30, A: 255})
			s.Meshes[i].Material.IridescenceTexture, s.Meshes[i].Material.IridescenceThicknessTexture = img, img
		}
		return s
	}
	plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
	assertImagesBitIdentical(t, plain, renderProbes(t, off(), cornerCamera(), o))
	assertImagesBitIdentical(t, plain, renderProbes(t, allFilm(layeredCorner(), thinFilm(1.8, 0)), cornerCamera(), o))

	hw := openTestGPU(t)
	o = CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 1, Hardware: hw, HardwareShadows: true, HardwareShading: true}
	plain = renderProbes(t, layeredCorner(), cornerCamera(), o)
	img := renderProbes(t, off(), cornerCamera(), o)
	assertImagesBitIdentical(t, plain, img)
	if img.HardwareLightSamples == 0 {
		t.Error("a factor of 0 turned the GPU lighting pass off")
	}
}

// TestIridescenceFadesIn checks that a film covering almost nothing looks like none through every lobe, layer, glass interior, caustic photon, shadow ray and random walk.
func TestIridescenceFadesIn(t *testing.T) {
	o := everyLobe()
	plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
	near := renderProbes(t, allFilm(layeredCorner(), MaterialIridescence{Factor: 1e-6, IOR: 2, ThicknessMaximum: 400}), cornerCamera(), o)
	if d := imageDifference(t, plain, near); !(d <= 0.01) {
		t.Errorf("images differ by %v of their radiance", d)
	}
}

// TestIridescenceMatchesReferences compares the reflectance with numbers worked out from the formulas in KHR_materials_iridescence, and with the Airy reflectance integrated over the spectrum. The extension's Gaussian fits and two orders of interference stay within 0.06 of the latter, and within 0.11 at a grazing angle, where the faces reflect more and the orders left out grow.
func TestIridescenceMatchesReferences(t *testing.T) {
	at := func(cosTheta, ior, thickness, f0 float32) math3d.Vec3 {
		return thinFilm(ior, thickness).over(math3d.Vec3{}, math3d.Vec3{X: f0, Y: f0, Z: f0}, cosTheta)
	}
	for _, tc := range []struct {
		cosTheta, ior, thickness, f0 float32
		want                         math3d.Vec3
	}{
		{1, 1.3, 400, 0.04, math3d.Vec3{X: 0.0075, Y: 0.0384, Z: 0.0160}},
		{0.5, 1.3, 400, 0.04, math3d.Vec3{X: 0.0608, Y: 0.0229, Z: 0.0505}},
		{1, 2, 250, 0.04, math3d.Vec3{X: 0.2417, Y: 0.0729, Z: 0.1156}},
		{0.3, 2, 550, 0.04, math3d.Vec3{X: 0.2439, Y: 0.3170, Z: 0.2721}},
		{1, 1.3, 250, 0.9, math3d.Vec3{X: 0.9121, Y: 0.8835, Z: 0.8413}},
		{0.3, 1.5, 600, 0.9, math3d.Vec3{X: 0.8520, Y: 0.7693, Z: 0.9338}},
	} {
		if got := at(tc.cosTheta, tc.ior, tc.thickness, tc.f0); !(maxDifference(got, tc.want) <= 2e-4) {
			t.Errorf("%+v: reflects %v", tc, got)
		}
	}
	for _, ior := range []float32{1.33, 1.8, 2} {
		for _, f0 := range []float32{0.04, 0.2, 0.5} {
			for _, cosTheta := range []float32{1, 0.7, 0.4, 0.15} {
				tolerance := float32(0.06)
				if cosTheta < 0.2 {
					tolerance = 0.11
				}
				for thickness := float32(100); thickness <= 1000; thickness += 50 {
					got, want := at(cosTheta, ior, thickness, f0), airyReflectance(float64(cosTheta), float64(ior), float64(thickness), float64(f0))
					if d := maxDifference(got, want); !(d <= tolerance) {
						t.Errorf("IOR %v over F0 %v at cosine %v, %v nm: %v, want %v (%v off)", ior, f0, cosTheta, thickness, got, want, d)
					}
				}
			}
		}
	}
	// A base whose channels straddle the film's reflectance turns the phase in some of them only; each must match the same film over a gray base.
	mixed := thinFilm(1.6, 300).over(math3d.Vec3{}, math3d.Vec3{X: 0.9, Y: 0.04, Z: 0.01}, 0.8)
	if want := (math3d.Vec3{X: at(0.8, 1.6, 300, 0.9).X, Y: at(0.8, 1.6, 300, 0.04).Y, Z: at(0.8, 1.6, 300, 0.01).Z}); mixed != want {
		t.Errorf("colored base reflects %v, want %v", mixed, want)
	}
}

// TestIridescenceStaysInRange checks that nothing reflects a negative share of the light or more than arrives, at the extremes included.
func TestIridescenceStaysInRange(t *testing.T) {
	for _, ior := range []float32{1, 1.3, 2.5, math.MaxFloat32} {
		for _, thickness := range []float32{1e-30, 0.01, 90, 700, math.MaxFloat32} {
			for _, f0 := range []float32{0, 0.04, 0.9, 1, 50} {
				for _, cosTheta := range []float32{0, 1e-4, 0.2, 1, 1.0001} {
					c := thinFilm(ior, thickness).over(math3d.Vec3{}, math3d.Vec3{X: f0, Y: f0, Z: f0}, cosTheta)
					if !(min(c.X, c.Y, c.Z) >= 0 && maxChannel(c) <= 1) {
						t.Fatalf("IOR %v, %v nm over F0 %v at cosine %v reflects %v", ior, thickness, f0, cosTheta, c)
					}
				}
			}
		}
	}
}

// TestIridescenceSphereColors renders smooth spheres with a film of constant thickness in a white sky, where each pixel shows the reflectance at its own angle, from head-on in the middle to grazing at the rim, over a black dielectric and over a metal.
func TestIridescenceSphereColors(t *testing.T) {
	const size, radius, sub = 32, 0.5, 8
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2*radius, 1, 0.1, 10)
	for name, tc := range map[string]struct {
		m  Material
		f0 float64
	}{
		"dielectric": {Material{IOR: 1.5, Iridescence: thinFilm(2, 400)}, 0.04},
		"metal":      {Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Metallic: 1, Iridescence: thinFilm(1.33, 550)}, 0.5},
	} {
		img := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(radius, 128, 96), World: math3d.Mat4Identity(), Material: tc.m}},
			Sky:    whiteSky(),
		}, cam, CameraRenderOptions{Width: size, Height: size, Samples: 64, Bounces: 1, Seed: 2})
		var colors []math3d.Vec3
		for x := size / 2; x < size-1; x++ {
			var want math3d.Vec3
			for i := range sub * sub {
				px := (float64(x) + (float64(i%sub)+0.5)/sub - size/2) / (size / 2)
				py := (float64(i/sub) + 0.5) / sub / (size / 2)
				want = want.Add(airyReflectance(math.Sqrt(max(1-px*px-py*py, 0)), float64(tc.m.Iridescence.IOR), float64(tc.m.Iridescence.ThicknessMaximum), tc.f0).Scale(1.0 / (sub * sub)))
			}
			// The two rows beside the equator see the same angles.
			got := img.At(x, size/2).Add(img.At(x, size/2-1)).Scale(0.5)
			if d := maxDifference(got, want); !(d <= 0.06) {
				t.Errorf("%s: pixel %d shows %v, want the Airy reflectance %v", name, x, got, want)
			}
			colors = append(colors, got)
		}
		if d := maxDifference(colors[0], colors[size/4+2]); !(d >= 0.05) {
			t.Errorf("%s: %v head-on and %v aslant, want the color to change with the angle", name, colors[0], colors[size/4+2])
		}
	}
}

// TestIridescenceThicknessSweep looks head-on at a film growing from 100 to 1000 nm, whose reflection runs through the interference colors again and again: half a wavelength more in optical thickness brings the hue around once.
func TestIridescenceThicknessSweep(t *testing.T) {
	leading := map[int]int{}
	var turns, last float64
	lead := -1
	for thickness := float32(100); thickness <= 1000; thickness += 25 {
		c := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: Material{IOR: 1.5, Iridescence: thinFilm(2, thickness)}}},
			Sky:    whiteSky(),
		}, scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 0.1, 1, 0.1, 10), CameraRenderOptions{Width: 1, Height: 1, Samples: 64, Bounces: 1}).Pix[0]
		hue := math.Atan2(math.Sqrt(3)*float64(c.Y-c.Z), float64(2*c.X-c.Y-c.Z)) / (2 * math.Pi)
		if thickness > 100 {
			turns += math.Remainder(hue-last, 1)
		}
		last = hue
		now := 0
		if c.Y > c.X && c.Y >= c.Z {
			now = 1
		} else if c.Z > c.X && c.Z > c.Y {
			now = 2
		}
		if now != lead {
			leading[now]++
		}
		lead = now
	}
	if !(math.Abs(turns) >= 4) {
		t.Errorf("the hue went around %v times, want several", turns)
	}
	if leading[0] < 3 || leading[1] < 3 || leading[2] < 2 {
		t.Errorf("red, green and blue led %v times, want each again and again", leading)
	}
}

// TestIridescenceWhiteFurnace puts a white dielectric and a white metal under a clear film in a uniform white sky. What the plane reflects matches the integral of the BSDF, so sampling is unbiased, and does not exceed the light that arrives. Where a film covers only half of the surface, the other half still returns more at a grazing angle, as glTF's layering does without any film (see TestSpecularWhiteFurnace).
func TestIridescenceWhiteFurnace(t *testing.T) {
	films := []MaterialIridescence{thinFilm(1.33, 300), thinFilm(1.6, 700), thinFilm(1.8, 500), thinFilm(2.4, 120), {Factor: 0.5, IOR: 2, ThicknessMaximum: 250}}
	for _, metal := range []float32{0, 1} {
		for _, roughness := range []float32{0.15, 0.6} {
			for _, theta := range []float64{0, math.Pi / 4, 1.4} {
				view := math3d.Vec3{X: float32(math.Sin(theta)), Z: float32(math.Cos(theta))}
				cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.002, 1, 0.1, 10)
				cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
				mat := Material{BaseColor: math3d.Vec3One(), Metallic: metal, Roughness: roughness}
				bareLimit := float32(1.002)
				if theta > 1 {
					worst := mat
					worst.Specular = specular(1, 0, 0, 0)
					s := newSurface(&worst, worst.BaseColor, view.Z)
					bareLimit = max(bareLimit, maxChannel(reflectedAlbedo(&s, theta))+1e-3)
				}
				for _, film := range films {
					limit := float32(1.002)
					if film.Factor < 1 {
						limit = bareLimit
					}
					mat.Iridescence = film
					s := newSurface(&mat, mat.BaseColor, view.Z)
					want := reflectedAlbedo(&s, theta)
					if !(maxChannel(want) <= limit) {
						t.Errorf("metal %v, roughness %v, %.0f degrees, %+v reflects %v of the light, want at most %v", metal, roughness, theta*180/math.Pi, film, want, limit)
					}
					img := renderProbes(t, &Scene{
						Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(10), World: math3d.Mat4Identity(), Material: mat}},
						Sky:    whiteSky(),
					}, cam, CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 14, Bounces: 1, Seed: 3})
					if got := img.Pix[0]; !(got.Sub(want).Len() <= 0.03) {
						t.Errorf("metal %v, roughness %v, %.0f degrees, %+v: rendered %v, want the BSDF's integral %v", metal, roughness, theta*180/math.Pi, film, got, want)
					}
				}
			}
		}
	}
}

// TestIridescenceGlassFurnace looks at a clear glass ball and a soap bubble's air under films in a uniform white sky: reflection, refraction and the way back out never return more than arrives.
func TestIridescenceGlassFurnace(t *testing.T) {
	for _, ior := range []float32{1, 1.5} {
		for _, film := range []MaterialIridescence{thinFilm(1.33, 300), thinFilm(2, 450), {Factor: 0.5, IOR: 1.8, ThicknessMaximum: 200}} {
			img := renderProbes(t, &Scene{
				Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(0.5, 32, 24), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1, IOR: ior, Iridescence: film}}},
				Sky:    whiteSky(),
			}, scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 0.3, 1, 0.1, 10), CameraRenderOptions{Width: 8, Height: 8, Samples: 256, Bounces: 12, Seed: 3})
			var mean math3d.Vec3
			for _, c := range img.Pix {
				mean = mean.Add(c.Scale(1.0 / 64))
			}
			if !(maxChannel(mean) <= 1.005) || !(min(mean.X, mean.Y, mean.Z) > 0.5) {
				t.Errorf("IOR %v, %+v returns %v, want most of 1 and no more", ior, film, mean)
			}
		}
	}
}

// TestIridescenceBoundary checks that light meets the same film from both sides of a dielectric: the reflectance of the way out equals that of the way in along the refracted path, total internal reflection stays total, and what crosses is what the strongest channel leaves.
func TestIridescenceBoundary(t *testing.T) {
	const ior = 1.5
	l := specularLayer{film: thinFilm(2, 400)}
	for _, outside := range []float32{1, 0.8, 0.5, 0.2} {
		inside := float32(math.Sqrt(float64(1 - (1-outside*outside)/(ior*ior))))
		pIn, tintIn := l.boundary(outside, ior, ior)
		pOut, tintOut := l.boundary(inside, 1.0/ior, ior)
		if !(math.Abs(float64(pIn-pOut)) <= 1e-4) || !(maxDifference(tintIn, tintOut) <= 1e-3) {
			t.Errorf("cosine %v: %v of color %v on the way in, %v of %v on the way out", outside, pIn, tintIn, pOut, tintOut)
		}
		want := l.film.over(math3d.Vec3{}, math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}, outside)
		if !(relErr(maxChannel(tintIn), 1) <= 1e-6) || !(maxDifference(tintIn.Scale(pIn), want) <= 1e-5) {
			t.Errorf("cosine %v reflects %v of color %v, want %v", outside, pIn, tintIn, want)
		}
	}
	if p, tint := l.boundary(0.3, 1.0/ior, ior); p != 1 || tint != math3d.Vec3One() {
		t.Errorf("past the critical angle %v of color %v reflects, want all of it", p, tint)
	}
	// The film lies on what the specular inputs leave of the base: over one that reflects nothing only its own faces do.
	bare := specularLayer{MaterialSpecular: specular(0, 1, 1, 1), film: l.film}
	p, tint := bare.boundary(1, ior, ior)
	if want := l.film.over(math3d.Vec3{}, math3d.Vec3{}, 1); !(maxDifference(tint.Scale(p), want) <= 1e-5) {
		t.Errorf("over specular factor 0 reflects %v, want %v", tint.Scale(p), want)
	}
}

// TestIridescenceGlassExit looks out of a clear glass box from inside, head-on in a white sky: each face reflects the film's color and lets out what its strongest channel leaves.
func TestIridescenceGlassExit(t *testing.T) {
	film := thinFilm(2.4, 270)
	r := film.over(math3d.Vec3{}, math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}, 1)
	p := maxChannel(r)
	if !(p > 0.2) || !(maxDifference(r, math3d.Vec3{X: p, Y: p, Z: p}) >= 0.1) {
		t.Fatalf("the film reflects %v, want a strong color", r)
	}
	for bounces, want := range map[int]math3d.Vec3{1: {X: 1 - p, Y: 1 - p, Z: 1 - p}, 2: math3d.Vec3One().Add(r).Scale(1 - p)} {
		img := renderProbes(t, &Scene{
			Meshes: []StaticMesh{{Object: "box", Mesh: closedBoxMesh(1, 1, 1), World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, Iridescence: film}}},
			Sky:    whiteSky(),
		}, scene3d.NewOrthographicCamera(math3d.Vec3{}, 0.01, 1, 0.1, 10), CameraRenderOptions{Width: 1, Height: 1, Samples: 1 << 14, Bounces: bounces, Seed: 5})
		// The share is a coin toss per sample, with a standard error of 0.004.
		if got := img.Pix[0]; !(got.Sub(want).Len() <= 0.025) {
			t.Errorf("%d bounces see %v, want %v", bounces, got, want)
		}
	}
}

// TestIridescenceLightSamplingMatchesBSDFSampling lights a glossy plane under a film by an emissive panel. With no bounce light sampling carries the whole estimate, with one the two strategies share it by the power heuristic, and both must agree, over a dielectric and a metal, with and without a normal map.
func TestIridescenceLightSamplingMatchesBSDFSampling(t *testing.T) {
	for name, tc := range map[string]struct {
		metal  float32
		normal image.Image
	}{"dielectric": {0, nil}, "metal": {1, nil}, "normal-mapped": {0.3, constantImage(color.NRGBA{R: 170, G: 128, B: 240, A: 255})}} {
		mesh := cameraQuad(4)
		mesh.Tangents = make([]math3d.Vec4, len(mesh.Positions))
		for i := range mesh.Tangents {
			mesh.Tangents[i] = math3d.Vec4{X: 1, W: 1}
		}
		scene := &Scene{Meshes: []StaticMesh{
			{Object: "plane", Mesh: mesh, World: math3d.Mat4Identity(), Material: Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.3, Z: 0.2}, Metallic: tc.metal, Roughness: 0.35, NormalTexture: tc.normal, NormalScale: 1, Iridescence: thinFilm(1.9, 420)}},
			{Object: "panel", Mesh: cameraQuad(0.6), World: math3d.Translate(math3d.Vec3{X: 1.2, Z: 1.5}).Mul(math3d.RotateY(math.Pi)), Material: Material{Emissive: math3d.Vec3{X: 3, Y: 3, Z: 3}}},
		}}
		view := math3d.Vec3{X: -0.6, Z: 0.8}
		cam := scene3d.NewOrthographicCamera(view.Scale(3), 0.02, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		mean := func(bounces int) (c math3d.Vec3) {
			o := CameraRenderOptions{Width: 4, Height: 4, Samples: 1 << 13, Bounces: bounces, Seed: 9, DirectOnly: bounces == 0}
			for _, p := range renderProbes(t, scene, cam, o).Pix {
				c = c.Add(p.Scale(1.0 / 16))
			}
			return c
		}
		light, both := mean(0), mean(1)
		if !(maxChannel(light) > 0.05) || !(maxDifference(light, both) <= 0.03*maxChannel(light)) {
			t.Errorf("%s: light sampling gives %v, with BSDF sampling %v", name, light, both)
		}
	}
}

// TestIridescenceTextures checks that iridescenceTexture's red scales the factor and iridescenceThicknessTexture's green picks the thickness between the two bounds, whichever is larger, on the surface and on the way out of glass, by comparing with the scalars they come to.
func TestIridescenceTextures(t *testing.T) {
	cover := constantImage(color.NRGBA{R: 102, G: 200, B: 30, A: 7})
	thickness := constantImage(color.NRGBA{R: 9, G: 51, B: 255, A: 255})
	for _, transmission := range []float32{0, 1} {
		render := func(edit func(*Material)) *CameraImage {
			m := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Roughness: 0.3, Transmission: transmission, IOR: 1.5}
			edit(&m)
			return renderProbes(t, &Scene{
				Meshes: []StaticMesh{{Object: "ball", Mesh: smoothUVSphere(0.5, 24, 16), World: math3d.Mat4Identity(), Material: m}},
				Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 3}},
				Sky:    Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3One(), Horizon: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
			}, frontCamera(), CameraRenderOptions{Width: 24, Height: 24, Samples: 8, Bounces: 3})
		}
		plain := render(func(*Material) {})
		for _, bounds := range [][2]float32{{200, 700}, {700, 200}, {500, 0}} {
			textured := render(func(m *Material) {
				m.Iridescence = MaterialIridescence{Factor: 1, IOR: 2, ThicknessMinimum: bounds[0], ThicknessMaximum: bounds[1]}
				m.IridescenceTexture, m.IridescenceThicknessTexture = cover, thickness
			})
			scalar := render(func(m *Material) {
				m.Iridescence = MaterialIridescence{Factor: 0.4, IOR: 2, ThicknessMaximum: bounds[0] + (bounds[1]-bounds[0])*0.2}
			})
			if d := imageDifference(t, scalar, textured); !(d <= 2e-3) {
				t.Errorf("transmission %v, %v nm: textures and scalars differ by %v", transmission, bounds, d)
			}
			if d := imageDifference(t, scalar, plain); !(d >= 0.01) {
				t.Errorf("transmission %v, %v nm: the film changed the render by only %v", transmission, bounds, d)
			}
		}
	}
}

// TestIridescenceGlassShadowsAndCaustics checks the two other estimates of light through glass: a straight shadow ray through a clear pane loses what the film reflects at each face, and caustic photons deposit no more than arrives, whether they cross glass or bounce off a metal in the film's color.
func TestIridescenceGlassShadowsAndCaustics(t *testing.T) {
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
	film := thinFilm(2.4, 270)
	glass := Material{BaseColor: math3d.Vec3One(), Roughness: 0.2, Transmission: 1, IOR: 1.5}
	flux := func(m Material) math3d.Vec3 {
		var sum math3d.Vec3
		incident := 100 * 2 * math.Pi * (1 - math.Cos(math.Asin(0.5/3)))
		for _, p := range build(smoothUVSphere(0.5, 36, 24), m).buildCausticMap(&CausticsOptions{Photons: 20000, MaxBounces: 8}, 17, 2).photons {
			sum = sum.Add(p.flux.Scale(float32(1 / incident)))
		}
		return sum
	}
	coated := glass
	coated.Iridescence = film
	face := 1 - maxChannel(film.over(math3d.Vec3{}, math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}, 1))
	got := build(closedBoxMesh(1, 0.1, 1), coated).shadowTransmittance(Ray{Origin: math3d.Vec3{X: 0.2, Y: 3, Z: 0.1}, Dir: math3d.Vec3{Y: -1}}, 1e-3, 2.9, false, -1)
	if !(maxDifference(got, math3d.Vec3One().Scale(face*face)) <= 1e-4) {
		t.Errorf("the pane lets through %v, want %v", got, face*face)
	}
	bare, under := flux(glass), flux(coated)
	if !(maxChannel(under) <= 1.03) || !(under.X > 0.2 && under.X < bare.X) {
		t.Errorf("photons through the film deposit %v and %v without it, want less and at most all", under, bare)
	}
	metal := Material{BaseColor: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}, Metallic: 1, Roughness: 0.1}
	bare = flux(metal)
	metal.Iridescence = film
	under = flux(metal)
	if !(maxChannel(under) <= 1.03) || !(maxChannel(bare) > 0) || !(maxDifference(under.Scale(1/maxChannel(under)), math3d.Vec3One()) >= 0.1) {
		t.Errorf("photons off a gray metal under the film deposit %v and %v without it, want them colored", under, bare)
	}
}

// TestIridescenceSubsurfaceEntry checks that a random subsurface walk gets the light the film leaves, and that a film that reflects everything head-on still lets the base be sampled.
func TestIridescenceSubsurfaceEntry(t *testing.T) {
	m := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.5}, Roughness: 0.4, Iridescence: thinFilm(2, 400), Subsurface: render3d.SubsurfaceFeature{Amount: 0.7, Color: [3]float32{1, 1, 1}, Radius: 0.1}}
	s := newSurfaceWithSubsurface(&m, m.BaseColor, 0.5, true)
	if want := 0.7 * (1 - maxChannel(m.Iridescence.over(math3d.Vec3{}, math3d.Vec3{X: 0.04, Y: 0.04, Z: 0.04}, 0.5))); !(relErr(s.ssEntry, want) <= 1e-5) {
		t.Errorf("entry share %v, want %v", s.ssEntry, want)
	}
	opaque := Material{BaseColor: math3d.Vec3One(), Specular: specular(1, 100, 100, 100), Iridescence: thinFilm(1.3, 400)}
	if s := newSurface(&opaque, opaque.BaseColor, 1); !(s.pDiffuse > 0.01) {
		t.Errorf("diffuse probability %v under a mirror-like film, want it sampled", s.pDiffuse)
	}
}

// TestIridescenceDarkFilmStaysSampled looks at a film of a nanometer over a dielectric whose own reflection is off. Its two faces cancel each other head-on but not at a grazing angle, so the specular lobe has to be sampled although it reflects next to nothing at the view's angle.
func TestIridescenceDarkFilmStaysSampled(t *testing.T) {
	m := Material{BaseColor: math3d.Vec3One(), Roughness: 1, Transmission: 1, IOR: 1.5, Specular: specular(0, 1, 1, 1), Iridescence: thinFilm(1.3, 1)}
	s := newSurface(&m, m.BaseColor, 1)
	reflected, _, _ := s.fresnel(1)
	if grazing, _, _ := s.fresnel(0.1); !(luminance(reflected) <= 3e-3) || !(luminance(grazing) >= 0.1) {
		t.Fatalf("the film reflects %v head-on and %v aslant, want it dark and bright", reflected, grazing)
	}
	if !(s.pSpec >= 0.005) {
		t.Errorf("specular probability %v, want it sampled", s.pSpec)
	}
}

// TestIridescenceRendersAreDeterministic checks films with every option for any worker count, and adaptive sampling with its plan replayed.
func TestIridescenceRendersAreDeterministic(t *testing.T) {
	o := everyLobe()
	scene := func() *Scene { return allFilm(layeredCorner(), thinFilm(1.8, 380)) }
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

// TestCameraGPUIridescence checks that every GPU mode renders films as the CPU does, the lighting pass by leaving the shading to it.
func TestCameraGPUIridescence(t *testing.T) {
	scene := func() *Scene { return allFilm(layeredCorner(), thinFilm(1.8, 380)) }
	o := CameraRenderOptions{Width: 24, Height: 18, Samples: 2, Bounces: 2}
	cpu := renderProbes(t, scene(), cornerCamera(), o)
	t.Run("ray query", func(t *testing.T) {
		plain := renderProbes(t, layeredCorner(), cornerCamera(), o)
		sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
		defer sr.Close()
		o := o
		o.GPUDevice, o.GPUWaiter = sr.Device(), sr
		// The two traversals already differ this much without a film at so few samples, so that sets the tolerance.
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

func TestRenderCameraRefusesInvalidIridescence(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for name, tc := range map[string]struct {
		ir   MaterialIridescence
		want string
	}{
		"negative factor":    {MaterialIridescence{Factor: -0.1}, "iridescence factor"},
		"factor over 1":      {MaterialIridescence{Factor: 1.1}, "iridescence factor"},
		"NaN factor":         {MaterialIridescence{Factor: nan}, "iridescence factor"},
		"IOR below air's":    {MaterialIridescence{Factor: 1, IOR: 0.9}, "iridescence IOR"},
		"infinite IOR":       {MaterialIridescence{Factor: 1, IOR: inf}, "iridescence IOR"},
		"NaN IOR":            {MaterialIridescence{Factor: 1, IOR: nan}, "iridescence IOR"},
		"negative minimum":   {MaterialIridescence{Factor: 1, ThicknessMinimum: -1}, "iridescence thickness"},
		"infinite thickness": {MaterialIridescence{Factor: 1, ThicknessMaximum: inf}, "iridescence thickness"},
		"NaN with factor 0":  {MaterialIridescence{ThicknessMaximum: nan}, "iridescence thickness"},
	} {
		scene := &Scene{Meshes: []StaticMesh{{Object: "panel", Part: 2, Mesh: cameraQuad(1), World: math3d.Mat4Identity(), Material: Material{Iridescence: tc.ir}}}}
		_, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 1, Height: 1, Samples: 1})
		if err == nil || !strings.HasPrefix(err.Error(), `lightbake: object "panel" part 2: `+tc.want) {
			t.Errorf("%s: err = %v, want one about the %s", name, err, tc.want)
		}
	}
	m := Material{Iridescence: MaterialIridescence{Factor: 1, ThicknessMaximum: 400}}
	if err := m.normalizeIridescence(); err != nil || m.Iridescence.IOR != 1.3 {
		t.Errorf("IOR 0 became %v (%v), want glTF's 1.3", m.Iridescence.IOR, err)
	}
}
