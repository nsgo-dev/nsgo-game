package match3_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/match3"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[match3.Level]{
		Decode: match3.ParseLevel,
		Encode: match3.EncodeLevel,
		Files:  []string{"testdata/*.yaml"},
		Doc:    "match3",
	})
}
