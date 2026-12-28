package render3d

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// PhysicalSky configures [PhysicalSkyHDRCubemap]: a planet's atmosphere lit by one sun, seen from an observer above the ground.
type PhysicalSky struct {
	// SunDirection is the direction from the scene toward the sun, in the sky's own frame (before Rotation). It need not be unit length but must be non-zero.
	SunDirection math3d.Vec3
	// SunColor is the sun's linear RGB color times its intensity: the irradiance it delivers at the top of the atmosphere.
	SunColor [3]float32
	// SunDiskScale scales the sun disk's angular radius: 0 hides the disk and 1 draws the real disk, about 0.53 degrees across.
	SunDiskScale float32
	// Rotation rotates the whole baked sky, sun included, so the sky's own direction d appears at world direction Rotation*d. The zero value means no rotation.
	Rotation math3d.Quat
	// GroundColor is the linear albedo of the ground below the horizon, lit by the sun and the sky.
	GroundColor [3]float32
	// Atmosphere describes the planet, its atmosphere and the observer's altitude; nil means [EarthAtmosphere].
	Atmosphere *PhysicalSkyAtmosphere
}

// PhysicalSkyAtmosphere describes the planet and atmosphere of a [PhysicalSky] and how high above the ground the observer stands. Lengths are in meters and coefficients per meter; start from [EarthAtmosphere] and change the fields that differ.
type PhysicalSkyAtmosphere struct {
	// PlanetRadius is the radius of the planet's ground sphere; it must be positive.
	PlanetRadius float64
	// AtmosphereHeight is the thickness of the atmosphere above the ground, beyond which lies empty space; it must be positive.
	AtmosphereHeight float64
	// ObserverAltitude is the observer's height above the ground; it must be positive. An observer above AtmosphereHeight looks down on the planet and sees the atmosphere as a lit limb around it against black space.
	ObserverAltitude float64
	// RayleighScattering is the Rayleigh scattering coefficient at ground level for linear red, green and blue; each must be non-negative.
	RayleighScattering [3]float64
	// RayleighScaleHeight is the height over which the density of the Rayleigh-scattering gas falls by a factor of e; it must be positive.
	RayleighScaleHeight float64
	// MieScattering is the Mie (aerosol and haze) scattering coefficient at ground level, the same for every channel; it must be non-negative. The particles also absorb, so their extinction is MieScattering / 0.9.
	MieScattering float64
	// MieScaleHeight is the height over which the aerosol density falls by a factor of e; it must be positive.
	MieScaleHeight float64
	// MieG is the Henyey-Greenstein anisotropy of Mie scattering, in (-1, 1): positive values scatter forward into a glow around the sun, and 0 scatters evenly.
	MieG float64
	// OzoneAbsorption is the absorption coefficient for linear red, green and blue at the peak of an ozone layer centered at 5/12 of AtmosphereHeight, whose density falls linearly to zero AtmosphereHeight/4 above and below the peak (25 km and 15 km on Earth). Each must be non-negative; zero, as in [EarthAtmosphere], leaves the layer out. Earth's ozone is about {0.65e-6, 1.881e-6, 0.085e-6}, which keeps the zenith blue at sunset.
	OzoneAbsorption [3]float64
}

// EarthAtmosphere returns the atmosphere [PhysicalSkyHDRCubemap] uses when PhysicalSky.Atmosphere is nil: an observer 1 m above a 6360 km planet under a 60 km atmosphere, with Earth's sea-level Rayleigh scattering (8 km scale height) and Mie scattering of 21e-6 per meter (1.2 km scale height, g = 0.76), and no ozone.
func EarthAtmosphere() PhysicalSkyAtmosphere {
	return PhysicalSkyAtmosphere{
		PlanetRadius:        6360e3,
		AtmosphereHeight:    60e3,
		ObserverAltitude:    1,
		RayleighScattering:  [3]float64{5.802e-6, 13.558e-6, 33.1e-6},
		RayleighScaleHeight: 8000,
		MieScattering:       21e-6,
		MieScaleHeight:      1200,
		MieG:                0.76,
	}
}

