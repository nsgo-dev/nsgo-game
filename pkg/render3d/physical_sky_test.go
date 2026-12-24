package render3d_test

import (
	"errors"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func physicalSkySun(elevationDeg, azimuthDeg float64) math3d.Vec3 {
	e, a := elevationDeg*math.Pi/180, azimuthDeg*math.Pi/180
	return math3d.Vec3{X: float32(math.Cos(e) * math.Cos(a)), Y: float32(math.Sin(e)), Z: float32(math.Cos(e) * math.Sin(a))}
}

func bakePhysicalSky(t *testing.T, p render3d.PhysicalSky, size int) *render3d.HDRCubemap {
	t.Helper()
	cm, err := render3d.PhysicalSkyHDRCubemap(p, size)
	if err != nil {
		t.Fatalf("PhysicalSkyHDRCubemap: %v", err)
	}
	if err := cm.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return cm
}

// cubeTexel returns the face, column and row of the texel containing dir.
func cubeTexel(cm *render3d.HDRCubemap, dir math3d.Vec3) (int, int, int) {
	face, u, v := render3d.CubeDirectionToFaceUV(dir.Norm())
	px := min(int(u*float32(cm.Size)), cm.Size-1)
	py := min(int(v*float32(cm.Size)), cm.Size-1)
	return int(face), px, py
}

func cubeSample(cm *render3d.HDRCubemap, dir math3d.Vec3) [3]float32 {
	face, px, py := cubeTexel(cm, dir)
	return cm.Faces[face][py*cm.Size+px]
}

func luminance(c [3]float32) float32 { return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2] }

func TestPhysicalSkyZenithBluerThanHorizonAtNoon(t *testing.T) {
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(60, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.2, 0.2, 0.2}}, 32)
	zenith := cubeSample(cm, math3d.Vec3{Y: 1})
	horizon := cubeSample(cm, physicalSkySun(3, 90))
	if !(luminance(zenith) > 0) {
		t.Fatalf("zenith radiance %v is black", zenith)
	}
	if !(zenith[2]/zenith[0] > horizon[2]/horizon[0]) {
		t.Fatalf("zenith %v is not bluer than horizon %v", zenith, horizon)
	}
}

func TestPhysicalSkyHorizonOppositeLowSunIsRedderThanAtNoon(t *testing.T) {
	horizonOpposite := physicalSkySun(3, 180)
	noon := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(60, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	sunset := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(2, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	a, b := cubeSample(noon, horizonOpposite), cubeSample(sunset, horizonOpposite)
	if !(b[0]/b[2] > a[0]/a[2]) {
		t.Fatalf("sunset anti-solar horizon %v is not redder than noon %v", b, a)
	}
}

func TestPhysicalSkySunDiskStandsOutOnlyWhenScaled(t *testing.T) {
	sun := math3d.Vec3{X: 0.31, Y: 0.52, Z: 0.8}.Norm()
	for _, size := range []int{16, 32, 128} {
		withDisk := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}, SunDiskScale: 1}, size)
		face, px, py := cubeTexel(withDisk, sun)
		sunLum := luminance(withDisk.Faces[face][py*size+px])
		for f := range 6 {
			for i, c := range withDisk.Faces[f] {
				if f == face && i == py*size+px {
					continue
				}
				if l := luminance(c); !(l < sunLum) {
					t.Fatalf("size %d: texel %d on face %d luminance %v not below the sun texel's %v", size, i, f, l, sunLum)
				}
			}
		}

		noDisk := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}}, size)
		center := luminance(noDisk.Faces[face][py*size+px])
		var neighbors float32
		for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			neighbors = max(neighbors, luminance(noDisk.Faces[face][(py+d[1])*size+px+d[0]]))
		}
		if !(center <= 1.5*neighbors) {
			t.Fatalf("size %d: without a disk the sun texel %v stands out over its neighbors %v", size, center, neighbors)
		}
		if !(center*4 <= sunLum) {
			t.Fatalf("size %d: disk texel %v is not much brighter than the sky there %v", size, sunLum, center)
		}
	}
}

