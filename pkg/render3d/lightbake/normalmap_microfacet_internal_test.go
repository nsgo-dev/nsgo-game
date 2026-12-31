package lightbake

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// tiltedMicrosurface returns the microsurface of m under ng = +Y whose normal-mapped normal leans tilt radians toward +X, seen from v at angle view to ng at azimuth azimuth around ng from +X.
func tiltedMicrosurface(t *testing.T, m *Material, tilt, view, azimuth float64) microsurface {
	t.Helper()
	ng := math3d.Vec3{Y: 1}
	wp := math3d.Vec3{X: float32(math.Sin(tilt)), Y: float32(math.Cos(tilt))}
	sv, cv := math.Sin(view), math.Cos(view)
	v := math3d.Vec3{X: float32(sv * math.Cos(azimuth)), Y: float32(cv), Z: float32(sv * math.Sin(azimuth))}
	ms, ok := newMicrosurface(m, m.BaseColor, ng, ng, wp, v)
	if !ok {
		t.Fatalf("no microsurface for tilt %.2f, view %.2f, azimuth %.2f", tilt, view, azimuth)
	}
	return ms
}

// TestMicrosurfaceEvalAndPdfMatchSampling checks that evalCos and pdf describe what sample draws: over the paths that scatter upward off the perturbed facet first, the mean sampled weight is the integral of evalCos over the hemisphere and the share of samples is the integral of pdf, so light sampling and BSDF sampling estimate the same microsurface and their MIS weights are right.
func TestMicrosurfaceEvalAndPdfMatchSampling(t *testing.T) {
	const n = 1 << 18
	materials := map[string]Material{
		"metal":     {BaseColor: math3d.Vec3{X: 0.9, Y: 0.7, Z: 0.5}, Metallic: 1, Roughness: 0.4},
		"plastic":   {BaseColor: math3d.Vec3{X: 0.2, Y: 0.6, Z: 0.8}, Roughness: 0.5},
		"clearcoat": {BaseColor: math3d.Vec3{X: 0.8, Y: 0.2, Z: 0.2}, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.3},
	}
	for name, m := range materials {
		for _, geom := range [][3]float64{{1.0, 1.2, 0}, {1.0, 0.9, 2.8}, {0.5, 0.4, 2}, {0.8, 1.45, 0.3}} {
			t.Run(fmt.Sprintf("%s/tilt=%.1f,view=%.2f,azimuth=%.1f", name, geom[0], geom[1], geom[2]), func(t *testing.T) {
				ms := tiltedMicrosurface(t, &m, geom[0], geom[1], geom[2])
				var sampled, integrated math3d.Vec3
				var share, pdfMass float64
				for i := range n {
					rng := newTexelRNG(7, uint64(i), 0, 0)
					r, w, pdf, _, ok := ms.sample(math3d.Vec3{}, ms.ng, 1.5, 1, &rng)
					if ok && math.IsNaN(float64(pdf)) {
						t.Fatalf("sample %d reports a NaN density", i)
					}
					if ok && pdf > 0 {
						sampled = sampled.Add(w)
						share++
						if d := ms.pdf(r.Dir); d != pdf {
							t.Fatalf("sample reports density %g for %v, pdf %g", pdf, r.Dir, d)
						}
					}
					// The same integrals by uniform sampling of the hemisphere around ng, density 1 / 2pi.
					u1, u2 := rng.float32(), rng.float32()
					z := u1
					rr := float32(math.Sqrt(float64(max(1-z*z, 0))))
					phi := 2 * math.Pi * float64(u2)
					l := math3d.Vec3{X: rr * float32(math.Cos(phi)), Y: z, Z: rr * float32(math.Sin(phi))}
					integrated = integrated.Add(ms.evalCos(l).Scale(2 * math.Pi))
					pdfMass += float64(ms.pdf(l)) * 2 * math.Pi
				}
				sampled, integrated = sampled.Scale(1.0/n), integrated.Scale(1.0/n)
				share, pdfMass = share/n, pdfMass/n
				t.Logf("weight: sampled %v, integrated %v; share: sampled %.4f, integrated %.4f", sampled, integrated, share, pdfMass)
				for _, c := range [][2]float32{{sampled.X, integrated.X}, {sampled.Y, integrated.Y}, {sampled.Z, integrated.Z}} {
					if !(math.Abs(float64(c[0]-c[1])) <= 0.02*float64(max(c[1], 0.05))) {
						t.Errorf("sampled weight %v, integral of evalCos %v, want within 2%%", sampled, integrated)
						break
					}
				}
				if !(math.Abs(share-pdfMass) <= 0.02*max(pdfMass, 0.05)) {
					t.Errorf("share of upward-first samples %.4f, integral of pdf %.4f, want within 2%%", share, pdfMass)
				}
			})
		}
	}
}

