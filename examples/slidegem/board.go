package main

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

//go:embed level.yaml
var slideGemLevelYAML []byte

var slideGemLevel = mustParseSlideGemLevel()

func mustParseSlideGemLevel() match3.Level {
	lvl, err := match3.ParseLevel(slideGemLevelYAML)
	if err != nil {
		panic("slidegem: invalid embedded level.yaml: " + err.Error())
	}
	return lvl
}

const (
	// BoardSize is the width and height of the square SlideGem board.
	BoardSize = 6
	// GemKinds is the number of distinct gem types on the board.
	GemKinds = 6
)

// GemKind identifies one of the 6 gem varieties (or GemNone for an empty/colorless cell).
type GemKind int8

const (
	GemNone GemKind = -1
	GemRuby GemKind = iota
	GemSapphire
	GemEmerald
	GemAmber
	GemAmethyst
	GemPearl
)

// GemNames maps each GemKind to its sprite atlas frame name.
var GemNames = [GemKinds]string{
	"gem_ruby",
	"gem_sapphire",
	"gem_emerald",
	"gem_amber",
	"gem_amethyst",
	"gem_pearl",
}

// Cell is a zero-based (Row, Col) coordinate on the 6x6 board.
type Cell struct {
	Row int
	Col int
}

func cellToPoint(c Cell) match3.Point {
	return match3.Point{X: c.Col, Y: c.Row}
}

func pointToCell(p match3.Point) Cell {
	return Cell{Row: p.Y, Col: p.X}
}

func pieceGemKind(p match3.Piece) GemKind {
	if p.Color < 1 || p.Color > GemKinds {
		return GemNone
	}
	return GemKind(p.Color - 1)
}

// Move is a swap between two adjacent cells.
type Move struct {
	A Cell
	B Cell
}

// Board wraps a deterministic *match3.Board configured from level.yaml.
type Board struct {
	Seed  uint64
	Inner *match3.Board
}

// NewBoard creates a deterministic seeded 6x6 match3 board with no initial
// matches and at least one guaranteed valid move.
func NewBoard(seed uint64) *Board {
	// The move budget comes from vars.yaml (initial_moves) so a playground edit changes both the HUD and the board.
	return NewBoardWithMoves(seed, InitialMoves)
}

// NewBoardWithMoves creates a deterministic seeded 6x6 match3 board with a
// custom move budget (used for rewarded bonus-move continues).
func NewBoardWithMoves(seed uint64, moves int) *Board {
	lvl := slideGemLevel
	if moves > 0 {
		lvl.Moves = moves
	}
	inner, err := match3.NewBoard(lvl, random.New(seed))
	if err != nil {
		panic("slidegem: new board: " + err.Error())
	}
	return &Board{
		Seed:  seed,
		Inner: inner,
	}
}

// InBounds reports whether c lies inside the 6x6 board.
func InBounds(c Cell) bool {
	return c.Row >= 0 && c.Row < BoardSize && c.Col >= 0 && c.Col < BoardSize
}

// Adjacent reports whether a and b are orthogonally adjacent in-bounds cells.
func Adjacent(a, b Cell) bool {
	if !InBounds(a) || !InBounds(b) {
		return false
	}
	return match3.Adjacent(cellToPoint(a), cellToPoint(b))
}

// At returns the gem kind at c, or GemNone if empty, colorless, or out of bounds.
func (b *Board) At(c Cell) GemKind {
	if !InBounds(c) {
		return GemNone
	}
	return pieceGemKind(b.Inner.PieceAt(cellToPoint(c)))
}

// PieceAt returns the full match3.Piece (including Special) at c.
func (b *Board) PieceAt(c Cell) match3.Piece {
	return b.Inner.PieceAt(cellToPoint(c))
}

// Score returns the cumulative score.
func (b *Board) Score() int { return b.Inner.Score() }

// MovesLeft returns the remaining moves.
func (b *Board) MovesLeft() int { return b.Inner.MovesLeft() }

// GameOver reports whether the run has finished (out of moves or level won).
func (b *Board) GameOver() bool { return b.Inner.Finished() }

// WouldMatch reports whether swapping a and bCell is a valid move.
func (b *Board) WouldMatch(a, bCell Cell) bool {
	return b.Inner.CanSwap(cellToPoint(a), cellToPoint(bCell))
}

// Swap resolves a swap on the underlying match3.Board and returns its step-by-step Resolution.
func (b *Board) Swap(a, bCell Cell) match3.Resolution {
	return b.Inner.Swap(cellToPoint(a), cellToPoint(bCell))
}

// FindHint returns the highest-scoring valid move from match3.Board.Hint.
func (b *Board) FindHint() (Move, bool) {
	mv, ok := b.Inner.Hint()
	if !ok {
		return Move{}, false
	}
	return Move{A: pointToCell(mv.A), B: pointToCell(mv.B)}, true
}

// EnsurePlayable reshuffles the board if deadlocked while active.
func (b *Board) EnsurePlayable() bool {
	return b.Inner.EnsurePlayable()
}

// GridSnapshot returns a 6x6 copy of the current gem kinds for comparison in tests.
func (b *Board) GridSnapshot() [BoardSize][BoardSize]GemKind {
	var grid [BoardSize][BoardSize]GemKind
	for r := range BoardSize {
		for c := range BoardSize {
			grid[r][c] = b.At(Cell{Row: r, Col: c})
		}
	}
	return grid
}
