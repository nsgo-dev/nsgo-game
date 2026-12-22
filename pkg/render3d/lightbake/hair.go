package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// DefaultHairSubdivisions is the most pieces a strand segment is cut into when [HairOptions].Subdivisions is 0.
	DefaultHairSubdivisions = 4
	// MaxHairSubdivisions is the largest [HairOptions].Subdivisions.
	MaxHairSubdivisions = 32
	// DefaultHairRoughness is the roughness along and around the fiber when [HairOptions] leaves it 0.
	DefaultHairRoughness float32 = 0.3
	// MinHairRoughness is the smallest roughness [HairOptions] accepts besides 0.
	MinHairRoughness float32 = 0.01
	// DefaultHairIOR is the index of refraction of keratin, used when [HairOptions].IOR is 0.
	DefaultHairIOR float32 = 1.55
	// DefaultHairCuticleTilt is the cuticle tilt in radians (2 degrees) used when [HairOptions].CuticleTilt is nil.
	DefaultHairCuticleTilt float32 = 2 * math.Pi / 180
	// MaxHairCuticleTilt is the largest cuticle tilt [HairOptions] accepts either way, in radians (20 degrees).
	MaxHairCuticleTilt float32 = 20 * math.Pi / 180

	maxHairIOR = 3
	// maxHairPigment bounds the pigment concentrations; black hair has about 8.
	maxHairPigment = 1000
)

// HairShape is how [RenderCamera] intersects the strands of fur in hair mode.
type HairShape uint8

const (
	// HairRound traces strands as round tubes tapering from the root's width to the tip's.
	HairRound HairShape = iota
	// HairRibbon traces strands as flat ribbons turned toward each ray, with the outline the rasterizer's camera-facing ribbons have from the camera, shaded across their width as the round fiber they stand for. It intersects faster than HairRound and differs from it only where strands are wide enough for their depth to show.
	HairRibbon
)

// HairOptions traces the fur of a scene as fibers in [RenderCamera]: curves instead of ribbons, shaded with the hair scattering model of Chiang et al. 2016 (the one behind Cycles' Principled Hair) instead of through their root normals. Light reflects off a fiber (R), passes through it (TT), which makes back-lit fur glow, or reflects off its far side (TRT), so its highlight has a second, colored one beside it; strands shade each other, and light scattered between them needs CameraRenderOptions.Bounces, more of them the lighter the fur. The zero value is hair in the colors of each fur's rootColor and tipColor.
type HairOptions struct {
	// Shape selects round tubes (the default) or ribbons.
	Shape HairShape
	// Subdivisions is the most straight pieces the Catmull-Rom curve between two points of a strand is cut into, at most MaxHairSubdivisions (0 uses DefaultHairSubdivisions); a segment takes only as many as its bend shows. 1 keeps the straight segments the rasterizer draws.
	Subdivisions int
	// Melanin and Pheomelanin are the concentrations of the brown-black and the red-yellow pigment, from 0 to 1000: about 0.3 of Melanin is blond, 1.3 brown and 8 black hair. When either is above 0 they color every strand in place of the fur's colors; otherwise the absorption is the one that gives thick hair the fur's color, times the object's.
	Melanin, Pheomelanin float32
	// Roughness is the roughness along the fiber, which lengthens the highlights, and AzimuthalRoughness the one around it, which spreads light sideways and makes the fur look denser: from MinHairRoughness to 1, 0 using DefaultHairRoughness.
	Roughness, AzimuthalRoughness float32
	// IOR is the fiber's index of refraction, from 1 to 3 (0 uses DefaultHairIOR).
	IOR float32
	// CuticleTilt is how far the scales of the fiber's surface tilt, in radians, within MaxHairCuticleTilt; nil uses DefaultHairCuticleTilt. The scales' free edges point to the tip, so light reflected off the surface leaves turned toward the root by twice the angle, and light reflected off the fiber's far side toward the tip by four times it: on a coat seen as a whole, a positive tilt moves the primary highlight along the strands toward their tips and the secondary one toward their roots.
	CuticleTilt *float32
}

