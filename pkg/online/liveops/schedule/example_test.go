package schedule_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func ExampleLoad() {
	const raw = `version: 1
resets:
  - name: daily
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: weekly
    every: week
    on: monday
    at: "04:00"
    tz: Asia/Tokyo
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
`
	s, err := schedule.Load([]byte(raw))
	if err != nil {
		panic(err)
	}

	// Pass server time rather than the client device clock.
	now := time.Date(2026, 10, 26, 3, 30, 0, 0, time.FixedZone("JST", 9*3600))
	daily, err := s.Period("daily", now)
	if err != nil {
		panic(err)
	}
	fmt.Println("daily:", daily.ID, "next:", s.Next("daily", now).Format(time.RFC3339))
	for _, ev := range s.Active(now) {
		fmt.Println("active:", ev.ID)
	}
	// Output:
	// daily: 2026-10-25 next: 2026-10-26T04:00:00+09:00
	// active: halloween-2026
}
