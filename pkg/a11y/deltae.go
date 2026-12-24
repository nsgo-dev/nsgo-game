package a11y

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// Linear sRGB to CIE XYZ (D65) matrix from IEC 61966-2-1.
const (
	xyzXR, xyzXG, xyzXB = 0.4124564, 0.3575761, 0.1804375
	xyzYR, xyzYG, xyzYB = 0.2126729, 0.7151522, 0.0721750
	xyzZR, xyzZG, xyzZB = 0.0193339, 0.1191920, 0.9503041
)

// The D65 reference white is the XYZ of sRGB white (each matrix row summed), so every neutral grey converts to a* = b* = 0 exactly rather than to a rounding-sized tint.
const (
	whiteX = xyzXR + xyzXG + xyzXB
	whiteY = xyzYR + xyzYG + xyzYB
	whiteZ = xyzZR + xyzZG + xyzZB
)

// Lab is a CIELAB color relative to sRGB's D65 white: L in [0, 100], A and B unbounded.
type Lab struct {
	L, A, B float64
}

// ToLab converts c's straight sRGB channels to CIELAB, ignoring alpha.
func ToLab(c core.Color) Lab {
	r, g, b, _ := c.Components()
	lr, lg, lb := SRGBToLinear(r), SRGBToLinear(g), SRGBToLinear(b)
	fx := labF((xyzXR*lr + xyzXG*lg + xyzXB*lb) / whiteX)
	fy := labF((xyzYR*lr + xyzYG*lg + xyzYB*lb) / whiteY)
	fz := labF((xyzZR*lr + xyzZG*lg + xyzZB*lb) / whiteZ)
	return Lab{L: 116*fy - 16, A: 500 * (fx - fy), B: 200 * (fy - fz)}
}

// The inverse of the sRGB to XYZ matrix, times xyzDet, as exact constant cofactors, so a round trip is not off by the rounding of a published inverse.
const (
	xyzDet = xyzXR*(xyzYG*xyzZB-xyzYB*xyzZG) - xyzXG*(xyzYR*xyzZB-xyzYB*xyzZR) + xyzXB*(xyzYR*xyzZG-xyzYG*xyzZR)

	rgbRX, rgbRY, rgbRZ = xyzYG*xyzZB - xyzYB*xyzZG, xyzXB*xyzZG - xyzXG*xyzZB, xyzXG*xyzYB - xyzXB*xyzYG
	rgbGX, rgbGY, rgbGZ = xyzYB*xyzZR - xyzYR*xyzZB, xyzXR*xyzZB - xyzXB*xyzZR, xyzXB*xyzYR - xyzXR*xyzYB
	rgbBX, rgbBY, rgbBZ = xyzYR*xyzZG - xyzYG*xyzZR, xyzXG*xyzZR - xyzXR*xyzZG, xyzXR*xyzYG - xyzXG*xyzYR
)

// FromLab converts l to an opaque sRGB color. It clips the channels of a color outside the sRGB gamut and then reports false; a channel within half an 8-bit step of the gamut counts as inside, since it rounds to a color in it.
func FromLab(l Lab) (core.Color, bool) {
	fy := (l.L + 16) / 116
	x := labFInverse(fy+l.A/500) * whiteX
	y := labFInverse(fy) * whiteY
	z := labFInverse(fy-l.B/200) * whiteZ
	inGamut := true
	channel := func(linear float64) float64 {
		const half = 0.5 / 255
		v := linearToSRGB(linear)
		if !(v >= -half && v <= 1+half) {
			inGamut = false
			if math.IsNaN(v) {
				return 0
			}
		}
		return clamp01(v)
	}
	r := channel((rgbRX*x + rgbRY*y + rgbRZ*z) / xyzDet)
	g := channel((rgbGX*x + rgbGY*y + rgbGZ*z) / xyzDet)
	b := channel((rgbBX*x + rgbBY*y + rgbBZ*z) / xyzDet)
	return packColor(r, g, b, 0xff), inGamut
}

// labF is the CIELAB companding function, linear below (6/29)^3 so it stays finite and invertible near black.
func labF(t float64) float64 {
	const delta = 6.0 / 29.0
	if t > delta*delta*delta {
		return math.Cbrt(t)
	}
	return t/(3*delta*delta) + 4.0/29.0
}

