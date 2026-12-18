package schedule_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func TestLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := schedule.Load(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unknown timezone", func(t *testing.T) {
		data := []byte("version: 1\nresets:\n  - name: daily\n    every: day\n    tz: Mars/Olympus\n")
		_, err := schedule.Load(data)
		loaderrtest.ExpectField(t, err, "", data, "resets[0].tz")
	})

	t.Run("invalid at time", func(t *testing.T) {
		data := []byte("version: 1\nresets:\n  - name: daily\n    every: day\n    at: \"25:00\"\n")
		_, err := schedule.Load(data)
		loaderrtest.ExpectField(t, err, "", data, "resets[0].at")
	})

	t.Run("end before start", func(t *testing.T) {
		data := []byte("version: 1\nevents:\n  - id: winter\n    start: 2026-12-20T00:00:00Z\n    end: 2026-12-19T00:00:00Z\n")
		_, err := schedule.Load(data)
		loaderrtest.ExpectField(t, err, "", data, "events[0].end")
	})

	t.Run("duplicate event id", func(t *testing.T) {
		data := []byte("version: 1\nevents:\n  - id: winter\n    start: 2026-12-01T00:00:00Z\n    end: 2026-12-10T00:00:00Z\n  - id: winter\n    start: 2026-12-11T00:00:00Z\n    end: 2026-12-20T00:00:00Z\n")
		_, err := schedule.Load(data)
		loaderrtest.ExpectField(t, err, "", data, "events[1].id")
	})

	t.Run("missing timezone offset", func(t *testing.T) {
		data := []byte("version: 1\nevents:\n  - id: winter\n    start: 2026-12-01T00:00:00\n    end: 2026-12-10T00:00:00Z\n")
		_, err := schedule.Load(data)
		loaderrtest.ExpectField(t, err, "", data, "events[0].start")
	})
}
