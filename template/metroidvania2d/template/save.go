package main

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
)

// The save the game keeps: one slot of a save.Store on the platform's storage, holding a save.Game with one part per piece of progress. Each part has a version of its own; when a part's shape changes, raise its version and register a migration from the old one (docs/public/en/template-metroidvania2d.md shows one for a renamed room).
const (
	// savePrefix is the storage key prefix of the game's saves.
	savePrefix = "metroidvania2d"
	// saveSlot is the slot the game saves in at every save point.
	saveSlot = "progress"
)

// The parts of the slot and their versions.
const (
	partPlayer    = "player"
	partAbilities = "abilities"
	partItems     = "items"
	partMap       = "map"

	playerPartVersion    = 1
	abilitiesPartVersion = 1
	itemsPartVersion     = 1
	mapPartVersion       = 1
)

// saver writes the run's progress at save points and reads it back at launch and after a death.
type saver struct {
	store *save.Store
	game  *save.Game
	// slot is what the parts save from and load into.
	slot progress
}

// newSaver returns a saver on storage.
func newSaver(storage core.Storage) *saver {
	s := &saver{store: save.NewStorageStore(storage, savePrefix, save.WithVersion(1))}
	s.game = newSaveGame(&s.slot)
	return s
}

// newSaveGame returns the save.Game whose parts save from and load into slot.
func newSaveGame(slot *progress) *save.Game {
	g := save.NewGame()
	g.Register(partPlayer, playerPartVersion, save.ValuePart(&slot.Player))
	g.Register(partAbilities, abilitiesPartVersion, save.ValuePart(&slot.Abilities))
	g.Register(partItems, itemsPartVersion, save.ValuePart(&slot.Items))
	g.Register(partMap, mapPartVersion, save.ValuePart(&slot.Map))
	return g
}

// write saves p in the slot.
func (s *saver) write(p progress) error {
	s.slot = p
	return s.game.Save(s.store, saveSlot)
}

// read loads the slot. It reports false with no error when nothing has been saved yet.
func (s *saver) read() (progress, bool, error) {
	if err := s.game.Load(s.store, saveSlot); err != nil {
		if errors.Is(err, save.ErrNotFound) {
			return progress{}, false, nil
		}
		return progress{}, false, fmt.Errorf("load %s: %w", saveSlot, err)
	}
	return s.slot, true, nil
}

// erase deletes the slot, for a new game.
func (s *saver) erase() error {
	if err := s.store.Delete(saveSlot); err != nil && !errors.Is(err, save.ErrNotFound) {
		return err
	}
	return nil
}
