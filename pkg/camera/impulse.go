package camera

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ImpulseProfile configures the noise shape and decay of a camera impulse hit.
type ImpulseProfile struct {
	// PositionAmplitude is the maximum per-axis world-space displacement at strength 1.
	PositionAmplitude math3d.Vec3
	// RotationAmplitude is the maximum Euler rotation shake in radians (X=pitch, Y=yaw, Z=roll) at strength 1.
	// In 2D mode, RotationAmplitude.Z controls clockwise camera roll.
	RotationAmplitude math3d.Vec3
	// Frequency is the smooth value-noise sampling frequency in cycles per second (defaults to 18 when <= 0).
	Frequency float32
	// Decay is the linear impulse strength decay rate per second (defaults to 2.5 when <= 0).
	Decay float32
}

// DefaultImpulseProfile returns balanced 3D impulse shake settings.
func DefaultImpulseProfile() ImpulseProfile {
	return ImpulseProfile{
		PositionAmplitude: math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.15},
		RotationAmplitude: math3d.Vec3{X: 0.03, Y: 0.03, Z: 0.04},
		Frequency:         18,
		Decay:             2.5,
	}
}

// DefaultImpulseProfile2D returns balanced 2D impulse shake settings in world points and radians.
func DefaultImpulseProfile2D() ImpulseProfile {
	return ImpulseProfile{
		PositionAmplitude: math3d.Vec3{X: 16, Y: 16, Z: 0},
		RotationAmplitude: math3d.Vec3{X: 0, Y: 0, Z: 0.08},
		Frequency:         12,
		Decay:             1.5,
	}
}

func (p ImpulseProfile) resolved(dim Dimension) (posAmp, rotAmp math3d.Vec3, freq, decay float64) {
	var def ImpulseProfile
	if dim == Dim2D {
		def = DefaultImpulseProfile2D()
	} else {
		def = DefaultImpulseProfile()
	}
	if p == (ImpulseProfile{}) {
		return def.PositionAmplitude, def.RotationAmplitude, float64(def.Frequency), float64(def.Decay)
	}
	posAmp = math3d.Vec3{
		X: max(float32(0), finiteOrZero32(p.PositionAmplitude.X)),
		Y: max(float32(0), finiteOrZero32(p.PositionAmplitude.Y)),
		Z: max(float32(0), finiteOrZero32(p.PositionAmplitude.Z)),
	}
	rotAmp = math3d.Vec3{
		X: max(float32(0), finiteOrZero32(p.RotationAmplitude.X)),
		Y: max(float32(0), finiteOrZero32(p.RotationAmplitude.Y)),
		Z: max(float32(0), finiteOrZero32(p.RotationAmplitude.Z)),
	}
	if posAmp == (math3d.Vec3{}) && rotAmp == (math3d.Vec3{}) {
		posAmp = def.PositionAmplitude
		rotAmp = def.RotationAmplitude
	}
	if isFinite32(p.Frequency) && p.Frequency > 0 {
		freq = float64(p.Frequency)
	} else {
		freq = float64(def.Frequency)
	}
	if isFinite32(p.Decay) && p.Decay > 0 {
		decay = float64(p.Decay)
	} else {
		decay = float64(def.Decay)
	}
	return posAmp, rotAmp, freq, decay
}

// ImpulseSource describes an impulse emitter with a noise profile, deterministic seed, and optional spatial falloff.
type ImpulseSource struct {
	Profile ImpulseProfile
	// Seed seeds deterministic noise channels; 0 uses a fixed default seed.
	Seed uint64
	// Position is the world position of the impulse source when HasPosition is true.
	Position math3d.Vec3
	// HasPosition enables distance attenuation using MaxDistance against the active camera position.
	HasPosition bool
	// MaxDistance is the radius beyond which spatial impulses attenuate to zero (<= 0 disables attenuation).
	MaxDistance float32
}

type activeImpulse struct {
	posAmp  math3d.Vec3
	rotAmp  math3d.Vec3
	freq    float64
	decay   float64
	seed    uint64
	elapsed float64
	power   float64
}

func (a *activeImpulse) sample(scale float64) (pos, rot math3d.Vec3) {
	return SampleImpulse(ImpulseProfile{PositionAmplitude: a.posAmp, RotationAmplitude: a.rotAmp, Frequency: float32(a.freq)}, a.seed, a.elapsed, a.power, scale)
}

func (a *activeImpulse) advance(dtSec float64) bool {
	if dtSec <= 0 {
		return a.power > 0
	}
	a.elapsed += dtSec
	a.power -= a.decay * dtSec
	if a.power <= 0 {
		a.power = 0
		return false
	}
	return true
}

// noise1D evaluates smooth quintic-interpolated value noise in [-1, 1] at coordinate x.
func noise1D(seed uint64, x float64) float64 {
	i := math.Floor(x)
	f := x - i
	u := f * f * f * (f*(f*6-15) + 10)
	v0 := hashSigned(seed, int64(i))
	v1 := hashSigned(seed, int64(i)+1)
	return v0 + (v1-v0)*u
}

func hashSigned(seed uint64, x int64) float64 {
	z := seed + uint64(x)*0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	const denom = float64(uint64(1) << 53)
	return (float64(z>>11)/denom)*2 - 1
}

// SampleImpulse evaluates the deterministic position and rotation shake of an impulse elapsed seconds after it started, at the given power (amplitudes scale with power squared) and extra scale. It is a pure function of its arguments, shared by Director impulses and cutscene shake clips so the same seed gives the same shake in both. The profile is used as given: PositionAmplitude, RotationAmplitude and Frequency are not replaced by defaults, and Decay is ignored because the caller supplies the decayed power. It returns zero offsets when power or scale is not positive.
func SampleImpulse(profile ImpulseProfile, seed uint64, elapsed, power, scale float64) (pos, rot math3d.Vec3) {
	if power <= 0 || scale <= 0 {
		return math3d.Vec3{}, math3d.Vec3{}
	}
	amp := power * power * scale
	phase := elapsed * float64(profile.Frequency)
	if seed == 0 {
		seed = 1
	}
	if ax := float64(profile.PositionAmplitude.X); ax != 0 {
		pos.X = float32(noise1D(seed^0x9e3779b97f4a7c15, phase) * amp * ax)
	}
	if ay := float64(profile.PositionAmplitude.Y); ay != 0 {
		pos.Y = float32(noise1D(seed^0xbf58476d1ce4e5b9, phase+31.7) * amp * ay)
	}
	if az := float64(profile.PositionAmplitude.Z); az != 0 {
		pos.Z = float32(noise1D(seed^0x94d049bb133111eb, phase+67.3) * amp * az)
	}
	if rx := float64(profile.RotationAmplitude.X); rx != 0 {
		rot.X = float32(noise1D(seed^0xd6e8feb86659fd93, phase+103.1) * amp * rx)
	}
	if ry := float64(profile.RotationAmplitude.Y); ry != 0 {
		rot.Y = float32(noise1D(seed^0xa5a3564e27f8862d, phase+149.9) * amp * ry)
	}
	if rz := float64(profile.RotationAmplitude.Z); rz != 0 {
		rot.Z = float32(noise1D(seed^0x517cc1b727220a95, phase+191.3) * amp * rz)
	}
	return pos, rot
}
