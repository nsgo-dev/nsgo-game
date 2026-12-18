package console_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*console.Config]{
		Decode: console.Parse,
		Encode: (*console.Config).Marshal,
		Files:  []string{"testdata/console.yaml"},
		Doc:    "online/admin/console",
	})
}