func TestPhysicalSkyDeterministic(t *testing.T) {
	p := render3d.PhysicalSky{SunDirection: physicalSkySun(20, 40), SunColor: [3]float32{2, 1.8, 1.5}, SunDiskScale: 2, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.7), GroundColor: [3]float32{0.1, 0.08, 0.05}}
	a := bakePhysicalSky(t, p, 24)
	b := bakePhysicalSky(t, p, 24)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two bakes of the same sky differ")
	}
}

func TestPhysicalSkyRotationMovesSun(t *testing.T) {
	sun := physicalSkySun(30, 0)
	rot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: sun, SunColor: [3]float32{3, 3, 3}, SunDiskScale: 1, Rotation: rot}, 32)
	moved := rot.RotateVec3(sun)
	if !(luminance(cubeSample(cm, moved)) > 10*luminance(cubeSample(cm, sun))) {
		t.Fatalf("rotated sun at %v (%v) is not brighter than the unrotated spot %v (%v)", moved, cubeSample(cm, moved), sun, cubeSample(cm, sun))
	}
}

func TestPhysicalSkyGroundBelowHorizon(t *testing.T) {
	cm := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(45, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.3, 0.3, 0.3}}, 32)
	dark := bakePhysicalSky(t, render3d.PhysicalSky{SunDirection: physicalSkySun(45, 0), SunColor: [3]float32{3, 3, 3}}, 32)
	down := math3d.Vec3{Y: -1}
	if !(luminance(cubeSample(cm, down)) > luminance(cubeSample(dark, down))) {
		t.Fatalf("ground albedo does not brighten the nadir: %v vs %v", cubeSample(cm, down), cubeSample(dark, down))
	}
}

func TestPhysicalSkyEarthAtmosphereMatchesNil(t *testing.T) {
	earth := render3d.EarthAtmosphere()
	for _, p := range []render3d.PhysicalSky{
		{SunDirection: physicalSkySun(20, 40), SunColor: [3]float32{2, 1.8, 1.5}, SunDiskScale: 2, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Z: 0.3}.Norm(), 0.4), GroundColor: [3]float32{0.1, 0.08, 0.05}},
		{SunDirection: physicalSkySun(-3, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.2, 0.2, 0.2}},
	} {
		want := bakePhysicalSky(t, p, 24)
		p.Atmosphere = &earth
		if got := bakePhysicalSky(t, p, 24); !reflect.DeepEqual(got, want) {
			t.Fatalf("sun %v: an explicit EarthAtmosphere bakes a different sky than a nil Atmosphere", p.SunDirection)
		}
	}
}

// TestPhysicalSkySmallPlanetFromAboveGolden bakes a 1000 km planet under a 20 km atmosphere seen from 50 km up, above the atmosphere. Next to Earth from 1 m, its zenith is black space and its horizon drops from the horizontal to about 17.8 degrees below it, with the atmosphere's lit limb above the planet's edge. The golden holds the cubemap texels in a few directions.
func TestPhysicalSkySmallPlanetFromAboveGolden(t *testing.T) {
	atm := render3d.EarthAtmosphere()
	atm.PlanetRadius, atm.AtmosphereHeight, atm.ObserverAltitude = 1000e3, 20e3, 50e3
	p := render3d.PhysicalSky{SunDirection: physicalSkySun(30, 0), SunColor: [3]float32{3, 3, 3}, GroundColor: [3]float32{0.2, 0.2, 0.2}}
	earth := bakePhysicalSky(t, p, 32)
	p.Atmosphere = &atm
	planet := bakePhysicalSky(t, p, 32)

	zenith := math3d.Vec3{Y: 1}
	if got, earthZenith := luminance(cubeSample(planet, zenith)), luminance(cubeSample(earth, zenith)); !(got < earthZenith/10) {
		t.Errorf("zenith luminance %v is not much darker than Earth's %v", got, earthZenith)
	}
	// Five degrees below the horizontal Earth's ground already shows, while the small planet's horizon is still far below.
	below := physicalSkySun(-5, 90)
	if !(luminance(cubeSample(earth, below)) > 0) || cubeSample(planet, below) != [3]float32{} {
		t.Errorf("5 degrees down: Earth %v, small planet %v; want Earth's ground and black space", cubeSample(earth, below), cubeSample(planet, below))
	}

	golden := []struct {
		elevation, azimuth float64
		want               [3]float32
	}{
		{90, 0, [3]float32{0, 0, 0}},
		{-13, 0, [3]float32{0, 0, 0}},
		{-14.5, 0, [3]float32{0.067599, 0.130227, 0.207134}},
		{-14.5, 180, [3]float32{0.0867023, 0.16413, 0.251508}},
		{-16, 90, [3]float32{0.0458242, 0.0879091, 0.13843}},
		{-30, 0, [3]float32{0.11065866, 0.1152078, 0.12182666}},
		{-30, 180, [3]float32{0.09130559, 0.11203054, 0.1448576}},
		{-90, 0, [3]float32{0.08898911, 0.088448316, 0.08666553}},
	}
	for _, g := range golden {
		got := cubeSample(planet, physicalSkySun(g.elevation, g.azimuth))
		for c := range 3 {
			if !(math.Abs(float64(got[c]-g.want[c])) <= 1e-7+1e-4*float64(g.want[c])) {
				t.Errorf("elevation %v, azimuth %v: got %v, golden %v", g.elevation, g.azimuth, got, g.want)
				break
			}
		}
	}
}

