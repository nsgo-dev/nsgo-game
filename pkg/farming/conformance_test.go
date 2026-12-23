package farming_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/farming"
)

func TestCropsFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*farming.CropBook]{
		Decode:     farming.ParseCrops,
		Encode:     farming.EncodeCrops,
		Files:      []string{"testdata/crops/*.yaml"},
		MaxVersion: farming.CropsFormatVersion,
		Doc:        "farming",
	})
}
