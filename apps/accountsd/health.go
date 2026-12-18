//go:build !js && !wasip1

package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// signInRoutes are the routes of accounts.Service.Handler that sign a device in, with the method label each one's sign-ins carry.
var signInRoutes = []struct{ route, method string }{
	{"POST /v1/guest", "guest"},
	{"POST /v1/register", "register"},
	{"POST /v1/signin/email", "email"},
	{"POST /v1/signin/identity", "identity"},
}

// statsTTL is how long one count of the store answers scrapes, Prometheus's usual scrape interval, so the full-table counts run at most once per interval however many scrapers there are.
const statsTTL = 15 * time.Second

// statsTimeout bounds one count of the store, under a scrape's default 10 s timeout.
const statsTimeout = 5 * time.Second

// newHealth returns serve's deployment endpoints: /readyz pings db, and /metrics exports the player listener's requests, the sign-ins among them and the accounts and sessions db holds. db is a handle on the store's database other than the store's own on SQLite (sqlitestore.OpenReader), so neither waits behind the store's single connection. The metrics listener serves it; a listener that carries other routes too mounts it with Register.
func newHealth(db *sql.DB, requests *servicehealth.Requests, log *slog.Logger) *servicehealth.Health {
	h := servicehealth.New(db.PingContext)
	h.AddCollector(requests.Collect)
	h.AddCollector(func(_ context.Context, w io.Writer) { writeSignIns(w, requests) })
	h.AddCollector(servicehealth.Cached(statsTTL, func(ctx context.Context, w io.Writer) {
		ctx, cancel := context.WithTimeout(ctx, statsTimeout)
		defer cancel()
		st, err := sqlstore.ReadStats(ctx, db)
		if err != nil {
			log.Warn("accountsd: metrics", "err", err)
			return
		}
		fmt.Fprintf(w, "# HELP nsgo_accounts_accounts Accounts in the store.\n")
		fmt.Fprintf(w, "# TYPE nsgo_accounts_accounts gauge\nnsgo_accounts_accounts %d\n", st.Accounts)
		fmt.Fprintf(w, "# HELP nsgo_accounts_sessions Open device sessions: signed in and not yet signed out.\n")
		fmt.Fprintf(w, "# TYPE nsgo_accounts_sessions gauge\nnsgo_accounts_sessions %d\n", st.Sessions)
	}))
	return h
}

// writeSignIns writes nsgo_accounts_signins_total, the sign-ins that returned credentials, and nsgo_accounts_signin_failures_total, the ones answered with an error status, each labeled method.
func writeSignIns(w io.Writer, requests *servicehealth.Requests) {
	ok := make([]uint64, len(signInRoutes))
	failed := make([]uint64, len(signInRoutes))
	for i, r := range signInRoutes {
		for code, n := range requests.Codes(r.route) {
			switch {
			case code >= http.StatusOK && code < http.StatusMultipleChoices:
				ok[i] += n
			case code >= http.StatusBadRequest:
				failed[i] += n
			}
		}
	}
	fmt.Fprintf(w, "# HELP nsgo_accounts_signins_total Sign-ins that returned credentials, by method.\n")
	fmt.Fprintf(w, "# TYPE nsgo_accounts_signins_total counter\n")
	for i, r := range signInRoutes {
		fmt.Fprintf(w, "nsgo_accounts_signins_total{%s} %d\n", servicehealth.Label("method", r.method), ok[i])
	}
	fmt.Fprintf(w, "# HELP nsgo_accounts_signin_failures_total Sign-ins refused or failed, by method.\n")
	fmt.Fprintf(w, "# TYPE nsgo_accounts_signin_failures_total counter\n")
	for i, r := range signInRoutes {
		fmt.Fprintf(w, "nsgo_accounts_signin_failures_total{%s} %d\n", servicehealth.Label("method", r.method), failed[i])
	}
}
