//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/sqlitestore"
)

// Open creates the SQLite schema and returns a cloudsave.Store; Append adds a version to a slot when its precondition holds.
func ExampleOpen() {
	ctx := context.Background()
	store, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()

	version, err := store.Append(ctx, "acct-1", "main", cloudsave.Write{
		Data:     []byte("level 3, 120 coins"),
		Match:    cloudsave.MatchAny,
		Keep:     1,
		MaxSlots: 4,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	head, err := store.Head(ctx, "acct-1", "main")
	fmt.Println(version.Number, string(head.Data), err)
	// Output: 1 level 3, 120 coins <nil>
}
