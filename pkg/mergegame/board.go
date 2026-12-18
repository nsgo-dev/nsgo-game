package mergegame

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// MaxBoardSide is the largest width or height of a [Board].
const MaxBoardSide = 64

// Errors that [Board] methods return, wrapped with the cell or item at fault.
var (
	// ErrOutside reports a cell outside the board.
	ErrOutside = errors.New("mergegame: cell outside the board")
	// ErrLocked reports a locked cell where the action needs an unlocked one.
	ErrLocked = errors.New("mergegame: cell is locked")
	// ErrEmpty reports an empty cell where the action needs an item.
	ErrEmpty = errors.New("mergegame: cell is empty")
	// ErrOccupied reports a cell that holds an item where the action needs an empty one.
	ErrOccupied = errors.New("mergegame: cell is occupied")
	// ErrBoardFull reports that no unlocked cell is free for a new item.
	ErrBoardFull = errors.New("mergegame: board is full")
	// ErrUnknownItem reports an item that is not a tier of the chains.
	ErrUnknownItem = errors.New("mergegame: item is not in the chains")
	// ErrNotGenerator reports a tap on a cell that does not hold the generator's item.
	ErrNotGenerator = errors.New("mergegame: cell does not hold the generator")
	// ErrNoEnergy reports a tap the player's energy cannot pay for.
	ErrNoEnergy = errors.New("mergegame: not enough energy")
	// ErrNoCharge reports a tap on a generator whose charges are spent.
	ErrNoCharge = errors.New("mergegame: generator is recharging")
	// ErrMissingItems reports an order the board does not hold every item of.
	ErrMissingItems = errors.New("mergegame: board lacks the order's items")
	// ErrNoSale reports an undo with no sale to undo.
	ErrNoSale = errors.New("mergegame: no sale to undo")
)

// Item is one board item: a tier of a chain. The zero Item is an empty cell.
type Item struct {
	// Chain is the ID of the item's chain.
	Chain string `yaml:"chain" schema:"required,minLength=1"`
	// Tier is the ID of the item's tier in Chain.
	Tier string `yaml:"tier" schema:"required,minLength=1"`
}

// IsZero reports whether it is the zero Item, an empty cell.
func (it Item) IsZero() bool { return it == Item{} }

// String returns it as "chain/tier".
func (it Item) String() string { return it.Chain + "/" + it.Tier }

// validate reports whether it names a chain and a tier with valid IDs, naming field's chain or tier.
func (it Item) validate(field string) error {
	if !validID(it.Chain) {
		return loaderr.Errorf(loaderr.Join(field, "chain"), "write a non-empty chain id without surrounding spaces", "mergegame: %s has an invalid chain id %q", field, it.Chain)
	}
	if !validID(it.Tier) {
		return loaderr.Errorf(loaderr.Join(field, "tier"), "write a non-empty tier id without surrounding spaces", "mergegame: %s has an invalid tier id %q", field, it.Tier)
	}
	return nil
}

// check reports whether it is a tier of chains, naming field's tier.
func (it Item) check(chains Document, field string) error {
	if _, ok := chains.Tier(it.Chain, it.Tier); !ok {
		return loaderr.Errorf(loaderr.Join(field, "tier"), "name a tier of a chain in the chains document", "%w: %s", ErrUnknownItem, it)
	}
	return nil
}

// Cell is a board position, X from the left and Y from the top, both from 0.
type Cell struct {
	// X is the column.
	X int `yaml:"x"`
	// Y is the row.
	Y int `yaml:"y"`
}

// String returns c as "(x,y)".
func (c Cell) String() string { return fmt.Sprintf("(%d,%d)", c.X, c.Y) }

// MoveKind is what a [Board.Move] did.
type MoveKind uint8

const (
	// Moved put the item on an empty cell.
	Moved MoveKind = iota
	// Merged combined two equal items into the next tier on the target cell.
	Merged
	// Swapped exchanged two items that do not merge.
	Swapped
)

