package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// The save: one slot, written every morning.
const (
	saveKeyPrefix = "farm2d"
	saveSlot      = "farm"
	saveVersion   = 1
)

// saveFile is what the farm's slot holds: the morning the player woke on and everything that lasts overnight. encoding/json writes it deterministically: snapshot sorts the plots by row and column, and encoding/json sorts friendship's keys.
type saveFile struct {
	// Season counts the seasons since the first, which may pass the number of seasons in the calendar; Day is the day of the season, from 1.
	Season     int                      `json:"season"`
	Day        int                      `json:"day"`
	Coins      int                      `json:"coins"`
	Water      int                      `json:"water"`
	Selected   int                      `json:"selected"`
	Bag        inventory.ContainerState `json:"bag"`
	Plots      []savedPlot              `json:"plots"`
	Friendship map[string]int           `json:"friendship,omitempty"`
}

// savedPlot is one tilled tile.
type savedPlot struct {
	Cell  Cell   `json:"cell"`
	Crop  string `json:"crop,omitempty"`
	Stage int    `json:"stage,omitempty"`
	Days  int    `json:"days,omitempty"`
	Dead  bool   `json:"dead,omitempty"`
}

// snapshot returns the farm as the slot keeps it.
func (g *Game) snapshot() saveFile {
	s := saveFile{
		Season: g.clock.Season, Day: g.clock.Day, Coins: g.coins, Water: g.water, Selected: g.selected,
		Bag: g.bag.Snapshot(), Plots: []savedPlot{},
	}
	for _, c := range slices.SortedFunc(maps.Keys(g.plots), func(a, b Cell) int {
		return cmp.Or(cmp.Compare(a.Y(), b.Y()), cmp.Compare(a.X(), b.X()))
	}) {
		p := g.plots[c]
		sp := savedPlot{Cell: c, Dead: p.dead}
		if p.crop != nil {
			sp.Crop, sp.Stage, sp.Days = p.crop.Kind, p.crop.Stage, p.crop.Days
		}
		s.Plots = append(s.Plots, sp)
	}
	if len(g.friendship) > 0 {
		s.Friendship = maps.Clone(g.friendship)
	}
	return s
}

// saveDay writes the farm's slot, unless this session could not read the save it would replace.
func (g *Game) saveDay() error {
	if g.store == nil || g.saveBlocked {
		return nil
	}
	return g.store.Save(saveSlot, g.snapshot())
}

// load restores the farm from its slot. A save this build cannot read is left as it is, and the session does not save over it.
func (g *Game) load() {
	var s saveFile
	err := g.store.LoadChecked(saveSlot, &s, func() error { return g.checkSave(&s) })
	switch {
	case err == nil:
		g.restore(&s)
	case errors.Is(err, save.ErrNotFound):
	default:
		g.saveBlocked = true
		g.say("The saved farm could not be read, so this session will not save over it: " + err.Error())
	}
}

// checkSave reports whether s describes a farm this game's data can hold.
func (g *Game) checkSave(s *saveFile) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), save.ErrCorrupt)
	}
	if s.Season < 0 || s.Day < 1 || s.Day > g.c.calendar.DaysPerSeason {
		return bad("date %d/%d is out of range", s.Season, s.Day)
	}
	if s.Coins < 0 || s.Water < 0 || s.Water > g.c.canCapacity() || s.Selected < 0 || s.Selected >= bagSize {
		return bad("coins, water or the selected slot is out of range")
	}
	if err := must(inventory.NewContainer(g.c.items, bagSize)).Restore(s.Bag); err != nil {
		return bad("bag: %v", err)
	}
	seen := map[Cell]bool{}
	for _, p := range s.Plots {
		if g.c.farm.at(p.Cell) != tileSoil || seen[p.Cell] {
			return bad("plot %v is not soil or is listed twice", p.Cell)
		}
		seen[p.Cell] = true
		if p.Crop == "" {
			if p.Stage != 0 || p.Days != 0 {
				return bad("plot %v has growth but no crop", p.Cell)
			}
			continue
		}
		crop := g.c.crop(p.Crop)
		if crop == nil || p.Dead || p.Stage < 0 || p.Stage >= crop.Stages || p.Days < 0 || p.Days >= crop.DaysPerStage {
			return bad("plot %v holds an unknown crop or one out of range", p.Cell)
		}
	}
	for id := range s.Friendship {
		if !slices.ContainsFunc(g.c.people, func(p PersonDef) bool { return p.ID == id }) {
			return bad("friendship with unknown person %q", id)
		}
	}
	return nil
}

// restore puts the farm into the state of s, which checkSave accepted, on its morning.
func (g *Game) restore(s *saveFile) {
	bag := must(inventory.NewContainer(g.c.items, bagSize))
	check(bag.Restore(s.Bag))
	g.bag, g.coins, g.water, g.selected = bag, s.Coins, s.Water, s.Selected
	g.plots = map[Cell]*plot{}
	for _, p := range s.Plots {
		pl := &plot{dead: p.Dead}
		if p.Crop != "" {
			pl.crop = &farming.Crop{Kind: p.Crop, Stage: p.Stage, Days: p.Days}
		}
		g.plots[p.Cell] = pl
	}
	g.friendship = map[string]int{}
	maps.Copy(g.friendship, s.Friendship)
	g.clock.Season, g.clock.Day, g.clock.Minute, g.clock.Partial = s.Season, s.Day, g.c.calendar.WakeHour*60, 0
	g.wake()
}
