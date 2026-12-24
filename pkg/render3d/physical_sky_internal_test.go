package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// referenceSingleScatter integrates the same single-scattering model as physSkyAtmosphere.scatter without the sky-view table and with many more samples, written out separately so a mistake in either shows up as a mismatch. It covers rays that end in the sky and the in-scattered light of rays that end on the ground (without the ground's own reflected light), starting from an observer inside or above the atmosphere.
func referenceSingleScatter(atm PhysicalSkyAtmosphere, dir, sun [3]float64, sunColor [3]float64) [3]float64 {
	const viewSamples, lightSamples = 512, 128
	re, ra := atm.PlanetRadius, atm.PlanetRadius+atm.AtmosphereHeight
	origin := [3]float64{0, re + atm.ObserverAltitude, 0}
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
	beta, ozone := atm.RayleighScattering, atm.OzoneAbsorption
	mieS, mieE, g := atm.MieScattering, atm.MieScattering/0.9, atm.MieG
	density := func(h float64) (float64, float64, float64) {
		o := math.Max(0, 1-math.Abs(h-atm.AtmosphereHeight*5/12)/(atm.AtmosphereHeight/4))
		return math.Exp(-h / atm.RayleighScaleHeight), math.Exp(-h / atm.MieScaleHeight), o
	}

	enter, leave, ok := hit(origin, dir, ra)
	if !ok || leave <= 0 {
		return [3]float64{}
	}
	enter = math.Max(enter, 0)
	if near, _, ok := hit(origin, dir, re); ok && near > 0 {
		leave = near
	}
	mu := dir[0]*sun[0] + dir[1]*sun[1] + dir[2]*sun[2]
	phaseR := 3 / (16 * math.Pi) * (1 + mu*mu)
	phaseM := (1 - g*g) / (4 * math.Pi * math.Pow(1+g*g-2*g*mu, 1.5))
	ds := (leave - enter) / viewSamples
	var out [3]float64
	var odR, odM, odO float64
	for i := range viewSamples {
		p := at(origin, dir, enter+(float64(i)+0.5)*ds)
		dR, dM, dO := density(height(p))
		dR, dM, dO = dR*ds, dM*ds, dO*ds
		vR, vM, vO := odR+dR/2, odM+dM/2, odO+dO/2
		odR += dR
		odM += dM
		odO += dO
		if near, _, ok := hit(p, sun, re); ok && near > 0 {
			continue
		}
		_, lLen, _ := hit(p, sun, ra)
		ls := lLen / lightSamples
		var lR, lM, lO float64
		for j := range lightSamples {
			r, m, o := density(height(at(p, sun, (float64(j)+0.5)*ls)))
			lR += r * ls
			lM += m * ls
			lO += o * ls
		}
		for c := range 3 {
			tr := math.Exp(-(beta[c]*(vR+lR) + mieE*(vM+lM) + ozone[c]*(vO+lO)))
			out[c] += sunColor[c] * tr * (dR*beta[c]*phaseR + dM*mieS*phaseM)
		}
	}
	return out
}

