package render3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// PhysicalSky configures [PhysicalSkyHDRCubemap]: an Earth-like atmosphere lit by one sun, seen from just above the ground.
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
}

// Atmosphere constants of PhysicalSkyHDRCubemap, in meters.
const (
	physSkyPlanetRadius     = 6360e3
	physSkyAtmosphereRadius = 6420e3
	physSkyObserverHeight   = 1.0
	physSkyRayleighHeight   = 8000.0
	physSkyMieHeight        = 1200.0
	physSkyMieScattering    = 21e-6
	physSkyMieExtinction    = physSkyMieScattering / 0.9
	physSkyMieG             = 0.76
	physSkyViewSamples      = 16
	physSkyLightSamples     = 8
	// physSkySunAngularRadius is the real sun disk's angular radius in radians (0.2665 degrees).
	physSkySunAngularRadius = 0.004652
	// physSkySunDiskRadiance is the sun disk's radiance per unit of SunColor: bright enough to stand out in the skybox and the specular reflections, while the disk's total energy (this times its solid angle, under 1% of SunColor) stays small next to the directional light that already lights the scene.
	physSkySunDiskRadiance = 100.0
	// physSkyLimbDarkening is the linear limb-darkening coefficient u in I(mu) = 1 - u*(1 - mu).
	physSkyLimbDarkening = 0.6
	// physSkyLUTElevations and physSkyLUTAzimuths size the per-hemisphere sky-view table the cubemap texels are looked up in.
	physSkyLUTElevations = 64
	physSkyLUTAzimuths   = 64
)

// physSkyRayleigh is the Rayleigh scattering coefficient at sea level per meter for linear red, green and blue.
var physSkyRayleigh = [3]float64{5.802e-6, 13.558e-6, 33.1e-6}

