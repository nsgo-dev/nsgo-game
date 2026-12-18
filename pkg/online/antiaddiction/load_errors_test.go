package antiaddiction_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
)

func TestLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := antiaddiction.ParseCalendar(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\nholidays:\n  - \"2026-10-01\"\n")
		_, err := antiaddiction.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("invalid holiday date", func(t *testing.T) {
		data := []byte("version: 1\nholidays:\n  - \"2026-02-30\"\n")
		_, err := antiaddiction.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "holidays[0]")
	})

	t.Run("duplicate holiday date", func(t *testing.T) {
		data := []byte("version: 1\nholidays:\n  - \"2026-10-01\"\n  - \"2026-10-01\"\n")
		_, err := antiaddiction.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "holidays[1]")
	})

	t.Run("conflicting holiday and workday", func(t *testing.T) {
		data := []byte("version: 1\nholidays:\n  - \"2026-10-01\"\nworkdays:\n  - \"2026-10-01\"\n")
		_, err := antiaddiction.ParseCalendar(data)
		loaderrtest.ExpectField(t, err, "", data, "workdays[0]")
	})
}
