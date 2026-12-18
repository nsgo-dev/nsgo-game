//go:build !js && !wasip1

package sqlstore_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlstore"
)

// New migrates a database/sql handle to the social schema and stores mutual friend edges in one transaction.
func ExampleNew() {
	dir, err := os.MkdirTemp("", "social-sqlstore")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	db, err := sql.Open("sqlite", filepath.Join(dir, "social.db")+"?_txlock=immediate")
	if err != nil {
		fmt.Println(err)
		return
	}
	db.SetMaxOpenConns(1)
	dialect := sqlstore.Dialect{
		Name: "sqlite",
		IsUnique: func(err error) bool {
			var e *sqlite.Error
			return errors.As(err, &e) && (e.Code() == 1555 || e.Code() == 2067)
		},
	}
	store, err := sqlstore.New(context.Background(), db, dialect)
	if err != nil {
		_ = db.Close()
		fmt.Println(err)
		return
	}
	defer store.Close()

	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	_, _ = store.AddFriend(context.Background(), "ana", "ben", social.AddLimits{MaxFriends: 100}, now)
	res, _ := store.AddFriend(context.Background(), "ben", "ana", social.AddLimits{MaxFriends: 100}, now)
	page, _ := store.Friends(context.Background(), "ana", social.StateFriend, "", 10)
	fmt.Println(res, len(page.Edges), page.Edges[0].Other)
	// Output: accepted 1 ben
}
