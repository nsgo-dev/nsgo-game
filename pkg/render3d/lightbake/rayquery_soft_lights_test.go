package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// softLightCases are lights of finite size and narrowed area lights, placed over testRayQueryBakeScene's pillar so that each casts a soft shadow.
func softLightCases() []struct {
	name  string
	light StaticLight
} {
	color := math3d.Vec3{X: 1, Y: 0.8, Z: 0.6}
	down := math3d.Vec3{X: -0.35, Y: -1, Z: 0.1}
	return []struct {
		name  string
		light StaticLight
	}{
		{"point", StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 2, Y: 2.6, Z: 0.4}, Color: color, Intensity: 12, Radius: 0.4}},
		{"point_with_range", StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 2, Y: 2.6, Z: 0.4}, Color: color, Intensity: 12, Radius: 0.25, Range: 6}},
		{"point_smaller_than_a_texel", StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 2, Y: 2.6, Z: 0.4}, Color: color, Intensity: 12, Radius: 1e-7}},
		{"point_around_part_of_the_floor", StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 2.2, Y: 0.3, Z: 0.4}, Color: color, Intensity: 4, Radius: 0.9}},
		{"spot", StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: 1.8, Y: 3, Z: 0.2}, Direction: down, Color: color, Intensity: 14, Radius: 0.3, Range: 9, InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(45)}},
		{"spot_with_cookie", StaticLight{Kind: LightSpot, Position: math3d.Vec3{X: 1.8, Y: 3, Z: 0.2}, Direction: down, Color: color, Intensity: 60, Radius: 0.3, OuterConeAngle: math3d.DegToRad(45), Projector: makeQuadCookieNRGBA()}},
		{"narrow_rectangle", StaticLight{Kind: LightArea, Position: math3d.Vec3{X: 1.6, Y: 3, Z: 0.2}, Direction: down, Color: color, Intensity: 14, Width: 1.6, Height: 0.8, Range: 9, Spread: math3d.DegToRad(70)}},
		{"narrow_disk", StaticLight{Kind: LightArea, Position: math3d.Vec3{X: 1.6, Y: 3, Z: 0.2}, Direction: down, Color: color, Intensity: 300, Width: 1.6, Height: 1.2, Shape: render3d.AreaShapeDisk, Range: 9, Spread: math3d.DegToRad(12)}},
		{"slightly_narrowed_disk", StaticLight{Kind: LightArea, Position: math3d.Vec3{X: 1.6, Y: 3, Z: 0.2}, Direction: down, Color: color, Intensity: 14, Width: 1.6, Height: 1.2, Shape: render3d.AreaShapeDisk, Spread: math3d.DegToRad(170)}},
	}
}

// softLightNoise compares a device bake with two CPU bakes of other seeds, whose difference is the noise the device may differ by.
type softLightNoise struct {
	cpu, dev, noise, diff float64
	n                     int
}

func (s *softLightNoise) add(cpu, other, dev float64) {
	s.cpu, s.dev = s.cpu+(cpu+other)/2, s.dev+dev
	s.noise, s.diff = s.noise+(cpu-other)*(cpu-other), s.diff+(cpu-dev)*(cpu-dev)
	s.n++
}

// check fails t when the device's mean is off by more than chance explains, or its values scatter around the CPU's by more than the CPU's own.
func (s *softLightNoise) check(t *testing.T, what string) {
	t.Helper()
	n := float64(max(s.n, 1))
	cpu, dev, noise, diff := s.cpu/n, s.dev/n, math.Sqrt(s.noise/n), math.Sqrt(s.diff/n)
	t.Logf("%s: mean %.5f on the CPU, %.5f on the device; difference per value %.5f, noise %.5f, %d values", what, cpu, dev, diff, noise, s.n)
	if !(cpu > 0.01) {
		t.Fatalf("%s: mean %v, want a light that reaches the scene", what, cpu)
	}
	if bias := math.Abs(cpu - dev); !(bias <= 4*noise/math.Sqrt(n)+0.002*cpu) {
		t.Errorf("%s: mean %.5f on the device, want the CPU's %.5f; noise explains %.5f", what, dev, cpu, 4*noise/math.Sqrt(n))
	}
	if !(diff <= 1.5*noise+0.002*cpu) {
		t.Errorf("%s: difference per value %.5f, want no more than the noise %.5f", what, diff, noise)
	}
}

