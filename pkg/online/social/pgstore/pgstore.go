// Package pgstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package pgstore opens a social.Store in a Postgres database with the github.com/jackc/pgx/v5 driver.
// Multiple social service processes may share one database: migrations take an advisory lock,
// write transactions take per-account advisory locks in canonical ascending key order to prevent
// deadlocks and serialize concurrent mutual adds and limit checks, and friend codes are enforced unique
// by database constraints.
package pgstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlstore"
)

// uniqueViolation is Postgres's SQLSTATE for a violated UNIQUE or PRIMARY KEY constraint.
const uniqueViolation = "23505"

// Dialect is Postgres's sqlstore dialect.
var Dialect = sqlstore.Dialect{
	Name:     "postgres",
	Numbered: true,
	IsUnique: func(err error) bool {
		var e *pgconn.PgError
		return errors.As(err, &e) && e.Code == uniqueViolation
	},
	MigrateLock: `SELECT pg_advisory_xact_lock(16771677)`,
	LockKey:     `SELECT pg_advisory_xact_lock(?)`,
	Collate:     ` COLLATE "C"`,
}

// Open connects to the Postgres database named by dsn (a URL or key=value string parsed by pgx)
// and returns a social.Store with the schema migrated. Keep the DSN out of logs and command lines;
// Open does not echo a malformed DSN in its error. Close the store to close the connection pool.
func Open(ctx context.Context, dsn string) (*sqlstore.Store, error) {
	cfg, err := pgconnConfig(dsn)
	if err != nil {
		return nil, err
	}
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("social pgstore: connect: %w", err)
	}
	s, err := New(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// New returns a social.Store on an open Postgres database, creating the schema when missing.
func New(ctx context.Context, db *sql.DB) (*sqlstore.Store, error) {
	return sqlstore.New(ctx, db, Dialect)
}

func pgconnConfig(dsn string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("social pgstore: cannot parse the DSN")
	}
	return cfg, nil
}
