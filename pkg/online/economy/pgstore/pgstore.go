// Package pgstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package pgstore opens an economy.RecordStore in a Postgres database with the github.com/jackc/pgx/v5 driver. Several economy service processes may share one database: each Apply acquires transaction-level advisory locks on the affected owners in sorted order, and migrations take a schema lock.
package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlstore"
)

// Open connects to the Postgres database dsn names and returns a store on it with the schema created. Keep the DSN out of logs and command lines: read it from the environment or a file.
func Open(ctx context.Context, dsn string) (*sqlstore.Store, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("pgstore: cannot parse the Postgres DSN")
	}
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("pgstore: connect: %w", err)
	}
	s, err := sqlstore.New(ctx, db, sqlstore.Postgres)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