func oneLightScene(l StaticLight) *Scene {
	scene := testRayQueryBakeScene()
	scene.Meshes = scene.Meshes[:3] // without the emissive panel
	scene.Lights = []StaticLight{l}
	scene.Sky = Sky{}
	return scene
}

// TestRayQuerySoftLightsMatchCPU bakes each soft light on the ray-query device and holds it against the CPU at the same number of samples.
func TestRayQuerySoftLightsMatchCPU(t *testing.T) {
	for _, tc := range softLightCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
			defer sr.Close()
			scene := oneLightScene(tc.light)
			for _, pass := range []struct {
				name string
				opts Options
			}{
				{"direct", Options{Samples: 64, DirectOnly: true}},
				{"two bounces", Options{Samples: 16, Bounces: 2}},
			} {
				bake := func(seed uint64, device bool) *LowLevelBakeResult {
					o := pass.opts
					o.Resolution, o.TexelsPerUnit, o.Padding, o.Directional, o.Denoise, o.Seed = 32, 3, 1, true, DenoiseNone, seed
					want := "cpu"
					if device {
						o.GPUDevice, o.GPUWaiter = sr.Device(), sr
						want = "gpu-rayquery"
					}
					res, err := Bake(scene, o)
					if err != nil {
						t.Fatal(err)
					}
					if res.Stats.Device != want || res.Stats.FallbackReason != "" {
						t.Fatalf("baked on %q (%s), want %q", res.Stats.Device, res.Stats.FallbackReason, want)
					}
					return res
				}
				cpu, other, dev := bake(42, false), bake(7, false), bake(42, true)
				var s softLightNoise
				var turnNoise, turnDiff float64
				for ai := range cpu.Atlases {
					a, b, c := &cpu.Atlases[ai], &other.Atlases[ai], &dev.Atlases[ai]
					for i, ok := range a.Valid {
						if !ok {
							continue
						}
						s.add(float64(luminance(a.Irradiance[i])), float64(luminance(b.Irradiance[i])), float64(luminance(c.Irradiance[i])))
						turnNoise += 1 - float64(a.Direction[i].Dot(b.Direction[i]))
						turnDiff += 1 - float64(a.Direction[i].Dot(c.Direction[i]))
					}
				}
				s.check(t, pass.name)
				n := float64(s.n)
				t.Logf("%s: dominant directions are off by %.5f, noise %.5f", pass.name, turnDiff/n, turnNoise/n)
				if !(turnDiff/n <= 1.5*turnNoise/n+0.002) {
					t.Errorf("%s: dominant directions are off by %.5f, want no more than the noise %.5f", pass.name, turnDiff/n, turnNoise/n)
				}
			}
		})
	}
}