// Integration and table constants of PhysicalSkyHDRCubemap.
const (
	physSkyViewSamples  = 16
	physSkyLightSamples = 8
	// physSkyMieAlbedo is the fraction of the Mie extinction that scatters rather than absorbs.
	physSkyMieAlbedo = 0.9
	// physSkyGroundEyeHeight is the height above the ground, in meters, from which the zenith radiance that lights the ground is integrated (capped at half the atmosphere's height).
	physSkyGroundEyeHeight = 1.0
	// physSkySunAngularRadius is the real sun disk's angular radius in radians (0.2665 degrees).
	physSkySunAngularRadius = 0.004652
	// physSkySunDiskRadiance is the sun disk's radiance per unit of SunColor: bright enough to stand out in the skybox and the specular reflections, while the disk's total energy (this times its solid angle, under 1% of SunColor) stays small next to the directional light that already lights the scene.
	physSkySunDiskRadiance = 100.0
	// physSkyLimbDarkening is the linear limb-darkening coefficient u in I(mu) = 1 - u*(1 - mu).
	physSkyLimbDarkening = 0.6
	// physSkyLUTElevations and physSkyLUTAzimuths size the per-hemisphere sky-view table the cubemap texels are looked up in.
	physSkyLUTElevations = 64
	physSkyLUTAzimuths   = 64
	// physSkyMinBandDip is the horizon dip, in radians (about 0.06 degrees), above which the directions between the planet's horizon and the horizontal get rows of their own in the sky-view table. Below it the band is narrower than a texel of a 2048-pixel face and is drawn as the horizontal, which keeps the table of an observer within about 3 m of an Earth-sized planet's ground, EarthAtmosphere's included, free of band rows.
	physSkyMinBandDip = 1e-3
)

// validatePhysicalSkyAtmosphere reports the first invalid field of a.
func validatePhysicalSkyAtmosphere(a *PhysicalSkyAtmosphere) error {
	positive := []struct {
		name  string
		value float64
	}{
		{"planet radius", a.PlanetRadius},
		{"atmosphere height", a.AtmosphereHeight},
		{"observer altitude", a.ObserverAltitude},
		{"Rayleigh scale height", a.RayleighScaleHeight},
		{"Mie scale height", a.MieScaleHeight},
	}
	for _, f := range positive {
		if !physFinite(f.value) || f.value <= 0 {
			return fmt.Errorf("%w: physical sky %s %v must be finite and positive", ErrInvalidCubemap, f.name, f.value)
		}
	}
	if outer := a.PlanetRadius + max(a.AtmosphereHeight, a.ObserverAltitude); !physFinite(outer * outer) {
		return fmt.Errorf("%w: physical sky planet radius %v plus atmosphere height %v or observer altitude %v is too large", ErrInvalidCubemap, a.PlanetRadius, a.AtmosphereHeight, a.ObserverAltitude)
	}
	for _, f := range []struct {
		name  string
		value [3]float64
	}{
		{"Rayleigh scattering", a.RayleighScattering},
		{"Mie scattering", [3]float64{a.MieScattering, a.MieScattering, a.MieScattering}},
		{"ozone absorption", a.OzoneAbsorption},
	} {
		for _, v := range f.value {
			if !physFinite(v) || v < 0 {
				return fmt.Errorf("%w: physical sky %s %v must be finite and non-negative", ErrInvalidCubemap, f.name, f.value)
			}
		}
	}
	if !physFinite(a.MieG) || a.MieG <= -1 || a.MieG >= 1 {
		return fmt.Errorf("%w: physical sky Mie g %v must be in (-1, 1)", ErrInvalidCubemap, a.MieG)
	}
	return nil
}

func physFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// PhysicalSkyHDRCubemap bakes a linear HDR cubemap of an atmospheric sky with analytic single scattering: Rayleigh scattering plus Mie scattering with a Henyey-Greenstein phase function, and optionally ozone absorption, integrated with a fixed 16 view-ray and 8 light-ray samples so the result is bit-for-bit deterministic. PhysicalSky.Atmosphere sets the planet, the atmosphere and the observer's altitude, and nil means [EarthAtmosphere]: an observer 1 m above a 6360 km planet under a 60 km atmosphere. The sun disk is limb-darkened and dimmed by the atmosphere along the view ray, and directions below the planet's horizon, which dips further as the observer climbs, show the ground lit by the sun and the sky. The ground's sky light is the zenith radiance seen from just above the ground below the observer, cut off where the sun is so far below the local horizon that the whole atmosphere above is in the planet's shadow. An observer above the atmosphere sees black space above the lit limb of the atmosphere. A sun below the horizon leaves the sky dark once the atmosphere above the observer is in the planet's shadow, since this model has no multiple scattering or night sky.
//
// The integral is evaluated on a fixed sky-view table of 64 elevations per hemisphere by 64 azimuths around the sun, plus 64 elevations between the planet's horizon and the horizontal once it dips more than about 0.06 degrees, so the cost of the scattering is the same for every faceSize. It returns an error wrapping [ErrInvalidCubemap] when faceSize is not positive or any input is non-finite, a color is negative, SunDiskScale is negative, SunDirection is zero, or Atmosphere has a radius, height, altitude or scale height that is not positive, a negative coefficient, or MieG outside (-1, 1).
func PhysicalSkyHDRCubemap(p PhysicalSky, faceSize int) (*HDRCubemap, error) {
	if faceSize <= 0 {
		return nil, fmt.Errorf("%w: faceSize %d must be positive", ErrInvalidCubemap, faceSize)
	}
	if !finite3(p.SunDirection) || p.SunDirection.LenSq() <= 1e-12 {
		return nil, fmt.Errorf("%w: physical sky sun direction %v must be finite and non-zero", ErrInvalidCubemap, p.SunDirection)
	}
	for _, c := range [...][3]float32{p.SunColor, p.GroundColor} {
		if !finite(c[0]) || !finite(c[1]) || !finite(c[2]) || c[0] < 0 || c[1] < 0 || c[2] < 0 {
			return nil, fmt.Errorf("%w: physical sky colors must be finite and non-negative", ErrInvalidCubemap)
		}
	}
	if !finite(p.SunDiskScale) || p.SunDiskScale < 0 {
		return nil, fmt.Errorf("%w: physical sky sun disk scale %v must be finite and non-negative", ErrInvalidCubemap, p.SunDiskScale)
	}
	if !finite(p.Rotation.X) || !finite(p.Rotation.Y) || !finite(p.Rotation.Z) || !finite(p.Rotation.W) {
		return nil, fmt.Errorf("%w: physical sky rotation %v must be finite", ErrInvalidCubemap, p.Rotation)
	}
	if p.Atmosphere != nil {
		if err := validatePhysicalSkyAtmosphere(p.Atmosphere); err != nil {
			return nil, err
		}
	}
	cm, err := NewHDRCubemap(faceSize)
	if err != nil {
		return nil, err
	}

	a := newPhysSkyAtmosphere(p)
	lut := a.buildLUT()
	hasRot := !isIdentityOrZeroQuat(p.Rotation)
	rot := p.Rotation.Norm()
	inv := rot.Inverse()

	sun := a.sun
	sunHS := math.Hypot(sun[0], sun[2])
	diskRadius := min(physSkySunAngularRadius*float64(p.SunDiskScale), math.Pi)
	var disk [3]float64
	if diskRadius > 0 {
		tv, _ := a.viewTransmittance(sun)
		for c := range 3 {
			disk[c] = float64(p.SunColor[c]) * tv[c] * physSkySunDiskRadiance
		}
	}
	cosDisk := math.Cos(diskRadius)
	sinDip := math.Sin(lut.dip)

	invSize := 1.0 / float64(faceSize)
	runFace := func(face gpu.CubeFace) {
		dst := cm.Faces[face]
		for py := range faceSize {
			v := float32((float64(py) + 0.5) * invSize)
			row := dst[py*faceSize : (py+1)*faceSize]
			for px := range faceSize {
				u := float32((float64(px) + 0.5) * invSize)
				d := CubeFaceDirection(face, u, v)
				if hasRot {
					d = inv.RotateVec3(d)
				}
				dir := physNormalize([3]float64{float64(d.X), float64(d.Y), float64(d.Z)})
				col := lut.lookupWithSunHS(dir, sun, sunHS)
				if diskRadius > 0 && dir[1] >= -sinDip {
					if cosTheta := physDot(dir, sun); cosTheta > cosDisk {
						limb := physSkyLimb(math.Acos(max(-1, min(1, cosTheta))) / diskRadius)
						for c := range 3 {
							col[c] += disk[c] * limb
						}
					}
				}
				row[px] = [3]float32{float32(col[0]), float32(col[1]), float32(col[2])}
			}
		}
	}
	if faceSize >= 16 && runtime.GOMAXPROCS(0) > 1 {
		var wg sync.WaitGroup
		wg.Add(6)
		for f := range gpu.CubeFace(6) {
			go func(face gpu.CubeFace) {
				defer wg.Done()
				runFace(face)
			}(f)
		}
		wg.Wait()
	} else {
		for f := range gpu.CubeFace(6) {
			runFace(f)
		}
	}

	// A disk smaller than a texel can fall between texel centers; spread its energy over the texel that contains the sun instead, so the sun stays visible at every face size.
	if diskRadius > 0 {
		sw := rot.RotateVec3(math3d.Vec3{X: float32(sun[0]), Y: float32(sun[1]), Z: float32(sun[2])})
		face, u, v := CubeDirectionToFaceUV(sw)
		px := min(int(float64(u)*float64(faceSize)), faceSize-1)
		py := min(int(float64(v)*float64(faceSize)), faceSize-1)
		center := inv.RotateVec3(CubeFaceDirection(face, float32((float64(px)+0.5)*invSize), float32((float64(py)+0.5)*invSize)))
		if physDot(physNormalize([3]float64{float64(center.X), float64(center.Y), float64(center.Z)}), sun) <= cosDisk {
			s := 2*(float64(px)+0.5)*invSize - 1
			t := 2*(float64(py)+0.5)*invSize - 1
			texelSolidAngle := 4 * invSize * invSize / math.Pow(1+s*s+t*t, 1.5)
			diskSolidAngle := 2 * math.Pi * (1 - cosDisk)
			frac := math.Min(1, diskSolidAngle/texelSolidAngle) * (1 - physSkyLimbDarkening/3)
			texel := &cm.Faces[face][py*faceSize+px]
			for c := range 3 {
				texel[c] += float32(disk[c] * frac)
			}
		}
	}
	return cm, nil
}

