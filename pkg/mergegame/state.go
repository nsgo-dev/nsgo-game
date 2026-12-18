package mergegame

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// BoardVersion is the current board state YAML schema version.
const BoardVersion = 1

// fixBoard is the fix of a board state error that names none of its own.
const fixBoard = "fix the board state YAML"

// BoardState is a [Board] in the versioned form a game saves after every move, in a save slot or a file of its own. [Board.State] writes its lists row by row from the top left, so the same board always saves the same bytes.
type BoardState struct {
	// Version is the format version and must be BoardVersion.
	Version int `yaml:"version"`
	// Width is the number of columns, from 1 to MaxBoardSide.
	Width int `yaml:"width"`
	// Height is the number of rows, from 1 to MaxBoardSide.
	Height int `yaml:"height"`
	// Locked lists the locked cells, each once, none of them holding an item.
	Locked []Cell `yaml:"locked,omitempty"`
	// Items lists the cells that hold an item, each once.
	Items []Placed `yaml:"items,omitempty"`
	// Sale is the last sale, which an undo takes back, or nil when there is none.
	Sale *Sale `yaml:"sale,omitempty"`
}

// Placed is an item on a cell.
type Placed struct {
	// Cell is where the item is.
	Cell Cell `yaml:",inline"`
	// Item is the item.
	Item Item `yaml:",inline"`
}

// State returns b's saved form.
func (b *Board) State() BoardState {
	s := BoardState{Version: BoardVersion, Width: b.width, Height: b.height}
	for i, it := range b.items {
		c := Cell{X: i % b.width, Y: i / b.width}
		if b.locked[i] {
			s.Locked = append(s.Locked, c)
		}
		if !it.IsZero() {
			s.Items = append(s.Items, Placed{Cell: c, Item: it})
		}
	}
	if b.sale != nil {
		sale := *b.sale
		s.Sale = &sale
	}
	return s
}

// RestoreBoard returns the board s describes. It does not check that the items exist; see [BoardState.Check].
func RestoreBoard(s BoardState) (*Board, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	b, err := NewBoard(s.Width, s.Height)
	if err != nil {
		return nil, err
	}
	for _, c := range s.Locked {
		b.locked[c.Y*b.width+c.X] = true
	}
	for _, p := range s.Items {
		b.items[p.Cell.Y*b.width+p.Cell.X] = p.Item
	}
	if s.Sale != nil {
		sale := *s.Sale
		b.sale = &sale
	}
	return b, nil
}

// ParseBoard decodes and validates one board state YAML document. Its errors are *loaderr.Error values naming the field at fault.
func ParseBoard(data []byte) (BoardState, error) {
	var s BoardState
	if err := decodeYAML(data, &s, "board state", fixBoard); err != nil {
		return BoardState{}, err
	}
	if err := s.Validate(); err != nil {
		return BoardState{}, loaderr.Locate(err, "", data, fixBoard)
	}
	return s, nil
}

// EncodeBoard validates s and writes its YAML representation. Lists keep their order, so encode what [Board.State] returns to save the same bytes for the same board.
func EncodeBoard(s BoardState) ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML("", s)
}

// Validate reports whether s has a supported version, a valid size, and cells on the board that are each locked or filled at most once, never both.
func (s BoardState) Validate() error {
	if s.Version != BoardVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", BoardVersion), "mergegame: unsupported board version %d, want %d", s.Version, BoardVersion)
	}
	if s.Width < 1 || s.Width > MaxBoardSide {
		return loaderr.Errorf("width", fmt.Sprintf("set width from 1 to %d", MaxBoardSide), "mergegame: board width %d is out of range", s.Width)
	}
	if s.Height < 1 || s.Height > MaxBoardSide {
		return loaderr.Errorf("height", fmt.Sprintf("set height from 1 to %d", MaxBoardSide), "mergegame: board height %d is out of range", s.Height)
	}
	inside := func(c Cell) bool { return c.X >= 0 && c.Y >= 0 && c.X < s.Width && c.Y < s.Height }
	locked := map[Cell]bool{}
	for i, c := range s.Locked {
		field := loaderr.Path("locked", i)
		if !inside(c) {
			return loaderr.Errorf(field, "name a cell on the board", "%w: locked %s", ErrOutside, c)
		}
		if locked[c] {
			return loaderr.Errorf(field, "list each locked cell once", "mergegame: cell %s is locked twice", c)
		}
		locked[c] = true
	}
	filled := map[Cell]bool{}
	for i, p := range s.Items {
		field := loaderr.Path("items", i)
		if !inside(p.Cell) {
			return loaderr.Errorf(field, "name a cell on the board", "%w: item on %s", ErrOutside, p.Cell)
		}
		if filled[p.Cell] {
			return loaderr.Errorf(field, "keep one item per cell", "mergegame: cell %s holds two items", p.Cell)
		}
		if locked[p.Cell] {
			return loaderr.Errorf(field, "unlock the cell or move the item", "%w: item on locked %s", ErrLocked, p.Cell)
		}
		filled[p.Cell] = true
		if err := p.Item.validate(field); err != nil {
			return err
		}
	}
	if s.Sale != nil {
		if !inside(s.Sale.Cell) {
			return loaderr.Errorf("sale", "name a cell on the board", "%w: sale on %s", ErrOutside, s.Sale.Cell)
		}
		if err := s.Sale.Item.validate("sale"); err != nil {
			return err
		}
		if s.Sale.Value < 0 {
			return loaderr.Errorf("sale.value", "set value to 0 or more", "mergegame: sale has negative value %d", s.Sale.Value)
		}
	}
	return nil
}

// Check reports the first item or sale of s that is not a tier of chains, as a *loaderr.Error naming its field.
func (s BoardState) Check(chains Document) error {
	for i, p := range s.Items {
		if err := p.Item.check(chains, loaderr.Path("items", i)); err != nil {
			return err
		}
	}
	if s.Sale != nil {
		return s.Sale.Item.check(chains, "sale")
	}
	return nil
}
