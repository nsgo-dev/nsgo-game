package match3_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
)

func TestSimulateDeterministicAndPolicies(t *testing.T) {
	lvl := match3.Level{
		Version: 1,
		Width:   6,
		Height:  6,
		Colors:  []string{"ruby", "sapphire", "emerald", "amber", "amethyst"},
		Moves:   15,
		Goals: []match3.GoalDoc{
			{Kind: match3.GoalScore, Target: 600},
		},
	}

	rep1, err := match3.Simulate(lvl, match3.SimOptions{
		Trials: 12,
		Seed:   42,
		Policy: match3.PolicyBestScore,
	})
	if err != nil {
		t.Fatal(err)
	}
	rep2, err := match3.Simulate(lvl, match3.SimOptions{
		Trials: 12,
		Seed:   42,
		Policy: match3.PolicyBestScore,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep1.Wins != rep2.Wins || rep1.AvgScore != rep2.AvgScore || rep1.MedianMoves != rep2.MedianMoves {
		t.Fatalf("Simulate not deterministic: %+v vs %+v", rep1, rep2)
	}
	if rep1.Trials != 12 || rep1.Wins == 0 {
		t.Fatalf("expected some wins on easy score level: %+v", rep1)
	}

	// Goal-first and random policies both run cleanly on timed levels too.
	timed := lvl
	timed.Moves = 0
	timed.TimeLimit = 30 * time.Second
	repRand, err := match3.Simulate(timed, match3.SimOptions{
		Trials:   5,
		Seed:     99,
		Policy:   match3.PolicyRandom,
		StepTime: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if repRand.Trials != 5 || len(repRand.Runs) != 5 {
		t.Fatalf("unexpected timed simulation report: %+v", repRand)
	}
}

func TestSolveFindsShortestWinningSequenceWithoutMutatingBoard(t *testing.T) {
	// One-move jelly clear puzzle: swapping (1,0) and (1,1) clears ruby row 1 including the jelly at (1,1).
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"ruby", "sapphire", "emerald"},
		Moves:   3,
		Layout: []string{
			"sapphire ruby emerald sapphire",
			"ruby sapphire ruby emerald",
			"emerald ruby sapphire ruby",
			"sapphire emerald ruby sapphire",
		},
		Blockers: []match3.BlockerDoc{
			{X: 1, Y: 1, Kind: match3.BlockerJelly, HP: 1},
		},
		Goals: []match3.GoalDoc{
			{Kind: match3.GoalClearJelly},
		},
	}

	b, err := match3.NewBoard(lvl, random.New(1))
	if err != nil {
		t.Fatal(err)
	}
	before := b.StateKey()

	res := match3.Solve(b, match3.SolveOptions{MaxStates: 500})
	if !res.Solved {
		t.Fatalf("expected puzzle to be solved: %+v", res)
	}
	if len(res.Moves) != 1 {
		t.Fatalf("expected 1-move shortest solution, got %d moves: %+v", len(res.Moves), res.Moves)
	}
	if b.StateKey() != before {
		t.Fatal("Solve mutated caller's board")
	}

	// Replay the returned solution on b and confirm it wins.
	for _, mv := range res.Moves {
		if r := b.Swap(mv.A, mv.B); !r.Valid {
			t.Fatalf("solution move %+v invalid", mv)
		}
	}
	if !b.Won() {
		t.Fatal("board did not win after replaying Solve moves")
	}
}

// match3PuzzleState adapts *match3.Board to playtest.PuzzleState and playtest.PuzzleScorer.
type match3PuzzleState struct {
	board *match3.Board
}

func (s match3PuzzleState) Key() string            { return s.board.StateKey() }
func (s match3PuzzleState) Solved() bool           { return s.board.Won() }
func (s match3PuzzleState) Dead() bool             { return s.board.Lost() || s.board.Dead() }
func (s match3PuzzleState) ProgressScore() float64 { return s.board.GoalProgress() }

func (s match3PuzzleState) Moves() []playtest.PuzzleMove {
	moves := s.board.ValidMoves()
	out := make([]playtest.PuzzleMove, len(moves))
	for i, mv := range moves {
		out[i] = playtest.PuzzleMove(fmt.Sprintf("%d,%d-%d,%d", mv.A.X, mv.A.Y, mv.B.X, mv.B.Y))
	}
	return out
}

func (s match3PuzzleState) Apply(mv playtest.PuzzleMove) (playtest.PuzzleState, bool) {
	var ax, ay, bx, by int
	if _, err := fmt.Sscanf(string(mv), "%d,%d-%d,%d", &ax, &ay, &bx, &by); err != nil {
		return nil, false
	}
	next := s.board.Clone()
	res := next.Swap(match3.Point{X: ax, Y: ay}, match3.Point{X: bx, Y: by})
	if !res.Valid {
		return nil, false
	}
	return match3PuzzleState{board: next}, true
}

func TestPlaytestPuzzleSolverIntegration(t *testing.T) {
	lvl := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"ruby", "sapphire", "emerald"},
		Moves:   3,
		Layout: []string{
			"sapphire ruby emerald sapphire",
			"ruby sapphire ruby emerald",
			"emerald ruby sapphire ruby",
			"sapphire emerald ruby sapphire",
		},
		Blockers: []match3.BlockerDoc{
			{X: 1, Y: 1, Kind: match3.BlockerJelly, HP: 1},
		},
		Goals: []match3.GoalDoc{
			{Kind: match3.GoalClearJelly},
		},
	}
	b, err := match3.NewBoard(lvl, random.New(5))
	if err != nil {
		t.Fatal(err)
	}
	pack, err := playtest.EvaluatePuzzlePack([]playtest.PuzzleLevel{{
		ID:            "jelly-1",
		Name:          "First Jelly",
		Par:           1,
		IntendedMoves: 1,
		Start:         match3PuzzleState{board: b},
	}}, playtest.BotConfig{
		Profile: playtest.ProfilePuzzleSolver,
		Params:  map[string]any{"stateLimit": 500, "maxHumanMoves": 20},
	}, 42)
	if err != nil {
		t.Fatalf("EvaluatePuzzlePack: %v", err)
	}
	if pack.SolvableCount != 1 || pack.Levels[0].Solve.Moves != 1 {
		t.Fatalf("unexpected playtest pack report: %+v", pack)
	}
}
