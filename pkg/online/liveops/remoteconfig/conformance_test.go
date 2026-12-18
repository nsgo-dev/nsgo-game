package remoteconfig_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*remoteconfig.Document]{
		Decode: remoteconfig.Parse,
		Encode: remoteconfig.Marshal,
		Files:  []string{"testdata/remoteconfig.yaml"},
		Doc:    "online/liveops/remoteconfig",
	})
}