// physSkyAtmosphere evaluates the single-scattering integral for one PhysicalSky in the sky's own frame, with the observer on the +Y axis above the planet center at the origin.
type physSkyAtmosphere struct {
	sun      [3]float64
	sunColor [3]float64
	ground   [3]float64
	// skyIrradiance is the sky's irradiance on flat ground, approximated as pi times the zenith radiance seen from physSkyGroundEyeHeight above the ground below the observer.
	skyIrradiance [3]float64
	// skyLightMinSin is minus the sine of the sun's elevation below a ground point's horizon at which the top of the atmosphere straight above it enters the planet's shadow; a ground point whose sun is lower gets no sky light.
	skyLightMinSin float64

	planetRadius, topRadius     float64
	planetRadiusSq, topRadiusSq float64
	observer                    [3]float64
	// dip is the angle below the horizontal at which the observer's view first meets the ground.
	dip float64

	rayleigh                        [3]float64
	rayleighHeight, mieHeight       float64
	invRayleighHeight, invMieHeight float64
	mieScattering, mieExtinction    float64
	mieG                            float64
	ozone                           [3]float64
	hasOzone                        bool
	ozoneCenter, ozoneHalfWidth     float64
	invOzoneHalfWidth               float64
}

// physOpticalDepth holds the Rayleigh, Mie and ozone optical depths along a path, in density-weighted meters.
type physOpticalDepth struct {
	r, m, o float64
}

