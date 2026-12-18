package storetest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/storetest"
)

// Run checks any realtime.Store implementation against the shared contract suite.
func ExampleRun() {
	run := func(t *testing.T) {
		storetest.Run(t, func(*testing.T) realtime.Store {
			return realtime.NewMemoryStore()
		})
	}
	_ = run
}
