package pgstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social/storetest"
)

// dsnEnv names the environment variable holding a Postgres URL the tests may create and drop schemas in.
// Without it, Postgres integration tests skip cleanly.
const dsnEnv = "SOCIAL_POSTGRES_DSN"

func schemaDSN(t *testing.T) string {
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
	schema := "social_test_" + hex.EncodeToString(b[:])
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

func openSchema(t *testing.T) social.Store {
	t.Helper()
	s, err := pgstore.Open(context.Background(), schemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestContract(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.Run(t, openSchema)
}

func TestGroupContract(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.RunGroups(t, func(t *testing.T) social.GroupStore {
		t.Helper()
		s, err := pgstore.Open(context.Background(), schemaDSN(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

// TestUpgradesVersion1 opens a database written by schema version 1, which had no group tables, and checks New adds them while keeping the friends.
func TestUpgradesVersion1(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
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
	s2, err := pgstore.Open(ctx, dsn)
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

func TestOpenRefusesBadDSNWithoutEchoingIt(t *testing.T) {
	const dsn = "postgres://user:s3cret-pass@[bad"
	_, err := pgstore.Open(context.Background(), dsn)
	if err == nil {
		t.Fatal("opened a malformed DSN")
	}
	if strings.Contains(err.Error(), "s3cret-pass") {
		t.Fatalf("error leaks the password: %v", err)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE social_schema SET version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if s2, err := pgstore.Open(ctx, dsn); err == nil {
		_ = s2.Close()
		t.Fatal("opened a database with a newer schema version")
	}
}
