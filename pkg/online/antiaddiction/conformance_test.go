package antiaddiction_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
)

func TestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*antiaddiction.Calendar]{
		Decode: antiaddiction.ParseCalendar,
		Encode: (*antiaddiction.Calendar).Marshal,
		Files:  []string{"testdata/calendar.yaml"},
		Doc:    "online/antiaddiction",
	})
}
