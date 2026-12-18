package main

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/quest"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// saveVersion is the version of saveFile; raise it and register a save.Migration when saveFile changes so older saves still load.
const saveVersion = 1

// saveKeyPrefix is where the save slots live in the app's storage.
const saveKeyPrefix = "rpg2d.save"

// autosaveSlot holds a recoverable checkpoint separately from the manual slots.
const autosaveSlot = "autosave"

// saveFile is what a save slot holds, as JSON in a versioned save.Store envelope. Foes that still stand are back at their posts after a load.
type saveFile struct {
	Map      string                   `json:"map"`
	At       Cell                     `json:"at"`
	Facing   dir                      `json:"facing"`
	HP       int                      `json:"hp"`
	Bag      inventory.ContainerState `json:"bag"`
	Gear     inventory.EquipmentState `json:"gear"`
	Quests   quest.Snapshot           `json:"quests"`
	Dialogue dialogue.State           `json:"dialogue"`
	Defeated []string                 `json:"defeated,omitempty"`
	Taken    []string                 `json:"taken,omitempty"`
}

// snapshot returns the playthrough as a saveFile.
func (g *Game) snapshot() saveFile {
	return saveFile{
		Map:      g.mapID,
		At:       g.pos,
		Facing:   g.facing,
		HP:       g.hp,
		Bag:      g.bag.Snapshot(),
		Gear:     g.gear.Snapshot(),
		Quests:   g.quests.Snapshot(),
		Dialogue: g.talk.Runner().State(),
		Defeated: slices.Sorted(maps.Keys(g.defeated)),
		Taken:    slices.Sorted(maps.Keys(g.taken)),
	}
}

// restore replaces the playthrough with s, leaving it as it was when s does not fit the game's data.
func (g *Game) restore(s saveFile) error {
	m := g.c.world.Map(s.Map)
	if m == nil {
		return fmt.Errorf("the save is on map %q, which the game does not have", s.Map)
	}
	if !g.c.world.inside(m, s.At) || g.c.world.solidAt(m, s.At) {
		return fmt.Errorf("the save stands at %v, which is not a walkable tile of %s", s.At, s.Map)
	}
	if s.Facing < dirUp || s.Facing > dirRight {
		return errors.New("the save faces no direction")
	}
	p := g.newProgress()
	if err := p.bag.Restore(s.Bag); err != nil {
		return err
	}
	if err := p.gear.Restore(s.Gear); err != nil {
		return err
	}
	if err := p.quests.Restore(s.Quests); err != nil {
		return err
	}
	p.talk.Runner().LoadState(s.Dialogue)
	for _, id := range s.Defeated {
		p.defeated[id] = true
	}
	for _, id := range s.Taken {
		p.taken[id] = true
	}
	applyGear(g.c, &p)
	p.hp = min(max(s.HP, 1), maxHP(&p))
	p.facing = s.Facing
	g.progress = p
	g.battle, g.won, g.grace, g.arriving = nil, false, 0, false
	g.enter(Place{Map: s.Map, At: s.At})
	return nil
}

// saveTo writes the playthrough to slot and returns to the map.
func (g *Game) saveTo(slot string) {
	if err := g.saveProgress(slot); err != nil {
		g.notify(failureNotice(slot, true, err))
		return
	}
	g.readSlots()
	g.closeMenu()
	g.say("Saved to " + slotName(slot) + ".")
}

func (g *Game) saveProgress(slot string) error {
	if err := g.checkSaveSlot(slot); err != nil {
		return err
	}
	s := g.snapshot()
	if err := g.store.Save(slot, s); err != nil {
		return err
	}
	delete(g.blockedSaves, slot)
	delete(g.blockedErrors, slot)
	g.saved = &s
	// A write that works again answers the failed one the notice reports.
	if g.notice.kind == noticeFull || g.notice.kind == noticeSaveFailed {
		g.notify(saveNotice{})
	}
	return nil
}

// checkSaveSlot refuses to replace a slot this build cannot read. A missing slot is safe to create.
func (g *Game) checkSaveSlot(slot string) error {
	if diagnostic, ok := g.blockedSaves[slot]; ok {
		if err := g.blockedErrors[slot]; err != nil {
			return err
		}
		return fmt.Errorf("%s", diagnostic.Message)
	}
	var existing saveFile
	err := g.store.Load(slot, &existing)
	if err == nil || errors.Is(err, save.ErrNotFound) {
		return nil
	}
	g.blockSave(slot, err)
	return err
}

func (g *Game) blockSave(slot string, err error) {
	g.blockedSaves[slot] = save.DiagnosticError(slot, err)
	g.blockedErrors[slot] = err
}

func (g *Game) unsavedProgress() bool {
	if g.mode == modeTitle || g.mode == modeLost {
		return false
	}
	return g.saved == nil || !reflect.DeepEqual(*g.saved, g.snapshot())
}

// canCheckpoint reports whether the save format can resume this part of the game.
func (g *Game) canCheckpoint() bool {
	return g.mode == modeField || g.mode == modeMenu || g.mode == modeWon
}

func (g *Game) saveCheckpoint() error {
	if !g.canCheckpoint() {
		return errors.New("a checkpoint is unavailable during a battle or conversation")
	}
	// Leave a checkpoint this build cannot read for a compatible build to recover.
	return g.saveProgress(autosaveSlot)
}

// loadFrom replaces the playthrough with the one in slot and goes to the map.
func (g *Game) loadFrom(slot string) {
	var s saveFile
	info, err := g.store.LoadInfo(slot, &s, nil)
	if err == nil {
		err = g.restore(s)
	}
	if err != nil {
		g.blockSave(slot, err)
		g.notify(failureNotice(slot, false, err))
		return
	}
	g.mode = modeField
	current := g.snapshot()
	g.saved = &current
	g.say("Loaded " + slotName(slot) + ".")
	if info.FromBackup {
		g.notify(saveNotice{kind: noticeBackup, slot: slot, detail: fmt.Sprint(info.PrimaryErr)})
	}
}

// slotSummary describes what slot holds, and reports whether it holds a save.
func (g *Game) slotSummary(slot string) (string, bool) {
	if !g.store.Exists(slot) {
		return "empty", false
	}
	var s saveFile
	if err := g.store.Load(slot, &s); err != nil {
		return "unreadable", false
	}
	name := s.Map
	if m := g.c.world.Map(s.Map); m != nil {
		name = m.Name
	}
	return fmt.Sprintf("%s · HP %d", name, s.HP), true
}

// slotRead is what a save slot held when readSlots last looked: slotSummary's description, and whether it holds a save.
type slotRead struct {
	summary string
	ok      bool
}

// readSlots reads every save slot's summary into g.slotsRead. The menus show the slots from there, since they are built on every fixed step and storage is too slow to read that often.
func (g *Game) readSlots() {
	g.slotsRead = g.slotsRead[:0]
	for _, slot := range slots {
		summary, ok := g.slotSummary(slot)
		g.slotsRead = append(g.slotsRead, slotRead{summary, ok})
	}
	summary, ok := g.slotSummary(autosaveSlot)
	g.autoRead = slotRead{summary, ok}
}

// anySave reports whether any slot held a save when readSlots last looked.
func (g *Game) anySave() bool {
	for _, r := range g.slotsRead {
		if r.ok {
			return true
		}
	}
	return g.autoRead.ok
}

// slotName is how messages name slot: "slot 2".
func slotName(slot string) string {
	if slot == autosaveSlot {
		return "autosave"
	}
	return "slot " + slot[len("slot"):]
}
