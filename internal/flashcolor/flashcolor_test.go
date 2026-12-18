package flashcolor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/flashcolor"
)

type rgbaColor uint32

func TestDesaturateRed(t *testing.T) {
	// Pure red with alpha 0x80 must become neutral gray preserving alpha.
	got := flashcolor.DesaturateRed(rgbaColor(0xff000080))
	r := uint32(got>>24) & 0xff
	g := uint32(got>>16) & 0xff
	b := uint32(got>>8) & 0xff
	a := uint32(got) & 0xff
	if r != g || g != b {
		t.Fatalf("DesaturateRed(red) = %#08x (rgb %d,%d,%d), want gray", uint32(got), r, g, b)
	}
	if a != 0x80 {
		t.Fatalf("DesaturateRed(red) alpha = %#02x, want 0x80", a)
	}
	if r == 0 || r == 0xff {
		t.Fatalf("DesaturateRed(red) gray = %d, want relative luminance in (0, 255)", r)
	}

	// Non-red colors pass through unchanged.
	for _, c := range []uint32{0x000000ff, 0xffffffff, 0x00ff00ff, 0x0000ffff, 0xff8000ff} {
		if out := flashcolor.DesaturateRed(c); out != c {
			t.Fatalf("DesaturateRed(%#08x) = %#08x, want unchanged", c, out)
		}
	}
}