func newPhysSkyAtmosphere(p PhysicalSky) *physSkyAtmosphere {
	atm := EarthAtmosphere()
	if p.Atmosphere != nil {
		atm = *p.Atmosphere
	}
	a := &physSkyAtmosphere{
		sun:               physNormalize([3]float64{float64(p.SunDirection.X), float64(p.SunDirection.Y), float64(p.SunDirection.Z)}),
		planetRadius:      atm.PlanetRadius,
		topRadius:         atm.PlanetRadius + atm.AtmosphereHeight,
		planetRadiusSq:    atm.PlanetRadius * atm.PlanetRadius,
		topRadiusSq:       (atm.PlanetRadius + atm.AtmosphereHeight) * (atm.PlanetRadius + atm.AtmosphereHeight),
		observer:          [3]float64{0, atm.PlanetRadius + atm.ObserverAltitude, 0},
		rayleigh:          atm.RayleighScattering,
		rayleighHeight:    atm.RayleighScaleHeight,
		mieHeight:         atm.MieScaleHeight,
		invRayleighHeight: -1.0 / atm.RayleighScaleHeight,
		invMieHeight:      -1.0 / atm.MieScaleHeight,
		mieScattering:     atm.MieScattering,
		mieExtinction:     atm.MieScattering / physSkyMieAlbedo,
		mieG:              atm.MieG,
		ozone:             atm.OzoneAbsorption,
		hasOzone:          atm.OzoneAbsorption != [3]float64{},
		ozoneCenter:       atm.AtmosphereHeight * 5 / 12,
		ozoneHalfWidth:    atm.AtmosphereHeight / 4,
		invOzoneHalfWidth: 4.0 / atm.AtmosphereHeight,
	}
	a.dip = math.Acos(a.planetRadius / a.observer[1])
	shadow := a.planetRadius / a.topRadius
	a.skyLightMinSin = math.Sqrt(1 - shadow*shadow)
	for c := range 3 {
		a.sunColor[c] = float64(p.SunColor[c])
		a.ground[c] = float64(p.GroundColor[c])
	}
	eye := [3]float64{0, a.planetRadius + min(physSkyGroundEyeHeight, atm.AtmosphereHeight/2), 0}
	zenith := a.scatter(eye, [3]float64{0, 1, 0})
	for c := range 3 {
		a.skyIrradiance[c] = math.Pi * zenith[c]
	}
	return a
}

// physRaySphere returns the distance along unit dir from origin to the far intersection with the sphere of radius r about the planet center, and the near positive intersection when the ray hits it from outside. ok is false when the ray misses.
func physRaySphere(origin, dir [3]float64, r float64) (near, far float64, ok bool) {
	b := physDot(origin, dir)
	c := physDot(origin, origin) - r*r
	disc := b*b - c
	if disc < 0 {
		return 0, 0, false
	}
	sq := math.Sqrt(disc)
	return -b - sq, -b + sq, true
}

// groundHit returns the distance to the ground along dir from origin, if the ray reaches it.
func (a *physSkyAtmosphere) groundHit(origin, dir [3]float64) (float64, bool) {
	near, _, ok := physRaySphere(origin, dir, a.planetRadius)
	if !ok || near <= 0 {
		return 0, false
	}
	return near, true
}

// densities returns the Rayleigh and Mie densities at height h above the ground relative to ground level, and the ozone density relative to its peak (zero without ozone).
func (a *physSkyAtmosphere) densities(h float64) (r, m, o float64) {
	r = math.Exp(h * a.invRayleighHeight)
	m = math.Exp(h * a.invMieHeight)
	if a.hasOzone {
		o = max(0, 1-math.Abs(h-a.ozoneCenter)*a.invOzoneHalfWidth)
	}
	return r, m, o
}

// lightOpticalDepth returns the optical depths from pos toward the sun, and false when the planet blocks the sun.
func (a *physSkyAtmosphere) lightOpticalDepth(pos [3]float64) (od physOpticalDepth, lit bool) {
	b := physDot(pos, a.sun)
	posLenSq := physDot(pos, pos)
	discGround := b*b - (posLenSq - a.planetRadiusSq)
	if discGround >= 0 && -b-math.Sqrt(discGround) > 0 {
		return od, false
	}
	discTop := b*b - (posLenSq - a.topRadiusSq)
	var far float64
	if discTop >= 0 {
		far = -b + math.Sqrt(discTop)
	}
	twoB := 2 * b
	for i := range physSkyLightSamples {
		t, ds := physSample(far, i, physSkyLightSamples)
		h := math.Sqrt(max(posLenSq+t*(twoB+t), 0)) - a.planetRadius
		dR, dM, dO := a.densities(h)
		od.r += dR * ds
		od.m += dM * ds
		od.o += dO * ds
	}
	return od, true
}

