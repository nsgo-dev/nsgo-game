//go:build !js && !wasip1

// Package sqlitestore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlitestore opens an accounts.Store in a SQLite database file, with the pure-Go modernc.org/sqlite driver (no cgo). It suits a single account service process; several processes sharing one database should use Postgres (package pgstore).
//
// The package builds for every target but the web: a browser has no file system to keep the database in, and the account service runs on a server.
package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"modernc.org/sqlite"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
)

// SQLite's extended result codes for a violated UNIQUE or PRIMARY KEY constraint.
const (
	constraintPrimaryKey = 1555
	constraintUnique     = 2067
)

// Dialect is SQLite's sqlstore dialect. It has no RowLock: Open takes every transaction's write lock when it begins (_txlock=immediate) on a single connection, so the store's transactions already run one at a time.
var Dialect = sqlstore.Dialect{
	Name: "sqlite",
	IsUnique: func(err error) bool {
		var e *sqlite.Error
		return errors.As(err, &e) && (e.Code() == constraintUnique || e.Code() == constraintPrimaryKey)
	},
}

// Open opens (creating when missing) the SQLite database at path, or a private in-memory database for ":memory:", and returns a store on it with the schema created. The database uses write-ahead logging, enforces foreign keys and waits up to five seconds for a lock another process holds.
//
// The store uses one connection, so its statements run one at a time; SQLite serializes writes anyway. Close the store to close the database.
func Open(ctx context.Context, path string) (*sqlstore.Store, error) {
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("sqlitestore: invalid database path %q", path)
	}
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	// One connection: an in-memory database exists per connection, and a file database takes one writer at a time.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	s, err := sqlstore.New(ctx, db, Dialect)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// OpenReader opens a second handle on the SQLite database file at path, which Open has already opened, for work that must not queue behind the store's single connection: a service's readiness check and the counts its metrics scan. Its connections only read (query_only), and the database's write-ahead log lets them read while the store writes, so neither a long write delays them nor a full-table count delays the store. It refuses ":memory:", a database only the store's own connection sees. Close the handle when the service stops.
func OpenReader(ctx context.Context, path string) (*sql.DB, error) {
	if path == "" || path == ":memory:" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("sqlitestore: invalid database path %q for a reader", path)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_query_only=1")
	if err != nil {
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	// Two connections, so a readiness check never waits for a count in progress.
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlitestore: %w", err)
	}
	return db, nil
}
