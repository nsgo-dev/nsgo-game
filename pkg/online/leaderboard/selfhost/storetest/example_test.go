package storetest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/storetest"
)

// A ranker implementation's tests call Run from a test function with a function that opens an empty ranker, and Run checks it against the Ranker contract in subtests. Run needs the *testing.T of a running test, so this example is compiled but not run.
func ExampleRun() {
	testMemoryRanker := func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker { return selfhost.NewMemoryRanker(nil) })
	}
	_ = testMemoryRanker
}
