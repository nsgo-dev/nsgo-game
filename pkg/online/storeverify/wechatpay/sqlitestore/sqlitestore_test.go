//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay/storetest"
)

func openSQLite(t *testing.T, path string) *sqlstore.Store {
	t.Helper()
	s, err := sqlitestore.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestSQLiteContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) wechatpay.DeliveryStore {
		return openSQLite(t, filepath.Join(t.TempDir(), "deliveries.db"))
	})
}

func TestSQLiteInMemoryContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) wechatpay.DeliveryStore { return openSQLite(t, ":memory:") })
}

// A retry that arrives after the server restarts finds the order delivered before the restart.
func TestSQLiteKeepsDeliveriesAcrossRestarts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deliveries.db")
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "order-1", []byte(`{"n":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openSQLite(t, path)
	payload, ok, err := reopened.Get(ctx, "order-1")
	if err != nil || !ok || string(payload) != `{"n":1}` {
		t.Fatalf("Get after reopening = %q, %v, %v; want the order delivered before", payload, ok, err)
	}
}

func TestSQLiteRefusesNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "deliveries.db")
	s := openSQLite(t, path)
	if _, err := s.DB().ExecContext(ctx, `UPDATE wechatpay_schema SET version = ?`, sqlstore.SchemaVersion+1); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := sqlitestore.Open(ctx, path); err == nil {
		_ = s.Close()
		t.Fatal("Open accepted a schema newer than SchemaVersion")
	} else if !strings.Contains(err.Error(), "newer") {
		t.Fatalf("Open = %v, want a newer-schema error", err)
	}
}

func TestSQLiteRefusesInvalidPaths(t *testing.T) {
	for _, path := range []string{"", "deliveries.db?mode=ro", "deliveries.db#x"} {
		if s, err := sqlitestore.Open(context.Background(), path); err == nil {
			_ = s.Close()
			t.Errorf("Open(%q) succeeded", path)
		}
	}
}

// A SQLite store serves one process, so its Lock returns at once and the Handler's own lock serializes retries.
func TestSQLiteLockDoesNotBlock(t *testing.T) {
	s := openSQLite(t, ":memory:")
	unlock, err := s.Lock(context.Background(), "order-1")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	again, err := s.Lock(context.Background(), "order-1")
	if err != nil {
		t.Fatal(err)
	}
	again()
	if err := s.Put(context.Background(), "order-1", []byte("{}")); err != nil {
		t.Fatalf("Put while locked: %v", err)
	}
}

func TestNewRefusesMissingDatabase(t *testing.T) {
	if _, err := sqlstore.New(context.Background(), nil, sqlstore.SQLite); err == nil {
		t.Fatal("New accepted a nil database")
	}
}
