package realtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
)

// A Service delivers notifications to connected sessions, stores persistent
// notifications in its Store for cursor-paginated listing, and drops
// non-persistent notifications for offline recipients.
func ExampleService() {
	ctx := context.Background()
	svc, err := realtime.NewService(realtime.Config{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = svc.Close() }()

	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	_, _ = svc.Notify(ctx, realtime.Notification{
		To:         "ana",
		Code:       realtime.CodeFriendRequest,
		Subject:    "Friend request",
		Sender:     "ben",
		Content:    json.RawMessage(`{"from":"ben"}`),
		Persistent: true,
		Created:    created,
	})
	_, _ = svc.Notify(ctx, realtime.Notification{
		To:         "ana",
		Code:       100,
		Subject:    "Match ping",
		Persistent: false,
		Created:    created,
	})

	page, err := svc.ListNotifications(ctx, "ana", "", 10)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, n := range page.Notifications {
		fmt.Println("stored", n.ID, n.Code, n.Subject)
	}
	fmt.Println(svc.DeleteNotification(ctx, "ana", 1))
	fmt.Println(svc.DeleteNotification(ctx, "ana", 1))
	// Output:
	// stored 1 -1 Friend request
	// <nil>
	// realtime: notification not found
}
