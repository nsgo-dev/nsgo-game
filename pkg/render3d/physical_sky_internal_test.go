package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// referenceSingleScatter integrates the same single-scattering model as physSkyAtmosphere.scatter without the sky-view table and with many more samples, written out separately so a mistake in either shows up as a mismatch.
func referenceSingleScatter(dir, sun [3]float64, sunColor [3]float64) [3]float64 {
	const viewSamples, lightSamples = 512, 128
	re, ra := 6360e3, 6420e3
	origin := [3]float64{0, re + 1, 0}
	hit := func(o, d [3]float64, r float64) (float64, float64, bool) {
		b := o[0]*d[0] + o[1]*d[1] + o[2]*d[2]
		c := o[0]*o[0] + o[1]*o[1] + o[2]*o[2] - r*r
		disc := b*b - c
		if disc < 0 {
			return 0, 0, false
		}
		return -b - math.Sqrt(disc), -b + math.Sqrt(disc), true
	}
	height := func(p [3]float64) float64 { return math.Sqrt(p[0]*p[0]+p[1]*p[1]+p[2]*p[2]) - re }
	at := func(o, d [3]float64, t float64) [3]float64 {
		return [3]float64{o[0] + d[0]*t, o[1] + d[1]*t, o[2] + d[2]*t}
	}
	beta := [3]float64{5.802e-6, 13.558e-6, 33.1e-6}
	mieS, mieE, g := 21e-6, 21e-6/0.9, 0.76

	_, length, _ := hit(origin, dir, ra)
	if near, _, ok := hit(origin, dir, re); ok && near > 0 {
		length = near
	}
	mu := dir[0]*sun[0] + dir[1]*sun[1] + dir[2]*sun[2]
	phaseR := 3 / (16 * math.Pi) * (1 + mu*mu)
	phaseM := (1 - g*g) / (4 * math.Pi * math.Pow(1+g*g-2*g*mu, 1.5))
	ds := length / viewSamples
	var out [3]float64
	var odR, odM float64
	for i := range viewSamples {
		p := at(origin, dir, (float64(i)+0.5)*ds)
		dR, dM := math.Exp(-height(p)/8000)*ds, math.Exp(-height(p)/1200)*ds
		vR, vM := odR+dR/2, odM+dM/2
		odR += dR
		odM += dM
		if near, _, ok := hit(p, sun, re); ok && near > 0 {
			continue
		}
		_, lLen, _ := hit(p, sun, ra)
		ls := lLen / lightSamples
		var lR, lM float64
		for j := range lightSamples {
			q := at(p, sun, (float64(j)+0.5)*ls)
			lR += math.Exp(-height(q)/8000) * ls
			lM += math.Exp(-height(q)/1200) * ls
		}
		for c := range 3 {
			tr := math.Exp(-(beta[c]*(vR+lR) + mieE*(vM+lM)))
			out[c] += sunColor[c] * tr * (dR*beta[c]*phaseR + dM*mieS*phaseM)
		}
	}
	return out
}

// TestPhysicalSkyMatchesReferenceIntegral checks the baked sky against the reference integral above at fixed view directions and sun elevations. The bake's 16 view and 8 light samples and its sky-view table stay within 6% of the 512 by 128 sample reference.
func TestPhysicalSkyMatchesReferenceIntegral(t *testing.T) {
	const tolerance = 0.06
	sunColor := [3]float64{1, 1, 1}
	for _, sunElev := range []float64{70, 20, 4} {
		sun := physDirection(sunElev*math.Pi/180, 0)
		a := newPhysSkyAtmosphere(PhysicalSky{SunDirection: math3d.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])}, SunColor: [3]float32{1, 1, 1}})
		lut := a.buildLUT()
		for _, view := range [][2]float64{{90, 0}, {45, 0}, {30, 90}, {10, 180}, {5, 60}, {15, 20}} {
			dir := physDirection(view[0]*math.Pi/180, view[1]*math.Pi/180)
			want := referenceSingleScatter(dir, a.sun, sunColor)
			got := lut.lookup(dir, a.sun)
			for c := range 3 {
				if rel := math.Abs(got[c]-want[c]) / want[c]; rel > tolerance {
					t.Errorf("sun %v deg, view %v: channel %d = %.6g, reference %.6g (%.1f%% off)", sunElev, view, c, got[c], want[c], rel*100)
				}
			}
		}
	}
}

func TestPhysicalSkyLowerLUTRowZeroHitsGround(t *testing.T) {
	sun := physDirection(45*math.Pi/180, 0)
	base := PhysicalSky{
		SunDirection: math3d.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])},
		SunColor:     [3]float32{3, 3, 3},
	}
	darkLUT := newPhysSkyAtmosphere(base).buildLUT()
	base.GroundColor = [3]float32{0.5, 0.5, 0.5}
	litLUT := newPhysSkyAtmosphere(base).buildLUT()
	if litLUT.lower[0][0][0] <= darkLUT.lower[0][0][0] {
		t.Fatalf("lower LUT row 0 did not hit ground: lit=%v dark=%v", litLUT.lower[0][0], darkLUT.lower[0][0])
	}
}
