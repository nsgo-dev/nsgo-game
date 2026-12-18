//go:build !js && !wasip1

// Package sqlitestore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlitestore opens a social.Store in a SQLite database file with the pure-Go modernc.org/sqlite driver (no cgo).
// It suits a single social service process; multiple processes sharing one database should use Postgres (package pgstore).
//
// The package builds for every target except the web: browsers have no server-side SQLite file system.
package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"modernc.org/sqlite"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlstore"
)

// SQLite's extended result codes for a violated UNIQUE or PRIMARY KEY constraint.
const (
	constraintPrimaryKey = 1555
	constraintUnique     = 2067
)

// Dialect is SQLite's sqlstore dialect. Open uses a single connection with _txlock=immediate,
// so write transactions run one at a time without needing row or advisory locks.
var Dialect = sqlstore.Dialect{
	Name: "sqlite",
	IsUnique: func(err error) bool {
		var e *sqlite.Error
		return errors.As(err, &e) && (e.Code() == constraintUnique || e.Code() == constraintPrimaryKey)
	},
}

// Open opens (creating when missing) the SQLite database at path, or a private in-memory database
// for ":memory:", and returns a social.Store with the schema migrated. The database enforces
// foreign keys, waits up to five seconds for busy locks, and uses WAL mode for file databases.
// Close the store to close the database.
func Open(ctx context.Context, path string) (*sqlstore.Store, error) {
	if path == "" || strings.ContainsAny(path, "?#") {
		return nil, fmt.Errorf("social sqlitestore: invalid database path %q", path)
	}
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("social sqlitestore: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("social sqlitestore: %w", err)
	}
	s, err := sqlstore.New(ctx, db, Dialect)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
