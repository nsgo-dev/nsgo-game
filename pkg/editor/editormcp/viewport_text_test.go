package editormcp

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestRenderOverlayTextPNGGuardsNonFiniteAndHugeScale(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	basePNG := buf.Bytes()

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Non-finite positions and transforms must be skipped safely without panicking or hanging.
	bad := new(core.Drawing).SetFillColor(core.RGBA(0xFFFFFF, 1)).
		FillText("nan", nan, 10, core.Font{}).
		FillText("inf", inf, 10, core.Font{}).
		FillText("huge-pos", 1e20, 10, core.Font{}).
		Save().
		Scale(inf, 1).
		FillText("inf-scale", 4, 16, core.Font{}).
		Restore()
	if _, ok := renderOverlayTextPNG(basePNG, bad); ok {
		t.Fatal("expected non-finite / out-of-range text ops to be skipped")
	}

	// Extreme finite scale must be clamped to maxOverlayTextPixScale rather than overflowing or hanging.
	hugeScale := new(core.Drawing).SetFillColor(core.RGBA(0xFFFFFF, 1)).
		Scale(1e30, 1e30).
		FillText("A", 0, 0, core.Font{})
	if _, ok := renderOverlayTextPNG(basePNG, hugeScale); !ok {
		t.Fatal("expected clamped huge-scale text op at origin to render cleanly without overflow")
	}
}
