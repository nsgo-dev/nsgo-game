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
