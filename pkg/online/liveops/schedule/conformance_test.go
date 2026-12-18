package schedule_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*schedule.Schedule]{
		Decode: schedule.Load,
		Encode: (*schedule.Schedule).Marshal,
		Files:  []string{"testdata/schedule.yaml"},
		Doc:    "online/liveops/schedule",
	})
}
