package sqlstore_test

import (
	"context"
	"database/sql"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/sqlstore"
)

// New wraps an open *sql.DB with either sqlstore.SQLite or sqlstore.Postgres.
func ExampleNew() {
	open := func(db *sql.DB) error {
		_, err := sqlstore.New(context.Background(), db, sqlstore.Postgres)
		return err
	}
	_ = open
}
