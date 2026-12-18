package match3

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// SnapshotVersion is the Snapshot schema version this package reads and writes.
const SnapshotVersion = 1

// ErrInvalidSnapshot reports a [Snapshot] rejected by [Board.Restore].
var ErrInvalidSnapshot = errors.New("match3: invalid snapshot")

// Snapshot is a JSON- and YAML-serializable point-in-time capture of a [Board],
// including its RNG stream state so restoring resumes bit-identical cascades.
type Snapshot struct {
	// Version must equal SnapshotVersion.
	Version int `json:"version" yaml:"version"`
	// Width and Height must match the target Board's dimensions.
	Width  int `json:"width" yaml:"width"`
	Height int `json:"height" yaml:"height"`
	// Cells holds all Width*Height cells in row-major order.
	Cells []Cell `json:"cells" yaml:"cells"`
	// Score is the cumulative score.
	Score int `json:"score" yaml:"score"`
	// MovesLeft is the remaining swap budget.
	MovesLeft int `json:"movesLeft" yaml:"movesLeft"`
	// TimeLeft is the remaining time budget on timed levels.
	TimeLeft time.Duration `json:"timeLeft,omitempty" yaml:"timeLeft,omitempty"`
	// MaxCombo is the highest cascade combo depth reached.
	MaxCombo int `json:"maxCombo,omitempty" yaml:"maxCombo,omitempty"`
	// TotalMatches is the total number of match groups cleared.
	TotalMatches int `json:"totalMatches,omitempty" yaml:"totalMatches,omitempty"`
	// TotalSwaps is the total number of completed swaps.
	TotalSwaps int `json:"totalSwaps,omitempty" yaml:"totalSwaps,omitempty"`
	// Reshuffles is the number of deadlock reshuffles performed.
	Reshuffles int `json:"reshuffles,omitempty" yaml:"reshuffles,omitempty"`
	// Collected maps 1-based color IDs to cleared piece counts.
	Collected map[int]int `json:"collected,omitempty" yaml:"collected,omitempty"`
	// BlockersCleared maps blocker kinds to destroyed counts.
	BlockersCleared map[BlockerKind]int `json:"blockersCleared,omitempty" yaml:"blockersCleared,omitempty"`
	// ItemsCollected is the number of bring-down items delivered to exits.
	ItemsCollected int `json:"itemsCollected,omitempty" yaml:"itemsCollected,omitempty"`
	// RNG captures the exact random.Stream state.
	RNG random.State `json:"rng" yaml:"rng"`
}

// Snapshot returns a deep copy of b's state that shares no memory with b.
func (b *Board) Snapshot() Snapshot {
	if b == nil {
		return Snapshot{}
	}
	s := Snapshot{
		Version:        SnapshotVersion,
		Width:          b.width,
		Height:         b.height,
		Cells:          slices.Clone(b.cells),
		Score:          b.score,
		MovesLeft:      b.movesLeft,
		TimeLeft:       b.timeLeft,
		MaxCombo:       b.maxCombo,
		TotalMatches:   b.totalMatches,
		TotalSwaps:     b.totalSwaps,
		Reshuffles:     b.reshuffles,
		ItemsCollected: b.itemsCollected,
		RNG:            b.rng.State(),
	}
	if len(b.collected) > 0 {
		s.Collected = maps.Clone(b.collected)
	}
	if len(b.blockersCleared) > 0 {
		s.BlockersCleared = maps.Clone(b.blockersCleared)
	}
	return s
}

