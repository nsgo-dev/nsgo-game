package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
)

// botSeeds is how many seeded boards the bot plays of each level; a level passes when it wins at least one.
const botSeeds = 8

// TestBotWinsEveryLevel plays every level with match3's goal-first bot, which looks one move ahead for the move that does the most for the goals, over botSeeds boards, and fails when one cannot be won within its moves in any of them: a level change that makes it impossible fails CI. It logs each level's win rate and best final score for tuning the stars.
func TestBotWinsEveryLevel(t *testing.T) {
	for _, id := range Game.Order {
		level := Game.Levels[id]
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			rep, err := match3.Simulate(level, match3.SimOptions{Trials: botSeeds, Seed: 1, Policy: match3.PolicyGoalFirst})
			if err != nil {
				t.Fatal(err)
			}
			best := 0
			for _, run := range rep.Runs {
				if run.Won {
					best = max(best, run.Score+(level.Moves-run.Moves)*leftoverMoveBonus)
				}
			}
			t.Logf("won %d of %d within %d moves, best final score %d", rep.Wins, rep.Trials, level.Moves, best)
			if rep.Wins == 0 {
				t.Fatalf("the bot won none of %d boards within %d moves; give the level more moves or easier goals", rep.Trials, level.Moves)
			}
		})
	}
}
