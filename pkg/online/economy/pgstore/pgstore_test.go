//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/storetest"
)

const dsnEnv = "ECONOMY_POSTGRES_DSN"

func openSchema(t *testing.T) economy.RecordStore {
	t.Helper()
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	admin, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "economy_test_" + hex.EncodeToString(b[:])
	if _, err := admin.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.DB().ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
		t.Fatalf("%s must be a postgres:// URL", dsnEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	s, err := pgstore.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPostgresContract(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.Run(t, openSchema)
}

func TestOpenHidesBadDSN(t *testing.T) {
	_, err := pgstore.Open(context.Background(), "postgres://user:secret@[bad")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("Open with a bad DSN = %v", err)
	}
}

func TestPostgresStats(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	s := openSchema(t).(*sqlstore.Store)
	ctx := context.Background()
	svc, err := economy.New(economy.DefaultConfig(), economy.Options{Store: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "a", "coins", 10, "k1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "b", "coins", 20, "k2", ""); err != nil {
		t.Fatal(err)
	}
	st, err := s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st != (sqlstore.Stats{Accounts: 2, Entries: 2}) {
		t.Fatalf("Stats = %+v, want 2 accounts and 2 entries", st)
	}
}
