package launcher_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
)

func TestConfigFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*launcher.Config]{
		Decode: launcher.ParseConfig,
		Encode: launcher.MarshalConfig,
		Files:  []string{"testdata/launcher.yaml"},
		Doc:    "launcher",
	})
}
