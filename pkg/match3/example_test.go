package match3_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func ExampleParseLevel() {
	level, err := match3.ParseLevel([]byte(`version: 1
id: intro-01
width: 4
height: 4
colors: [ruby, sapphire, emerald]
seed: 7
moves: 10
goals:
  - kind: score
    target: 300
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	b, err := match3.NewBoard(level, random.New(level.Seed))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%dx%d board, %d moves, initial matches: %d, dead: %v\n",
		b.Width(), b.Height(), b.MovesLeft(), len(b.FindMatches()), b.Dead())

	// A level with an unsupported version is refused.
	_, err = match3.ParseLevel([]byte("version: 2\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 100\n"))
	fmt.Println(err != nil)
	// Output:
	// 4x4 board, 10 moves, initial matches: 0, dead: false
	// true
}

func ExampleBoard_Swap() {
	level := match3.Level{
		Version: 1,
		Width:   4,
		Height:  4,
		Colors:  []string{"ruby", "sapphire", "emerald"},
		Moves:   10,
		Layout: []string{
			"ruby ruby sapphire emerald",
			"emerald sapphire ruby emerald",
			"sapphire emerald sapphire ruby",
			"emerald sapphire ruby emerald",
		},
		Goals: []match3.GoalDoc{{Kind: match3.GoalScore, Target: 300}},
	}
	b, err := match3.NewBoard(level, random.New(1))
	if err != nil {
		fmt.Println(err)
		return
	}

	// Non-adjacent cells never swap.
	bad := b.Swap(match3.Point{X: 0, Y: 0}, match3.Point{X: 2, Y: 0})
	fmt.Println("non-adjacent valid:", bad.Valid)

	// Swapping (2,0) and (2,1) completes a 3-ruby row and resolves gravity + spawns.
	res := b.Swap(match3.Point{X: 2, Y: 0}, match3.Point{X: 2, Y: 1})
	fmt.Printf("valid: %v, first match shape: %s, cleared: %d, moves left: %d\n",
		res.Valid, res.Steps[0].Matches[0].Shape, len(res.Steps[0].Cleared), b.MovesLeft())
	// Output:
	// non-adjacent valid: false
	// valid: true, first match shape: line3, cleared: 3, moves left: 9
}
