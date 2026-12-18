package loot_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*loot.Document]{
		Decode: loot.Parse,
		Encode: loot.Encode,
		Files:  []string{"testdata/chest.yaml"},
		Doc:    "loot",
	})
}

func TestPoolFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*loot.Pool]{
		Decode: loot.ParsePool,
		Encode: loot.EncodePool,
		Files:  []string{"testdata/pool.yaml", "testdata/shop.yaml"},
		Doc:    "loot#pool",
	})
}
