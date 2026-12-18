package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// savePrefix keys the game's saves in the app's storage.
	savePrefix = "gemgarden"
	// saveSlot is the one slot the game keeps.
	saveSlot = "player"
	// saveVersion is the version of savedGame's form; raise it with a save.WithMigration when the fields change.
	saveVersion = 1
)

// savedGame is the JSON the game keeps in its save slot: the best result of each level by its ID, so reordering or renaming levels keeps them; the lives meter, whose anchor lets lives refill while the app is closed; and the coins.
type savedGame struct {
	Progress progression.Progress `json:"progress"`
	Lives    idle.MeterState      `json:"lives"`
	Coins    int                  `json:"coins"`
}

// player is what the game keeps between runs.
type player struct {
	// progress holds the best stars and score of each level won.
	progress progression.Progress
	// lives refill one every Economy.Lives.Refill below the maximum, on the wall clock.
	lives idle.Meter
	// coins pay for boosters and continues.
	coins int
}

// newPlayer returns a new player: no levels won, full lives and the starting coins.
func newPlayer(d *gameData) *player {
	return &player{
		progress: progression.NewProgress(d.Manifest),
		lives:    idle.Meter{Max: d.Economy.Lives.Max, Interval: d.Economy.Lives.Interval(), ValueNow: d.Economy.Lives.Max},
		coins:    d.Economy.Coins.Start,
	}
}

// snapshot returns p's saved form.
func (p *player) snapshot() savedGame {
	return savedGame{Progress: p.progress.Clone(), Lives: p.lives.State(), Coins: p.coins}
}

// check reports the first value of s the game cannot run with, so save.Store.LoadChecked falls back to the backup copy.
func (s *savedGame) check() error {
	if err := s.Progress.Validate(); err != nil {
		return err
	}
	if err := s.Lives.Validate(); err != nil {
		return err
	}
	if s.Coins < 0 {
		return fmt.Errorf("coins %d is negative", s.Coins)
	}
	return nil
}

// playerStore saves the player to a save.Store, a versioned JSON slot in the app's storage on every platform.
type playerStore struct {
	store *save.Store
}

// newPlayerStore returns a store of the player in storage.
func newPlayerStore(storage core.Storage) *playerStore {
	return &playerStore{store: save.NewStorageStore(storage, savePrefix, save.WithVersion(saveVersion))}
}

// Load returns the saved player at now, or a new one when there is none. Lives refill for the time the app was closed when the meter is next read. It returns the error of a save it cannot read along with a new player, so the game still starts.
func (s *playerStore) Load(d *gameData, now time.Time) (*player, error) {
	p := newPlayer(d)
	var saved savedGame
	err := s.store.LoadChecked(saveSlot, &saved, saved.check)
	switch {
	case errors.Is(err, save.ErrNotFound):
		p.lives.Value(now)
		return p, nil
	case err != nil:
		p.lives.Value(now)
		return p, err
	}
	p.progress = saved.Progress
	p.progress.Bind(d.Manifest)
	if err := p.lives.Restore(saved.Lives); err != nil {
		return newPlayer(d), err
	}
	p.coins = saved.Coins
	p.lives.Value(now)
	return p, nil
}

// Save writes p.
func (s *playerStore) Save(p *player) error {
	return s.store.Save(saveSlot, p.snapshot())
}
