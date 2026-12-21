package tilemap_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func TestPatternFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*tilemap.TilePattern]{
		Decode: tilemap.DecodePatternYAML,
		Encode: tilemap.EncodePatternYAML,
		Files:  []string{"testdata/sample.pattern.yaml"},
		Doc:    "tilemap#pattern",
	})
}
