package gametime_test

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
)

func TestCalendarLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nrealPerGameMinute: 10s\nextra: true\n")
		_, err := gametime.ParseCalendar(data)
		loaderrtest.Expect(t, err, "", 3)
		if !errors.Is(err, gametime.ErrInvalidCalendar) {
			t.Errorf("errors.Is(err, ErrInvalidCalendar) = false (err: %v)", err)
		}
	})

	t.Run("non-positive realPerGameMinute", func(t *testing.T) {
		data := []byte("version: 1\nrealPerGameMinute: 0s\n")
		_, err := gametime.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "realPerGameMinute")
		if !errors.Is(err, gametime.ErrInvalidCalendar) {
			t.Errorf("errors.Is(err, ErrInvalidCalendar) = false (err: %v)", err)
		}
	})

	t.Run("duplicate season name", func(t *testing.T) {
		data := []byte("version: 1\nrealPerGameMinute: 1s\nseasons:\n  - name: spring\n    days: 28\n  - name: spring\n    days: 28\n")
		_, err := gametime.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "seasons[1].name")
	})

	t.Run("invalid dayEndHour", func(t *testing.T) {
		data := []byte("version: 1\nhoursPerDay: 24\ndayStartHour: 6\ndayEndHour: 40\nrealPerGameMinute: 1s\n")
		_, err := gametime.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "dayEndHour")
	})

	t.Run("LoadCalendarFS names file on parse error", func(t *testing.T) {
		data := []byte("version: 1\nrealPerGameMinute: -5s\n")
		fsys := fstest.MapFS{"data/calendar.yaml": &fstest.MapFile{Data: data}}
		_, err := gametime.LoadCalendarFS(fsys, "data/calendar.yaml")
		loaderrtest.ExpectField(t, err, "data/calendar.yaml", data, "realPerGameMinute")
	})

	t.Run("LoadCalendarFS names file on missing file", func(t *testing.T) {
		_, err := gametime.LoadCalendarFS(fstest.MapFS{}, "data/missing.yaml")
		loaderrtest.Expect(t, err, "data/missing.yaml", 0)
	})
}

func TestSchedulesLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nactors:\n  - actor: baker\n    bogus: 1\n    entries:\n      - at: \"08:00\"\n        place: bakery\n")
		_, err := gametime.ParseSchedules(data)
		loaderrtest.Expect(t, err, "", 4)
		if !errors.Is(err, gametime.ErrInvalidSchedule) {
			t.Errorf("errors.Is(err, ErrInvalidSchedule) = false (err: %v)", err)
		}
	})

	t.Run("bad time format", func(t *testing.T) {
		data := []byte("version: 1\nactors:\n  - actor: baker\n    entries:\n      - at: \"25:00\"\n        place: bakery\n")
		_, err := gametime.ParseSchedules(data)
		loaderrtest.ExpectField(t, err, "", data, "actors[0].entries[0].at")
	})

	t.Run("duplicate actor", func(t *testing.T) {
		data := []byte("version: 1\nactors:\n  - actor: baker\n    entries:\n      - at: \"08:00\"\n        place: bakery\n  - actor: baker\n    entries:\n      - at: \"09:00\"\n        place: home\n")
		_, err := gametime.ParseSchedules(data)
		loaderrtest.ExpectField(t, err, "", data, "actors[1].actor")
	})

	t.Run("LoadSchedulesFS names file", func(t *testing.T) {
		data := []byte("version: 1\nactors:\n  - actor: baker\n    entries: []\n")
		fsys := fstest.MapFS{"data/schedules.yaml": &fstest.MapFile{Data: data}}
		_, err := gametime.LoadSchedulesFS(fsys, "data/schedules.yaml")
		loaderrtest.ExpectField(t, err, "data/schedules.yaml", data, "actors[0].entries")
	})
}

func TestDayNightLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n    oops: true\n")
		_, err := gametime.ParseDayNight(data)
		loaderrtest.Expect(t, err, "", 7)
		if !errors.Is(err, gametime.ErrInvalidDayNight) {
			t.Errorf("errors.Is(err, ErrInvalidDayNight) = false (err: %v)", err)
		}
	})

	t.Run("unsorted stops", func(t *testing.T) {
		data := []byte("version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n  - hour: 6\n    ambient: '#ff9e5e38'\n    sunDirection: [1, -1, 0]\n    intensity: 0.5\n")
		_, err := gametime.ParseDayNight(data)
		loaderrtest.ExpectField(t, err, "", data, "stops[1].hour")
	})

	t.Run("zero sunDirection", func(t *testing.T) {
		data := []byte("version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, 0, 0]\n    intensity: 1\n")
		_, err := gametime.ParseDayNight(data)
		loaderrtest.ExpectField(t, err, "", data, "stops[0].sunDirection")
	})

	t.Run("negative intensity", func(t *testing.T) {
		data := []byte("version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: -0.5\n")
		_, err := gametime.ParseDayNight(data)
		loaderrtest.ExpectField(t, err, "", data, "stops[0].intensity")
	})

	t.Run("LoadDayNightFS names file", func(t *testing.T) {
		data := []byte("version: 1\nstops:\n  - hour: 12\n    ambient: not-a-color\n    sunDirection: [0, -1, 0]\n    intensity: 1\n")
		fsys := fstest.MapFS{"data/daynight.yaml": &fstest.MapFile{Data: data}}
		_, err := gametime.LoadDayNightFS(fsys, "data/daynight.yaml")
		loaderrtest.ExpectField(t, err, "data/daynight.yaml", data, "stops[0].ambient")
	})
}
