//go:build !js && !wasip1

// Package pgstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package pgstore keeps the self-hosted leaderboard's records in Postgres through the pgx driver, so several service processes can share them.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
)

// Open connects to the Postgres database at dsn, migrates its leaderboard schema and returns a store over it. Several service processes may share the database.
func Open(ctx context.Context, dsn string) (*sqlstore.Store, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("leaderboard pgstore: cannot parse Postgres DSN")
	}
	db := stdlib.OpenDB(*cfg)
	if err = db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("leaderboard pgstore: connect: %w", err)
	}
	s, err := sqlstore.New(ctx, db, sqlstore.Postgres)
	if err != nil {
		db.Close()
	}
	return s, err
}
