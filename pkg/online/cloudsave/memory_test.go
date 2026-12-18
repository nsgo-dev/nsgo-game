package cloudsave_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/storetest"
)

func TestMemoryStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) cloudsave.Store { return cloudsave.NewMemoryStore() })
}