// TestPhysicalSkyAltitudeDarkensZenithAndShowsLimb climbs to 30 km on Earth, inside the atmosphere: the zenith darkens and the directions just below the horizontal, which show the ground from 1 m, show the bright limb of the atmosphere instead.
func TestPhysicalSkyAltitudeDarkensZenithAndShowsLimb(t *testing.T) {
	p := render3d.PhysicalSky{SunDirection: physicalSkySun(30, 0), SunColor: [3]float32{3, 3, 3}}
	ground := bakePhysicalSky(t, p, 32)
	high := render3d.EarthAtmosphere()
	high.ObserverAltitude = 30e3
	p.Atmosphere = &high
	climbed := bakePhysicalSky(t, p, 32)
	zenith := math3d.Vec3{Y: 1}
	if a, b := luminance(cubeSample(climbed, zenith)), luminance(cubeSample(ground, zenith)); !(a < b/10) {
		t.Errorf("zenith luminance at 30 km %v is not much darker than at 1 m %v", a, b)
	}
	// With a black ground, the view 3 degrees down from 1 m is only the thin air in front of the ground, while from 30 km, where the horizon dips 5.6 degrees, it grazes the atmosphere's limb.
	down := physicalSkySun(-3, 90)
	if a, b := luminance(cubeSample(climbed, down)), luminance(cubeSample(ground, down)); !(a > 10*b) {
		t.Errorf("3 degrees down: luminance at 30 km %v is not much brighter than at 1 m %v", a, b)
	}
}

