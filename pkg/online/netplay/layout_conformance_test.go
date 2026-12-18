package netplay_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestLayoutFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*netplay.LayoutDocument]{
		Decode: netplay.ParseLayoutYAML,
		Encode: netplay.EncodeLayoutYAML,
		Files:  []string{"testdata/*.layout.yaml"},
		Doc:    "online/netplay#layout",
	})
}
