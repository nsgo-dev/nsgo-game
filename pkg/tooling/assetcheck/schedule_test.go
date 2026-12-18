package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckScheduleValidation(t *testing.T) {
	const validSchedule = `version: 1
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

	t.Run("valid schedule passes", func(t *testing.T) {
		fsys := fstest.MapFS{
			"schedule.yaml": {Data: []byte(validSchedule)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %+v", rep.Problems)
		}
		if rep.Schedules != 1 {
			t.Fatalf("Schedules = %d, want 1", rep.Schedules)
		}
		if !strings.Contains(rep.Summary(), "1 schedule") {
			t.Fatalf("Summary = %q, want 1 schedule", rep.Summary())
		}
	})

	t.Run("unknown timezone reports file and line", func(t *testing.T) {
		bad := "version: 1\nresets:\n  - name: daily\n    every: day\n    tz: Mars/Olympus\n"
		fsys := fstest.MapFS{
			"schedule.yaml": {Data: []byte(bad)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "schedule.yaml" || rep.Problems[0].Line != 5 {
			t.Fatalf("Problems = %+v, want schedule.yaml:5", rep.Problems)
		}
	})

	t.Run("end before start reports file and line", func(t *testing.T) {
		bad := "version: 1\nevents:\n  - id: winter\n    start: 2026-12-20T00:00:00Z\n    end: 2026-12-19T00:00:00Z\n"
		fsys := fstest.MapFS{
			"events.schedule.yaml": {Data: []byte(bad)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "events.schedule.yaml" || rep.Problems[0].Line != 5 {
			t.Fatalf("Problems = %+v, want events.schedule.yaml:5", rep.Problems)
		}
	})

	t.Run("overlapping event id within one file reports file and line", func(t *testing.T) {
		bad := `version: 1
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
  - id: halloween-2026
    start: 2026-10-28T04:00:00+09:00
    end: 2026-11-02T04:00:00+09:00
`
		fsys := fstest.MapFS{
			"schedule.yaml": {Data: []byte(bad)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "schedule.yaml" || rep.Problems[0].Line != 6 {
			t.Fatalf("Problems = %+v, want schedule.yaml:6", rep.Problems)
		}
	})

	t.Run("overlapping event id across two schedule files reported", func(t *testing.T) {
		extra := `version: 1
events:
  - id: halloween-2026
    start: 2026-11-02T04:00:00+09:00
    end: 2026-11-05T04:00:00+09:00
`
		fsys := fstest.MapFS{
			"schedule.yaml":       {Data: []byte(validSchedule)},
			"extra.schedule.yaml": {Data: []byte(extra)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Message, "already declared") {
			t.Fatalf("Problems = %+v, want duplicate event id across files", rep.Problems)
		}
	})
}
