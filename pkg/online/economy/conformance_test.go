package economy_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[economy.Config]{
		Decode: economy.ParseConfig,
		Encode: economy.Config.Marshal,
		Files:  []string{"testdata/economy.yaml"},
		Doc:    "online/economy",
	})
}
