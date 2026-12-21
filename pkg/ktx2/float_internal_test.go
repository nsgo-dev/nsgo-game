package ktx2

import (
	"math"
	"testing"
)

// TestHalfConversionRoundTripsEveryFiniteHalf checks that every finite binary16 value survives halfToFloat32 then float32ToHalf bit for bit.
func TestHalfConversionRoundTripsEveryFiniteHalf(t *testing.T) {
	for h := range 1 << 16 {
		bits := uint16(h)
		if bits&0x7C00 == 0x7C00 {
			continue // infinities and NaNs
		}
		f := halfToFloat32(bits)
		if got := float32ToHalf(f); got != bits {
			t.Fatalf("half %#04x -> %v -> %#04x", bits, f, got)
		}
	}
}

func TestFloat32ToHalfRoundsAndSaturates(t *testing.T) {
	for _, tc := range []struct {
		in   float32
		want uint16
	}{
		{1, 0x3C00},
		{-2, 0xC000},
		{0.1, 0x2E66},
		{65504, 0x7BFF},
		{65519, 0x7BFF},
		{1e9, 0x7BFF},
		{-1e9, 0xFBFF},
		{float32(math.Ldexp(1, -24)), 0x0001},
		{float32(math.Ldexp(1, -26)), 0x0000},
		{1 + float32(math.Ldexp(1, -11)), 0x3C00}, // a tie rounds to even
		{1 + 3*float32(math.Ldexp(1, -11)), 0x3C02},
	} {
		if got := float32ToHalf(tc.in); got != tc.want {
			t.Errorf("float32ToHalf(%v) = %#04x, want %#04x", tc.in, got, tc.want)
		}
	}
}
