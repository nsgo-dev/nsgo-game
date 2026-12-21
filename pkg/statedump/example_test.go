package statedump_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/statedump"
)

func Example() {
	fmt.Println(statedump.FormatVersion)
	// Output: 1
}

// Bisect binary-searches two simulations to isolate the exact first diverged step and returns the statedump.Diff of the changed field.
func ExampleBisect() {
	rec := &replay.Recording{Version: replay.FormatVersion, Seed: 1, Rate: 60, TotalSteps: 32}
	makeSim := func(bugStep int) func(uint64, replay.ActionSource) (statedump.Sim, error) {
		return func(_ uint64, src replay.ActionSource) (statedump.Sim, error) {
			step, score := 0, 0
			return statedump.Sim{
				Step: func(time.Duration) {
					src.Step()
					step++
					score++
					if bugStep > 0 && step == bugStep {
						score += 5
					}
				},
				Source: statedump.Source{
					Values: func() map[string]any { return map[string]any{"score": score} },
				},
			}, nil
		}
	}
	res, err := statedump.Bisect(rec, makeSim(0), makeSim(19))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(res.Diverged, res.Step, strings.Contains(res.Diff, "-  score: 19\n+  score: 24\n"))
	// Output:
	// true 19 true
}
