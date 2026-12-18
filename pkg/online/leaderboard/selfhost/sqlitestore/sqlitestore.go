//go:build !js && !wasip1

// Package sqlitestore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlitestore keeps the self-hosted leaderboard's records in an SQLite file through the pure Go modernc.org/sqlite driver.
package sqlitestore

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
	_ "modernc.org/sqlite"
	"strings"
)

// Open opens or creates the SQLite database at path (":memory:" for one in memory) in write-ahead-log mode, migrates its leaderboard schema and returns a store over it. A path containing ? or # is refused.
func Open(ctx context.Context, path string) (*sqlstore.Store, error) {
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("leaderboard sqlitestore: invalid path %q", path)
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_txlock=immediate"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	s, err := sqlstore.New(ctx, db, sqlstore.SQLite)
	if err != nil {
		db.Close()
	}
	return s, err
}

// OpenReader opens a second handle on the SQLite database file at path, which Open has already opened, for work that must not queue behind the store's single connection: a service's readiness check and the counts its metrics scan. Its connections only read (query_only), and the database's write-ahead log lets them read while the store writes, so neither a long write delays them nor a full-table count delays the store. It refuses ":memory:", a database only the store's own connection sees. Close the handle when the service stops.
func OpenReader(ctx context.Context, path string) (*sql.DB, error) {
	if path == "" || path == ":memory:" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("leaderboard sqlitestore: invalid database path %q for a reader", path)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_query_only=1")
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlitestore: %w", err)
	}
	// Two connections, so a readiness check never waits for a count in progress.
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("leaderboard sqlitestore: %w", err)
	}
	return db, nil
}
