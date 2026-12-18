//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/pgstore"
)

// Open connects to a running Postgres database, migrates the leaderboard schema and returns a selfhost.Store. The example is compiled but not run; keep the DSN out of logs and command lines.
func ExampleOpen() {
	store, err := pgstore.Open(context.Background(), os.Getenv("LEADERBOARD_DATABASE_URL"))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
	store.Configure([]selfhost.Board{{Name: "scores", Order: selfhost.Descending}})
}
