package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// savePrefix keys the game's saves in the app's storage.
	savePrefix = "marketgarden"
	// saveSlot is the one slot the game keeps.
	saveSlot = "garden"
	// saveVersion is the version of savedGame's form; raise it with a save.WithMigration when the fields change.
	saveVersion = 2
	// newGameSeed seeds the stream generators drop items from in a new game, so every new game drops the same items for the same taps.
	newGameSeed = 1527
)

// savedGame is the JSON the game keeps in its save slot after every move, tap, sale, hold and order: the board in the merge board format, each generator's charges by its cell, the held items, the energy meter, the drop stream, and the XP, coins and order bar.
type savedGame struct {
	// Board is the board as mergegame.EncodeBoard writes it, YAML with its cells row by row.
	Board   string          `json:"board"`
	Charges []savedCharges  `json:"charges,omitempty"`
	Hold    []savedHoldSlot `json:"hold,omitempty"`
	Energy  idle.MeterState `json:"energy"`
	Random  random.State    `json:"random"`
	XP      int             `json:"xp"`
	Coins   int             `json:"coins"`
	// Orders are the IDs of the orders on the bar, left to right.
	Orders []string `json:"orders"`
	// NextOrder is where the next order is looked for in the orders offered at the player's level.
	NextOrder int `json:"nextOrder"`
}

// savedCharges is the charge meter of the generator on a cell.
type savedCharges struct {
	X     int             `json:"x"`
	Y     int             `json:"y"`
	Meter idle.MeterState `json:"meter"`
}

// savedHoldSlot is an item kept in one slot of the hold area, with its charge meter when it is a generator.
type savedHoldSlot struct {
	Slot  int              `json:"slot"`
	Chain string           `json:"chain"`
	Tier  string           `json:"tier"`
	Meter *idle.MeterState `json:"meter,omitempty"`
}

// holdSlot is one slot of the hold area: an item stashed off the board, with its charge meter when it is a generator.
type holdSlot struct {
	item    mergegame.Item
	charges *idle.Meter
}

// garden is the player's whole game, which the game keeps between runs.
type garden struct {
	board *mergegame.Board
	// charges are the charge meters of the generators on the board, by cell; they move with their generators.
	charges map[mergegame.Cell]*idle.Meter
	// hold are the off-board storage slots.
	hold []holdSlot
	// energy is what tapping a generator spends; it refills on the wall clock.
	energy idle.Meter
	rng    *random.Stream
	xp     int
	coins  int
	// orders are the IDs of the orders on the bar; an empty ID is a slot no order fills.
	orders    [orderSlots]string
	nextOrder int
}

// newGarden returns a new game: the board with the regions of later levels locked and the starting items on it, full energy, and the order bar filled.
func newGarden(d *gameData) *garden {
	l := d.Levels
	b, err := mergegame.NewBoard(l.Board.Width, l.Board.Height)
	if err != nil {
		panic(err)
	}
	for c := range l.lockedAt() {
		if err := b.Lock(c); err != nil {
			panic(err)
		}
	}
	for _, p := range l.Start {
		if err := b.Place(p.Cell, p.Item); err != nil {
			panic(err)
		}
	}
	g := &garden{
		board:   b,
		charges: map[mergegame.Cell]*idle.Meter{},
		hold:    make([]holdSlot, l.Hold),
		energy:  idle.Meter{Max: l.Energy.Max, Interval: l.Energy.Refill, ValueNow: l.Energy.Max},
		rng:     random.New(newGameSeed),
	}
	g.reconcileCharges(d)
	g.fillOrders(d)
	return g
}

// level returns the level g's XP has reached.
func (g *garden) level(d *gameData) int { return d.Levels.LevelFor(g.xp) }

// reconcileCharges gives every generator on the board a meter, a full one when it has none, and drops the meters of cells that no longer hold a generator.
func (g *garden) reconcileCharges(d *gameData) {
	for y := range g.board.Height() {
		for x := range g.board.Width() {
			c := mergegame.Cell{X: x, Y: y}
			gen, ok := d.Generators.Generator(g.board.At(c))
			switch {
			case !ok:
				delete(g.charges, c)
			case g.charges[c] == nil:
				m := gen.Meter()
				g.charges[c] = &m
			}
		}
	}
}

// fillOrders puts an order on every empty slot of the bar: the next offered at the player's level, in data/orders.yaml's order and starting over at its end, that is not on the bar already.
func (g *garden) fillOrders(d *gameData) {
	offered := d.Orders.Offered(g.level(d))
	for slot := range g.orders {
		if g.orders[slot] != "" {
			continue
		}
		for k := range offered {
			o := offered[(g.nextOrder+k)%len(offered)]
			if !slices.Contains(g.orders[:], o.ID) {
				g.orders[slot] = o.ID
				g.nextOrder = (g.nextOrder + k + 1) % len(offered)
				break
			}
		}
	}
}

// snapshot returns g's saved form.
func (g *garden) snapshot() (savedGame, error) {
	board, err := mergegame.EncodeBoard(g.board.State())
	if err != nil {
		return savedGame{}, err
	}
	s := savedGame{
		Board:     string(board),
		Energy:    g.energy.State(),
		Random:    g.rng.State(),
		XP:        g.xp,
		Coins:     g.coins,
		Orders:    append([]string(nil), g.orders[:]...),
		NextOrder: g.nextOrder,
	}
	for c, m := range g.charges {
		s.Charges = append(s.Charges, savedCharges{X: c.X, Y: c.Y, Meter: m.State()})
	}
	slices.SortFunc(s.Charges, func(a, b savedCharges) int { return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X)) })
	for i, h := range g.hold {
		if h.item.IsZero() {
			continue
		}
		sh := savedHoldSlot{Slot: i, Chain: h.item.Chain, Tier: h.item.Tier}
		if h.charges != nil {
			m := h.charges.State()
			sh.Meter = &m
		}
		s.Hold = append(s.Hold, sh)
	}
	return s, nil
}

