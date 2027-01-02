package lightbake

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestDenoiseGuidesLeaveImage checks that recording the guides changes nothing else, on every path the tracer knows.
func TestDenoiseGuidesLeaveImage(t *testing.T) {
	for _, c := range passCases(t) {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			render := func(p CameraPasses) *CameraImage {
				o := c.opts
				o.Passes = p
				img, err := renderSceneCamera(c.scene, c.cam, o)
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			light := render(PassDiffuse)
			img := render(PassDiffuse | PassDenoise)
			if !slices.Equal(img.Pix, light.Pix) {
				t.Fatal("recording the guides changes the image")
			}
			for i, d := range img.Passes.Diffuse.Direct {
				if d != light.Passes.Diffuse.Direct[i] || img.Passes.Diffuse.Indirect[i] != light.Passes.Diffuse.Indirect[i] {
					t.Fatalf("recording the guides changes the diffuse pass of pixel %d", i)
				}
			}
			g := img.Passes.Denoise
			for i, d := range g.Diffuse {
				// The two sums round apart, and clamps keep light positive.
				rest := img.Pix[i].Sub(d)
				if eps := 1e-4 * (1 + luminance(img.Pix[i])); !(min(d.X, d.Y, d.Z) >= 0) || !(min(rest.X, rest.Y, rest.Z) >= -eps) {
					t.Fatalf("pixel %d of %v has %v diffuse light", i, img.Pix[i], d)
				}
				for _, v := range []float32{g.DiffuseVariance[i], g.RestVariance[i], g.Distance[i], g.Coverage[i]} {
					if !(v >= 0) || !isFinite32(v) {
						t.Fatalf("pixel %d has a guide of %v", i, v)
					}
				}
			}
		})
	}
}

// TestDenoiseGuidesOfRoughSurfaces compares the guides of a scene without smooth surfaces with the passes that describe the same, first ones.
func TestDenoiseGuidesOfRoughSurfaces(t *testing.T) {
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Roughness: 0.5, Clearcoat: 0.5, ClearcoatRoughness: 0.4})
	img, err := renderSceneCamera(scene, cameraParityCamera(), CameraRenderOptions{Width: 20, Height: 15, Samples: 8, Bounces: 3, Seed: 3, Passes: PassLight | PassNormal | PassDenoise})
	if err != nil {
		t.Fatal(err)
	}
	p, g := img.Passes, img.Passes.Denoise
	for i := range img.Pix {
		assertSum(t, "diffuse light", i, g.Diffuse[i], lobeLight(&p.Diffuse, i))
		if g.Coverage[i] != p.Coverage[i] {
			t.Fatalf("pixel %d: coverage %v, want %v", i, g.Coverage[i], p.Coverage[i])
		}
		if g.Coverage[i] > 0 {
			if d := g.Normal[i].Sub(p.Normal[i]); !(d.Len() <= 1e-5) {
				t.Fatalf("pixel %d: normal %v, want %v", i, g.Normal[i], p.Normal[i])
			}
		}
		if lobeLight(&p.Diffuse, i) != (math3d.Vec3{}) {
			assertSum(t, "albedo", i, g.Albedo[i], p.Diffuse.Color[i])
		}
	}
}

// TestDenoiseGuidesSeePastMirrors checks that a mirror's guides are those of what it shows, tinted.
func TestDenoiseGuidesSeePastMirrors(t *testing.T) {
	gold := math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}
	scene := cameraParityScene(t, Material{BaseColor: gold, Metallic: 1})
	const w, h = 40, 30
	img, err := renderSceneCamera(scene, cameraParityCamera(), CameraRenderOptions{Width: w, Height: h, Samples: 4, Bounces: 3, Seed: 3, Passes: PassNormal | PassObjectIndex | PassDenoise})
	if err != nil {
		t.Fatal(err)
	}
	floor, g := scene.Meshes[0].Material.BaseColor, img.Passes.Denoise
	want := mulVec3(gold, floor)
	seen := 0
	for i, o := range img.Passes.ObjectIndex {
		// The lower half of the ball mirrors the floor, whose normal points up.
		if o < 0 || img.Passes.Objects[o] != "ball" || img.Passes.Coverage[i] < 1 || g.Normal[i].Y < 0.999 {
			continue
		}
		if d := g.Albedo[i].Sub(want); d.Len() < 1e-3 {
			seen++
		}
	}
	if seen < 20 {
		t.Fatalf("%d pixels of the mirror show the floor's albedo and normal", seen)
	}
}

