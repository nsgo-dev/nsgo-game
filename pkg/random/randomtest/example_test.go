package randomtest_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/random/randomtest"
)

// printTB stands in for the *testing.T a test passes, printing the failure instead of failing.
type printTB struct{ testing.TB }

func (printTB) Helper() {}

func (printTB) Fatalf(format string, args ...any) { fmt.Printf(format+"\n", args...) }

// AssertDeterministic plays a seeded simulation several times from scratch and fails the test when a run ends differently from the first. A seeded random.Stream passes; a counter that leaks between runs fails.
func ExampleAssertDeterministic() {
	var t testing.TB = printTB{}
	randomtest.AssertDeterministic(t, 3, func() int {
		s := random.New(42)
		return s.IntRange(1, 100)
	})

	leaked := 0
	randomtest.AssertDeterministic(t, 3, func() int {
		leaked++
		return leaked
	})
	// Output:
	// non-deterministic result on run 1:
	// run 0: 1
	// run 1: 2
}

// AssertDeterministicSteps steps independent runs side by side and reports the first step where they differ.
func ExampleAssertDeterministicSteps() {
	var t testing.TB = printTB{}
	runs := 0
	randomtest.AssertDeterministicSteps(t, 10, func() func(step int) int {
		run := runs
		runs++
		return func(step int) int {
			if step < 4 {
				return step
			}
			return step + run
		}
	}, nil)
	// Output:
	// simulation diverged at step 4:
	// run A: 4
	// run B: 5
}
