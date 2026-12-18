//go:build !js && !wasip1

package social_test

import (
	"context"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlitestore"
)

func TestEndToEndTwoClientsSocialAndLeaderboardFriendsSQLite(t *testing.T) {
	store, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	runEndToEndSocialAndLeaderboard(t, store)
}

func TestHTTPGroupsSQLite(t *testing.T) {
	store, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	runHTTPGroups(t, store)
}
