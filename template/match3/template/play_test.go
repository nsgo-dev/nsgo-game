package main

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
)

const firstLevel = "meadow-01"

// specials counts the board's special gems of kind, or every kind when kind is SpecialNone.
func specials(b *match3.Board, kind match3.SpecialKind) int {
	n := 0
	for _, c := range b.Snapshot().Cells {
		if c.Piece.Special != match3.SpecialNone && (kind == match3.SpecialNone || c.Piece.Special == kind) {
			n++
		}
	}
	return n
}

// TestBoostersChangeTheStartingBoard checks each booster: the line and area boosters each turn one plain gem into their special, and the moves booster adds its moves; the same seed and boosters give the same board.
func TestBoostersChangeTheStartingBoard(t *testing.T) {
	plain, err := newAttempt(Game, firstLevel, 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := specials(plain.board, match3.SpecialNone); n != 0 {
		t.Fatalf("a board without boosters starts with %d specials", n)
	}
	level := Game.Levels[firstLevel]
	line, _ := newAttempt(Game, firstLevel, 7, []string{boosterLine})
	if n := specials(line.board, match3.SpecialLineH) + specials(line.board, match3.SpecialLineV); n != 1 || specials(line.board, match3.SpecialNone) != 1 {
		t.Fatalf("the line booster made %d line gems", n)
	}
	area, _ := newAttempt(Game, firstLevel, 7, []string{boosterArea})
	if n := specials(area.board, match3.SpecialArea); n != 1 {
		t.Fatalf("the area booster made %d bombs", n)
	}
	moves, _ := newAttempt(Game, firstLevel, 7, []string{boosterMoves})
	if got := moves.board.MovesLeft(); got != level.Moves+3 {
		t.Fatalf("the moves booster left %d moves, want %d", got, level.Moves+3)
	}
	all, _ := newAttempt(Game, firstLevel, 7, []string{boosterMoves, boosterArea, boosterLine})
	again, _ := newAttempt(Game, firstLevel, 7, []string{boosterLine, boosterArea, boosterMoves})
	if !reflect.DeepEqual(all.board.Snapshot(), again.board.Snapshot()) {
		t.Fatal("the same seed and boosters gave two boards")
	}
	if got := all.boosters; !reflect.DeepEqual(got, []string{boosterLine, boosterArea, boosterMoves}) {
		t.Fatalf("boosters applied in order %v, want economy.yaml's", got)
	}
	if specials(all.board, match3.SpecialNone) != 2 || all.board.MovesLeft() != level.Moves+3 {
		t.Fatal("all three boosters did not all apply")
	}
	if _, err := newAttempt(Game, "no-such-level", 1, nil); err == nil {
		t.Fatal("started a level that does not exist")
	}
}

// runOut leaves a's board with no moves and its goals unmet, as the last move of a lost attempt does.
func runOut(t *testing.T, a *attempt) {
	t.Helper()
	s := a.board.Snapshot()
	s.MovesLeft = 0
	if err := a.board.Restore(s); err != nil {
		t.Fatal(err)
	}
}

// TestContinueAddsMovesToALostAttempt checks the out-of-moves offer: refused while moves are left, and adding moves to a lost attempt so it plays on.
func TestContinueAddsMovesToALostAttempt(t *testing.T) {
	a, err := newAttempt(Game, firstLevel, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.outOfMoves() || a.continueWith(5) == nil {
		t.Fatal("continued an attempt with moves left")
	}
	runOut(t, a)
	if !a.outOfMoves() || a.stars() != 0 {
		t.Fatal("an attempt with no moves and its goals unmet is not lost")
	}
	if err := a.continueWith(5); err != nil {
		t.Fatal(err)
	}
	if a.outOfMoves() || a.board.MovesLeft() != 5 || a.continues != 1 {
		t.Fatalf("after continuing: lost %v, %d moves, %d continues", a.outOfMoves(), a.board.MovesLeft(), a.continues)
	}
	mv, ok := a.board.Hint()
	if !ok || !a.board.Swap(mv.A, mv.B).Valid {
		t.Fatal("the continued board takes no move")
	}
}

// TestStarsCountMovesLeft checks that a win's final score adds leftoverMoveBonus for each move left, and its stars follow the manifest's thresholds, at least one.
func TestStarsCountMovesLeft(t *testing.T) {
	a, _ := newAttempt(Game, firstLevel, 1, nil)
	target := Game.Levels[firstLevel].Goals[0].Target
	stars := Game.spec(firstLevel).Stars
	for _, tc := range []struct {
		score, moves, want int
	}{
		{target, 0, 1},
		{int(stars.Two), 0, 2},
		{int(stars.Two) - 2*leftoverMoveBonus, 2, 2},
		{int(stars.Three) - leftoverMoveBonus, 1, 3},
	} {
		s := a.board.Snapshot()
		s.Score, s.MovesLeft = tc.score, tc.moves
		if err := a.board.Restore(s); err != nil {
			t.Fatal(err)
		}
		if !a.board.Won() {
			t.Fatalf("score %d did not win", tc.score)
		}
		if got := a.finalScore(); got != tc.score+tc.moves*leftoverMoveBonus {
			t.Errorf("final score of %d with %d moves left = %d", tc.score, tc.moves, got)
		}
		if got := a.stars(); got != tc.want {
			t.Errorf("score %d with %d moves left earned %d stars, want %d", tc.score, tc.moves, got, tc.want)
		}
	}
}

func TestGoalTexts(t *testing.T) {
	level := Game.Levels["meadow-10"]
	for _, tc := range []struct {
		goal match3.GoalProgress
		want string
	}{
		{match3.GoalProgress{Goal: match3.GoalDoc{Kind: match3.GoalScore}, Current: 10, Target: 20}, "Score 10/20"},
		{match3.GoalProgress{Goal: match3.GoalDoc{Kind: match3.GoalCollect, Color: "ruby"}, Current: 3, Target: 18}, "Ruby 3/18"},
		{match3.GoalProgress{Goal: match3.GoalDoc{Kind: match3.GoalClearJelly}, Current: 1, Target: 6}, "Jelly 1/6"},
		{match3.GoalProgress{Goal: match3.GoalDoc{Kind: match3.GoalClearBlocker, Blocker: match3.BlockerIce}, Current: 0, Target: 5}, "Ice 0/5"},
	} {
		if got := goalText(tc.goal); got != tc.want {
			t.Errorf("goalText = %q, want %q", got, tc.want)
		}
	}
	if got := goalBrief(level, level.Goals[1]); got != "Clear 6 jelly" {
		t.Errorf("goalBrief of meadow-10's jelly = %q", got)
	}
}
