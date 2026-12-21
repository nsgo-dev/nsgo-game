package postfx

import (
	"image"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestPipelineSlotIDsReusedAcrossResizesAndSkippedForSinglePass(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 16, 12))
	src := core.ImageSource{Pixels: frame, Size: core.Size{Width: 16, Height: 12}, Version: 1}

	// Single-pass scale == 1 pipeline must not allocate offscreen slotIDs.
	single := MustCompilePipeline(FlashEffect())
	defer single.Dispose()
	single.Draw(&core.Drawing{}, src, core.Bounds{Size: core.Size{Width: 16, Height: 12}}, nil, nil)
	single.Draw(&core.Drawing{}, src, core.Bounds{Size: core.Size{Width: 32, Height: 24}}, nil, nil)
	if len(single.slotIDs) != 0 {
		t.Fatalf("single-pass scale==1 pipeline allocated %d slotIDs, want 0", len(single.slotIDs))
	}

	// Multi-pass pipeline must retain the exact same slotIDs across resizes (no offscreenCache ID leak).
	e0 := FlashEffect()
	e1 := VignetteEffect()
	e1.Barrier = true
	multi := MustCompilePipeline(e0, e1)
	defer multi.Dispose()
	if !multi.HasShaders() {
		return
	}
	multi.Draw(&core.Drawing{}, src, core.Bounds{Size: core.Size{Width: 16, Height: 12}}, nil, nil)
	idsBefore := slices.Clone(multi.slotIDs)
	verBefore := multi.version
	if len(idsBefore) != 2 || idsBefore[0] == 0 || idsBefore[1] == 0 || idsBefore[0] == idsBefore[1] {
		t.Fatalf("initial slotIDs = %v, want 2 distinct non-zero IDs", idsBefore)
	}
	multi.Draw(&core.Drawing{}, src, core.Bounds{Size: core.Size{Width: 32, Height: 24}}, nil, nil)
	if multi.ResizeCount() != 1 {
		t.Fatalf("ResizeCount = %d, want 1", multi.ResizeCount())
	}
	if !slices.Equal(multi.slotIDs, idsBefore) {
		t.Fatalf("slotIDs changed on resize: before=%v after=%v (would leak old IDs in offscreenCache)", idsBefore, multi.slotIDs)
	}
	if multi.version <= verBefore {
		t.Fatalf("version did not advance on resize: before=%d after=%d", verBefore, multi.version)
	}
}
