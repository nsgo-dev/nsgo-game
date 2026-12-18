package dlc_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/dlc"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*dlc.Definition]{
		Decode: dlc.ParseDefinition,
		Encode: dlc.EncodeDefinition,
		Files:  []string{"testdata/*.pack.yaml"},
		Doc:    "tooling/dlc",
	})
}
