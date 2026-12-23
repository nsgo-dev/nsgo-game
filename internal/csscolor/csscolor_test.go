package csscolor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

func TestParseConcrete(t *testing.T) {
	for in, want := range map[string]uint32{
		"#ff8000":                           0xff8000ff,
		"red":                               0xff0000ff,
		"transparent":                       0,
		"rgb(0 0 255)":                      0x0000ffff,
		"color-mix(in srgb, red 50%, blue)": 0,
	} {
		c, err := csscolor.Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q) error = %v", in, err)
		}
		if c.IsDeferred() {
			t.Fatalf("Parse(%q) = deferred color", in)
		}
		if want != 0 && uint32(c) != want {
			t.Fatalf("Parse(%q) = %#08x, want %#08x", in, uint32(c), want)
		}
	}
}

func TestParseRefusesCurrentColor(t *testing.T) {
	for _, in := range []string{
		"currentColor",
		"currentcolor",
		"color-mix(in srgb, currentColor 50%, red)",
		"not-a-color",
	} {
		if c, err := csscolor.Parse(in); err == nil {
			t.Fatalf("Parse(%q) = %#x, nil; want an error", in, uint64(c))
		}
	}
}

func TestParseLinearRGB(t *testing.T) {
	got, err := csscolor.ParseLinearRGB("color(srgb-linear 0.8123 0.4417 0.1009)")
	if err != nil {
		t.Fatalf("ParseLinearRGB srgb-linear error = %v", err)
	}
	want := [3]float32{0.8123, 0.4417, 0.1009}
	if got != want {
		t.Fatalf("ParseLinearRGB srgb-linear = %v, want %v", got, want)
	}

	gotHDR, err := csscolor.ParseLinearRGB("  COLOR(SRGB-LINEAR 1.5 50% none / 0.8)  ")
	if err != nil {
		t.Fatalf("ParseLinearRGB HDR/percent/none error = %v", err)
	}
	if wantHDR := [3]float32{1.5, 0.5, 0}; gotHDR != wantHDR {
		t.Fatalf("ParseLinearRGB HDR = %v, want %v", gotHDR, wantHDR)
	}

	gotSci, err := csscolor.ParseLinearRGB("color(srgb-linear 1e-4 0.001 2.5e0)")
	if err != nil {
		t.Fatalf("ParseLinearRGB scientific/dark error = %v", err)
	}
	if wantSci := [3]float32{1e-4, 0.001, 2.5}; gotSci != wantSci {
		t.Fatalf("ParseLinearRGB scientific/dark = %v, want %v", gotSci, wantSci)
	}

	gotWhite, err := csscolor.ParseLinearRGB("#ffffff")
	if err != nil || gotWhite != [3]float32{1, 1, 1} {
		t.Fatalf("ParseLinearRGB(#ffffff) = %v, %v; want [1 1 1], nil", gotWhite, err)
	}

	for _, bad := range []string{
		"color(srgb-linear -0.1 0.5 0.5)",
		"color(srgb-linear NaN 0.5 0.5)",
		"color(srgb-linear Inf 0.5 0.5)",
		"color(srgb-linear 1e40 0.5 0.5)",
		"color(srgb-linear 1_0 0.5 0.5)",
		"color(srgb-linear 0x1p0 0.5 0.5)",
		"color(srgb-linear 0.5 0.5 0.5 / 0x1p0)",
		"color(srgb-linear 0.5 0.5 0.5 / 1_0)",
		"color (srgb-linear 0.5 0.5 0.5)",
		"color(srgb-linear 0.5 0.5)",
		"color(srgb-linear 0.5 0.5 0.5 0.5)",
		"color(srgb-linear 0.5 0.5 0.5 / )",
		"color(srgb-linear 0.5 0.5 0.5 / 1 / 1)",
		"color(display-p3 0.5 0.5 0.5)",
		"currentColor",
		"not-a-color",
	} {
		if v, err := csscolor.ParseLinearRGB(bad); err == nil {
			t.Fatalf("ParseLinearRGB(%q) = %v, nil; want error", bad, v)
		}
	}
}
