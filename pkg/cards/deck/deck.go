// Package deck is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package deck provides deterministic draw, hand, discard, and exhaust piles.
package deck

import (
	"errors"
	"fmt"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// Card identifies a card in a deck.
type Card struct {
	ID       string
	Cost     int
	Keywords map[string]bool
}

// Deck manages deterministic draw and discard piles.
type Deck struct {
	draw, hand, discard, exhaust []Card
	limit                        int
	energy, maxEnergy            int
	// energyOn reports whether SetEnergy or StartTurn turned energy on. Play charges costs only when it is set, so a zero-energy turn refuses costed cards while a deck that never uses energy plays them for free.
	energyOn bool
	rng      *random.Stream
}

// New creates a deck from cards.
func New(cards []Card, seed uint64, handLimit int) *Deck {
	d := &Deck{draw: append([]Card(nil), cards...), limit: handLimit, rng: random.New(seed)}
	d.shuffle()
	return d
}
func (d *Deck) shuffle() {
	for i := len(d.draw) - 1; i > 0; i-- {
		j := d.rng.Intn(i + 1)
		d.draw[i], d.draw[j] = d.draw[j], d.draw[i]
	}
}

// Draw draws cards from the deck.
func (d *Deck) Draw(n int) []Card {
	if n <= 0 {
		return nil
	}
	out := make([]Card, 0, min(n, len(d.draw)+len(d.discard)))
	for len(out) < n && len(d.hand) < d.limit {
		if len(d.draw) == 0 {
			if len(d.discard) == 0 {
				break
			}
			d.draw = append(d.draw, d.discard...)
			d.discard = nil
			d.shuffle()
		}
		c := d.draw[len(d.draw)-1]
		d.draw = d.draw[:len(d.draw)-1]
		d.hand = append(d.hand, c)
		out = append(out, c)
	}
	return out
}

// SetEnergy turns energy on and sets the energy available for the current turn; a negative value counts as 0. A deck whose energy was never set, by SetEnergy or StartTurn, plays every card for free, so the pile-only API stays unrestricted for callers that do not use turns.
func (d *Deck) SetEnergy(energy int) {
	if energy < 0 {
		energy = 0
	}
	d.energy, d.maxEnergy, d.energyOn = energy, energy, true
}

// Energy reports the energy available for the current turn.
func (d *Deck) Energy() int { return d.energy }

// StartTurn draws cards for the turn after refreshing energy to energy, which turns energy on as SetEnergy does; a negative energy leaves energy as it is.
func (d *Deck) StartTurn(energy, draw int) []Card {
	if energy >= 0 {
		d.energy, d.maxEnergy, d.energyOn = energy, energy, true
	}
	return d.Draw(draw)
}

// Play removes a card from the hand and applies its keyword move. Once SetEnergy or StartTurn has turned energy on, Play pays the card's cost and refuses a card that costs more than the energy left, including any costed card on a zero-energy turn.
func (d *Deck) Play(id string) error {
	for i, c := range d.hand {
		if c.ID != id {
			continue
		}
		if d.energyOn && c.Cost > d.energy {
			return fmt.Errorf("deck: not enough energy for card %q", id)
		}
		if d.energyOn {
			d.energy -= c.Cost
		}
		d.hand = append(d.hand[:i], d.hand[i+1:]...)
		if c.Keywords["exhaust"] {
			d.exhaust = append(d.exhaust, c)
		} else {
			d.discard = append(d.discard, c)
		}
		return nil
	}
	return fmt.Errorf("deck: card %q is not in hand", id)
}

// Discard moves the first card in hand with id to the discard pile.
func (d *Deck) Discard(id string) error { return d.move(id, &d.discard) }

// Exhaust moves the first card in hand with id to the exhaust pile, out of future draws.
func (d *Deck) Exhaust(id string) error { return d.move(id, &d.exhaust) }

func (d *Deck) move(id string, dst *[]Card) error {
	for i, c := range d.hand {
		if c.ID == id {
			d.hand = append(d.hand[:i], d.hand[i+1:]...)
			*dst = append(*dst, c)
			return nil
		}
	}
	return fmt.Errorf("deck: card %q is not in hand", id)
}

// EndTurn applies end-of-turn pile transitions.
func (d *Deck) EndTurn() {
	kept := d.hand[:0]
	for _, c := range d.hand {
		if c.Keywords["retain"] {
			kept = append(kept, c)
		} else if c.Keywords["ethereal"] {
			d.exhaust = append(d.exhaust, c)
		} else {
			d.discard = append(d.discard, c)
		}
	}
	d.hand = kept
	d.energy = 0
}

// Hand returns a copy of the cards currently held.
func (d *Deck) Hand() []Card { return append([]Card(nil), d.hand...) }

// Piles returns copies of the draw, discard, and exhaust piles.
func (d *Deck) Piles() (draw, discard, exhaust []Card) {
	return append([]Card(nil), d.draw...), append([]Card(nil), d.discard...), append([]Card(nil), d.exhaust...)
}

// ErrEmpty reports that neither the draw pile nor the discard pile has a card left. Draw does not return it: it returns fewer cards than asked for instead.
var ErrEmpty = errors.New("deck: no cards available")