// TestRayQuerySoftLightsGiveTheHardLightsIrradiance bakes spheres that stand wholly above an open floor on the ray-query device. Such a floor receives exactly what the same light gives without a radius, which is baked without noise.
func TestRayQuerySoftLightsGiveTheHardLightsIrradiance(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	at := math3d.Vec3{X: 1, Y: 2.6, Z: 0.4}
	for _, tc := range []struct {
		name  string
		light StaticLight
	}{
		{"point", StaticLight{Kind: LightPoint, Position: at, Intensity: 12, Radius: 0.4}},
		{"point_with_range", StaticLight{Kind: LightPoint, Position: at, Intensity: 12, Radius: 0.4, Range: 4}},
		{"point_far_away", StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: 1, Y: 5e4, Z: 0.4}, Intensity: 12e8, Radius: 1e-3}},
		{"point_of_vanishing_radius", StaticLight{Kind: LightPoint, Position: at, Intensity: 12, Radius: 1e-30}},
		{"spot", StaticLight{Kind: LightSpot, Position: at, Direction: math3d.Vec3{X: -0.35, Y: -1, Z: 0.1}, Intensity: 14, Radius: 0.3, InnerConeAngle: math3d.DegToRad(20), OuterConeAngle: math3d.DegToRad(45)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bake := func(radius float32, o Options) ([]bool, []math3d.Vec3) {
				l := tc.light
				l.Color, l.Radius = math3d.Vec3One(), radius
				scene := oneLightScene(l)
				scene.Meshes = scene.Meshes[:1]
				o.Resolution, o.TexelsPerUnit, o.Padding, o.Denoise, o.Seed, o.DirectOnly = 32, 3, 1, DenoiseNone, 42, true
				res, err := Bake(scene, o)
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Atlases) != 1 {
					t.Fatalf("%d atlases, want 1", len(res.Atlases))
				}
				if o.GPUDevice != nil && res.Stats.Device != "gpu-rayquery" {
					t.Fatalf("baked on %q (%s), want the ray-query device", res.Stats.Device, res.Stats.FallbackReason)
				}
				return res.Atlases[0].Valid, res.Atlases[0].Irradiance
			}
			valid, hard := bake(0, Options{Samples: 1})
			_, soft := bake(tc.light.Radius, Options{Samples: 64, GPUDevice: sr.Device(), GPUWaiter: sr})
			var want, got, worst float64
			n := 0
			for i, ok := range valid {
				if !ok {
					continue
				}
				h, s := float64(luminance(hard[i])), float64(luminance(soft[i]))
				want, got, worst = want+h, got+s, max(worst, math.Abs(s-h))
				n++
			}
			want, got = want/float64(max(n, 1)), got/float64(max(n, 1))
			t.Logf("mean %.5f, want %.5f; a texel is off by at most %.5f", got, want, worst)
			if !(want > 0.01) || !(math.Abs(got-want) <= 2e-3*want) {
				t.Errorf("mean %.5f, want %.5f", got, want)
			}
			if !(worst <= 0.15*want) {
				t.Errorf("a texel is off by %.5f, want no more than the noise of 64 samples, %.5f", worst, 0.15*want)
			}
		})
	}
}

// TestRayQuerySoftLightProbesMatchCPU covers the probes' direct term, which takes a soft light at its center, and their bounced one, which samples it.
func TestRayQuerySoftLightProbesMatchCPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	bounds := math3d.AABB{Min: math3d.Vec3{X: -3, Y: 0.4, Z: -3}, Max: math3d.Vec3{X: 3, Y: 2.4, Z: 3}}
	for _, tc := range softLightCases() {
		t.Run(tc.name, func(t *testing.T) {
			scene := oneLightScene(tc.light)
			bvh, _, err := buildSceneBVH(scene)
			if err != nil {
				t.Fatal(err)
			}
			grid := func(seed uint64, device bool) *render3d.LightProbeGrid {
				o := Options{ProbeSamples: 256, Bounces: 2, Seed: seed}
				if device {
					o.GPUDevice, o.GPUWaiter = sr.Device(), sr
				}
				g, err := BakeLightProbeGrid(bvh, scene, bounds, [3]int{4, 2, 4}, o)
				if err != nil {
					t.Fatal(err)
				}
				return g
			}
			cpu, other, dev := grid(42, false), grid(7, false), grid(42, true)
			var s softLightNoise
			for i := range cpu.Probes {
				ambient := func(g *render3d.LightProbeGrid) float64 {
					c := g.Probes[i].Coeff[0]
					return float64(luminance(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}))
				}
				s.add(ambient(cpu), ambient(other), ambient(dev))
			}
			s.check(t, "ambient term")
		})
	}
}
