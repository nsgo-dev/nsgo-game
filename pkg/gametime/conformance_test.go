package gametime_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
)

func TestCalendarFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*gametime.Calendar]{
		Decode:     gametime.ParseCalendar,
		Encode:     gametime.EncodeCalendar,
		Files:      []string{"testdata/calendar.yaml"},
		MaxVersion: gametime.CalendarFormatVersion,
		Doc:        "gametime",
	})
}

func TestSchedulesFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*gametime.ScheduleBook]{
		Decode:     gametime.ParseSchedules,
		Encode:     gametime.EncodeSchedules,
		Files:      []string{"testdata/schedules.yaml"},
		MaxVersion: gametime.ScheduleFormatVersion,
		Doc:        "gametime#schedules",
	})
}

func TestDayNightFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*gametime.DayNight]{
		Decode:     gametime.ParseDayNight,
		Encode:     gametime.EncodeDayNight,
		Files:      []string{"testdata/daynight*.yaml"},
		MaxVersion: gametime.DayNightFormatVersion,
		Doc:        "gametime#daynight",
	})
}