// TestPhysicalSkyMatchesReferenceIntegral checks the baked sky against the reference integral above at fixed view directions and sun elevations, for Earth seen from the ground and for atmospheres seen from high inside them, with ozone, and from above them, including rays from altitude that end on the ground, whose densest air lies at the far end of the segment. The ground color is zero, so those rays carry only in-scattered light. The bake's 16 view and 8 light samples and its sky-view table stay within the tolerance of the 512 by 128 sample reference.
func TestPhysicalSkyMatchesReferenceIntegral(t *testing.T) {
	sunColor := [3]float64{1, 1, 1}
	high := EarthAtmosphere()
	high.ObserverAltitude = 20e3
	high.OzoneAbsorption = [3]float64{0.65e-6, 1.881e-6, 0.085e-6}
	hazy := EarthAtmosphere()
	hazy.PlanetRadius, hazy.AtmosphereHeight, hazy.ObserverAltitude = 3390e3, 40e3, 500
	hazy.RayleighScattering = [3]float64{19.9e-6, 13.6e-6, 5.75e-6}
	hazy.RayleighScaleHeight, hazy.MieScattering, hazy.MieScaleHeight, hazy.MieG = 11e3, 8e-6, 11e3, 0.2
	space := EarthAtmosphere()
	space.PlanetRadius, space.AtmosphereHeight, space.ObserverAltitude = 1000e3, 20e3, 50e3
	orbit := EarthAtmosphere()
	orbit.ObserverAltitude = 100e3
	hazyOrbit := orbit
	hazyOrbit.MieScattering = 4e-4
	cases := []struct {
		name      string
		atm       PhysicalSkyAtmosphere
		tolerance float64
		views     [][2]float64
	}{
		{"earth", EarthAtmosphere(), 0.06, [][2]float64{{90, 0}, {45, 0}, {30, 90}, {10, 180}, {5, 60}, {15, 20}}},
		{"high with ozone", high, 0.06, [][2]float64{{90, 0}, {45, 0}, {30, 90}, {10, 180}, {-2, 60}, {-3.5, 150}, {-30, 0}, {-90, 0}}},
		{"hazy red", hazy, 0.06, [][2]float64{{90, 0}, {45, 0}, {30, 90}, {10, 180}, {5, 60}, {15, 20}}},
		{"from space", space, 0.08, [][2]float64{{-15, 0}, {-15, 90}, {-14.5, 180}, {-16, 30}, {-30, 90}, {-90, 0}}},
		{"earth from orbit", orbit, 0.06, [][2]float64{{-30, 0}, {-45, 180}, {-90, 0}}},
		{"hazy earth from orbit", hazyOrbit, 0.06, [][2]float64{{-30, 0}, {-45, 180}, {-90, 0}}},
	}
	for _, tc := range cases {
		for _, sunElev := range []float64{70, 20, 4} {
			sun := physDirection(sunElev*math.Pi/180, 0)
			atm := tc.atm
			a := newPhysSkyAtmosphere(PhysicalSky{SunDirection: math3d.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])}, SunColor: [3]float32{1, 1, 1}, Atmosphere: &atm})
			lut := a.buildLUT()
			for _, view := range tc.views {
				dir := physDirection(view[0]*math.Pi/180, view[1]*math.Pi/180)
				want := referenceSingleScatter(tc.atm, dir, a.sun, sunColor)
				got := lut.lookup(dir, a.sun)
				for c := range 3 {
					if !(want[c] > 0) {
						t.Fatalf("%s: sun %v deg, view %v: reference channel %d is %v, want a lit sky", tc.name, sunElev, view, c, want[c])
					}
					if rel := math.Abs(got[c]-want[c]) / want[c]; !(rel <= tc.tolerance) {
						t.Errorf("%s: sun %v deg, view %v: channel %d = %.6g, reference %.6g (%.1f%% off)", tc.name, sunElev, view, c, got[c], want[c], rel*100)
					}
				}
			}
		}
	}
}

// TestPhysicalSkyNightSideGroundGetsNoSkyLight checks that a ground point seen from space with the sun far below its horizon is black, although the point below the observer is in daylight and its zenith lights the day side's ground.
func TestPhysicalSkyNightSideGroundGetsNoSkyLight(t *testing.T) {
	atm := EarthAtmosphere()
	atm.PlanetRadius, atm.AtmosphereHeight, atm.ObserverAltitude = 1000e3, 20e3, 2000e3
	sun := physDirection(30*math.Pi/180, 0)
	p := PhysicalSky{SunDirection: math3d.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])}, SunColor: [3]float32{1, 1, 1}, GroundColor: [3]float32{1, 1, 1}, Atmosphere: &atm}
	a := newPhysSkyAtmosphere(p)
	if !(a.skyIrradiance[2] > 0) {
		t.Fatalf("sky irradiance below the observer %v, want daylight", a.skyIrradiance)
	}
	// The sun is 30 degrees up below the observer. A ground point 40 degrees of arc away from the sun has it 10 degrees below its horizon, short of the 11.4 degrees at which a 20 km atmosphere over a 1000 km planet falls into the planet's shadow, so it still gets sky light; 60 degrees away the sun is 30 degrees down and it gets none.
	for _, tc := range []struct {
		arcDeg float64
		lit    bool
	}{{40, true}, {60, false}} {
		arc := tc.arcDeg * math.Pi / 180
		ground := [3]float64{-atm.PlanetRadius * math.Sin(arc), atm.PlanetRadius * math.Cos(arc), 0}
		dir := physNormalize([3]float64{ground[0] - a.observer[0], ground[1] - a.observer[1], ground[2] - a.observer[2]})
		lit := a.scatter(a.observer, dir)
		p.GroundColor = [3]float32{}
		dark := newPhysSkyAtmosphere(p).scatter(a.observer, dir)
		p.GroundColor = [3]float32{1, 1, 1}
		if got := lit[2] > dark[2]; got != tc.lit {
			t.Errorf("ground %v degrees from below the observer: albedo 1 gives %v, albedo 0 gives %v; sky light reaching it = %v, want %v", tc.arcDeg, lit, dark, got, tc.lit)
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
	if !(litLUT.lower[0][0][0] > darkLUT.lower[0][0][0]) {
		t.Fatalf("lower LUT row 0 did not hit ground: lit=%v dark=%v", litLUT.lower[0][0], darkLUT.lower[0][0])
	}
}