// hairModel is a validated HairOptions with what every hit shares worked out.
type hairModel struct {
	shape        HairShape
	subdivisions int
	eta          float64
	// v is the longitudinal variance of the R, TT, TRT and residual lobes, s the scale of the azimuthal logistic distribution and trim its probability within half a turn.
	v       [hairLobes]float64
	s, trim float64
	// sinTilt and cosTilt are of 1, 2 and 4 times the cuticle tilt.
	sinTilt, cosTilt [3]float64
	// pigment is the absorption the pigments give; pigmented is unset when the fur's color sets it, through colorScale.
	pigment    [3]float64
	pigmented  bool
	colorScale float64
}

// hairLobes counts the lobes: R, TT, TRT and everything that is reflected inside more often.
const hairLobes = 4

// model validates o and works out what it says.
func (o *HairOptions) model() (hairModel, error) {
	m := hairModel{shape: o.Shape, subdivisions: o.Subdivisions}
	if o.Shape > HairRibbon {
		return m, fmt.Errorf("lightbake: unknown hair shape %d", o.Shape)
	}
	if o.Subdivisions < 0 || o.Subdivisions > MaxHairSubdivisions {
		return m, fmt.Errorf("lightbake: hair Subdivisions %d must be within 0..%d (0 uses the default)", o.Subdivisions, MaxHairSubdivisions)
	}
	if o.Subdivisions == 0 {
		m.subdivisions = DefaultHairSubdivisions
	}
	// within returns v, or def when v is 0, and fails outside lo..hi (NaN included).
	within := func(name string, v, lo, hi, def float32) (float64, error) {
		if v == 0 {
			return float64(def), nil
		}
		if !(v >= lo && v <= hi) {
			return 0, fmt.Errorf("lightbake: hair %s %v must be 0 or within %v..%v", name, v, lo, hi)
		}
		return float64(v), nil
	}
	melanin, err := within("Melanin", o.Melanin, 0, maxHairPigment, 0)
	if err != nil {
		return m, err
	}
	pheomelanin, err := within("Pheomelanin", o.Pheomelanin, 0, maxHairPigment, 0)
	if err != nil {
		return m, err
	}
	bm, err := within("Roughness", o.Roughness, MinHairRoughness, 1, DefaultHairRoughness)
	if err != nil {
		return m, err
	}
	bn, err := within("AzimuthalRoughness", o.AzimuthalRoughness, MinHairRoughness, 1, DefaultHairRoughness)
	if err != nil {
		return m, err
	}
	if m.eta, err = within("IOR", o.IOR, 1, maxHairIOR, DefaultHairIOR); err != nil {
		return m, err
	}
	tilt := DefaultHairCuticleTilt
	if o.CuticleTilt != nil {
		tilt = *o.CuticleTilt
	}
	if !(tilt >= -MaxHairCuticleTilt && tilt <= MaxHairCuticleTilt) {
		return m, fmt.Errorf("lightbake: hair CuticleTilt %v must be within -%v..%v radians", tilt, MaxHairCuticleTilt, MaxHairCuticleTilt)
	}
	for k := range m.sinTilt {
		m.sinTilt[k], m.cosTilt[k] = math.Sincos(float64(tilt) * float64(int(1)<<k))
	}
	// Chiang et al. 2016, equations 7 and 8: the variances for perceptually even steps of roughness.
	r := 0.726*bm + 0.812*bm*bm + 3.7*math.Pow(bm, 20)
	m.v = [hairLobes]float64{r * r, 0.25 * r * r, 4 * r * r, 4 * r * r}
	m.s = math.Sqrt(math.Pi/8) * (0.265*bn + 1.194*bn*bn + 5.372*math.Pow(bn, 22))
	m.trim = math.Tanh(math.Pi / (2 * m.s))
	// Absorption per fiber radius of unit concentrations of the pigments (d'Eon et al. 2011).
	m.pigmented = melanin > 0 || pheomelanin > 0
	eu, ph := [3]float64{0.419, 0.697, 1.37}, [3]float64{0.187, 0.4, 1.05}
	for i := range m.pigment {
		m.pigment[i] = melanin*eu[i] + pheomelanin*ph[i]
	}
	// Chiang et al. 2016, equation 9: the logarithm of thick hair's color over the root of the absorption that causes it.
	m.colorScale = 1 / (5.969 - 0.215*bn + 2.532*bn*bn - 10.73*bn*bn*bn + 5.574*math.Pow(bn, 4) + 0.245*math.Pow(bn, 5))
	return m, nil
}