// String returns the kind's name, such as "merged".
func (k MoveKind) String() string {
	switch k {
	case Moved:
		return "moved"
	case Merged:
		return "merged"
	case Swapped:
		return "swapped"
	}
	return fmt.Sprintf("MoveKind(%d)", uint8(k))
}

// Move is the result of a [Board.Move].
type Move struct {
	// Kind is what the move did.
	Kind MoveKind
	// Item is the item on the target cell afterwards: the merged tier after a merge.
	Item Item
}

// Sale is an item the player sold, where it was and what it paid.
type Sale struct {
	// Cell is where the item was.
	Cell Cell `yaml:",inline"`
	// Item is the sold item.
	Item Item `yaml:",inline"`
	// Value is what the sale paid, the tier's value, which an undo takes back.
	Value int `yaml:"value"`
}

// Board is a grid of cells that each hold at most one item, some of them locked until the game opens them, and the last sale, which [Board.UndoSell] takes back. The zero Board has no cells; make one with [NewBoard] or [RestoreBoard].
type Board struct {
	width, height int
	items         []Item
	locked        []bool
	sale          *Sale
}

// NewBoard returns an empty board of width by height unlocked cells, each from 1 to MaxBoardSide.
func NewBoard(width, height int) (*Board, error) {
	if width < 1 || width > MaxBoardSide || height < 1 || height > MaxBoardSide {
		return nil, fmt.Errorf("mergegame: board size %dx%d is outside 1x1 to %dx%d", width, height, MaxBoardSide, MaxBoardSide)
	}
	return &Board{width: width, height: height, items: make([]Item, width*height), locked: make([]bool, width*height)}, nil
}

// Width returns the number of columns.
func (b *Board) Width() int { return b.width }

// Height returns the number of rows.
func (b *Board) Height() int { return b.height }

// Contains reports whether c is on the board.
func (b *Board) Contains(c Cell) bool {
	return c.X >= 0 && c.Y >= 0 && c.X < b.width && c.Y < b.height
}

// index returns c's index in b.items, or an error wrapping ErrOutside.
func (b *Board) index(c Cell) (int, error) {
	if !b.Contains(c) {
		return 0, fmt.Errorf("%w: %s", ErrOutside, c)
	}
	return c.Y*b.width + c.X, nil
}

// At returns the item on c, the zero Item when c is empty or outside the board.
func (b *Board) At(c Cell) Item {
	i, err := b.index(c)
	if err != nil {
		return Item{}
	}
	return b.items[i]
}

// IsLocked reports whether c is a locked cell of the board.
func (b *Board) IsLocked(c Cell) bool {
	i, err := b.index(c)
	return err == nil && b.locked[i]
}

// Lock locks the empty cell c, so no item can enter it until [Board.Unlock].
func (b *Board) Lock(c Cell) error {
	i, err := b.index(c)
	if err != nil {
		return err
	}
	if !b.items[i].IsZero() {
		return fmt.Errorf("%w: %s holds %s", ErrOccupied, c, b.items[i])
	}
	b.locked[i] = true
	return nil
}

// Unlock opens c, as reaching a level does for a board region. Unlocking an unlocked cell does nothing.
func (b *Board) Unlock(c Cell) error {
	i, err := b.index(c)
	if err != nil {
		return err
	}
	b.locked[i] = false
	return nil
}

// Place puts it on the empty unlocked cell c.
func (b *Board) Place(c Cell, it Item) error {
	i, err := b.free(c)
	if err != nil {
		return err
	}
	if err := it.validate("item"); err != nil {
		return err
	}
	b.items[i] = it
	return nil
}

// Remove takes the item off c and returns it.
func (b *Board) Remove(c Cell) (Item, error) {
	i, err := b.held(c)
	if err != nil {
		return Item{}, err
	}
	it := b.items[i]
	b.items[i] = Item{}
	return it, nil
}

// free returns the index of c when it is an empty unlocked cell.
func (b *Board) free(c Cell) (int, error) {
	i, err := b.index(c)
	if err != nil {
		return 0, err
	}
	if b.locked[i] {
		return 0, fmt.Errorf("%w: %s", ErrLocked, c)
	}
	if !b.items[i].IsZero() {
		return 0, fmt.Errorf("%w: %s holds %s", ErrOccupied, c, b.items[i])
	}
	return i, nil
}

