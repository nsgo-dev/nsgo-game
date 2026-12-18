package match3

import (
	"fmt"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// Policy chooses one move from the board's ranked valid moves during [Simulate].
type Policy func(b *Board, moves []Move, rng *random.Stream) (Move, bool)

// PolicyBestScore picks the highest-scoring legal move (equivalent to [Board.Hint]).
func PolicyBestScore(_ *Board, moves []Move, _ *random.Stream) (Move, bool) {
	if len(moves) == 0 {
		return Move{}, false
	}
	return moves[0], true
}

// PolicyRandom picks a uniformly random legal move from rng.
func PolicyRandom(_ *Board, moves []Move, rng *random.Stream) (Move, bool) {
	if len(moves) == 0 {
		return Move{}, false
	}
	if rng == nil {
		return moves[0], true
	}
	return moves[rng.Intn(len(moves))], true
}

// PolicyGoalFirst evaluates each legal move on a clone and prefers moves that
// increase goal completion progress the most, breaking ties by score.
func PolicyGoalFirst(b *Board, moves []Move, _ *random.Stream) (Move, bool) {
	if b == nil || len(moves) == 0 {
		return Move{}, false
	}
	baseProg := b.GoalProgress()
	best := moves[0]
	bestGain := -1.0
	bestScore := -1
	for _, mv := range moves {
		clone := b.Clone()
		res := clone.Swap(mv.A, mv.B)
		if !res.Valid {
			continue
		}
		gain := clone.GoalProgress() - baseProg
		if clone.Won() {
			return mv, true
		}
		if gain > bestGain || (gain == bestGain && res.TotalScore > bestScore) {
			bestGain = gain
			bestScore = res.TotalScore
			best = mv
		}
	}
	return best, true
}

// SimOptions configures headless level difficulty testing via [Simulate].
type SimOptions struct {
	// Trials is the number of independent seeded runs to execute (default 1).
	Trials int
	// Seed is the base seed from which each trial derives a deterministic stream.
	Seed uint64
	// Policy selects each swap (default PolicyGoalFirst).
	Policy Policy
	// Rules optionally overrides [DefaultRules].
	Rules *RuleSet
	// MaxSwaps caps swaps per trial on time-only levels (default 500).
	MaxSwaps int
	// StepTime is the simulated time elapsed per swap on timed levels (default 2s).
	StepTime time.Duration
}

// TrialResult records the outcome of one simulated playthrough.
type TrialResult struct {
	Seed         uint64
	Won          bool
	Moves        int
	Score        int
	MaxCombo     int
	Reshuffles   int
	GoalProgress float64
}

// SimReport aggregates difficulty metrics across all trials of [Simulate].
type SimReport struct {
	Trials        int
	Wins          int
	Losses        int
	WinRate       float64
	MinMoves      int
	MaxMoves      int
	AvgMoves      float64
	MedianMoves   float64
	MinScore      int
	MaxScore      int
	AvgScore      float64
	AvgReshuffles float64
	AvgMaxCombo   float64
	Runs          []TrialResult
}

// Simulate runs deterministic headless playthroughs of level to measure win rate,
// move distribution, reshuffle frequency, and score spread for level tuning and
// playtest difficulty checks.
func Simulate(level Level, opts SimOptions) (SimReport, error) {
	if err := level.Validate(); err != nil {
		return SimReport{}, err
	}
	trials := opts.Trials
	if trials <= 0 {
		trials = 1
	}
	policy := opts.Policy
	if policy == nil {
		policy = PolicyGoalFirst
	}
	maxSwaps := opts.MaxSwaps
	if maxSwaps <= 0 {
		maxSwaps = 500
	}
	stepTime := opts.StepTime
	if stepTime <= 0 {
		stepTime = 2 * time.Second
	}

	rootRNG := random.New(opts.Seed)
	rep := SimReport{
		Trials: trials,
		Runs:   make([]TrialResult, 0, trials),
	}

	var sumMoves, sumScore, sumReshuffles, sumMaxCombo float64
	moveCounts := make([]int, 0, trials)

	for i := range trials {
		trialRNG := rootRNG.Fork(fmt.Sprintf("trial-%d", i))
		policyRNG := trialRNG.Fork("policy")
		var boardOpts []Option
		if opts.Rules != nil {
			boardOpts = append(boardOpts, WithRules(opts.Rules))
		}
		b, err := NewBoard(level, trialRNG, boardOpts...)
		if err != nil {
			return SimReport{}, err
		}

		for swapCount := 0; !b.Finished() && swapCount < maxSwaps; swapCount++ {
			if b.Dead() {
				if !b.Reshuffle() {
					break
				}
			}
			moves := b.ValidMoves()
			if len(moves) == 0 {
				break
			}
			mv, ok := policy(b, moves, policyRNG)
			if !ok {
				break
			}
			res := b.Swap(mv.A, mv.B)
			if !res.Valid {
				break
			}
			if level.TimeLimit > 0 {
				b.AdvanceTime(stepTime)
			}
		}

		run := TrialResult{
			Seed:         trialRNG.Seed(),
			Won:          b.Won(),
			Moves:        b.TotalSwaps(),
			Score:        b.Score(),
			MaxCombo:     b.MaxCombo(),
			Reshuffles:   b.Reshuffles(),
			GoalProgress: b.GoalProgress(),
		}
		rep.Runs = append(rep.Runs, run)

		if run.Won {
			rep.Wins++
		} else {
			rep.Losses++
		}
		if i == 0 || run.Moves < rep.MinMoves {
			rep.MinMoves = run.Moves
		}
		if i == 0 || run.Moves > rep.MaxMoves {
			rep.MaxMoves = run.Moves
		}
		if i == 0 || run.Score < rep.MinScore {
			rep.MinScore = run.Score
		}
		if i == 0 || run.Score > rep.MaxScore {
			rep.MaxScore = run.Score
		}
		moveCounts = append(moveCounts, run.Moves)
		sumMoves += float64(run.Moves)
		sumScore += float64(run.Score)
		sumReshuffles += float64(run.Reshuffles)
		sumMaxCombo += float64(run.MaxCombo)
	}

	n := float64(trials)
	rep.WinRate = float64(rep.Wins) / n
	rep.AvgMoves = sumMoves / n
	rep.AvgScore = sumScore / n
	rep.AvgReshuffles = sumReshuffles / n
	rep.AvgMaxCombo = sumMaxCombo / n

	slices.Sort(moveCounts)
	mid := len(moveCounts) / 2
	if len(moveCounts)%2 == 1 {
		rep.MedianMoves = float64(moveCounts[mid])
	} else {
		rep.MedianMoves = float64(moveCounts[mid-1]+moveCounts[mid]) / 2
	}
	return rep, nil
}

// SolveOptions bounds headless search in [Solve].
type SolveOptions struct {
	// MaxStates caps distinct board states explored (default 10,000).
	MaxStates int
	// MaxDepth caps swap depth explored (default b.MovesLeft() when > 0, else 25).
	MaxDepth int
	// BeamWidth optionally keeps only the top BeamWidth states per depth ranked by
	// goal progress and score. When 0, Solve performs exact breadth-first search.
	BeamWidth int
	// StepTime is applied via AdvanceTime after each swap on timed levels.
	StepTime time.Duration
}

// SolveResult reports the outcome of [Solve].
type SolveResult struct {
	// Solved is true when a winning swap sequence was found within the search budget.
	Solved bool
	// Moves is the sequence of swaps that wins the board.
	Moves []Move
	// FinalScore is the board score after executing Moves.
	FinalScore int
	// StatesExplored is the number of distinct states visited.
	StatesExplored int
	// HitLimit is true when search terminated early due to MaxStates.
	HitLimit bool
}

// Solve searches deterministically from a snapshot of b (leaving b unchanged)
// for a sequence of swaps that satisfies every level goal. When opts.BeamWidth is 0,
// Solve runs breadth-first search and returns a shortest winning swap sequence.
func Solve(b *Board, opts SolveOptions) SolveResult {
	if b == nil {
		return SolveResult{}
	}
	if b.Won() {
		return SolveResult{Solved: true, FinalScore: b.Score(), StatesExplored: 1}
	}
	if b.Lost() {
		return SolveResult{StatesExplored: 1}
	}

	maxStates := opts.MaxStates
	if maxStates <= 0 {
		maxStates = 10_000
	}
	maxDepth := opts.MaxDepth
	if maxDepth <= 0 {
		if b.MovesLeft() > 0 {
			maxDepth = b.MovesLeft()
		} else {
			maxDepth = 25
		}
	}

	type node struct {
		board  *Board
		parent int
		move   Move
		depth  int
		prog   float64
		score  int
	}

	start := b.Clone()
	visited := make(map[string]struct{}, min(maxStates, 1024))
	visited[start.StateKey()] = struct{}{}

	allNodes := []node{{
		board:  start,
		parent: -1,
		depth:  0,
		prog:   start.GoalProgress(),
		score:  start.Score(),
	}}
	frontier := []int{0}

	reconstruct := func(parentIdx int, lastMove Move) []Move {
		var rev []Move
		rev = append(rev, lastMove)
		for p := parentIdx; p >= 0 && allNodes[p].parent >= 0; p = allNodes[p].parent {
			rev = append(rev, allNodes[p].move)
		}
		slices.Reverse(rev)
		return rev
	}

	for depth := 0; depth < maxDepth && len(frontier) > 0; depth++ {
		var nextFrontier []int
		for _, idx := range frontier {
			cur := allNodes[idx].board
			if cur.Dead() {
				if !cur.Reshuffle() {
					continue
				}
			}
			for _, mv := range cur.ValidMoves() {
				next := cur.Clone()
				res := next.Swap(mv.A, mv.B)
				if !res.Valid {
					continue
				}
				if opts.StepTime > 0 && next.level.TimeLimit > 0 {
					next.AdvanceTime(opts.StepTime)
				}
				if next.Won() {
					return SolveResult{
						Solved:         true,
						Moves:          reconstruct(idx, mv),
						FinalScore:     next.Score(),
						StatesExplored: len(visited),
					}
				}
				if next.Lost() {
					continue
				}
				key := next.StateKey()
				if _, seen := visited[key]; seen {
					continue
				}
				if len(visited) >= maxStates {
					return SolveResult{
						StatesExplored: len(visited),
						HitLimit:       true,
					}
				}
				visited[key] = struct{}{}
				newIdx := len(allNodes)
				allNodes = append(allNodes, node{
					board:  next,
					parent: idx,
					move:   mv,
					depth:  depth + 1,
					prog:   next.GoalProgress(),
					score:  next.Score(),
				})
				nextFrontier = append(nextFrontier, newIdx)
			}
		}

		if opts.BeamWidth > 0 && len(nextFrontier) > opts.BeamWidth {
			slices.SortFunc(nextFrontier, func(i, j int) int {
				ni, nj := allNodes[i], allNodes[j]
				if ni.prog != nj.prog {
					if ni.prog > nj.prog {
						return -1
					}
					return 1
				}
				if ni.score != nj.score {
					if ni.score > nj.score {
						return -1
					}
					return 1
				}
				if i < j {
					return -1
				}
				return 1
			})
			nextFrontier = nextFrontier[:opts.BeamWidth]
		}
		frontier = nextFrontier
	}

	return SolveResult{StatesExplored: len(visited)}
}
