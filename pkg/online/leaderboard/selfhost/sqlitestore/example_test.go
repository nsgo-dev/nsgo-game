//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlitestore"
)

// Open migrates the leaderboard schema and returns a selfhost.Store; Save keeps each account's best score on a configured board.
func ExampleOpen() {
	ctx := context.Background()
	store, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
	store.Configure([]selfhost.Board{{Name: "scores", Order: selfhost.Descending}})

	if err := store.Save(ctx, selfhost.Record{
		Board:    "scores",
		Period:   "all",
		Account:  "ada",
		Score:    1200,
		Achieved: time.Unix(0, 0),
	}); err != nil {
		fmt.Println(err)
		return
	}
	rows, err := store.Records(ctx, "scores", "all")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(rows), rows[0].Score)
	// Output: 1 1200
}
