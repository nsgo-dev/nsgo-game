//go:build !js && !wasip1

package inbox_test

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
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox/storetest"
)

func TestSQLiteStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) economy.RecordStore {
		s, err := sqlitestore.Open(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestPostgresStoreContract(t *testing.T) {
	dsn := os.Getenv("ECONOMY_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set ECONOMY_POSTGRES_DSN to a Postgres URL to run Postgres inbox contract tests")
	}
	storetest.Run(t, func(t *testing.T) economy.RecordStore {
		ctx := context.Background()
		adminDB, err := pgstore.Open(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = adminDB.Close() })
		var b [6]byte
		_, _ = rand.Read(b[:])
		schema := "inbox_test_" + hex.EncodeToString(b[:])
		if _, err := adminDB.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = adminDB.DB().ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
		u, err := url.Parse(dsn)
		if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
			t.Fatalf("ECONOMY_POSTGRES_DSN must be a postgres:// URL")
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
	})
}
