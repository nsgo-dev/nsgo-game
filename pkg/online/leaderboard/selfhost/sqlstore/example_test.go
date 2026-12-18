//go:build !js && !wasip1

package sqlstore_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
)

// New migrates a database/sql handle to the leaderboard schema; this example opens a SQLite file in a temporary directory, which a service would replace with SQLite or Postgres of its own.
func ExampleNew() {
	dir, err := os.MkdirTemp("", "leaderboard")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	db, err := sql.Open("sqlite", filepath.Join(dir, "leaderboard.db"))
	if err != nil {
		fmt.Println(err)
		return
	}
	store, err := sqlstore.New(context.Background(), db, sqlstore.SQLite)
	if err != nil {
		_ = db.Close()
		fmt.Println(err)
		return
	}
	defer store.Close()

	store.Configure([]selfhost.Board{{Name: "scores", Order: selfhost.Descending}})
	if err := store.Save(context.Background(), selfhost.Record{Board: "scores", Period: "all", Account: "ada", Score: 10}); err != nil {
		fmt.Println(err)
		return
	}
	rows, err := store.Records(context.Background(), "scores", "all")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(rows), rows[0].Score)
	// Output: 1 10
}