// TestDenoiseGuidesOnRayQuery holds the guides of devices that trace whole paths to the CPU's.
func TestDenoiseGuidesOnRayQuery(t *testing.T) {
	white, gold := math3d.Vec3One(), math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}
	for _, c := range []struct {
		name string
		m    Material
		edit func(*CameraRenderOptions)
	}{
		{"plain", Material{BaseColor: gold, Roughness: 0.4, Metallic: 0.5}, nil},
		{"mirror", Material{BaseColor: gold, Roughness: 0.05, Metallic: 1}, nil},
		{"glass", Material{BaseColor: white, Transmission: 1, IOR: 1.5, AttenuationColor: math3d.Vec3{X: 0.3, Y: 0.8, Z: 0.9}, AttenuationDistance: 0.7}, nil},
		{"rough glass", Material{BaseColor: gold, Roughness: 0.5, Transmission: 0.7, IOR: 1.5}, nil},
		{"glow", Material{BaseColor: gold, Roughness: 0.6, Emissive: math3d.Vec3{X: 0.4, Y: 2}}, nil},
		{"unlit", Material{BaseColor: gold, Unlit: true}, nil},
		{"direct", Material{BaseColor: gold, Roughness: 0.4}, func(o *CameraRenderOptions) { o.DirectOnly = true }},
		{"adaptive", Material{BaseColor: gold, Roughness: 0.4}, func(o *CameraRenderOptions) { o.Samples, o.AdaptiveError = 32, 0.2 }},
		{"sampled sky", Material{BaseColor: gold, Roughness: 0.3}, func(o *CameraRenderOptions) { o.EnvironmentSampling, o.Sampler = true, CameraSamplerSobol }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, c.m)
			render := func(seed uint64, use func(*CameraRenderOptions)) *CameraImage {
				t.Helper()
				o := CameraRenderOptions{Width: 16, Height: 12, Samples: 24, Bounces: 3, Seed: seed, Passes: PassDenoise}
				if c.edit != nil {
					c.edit(&o)
				}
				if use != nil {
					use(&o)
				}
				img, err := renderSceneCamera(scene, cameraParityCamera(), o)
				if err != nil {
					t.Fatal(err)
				}
				if img.FallbackReason != "" {
					t.Fatalf("falls back: %s", img.FallbackReason)
				}
				return img
			}
			a, b := render(11, nil), render(911, nil)
			for name, use := range parityDevices(t) {
				img := render(77, use)
				ga, gb, gd := a.Passes.Denoise, b.Passes.Denoise, img.Passes.Denoise
				if gd == nil {
					t.Fatalf("%s: no guides", name)
				}
				var light softLightNoise
				vectors := map[string][3][]math3d.Vec3{
					"albedo": {ga.Albedo, gb.Albedo, gd.Albedo}, "reflectance": {ga.Reflectance, gb.Reflectance, gd.Reflectance}, "normal": {ga.Normal, gb.Normal, gd.Normal},
				}
				for i := range a.Pix {
					light.add(float64(min(luminance(ga.Diffuse[i]), 1)), float64(min(luminance(gb.Diffuse[i]), 1)), float64(min(luminance(gd.Diffuse[i]), 1)))
				}
				light.check(t, name+" diffuse")
				rms := func(x, y []math3d.Vec3) float64 {
					sum := 0.0
					for i := range x {
						d := x[i].Sub(y[i])
						sum += float64(d.Dot(d))
					}
					return math.Sqrt(sum / float64(len(x)))
				}
				for what, v := range vectors {
					if noise, off := rms(v[0], v[1]), rms(v[0], v[2]); !(off <= 1.6*noise+0.01) {
						t.Errorf("%s: %s is %.4f from the CPU's, whose noise is %.4f", name, what, off, noise)
					}
				}
				for what, v := range map[string][3][]float32{
					"distance": {ga.Distance, gb.Distance, gd.Distance}, "coverage": {ga.Coverage, gb.Coverage, gd.Coverage},
					"diffuse variance": {ga.DiffuseVariance, gb.DiffuseVariance, gd.DiffuseVariance}, "rest variance": {ga.RestVariance, gb.RestVariance, gd.RestVariance},
				} {
					// Variances have a long tail, which a cap keeps from deciding everything.
					mean := func(x []float32) float64 {
						sum := 0.0
						for _, x := range x {
							if strings.HasSuffix(what, "variance") {
								x = min(x, 0.02)
							}
							sum += float64(x)
						}
						return sum / float64(len(x))
					}
					m0, m1, md := mean(v[0]), mean(v[1]), mean(v[2])
					part := 0.15
					if strings.HasSuffix(what, "variance") {
						part = 0.4
					}
					if !(math.Abs(md-(m0+m1)/2) <= part*(m0+m1)/2+3*math.Abs(m0-m1)+1e-5) {
						t.Errorf("%s: mean %s is %.6f, on the CPU %.6f and %.6f", name, what, md, m0, m1)
					}
				}
			}
		})
	}
}

