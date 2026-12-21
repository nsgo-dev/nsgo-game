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

	t.Run("misspelled presentation field", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    text: Deal 6 damage.\n    flavour: Hits hard.\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.Expect(t, err, "", 5)
	})

	for name, art := range map[string]string{
		"absolute art":  "/art/strike.png",
		"unclean art":   "art/../strike.png",
		"backslash art": `art\strike.png`,
		"parent art":    "..",
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte("version: 1\ncards:\n  - id: strike\n    art: '" + art + "'\n")
			_, err := deck.ParseCardSet(data)
			loaderrtest.ExpectField(t, err, "", data, "cards[0].art")
		})
	}

	t.Run("text placeholder without argument", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    effects:\n      - op: damage\n        args:\n          amount: 6\n    text: Deal {damage} damage.\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].text")
	})

	t.Run("unnamed attribute", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    attrs:\n      '': ironclad\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].attrs")
	})

	t.Run("unknown upgrade", func(t *testing.T) {
		data := []byte("version: 1\ncards:\n  - id: strike\n    upgrade: strike_plsu\n  - id: strike_plus\n")
		_, err := deck.ParseCardSet(data)
		loaderrtest.ExpectField(t, err, "", data, "cards[0].upgrade")
	})
}