func labFInverse(f float64) float64 {
	const delta = 6.0 / 29.0
	if f > delta {
		return f * f * f
	}
	return 3 * delta * delta * (f - 4.0/29.0)
}

// DeltaE2000 returns the CIEDE2000 color difference between a and b (Sharma, Wu and
// Dalal 2005, with kL = kC = kH = 1), computed after converting their sRGB channels to
// CIELAB under the D65 white point and ignoring alpha. Unlike ColorDistance, equal
// values mean roughly equally visible differences across the gamut: about 1 is a just
// noticeable difference side by side, and small marks such as icons, map pins or rarity
// gems need a much larger difference to be told apart at a glance.
func DeltaE2000(a, b core.Color) float64 {
	return DeltaE2000Lab(ToLab(a), ToLab(b))
}

// DeltaE2000Lab is [DeltaE2000] for colors already in CIELAB, so a caller that compares many pairs converts each color once. It implements CIEDE2000 exactly as Sharma, Wu and Dalal (2005) specify it, including their notes on hue when a chroma is zero and on the mean hue across the 0/360 degree boundary.
func DeltaE2000Lab(x, y Lab) float64 {
	const pow25To7 = 6103515625.0 // 25^7

	c1 := math.Hypot(x.A, x.B)
	c2 := math.Hypot(y.A, y.B)
	cBar7 := math.Pow((c1+c2)/2, 7)
	g := 0.5 * (1 - math.Sqrt(cBar7/(cBar7+pow25To7)))

	a1p := (1 + g) * x.A
	a2p := (1 + g) * y.A
	c1p := math.Hypot(a1p, x.B)
	c2p := math.Hypot(a2p, y.B)
	h1p := hueDegrees(x.B, a1p)
	h2p := hueDegrees(y.B, a2p)

	dLp := y.L - x.L
	dCp := c2p - c1p
	chromaProduct := c1p * c2p

	var dhp float64
	if chromaProduct != 0 {
		dhp = h2p - h1p
		if dhp > 180 {
			dhp -= 360
		} else if dhp < -180 {
			dhp += 360
		}
	}
	dHp := 2 * math.Sqrt(chromaProduct) * math.Sin(degToRad(dhp/2))

	lBarP := (x.L + y.L) / 2
	cBarP := (c1p + c2p) / 2
	var hBarP float64
	switch {
	case chromaProduct == 0:
		hBarP = h1p + h2p
	case math.Abs(h1p-h2p) <= 180:
		hBarP = (h1p + h2p) / 2
	case h1p+h2p < 360:
		hBarP = (h1p + h2p + 360) / 2
	default:
		hBarP = (h1p + h2p - 360) / 2
	}

	t := 1 -
		0.17*math.Cos(degToRad(hBarP-30)) +
		0.24*math.Cos(degToRad(2*hBarP)) +
		0.32*math.Cos(degToRad(3*hBarP+6)) -
		0.20*math.Cos(degToRad(4*hBarP-63))
	dTheta := 30 * math.Exp(-((hBarP-275)/25)*((hBarP-275)/25))
	cBarP7 := math.Pow(cBarP, 7)
	rc := 2 * math.Sqrt(cBarP7/(cBarP7+pow25To7))
	lOff := (lBarP - 50) * (lBarP - 50)
	sl := 1 + 0.015*lOff/math.Sqrt(20+lOff)
	sc := 1 + 0.045*cBarP
	sh := 1 + 0.015*cBarP*t
	rt := -math.Sin(degToRad(2*dTheta)) * rc

	tl := dLp / sl
	tc := dCp / sc
	th := dHp / sh
	return math.Sqrt(tl*tl + tc*tc + th*th + rt*tc*th)
}

// hueDegrees returns atan2(b, a) in degrees in [0, 360), and 0 for the achromatic a = b = 0.
func hueDegrees(b, a float64) float64 {
	if a == 0 && b == 0 {
		return 0
	}
	h := math.Atan2(b, a) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return h
}

func degToRad(d float64) float64 {
	return d * math.Pi / 180
}
