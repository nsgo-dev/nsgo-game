//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/sqlitestore"
)

// Open creates a SQLite-backed realtime notification store.
func ExampleOpen() {
	ctx := context.Background()
	store, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = store.Close() }()

	n, err := store.Save(ctx, realtime.Notification{
		To:         "ana",
		Code:       realtime.CodeFriendRequest,
		Subject:    "New friend request",
		Sender:     "ben",
		Persistent: true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	page, err := store.List(ctx, "ana", "", 10)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(n.ID, len(page.Notifications), page.Notifications[0].Code)
	// Output:
	// 1 1 -1
}
