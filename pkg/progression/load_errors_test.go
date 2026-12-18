package progression_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("manifest unknown field", func(t *testing.T) {
		data := []byte("version: 1\npacks:\n  - id: meadow\n    levels:\n      - id: m1\n        extra: 1\n")
		_, err := progression.ParseManifest(data)
		loaderrtest.Expect(t, err, "", 6)
	})

	t.Run("manifest duplicate id", func(t *testing.T) {
		data := []byte("version: 1\npacks:\n  - id: meadow\n    levels:\n      - id: m1\n      - id: m1\n")
		_, err := progression.ParseManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "packs[0].levels[1].id")
	})

	t.Run("manifest unknown after ref", func(t *testing.T) {
		data := []byte("version: 1\npacks:\n  - id: meadow\n    levels:\n      - id: m1\n        unlock:\n          after: [missing]\n")
		_, err := progression.ParseManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "packs[0].levels[0].unlock.after[0]")
	})

	t.Run("pack invalid stars", func(t *testing.T) {
		data := []byte("version: 1\nlevels:\n  - id: m1\n    stars: 4\n")
		_, err := progression.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "levels[0].stars")
	})
}
