package modtest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[modtest.Suite]{
		Decode: modtest.ParseSuite,
		Encode: modtest.EncodeSuite,
		Files:  []string{"testdata/boss-rush.test.yaml"},
		Doc:    "modding/modtest",
	})
}
