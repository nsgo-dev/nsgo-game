package a11y

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// sharmaPairs is Table 1 of Sharma, Wu and Dalal, "The CIEDE2000 Color-Difference Formula: Implementation Notes, Supplementary Test Data, and Mathematical Observations" (Color Research & Application 30(1), 2005): CIELAB pairs and their published ΔE00, chosen to exercise the hue-angle, mean-hue and zero-chroma branches that common implementations get wrong.
var sharmaPairs = []struct {
	x, y Lab
	want float64
}{
	{Lab{50.0000, 2.6772, -79.7751}, Lab{50.0000, 0.0000, -82.7485}, 2.0425},
	{Lab{50.0000, 3.1571, -77.2803}, Lab{50.0000, 0.0000, -82.7485}, 2.8615},
	{Lab{50.0000, 2.8361, -74.0200}, Lab{50.0000, 0.0000, -82.7485}, 3.4412},
	{Lab{50.0000, -1.3802, -84.2814}, Lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{Lab{50.0000, -1.1848, -84.8006}, Lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{Lab{50.0000, -0.9009, -85.5211}, Lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{Lab{50.0000, 0.0000, 0.0000}, Lab{50.0000, -1.0000, 2.0000}, 2.3669},
	{Lab{50.0000, -1.0000, 2.0000}, Lab{50.0000, 0.0000, 0.0000}, 2.3669},
	{Lab{50.0000, 2.4900, -0.0010}, Lab{50.0000, -2.4900, 0.0009}, 7.1792},
	{Lab{50.0000, 2.4900, -0.0010}, Lab{50.0000, -2.4900, 0.0010}, 7.1792},
	{Lab{50.0000, 2.4900, -0.0010}, Lab{50.0000, -2.4900, 0.0011}, 7.2195},
	{Lab{50.0000, 2.4900, -0.0010}, Lab{50.0000, -2.4900, 0.0012}, 7.2195},
	{Lab{50.0000, -0.0010, 2.4900}, Lab{50.0000, 0.0009, -2.4900}, 4.8045},
	{Lab{50.0000, -0.0010, 2.4900}, Lab{50.0000, 0.0010, -2.4900}, 4.8045},
	{Lab{50.0000, -0.0010, 2.4900}, Lab{50.0000, 0.0011, -2.4900}, 4.7461},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{50.0000, 0.0000, -2.5000}, 4.3065},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{73.0000, 25.0000, -18.0000}, 27.1492},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{61.0000, -5.0000, 29.0000}, 22.8977},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{56.0000, -27.0000, -3.0000}, 31.9030},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{58.0000, 24.0000, 15.0000}, 19.4535},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{50.0000, 3.1736, 0.5854}, 1.0000},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{50.0000, 3.2972, 0.0000}, 1.0000},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{50.0000, 1.8634, 0.5757}, 1.0000},
	{Lab{50.0000, 2.5000, 0.0000}, Lab{50.0000, 3.2592, 0.3350}, 1.0000},
	{Lab{60.2574, -34.0099, 36.2677}, Lab{60.4626, -34.1751, 39.4387}, 1.2644},
	{Lab{63.0109, -31.0961, -5.8663}, Lab{62.8187, -29.7946, -4.0864}, 1.2630},
	{Lab{61.2901, 3.7196, -5.3901}, Lab{61.4292, 2.2480, -4.9620}, 1.8731},
	{Lab{35.0831, -44.1164, 3.7933}, Lab{35.0232, -40.0716, 1.5901}, 1.8645},
	{Lab{22.7233, 20.0904, -46.6940}, Lab{23.0331, 14.9730, -42.5619}, 2.0373},
	{Lab{36.4612, 47.8580, 18.3852}, Lab{36.2715, 50.5065, 21.2231}, 1.4146},
	{Lab{90.8027, -2.0831, 1.4410}, Lab{91.1528, -1.6435, 0.0447}, 1.4441},
	{Lab{90.9257, -0.5406, -0.9208}, Lab{88.6381, -0.8985, -0.7239}, 1.5381},
	{Lab{6.7747, -0.2908, -2.4247}, Lab{5.8714, -0.0985, -2.2286}, 0.6377},
	{Lab{2.0776, 0.0795, -1.1350}, Lab{0.9033, -0.0636, -0.5514}, 0.9082},
}

