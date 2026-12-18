package match3_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func TestSnapshotRestoreExactContinuation(t *testing.T) {
	lvl := match3.Level{
		Version: 1,
		Width:   6,
		Height:  6,
		Colors:  []string{"ruby", "sapphire", "emerald", "amber", "amethyst"},
		Seed:    12345,
		Moves:   20,
		Blockers: []match3.BlockerDoc{
			{X: 2, Y: 2, Kind: match3.BlockerJelly, HP: 2},
			{X: 3, Y: 3, Kind: match3.BlockerCrate, HP: 1},
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 5000}},
	}

	b, err := match3.NewBoard(lvl, random.New(12345))
	if err != nil {
		t.Fatal(err)
	}

	// Play two moves before snapshotting.
	for range 2 {
		mv, ok := b.Hint()
		if !ok {
			t.Fatal("expected valid hint")
		}
		if res := b.Swap(mv.A, mv.B); !res.Valid {
			t.Fatal("hint swap failed")
		}
	}

	snap := b.Snapshot()

	// Round-trip Snapshot through JSON (as save.Store does).
	encoded, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal(snap): %v", err)
	}
	var decoded match3.Snapshot
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(snap): %v", err)
	}

	// Play 3 more moves on b and record every resolution.
	var wantMoves []match3.Move
	var wantRes []match3.Resolution
	for range 3 {
		if b.Dead() {
			b.Reshuffle()
		}
		mv, ok := b.Hint()
		if !ok {
			break
		}
		wantMoves = append(wantMoves, mv)
		wantRes = append(wantRes, b.Swap(mv.A, mv.B))
	}
	wantKey := b.StateKey()

	// Restore onto a fresh board initialized with a completely different seed.
	restored, err := match3.NewBoard(lvl, random.New(99999))
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Restore(decoded); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	for i, mv := range wantMoves {
		if restored.Dead() {
			restored.Reshuffle()
		}
		got := restored.Swap(mv.A, mv.B)
		if got.TotalScore != wantRes[i].TotalScore || len(got.Steps) != len(wantRes[i].Steps) {
			t.Fatalf("move %d diverged after restore: got score=%d steps=%d, want score=%d steps=%d",
				i, got.TotalScore, len(got.Steps), wantRes[i].TotalScore, len(wantRes[i].Steps))
		}
	}
	if restored.StateKey() != wantKey {
		t.Fatalf("final state diverged after restore:\ngot:  %s\nwant: %s", restored.StateKey(), wantKey)
	}
}

func TestRestoreRejectsInvalidSnapshotsWithoutMutatingBoard(t *testing.T) {
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"ruby", "sapphire", "emerald"},
		Moves:   10,
		Goals:   []match3.GoalDoc{{Kind: match3.GoalScore, Target: 500}},
	}
	b, err := match3.NewBoard(lvl, random.New(7))
	if err != nil {
		t.Fatal(err)
	}
	origKey := b.StateKey()

	good := b.Snapshot()

	badVersion := good
	badVersion.Version = 99

	badDims := good
	badDims.Width = 5

	badCells := good
	badCells.Cells = good.Cells[:4]

	badColor := b.Snapshot()
	badColor.Cells[0].Piece.Color = 99

	badBlocker := b.Snapshot()
	badBlocker.Cells[0].Blocker = match3.Blocker{Kind: match3.BlockerKind("lava"), HP: 1}

	badHole := b.Snapshot()
	badHole.Cells[0] = match3.Cell{Hole: true}

	badCratePiece := b.Snapshot()
	badCratePiece.Cells[0] = match3.Cell{
		Piece:   match3.Piece{Color: 1},
		Blocker: match3.Blocker{Kind: match3.BlockerCrate, HP: 1},
	}

	badItemColor := b.Snapshot()
	badItemColor.Cells[0] = match3.Cell{
		Piece: match3.Piece{Color: 1, Item: true},
	}

	for name, snap := range map[string]match3.Snapshot{
		"version":    badVersion,
		"dims":       badDims,
		"cells":      badCells,
		"color":      badColor,
		"blocker":    badBlocker,
		"hole":       badHole,
		"cratePiece": badCratePiece,
		"itemColor":  badItemColor,
	} {
		err := b.Restore(snap)
		if !errors.Is(err, match3.ErrInvalidSnapshot) {
			t.Fatalf("%s: got err=%v, want ErrInvalidSnapshot", name, err)
		}
		if b.StateKey() != origKey {
			t.Fatalf("%s: Restore mutated board on error", name)
		}
	}
}
