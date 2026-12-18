// Package pgstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package pgstore opens a Postgres-backed realtime.Store and a Postgres
// LISTEN/NOTIFY realtime.Bus using github.com/jackc/pgx/v5. Several realtime
// service processes sharing one Postgres database can persist notifications
// with Open and fan out live notifications, online status updates, and
// duplicate-session kicks across replicas with OpenBus.
package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/sqlstore"
)

// Open connects to the Postgres database named by dsn (a URL or key=value
// string accepted by pgx) and returns a *sqlstore.Store with the schema
// created. Keep the DSN out of logs and command lines. Close the store when
// the service stops.
func Open(ctx context.Context, dsn string) (*sqlstore.Store, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		// Redact the DSN completely because pgx error text can include fragments of malformed credentials.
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
