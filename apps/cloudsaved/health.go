//go:build !js && !wasip1

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// statsTTL is how long one count of the store answers scrapes, Prometheus's usual scrape interval, so the full-table scans run at most once per interval however many scrapers there are.
const statsTTL = 15 * time.Second

// statsTimeout bounds one count of the store, under a scrape's default 10 s timeout.
const statsTimeout = 5 * time.Second

// newHealth returns serve's deployment endpoints: /readyz pings db, and /metrics exports the player listener's requests and the accounts, live slots and stored bytes db holds. db is a handle on the store's database other than the store's own on SQLite (sqlitestore.OpenReader), so neither waits behind the store's single connection. The metrics listener serves it; a listener that carries other routes too mounts it with Register.
func newHealth(db *sql.DB, requests *servicehealth.Requests, log *slog.Logger) *servicehealth.Health {
	h := servicehealth.New(db.PingContext)
	h.AddCollector(requests.Collect)
	h.AddCollector(servicehealth.Cached(statsTTL, func(ctx context.Context, w io.Writer) {
		ctx, cancel := context.WithTimeout(ctx, statsTimeout)
		defer cancel()
		st, err := sqlstore.ReadStats(ctx, db)
		if err != nil {
			log.Warn("cloudsaved: metrics", "err", err)
			return
		}
		fmt.Fprintf(w, "# HELP nsgo_cloudsave_accounts Accounts with at least one slot, live or deleted.\n")
		fmt.Fprintf(w, "# TYPE nsgo_cloudsave_accounts gauge\nnsgo_cloudsave_accounts %d\n", st.Accounts)
		fmt.Fprintf(w, "# HELP nsgo_cloudsave_slots Slots whose newest version is a save, not a deletion.\n")
		fmt.Fprintf(w, "# TYPE nsgo_cloudsave_slots gauge\nnsgo_cloudsave_slots %d\n", st.Slots)
		fmt.Fprintf(w, "# HELP nsgo_cloudsave_stored_bytes Payload bytes of every kept version of every slot.\n")
		fmt.Fprintf(w, "# TYPE nsgo_cloudsave_stored_bytes gauge\nnsgo_cloudsave_stored_bytes %d\n", st.Bytes)
	}))
	return h
}
