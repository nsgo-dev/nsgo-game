package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"go.yaml.in/yaml/v3"
)

// The game's data files, in data/: the merge chains, the generators, the orders, and the board, energy and level curve.
var (
	//go:embed data/chains.yaml
	chainsYAML []byte
	//go:embed data/generators.yaml
	generatorsYAML []byte
	//go:embed data/orders.yaml
	ordersYAML []byte
	//go:embed data/levels.yaml
	levelsYAML []byte
)

// Game is everything the game reads from its data files.
var Game = mustLoadGameData()

// gameData is the game's parsed data files.
type gameData struct {
	// Chains is data/chains.yaml: every item is a tier of one of its chains, generators included.
	Chains mergegame.Document
	// Generators is data/generators.yaml: which items drop others when tapped, for how much energy and how often.
	Generators mergegame.Generators
	// Orders is data/orders.yaml: what the order bar asks for and what each order pays.
	Orders mergegame.Orders
	// Levels is data/levels.yaml: the board, the energy meter, the items a new game starts with and the level curve.
	Levels Levels
}

func mustLoadGameData() *gameData {
	d, err := loadGameData(chainsYAML, generatorsYAML, ordersYAML, levelsYAML)
	if err != nil {
		panic(err)
	}
	return d
}

// loadGameData parses the four data files and checks that they agree: every generator, output, order, starting item and reward is a tier of the chains, and the game has a color for every chain.
func loadGameData(chains, generators, orders, levels []byte) (*gameData, error) {
	var d gameData
	var err error
	if d.Chains, err = mergegame.Parse(chains); err != nil {
		return nil, fmt.Errorf("data/chains.yaml: %w", err)
	}
	if len(d.Chains.Chains) > len(chainColors) {
		return nil, fmt.Errorf("data/chains.yaml: %d chains, the game draws at most %d", len(d.Chains.Chains), len(chainColors))
	}
	if d.Generators, err = mergegame.ParseGenerators(generators); err != nil {
		return nil, fmt.Errorf("data/generators.yaml: %w", err)
	}
	if err := d.Generators.Check(d.Chains); err != nil {
		return nil, fmt.Errorf("data/generators.yaml: %w", err)
	}
	if d.Orders, err = mergegame.ParseOrders(orders); err != nil {
		return nil, fmt.Errorf("data/orders.yaml: %w", err)
	}
	if err := d.Orders.Check(d.Chains); err != nil {
		return nil, fmt.Errorf("data/orders.yaml: %w", err)
	}
	if len(d.Orders.Offered(1)) < orderSlots {
		return nil, fmt.Errorf("data/orders.yaml: %d orders at level 1, the order bar needs at least %d", len(d.Orders.Offered(1)), orderSlots)
	}
	if d.Levels, err = ParseLevels(levels); err != nil {
		return nil, err
	}
	if err := d.Levels.Check(d.Chains); err != nil {
		return nil, err
	}
	return &d, nil
}

// isGenerator reports whether it is one of the generators.
func (d *gameData) isGenerator(it mergegame.Item) bool {
	_, ok := d.Generators.Generator(it)
	return ok
}

// chainIndex returns the position of chain id in data/chains.yaml, which picks its color.
func (d *gameData) chainIndex(id string) int {
	for i, c := range d.Chains.Chains {
		if c.ID == id {
			return i
		}
	}
	return 0
}

// tierIndex returns the position of it's tier in its chain, from 0, and the chain's length.
func (d *gameData) tierIndex(it mergegame.Item) (int, int) {
	for _, c := range d.Chains.Chains {
		if c.ID != it.Chain {
			continue
		}
		for i, t := range c.Tiers {
			if t.ID == it.Tier {
				return i, len(c.Tiers)
			}
		}
	}
	return 0, 1
}

// order returns the order with id.
func (d *gameData) order(id string) (mergegame.Order, bool) {
	for _, o := range d.Orders.Orders {
		if o.ID == id {
			return o, true
		}
	}
	return mergegame.Order{}, false
}

// itemName is the name the game shows for it: its tier's id in words, such as "Tea set" for tea-set.
func itemName(it mergegame.Item) string { return words(it.Tier) }

