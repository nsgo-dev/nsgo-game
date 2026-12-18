//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/storetest"
)

func TestMemorySQLiteContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) social.Store {
		t.Helper()
		s, err := sqlitestore.Open(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestSQLiteGroupContract(t *testing.T) {
	open := func(path func(t *testing.T) string) func(t *testing.T) social.GroupStore {
		return func(t *testing.T) social.GroupStore {
			t.Helper()
			s, err := sqlitestore.Open(context.Background(), path(t))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		}
	}
	t.Run("memory", func(t *testing.T) {
		storetest.RunGroups(t, open(func(*testing.T) string { return ":memory:" }))
	})
	t.Run("file", func(t *testing.T) {
		storetest.RunGroups(t, open(func(t *testing.T) string { return filepath.Join(t.TempDir(), "groups.db") }))
	})
}

// TestSQLiteUpgradesVersion1 opens a database written by schema version 1, which had no group tables, and checks New adds them while keeping the friends.
func TestSQLiteUpgradesVersion1(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "v1.db")
	s, err := sqlitestore.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFriend(ctx, "ana", "ben", social.AddLimits{}, time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{`DROP TABLE social_group_members`, `DROP TABLE social_groups`, `UPDATE social_schema SET version = 1`} {
		if _, err := s.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Close()

	s2, err := sqlitestore.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var version int
	if err := s2.DB().QueryRowContext(ctx, `SELECT version FROM social_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("version = (%d, %v), want %d", version, err, sqlstore.SchemaVersion)
	}
	if e, ok, err := s2.Edge(ctx, "ana", "ben"); err != nil || !ok || e.State != social.StateInviteSent {
		t.Fatalf("friend edge after upgrade = (%+v, %v, %v)", e, ok, err)
	}
	if _, err := s2.CreateGroup(ctx, social.Group{ID: "g", Name: "After", MaxMembers: 5}, "ana", 0); err != nil {
		t.Fatalf("CreateGroup after upgrade = %v", err)
	}
}

func TestFileSQLiteContractAndPersistence(t *testing.T) {
	storetest.Run(t, func(t *testing.T) social.Store {
		t.Helper()
		p := filepath.Join(t.TempDir(), "social.db")
		s, err := sqlitestore.Open(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})

	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "persist.db")
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	s1, err := sqlitestore.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.AddFriend(ctx, "ana", "ben", social.AddLimits{MaxFriends: 100}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.AddFriend(ctx, "ben", "ana", social.AddLimits{MaxFriends: 100}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.SetFriendCode(ctx, "ana", "ABCD-2345", now); err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := sqlitestore.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	page, err := s2.Friends(ctx, "ana", social.StateFriend, "", 10)
	if err != nil || len(page.Edges) != 1 || page.Edges[0].Other != "ben" {
		t.Fatalf("persisted friends = (%+v, %v)", page, err)
	}
	code, err := s2.FriendCode(ctx, "ana")
	if err != nil || code != "ABCD-2345" {
		t.Fatalf("persisted code = (%q, %v)", code, err)
	}
}

func TestNewerSchemaRefusedAndBadPaths(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"", "foo?bar", "foo#bar"} {
		if s, err := sqlitestore.Open(ctx, bad); err == nil {
			_ = s.Close()
			t.Fatalf("Open(%q) succeeded, want error", bad)
		}
	}

	p := filepath.Join(t.TempDir(), "future.db")
	s, err := sqlitestore.Open(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE social_schema SET version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	if s2, err := sqlitestore.Open(ctx, p); err == nil {
		_ = s2.Close()
		t.Fatal("opened a database with a newer schema version")
	}
}
