package deck_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
)

func TestCardSetRoundTripAndValidation(t *testing.T) {
	data := []byte("version: 1\ncards:\n  - id: strike\n    name: card.strike\n    cost: 1\n    target: one_enemy\n    effects:\n      - op: damage\n        args:\n          amount: 6\n")
	set, err := deck.ParseCardSet(data)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := deck.EncodeCardSet(set)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := deck.ParseCardSet(encoded)
	if err != nil {
		t.Fatal(err)
	}
	encodedAgain, err := deck.EncodeCardSet(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, encodedAgain) {
		t.Fatalf("round trip changed YAML:\n%s\n%s", encoded, encodedAgain)
	}
}

func TestCardSetRefusesUnknownFieldsOperationsAndTrailingDocs(t *testing.T) {
	for name, data := range map[string]string{
		"field":     "version: 1\nextra: true\ncards: []\n",
		"operation": "version: 1\ncards:\n  - id: x\n    effects: [{op: vanish}]\n",
		"trailing":  "version: 1\ncards: []\n---\nversion: 1\ncards: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := deck.ParseCardSet([]byte(data)); err == nil || strings.Contains(name, "operation") && !strings.Contains(err.Error(), "unknown operation") {
				t.Fatalf("ParseCardSet(%s) error=%v", name, err)
			}
		})
	}
}

func TestSnapshotRestoreIsAtomic(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "a"}, {ID: "b"}}, 4, 2)
	d.Draw(1)
	snap := d.Snapshot()
	bad := snap
	bad.Version++
	if err := d.Restore(bad); err == nil {
		t.Fatal("invalid snapshot restored")
	}
	if len(d.Hand()) != 1 {
		t.Fatalf("failed restore mutated hand: %v", d.Hand())
	}
	if err := d.Restore(snap); err != nil {
		t.Fatal(err)
	}
	if got := d.Hand(); len(got) != 1 || got[0].ID != snap.Hand[0].ID {
		t.Fatalf("restored hand=%v", got)
	}
}

func TestZeroEnergyTurnRefusesCostedCards(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "strike", Cost: 1}, {ID: "free"}}, 1, 5)
	d.StartTurn(0, 2)
	if err := d.Play("strike"); err == nil {
		t.Fatal("played a 1-cost card on a 0-energy turn")
	}
	if err := d.Play("free"); err != nil {
		t.Fatalf("free card: %v", err)
	}
	if d.Energy() != 0 {
		t.Fatalf("energy=%d", d.Energy())
	}
}

func TestDeckWithoutEnergyPlaysForFree(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "strike", Cost: 3}}, 1, 5)
	d.Draw(1)
	if err := d.Play("strike"); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotKeepsZeroEnergyTurn(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "strike", Cost: 1}}, 1, 5)
	d.SetEnergy(0)
	snap := d.Snapshot()
	other := deck.New(nil, 2, 5)
	if err := other.Restore(snap); err != nil {
		t.Fatal(err)
	}
	other.Draw(1)
	if err := other.Play("strike"); err == nil {
		t.Fatal("restored zero-energy deck played a costed card")
	}
}

func TestRestoreRefusesHandOverZeroLimit(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "a"}}, 1, 1)
	d.Draw(1)
	snap := d.Snapshot()
	snap.Limit = 0
	if err := d.Restore(snap); err == nil {
		t.Fatal("restored a hand larger than a zero hand limit")
	}
}
