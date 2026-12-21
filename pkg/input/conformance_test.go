package input_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

func TestTouchLayoutFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[input.TouchLayout]{
		Decode: input.ParseTouchLayout,
		Encode: input.EncodeTouchLayout,
		Files:  []string{"testdata/*.touch.yaml"},
		Doc:    "input#touch",
	})
}

func TestGlyphSetFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*input.GlyphSet]{
		Decode: input.ParseGlyphSet,
		Encode: input.EncodeGlyphSet,
		Files:  []string{"testdata/*.glyphs.yaml"},
		Doc:    "input#glyphs",
	})
}

func TestRumblePatternFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[[]input.RumbleStep]{
		Decode: input.ParseRumblePattern,
		Encode: input.EncodeRumblePattern,
		Files:  []string{"testdata/*.rumble.yaml"},
		Doc:    "input#rumble",
	})
}