// absorption returns the absorption per fiber radius of a fiber that colors thick hair c.
func (m *hairModel) absorption(c math3d.Vec3) [3]float64 {
	if m.pigmented {
		return m.pigment
	}
	var out [3]float64
	for i, x := range [3]float32{c.X, c.Y, c.Z} {
		q := math.Log(min(max(float64(x), 1e-5), 1)) * m.colorScale
		out[i] = q * q
	}
	return out
}

// hairBSDF is the scattering of a fiber toward one viewer at one offset across its width. Directions are given by the sine of their inclination to the plane across the fiber, positive toward the tip, and their angle about it from the viewer's.
type hairBSDF struct {
	m *hairModel
	// h is the offset across the fiber, gammaO its angle on the surface and gammaT the refracted one.
	h, gammaO, gammaT float64
	// sinOp and cosOp are of the viewer's inclination as each lobe's tilt turns it.
	sinOp, cosOp [hairLobes]float64
	// ap is the share of light each lobe carries per channel, and pick the probability of sampling it.
	ap   [hairLobes][3]float64
	pick [hairLobes]float64
}

// newHairBSDF returns the scattering of a fiber with absorption sigma toward a viewer at inclination sine sinO, seen at offset h in [-1, 1] across it.
func newHairBSDF(m *hairModel, sigma [3]float64, sinO, h float64) hairBSDF {
	sinO, h = min(max(sinO, -1), 1), min(max(h, -1), 1)
	cosO := math.Sqrt(1 - sinO*sinO)
	b := hairBSDF{m: m, h: h, gammaO: math.Asin(h)}
	// The scales lean so that the surface normal turns toward the root: the primary reflection moves that way by twice the tilt, while entering, leaving and the inner reflections turn the other two lobes back past it.
	turn := func(p, k int, sign float64) {
		s, c := sign*m.sinTilt[k], m.cosTilt[k]
		b.sinOp[p], b.cosOp[p] = sinO*c+cosO*s, math.Abs(cosO*c-sinO*s)
	}
	turn(0, 1, 1)
	turn(1, 0, -1)
	turn(2, 2, -1)
	b.sinOp[3], b.cosOp[3] = sinO, cosO

	sinT := sinO / m.eta
	cosT := math.Sqrt(max(1-sinT*sinT, 0))
	// The refraction as seen across the fiber follows the modified index sqrt(eta^2 - sinO^2) / cosO.
	sinGammaT := 0.0
	if e := math.Sqrt(max(m.eta*m.eta-sinO*sinO, 0)); e > 0 {
		sinGammaT = min(max(h*cosO/e, -1), 1)
	}
	b.gammaT = math.Asin(sinGammaT)
	cosGammaT := math.Sqrt(1 - sinGammaT*sinGammaT)
	f := float64(fresnelDielectric(float32(cosO*math.Sqrt(1-h*h)), float32(m.eta)))
	var total float64
	for i := range 3 {
		tr := 1.0
		if sigma[i] > 0 {
			tr = math.Exp(-sigma[i] * 2 * cosGammaT / max(cosT, 1e-6))
		}
		b.ap[0][i] = f
		b.ap[1][i] = (1 - f) * (1 - f) * tr
		b.ap[2][i] = b.ap[1][i] * tr * f
		if left := 1 - tr*f; left > 0 {
			b.ap[3][i] = b.ap[2][i] * tr * f / left
		}
	}
	for p := range b.ap {
		b.pick[p] = 0.2126*b.ap[p][0] + 0.7152*b.ap[p][1] + 0.0722*b.ap[p][2]
		total += b.pick[p]
	}
	for p := range b.pick {
		if total > 0 {
			b.pick[p] /= total
		} else {
			b.pick[p] = 1.0 / hairLobes
		}
	}
	return b
}

