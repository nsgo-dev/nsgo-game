package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestFogVolumeMediumMatchesEvaluateRay integrates a medium's extinction and fire along rays and compares them with the rasterizer's reference.
func TestFogVolumeMediumMatchesEvaluateRay(t *testing.T) {
	transform := math3d.Translate(math3d.Vec3{X: 0.3, Y: 1, Z: -0.2}).Mul(math3d.RotateX(0.4)).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 3, Z: 1.5}))
	fire := &render3d.FogVolumeFire{Ignition: 0.3, Intensity: 2, EmissionRamp: [][3]float32{{1, 0.5, 0.1}, {1, 0.5, 0.1}}}
	mirrored := transform.Mul(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1}))
	for name, v := range map[string]render3d.FogVolume{
		"box":       {Transform: transform, Density: 0.4},
		"falloff":   {Transform: transform, Density: 0.9, HeightFalloff: 0.8},
		"ellipsoid": {Shape: render3d.FogEllipsoid, Transform: transform, Density: 0.7},
		"cylinder":  {Shape: render3d.FogCylinder, Transform: transform, Density: 0.7, HeightFalloff: 0.3},
		"faded":     {Shape: render3d.FogEllipsoid, Transform: transform, Density: 0.7, EdgeFade: 1},
		"smoke":     {Transform: transform, Density: 1, DensityVolume: &render3d.FogVolumeDensity{Grid: makeTestDensityGrid()}},
		"mirrored":  {Transform: mirrored, Density: 1, DensityVolume: &render3d.FogVolumeDensity{Grid: makeTestDensityGrid()}},
		"fire":      {Transform: transform, DensityVolume: &render3d.FogVolumeDensity{Grid: makeTestDensityGrid(), Fire: fire}},
	} {
		m, err := v.Medium()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.HasFire() != (name == "fire") {
			t.Errorf("%s: HasFire is %v", name, m.HasFire())
		}
		if _, closed := m.HeightDecay(); closed != (name == "box" || name == "falloff" || name == "ellipsoid" || name == "cylinder") {
			t.Errorf("%s: a closed form is %v", name, closed)
		}
		for _, target := range []math3d.Vec3{{Y: 1}, {X: 0.6, Y: 1.7}, {X: 9}} {
			origin := math3d.Vec3{X: 1, Y: 2, Z: 5}
			dir := target.Sub(origin).Norm()
			want := v.EvaluateRay(origin, dir, float32(math.Inf(1)), render3d.LightRig{})
			o, d, t0, t1, hit := m.Clip(origin, dir)
			if hit != (want.TExit > want.TEnter) {
				t.Fatalf("%s: toward %v hit is %v, the reference spans %v..%v", name, target, hit, want.TEnter, want.TExit)
			}
			if !hit {
				continue
			}
			const steps = 2000
			dt := (t1 - t0) / steps
			var depth, glow float32
			for i := range steps {
				q := o.Add(d.Scale(t0 + (float32(i)+0.5)*dt))
				sigma := m.Extinction(q)
				if !(sigma >= 0) || !(sigma <= m.MaxExtinction()*1.0001) {
					t.Fatalf("%s: extinction %v at %v is outside 0..%v", name, sigma, q, m.MaxExtinction())
				}
				depth += sigma * dt
				glow += m.Fire(q).X * dt
			}
			// The reference takes 4 points across a faded edge and 48 across a grid.
			if !(math.Abs(float64(depth-want.OpticalDepth)) <= 0.03*float64(want.OpticalDepth)+1e-4) || !(math.Abs(float64(glow-want.Radiance.X)) <= 0.05*float64(want.Radiance.X)+1e-4) {
				t.Errorf("%s: toward %v depth %v and glow %v, the reference has %v and %v", name, target, depth, glow, want.OpticalDepth, want.Radiance.X)
			}
		}
	}
	for name, v := range map[string]render3d.FogVolume{
		"singular": {Density: 1},
		"negative": {Transform: transform, Density: -1},
		"no grid":  {Transform: transform, Density: 1, DensityVolume: &render3d.FogVolumeDensity{}},
	} {
		if _, err := v.Medium(); !errors.Is(err, render3d.ErrInvalidFog) {
			t.Errorf("%s: error %v, want ErrInvalidFog", name, err)
		}
	}
}