func TestCIEDE2000MatchesSharmaReferenceData(t *testing.T) {
	if len(sharmaPairs) != 34 {
		t.Fatalf("reference table has %d pairs, want 34", len(sharmaPairs))
	}
	for i, p := range sharmaPairs {
		// The published values are rounded to four decimals, so a correct implementation is within half a unit of the last place.
		if got := DeltaE2000Lab(p.x, p.y); !(math.Abs(got-p.want) <= 1e-4) {
			t.Errorf("pair %d: DeltaE2000Lab(%v, %v) = %.6f, want %.4f", i+1, p.x, p.y, got, p.want)
		}
		if got := DeltaE2000Lab(p.y, p.x); !(math.Abs(got-p.want) <= 1e-4) {
			t.Errorf("pair %d swapped: DeltaE2000Lab(%v, %v) = %.6f, want %.4f", i+1, p.y, p.x, got, p.want)
		}
	}
}

func TestToLabMatchesD65Reference(t *testing.T) {
	cases := []struct {
		c    core.Color
		want Lab
	}{
		{core.RGB(0xFFFFFF), Lab{100, 0, 0}},
		{core.RGB(0x000000), Lab{0, 0, 0}},
		{core.RGB(0x808080), Lab{53.5850, 0, 0}},
		{core.RGB(0xFF0000), Lab{53.2408, 80.0925, 67.2032}},
		{core.RGB(0x00FF00), Lab{87.7347, -86.1827, 83.1793}},
		{core.RGB(0x0000FF), Lab{32.2970, 79.1875, -107.8602}},
	}
	for _, tc := range cases {
		got := ToLab(tc.c)
		if !(math.Abs(got.L-tc.want.L) <= 2e-3) || !(math.Abs(got.A-tc.want.A) <= 2e-3) || !(math.Abs(got.B-tc.want.B) <= 2e-3) {
			t.Errorf("ToLab(%#08x) = %+v, want %+v", uint32(tc.c), got, tc.want)
		}
	}
}

func TestDeltaE2000LabMatchesDeltaE2000(t *testing.T) {
	colors := []core.Color{core.RGB(0x000000), core.RGB(0xFFFFFF), core.RGB(0x336699), core.RGB(0xE69F00), core.RGB(0x0072B2)}
	for _, a := range colors {
		for _, b := range colors {
			if got, want := DeltaE2000Lab(ToLab(a), ToLab(b)), DeltaE2000(a, b); got != want {
				t.Errorf("DeltaE2000Lab of %#08x and %#08x = %v, want %v", uint32(a), uint32(b), got, want)
			}
		}
	}
}

func TestFromLabInvertsToLab(t *testing.T) {
	colors := []uint32{0xFF0000, 0x00FF00, 0x0000FF, 0xFFFF00, 0x00FFFF, 0xFF00FF, 0x336699, 0x010203}
	for v := range uint32(256) {
		colors = append(colors, v<<16|v<<8|v)
	}
	for _, rgb := range colors {
		c := core.RGB(rgb)
		if got, ok := FromLab(ToLab(c)); got != c || !ok {
			t.Errorf("FromLab(ToLab(%#08x)) = %#08x, %v, want it back in gamut", uint32(c), uint32(got), ok)
		}
	}
}

func TestFromLabReportsColorsOutsideSRGB(t *testing.T) {
	for _, l := range []Lab{{50, 120, 0}, {50, 0, -120}, {101, 0, 0}, {-1, 0, 0}, {math.NaN(), 0, 0}, {50, math.Inf(1), 0}} {
		c, ok := FromLab(l)
		if ok {
			t.Errorf("FromLab(%v) = %#08x in gamut, want outside", l, uint32(c))
		}
		if _, _, _, a := c.Components(); a != 1 {
			t.Errorf("FromLab(%v) has alpha %v, want 1", l, a)
		}
	}
}
