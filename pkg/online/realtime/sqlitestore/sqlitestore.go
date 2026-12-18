//go:build !js && !wasip1

// Package sqlitestore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlitestore opens a realtime.Store in a SQLite database file using
// the pure-Go modernc.org/sqlite driver (no cgo). It suits a single service
// process; several replicas sharing one database should use Postgres (package
// pgstore).
//
// The package builds for every target except the web, because browsers have no
// local file system for the database and the realtime service runs on a server.
package sqlitestore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	// Pure-Go SQLite driver registered as "sqlite".
	_ "modernc.org/sqlite"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/sqlstore"
)

// Open opens (creating when missing) the SQLite database at path, or a private
// in-memory database for ":memory:", and returns a *sqlstore.Store with the
// schema migrated. Close the store when the service stops.
func Open(ctx context.Context, path string) (*sqlstore.Store, error) {
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("sqlitestore: invalid SQLite database path %q", path)
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_txlock=immediate"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	s, err := sqlstore.New(ctx, db, sqlstore.SQLite)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
