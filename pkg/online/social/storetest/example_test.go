package storetest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/storetest"
)

// Store implementations call Run from a test function with a factory returning an empty social.Store.
// Run needs the *testing.T of a running test, so this example is compiled but not run.
func ExampleRun() {
	testMemoryStore := func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) social.Store { return social.NewMemoryStore() })
	}
	_ = testMemoryStore
}

// GroupStore implementations call RunGroups the same way, with a factory returning an empty social.GroupStore.
func ExampleRunGroups() {
	testMemoryGroupStore := func(t *testing.T) {
		storetest.RunGroups(t, func(t *testing.T) social.GroupStore { return social.NewMemoryGroupStore() })
	}
	_ = testMemoryGroupStore
}