// physSample returns the distance and step length of sample i of n along a ray of the given length. Samples are spaced by the square of their index, t = length*s*s for s = (i+0.5)/n, so they crowd near the ray's start, which for a ray from the ground or one rising toward the sun is where it is lowest and the air densest; the step is dt/ds/n = 2*length*s/n.
func physSample(length float64, i, n int) (t, ds float64) {
	s := (float64(i) + 0.5) / float64(n)
	return length * s * s, 2 * length * s / float64(n)
}

// physSampleFromEnd mirrors physSample for rays that descend into denser air, such as a view from high up that ends on the ground: samples crowd near the ray's end, t = length*(1-s*s) for s = (n-i-0.5)/n, and still run from the start to the end as i grows.
func physSampleFromEnd(length float64, i, n int) (t, ds float64) {
	s := (float64(n-i) - 0.5) / float64(n)
	return length * (1 - s*s), 2 * length * s / float64(n)
}

func (a *physSkyAtmosphere) transmittance(od physOpticalDepth) [3]float64 {
	var t [3]float64
	for c := range 3 {
		e := a.rayleigh[c]*od.r + a.mieExtinction*od.m
		if a.hasOzone {
			e += a.ozone[c] * od.o
		}
		t[c] = math.Exp(-e)
	}
	return t
}

// viewSegment returns the distances along unit dir from origin at which the ray enters and leaves the atmosphere, and whether it ends on the ground. ok is false when the ray misses the atmosphere, which only an origin above it can do.
func (a *physSkyAtmosphere) viewSegment(origin, dir [3]float64) (start, end float64, ground, ok bool) {
	near, far, hit := physRaySphere(origin, dir, a.topRadius)
	if !hit || far <= 0 {
		return 0, 0, false, false
	}
	start = max(near, 0)
	if t, g := a.groundHit(origin, dir); g {
		return start, t, true, true
	}
	return start, far, false, true
}

// viewTransmittance returns the transmittance from the observer along dir through the atmosphere, one for a ray that misses it, or zero and false when the ray ends on the ground.
func (a *physSkyAtmosphere) viewTransmittance(dir [3]float64) ([3]float64, bool) {
	start, end, hitGround, ok := a.viewSegment(a.observer, dir)
	if !ok {
		return [3]float64{1, 1, 1}, true
	}
	if hitGround {
		return [3]float64{}, false
	}
	var od physOpticalDepth
	for i := range physSkyViewSamples {
		t, ds := physSample(end-start, i, physSkyViewSamples)
		dR, dM, dO := a.densities(physLen(physAdd(a.observer, physScale(dir, start+t))) - a.planetRadius)
		od.r += dR * ds
		od.m += dM * ds
		od.o += dO * ds
	}
	return a.transmittance(od), true
}

