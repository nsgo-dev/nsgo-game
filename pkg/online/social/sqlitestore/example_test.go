//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlitestore"
)

// Open migrates the social schema in SQLite and returns a social.Store.
func ExampleOpen() {
	ctx := context.Background()
	store, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()

	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	_, _ = store.AddFriend(ctx, "ana", "ben", social.AddLimits{MaxFriends: 100}, now)
	res, _ := store.AddFriend(ctx, "ben", "ana", social.AddLimits{MaxFriends: 100}, now)
	page, _ := store.Friends(ctx, "ana", social.StateFriend, "", 10)
	fmt.Println(res, len(page.Edges), page.Edges[0].Other)
	// Output: accepted 1 ben
}