// held returns the index of c when it holds an item.
func (b *Board) held(c Cell) (int, error) {
	i, err := b.index(c)
	if err != nil {
		return 0, err
	}
	if b.items[i].IsZero() {
		return 0, fmt.Errorf("%w: %s", ErrEmpty, c)
	}
	return i, nil
}

// FreeCellNear returns the empty unlocked cell closest to c, by straight-line distance and then by row and column, so the same board always gives the same cell. It reports false when the board has no free cell. c may lie outside the board.
func (b *Board) FreeCellNear(c Cell) (Cell, bool) {
	best, found, bestDist := Cell{}, false, 0
	for y := range b.height {
		for x := range b.width {
			i := y*b.width + x
			if b.locked[i] || !b.items[i].IsZero() {
				continue
			}
			dx, dy := x-c.X, y-c.Y
			if d := dx*dx + dy*dy; !found || d < bestDist {
				best, found, bestDist = Cell{X: x, Y: y}, true, d
			}
		}
	}
	return best, found
}

// Count returns how many cells hold it.
func (b *Board) Count(it Item) int {
	n := 0
	for _, x := range b.items {
		if x == it {
			n++
		}
	}
	return n
}

// Move drags the item on from onto to, as the player does: onto an empty cell it moves, onto an equal item below its chain's last tier the two merge into the next tier on to, and onto any other item the two swap. Neither cell may be locked, and from must hold an item that is a tier of chains.
func (b *Board) Move(chains Document, from, to Cell) (Move, error) {
	fi, err := b.held(from)
	if err != nil {
		return Move{}, err
	}
	ti, err := b.index(to)
	if err != nil {
		return Move{}, err
	}
	if b.locked[fi] {
		return Move{}, fmt.Errorf("%w: %s", ErrLocked, from)
	}
	if b.locked[ti] {
		return Move{}, fmt.Errorf("%w: %s", ErrLocked, to)
	}
	if fi == ti {
		return Move{}, fmt.Errorf("mergegame: move from %s onto itself", from)
	}
	it := b.items[fi]
	if _, ok := chains.Tier(it.Chain, it.Tier); !ok {
		return Move{}, fmt.Errorf("%w: %s on %s", ErrUnknownItem, it, from)
	}
	target := b.items[ti]
	switch {
	case target.IsZero():
		b.items[ti], b.items[fi] = it, Item{}
		return Move{Kind: Moved, Item: it}, nil
	case target == it:
		if next, ok := chains.Next(it.Chain, it.Tier); ok {
			merged := Item{Chain: it.Chain, Tier: next.ID}
			b.items[ti], b.items[fi] = merged, Item{}
			return Move{Kind: Merged, Item: merged}, nil
		}
	}
	b.items[ti], b.items[fi] = it, target
	return Move{Kind: Swapped, Item: it}, nil
}

// Sell removes the item on c and returns the sale, whose Value is the item's tier value in chains. The sale replaces the previous one as what [Board.UndoSell] takes back.
func (b *Board) Sell(chains Document, c Cell) (Sale, error) {
	i, err := b.held(c)
	if err != nil {
		return Sale{}, err
	}
	it := b.items[i]
	tier, ok := chains.Tier(it.Chain, it.Tier)
	if !ok {
		return Sale{}, fmt.Errorf("%w: %s on %s", ErrUnknownItem, it, c)
	}
	s := Sale{Cell: c, Item: it, Value: tier.Value}
	b.items[i] = Item{}
	b.sale = &s
	return s, nil
}

// LastSale returns the sale [Board.UndoSell] would take back. It reports false when there is none.
func (b *Board) LastSale() (Sale, bool) {
	if b.sale == nil {
		return Sale{}, false
	}
	return *b.sale, true
}