// restore rebuilds a game from s: the board and hold area must parse and hold only tiers of the chains and match the data's sizes. Orders that data/orders.yaml no longer has leave their slots to be filled again, the regions of levels the XP has reached open, and generators without a meter get a full one.
func restore(d *gameData, s savedGame) (*garden, error) {
	state, err := mergegame.ParseBoard([]byte(s.Board))
	if err != nil {
		return nil, err
	}
	if err := state.Check(d.Chains); err != nil {
		return nil, err
	}
	if state.Width != d.Levels.Board.Width || state.Height != d.Levels.Board.Height {
		return nil, fmt.Errorf("the saved board is %dx%d, data/levels.yaml's %dx%d", state.Width, state.Height, d.Levels.Board.Width, d.Levels.Board.Height)
	}
	b, err := mergegame.RestoreBoard(state)
	if err != nil {
		return nil, err
	}
	if s.XP < 0 || s.Coins < 0 {
		return nil, fmt.Errorf("negative xp %d or coins %d", s.XP, s.Coins)
	}
	g := &garden{
		board:   b,
		charges: map[mergegame.Cell]*idle.Meter{},
		hold:    make([]holdSlot, d.Levels.Hold),
		energy:  idle.Meter{Max: d.Levels.Energy.Max, Interval: d.Levels.Energy.Refill},
		rng:     random.New(newGameSeed),
		xp:      s.XP,
		coins:   s.Coins,
	}
	if err := g.energy.Restore(s.Energy); err != nil {
		return nil, err
	}
	g.rng.SetState(s.Random)
	for _, sc := range s.Charges {
		c := mergegame.Cell{X: sc.X, Y: sc.Y}
		gen, ok := d.Generators.Generator(b.At(c))
		if !ok {
			continue
		}
		m := gen.Meter()
		if err := m.Restore(sc.Meter); err != nil {
			return nil, err
		}
		g.charges[c] = &m
	}
	for _, sh := range s.Hold {
		if len(g.hold) == 0 {
			return nil, fmt.Errorf("hold slot %d is outside an empty hold area", sh.Slot)
		}
		if sh.Slot < 0 || sh.Slot >= len(g.hold) {
			return nil, fmt.Errorf("hold slot %d is outside 0..%d", sh.Slot, len(g.hold)-1)
		}
		if !g.hold[sh.Slot].item.IsZero() {
			return nil, fmt.Errorf("hold slot %d is listed twice", sh.Slot)
		}
		it := mergegame.Item{Chain: sh.Chain, Tier: sh.Tier}
		if _, ok := d.Chains.Tier(it.Chain, it.Tier); !ok {
			return nil, fmt.Errorf("hold slot %d: %s is not a tier of data/chains.yaml", sh.Slot, it)
		}
		slot := holdSlot{item: it}
		if gen, ok := d.Generators.Generator(it); ok {
			m := gen.Meter()
			if sh.Meter != nil {
				if err := m.Restore(*sh.Meter); err != nil {
					return nil, err
				}
			}
			slot.charges = &m
		}
		g.hold[sh.Slot] = slot
	}
	g.reconcileCharges(d)
	for c, lv := range d.Levels.lockedAt() {
		if lv <= g.level(d) && b.IsLocked(c) {
			if err := b.Unlock(c); err != nil {
				return nil, err
			}
		}
	}
	for slot := range min(len(s.Orders), orderSlots) {
		if _, ok := d.order(s.Orders[slot]); ok && !slices.Contains(g.orders[:], s.Orders[slot]) {
			g.orders[slot] = s.Orders[slot]
		}
	}
	g.nextOrder = max(s.NextOrder, 0)
	g.fillOrders(d)
	return g, nil
}

// gardenStore saves the game to a save.Store, a versioned JSON slot in the app's storage on every platform, with a backup copy.
type gardenStore struct {
	store *save.Store
}

// newGardenStore returns a store of the game in storage.
func newGardenStore(storage core.Storage) *gardenStore {
	return &gardenStore{
		store: save.NewStorageStore(
			storage,
			savePrefix,
			save.WithVersion(saveVersion),
			// Version 1 predates the hold area; its JSON decodes with an empty hold slice.
			save.WithMigration(1, func(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }),
		),
	}
}

// Load returns the saved game, or a new one when there is none. Energy and charges refill for the time the app was closed when their meters are read at now. It returns the error of a save it cannot read along with a new game, so the game still starts.
func (s *gardenStore) Load(d *gameData, now time.Time) (*garden, error) {
	var saved savedGame
	var g *garden
	err := s.store.LoadChecked(saveSlot, &saved, func() error {
		var err error
		g, err = restore(d, saved)
		return err
	})
	switch {
	case errors.Is(err, save.ErrNotFound):
		g = newGarden(d)
		err = nil
	case err != nil:
		g = newGarden(d)
	}
	g.energy.Value(now)
	for _, m := range g.charges {
		m.Value(now)
	}
	for _, h := range g.hold {
		if h.charges != nil {
			h.charges.Value(now)
		}
	}
	return g, err
}

// Save writes g.
func (s *gardenStore) Save(g *garden) error {
	snap, err := g.snapshot()
	if err != nil {
		return err
	}
	return s.store.Save(saveSlot, snap)
}
