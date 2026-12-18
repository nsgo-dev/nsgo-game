package spawn_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*spawn.Document]{
		Decode: spawn.Parse,
		Encode: func(d *spawn.Document) ([]byte, error) { return d.Encode() },
		Files:  []string{"testdata/schedule.yaml"},
		Doc:    "spawn",
	})
}
