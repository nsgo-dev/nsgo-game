package loot_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
)

func TestParseLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\ntables:\n  - name: chest\n    color: gold\n    entries:\n      - item: coin\n        weight: 1\n")
		_, err := loot.Parse(data)
		loaderrtest.Expect(t, err, "", 4)
	})

	t.Run("duplicate table name", func(t *testing.T) {
		data := []byte("version: 1\ntables:\n  - name: chest\n    entries:\n      - item: coin\n        weight: 1\n  - name: chest\n    entries:\n      - item: gem\n        weight: 1\n")
		_, err := loot.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tables[1].name")
	})

	t.Run("unknown table reference", func(t *testing.T) {
		data := []byte("version: 1\ntables:\n  - name: chest\n    entries:\n      - table: missing\n        weight: 1\n")
		_, err := loot.Parse(data)
		loaderrtest.ExpectField(t, err, "", data, "tables[0].entries[0].table")
	})
}

func TestParsePoolLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\noptions:\n  - id: whip\n    weight: 1\n    tier: 2\n")
		_, err := loot.ParsePool(data)
		loaderrtest.Expect(t, err, "", 5)
	})

	t.Run("duplicate option id", func(t *testing.T) {
		data := []byte("version: 1\noptions:\n  - id: whip\n    weight: 1\n  - id: whip\n    weight: 2\n")
		_, err := loot.ParsePool(data)
		loaderrtest.ExpectField(t, err, "", data, "options[1].id")
	})

	t.Run("unknown requires reference", func(t *testing.T) {
		data := []byte("version: 1\noptions:\n  - id: evo\n    weight: 1\n    requires:\n      - id: missing\n        rank: 1\n")
		_, err := loot.ParsePool(data)
		loaderrtest.ExpectField(t, err, "", data, "options[0].requires[0].id")
	})
}
