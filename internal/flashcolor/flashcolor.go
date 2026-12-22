// Package flashcolor implements WCAG 2.3.1 / XAG 118 saturated-red flash
// desaturation shared by full-screen flashes, sprite flashes, and particle
// emitters.
package flashcolor

import "math"

// DesaturateRed returns c, or the gray of c's relative luminance when c is a saturated red (R/(R+G+B) >= 0.8), preserving its alpha byte. C is a color type that packs RGBA8888 in its low 32 bits (R<<24 | G<<16 | B<<8 | A): a uint32 color, or NSGo's 64-bit core.Color, whose high 32 bits mark a semantic or deferred color that is returned unchanged because its channels are only known once a scope resolves it.
func DesaturateRed[C ~uint32 | ~uint64](c C) C {
	if uint64(c)>>32 != 0 {
		return c
	}
	u := uint32(c)
	r8 := u >> 24 & 0xff
	g8 := u >> 16 & 0xff
	b8 := u >> 8 & 0xff
	// R/(R+G+B) >= 0.8 is equivalent to R >= 4*(G+B) for non-zero R.
	if r8 == 0 || r8 < 4*(g8+b8) {
		return c
	}
	y := 0.2126*srgbToLinear(float64(r8)/255) + 0.7152*srgbToLinear(float64(g8)/255) + 0.0722*srgbToLinear(float64(b8)/255)
	var s float64
	if y <= 0.0031308 {
		s = y * 12.92
	} else {
		s = 1.055*math.Pow(y, 1/2.4) - 0.055
	}
	v := uint32(math.Round(s * 255))
	return C(v<<24|v<<16|v<<8) | (c & 0xff)
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}