// scatter integrates the in-scattered radiance along unit dir from origin, plus the lit ground when the ray ends on it.
func (a *physSkyAtmosphere) scatter(origin, dir [3]float64) [3]float64 {
	start, end, hitGround, ok := a.viewSegment(origin, dir)
	if !ok {
		return [3]float64{}
	}
	mu := physDot(dir, a.sun)
	phaseR := 3.0 / (16 * math.Pi) * (1 + mu*mu)
	g := a.mieG
	phaseM := (1 - g*g) / (4 * math.Pi * math.Pow(1+g*g-2*g*mu, 1.5))

	// A segment that ends more than the thinner scale height below where it starts, as from an observer high up looking at the ground, has its densest air at the far end, so its samples crowd there. Segments from near the ground, and those that dip and rise again, keep crowding at their start.
	startHeight := physLen(physAdd(origin, physScale(dir, start)))
	endHeight := physLen(physAdd(origin, physScale(dir, end)))
	descends := startHeight-endHeight > min(a.rayleighHeight, a.mieHeight)

	var sumR, sumM [3]float64
	var od physOpticalDepth
	for i := range physSkyViewSamples {
		// Each branch computes pos from its own t, so the default path keeps the old expression shape and its fused multiply-adds.
		var pos [3]float64
		var ds float64
		if descends {
			t, step := physSampleFromEnd(end-start, i, physSkyViewSamples)
			pos, ds = physAdd(origin, physScale(dir, start+t)), step
		} else {
			t, step := physSample(end-start, i, physSkyViewSamples)
			pos, ds = physAdd(origin, physScale(dir, start+t)), step
		}
		dR, dM, dO := a.densities(physLen(pos) - a.planetRadius)
		dR *= ds
		dM *= ds
		dO *= ds
		// Optical depth from the origin to this sample's midpoint.
		v := physOpticalDepth{od.r + dR*0.5, od.m + dM*0.5, od.o + dO*0.5}
		od.r += dR
		od.m += dM
		od.o += dO
		l, lit := a.lightOpticalDepth(pos)
		if !lit {
			continue
		}
		tr := a.transmittance(physOpticalDepth{v.r + l.r, v.m + l.m, v.o + l.o})
		for c := range 3 {
			sumR[c] += dR * tr[c]
			sumM[c] += dM * tr[c]
		}
	}
	var out [3]float64
	for c := range 3 {
		out[c] = a.sunColor[c] * (sumR[c]*a.rayleigh[c]*phaseR + sumM[c]*a.mieScattering*phaseM)
	}
	if hitGround {
		pos := physAdd(origin, physScale(dir, end))
		normal := physNormalize(pos)
		tv := a.transmittance(od)
		var sunIrr [3]float64
		if l, lit := a.lightOpticalDepth(pos); lit {
			tl := a.transmittance(l)
			cosSun := math.Max(physDot(normal, a.sun), 0)
			for c := range 3 {
				sunIrr[c] = a.sunColor[c] * tl[c] * cosSun
			}
		}
		// The zenith radiance below the observer stands in for this point's sky, except where the sun is so far below the point's horizon that the whole atmosphere above it is in the planet's shadow, as on the night side of a planet seen from space.
		skyIrr := a.skyIrradiance
		if physDot(normal, a.sun) < -a.skyLightMinSin {
			skyIrr = [3]float64{}
		}
		for c := range 3 {
			out[c] += a.ground[c] / math.Pi * (sunIrr[c] + skyIrr[c]) * tv[c]
		}
	}
	return out
}

// physSkyLUT holds the scattered radiance on a sky-view table: rows of elevations for the upper and lower hemispheres, each spaced by the square of its index to resolve the horizon, by columns of azimuths from the sun's (0) to its opposite (pi), spaced the same way to resolve the Mie forward peak. When the planet's horizon dips more than physSkyMinBandDip, band holds the rows between it and the horizontal, spaced by the square of their index from the horizon up, where the grazing rays through the atmosphere make the limb glow.
type physSkyLUT struct {
	dip   float64
	upper [physSkyLUTElevations][physSkyLUTAzimuths][3]float64
	lower [physSkyLUTElevations][physSkyLUTAzimuths][3]float64
	band  *[physSkyLUTElevations][physSkyLUTAzimuths][3]float64
}