// TestMicrosurfaceConservesEnergy checks the white furnace on the microsurface alone: a white, glossy metal whose reflectance is 1 at every angle returns, over all its paths, as much as a flat surface of the same roughness does from the same angle, however far the normal map tilts. Rougher, each scattering off the perturbed facet loses what single-scattering GGX loses at its angles, which differ from the flat surface's, so the two albedos part.
func TestMicrosurfaceConservesEnergy(t *testing.T) {
	const n = 1 << 16
	albedo := func(sample func(rng *texelRNG) (math3d.Vec3, bool)) float64 {
		var sum float64
		for i := range n {
			rng := newTexelRNG(3, uint64(i), 0, 0)
			if w, ok := sample(&rng); ok {
				sum += float64(w.Y)
			}
		}
		return sum / n
	}
	for _, roughness := range []float32{0.02, 0.1} {
		for _, tilt := range []float64{0.3, 1.05} {
			for _, view := range []float64{0.2, 1.0, 1.4} {
				m := Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: roughness}
				ms := tiltedMicrosurface(t, &m, tilt, view, 0.7)
				ng := ms.ng
				flat := newSurface(&m, m.BaseColor, ng.Dot(ms.v))
				flatAlbedo := albedo(func(rng *texelRNG) (math3d.Vec3, bool) {
					u, u1, u2 := rng.float32(), rng.float32(), rng.float32()
					l, _ := flat.sampleReflect(ng, ms.v, u, u1, u2)
					if c := ng.Dot(l); c > 0 {
						if pdf := flat.pdfReflect(ng, ms.v, l); pdf > 0 {
							return flat.evalReflect(ng, ms.v, l).Scale(c / pdf), true
						}
					}
					return math3d.Vec3{}, false
				})
				mapped := albedo(func(rng *texelRNG) (math3d.Vec3, bool) {
					_, w, _, _, ok := ms.sample(math3d.Vec3{}, ng, 1.5, 1, rng)
					return w, ok
				})
				t.Logf("roughness %.2f, tilt %.2f, view %.2f: flat %.4f, normal-mapped %.4f", roughness, tilt, view, flatAlbedo, mapped)
				if !(math.Abs(mapped-flatAlbedo) <= 0.02) {
					t.Errorf("roughness %.2f, tilt %.2f, view %.2f: normal-mapped albedo %.4f, flat %.4f, want within 0.02", roughness, tilt, view, mapped, flatAlbedo)
				}
			}
		}
	}
}

// TestPBRLobesSumToEvaluatePBR checks that pbrLobes splits render3d.EvaluatePBR without changing it: its diffuse and glossy terms add up to EvaluatePBR's result for random directions and materials, clearcoat and transmission included.
func TestPBRLobesSumToEvaluatePBR(t *testing.T) {
	rng := newTexelRNG(11, 0, 0, 0)
	dir := func() math3d.Vec3 {
		return math3d.Vec3{X: 2*rng.float32() - 1, Y: 2*rng.float32() - 1, Z: 2*rng.float32() - 1}.Norm()
	}
	for i := range 20000 {
		m := Material{
			BaseColor:    math3d.Vec3{X: rng.float32(), Y: rng.float32(), Z: rng.float32()},
			Metallic:     rng.float32(),
			Roughness:    rng.float32(),
			Transmission: max(2*rng.float32()-1, 0),
			IOR:          1 + rng.float32(),
		}
		if i%2 == 0 {
			m.Clearcoat, m.ClearcoatRoughness = rng.float32(), rng.float32()
		}
		s := newSurface(&m, m.BaseColor, 1)
		n, v, l := dir(), dir(), dir()
		if i%7 == 0 {
			l = v
		}
		want := s.evalReflect(n, v, l)
		d, g := pbrLobes(n, v, l, &s.pbr)
		got := d.Add(g)
		if diff := got.Sub(want); !(math.Abs(float64(diff.X))+math.Abs(float64(diff.Y))+math.Abs(float64(diff.Z)) <= 1e-4*(1+float64(want.X+want.Y+want.Z))) {
			t.Fatalf("material %+v, n %v, v %v, l %v: diffuse %v + glossy %v = %v, EvaluatePBR %v", m, n, v, l, d, g, got, want)
		}
	}
}