// slowWaiter holds each dispatch up, as a GPU busy with other programs does.
type slowWaiter struct{ GPUWaiter }

func (w slowWaiter) WaitIdle() {
	w.GPUWaiter.WaitIdle()
	time.Sleep(2 * rqCamDispatchTarget)
}

// TestDenoiseGuidesSameOnBusyGPU checks that an image and its guides do not depend on how many dispatches the samples were split into, which follows from how long the dispatches take.
func TestDenoiseGuidesSameOnBusyGPU(t *testing.T) {
	hw, err := gpu.NewComputeRenderer()
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().SupportsRayQuery() || !hw.Device().SupportsCompute() {
		t.Skip("the GPU traces no rays")
	}
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Roughness: 0.4, Metallic: 0.5})
	render := func(waiter GPUWaiter) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, cameraParityCamera(), CameraRenderOptions{Width: 128, Height: 96, Samples: 64, Bounces: 3, Seed: 5, Passes: PassDenoise, GPUDevice: hw.Device(), GPUWaiter: waiter})
		if err != nil {
			t.Fatal(err)
		}
		if img.FallbackReason != "" {
			t.Fatalf("falls back: %s", img.FallbackReason)
		}
		return img
	}
	idle, busy := render(hw), render(slowWaiter{hw})
	assertImagesBitIdentical(t, idle, busy)
	if !reflect.DeepEqual(idle.Passes.Denoise, busy.Passes.Denoise) {
		t.Error("the guides of a busy GPU differ")
	}
}

// TestDenoiseGuidesVariance compares the variances with how much images of other seeds differ.
func TestDenoiseGuidesVariance(t *testing.T) {
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Roughness: 0.3, Metallic: 0.5})
	var diffuse, spread float64
	var last []math3d.Vec3
	const runs = 8
	for seed := range uint64(runs) {
		img, err := renderSceneCamera(scene, cameraParityCamera(), CameraRenderOptions{Width: 20, Height: 15, Samples: 16, Bounces: 3, Seed: 100 * (seed + 1), Passes: PassDenoise})
		if err != nil {
			t.Fatal(err)
		}
		g := img.Passes.Denoise
		for i, v := range g.DiffuseVariance {
			diffuse += float64(v) / runs
			if last != nil {
				d := float64(luminance(g.Diffuse[i]) - luminance(last[i]))
				spread += d * d / 2 / (runs - 1)
			}
		}
		last = g.Diffuse
	}
	if r := diffuse / spread; !(r >= 0.75) || !(r <= 1.35) {
		t.Fatalf("the variance is estimated as %.5f where images differ by %.5f", diffuse, spread)
	}
}