// words turns an id such as tea-party into "Tea party".
func words(id string) string {
	s := strings.ReplaceAll(id, "-", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// LevelsVersion is the version of data/levels.yaml's format.
const LevelsVersion = 1

// maxHoldSlots is the largest hold area data/levels.yaml may declare.
const maxHoldSlots = 8

// Levels is data/levels.yaml: the board's size, the energy meter, the hold area's size, the items a new game starts with, and the levels a player reaches with XP from orders, each opening regions of the board and paying energy and items.
type Levels struct {
	// Version is LevelsVersion.
	Version int `yaml:"version"`
	// Board is the board's size in cells.
	Board BoardSize `yaml:"board"`
	// Energy is the meter generator taps spend.
	Energy Energy `yaml:"energy"`
	// Hold is how many storage slots the hold area has, from 0 to maxHoldSlots.
	Hold int `yaml:"hold,omitempty"`
	// Start are the items a new game starts with, each on an open cell.
	Start []mergegame.Placed `yaml:"start"`
	// Levels are the levels after level 1, in order: level 2 first.
	Levels []Level `yaml:"levels"`
}

// BoardSize is the board's width and height in cells.
type BoardSize struct {
	Width  int `yaml:"width"`
	Height int `yaml:"height"`
}

// Energy is the player's energy meter: it holds Max, a new game starts full, and one unit comes back every Refill below Max, also while the game is closed.
type Energy struct {
	Max    int           `yaml:"max"`
	Refill time.Duration `yaml:"refill"`
}

// Level is one level of the curve: the total XP that reaches it, the regions of the board it opens, and the energy and items it gives. The items go on the cells it opens.
type Level struct {
	Level  int              `yaml:"level"`
	XP     int              `yaml:"xp"`
	Unlock []Region         `yaml:"unlock,omitempty"`
	Energy int              `yaml:"energy,omitempty"`
	Items  []mergegame.Item `yaml:"items,omitempty"`
}

// Region is a rectangle of cells, from its top left cell.
type Region struct {
	X      int `yaml:"x"`
	Y      int `yaml:"y"`
	Width  int `yaml:"width"`
	Height int `yaml:"height"`
}

// Cells returns r's cells row by row.
func (r Region) Cells() []mergegame.Cell {
	var out []mergegame.Cell
	for y := r.Y; y < r.Y+r.Height; y++ {
		for x := r.X; x < r.X+r.Width; x++ {
			out = append(out, mergegame.Cell{X: x, Y: y})
		}
	}
	return out
}

// Cells returns the cells l opens, row by row within each region.
func (l Level) Cells() []mergegame.Cell {
	var out []mergegame.Cell
	for _, r := range l.Unlock {
		out = append(out, r.Cells()...)
	}
	return out
}

// ParseLevels decodes and validates data/levels.yaml, refusing unknown fields, more than one document and any version but LevelsVersion.
func ParseLevels(data []byte) (Levels, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var l Levels
	if err := dec.Decode(&l); err != nil {
		if errors.Is(err, io.EOF) {
			return Levels{}, errors.New("data/levels.yaml: the file is empty")
		}
		return Levels{}, fmt.Errorf("data/levels.yaml: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Levels{}, errors.New("data/levels.yaml: the file holds more than one document")
	}
	if err := l.Validate(); err != nil {
		return Levels{}, err
	}
	return l, nil
}

// EncodeLevels writes l in the canonical form data/levels.yaml is kept in: fields in declaration order, two-space indents, no comments.
func EncodeLevels(l Levels) ([]byte, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Validate reports the first problem with l that does not need the chains: sizes, the energy meter, the curve's order, regions inside the board that do not overlap, starting items on distinct open cells, and no level giving more items than it opens cells for.
func (l Levels) Validate() error {
	const file = "data/levels.yaml"
	if l.Version != LevelsVersion {
		return fmt.Errorf("%s: version %d, want %d", file, l.Version, LevelsVersion)
	}
	w, h := l.Board.Width, l.Board.Height
	if w < 1 || h < 1 || w > mergegame.MaxBoardSide || h > mergegame.MaxBoardSide {
		return fmt.Errorf("%s: board %dx%d, want 1x1 to %dx%d", file, w, h, mergegame.MaxBoardSide, mergegame.MaxBoardSide)
	}
	if l.Energy.Max < 1 {
		return fmt.Errorf("%s: energy.max %d, want at least 1", file, l.Energy.Max)
	}
	if l.Energy.Refill <= 0 || l.Energy.Refill%time.Second != 0 {
		return fmt.Errorf("%s: energy.refill %s, want a positive whole number of seconds such as 2m0s", file, l.Energy.Refill)
	}
	if l.Hold < 0 || l.Hold > maxHoldSlots {
		return fmt.Errorf("%s: hold %d, want 0 to %d", file, l.Hold, maxHoldSlots)
	}
	inside := func(c mergegame.Cell) bool { return c.X >= 0 && c.Y >= 0 && c.X < w && c.Y < h }
	locked := map[mergegame.Cell]int{}
	prevXP := 0
	for i, lv := range l.Levels {
		at := fmt.Sprintf("%s: levels[%d]", file, i)
		if lv.Level != i+2 {
			return fmt.Errorf("%s: level %d, want %d: list the levels in order from 2", at, lv.Level, i+2)
		}
		if lv.XP <= prevXP {
			return fmt.Errorf("%s: xp %d, want more than the level before's %d", at, lv.XP, prevXP)
		}
		prevXP = lv.XP
		if lv.Energy < 0 {
			return fmt.Errorf("%s: energy %d is negative", at, lv.Energy)
		}
		for ri, r := range lv.Unlock {
			if r.Width < 1 || r.Height < 1 || !inside(mergegame.Cell{X: r.X, Y: r.Y}) || !inside(mergegame.Cell{X: r.X + r.Width - 1, Y: r.Y + r.Height - 1}) {
				return fmt.Errorf("%s: unlock[%d] is not a rectangle inside the %dx%d board", at, ri, w, h)
			}
			for _, c := range r.Cells() {
				if prev, ok := locked[c]; ok {
					return fmt.Errorf("%s: unlock[%d] opens %s, which level %d already opens", at, ri, c, prev)
				}
				locked[c] = lv.Level
			}
		}
		if len(lv.Items) > len(lv.Cells()) {
			return fmt.Errorf("%s: %d items but only %d cells opened to put them on", at, len(lv.Items), len(lv.Cells()))
		}
		for ii, it := range lv.Items {
			if it.Chain == "" || it.Tier == "" {
				return fmt.Errorf("%s: items[%d] needs a chain and a tier", at, ii)
			}
		}
	}
	seen := map[mergegame.Cell]bool{}
	for i, p := range l.Start {
		at := fmt.Sprintf("%s: start[%d]", file, i)
		if !inside(p.Cell) {
			return fmt.Errorf("%s: %s is outside the %dx%d board", at, p.Cell, w, h)
		}
		if lv, ok := locked[p.Cell]; ok {
			return fmt.Errorf("%s: %s opens at level %d; start items go on cells open at level 1", at, p.Cell, lv)
		}
		if seen[p.Cell] {
			return fmt.Errorf("%s: two items on %s", at, p.Cell)
		}
		seen[p.Cell] = true
		if p.Item.Chain == "" || p.Item.Tier == "" {
			return fmt.Errorf("%s: needs a chain and a tier", at)
		}
	}
	return nil
}

// Check reports the first starting item or reward of l that is not a tier of chains.
func (l Levels) Check(chains mergegame.Document) error {
	for i, p := range l.Start {
		if _, ok := chains.Tier(p.Item.Chain, p.Item.Tier); !ok {
			return fmt.Errorf("data/levels.yaml: start[%d]: %s is not a tier of data/chains.yaml", i, p.Item)
		}
	}
	for i, lv := range l.Levels {
		for ii, it := range lv.Items {
			if _, ok := chains.Tier(it.Chain, it.Tier); !ok {
				return fmt.Errorf("data/levels.yaml: levels[%d].items[%d]: %s is not a tier of data/chains.yaml", i, ii, it)
			}
		}
	}
	return nil
}

// LevelFor returns the level a player with xp in total has reached.
func (l Levels) LevelFor(xp int) int {
	level := 1
	for _, lv := range l.Levels {
		if xp >= lv.XP {
			level = lv.Level
		}
	}
	return level
}

// span returns the total XP that reached level and the total that reaches the next, which is 0 at the last level.
func (l Levels) span(level int) (from, to int) {
	for _, lv := range l.Levels {
		if lv.Level == level {
			from = lv.XP
		}
		if lv.Level == level+1 {
			to = lv.XP
		}
	}
	return from, to
}

// level returns the curve's entry for level, which level 1 has none of.
func (l Levels) level(level int) (Level, bool) {
	for _, lv := range l.Levels {
		if lv.Level == level {
			return lv, true
		}
	}
	return Level{}, false
}

// lockedAt returns the level each cell that starts locked opens at.
func (l Levels) lockedAt() map[mergegame.Cell]int {
	out := map[mergegame.Cell]int{}
	for _, lv := range l.Levels {
		for _, c := range lv.Cells() {
			out[c] = lv.Level
		}
	}
	return out
}
