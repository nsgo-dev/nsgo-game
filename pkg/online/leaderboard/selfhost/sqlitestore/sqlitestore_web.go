//go:build js || wasip1

package sqlitestore

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
)

var errUnsupported = errors.New("leaderboard sqlitestore: SQLite is unavailable on web targets")

// Open reports that the SQLite leaderboard store is unavailable on web targets.
func Open(context.Context, string) (*sqlstore.Store, error) { return nil, errUnsupported }
