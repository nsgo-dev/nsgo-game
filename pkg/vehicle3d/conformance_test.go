package vehicle3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
)

func TestFormatConformance(t *testing.T) {
	t.Run("config", func(t *testing.T) {
		formattest.Run(t, formattest.Format[vehicle3d.Config]{
			Decode: vehicle3d.ParseConfig,
			Encode: vehicle3d.EncodeConfig,
			Files:  []string{"testdata/reference_car.yaml"},
			Doc:    "vehicle3d",
		})
	})
	t.Run("ghost", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*vehicle3d.Ghost]{
			Decode: vehicle3d.ParseGhost,
			Encode: vehicle3d.EncodeGhost,
			Files:  []string{"testdata/*.ghost.yaml"},
			Doc:    "vehicle3d#ghost",
		})
	})
	t.Run("track", func(t *testing.T) {
		formattest.Run(t, formattest.Format[*vehicle3d.Track]{
			Decode: vehicle3d.ParseTrack,
			Encode: vehicle3d.EncodeTrack,
			Files:  []string{"testdata/*.track.yaml"},
			Doc:    "vehicle3d#track",
		})
	})
}
