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

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/storetest"
)

// dsnEnv names the environment variable holding a Postgres URL the tests may create and drop schemas in. Without it the Postgres tests skip.
const dsnEnv = "WECHATPAY_POSTGRES_DSN"

// newSchema creates a schema in the test database, dropped when the test ends, and returns a URL whose connections use it.
func newSchema(t *testing.T) string {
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
	schema := "wechatpay_test_" + hex.EncodeToString(b[:])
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
	return u.String()
}

func open(t *testing.T, dsn string) *sqlstore.Store {
	t.Helper()
	s, err := pgstore.Open(context.Background(), dsn)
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
	storetest.Run(t, func(t *testing.T) wechatpay.DeliveryStore { return open(t, newSchema(t)) })
}

// Two stores on one database stand for two server processes.
func TestPostgresShared(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.RunShared(t, func(t *testing.T) (wechatpay.DeliveryStore, wechatpay.DeliveryStore) {
		dsn := newSchema(t)
		return open(t, dsn), open(t, dsn)
	})
}

func TestOpenHidesBadDSN(t *testing.T) {
	_, err := pgstore.Open(context.Background(), "postgres://user:secret@[bad")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("Open with a bad DSN = %v", err)
	}
}
