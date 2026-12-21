package deck_test

import (
	"fmt"
	"slices"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
)

func ids(cards []deck.Card) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.ID
	}
	slices.Sort(out)
	return out
}

func Example() {
	cards := []deck.Card{
		{ID: "strike", Cost: 1},
		{ID: "defend", Cost: 1},
		{ID: "bash", Cost: 2},
		{ID: "ghost", Keywords: map[string]bool{"ethereal": true}},
		{ID: "plan", Keywords: map[string]bool{"retain": true}},
	}
	// The same seed always shuffles the same way; the IDs are sorted here so the output does not depend on the shuffle.
	d := deck.New(cards, 42, 10)
	fmt.Println("drawn:", ids(d.Draw(5)))

	// Play two cards: one goes to the discard pile, the other leaves the deck for good.
	if err := d.Discard("strike"); err != nil {
		fmt.Println(err)
	}
	if err := d.Exhaust("bash"); err != nil {
		fmt.Println(err)
	}
	fmt.Println(d.Exhaust("bash"))

	// At the end of the turn the retained card stays, the ethereal one is exhausted and the rest are discarded.
	d.EndTurn()
	draw, discard, exhaust := d.Piles()
	fmt.Println("hand:", ids(d.Hand()))
	fmt.Println("draw:", len(draw), "discard:", ids(discard), "exhaust:", ids(exhaust))

	// An empty draw pile is refilled from the discard pile.
	fmt.Println("redrawn:", ids(d.Draw(5)))
	fmt.Println("hand size:", len(d.Hand()))
	// Output:
	// drawn: [bash defend ghost plan strike]
	// deck: card "bash" is not in hand
	// hand: [plan]
	// draw: 0 discard: [defend strike] exhaust: [bash ghost]
	// redrawn: [defend strike]
	// hand size: 3
}

func ExampleLoadCardSetFS() {
	fsys := fstest.MapFS{
		"cards/starter.yaml": {Data: []byte(`version: 1
cards:
  - id: strike
    name: Strike
    effects:
      - op: damage
        args:
          amount: 6
    art: art/strike.png
    text: Deal {amount} damage.
    attrs:
      faction: ironclad
`)},
		"cards/art/strike.png": {Data: []byte("png")},
	}
	set, err := deck.LoadCardSetFS(fsys, "cards/starter.yaml")
	if err != nil {
		fmt.Println(err)
		return
	}
	strike := set.Cards[0]
	text, err := strike.FormatText(strike.Text)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(strike.ArtPath("cards/starter.yaml"))
	fmt.Println(text)
	fmt.Println(strike.Attrs["faction"])

	// Art that is not in the file system fails at its line.
	delete(fsys, "cards/art/strike.png")
	_, err = deck.LoadCardSetFS(fsys, "cards/starter.yaml")
	fmt.Println(err != nil)
	// Output:
	// cards/art/strike.png
	// Deal 6 damage.
	// ironclad
	// true
}
