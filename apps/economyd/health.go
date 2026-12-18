//go:build !js && !wasip1

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

const (
	statsTTL     = 15 * time.Second
	statsTimeout = 5 * time.Second
)

func newHealth(db *sql.DB, requests *servicehealth.Requests, log *slog.Logger) *servicehealth.Health {
	h := servicehealth.New(db.PingContext)
	h.AddCollector(requests.Collect)
	h.AddCollector(servicehealth.Cached(statsTTL, func(ctx context.Context, w io.Writer) {
		ctx, cancel := context.WithTimeout(ctx, statsTimeout)
		defer cancel()
		st, err := sqlstore.ReadStats(ctx, db)
		if err != nil {
			log.Warn("economyd: metrics", "err", err)
			return
		}
		fmt.Fprintf(w, "# HELP nsgo_economy_accounts Accounts with a wallet state record.\n")
		fmt.Fprintf(w, "# TYPE nsgo_economy_accounts gauge\nnsgo_economy_accounts %d\n", st.Accounts)
		fmt.Fprintf(w, "# HELP nsgo_economy_ledger_entries Total append-only ledger entries stored.\n")
		fmt.Fprintf(w, "# TYPE nsgo_economy_ledger_entries gauge\nnsgo_economy_ledger_entries %d\n", st.Entries)
	}))
	return h
}