// TestMicrosurfaceWalkCompletesLightSampling checks that evalCos plus walkEvalCos over one walk estimate the whole microsurface, the glossy paths that reflect downward off the perturbed facet first included: their integral over the hemisphere is the mean weight of every direction sample draws, not only of the ones evalCos covers. evalCos alone falls short by what those paths carry, 2% to 3% for rough metal with a steep normal seen from the side it leans away from, which is what a punctual light, or any light at a path's last vertex, used to lose.
func TestMicrosurfaceWalkCompletesLightSampling(t *testing.T) {
	const n = 1 << 18
	materials := map[string]Material{
		"metal":     {BaseColor: math3d.Vec3{X: 0.9, Y: 0.7, Z: 0.5}, Metallic: 1, Roughness: 0.4},
		"plastic":   {BaseColor: math3d.Vec3{X: 0.2, Y: 0.6, Z: 0.8}, Roughness: 0.3},
		"clearcoat": {BaseColor: math3d.Vec3{X: 0.8, Y: 0.2, Z: 0.2}, Roughness: 0.6, Clearcoat: 1, ClearcoatRoughness: 0.3},
	}
	for name, m := range materials {
		for _, geom := range [][3]float64{{1.05, 1.2, 3.1}, {1.05, 1.4, 2.5}, {0.8, 1.0, 3.0}} {
			t.Run(fmt.Sprintf("%s/tilt=%.2f,view=%.1f,azimuth=%.1f", name, geom[0], geom[1], geom[2]), func(t *testing.T) {
				ms := tiltedMicrosurface(t, &m, geom[0], geom[1], geom[2])
				var buf [maxMicrosurfaceBounces]walkVertex
				var sampled, single, whole math3d.Vec3
				for i := range n {
					rng := newTexelRNG(7, uint64(i), 0, 0)
					if _, w, _, _, ok := ms.sample(math3d.Vec3{}, ms.ng, 1.5, 1, &rng); ok {
						sampled = sampled.Add(w)
					}
					// Uniform sampling of the hemisphere around ng, density 1 / 2pi.
					u1, u2 := rng.float32(), rng.float32()
					rr := float32(math.Sqrt(float64(max(1-u1*u1, 0))))
					phi := 2 * math.Pi * float64(u2)
					l := math3d.Vec3{X: rr * float32(math.Cos(phi)), Y: u1, Z: rr * float32(math.Sin(phi))}
					f := ms.evalCos(l)
					single = single.Add(f.Scale(2 * math.Pi))
					whole = whole.Add(f.Add(ms.walkEvalCos(buf[:ms.walk(&rng, &buf)], l)).Scale(2 * math.Pi))
				}
				sampled, single, whole = sampled.Scale(1.0/n), single.Scale(1.0/n), whole.Scale(1.0/n)
				t.Logf("sampled %v, evalCos %v, evalCos + walkEvalCos %v", sampled, single, whole)
				for _, c := range [][2]float32{{sampled.X, whole.X}, {sampled.Y, whole.Y}, {sampled.Z, whole.Z}} {
					if !(math.Abs(float64(c[0]-c[1])) <= 0.015*float64(max(c[0], 0.05))) {
						t.Errorf("sampled weight %v, integral of evalCos + walkEvalCos %v, want within 1.5%%", sampled, whole)
						break
					}
				}
			})
		}
	}
}

// TestMicrosurfaceDiffuseLitPastInterpolatedTerminator checks that the diffuse lobe of a microsurface without a smooth terminator is gated as a bent normal's always was, by nd and the face normal, not by the interpolated normal: where the interpolated normal ng already faces away from a light but the face normal does not, a mapped normal leaning toward the light still catches it diffusely, as the rasterizer shades it.
func TestMicrosurfaceDiffuseLitPastInterpolatedTerminator(t *testing.T) {
	m := Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 0.6}
	fn := math3d.Vec3{Y: 1}
	ng := math3d.Vec3{X: float32(-math.Sin(0.3)), Y: float32(math.Cos(0.3))}
	wp := math3d.Vec3{X: float32(math.Sin(0.7)), Y: float32(math.Cos(0.7))}
	v := math3d.Vec3{Y: 1}
	ms, ok := newMicrosurface(&m, m.BaseColor, ng, fn, wp, v)
	if !ok {
		t.Fatal("no microsurface")
	}
	l := math3d.Vec3{X: float32(math.Cos(0.1)), Y: float32(math.Sin(0.1))}
	if !(ms.nd.Dot(l) > 0 && fn.Dot(l) > 0 && ng.Dot(l) <= 0) {
		t.Fatalf("setup: nd.l %.3f, fn.l %.3f, ng.l %.3f, want the light above nd and fn and below ng", ms.nd.Dot(l), fn.Dot(l), ng.Dot(l))
	}
	if c := ms.diffuseCos(l); !(c > 0) {
		t.Errorf("diffuseCos %g past the interpolated terminator, want nd.l %g", c, ms.nd.Dot(l))
	}
	if f := ms.evalCos(l); !(f.Y > 0) {
		t.Errorf("evalCos %v past the interpolated terminator, want the diffuse term", f)
	}
	if p := ms.pdf(l); !(p > 0) {
		t.Errorf("pdf %g past the interpolated terminator, want the diffuse lobe's density", p)
	}
}