func (a *physSkyAtmosphere) buildLUT() *physSkyLUT {
	l := &physSkyLUT{dip: a.dip}
	if l.dip > physSkyMinBandDip {
		l.band = new([physSkyLUTElevations][physSkyLUTAzimuths][3]float64)
	}
	sunAz := math.Atan2(a.sun[2], a.sun[0])
	var cosAz, sinAz [physSkyLUTAzimuths]float64
	for j := range physSkyLUTAzimuths {
		s := float64(j) / (physSkyLUTAzimuths - 1)
		az := sunAz + math.Pi*s*s
		sinAz[j], cosAz[j] = math.Sincos(az)
	}
	buildRow := func(i int) {
		t := float64(i) / (physSkyLUTElevations - 1)
		up := math.Pi / 2 * t * t
		down := -l.dip - (math.Pi/2-l.dip)*t*t
		band := -l.dip + l.dip*t*t
		if i == 0 {
			// Nudge past the tangent angle so floating-point rounding in physRaySphere always hits the ground, or for the band always misses it.
			down -= 1e-9
			band += 1e-9
		}
		sinUp, cosUp := math.Sincos(up)
		sinDown, cosDown := math.Sincos(down)
		var sinBand, cosBand float64
		if l.band != nil {
			sinBand, cosBand = math.Sincos(band)
		}
		for j := range physSkyLUTAzimuths {
			ca, sa := cosAz[j], sinAz[j]
			l.upper[i][j] = a.scatter(a.observer, [3]float64{cosUp * ca, sinUp, cosUp * sa})
			l.lower[i][j] = a.scatter(a.observer, [3]float64{cosDown * ca, sinDown, cosDown * sa})
			if l.band != nil {
				l.band[i][j] = a.scatter(a.observer, [3]float64{cosBand * ca, sinBand, cosBand * sa})
			}
		}
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > 1 {
		nWorkers := min(workers, physSkyLUTElevations)
		var wg sync.WaitGroup
		wg.Add(nWorkers)
		for wi := range nWorkers {
			start := wi * physSkyLUTElevations / nWorkers
			end := (wi + 1) * physSkyLUTElevations / nWorkers
			go func(lo, hi int) {
				defer wg.Done()
				for i := lo; i < hi; i++ {
					buildRow(i)
				}
			}(start, end)
		}
		wg.Wait()
	} else {
		for i := range physSkyLUTElevations {
			buildRow(i)
		}
	}
	return l
}

// lookup interpolates the table at unit dir for the unit sun direction sun.
func (l *physSkyLUT) lookup(dir, sun [3]float64) [3]float64 {
	return l.lookupWithSunHS(dir, sun, math.Hypot(sun[0], sun[2]))
}

func (l *physSkyLUT) lookupWithSunHS(dir, sun [3]float64, hs float64) [3]float64 {
	elev := math.Asin(max(-1, min(1, dir[1])))
	table := &l.upper
	var te float64
	switch {
	case l.band != nil && elev < 0 && elev >= -l.dip:
		table = l.band
		te = math.Sqrt(min((elev+l.dip)/l.dip, 1))
	case elev >= -l.dip:
		te = math.Sqrt(max(elev, 0) / (math.Pi / 2))
	default:
		table = &l.lower
		te = math.Sqrt(min((-elev-l.dip)/(math.Pi/2-l.dip), 1))
	}
	var phi float64
	hd := math.Sqrt(dir[0]*dir[0] + dir[2]*dir[2])
	if hd > 1e-9 && hs > 1e-9 {
		phi = math.Acos(max(-1, min(1, (dir[0]*sun[0]+dir[2]*sun[2])/(hd*hs))))
	}
	ta := math.Sqrt(phi / math.Pi)

	fe := te * (physSkyLUTElevations - 1)
	fa := ta * (physSkyLUTAzimuths - 1)
	i0 := min(int(fe), physSkyLUTElevations-2)
	j0 := min(int(fa), physSkyLUTAzimuths-2)
	we, wa := fe-float64(i0), fa-float64(j0)
	oneMinusWa := 1 - wa
	oneMinusWe := 1 - we
	c00 := table[i0][j0]
	c01 := table[i0][j0+1]
	c10 := table[i0+1][j0]
	c11 := table[i0+1][j0+1]
	return [3]float64{
		(c00[0]*oneMinusWa+c01[0]*wa)*oneMinusWe + (c10[0]*oneMinusWa+c11[0]*wa)*we,
		(c00[1]*oneMinusWa+c01[1]*wa)*oneMinusWe + (c10[1]*oneMinusWa+c11[1]*wa)*we,
		(c00[2]*oneMinusWa+c01[2]*wa)*oneMinusWe + (c10[2]*oneMinusWa+c11[2]*wa)*we,
	}
}

// physSkyLimb returns the limb-darkened disk intensity at the fraction r in [0, 1] of the disk radius.
func physSkyLimb(r float64) float64 {
	mu := math.Sqrt(max(0, 1-r*r))
	return 1 - physSkyLimbDarkening*(1-mu)
}

func physDirection(elev, az float64) [3]float64 {
	ce := math.Cos(elev)
	return [3]float64{ce * math.Cos(az), math.Sin(elev), ce * math.Sin(az)}
}

func physDot(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func physLen(a [3]float64) float64 { return math.Sqrt(physDot(a, a)) }

func physAdd(a, b [3]float64) [3]float64 { return [3]float64{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }

func physScale(a [3]float64, s float64) [3]float64 { return [3]float64{a[0] * s, a[1] * s, a[2] * s} }

func physNormalize(a [3]float64) [3]float64 { return physScale(a, 1/physLen(a)) }