// UndoSell puts the last sold item back, on its cell when that is still free and otherwise on the free cell nearest to it, and returns the sale with the cell it went to; the caller takes back the sale's Value. Only the last sale can be undone, once.
func (b *Board) UndoSell() (Sale, error) {
	if b.sale == nil {
		return Sale{}, ErrNoSale
	}
	s := *b.sale
	c, ok := s.Cell, true
	if _, err := b.free(c); err != nil {
		c, ok = b.FreeCellNear(s.Cell)
	}
	if !ok {
		return Sale{}, ErrBoardFull
	}
	b.items[c.Y*b.width+c.X] = s.Item
	b.sale = nil
	s.Cell = c
	return s, nil
}

// Fill takes the items order o asks for off the board, choosing cells row by row from the top left, and returns the cells it emptied. When the board lacks any of them it changes nothing and returns an error wrapping ErrMissingItems. The caller pays o.Coins and o.XP.
func (b *Board) Fill(o Order) ([]Cell, error) {
	if err := b.lacks(o); err != nil {
		return nil, err
	}
	var taken []Cell
	for _, req := range o.Items {
		left := req.Count
		for i := 0; left > 0; i++ {
			if b.items[i] == req.Item {
				b.items[i] = Item{}
				taken = append(taken, Cell{X: i % b.width, Y: i / b.width})
				left--
			}
		}
	}
	return taken, nil
}

// CanFill reports whether the board holds every item order o asks for.
func (b *Board) CanFill(o Order) bool { return b.lacks(o) == nil }

// lacks reports, as an error wrapping ErrMissingItems, the first item of o the board holds fewer of than o asks for in all its requests together, so an order that lists an item twice cannot take more than the board holds.
func (b *Board) lacks(o Order) error {
	need := map[Item]int{}
	for _, req := range o.Items {
		need[req.Item] += req.Count
	}
	for _, req := range o.Items {
		if have := b.Count(req.Item); have < need[req.Item] {
			return fmt.Errorf("%w: order %q needs %d of %s, board holds %d", ErrMissingItems, o.ID, need[req.Item], req.Item, have)
		}
	}
	return nil
}

// Tap taps the generator gen on cell at at time now: it spends gen.Energy from energy and one charge from charges, picks one of gen's outputs by weight with rng, and places it on the free cell nearest to at, which it returns with the item. It spends nothing and returns an error wrapping ErrNotGenerator, ErrBoardFull, ErrNoEnergy or ErrNoCharge when the tap cannot happen. energy may be nil when gen.Energy is 0; charges is the generator's meter, as [Generator.Meter] makes it.
func (b *Board) Tap(at Cell, gen Generator, energy, charges *idle.Meter, rng *random.Stream, now time.Time) (Cell, Item, error) {
	i, err := b.held(at)
	if err != nil {
		return Cell{}, Item{}, err
	}
	if b.items[i] != gen.Item {
		return Cell{}, Item{}, fmt.Errorf("%w: %s holds %s, not %s", ErrNotGenerator, at, b.items[i], gen.Item)
	}
	weights := make([]float64, len(gen.Outputs))
	for k, out := range gen.Outputs {
		if out.Weight < 1 {
			return Cell{}, Item{}, fmt.Errorf("mergegame: generator %s output %s has weight %d", gen.Item, out.Item, out.Weight)
		}
		weights[k] = float64(out.Weight)
	}
	if len(weights) == 0 {
		return Cell{}, Item{}, fmt.Errorf("mergegame: generator %s has no outputs", gen.Item)
	}
	dest, ok := b.FreeCellNear(at)
	if !ok {
		return Cell{}, Item{}, ErrBoardFull
	}
	if gen.Energy > 0 && (energy == nil || energy.Value(now) < gen.Energy) {
		return Cell{}, Item{}, fmt.Errorf("%w: %s needs %d", ErrNoEnergy, gen.Item, gen.Energy)
	}
	if charges.Value(now) < 1 {
		return Cell{}, Item{}, fmt.Errorf("%w: %s", ErrNoCharge, gen.Item)
	}
	if gen.Energy > 0 {
		energy.Spend(gen.Energy, now)
	}
	charges.Spend(1, now)
	out := gen.Outputs[rng.WeightedIndex(weights)].Item
	b.items[dest.Y*b.width+dest.X] = out
	return dest, out, nil
}
