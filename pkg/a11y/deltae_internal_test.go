package a11y

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// sharmaPairs is Table 1 of Sharma, Wu and Dalal, "The CIEDE2000 Color-Difference Formula: Implementation Notes, Supplementary Test Data, and Mathematical Observations" (Color Research & Application 30(1), 2005): CIELAB pairs and their published ΔE00, chosen to exercise the hue-angle, mean-hue and zero-chroma branches that common implementations get wrong.
var sharmaPairs = []struct {
	x, y lab
	want float64
}{
	{lab{50.0000, 2.6772, -79.7751}, lab{50.0000, 0.0000, -82.7485}, 2.0425},
	{lab{50.0000, 3.1571, -77.2803}, lab{50.0000, 0.0000, -82.7485}, 2.8615},
	{lab{50.0000, 2.8361, -74.0200}, lab{50.0000, 0.0000, -82.7485}, 3.4412},
	{lab{50.0000, -1.3802, -84.2814}, lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{lab{50.0000, -1.1848, -84.8006}, lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{lab{50.0000, -0.9009, -85.5211}, lab{50.0000, 0.0000, -82.7485}, 1.0000},
	{lab{50.0000, 0.0000, 0.0000}, lab{50.0000, -1.0000, 2.0000}, 2.3669},
	{lab{50.0000, -1.0000, 2.0000}, lab{50.0000, 0.0000, 0.0000}, 2.3669},
	{lab{50.0000, 2.4900, -0.0010}, lab{50.0000, -2.4900, 0.0009}, 7.1792},
	{lab{50.0000, 2.4900, -0.0010}, lab{50.0000, -2.4900, 0.0010}, 7.1792},
	{lab{50.0000, 2.4900, -0.0010}, lab{50.0000, -2.4900, 0.0011}, 7.2195},
	{lab{50.0000, 2.4900, -0.0010}, lab{50.0000, -2.4900, 0.0012}, 7.2195},
	{lab{50.0000, -0.0010, 2.4900}, lab{50.0000, 0.0009, -2.4900}, 4.8045},
	{lab{50.0000, -0.0010, 2.4900}, lab{50.0000, 0.0010, -2.4900}, 4.8045},
	{lab{50.0000, -0.0010, 2.4900}, lab{50.0000, 0.0011, -2.4900}, 4.7461},
	{lab{50.0000, 2.5000, 0.0000}, lab{50.0000, 0.0000, -2.5000}, 4.3065},
	{lab{50.0000, 2.5000, 0.0000}, lab{73.0000, 25.0000, -18.0000}, 27.1492},
	{lab{50.0000, 2.5000, 0.0000}, lab{61.0000, -5.0000, 29.0000}, 22.8977},
	{lab{50.0000, 2.5000, 0.0000}, lab{56.0000, -27.0000, -3.0000}, 31.9030},
	{lab{50.0000, 2.5000, 0.0000}, lab{58.0000, 24.0000, 15.0000}, 19.4535},
	{lab{50.0000, 2.5000, 0.0000}, lab{50.0000, 3.1736, 0.5854}, 1.0000},
	{lab{50.0000, 2.5000, 0.0000}, lab{50.0000, 3.2972, 0.0000}, 1.0000},
	{lab{50.0000, 2.5000, 0.0000}, lab{50.0000, 1.8634, 0.5757}, 1.0000},
	{lab{50.0000, 2.5000, 0.0000}, lab{50.0000, 3.2592, 0.3350}, 1.0000},
	{lab{60.2574, -34.0099, 36.2677}, lab{60.4626, -34.1751, 39.4387}, 1.2644},
	{lab{63.0109, -31.0961, -5.8663}, lab{62.8187, -29.7946, -4.0864}, 1.2630},
	{lab{61.2901, 3.7196, -5.3901}, lab{61.4292, 2.2480, -4.9620}, 1.8731},
	{lab{35.0831, -44.1164, 3.7933}, lab{35.0232, -40.0716, 1.5901}, 1.8645},
	{lab{22.7233, 20.0904, -46.6940}, lab{23.0331, 14.9730, -42.5619}, 2.0373},
	{lab{36.4612, 47.8580, 18.3852}, lab{36.2715, 50.5065, 21.2231}, 1.4146},
	{lab{90.8027, -2.0831, 1.4410}, lab{91.1528, -1.6435, 0.0447}, 1.4441},
	{lab{90.9257, -0.5406, -0.9208}, lab{88.6381, -0.8985, -0.7239}, 1.5381},
	{lab{6.7747, -0.2908, -2.4247}, lab{5.8714, -0.0985, -2.2286}, 0.6377},
	{lab{2.0776, 0.0795, -1.1350}, lab{0.9033, -0.0636, -0.5514}, 0.9082},
}

func TestCIEDE2000MatchesSharmaReferenceData(t *testing.T) {
	if len(sharmaPairs) != 34 {
		t.Fatalf("reference table has %d pairs, want 34", len(sharmaPairs))
	}
	for i, p := range sharmaPairs {
		// The published values are rounded to four decimals, so a correct implementation is within half a unit of the last place.
		if got := ciede2000(p.x, p.y); !(math.Abs(got-p.want) <= 1e-4) {
			t.Errorf("pair %d: ciede2000(%v, %v) = %.6f, want %.4f", i+1, p.x, p.y, got, p.want)
		}
		if got := ciede2000(p.y, p.x); !(math.Abs(got-p.want) <= 1e-4) {
			t.Errorf("pair %d swapped: ciede2000(%v, %v) = %.6f, want %.4f", i+1, p.y, p.x, got, p.want)
		}
	}
}

func TestToLabMatchesD65Reference(t *testing.T) {
	cases := []struct {
		c    core.Color
		want lab
	}{
		{core.RGB(0xFFFFFF), lab{100, 0, 0}},
		{core.RGB(0x000000), lab{0, 0, 0}},
		{core.RGB(0x808080), lab{53.5850, 0, 0}},
		{core.RGB(0xFF0000), lab{53.2408, 80.0925, 67.2032}},
		{core.RGB(0x00FF00), lab{87.7347, -86.1827, 83.1793}},
		{core.RGB(0x0000FF), lab{32.2970, 79.1875, -107.8602}},
	}
	for _, tc := range cases {
		got := toLab(tc.c)
		if !(math.Abs(got.l-tc.want.l) <= 2e-3) || !(math.Abs(got.a-tc.want.a) <= 2e-3) || !(math.Abs(got.b-tc.want.b) <= 2e-3) {
			t.Errorf("toLab(%#08x) = %+v, want %+v", uint32(tc.c), got, tc.want)
		}
	}
}