func TestPhysicalSkyInvalidInput(t *testing.T) {
	nan := float32(math.NaN())
	valid := render3d.PhysicalSky{SunDirection: math3d.Vec3{Y: 1}, SunColor: [3]float32{1, 1, 1}}
	cases := map[string]func(p *render3d.PhysicalSky) int{
		"face size":       func(p *render3d.PhysicalSky) int { return 0 },
		"zero sun":        func(p *render3d.PhysicalSky) int { p.SunDirection = math3d.Vec3{}; return 8 },
		"nan sun":         func(p *render3d.PhysicalSky) int { p.SunDirection.X = nan; return 8 },
		"negative color":  func(p *render3d.PhysicalSky) int { p.SunColor[1] = -1; return 8 },
		"nan ground":      func(p *render3d.PhysicalSky) int { p.GroundColor[2] = nan; return 8 },
		"negative disk":   func(p *render3d.PhysicalSky) int { p.SunDiskScale = -1; return 8 },
		"nan rotation":    func(p *render3d.PhysicalSky) int { p.Rotation.W = nan; return 8 },
		"infinite colour": func(p *render3d.PhysicalSky) int { p.SunColor[0] = float32(math.Inf(1)); return 8 },
	}
	for name, mutate := range map[string]func(a *render3d.PhysicalSkyAtmosphere){
		"zero planet radius":         func(a *render3d.PhysicalSkyAtmosphere) { a.PlanetRadius = 0 },
		"negative atmosphere height": func(a *render3d.PhysicalSkyAtmosphere) { a.AtmosphereHeight = -1 },
		"zero observer altitude":     func(a *render3d.PhysicalSkyAtmosphere) { a.ObserverAltitude = 0 },
		"nan observer altitude":      func(a *render3d.PhysicalSkyAtmosphere) { a.ObserverAltitude = math.NaN() },
		"huge planet":                func(a *render3d.PhysicalSkyAtmosphere) { a.PlanetRadius = 1e300 },
		"negative rayleigh":          func(a *render3d.PhysicalSkyAtmosphere) { a.RayleighScattering[2] = -1e-6 },
		"zero rayleigh scale height": func(a *render3d.PhysicalSkyAtmosphere) { a.RayleighScaleHeight = 0 },
		"negative mie":               func(a *render3d.PhysicalSkyAtmosphere) { a.MieScattering = -1e-6 },
		"infinite mie scale height":  func(a *render3d.PhysicalSkyAtmosphere) { a.MieScaleHeight = math.Inf(1) },
		"mie g of one":               func(a *render3d.PhysicalSkyAtmosphere) { a.MieG = 1 },
		"mie g of minus one":         func(a *render3d.PhysicalSkyAtmosphere) { a.MieG = -1 },
		"negative ozone":             func(a *render3d.PhysicalSkyAtmosphere) { a.OzoneAbsorption[0] = -1e-6 },
	} {
		atm := render3d.EarthAtmosphere()
		mutate(&atm)
		cases[name] = func(p *render3d.PhysicalSky) int { p.Atmosphere = &atm; return 8 }
	}
	for name, mutate := range cases {
		p := valid
		size := mutate(&p)
		if _, err := render3d.PhysicalSkyHDRCubemap(p, size); !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Errorf("%s: err = %v, want ErrInvalidCubemap", name, err)
		}
	}
}

func TestPhysicalSkyEdgeCases(t *testing.T) {
	// A very large SunDiskScale must clamp at pi instead of wrapping cos(diskRadius) and must not paint the sun disk below the horizon.
	hugeDisk := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(20, 0),
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1350,
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	noDisk := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(20, 0),
		SunColor:     [3]float32{3, 3, 3},
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	if !(luminance(cubeSample(hugeDisk, math3d.Vec3{Y: 1})) > 10*luminance(cubeSample(noDisk, math3d.Vec3{Y: 1}))) {
		t.Fatalf("huge SunDiskScale wrapped instead of lighting the upper sky: %v vs %v", cubeSample(hugeDisk, math3d.Vec3{Y: 1}), cubeSample(noDisk, math3d.Vec3{Y: 1}))
	}
	below := physicalSkySun(-20, 0)
	if got, want := cubeSample(hugeDisk, below), cubeSample(noDisk, below); got != want {
		t.Fatalf("huge SunDiskScale bled below the horizon: got %v, want ground %v", got, want)
	}

	// A sun below the horizon produces a finite dark sky with no disk.
	night := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: physicalSkySun(-30, 0),
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1,
		GroundColor:  [3]float32{0.2, 0.2, 0.2},
	}, 16)
	for f := range 6 {
		for _, c := range night.Faces[f] {
			if c != [3]float32{} {
				t.Fatalf("sun below horizon produced non-zero radiance %v on face %d", c, f)
			}
		}
	}

	// A sun straight at the zenith produces a finite, azimuthally symmetric sky.
	zenithSun := bakePhysicalSky(t, render3d.PhysicalSky{
		SunDirection: math3d.Vec3{Y: 1},
		SunColor:     [3]float32{3, 3, 3},
		SunDiskScale: 1,
	}, 16)
	east := cubeSample(zenithSun, physicalSkySun(20, 0))
	north := cubeSample(zenithSun, physicalSkySun(20, 90))
	for c := range 3 {
		if !(math.Abs(float64(east[c]-north[c])) <= 1e-4) {
			t.Fatalf("zenith sun broke azimuthal symmetry: east %v vs north %v", east, north)
		}
	}
}