// exitAngle returns the angle around the fiber at which light leaves in the middle of lobe p.
func (b *hairBSDF) exitAngle(p int) float64 {
	return float64(2*p)*b.gammaT - 2*b.gammaO + float64(p)*math.Pi
}

// eval returns the BSDF times the cosine of the light's inclination toward direction (sinI, phi) for each channel, and the density per solid angle with which sample draws it.
func (b *hairBSDF) eval(sinI, phi float64) (f math3d.Vec3, pdf float32) {
	sinI = min(max(sinI, -1), 1)
	cosI := math.Sqrt(1 - sinI*sinI)
	var sum [3]float64
	var density float64
	for p := range b.ap {
		w := hairLongitudinal(sinI, cosI, b.sinOp[p], b.cosOp[p], b.m.v[p])
		if p < 3 {
			w *= b.m.azimuthal(math.Remainder(phi-b.exitAngle(p), 2*math.Pi))
		} else {
			w /= 2 * math.Pi
		}
		for i := range sum {
			sum[i] += w * b.ap[p][i]
		}
		density += w * b.pick[p]
	}
	return math3d.Vec3{X: float32(sum[0]), Y: float32(sum[1]), Z: float32(sum[2])}, float32(density)
}

// sample draws a direction from the lobes in proportion to the light they carry: u picks the lobe, u1 and u2 the inclination and u3 the angle around the fiber, each in [0, 1).
func (b *hairBSDF) sample(u, u1, u2, u3 float32) (sinI, phi float64) {
	p, rest := 0, float64(u)
	for p < hairLobes-1 && rest >= b.pick[p] {
		rest -= b.pick[p]
		p++
	}
	// A von Mises-Fisher distribution about the lobe's direction, whose marginal over a circle is hairLongitudinal.
	v := b.m.v[p]
	x := 1 - float64(u1)
	c := min(max(1+v*math.Log(x+(1-x)*math.Exp(-2/v)), -1), 1)
	sinI = -c*b.sinOp[p] + math.Sqrt(1-c*c)*math.Cos(2*math.Pi*float64(u2))*b.cosOp[p]
	if p == 3 {
		return sinI, 2 * math.Pi * float64(u3)
	}
	// Invert the logistic distribution between half a turn either way.
	s := b.m.s
	lo := 1 / (1 + math.Exp(math.Pi/s))
	d := math.Pi
	if q := lo + float64(u3)*b.m.trim; q > 0 && q < 1 {
		d = min(max(-s*math.Log(1/q-1), -math.Pi), math.Pi)
	} else if q <= 0 {
		d = -math.Pi
	}
	return sinI, b.exitAngle(p) + d
}

// azimuthal is the logistic distribution of scale s cut off half a turn from its center, at x in [-pi, pi].
func (m *hairModel) azimuthal(x float64) float64 {
	e := math.Exp(-math.Abs(x) / m.s)
	return e / (m.s * (1 + e) * (1 + e) * m.trim)
}

// hairLongitudinal is the energy-conserving longitudinal distribution of d'Eon et al. 2011 with variance v, which integrates to 1 over the sine of the light's inclination: csch(1/v) / (2v) exp(-sinI sinO / v) I0(cosI cosO / v), written so that nothing overflows for small v.
func hairLongitudinal(sinI, cosI, sinO, cosO, v float64) float64 {
	return math.Exp(logBesselI0(cosI*cosO/v)-(sinI*sinO+1)/v) / (v * -math.Expm1(-2/v))
}

// logBesselI0 returns the logarithm of the modified Bessel function of the first kind and order 0 at x >= 0.
func logBesselI0(x float64) float64 {
	if x > 20 {
		// The asymptotic series, good to about 1e-6 here.
		y := 1 / (8 * x)
		return x - 0.5*math.Log(2*math.Pi*x) + math.Log1p(y*(1+y*(9.0/2+y*(225.0/6+y*11025.0/24))))
	}
	q, term, sum := x*x/4, 1.0, 1.0
	for k := 1.0; term > 1e-16*sum; k++ {
		term *= q / (k * k)
		sum += term
	}
	return math.Log(sum)
}
