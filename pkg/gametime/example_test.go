package gametime_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func ExampleClock() {
	// One in-game day lasts 24 real minutes, so one real second is one in-game minute.
	c := gametime.Clock{DayLength: 24 * time.Minute, DaysPerSeason: 28, Day: 1, Minute: 6 * 60}
	show := func() {
		now := c.Now()
		fmt.Printf("season %d day %d %02d:%02d\n", c.Season, now.Day, now.Hour, now.Minute)
	}
	show()

	// Ninety real seconds advance the clock by ninety in-game minutes.
	c.Step(90 * time.Second)
	show()

	// Sleeping skips to six o'clock on the next day, because six has already passed today.
	c.SkipTo(6)
	show()

	// Stepping 27 whole days rolls past day 28 into the next season.
	c.Step(27 * c.DayLength)
	show()
	// Output:
	// season 0 day 1 06:00
	// season 0 day 1 07:30
	// season 0 day 2 06:00
	// season 1 day 1 06:00
}

func ExampleNewClock() {
	cal, err := gametime.ParseCalendar([]byte(`version: 1
minutesPerHour: 60
hoursPerDay: 24
dayStartHour: 6
dayEndHour: 26
realPerGameMinute: 1s
seasons:
  - name: spring
    days: 28
  - name: summer
    days: 28
weekdays: [mon, tue, wed, thu, fri, sat, sun]
`))
	if err != nil {
		panic(err)
	}
	clk, err := gametime.NewClock(cal)
	if err != nil {
		panic(err)
	}
	_, _ = clk.At("08:00", func(d gametime.Date) {
		fmt.Println("shop opens:", d)
	})
	clk.Step(2 * time.Minute) // 2 real minutes = 120 game minutes -> 08:00
	fmt.Println("now:", clk.Now())
	// Output:
	// shop opens: Year 1 spring Day 1 mon 08:00
	// now: Year 1 spring Day 1 mon 08:00
}

func ExampleScheduleBook_Resolve() {
	book, err := gametime.ParseSchedules([]byte(`version: 1
actors:
  - actor: baker
    entries:
      - at: "08:00"
        days: [mon, tue, wed, thu, fri]
        place: bakery
        activity: open
      - at: "17:00"
        place: home
        activity: rest
`))
	if err != nil {
		panic(err)
	}
	entry, ok := book.Resolve("baker", gametime.Date{WeekdayName: "tue", Hour: 10, Minute: 30})
	fmt.Println(ok, entry.Place, entry.Activity)
	// Output:
	// true bakery open
}

func ExampleDayNight_SampleClock() {
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	clk.SkipTo(12)

	dn := gametime.DefaultDayNight()
	sample := dn.SampleClock(clk)

	var scene2d lights2d.Scene
	var sun render3d.DirectionalLight
	sample.Apply2D(&scene2d)
	sample.Apply3D(&sun)

	fmt.Printf("hour=%.0f intensity=%.2f valid3d=%v\n", sample.Hour, sun.Intensity, sun.Validate() == nil)
	// Output:
	// hour=12 intensity=1.35 valid3d=true
}

func ExampleClock_BindVars() {
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	vars, _ := flow.NewVars(gametime.AppendVarDecls(nil))
	unbind, _ := clk.BindVars(vars)
	defer unbind()

	clk.SkipTo(18)
	season, _ := vars.String(gametime.VarSeason)
	hour, _ := vars.Int(gametime.VarHour)
	fmt.Printf("season=%s hour=%d\n", season, hour)
	// Output:
	// season=spring hour=18
}
