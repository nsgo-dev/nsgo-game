package pgstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/storetest"
)

// dsnEnv names the environment variable holding a Postgres URL the tests may create and drop schemas in. Without it the tests skip.
const dsnEnv = "ACCOUNTS_POSTGRES_DSN"

// openSchema opens a store in a new schema of the test database and drops the schema when the test ends.
func openSchema(t *testing.T) accounts.Store {
	t.Helper()
	s, err := pgstore.Open(context.Background(), schemaDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// schemaDSN creates a new schema in the test database, dropped when the test ends, and returns a DSN whose search path is that schema.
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
	schema := "accounts_test_" + hex.EncodeToString(b[:])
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

func TestContract(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	storetest.Run(t, openSchema)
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
	if _, err := s.DB().ExecContext(ctx, `UPDATE accounts_schema SET version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if s, err := pgstore.Open(ctx, dsn); err == nil {
		_ = s.Close()
		t.Fatal("opened a database with a newer schema")
	}
}

// checkStats creates two accounts and three sessions, ends one and checks Stats after each step.
func checkStats(t *testing.T, s *sqlstore.Store) {
	t.Helper()
	ctx := context.Background()
	want := func(accts, sessions int64) {
		t.Helper()
		st, err := s.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st != (sqlstore.Stats{Accounts: accts, Sessions: sessions}) {
			t.Fatalf("Stats = %+v, want %d accounts and %d sessions", st, accts, sessions)
		}
	}
	want(0, 0)
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	for _, id := range []string{"a1", "a2"} {
		if err := s.CreateAccount(ctx, accounts.Account{ID: id, Created: created}, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i, acct := range []string{"a1", "a1", "a2"} {
		sess := accounts.Session{ID: fmt.Sprintf("s%d", i), AccountID: acct, SecretHash: "hash", Created: created}
		if err := s.CreateSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	want(2, 3)
	if err := s.DeleteSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	want(2, 2)
}

func TestStats(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	checkStats(t, openSchema(t).(*sqlstore.Store))
}

func TestOpenUpgradesVersion1Schema(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", Created: created}, "hash"); err != nil {
		t.Fatal(err)
	}
	// Turn the schema back into version 1, as a database written before suspensions, email verification, public profiles and real-name compliance existed.
	for _, stmt := range []string{
		`DROP TABLE account_public_profiles`,
		`DROP TABLE account_monthly_spend`,
		`DROP TABLE account_codes`,
		`ALTER TABLE accounts DROP COLUMN realname_status, DROP COLUMN realname_birth_year, DROP COLUMN realname_birth_month, DROP COLUMN realname_pi, DROP COLUMN realname_verified_at, DROP COLUMN email_verified, DROP COLUMN suspended_at, DROP COLUMN suspended_until, DROP COLUMN suspension_reason, DROP COLUMN suspended_by`,
		`UPDATE accounts_schema SET version = 1`,
	} {
		if _, err := s.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = s.Close()
	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open a version 1 schema: %v", err)
	}
	defer s.Close()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after the upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: created, Reason: "spam", Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Account(ctx, "a1"); err != nil || a.Email != "ada@example.com" || a.EmailVerified || a.Suspension == nil || a.Suspension.Reason != "spam" {
		t.Fatalf("upgraded account = %+v, %v", a, err)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_v1", DisplayName: "Ada"}); err != nil {
		t.Fatalf("Set public profile on v1->v4 upgraded db: %v", err)
	}
}

func TestOpenUpgradesVersion2Schema(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", Created: created}, "hash"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE account_public_profiles`,
		`DROP TABLE account_monthly_spend`,
		`DROP TABLE account_codes`,
		`ALTER TABLE accounts DROP COLUMN realname_status, DROP COLUMN realname_birth_year, DROP COLUMN realname_birth_month, DROP COLUMN realname_pi, DROP COLUMN realname_verified_at, DROP COLUMN email_verified`,
		`UPDATE accounts_schema SET version = 2`,
	} {
		if _, err := s.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = s.Close()
	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open a version 2 schema: %v", err)
	}
	defer s.Close()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	code := accounts.Code{
		ID: "v1", AccountID: "a1", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com",
		SecretHash: "h1", Created: created, Expires: created.Add(time.Hour),
	}
	if err := s.CreateCode(ctx, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyEmailCode(ctx, "v1", "h1", created.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Account(ctx, "a1"); err != nil || !a.EmailVerified {
		t.Fatalf("upgraded account after verify = %+v, %v", a, err)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_v2", DisplayName: "Ada"}); err != nil {
		t.Fatalf("Set public profile on v2->v4 upgraded db: %v", err)
	}
}

func TestOpenUpgradesVersion3Schema(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", Created: created}, "hash"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE account_public_profiles`,
		`DROP TABLE account_monthly_spend`,
		`ALTER TABLE accounts DROP COLUMN realname_status, DROP COLUMN realname_birth_year, DROP COLUMN realname_birth_month, DROP COLUMN realname_pi, DROP COLUMN realname_verified_at`,
		`UPDATE accounts_schema SET version = 3`,
	} {
		if _, err := s.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = s.Close()
	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open a version 3 schema: %v", err)
	}
	defer func() { _ = s.Close() }()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "Ada", DisplayName: "Ada Lovelace"}); err != nil {
		t.Fatalf("Set on upgraded db: %v", err)
	}
	got, err := dir.Users(ctx, nil, []string{"ada"})
	if err != nil || len(got) != 1 || got[0].AccountID != "a1" || got[0].DisplayName != "Ada Lovelace" {
		t.Fatalf("upgraded public profile = %+v, %v", got, err)
	}
}

func TestReopenKeepsPublicProfiles(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", Created: now}, "hash"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a2", Email: "bob@example.com", Created: now}, "hash"); err != nil {
		t.Fatal(err)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	dir.Now = func() time.Time { return now }
	dir.UsernameCooldown = time.Hour

	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{
		Username:    "Ａda_01",
		DisplayName: "Ada Lovelace",
		AvatarURL:   "https://example.com/ada.png",
		Lang:        "en",
		TimeZone:    "UTC",
		Metadata:    map[string]any{"rank": "gold"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("reopen 1: %v", err)
	}
	defer func() { _ = s.Close() }()
	dir = accounts.NewPublicDirectoryWithStore(s)
	now = now.Add(30 * time.Minute)
	dir.Now = func() time.Time { return now }
	dir.UsernameCooldown = time.Hour

	got, err := dir.Users(ctx, nil, []string{"ADA_01"})
	if err != nil || len(got) != 1 || got[0].AccountID != "a1" || got[0].Username != "ada_01" ||
		got[0].DisplayName != "Ada Lovelace" || got[0].Metadata["rank"] != "gold" {
		t.Fatalf("after reopen 1 = %+v, %v", got, err)
	}
	if _, err := dir.Set(ctx, "a2", accounts.ProfileUpdate{Username: "ada_01"}); !errors.Is(err, accounts.ErrTaken) {
		t.Fatalf("taken after reopen = %v, want ErrTaken", err)
	}
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "lovelace"}); !errors.Is(err, accounts.ErrUsernameCooldown) {
		t.Fatalf("cooldown after reopen = %v, want ErrUsernameCooldown", err)
	}
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_01", DisplayName: "Ada L."}); err != nil {
		t.Fatalf("display name edit after reopen = %v", err)
	}
	now = now.Add(30 * time.Minute)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "lovelace", DisplayName: "Ada L."}); err != nil {
		t.Fatalf("rename after cooldown = %v", err)
	}
	if err := s.DeleteAccount(ctx, "a1"); err != nil {
		t.Fatalf("DeleteAccount = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("reopen 2: %v", err)
	}
	dir = accounts.NewPublicDirectoryWithStore(s)
	dir.Now = func() time.Time { return now }
	if stale, err := dir.Users(ctx, []string{"a1"}, []string{"lovelace"}); err != nil || len(stale) != 0 {
		t.Fatalf("deleted profile after reopen = %+v, %v; want empty", stale, err)
	}
	if _, err := dir.Set(ctx, "a2", accounts.ProfileUpdate{Username: "lovelace", DisplayName: "Bob"}); err != nil {
		t.Fatalf("claim freed username after reopen = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("reopen 3: %v", err)
	}
	dir = accounts.NewPublicDirectoryWithStore(s)
	got, err = dir.Users(ctx, nil, []string{"lovelace"})
	if err != nil || len(got) != 1 || got[0].AccountID != "a2" || got[0].DisplayName != "Bob" {
		t.Fatalf("reclaimed username after reopen 3 = %+v, %v", got, err)
	}
}

func TestOpenUpgradesVersion4SchemaAndRealNameSpend(t *testing.T) {
	if os.Getenv(dsnEnv) == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	dsn := schemaDSN(t)
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", EmailVerified: true, Created: created}, "hash"); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE account_monthly_spend`,
		`ALTER TABLE accounts DROP COLUMN realname_status, DROP COLUMN realname_birth_year, DROP COLUMN realname_birth_month, DROP COLUMN realname_pi, DROP COLUMN realname_verified_at`,
		`UPDATE accounts_schema SET version = 4`,
	} {
		if _, err := s.DB().ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = s.Close()

	s, err = pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open a version 4 schema: %v", err)
	}
	defer s.Close()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	verifiedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.SetRealName(ctx, "a1", &accounts.RealName{
		Status:     accounts.RealNameVerified,
		BirthYear:  2012,
		BirthMonth: 5,
		PI:         "pi-pg-1",
		VerifiedAt: verifiedAt,
	}); err != nil {
		t.Fatalf("SetRealName: %v", err)
	}

	var okCount atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.CheckAndRecordSpend(ctx, "a1", "2026-12", 5000, 5000, 20000); err == nil {
				okCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := okCount.Load(); got != 4 {
		t.Fatalf("concurrent Postgres spend successes = %d, want 4", got)
	}
	total, err := s.MonthlySpend(ctx, "a1", "2026-12")
	if err != nil || total != 20000 {
		t.Fatalf("MonthlySpend = (%d, %v), want (20000, nil)", total, err)
	}
	a, err := s.Account(ctx, "a1")
	if err != nil || a.RealName == nil || a.RealName.Status != accounts.RealNameVerified || a.RealName.BirthYear != 2012 || a.RealName.BirthMonth != 5 || a.RealName.PI != "pi-pg-1" || !a.RealName.VerifiedAt.Equal(verifiedAt) {
		t.Fatalf("upgraded account RealName = %+v, %v", a.RealName, err)
	}
}