// Restore validates s and atomically replaces b's runtime state with s.
// If s is invalid, b is left unchanged and an error wrapping [ErrInvalidSnapshot] is returned.
func (b *Board) Restore(s Snapshot) error {
	if b == nil {
		return fmt.Errorf("%w: nil board", ErrInvalidSnapshot)
	}
	if s.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d (want %d)", ErrInvalidSnapshot, s.Version, SnapshotVersion)
	}
	if s.Width != b.width || s.Height != b.height {
		return fmt.Errorf("%w: dimensions %dx%d do not match board %dx%d", ErrInvalidSnapshot, s.Width, s.Height, b.width, b.height)
	}
	if len(s.Cells) != b.width*b.height {
		return fmt.Errorf("%w: cell count %d, want %d", ErrInvalidSnapshot, len(s.Cells), b.width*b.height)
	}
	if s.Score < 0 || s.MovesLeft < 0 || s.TimeLeft < 0 || s.MaxCombo < 0 || s.TotalMatches < 0 || s.TotalSwaps < 0 || s.Reshuffles < 0 || s.ItemsCollected < 0 {
		return fmt.Errorf("%w: negative counter in snapshot", ErrInvalidSnapshot)
	}

	maxColor := len(b.level.Colors)
	for i, c := range s.Cells {
		x, y := i%b.width, i/b.width
		if c.Hole != b.level.IsHole(x, y) {
			return fmt.Errorf("%w: cell (%d,%d) hole=%v does not match level mask", ErrInvalidSnapshot, x, y, c.Hole)
		}
		if c.Jelly < 0 {
			return fmt.Errorf("%w: cell %d has negative jelly %d", ErrInvalidSnapshot, i, c.Jelly)
		}
		if c.Blocker.HP < 0 {
			return fmt.Errorf("%w: cell %d has negative blocker hp %d", ErrInvalidSnapshot, i, c.Blocker.HP)
		}
		if c.Blocker.HP > 0 {
			switch c.Blocker.Kind {
			case BlockerIce, BlockerChain, BlockerCrate:
			default:
				return fmt.Errorf("%w: cell %d has invalid foreground blocker kind %q", ErrInvalidSnapshot, i, c.Blocker.Kind)
			}
			if c.Blocker.Kind == BlockerCrate && !c.Piece.Empty() {
				return fmt.Errorf("%w: crate cell %d cannot hold a piece", ErrInvalidSnapshot, i)
			}
		} else if c.Blocker.Kind != BlockerNone {
			return fmt.Errorf("%w: cell %d has blocker kind %q with zero hp", ErrInvalidSnapshot, i, c.Blocker.Kind)
		}
		if c.Piece.Color < 0 || c.Piece.Color > maxColor {
			return fmt.Errorf("%w: cell %d has out-of-range color %d (max %d)", ErrInvalidSnapshot, i, c.Piece.Color, maxColor)
		}
		if c.Piece.Item && (c.Piece.Color != 0 || c.Piece.Special != SpecialNone) {
			return fmt.Errorf("%w: bring-down item at cell %d cannot have color or special", ErrInvalidSnapshot, i)
		}
		if c.Hole && (!c.Piece.Empty() || c.Jelly > 0 || c.Blocker.HP > 0) {
			return fmt.Errorf("%w: hole cell %d cannot hold a piece or blocker", ErrInvalidSnapshot, i)
		}
	}

	collected := make(map[int]int, len(s.Collected))
	for k, v := range s.Collected {
		if k < 1 || k > maxColor || v < 0 {
			return fmt.Errorf("%w: invalid collected entry %d=%d", ErrInvalidSnapshot, k, v)
		}
		collected[k] = v
	}
	blockersCleared := make(map[BlockerKind]int, len(s.BlockersCleared))
	for k, v := range s.BlockersCleared {
		switch k {
		case BlockerJelly, BlockerIce, BlockerChain, BlockerCrate:
		default:
			return fmt.Errorf("%w: invalid blockersCleared kind %q", ErrInvalidSnapshot, k)
		}
		if v < 0 {
			return fmt.Errorf("%w: negative blockersCleared count for %q: %d", ErrInvalidSnapshot, k, v)
		}
		blockersCleared[k] = v
	}

	b.cells = slices.Clone(s.Cells)
	b.score = s.Score
	b.movesLeft = s.MovesLeft
	b.timeLeft = s.TimeLeft
	b.maxCombo = s.MaxCombo
	b.totalMatches = s.TotalMatches
	b.totalSwaps = s.TotalSwaps
	b.reshuffles = s.Reshuffles
	b.collected = collected
	b.blockersCleared = blockersCleared
	b.itemsCollected = s.ItemsCollected
	b.rng.SetState(s.RNG)
	return nil
}
