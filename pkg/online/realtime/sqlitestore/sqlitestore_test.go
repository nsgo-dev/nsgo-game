//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime/storetest"
)

func TestSQLiteMemoryContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) realtime.Store {
		t.Helper()
		s, err := sqlitestore.Open(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestSQLiteFilePersistenceAndNewerSchemaRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "realtime.db")
	ctx := context.Background()

	s1, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s1.Save(ctx, realtime.Notification{
		To:         "alice",
		Code:       realtime.CodeFriendRequest,
		Subject:    "Hi",
		Sender:     "bob",
		Persistent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get(ctx, "alice", saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != saved.ID || got.Code != realtime.CodeFriendRequest || got.Subject != "Hi" {
		t.Fatalf("reopened Get = %+v, want %+v", got, saved)
	}
	// Bump schema version beyond supported and confirm Open refuses it.
	if _, err := s2.DB().ExecContext(ctx, `UPDATE realtime_schema SET version = 999`); err != nil {
		t.Fatal(err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlitestore.Open(ctx, path); err == nil || !strings.Contains(err.Error(), "schema version 999") {
		t.Fatalf("Open on future schema err = %v, want schema version error", err)
	}
}

func TestSQLiteOpenRefusesBadPath(t *testing.T) {
	for _, bad := range []string{"", "foo?bar=1", "foo#frag"} {
		if _, err := sqlitestore.Open(context.Background(), bad); err == nil {
			t.Fatalf("Open(%q) succeeded, want error", bad)
		}
	}
}
