package rhythm_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
)

func TestFormatConformance(t *testing.T) {
	t.Run("beatmap", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*rhythm.BeatMap]{
			Decode: rhythm.ParseBeatMap,
			Encode: rhythm.EncodeBeatMap,
			Files:  []string{"testdata/*.beatmap.yaml"},
			Doc:    "rhythm",
		})
	})
	t.Run("chart", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*rhythm.Chart]{
			Decode: rhythm.ParseChart,
			Encode: rhythm.EncodeChart,
			Files:  []string{"testdata/*.chart.yaml"},
			Doc:    "rhythm#chart",
		})
	})
	t.Run("calibrations", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*rhythm.Calibrations]{
			Decode: rhythm.ParseCalibrations,
			Encode: rhythm.EncodeCalibrations,
			Files:  []string{"testdata/calibrations.yaml"},
			Doc:    "rhythm#calibrations",
		})
	})
}
