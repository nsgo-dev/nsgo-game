package gametime_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
)

func TestScheduleResolveRoutinesAndShopHours(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "schedules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	book, err := gametime.ParseSchedules(raw)
	if err != nil {
		t.Fatalf("ParseSchedules: %v", err)
	}
	calRaw, err := os.ReadFile(filepath.Join("testdata", "calendar.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cal, err := gametime.ParseCalendar(calRaw)
	if err != nil {
		t.Fatalf("ParseCalendar: %v", err)
	}
	if err := book.ValidateWithCalendar(cal); err != nil {
		t.Fatalf("ValidateWithCalendar: %v", err)
	}

	// Weekday 08:30 -> baker is at bakery/open.
	entry, ok := book.Resolve("baker", gametime.Date{
		SeasonName:  "spring",
		Day:         1,
		WeekdayName: "mon",
		Hour:        8,
		Minute:      30,
	})
	if !ok || entry.Place != "bakery" || entry.Activity != "open" {
		t.Fatalf("mon 08:30 baker = (%+v, %v), want bakery/open", entry, ok)
	}

	// Summer Saturday 11:00 -> baker relaxes at beach.
	entry, ok = book.Resolve("baker", gametime.Date{
		SeasonName:  "summer",
		Day:         6,
		WeekdayName: "sat",
		Hour:        11,
		Minute:      0,
	})
	if !ok || entry.Place != "beach" || entry.Activity != "relax" {
		t.Fatalf("summer sat 11:00 baker = (%+v, %v), want beach/relax", entry, ok)
	}

	// Winter Saturday 11:00 -> summer beach entry doesn't match, stays at 06:00 home/wake.
	entry, ok = book.Resolve("baker", gametime.Date{
		SeasonName:  "winter",
		Day:         6,
		WeekdayName: "sat",
		Hour:        11,
		Minute:      0,
	})
	if !ok || entry.Place != "home" || entry.Activity != "wake" {
		t.Fatalf("winter sat 11:00 baker = (%+v, %v), want home/wake", entry, ok)
	}

	// General store: closed on Sunday (no matching entry).
	if _, ok := book.Resolve("general_store", gametime.Date{
		SeasonName:  "spring",
		Day:         7,
		WeekdayName: "sun",
		Hour:        12,
		Minute:      0,
	}); ok {
		t.Fatal("general_store should have no active entry on Sunday")
	}

	// General store: before 09:00 on Monday -> not yet open.
	if _, ok := book.Resolve("general_store", gametime.Date{
		SeasonName:  "spring",
		Day:         1,
		WeekdayName: "mon",
		Hour:        8,
		Minute:      59,
	}); ok {
		t.Fatal("general_store should not be active before 09:00")
	}

	// General store: 09:00..16:59 open, 17:00 closed.
	entry, ok = book.Resolve("general_store", gametime.Date{WeekdayName: "tue", Hour: 9, Minute: 0})
	if !ok || entry.Activity != "open" {
		t.Fatalf("tue 09:00 store = (%+v, %v), want open", entry, ok)
	}
	entry, ok = book.Resolve("general_store", gametime.Date{WeekdayName: "tue", Hour: 17, Minute: 0})
	if !ok || entry.Activity != "closed" {
		t.Fatalf("tue 17:00 store = (%+v, %v), want closed", entry, ok)
	}
}

func TestScheduleResolveClockExtendedDayPastMidnight(t *testing.T) {
	calRaw, err := os.ReadFile(filepath.Join("testdata", "calendar.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cal, err := gametime.ParseCalendar(calRaw)
	if err != nil {
		t.Fatal(err)
	}
	bookRaw, err := os.ReadFile(filepath.Join("testdata", "schedules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	book, err := gametime.ParseSchedules(bookRaw)
	if err != nil {
		t.Fatal(err)
	}

	clk, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}
	// Advance from 06:00 to 01:00 next morning (19 hours = 1140 game minutes).
	clk.Step(1140 * cal.RealPerGameMinute)
	now := clk.Now()
	if now.Day != 1 || now.Hour != 1 || now.Minute != 0 {
		t.Fatalf("Now = %+v, want Day 1 01:00", now)
	}
	// ResolveClock recognizes 01:00 as late night (25:00 in the 06:00..02:00 day), after 21:00 sleep.
	entry, ok := book.ResolveClock("baker", clk)
	if !ok || entry.Place != "home" || entry.Activity != "sleep" {
		t.Fatalf("ResolveClock at 01:00 = (%+v, %v), want home/sleep", entry, ok)
	}
}

func TestScheduleDayOfSeasonAndSpecificity(t *testing.T) {
	book, err := gametime.ParseSchedules([]byte(`version: 1
actors:
  - actor: mayor
    entries:
      - at: "10:00"
        place: town_hall
        activity: office
      - at: "10:00"
        days: ["15"]
        season: summer
        place: plaza
        activity: festival_speech
`))
	if err != nil {
		t.Fatal(err)
	}
	// On Summer Day 15 at 10:00, the more specific season+day entry wins.
	got, ok := book.Resolve("mayor", gametime.Date{SeasonName: "summer", Day: 15, Hour: 10, Minute: 0})
	if !ok || got.Place != "plaza" || got.Activity != "festival_speech" {
		t.Fatalf("summer day 15 = (%+v, %v), want plaza/festival_speech", got, ok)
	}
	// On Summer Day 14 at 10:00, generic office entry wins.
	got, ok = book.Resolve("mayor", gametime.Date{SeasonName: "summer", Day: 14, Hour: 10, Minute: 0})
	if !ok || got.Place != "town_hall" {
		t.Fatalf("summer day 14 = (%+v, %v), want town_hall", got, ok)
	}

	// ValidateWithCalendar catches unknown season and unknown weekday.
	cal := &gametime.Calendar{
		Version:           1,
		RealPerGameMinute: time.Second,
		Seasons:           []gametime.SeasonDef{{Name: "spring", Days: 28}},
		Weekdays:          []string{"mon", "tue"},
	}
	if err := book.ValidateWithCalendar(cal); err == nil {
		t.Fatal("expected ValidateWithCalendar to fail for unknown season summer")
	}
}

func TestScheduleRefusesNonCanonicalDayNumbers(t *testing.T) {
	cal := gametime.DefaultCalendar()
	for _, day := range []string{"01", "+1", "007", "0", "-3"} {
		src := []byte("version: 1\nactors:\n  - actor: mayor\n    entries:\n      - at: \"10:00\"\n        days: [\"" + day + "\"]\n        place: plaza\n")
		if _, err := gametime.ParseSchedules(src); err == nil {
			t.Errorf("ParseSchedules accepted day %q", day)
		}
		book := &gametime.ScheduleBook{Version: 1, Actors: []gametime.ActorSchedule{{
			Actor:   "mayor",
			Entries: []gametime.ScheduleEntry{{At: "10:00", Days: []string{day}, Place: "plaza"}},
		}}}
		if err := book.ValidateWithCalendar(cal); err == nil {
			t.Errorf("ValidateWithCalendar accepted day %q", day)
		}
	}
	book, err := gametime.ParseSchedules([]byte("version: 1\nactors:\n  - actor: mayor\n    entries:\n      - at: \"10:00\"\n        days: [\"1\"]\n        place: plaza\n"))
	if err != nil {
		t.Fatalf("ParseSchedules canonical day: %v", err)
	}
	if err := book.ValidateWithCalendar(cal); err != nil {
		t.Fatalf("ValidateWithCalendar canonical day: %v", err)
	}
	if got, ok := book.Resolve("mayor", gametime.Date{Day: 1, Hour: 10}); !ok || got.Place != "plaza" {
		t.Fatalf("day 1 = (%+v, %v), want plaza", got, ok)
	}
}
