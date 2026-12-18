package analytics_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

func TestCatalogLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nextra: true\n")
		_, err := analytics.ParseCatalog(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\n")
		_, err := analytics.ParseCatalog(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("invalid unknownEvents", func(t *testing.T) {
		data := []byte("version: 1\nunknownEvents: maybe\n")
		_, err := analytics.ParseCatalog(data)
		loaderrtest.ExpectField(t, err, "", data, "unknownEvents")
	})

	t.Run("forbidden property key", func(t *testing.T) {
		data := []byte("version: 1\nevents:\n  - name: signup\n    properties:\n      - name: email\n        type: string\n")
		_, err := analytics.ParseCatalog(data)
		loaderrtest.ExpectField(t, err, "", data, "events[0].properties[0].name")
	})

	t.Run("duplicate event name", func(t *testing.T) {
		data := []byte("version: 1\nevents:\n  - name: win\n  - name: win\n")
		_, err := analytics.ParseCatalog(data)
		loaderrtest.ExpectField(t, err, "", data, "events[1].name")
	})
}

func TestConfigLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\nbogus: 1\n")
		_, err := analytics.ParseConfig(data)
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 9\n")
		_, err := analytics.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("negative retainDays", func(t *testing.T) {
		data := []byte("version: 1\nretainDays: -1\n")
		_, err := analytics.ParseConfig(data)
		loaderrtest.ExpectField(t, err, "", data, "retainDays")
	})
}
