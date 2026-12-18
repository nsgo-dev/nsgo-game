package selfhost_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/storetest"
)

func TestMemoryRankerContract(t *testing.T) {
	t.Run("in-memory", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker {
			return selfhost.NewMemoryRanker(nil)
		})
	})
	t.Run("memory-store", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker {
			return selfhost.NewMemoryRanker(selfhost.NewMemoryStore())
		})
	})
	t.Run("file-store", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker {
			f, err := selfhost.OpenFileStore(t.TempDir(), selfhost.FileStoreOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() })
			return selfhost.NewMemoryRanker(f)
		})
	})
}
