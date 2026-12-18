package deck_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
)

func TestParseCardSetLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    damage: 6\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.Expect(t, err, "", 4)
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\ncards: []\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("duplicate id", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n  - id: strike\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[1].id")
	})

	t.Run("negative cost", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    cost: -1\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].cost")
	})

	t.Run("unknown target", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    target: everyone\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].target")
	})

	t.Run("unknown operation", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    effects:\n      - op: damage\n      - op: vanish\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].effects[1].op")
	})

	t.Run("unknown upgrade", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    upgrade: strike_plsu\n  - id: strike_plus\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].upgrade")
	})
}
