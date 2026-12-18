package storetest_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox/storetest"
)

func ExampleRun() {
	// Called from a store package's test:
	var _ func(*testing.T, func(*testing.T) economy.RecordStore) = storetest.Run
	// Output:
}
