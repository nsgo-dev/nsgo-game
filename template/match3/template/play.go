package main

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// leftoverMoveBonus is what each move left when a level is won adds to its final score, which the stars are counted from.
const leftoverMoveBonus = 250

// attempt is one try at a level: its board, the boosters bought for it and the continues taken. It holds the rules only; the game draws and animates it.
type attempt struct {
	id    string
	spec  progression.LevelSpec
	board *match3.Board
	// boosters are the booster IDs bought before the level, in economy.yaml's order.
	boosters []string
	// continues counts the out-of-moves offers taken.
	continues int
}

// newAttempt starts level id with seed: a board filled from the seed, with the bought boosters applied. Each booster's placement comes from its own stream forked from the seed, so the board is the same for the same seed and boosters.
func newAttempt(d *gameData, id string, seed uint64, boosters []string) (*attempt, error) {
	level, ok := d.Levels[id]
	if !ok {
		return nil, fmt.Errorf("no level %q", id)
	}
	b, err := match3.NewBoard(level, random.New(seed))
	if err != nil {
		return nil, err
	}
	a := &attempt{id: id, spec: d.spec(id), board: b}
	rng := random.New(seed).Fork("boosters")
	for _, bst := range d.Economy.Boosters {
		if !slices.Contains(boosters, bst.ID) {
			continue
		}
		if err := a.applyBooster(bst, rng); err != nil {
			return nil, err
		}
		a.boosters = append(a.boosters, bst.ID)
	}
	return a, nil
}

// applyBooster changes the starting board for b: a line booster turns a plain gem into a line gem, an area booster one into a bomb, and a moves booster adds moves. match3.Board has no API to place a piece or add moves, so the change goes through a snapshot.
func (a *attempt) applyBooster(b Booster, rng *random.Stream) error {
	s := a.board.Snapshot()
	switch b.ID {
	case boosterMoves:
		s.MovesLeft += b.Moves
	case boosterLine, boosterArea:
		var plain []int
		for i, c := range s.Cells {
			if c.CanSwap() && c.Piece.Color > 0 && c.Piece.Special == match3.SpecialNone && !c.Piece.Item {
				plain = append(plain, i)
			}
		}
		if len(plain) == 0 {
			return nil
		}
		i := plain[rng.Intn(len(plain))]
		kind := match3.SpecialArea
		if b.ID == boosterLine {
			kind = match3.SpecialLineH
			if rng.Intn(2) == 1 {
				kind = match3.SpecialLineV
			}
		}
		s.Cells[i].Piece.Special = kind
	}
	return a.board.Restore(s)
}

// outOfMoves reports whether the attempt has lost by running out of moves, the moment the continue offer is made.
func (a *attempt) outOfMoves() bool { return a.board.Lost() }

// continueWith adds moves to a lost attempt so play goes on.
func (a *attempt) continueWith(moves int) error {
	if !a.board.Lost() {
		return fmt.Errorf("level %s has not run out of moves", a.id)
	}
	s := a.board.Snapshot()
	s.MovesLeft += moves
	if err := a.board.Restore(s); err != nil {
		return err
	}
	a.continues++
	return nil
}

// finalScore is the board's score plus the bonus for moves left, once the level is won.
func (a *attempt) finalScore() int {
	if !a.board.Won() {
		return a.board.Score()
	}
	return a.board.Score() + a.board.MovesLeft()*leftoverMoveBonus
}

// stars returns the stars a win earns from the final score, at least one; a lost attempt earns none.
func (a *attempt) stars() int {
	if !a.board.Won() {
		return 0
	}
	return max(a.spec.StarsFor(float64(a.finalScore())), 1)
}

// goalText describes one goal and the progress made on it, such as "Ruby 12/18".
func goalText(g match3.GoalProgress) string {
	switch g.Goal.Kind {
	case match3.GoalScore:
		return fmt.Sprintf("Score %d/%d", g.Current, g.Target)
	case match3.GoalCollect:
		return fmt.Sprintf("%s %d/%d", titleCase(g.Goal.Color), g.Current, g.Target)
	case match3.GoalClearJelly:
		return fmt.Sprintf("Jelly %d/%d", g.Current, g.Target)
	case match3.GoalClearBlocker:
		return fmt.Sprintf("%s %d/%d", titleCase(string(g.Goal.Blocker)), g.Current, g.Target)
	}
	return fmt.Sprintf("%s %d/%d", g.Goal.Kind, g.Current, g.Target)
}

// titleCase capitalizes the first letter of an ASCII name such as a color.
func titleCase(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

// goalBrief describes a goal before play, such as "Collect 18 ruby".
func goalBrief(l match3.Level, g match3.GoalDoc) string {
	switch g.Kind {
	case match3.GoalScore:
		return fmt.Sprintf("Score %d", g.Target)
	case match3.GoalCollect:
		return fmt.Sprintf("Collect %d %s", g.Target, g.Color)
	case match3.GoalClearJelly:
		n := 0
		for _, b := range l.Blockers {
			if b.Kind == match3.BlockerJelly {
				n++
			}
		}
		return fmt.Sprintf("Clear %d jelly", n)
	case match3.GoalClearBlocker:
		return fmt.Sprintf("Break %d %s", g.Target, g.Blocker)
	}
	return string(g.Kind)
}
