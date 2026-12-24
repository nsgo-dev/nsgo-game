package scenemodel

import (
	"math"
	"testing"
)

// TestLobeMapMipChainAveragesTintMaskInLinear checks that a tint mask layer's mips average its linear weights before sRGB encoding: a mask whose red alternates 0 and 1 per texel decodes to about 0.5 at mip 1, where averaging the encoded bytes would decode to about 0.22 and fade a thin region's tint at a distance.
func TestLobeMapMipChainAveragesTintMaskInLinear(t *testing.T) {
	decode := func(e uint8) float64 {
		c := float64(e) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	// A 2x2 layer: red 255, 0 / 0, 255; green 0; blue 255; alpha 255.
	pix := []byte{
		255, 0, 255, 255, 0, 0, 255, 255,
		0, 0, 255, 255, 255, 0, 255, 255,
	}
	chain := lobeMapMipChain(pix, 2, 2, 2, true)
	if len(chain) != 2 {
		t.Fatalf("len(chain) = %d, want 2", len(chain))
	}
	if got := chain[0].Pix[:8]; got[0] != 255 || got[4] != 0 || got[1] != 0 || got[2] != 255 {
		t.Errorf("mip 0 = %v, want 0 and 1 stored exactly", got)
	}
	m := chain[1].Pix
	if r := decode(m[0]); !(math.Abs(r-0.5) <= 0.01) {
		t.Errorf("mip 1 red byte %d decodes to %.3f, want 0.5", m[0], r)
	}
	if m[1] != 0 || m[2] != 255 || m[3] != 255 {
		t.Errorf("mip 1 green, blue, alpha = %d, %d, %d, want 0, 255, 255", m[1], m[2], m[3])
	}
	plain := lobeMapMipChain([]byte{
		255, 0, 0, 255, 0, 0, 0, 255,
		0, 0, 0, 255, 255, 0, 0, 255,
	}, 2, 2, 2, false)
	if r := plain[1].Pix[0]; r < 127 || r > 128 {
		t.Errorf("non-mask mip 1 red = %d, want the byte average 127 or 128", r)
	}
}
