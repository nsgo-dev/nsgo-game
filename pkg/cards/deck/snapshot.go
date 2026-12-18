package deck

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// SnapshotVersion is the version of DeckSnapshot, an in-memory value a game stores inside its own save slot rather than a standalone file format.
const SnapshotVersion = 1

// DeckSnapshot is a serializable mid-turn deck state.
type DeckSnapshot struct {
	Version   int
	Draw      []Card
	Hand      []Card
	Discard   []Card
	Exhaust   []Card
	Limit     int
	Energy    int
	MaxEnergy int
	// EnergyOn reports whether SetEnergy or StartTurn had turned energy on, so Play charges card costs after Restore.
	EnergyOn bool
	Random   random.State
}

// Snapshot returns a deep copy of the current deck state.
func (d *Deck) Snapshot() DeckSnapshot {
	return DeckSnapshot{
		Version: SnapshotVersion,
		Draw:    cloneCards(d.draw), Hand: cloneCards(d.hand),
		Discard: cloneCards(d.discard), Exhaust: cloneCards(d.exhaust),
		Limit: d.limit, Energy: d.energy, MaxEnergy: d.maxEnergy, EnergyOn: d.energyOn,
		Random: d.rng.State(),
	}
}

// Restore validates and atomically replaces the deck state.
func (d *Deck) Restore(s DeckSnapshot) error {
	if d == nil {
		return fmt.Errorf("%w: nil deck", ErrInvalidSnapshot)
	}
	if err := validateSnapshot(s); err != nil {
		return err
	}
	if d.rng == nil {
		d.rng = random.New(0)
	}
	d.draw, d.hand, d.discard, d.exhaust = cloneCards(s.Draw), cloneCards(s.Hand), cloneCards(s.Discard), cloneCards(s.Exhaust)
	d.limit, d.energy, d.maxEnergy, d.energyOn = s.Limit, s.Energy, s.MaxEnergy, s.EnergyOn
	d.rng.SetState(s.Random)
	return nil
}

// ErrInvalidSnapshot is the error Restore wraps when it refuses a snapshot, leaving the deck unchanged.
var ErrInvalidSnapshot = errors.New("cards/deck: invalid snapshot")

func validateSnapshot(s DeckSnapshot) error {
	if s.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidSnapshot, s.Version)
	}
	if s.Limit < 0 || s.Energy < 0 || s.MaxEnergy < 0 || s.Energy > s.MaxEnergy {
		return fmt.Errorf("%w: invalid hand or energy limits", ErrInvalidSnapshot)
	}
	if !s.EnergyOn && (s.Energy != 0 || s.MaxEnergy != 0) {
		return fmt.Errorf("%w: energy is set but not turned on", ErrInvalidSnapshot)
	}
	if len(s.Hand) > s.Limit {
		return fmt.Errorf("%w: hand exceeds limit", ErrInvalidSnapshot)
	}
	return nil
}

func cloneCards(in []Card) []Card {
	out := make([]Card, len(in))
	for i, c := range in {
		out[i] = c
		if c.Keywords != nil {
			out[i].Keywords = make(map[string]bool, len(c.Keywords))
			for k, v := range c.Keywords {
				out[i].Keywords[k] = v
			}
		}
	}
	return out
}