// PhysicalSkyHDRCubemap bakes a linear HDR cubemap of an atmospheric sky with analytic single scattering: Rayleigh scattering (Earth sea-level coefficients, 8 km scale height) plus Mie scattering (1.2 km scale height, Henyey-Greenstein g = 0.76), integrated with a fixed 16 view-ray and 8 light-ray samples so the result is bit-for-bit deterministic. The observer stands 1 m above a 6360 km planet under a 60 km atmosphere; the sun disk is limb-darkened and dimmed by the atmosphere along the view ray, and the lower hemisphere shows the ground lit by the sun and the sky. A sun below the horizon leaves the sky dark, since this model has no multiple scattering or night sky.
//
// The integral is evaluated on a fixed sky-view table of 64 elevations per hemisphere by 64 azimuths around the sun, so the cost of the scattering is the same for every faceSize. It returns an error wrapping [ErrInvalidCubemap] when faceSize is not positive or any input is non-finite, a color is negative, SunDiskScale is negative or SunDirection is zero.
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
	cm, err := NewHDRCubemap(faceSize)
	if err != nil {
		return nil, err
	}

	a := newPhysSkyAtmosphere(p)
	lut := a.buildLUT()
	rot := p.Rotation.Norm()
	inv := rot.Inverse()

	sun := a.sun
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
	for face := range gpu.CubeFace(6) {
		dst := cm.Faces[face]
		for py := range faceSize {
			v := float32((float64(py) + 0.5) * invSize)
			for px := range faceSize {
				u := float32((float64(px) + 0.5) * invSize)
				d := inv.RotateVec3(CubeFaceDirection(face, u, v))
				dir := physNormalize([3]float64{float64(d.X), float64(d.Y), float64(d.Z)})
				col := lut.lookup(dir, sun)
				if diskRadius > 0 && dir[1] >= -sinDip {
					if cosTheta := physDot(dir, sun); cosTheta > cosDisk {
						limb := physSkyLimb(math.Acos(max(-1, min(1, cosTheta))) / diskRadius)
						for c := range 3 {
							col[c] += disk[c] * limb
						}
					}
				}
				dst[py*faceSize+px] = [3]float32{float32(col[0]), float32(col[1]), float32(col[2])}
			}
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

// physSkyAtmosphere evaluates the single-scattering integral for one PhysicalSky in the sky's own frame, with the observer at the origin of the horizon and the planet center physSkyPlanetRadius+physSkyObserverHeight below it.
type physSkyAtmosphere struct {
	sun      [3]float64
	sunColor [3]float64
	ground   [3]float64
	// skyIrradiance is the sky's irradiance on flat ground, approximated as pi times the zenith radiance.
	skyIrradiance [3]float64
}

func newPhysSkyAtmosphere(p PhysicalSky) *physSkyAtmosphere {
	a := &physSkyAtmosphere{
		sun: physNormalize([3]float64{float64(p.SunDirection.X), float64(p.SunDirection.Y), float64(p.SunDirection.Z)}),
	}
	for c := range 3 {
		a.sunColor[c] = float64(p.SunColor[c])
		a.ground[c] = float64(p.GroundColor[c])
	}
	zenith := a.scatter([3]float64{0, 1, 0})
	for c := range 3 {
		a.skyIrradiance[c] = math.Pi * zenith[c]
	}
	return a
}

// physSkyObserver returns the observer's position relative to the planet center.
func physSkyObserver() [3]float64 {
	return [3]float64{0, physSkyPlanetRadius + physSkyObserverHeight, 0}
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

// physGroundHit returns the distance to the ground along dir from origin, if the ray reaches it.
func physGroundHit(origin, dir [3]float64) (float64, bool) {
	near, _, ok := physRaySphere(origin, dir, physSkyPlanetRadius)
	if !ok || near <= 0 {
		return 0, false
	}
	return near, true
}

// lightOpticalDepth returns the Rayleigh and Mie optical depths (in scale-height-weighted meters) from pos toward the sun, and false when the planet blocks the sun.
func (a *physSkyAtmosphere) lightOpticalDepth(pos [3]float64) (odR, odM float64, lit bool) {
	if _, hit := physGroundHit(pos, a.sun); hit {
		return 0, 0, false
	}
	_, far, _ := physRaySphere(pos, a.sun, physSkyAtmosphereRadius)
	for i := range physSkyLightSamples {
		t, ds := physSample(far, i, physSkyLightSamples)
		h := physLen(physAdd(pos, physScale(a.sun, t))) - physSkyPlanetRadius
		odR += math.Exp(-h/physSkyRayleighHeight) * ds
		odM += math.Exp(-h/physSkyMieHeight) * ds
	}
	return odR, odM, true
}

// physSample returns the distance and step length of sample i of n along a ray of the given length. Samples are spaced by the square of their index, t = length*s*s for s = (i+0.5)/n, so they crowd near the ray's start, where it is lowest and the air densest; the step is dt/ds/n = 2*length*s/n.
func physSample(length float64, i, n int) (t, ds float64) {
	s := (float64(i) + 0.5) / float64(n)
	return length * s * s, 2 * length * s / float64(n)
}

func physTransmittance(odR, odM float64) [3]float64 {
	var t [3]float64
	for c := range 3 {
		t[c] = math.Exp(-(physSkyRayleigh[c]*odR + physSkyMieExtinction*odM))
	}
	return t
}

// physViewSegment returns the length of the view ray inside the atmosphere and whether it ends on the ground.
func physViewSegment(dir [3]float64) (float64, bool) {
	o := physSkyObserver()
	if t, hit := physGroundHit(o, dir); hit {
		return t, true
	}
	_, far, _ := physRaySphere(o, dir, physSkyAtmosphereRadius)
	return far, false
}

// viewTransmittance returns the transmittance from the observer along dir to the end of the atmosphere, or zero when the ray ends on the ground.
func (a *physSkyAtmosphere) viewTransmittance(dir [3]float64) ([3]float64, bool) {
	length, hitGround := physViewSegment(dir)
	if hitGround {
		return [3]float64{}, false
	}
	o := physSkyObserver()
	var odR, odM float64
	for i := range physSkyViewSamples {
		t, ds := physSample(length, i, physSkyViewSamples)
		h := physLen(physAdd(o, physScale(dir, t))) - physSkyPlanetRadius
		odR += math.Exp(-h/physSkyRayleighHeight) * ds
		odM += math.Exp(-h/physSkyMieHeight) * ds
	}
	return physTransmittance(odR, odM), true
}

// scatter integrates the in-scattered radiance along unit dir, plus the lit ground when the ray ends on it.
func (a *physSkyAtmosphere) scatter(dir [3]float64) [3]float64 {
	o := physSkyObserver()
	length, hitGround := physViewSegment(dir)
	mu := physDot(dir, a.sun)
	phaseR := 3.0 / (16 * math.Pi) * (1 + mu*mu)
	g := physSkyMieG
	phaseM := (1 - g*g) / (4 * math.Pi * math.Pow(1+g*g-2*g*mu, 1.5))

	var sumR, sumM [3]float64
	var odR, odM float64
	for i := range physSkyViewSamples {
		t, ds := physSample(length, i, physSkyViewSamples)
		pos := physAdd(o, physScale(dir, t))
		h := physLen(pos) - physSkyPlanetRadius
		dR := math.Exp(-h/physSkyRayleighHeight) * ds
		dM := math.Exp(-h/physSkyMieHeight) * ds
		// Optical depth from the observer to this sample's midpoint.
		vR, vM := odR+dR*0.5, odM+dM*0.5
		odR += dR
		odM += dM
		lR, lM, lit := a.lightOpticalDepth(pos)
		if !lit {
			continue
		}
		tr := physTransmittance(vR+lR, vM+lM)
		for c := range 3 {
			sumR[c] += dR * tr[c]
			sumM[c] += dM * tr[c]
		}
	}
	var out [3]float64
	for c := range 3 {
		out[c] = a.sunColor[c] * (sumR[c]*physSkyRayleigh[c]*phaseR + sumM[c]*physSkyMieScattering*phaseM)
	}
	if hitGround {
		pos := physAdd(o, physScale(dir, length))
		normal := physNormalize(pos)
		tv := physTransmittance(odR, odM)
		var sunIrr [3]float64
		if lR, lM, lit := a.lightOpticalDepth(pos); lit {
			tl := physTransmittance(lR, lM)
			cosSun := math.Max(physDot(normal, a.sun), 0)
			for c := range 3 {
				sunIrr[c] = a.sunColor[c] * tl[c] * cosSun
			}
		}
		for c := range 3 {
			out[c] += a.ground[c] / math.Pi * (sunIrr[c] + a.skyIrradiance[c]) * tv[c]
		}
	}
	return out
}

// physSkyLUT holds the scattered radiance on a sky-view table: rows of elevations for the upper and lower hemispheres, each spaced by the square of its index to resolve the horizon, by columns of azimuths from the sun's (0) to its opposite (pi), spaced the same way to resolve the Mie forward peak.
type physSkyLUT struct {
	dip   float64
	upper [physSkyLUTElevations][physSkyLUTAzimuths][3]float64
	lower [physSkyLUTElevations][physSkyLUTAzimuths][3]float64
}

// physSkyHorizonDip is the angle below the horizontal at which the observer's view first meets the ground.
func physSkyHorizonDip() float64 {
	return math.Acos(physSkyPlanetRadius / (physSkyPlanetRadius + physSkyObserverHeight))
}

func (a *physSkyAtmosphere) buildLUT() *physSkyLUT {
	l := &physSkyLUT{dip: physSkyHorizonDip()}
	sunAz := math.Atan2(a.sun[2], a.sun[0])
	for i := range physSkyLUTElevations {
		t := float64(i) / (physSkyLUTElevations - 1)
		up := math.Pi / 2 * t * t
		down := -l.dip - (math.Pi/2-l.dip)*t*t
		if i == 0 {
			// Nudge past the tangent angle so floating-point rounding in physRaySphere always hits the ground.
			down -= 1e-9
		}
		for j := range physSkyLUTAzimuths {
			s := float64(j) / (physSkyLUTAzimuths - 1)
			az := sunAz + math.Pi*s*s
			l.upper[i][j] = a.scatter(physDirection(up, az))
			l.lower[i][j] = a.scatter(physDirection(down, az))
		}
	}
	return l
}

// lookup interpolates the table at unit dir for the unit sun direction sun.
func (l *physSkyLUT) lookup(dir, sun [3]float64) [3]float64 {
	elev := math.Asin(max(-1, min(1, dir[1])))
	table := &l.upper
	var te float64
	if elev >= -l.dip {
		te = math.Sqrt(max(elev, 0) / (math.Pi / 2))
	} else {
		table = &l.lower
		te = math.Sqrt(min((-elev-l.dip)/(math.Pi/2-l.dip), 1))
	}
	var phi float64
	hd, hs := math.Hypot(dir[0], dir[2]), math.Hypot(sun[0], sun[2])
	if hd > 1e-9 && hs > 1e-9 {
		phi = math.Acos(max(-1, min(1, (dir[0]*sun[0]+dir[2]*sun[2])/(hd*hs))))
	}
	ta := math.Sqrt(phi / math.Pi)

	fe := te * (physSkyLUTElevations - 1)
	fa := ta * (physSkyLUTAzimuths - 1)
	i0 := min(int(fe), physSkyLUTElevations-2)
	j0 := min(int(fa), physSkyLUTAzimuths-2)
	we, wa := fe-float64(i0), fa-float64(j0)
	var out [3]float64
	for c := range 3 {
		top := table[i0][j0][c]*(1-wa) + table[i0][j0+1][c]*wa
		bot := table[i0+1][j0][c]*(1-wa) + table[i0+1][j0+1][c]*wa
		out[c] = top*(1-we) + bot*we
	}
	return out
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
