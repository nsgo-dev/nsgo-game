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

// wideColor has the layout of NSGo's 64-bit core.Color: RGBA8888 in the low 32 bits, a semantic or deferred color expression in the high 32 bits.
type wideColor uint64

// The outputs were recorded from the 32-bit implementation before it accepted 64-bit colors; both widths must keep producing them.
func TestDesaturateRedOutputIsPinned(t *testing.T) {
	cases := []struct{ in, want uint32 }{
		{0xff000080, 0x7f7f7f80},
		{0xff0000ff, 0x7f7f7fff},
		{0xcc1010ff, 0x666666ff},
		{0x800000ff, 0x3c3c3cff},
		{0xff3300c0, 0x858585c0},
		{0xff1a1aff, 0x818181ff},
		{0x3c0000ff, 0x191919ff},
		{0xff4040ff, 0xff4040ff},
		{0x01000000, 0x00000000},
	}
	for _, c := range cases {
		if got := flashcolor.DesaturateRed(rgbaColor(c.in)); uint32(got) != c.want {
			t.Errorf("DesaturateRed(rgbaColor(%#08x)) = %#08x, want %#08x", c.in, uint32(got), c.want)
		}
		if got := flashcolor.DesaturateRed(wideColor(c.in)); got != wideColor(c.want) {
			t.Errorf("DesaturateRed(wideColor(%#08x)) = %#x, want %#08x", c.in, uint64(got), c.want)
		}
	}
}

func TestDesaturateRedLeavesDeferredColorsUnchanged(t *testing.T) {
	// The low 32 bits of a deferred color are not its channels, even when they read as a saturated red.
	for _, c := range []wideColor{1<<32 | 0xff0000ff, 0xdeadbeef<<32 | 0xff000080, 0xffffffff << 32} {
		if got := flashcolor.DesaturateRed(c); got != c {
			t.Errorf("DesaturateRed(%#x) = %#x, want unchanged", uint64(c), uint64(got))
		}
	}
}
