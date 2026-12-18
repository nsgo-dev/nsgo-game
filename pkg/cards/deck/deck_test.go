package deck_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
	"testing"
)

func TestDrawReshufflesAndEndTurnKeywords(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "a"}, {ID: "b"}, {ID: "e", Keywords: map[string]bool{"ethereal": true}}, {ID: "r", Keywords: map[string]bool{"retain": true}}}, 7, 4)
	d.Draw(4)
	d.EndTurn()
	if len(d.Hand()) != 1 || d.Hand()[0].ID != "r" {
		t.Fatalf("hand=%v", d.Hand())
	}
	d.Draw(4)
	draw, discard, ex := d.Piles()
	_ = draw
	if len(discard) != 0 || len(ex) != 1 {
		t.Fatalf("piles %d %d %d", len(draw), len(discard), len(ex))
	}
}
func TestSameSeedDrawsSameHand(t *testing.T) {
	cards := []deck.Card{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	a, b := deck.New(cards, 9, 3), deck.New(cards, 9, 3)
	if a.Draw(3)[0].ID != b.Draw(3)[0].ID {
		t.Fatal("seed changed draw")
	}
}

func TestDiscardAndExhaustMoveTheCardToTheirPile(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "a"}, {ID: "b"}}, 3, 2)
	d.Draw(2)
	if err := d.Discard("a"); err != nil {
		t.Fatal(err)
	}
	if err := d.Exhaust("b"); err != nil {
		t.Fatal(err)
	}
	if err := d.Exhaust("b"); err == nil {
		t.Fatal("Exhaust of a card no longer in hand succeeded")
	}
	_, discard, exhaust := d.Piles()
	if len(d.Hand()) != 0 || len(discard) != 1 || discard[0].ID != "a" || len(exhaust) != 1 || exhaust[0].ID != "b" {
		t.Fatalf("hand=%v discard=%v exhaust=%v", d.Hand(), discard, exhaust)
	}
}

func TestDrawHugeCountDrawsWhatIsLeft(t *testing.T) {
	d := deck.New([]deck.Card{{ID: "a"}, {ID: "b"}}, 1, 10)
	if got := d.Draw(1 << 62); len(got) != 2 {
		t.Fatalf("drew %d cards, want 2", len(got))
	}
}
