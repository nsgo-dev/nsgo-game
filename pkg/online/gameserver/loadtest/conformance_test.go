package loadtest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
)

func TestFormatConformance(t *testing.T) {
	t.Run("config", func(t *testing.T) {
		formattest.Run(t, formattest.Format[loadtest.Config]{
			Decode: loadtest.Load,
			Encode: func(c loadtest.Config) ([]byte, error) { return c.Marshal() },
			Files:  []string{"testdata/*.loadtest.yaml"},
			Doc:    "online/gameserver/loadtest",
		})
	})
	t.Run("report", func(t *testing.T) {
		formattest.Run(t, formattest.Format[loadtest.Report]{
			Decode: loadtest.ParseReport,
			Encode: func(r loadtest.Report) ([]byte, error) { return r.Marshal() },
			Files:  []string{"testdata/*.report.yaml"},
			Doc:    "online/gameserver/loadtest#report",
		})
	})
}
