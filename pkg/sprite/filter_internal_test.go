package sprite

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

func TestFilterStackOffscreenSlotIDReuseAndDisjointNamespace(t *testing.T) {
	fs := NewFilterStack(
		&DropShadowFilter{OffsetX: 3, OffsetY: 3, Blur: 2, Alpha: 0.8},
		&ColorMatrixFilter{Matrix: Grayscale()},
		&GlowFilter{Radius: 2, Color: core.RGB(0x00ffff), Intensity: 1.0},
	)

	var d core.Drawing
	drawBox := func(off *core.Drawing) {
		off.SetFillColor(core.RGB(0xff4040)).FillRect(0, 0, 16, 16)
	}

	// Initial draw at 16x16.
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 16, H: 16}, drawBox)
	capID1 := fs.captureID
	if capID1 == 0 {
		t.Fatal("captureID was not allocated")
	}
	if len(fs.passIDs) != 2 {
		t.Fatalf("len(passIDs) = %d, want 2 for 3 active filters", len(fs.passIDs))
	}
	pass0, pass1 := fs.passIDs[0], fs.passIDs[1]
	if capID1 == pass0 || capID1 == pass1 || pass0 == pass1 {
		t.Fatalf("offscreen slot IDs collide: capture=%#x pass0=%#x pass1=%#x", capID1, pass0, pass1)
	}
	for _, id := range []uint64{capID1, pass0, pass1} {
		// Strictly inside 1<<60 namespace, disjoint from postfx (1<<61) and lights2d/scene (1<<62).
		if id&(1<<60) == 0 || id&(1<<61) != 0 || id&(1<<62) != 0 {
			t.Fatalf("offscreen ID %#x outside spriteFilterOffscreenIDBase (1<<60)", id)
		}
	}

	// Resize to 48x32: ResizeCount increments, ALL offscreen slot IDs MUST be reused in place!
	d.Reset()
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 48, H: 32}, drawBox)
	if fs.ResizeCount() != 1 {
		t.Fatalf("ResizeCount = %d, want 1", fs.ResizeCount())
	}
	if fs.captureID != capID1 || fs.passIDs[0] != pass0 || fs.passIDs[1] != pass1 {
		t.Fatalf("offscreen slot IDs leaked/changed across resize: got (%#x,%#x,%#x), want (%#x,%#x,%#x)",
			fs.captureID, fs.passIDs[0], fs.passIDs[1], capID1, pass0, pass1)
	}

	// Resize again to 24x24: ResizeCount == 2, still exact same slot IDs.
	d.Reset()
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 24, H: 24}, drawBox)
	if fs.ResizeCount() != 2 {
		t.Fatalf("ResizeCount = %d, want 2", fs.ResizeCount())
	}
	if fs.captureID != capID1 || fs.passIDs[0] != pass0 || fs.passIDs[1] != pass1 {
		t.Fatal("offscreen slot IDs changed on second resize")
	}

	// Dispose clears IDs cleanly.
	fs.Dispose()
	if !fs.Disposed() || fs.captureID != 0 || fs.passIDs != nil {
		t.Fatalf("Dispose did not release offscreen slot metadata: disposed=%v capID=%#x passIDs=%v", fs.disposed, fs.captureID, fs.passIDs)
	}
}
