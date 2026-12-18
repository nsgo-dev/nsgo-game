//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy/storetest"
)

func TestSQLiteContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) economy.RecordStore {
		s, err := sqlitestore.Open(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestSQLiteFileAndReaderStats(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "economy.db")
	st, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	svc, err := economy.New(economy.DefaultConfig(), economy.Options{Store: st})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "a1", "coins", 10, "k1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Grant(ctx, "a2", "coins", 20, "k2", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Spend(ctx, "a2", "coins", 5, "k3", ""); err != nil {
		t.Fatal(err)
	}

	reader, err := sqlitestore.OpenReader(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	got, err := sqlstore.ReadStats(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	if got != (economy.Stats{Accounts: 2, Entries: 3}) {
		t.Fatalf("ReadStats = %+v, want Accounts=2 Entries=3", got)
	}
}
