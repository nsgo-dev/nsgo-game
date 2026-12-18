//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/storetest"
)

func TestContractInMemory(t *testing.T) {
	storetest.Run(t, func(t *testing.T) accounts.Store {
		s, err := sqlitestore.Open(t.Context(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestContractInFile(t *testing.T) {
	storetest.Run(t, func(t *testing.T) accounts.Store {
		s, err := sqlitestore.Open(t.Context(), filepath.Join(t.TempDir(), "accounts.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

func TestReopenKeepsAccounts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	if err := s.CreateAccount(ctx, accounts.Account{ID: "a1", Email: "ada@example.com", Created: created}, "hash", accounts.Identity{Provider: "steam", Subject: "765"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	a, err := s.AccountByIdentity(ctx, accounts.Identity{Provider: "steam", Subject: "765"})
	if err != nil || a.ID != "a1" || a.Email != "ada@example.com" || !a.Created.Equal(created) {
		t.Fatalf("after reopen: %+v, %v", a, err)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE accounts_schema SET version = 99`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if s, err := sqlitestore.Open(ctx, path); err == nil {
		_ = s.Close()
		t.Fatal("opened a database with a newer schema")
	}
}

func TestOpenRefusesBadPaths(t *testing.T) {
	for _, p := range []string{"", "a.db?mode=ro", "a.db#x"} {
		if _, err := sqlitestore.Open(context.Background(), p); err == nil {
			t.Errorf("Open(%q) succeeded", p)
		}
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

func TestStatsCountAccountsAndSessions(t *testing.T) {
	s, err := sqlitestore.Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	checkStats(t, s)
}

// version1Schema is the schema sqlstore wrote at version 1, before accounts had suspensions.
var version1Schema = []string{
	`CREATE TABLE accounts_schema (version INTEGER NOT NULL)`,
	`INSERT INTO accounts_schema (version) VALUES (1)`,
	`CREATE TABLE accounts (id TEXT PRIMARY KEY, email TEXT UNIQUE, password_hash TEXT NOT NULL DEFAULT '', created_at BIGINT NOT NULL)`,
	`CREATE TABLE account_identities (provider TEXT NOT NULL, subject TEXT NOT NULL, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, created_at BIGINT NOT NULL, PRIMARY KEY (provider, subject), UNIQUE (account_id, provider))`,
	`CREATE TABLE account_sessions (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL)`,
	`CREATE INDEX account_sessions_account ON account_sessions (account_id)`,
	`INSERT INTO accounts (id, email, password_hash, created_at) VALUES ('a1', 'ada@example.com', 'hash', 1795000000000)`,
	`INSERT INTO account_sessions (id, account_id, secret_hash, created_at) VALUES ('s1', 'a1', 'secret', 1795000000000)`,
}

func TestOpenUpgradesVersion1Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range version1Schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("open a version 1 database: %v", err)
	}
	// Close whichever store s is at the end, the reopened one included: Windows cannot remove a database file that is still open.
	defer func() { _ = s.Close() }()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after the upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	a, err := s.Account(ctx, "a1")
	if err != nil || a.Email != "ada@example.com" || a.EmailVerified || a.Suspension != nil {
		t.Fatalf("upgraded account = %+v, %v", a, err)
	}
	if err := s.SetSuspension(ctx, "a1", &accounts.Suspension{Since: a.Created, Reason: "spam", Actor: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	if sessions, err := s.Sessions(ctx, "a1"); err != nil || len(sessions) != 1 {
		t.Fatalf("upgraded sessions = %v, %v", sessions, err)
	}
	_ = s.Close()
	// Opening it again leaves the upgraded schema alone.
	s, err = sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if a, err := s.Account(ctx, "a1"); err != nil || a.Suspension == nil || a.Suspension.Reason != "spam" {
		t.Fatalf("after reopening: %+v, %v", a, err)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_v1", DisplayName: "Ada"}); err != nil {
		t.Fatalf("Set public profile on v1->v5 upgraded db: %v", err)
	}
}

// version2Schema is the schema sqlstore wrote at version 2, before email verification and codes existed.
var version2Schema = []string{
	`CREATE TABLE accounts_schema (version INTEGER NOT NULL)`,
	`INSERT INTO accounts_schema (version) VALUES (2)`,
	`CREATE TABLE accounts (id TEXT PRIMARY KEY, email TEXT UNIQUE, password_hash TEXT NOT NULL DEFAULT '', created_at BIGINT NOT NULL, suspended_at BIGINT, suspended_until BIGINT, suspension_reason TEXT NOT NULL DEFAULT '', suspended_by TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE account_identities (provider TEXT NOT NULL, subject TEXT NOT NULL, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, created_at BIGINT NOT NULL, PRIMARY KEY (provider, subject), UNIQUE (account_id, provider))`,
	`CREATE TABLE account_sessions (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL)`,
	`CREATE INDEX account_sessions_account ON account_sessions (account_id)`,
	`INSERT INTO accounts (id, email, password_hash, created_at) VALUES ('a1', 'ada@example.com', 'hash', 1795000000000)`,
}

func TestOpenUpgradesVersion2Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts-v2.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range version2Schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("open a version 2 database: %v", err)
	}
	defer func() { _ = s.Close() }()
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}
	a, err := s.Account(ctx, "a1")
	if err != nil || a.Email != "ada@example.com" || a.EmailVerified {
		t.Fatalf("upgraded account = %+v, %v", a, err)
	}
	code := accounts.Code{
		ID: "v1", AccountID: "a1", Kind: accounts.CodeVerifyEmail, Email: "ada@example.com",
		SecretHash: "h1", Created: a.Created, Expires: a.Created.Add(time.Hour),
	}
	if err := s.CreateCode(ctx, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyEmailCode(ctx, "v1", "h1", a.Created.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Account(ctx, "a1"); err != nil || !a.EmailVerified {
		t.Fatalf("account after verify on upgraded db = %+v, %v", a, err)
	}
	dir := accounts.NewPublicDirectoryWithStore(s)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_v2", DisplayName: "Ada"}); err != nil {
		t.Fatalf("Set public profile on v2->v5 upgraded db: %v", err)
	}
}

// version3Schema is the schema sqlstore wrote at version 3, before public profiles existed.
var version3Schema = []string{
	`CREATE TABLE accounts_schema (version INTEGER NOT NULL)`,
	`INSERT INTO accounts_schema (version) VALUES (3)`,
	`CREATE TABLE accounts (id TEXT PRIMARY KEY, email TEXT UNIQUE, email_verified INTEGER NOT NULL DEFAULT 0, password_hash TEXT NOT NULL DEFAULT '', created_at BIGINT NOT NULL, suspended_at BIGINT, suspended_until BIGINT, suspension_reason TEXT NOT NULL DEFAULT '', suspended_by TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE account_identities (provider TEXT NOT NULL, subject TEXT NOT NULL, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, created_at BIGINT NOT NULL, PRIMARY KEY (provider, subject), UNIQUE (account_id, provider))`,
	`CREATE TABLE account_sessions (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL)`,
	`CREATE INDEX account_sessions_account ON account_sessions (account_id)`,
	`CREATE TABLE account_codes (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, kind TEXT NOT NULL, email TEXT NOT NULL, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL, expires_at BIGINT NOT NULL)`,
	`CREATE INDEX account_codes_account ON account_codes (account_id)`,
	`INSERT INTO accounts (id, email, email_verified, password_hash, created_at) VALUES ('a1', 'ada@example.com', 1, 'hash', 1795000000000)`,
}

func TestOpenUpgradesVersion3Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts-v3.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range version3Schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("open a version 3 database: %v", err)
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
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen upgraded db: %v", err)
	}
	dir = accounts.NewPublicDirectoryWithStore(s)
	got, err := dir.Users(ctx, nil, []string{"ada"})
	if err != nil || len(got) != 1 || got[0].AccountID != "a1" || got[0].DisplayName != "Ada Lovelace" {
		t.Fatalf("after reopen on upgraded db = %+v, %v", got, err)
	}
}

func TestReopenKeepsPublicProfiles(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "profiles.db")
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	s, err := sqlitestore.Open(ctx, path)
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

	// Reopen: profile, uniqueness, and rename cooldown must survive restart.
	s, err = sqlitestore.Open(ctx, path)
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
		got[0].DisplayName != "Ada Lovelace" || got[0].AvatarURL != "https://example.com/ada.png" ||
		got[0].Lang != "en" || got[0].TimeZone != "UTC" || got[0].Metadata["rank"] != "gold" {
		t.Fatalf("after reopen 1 = %+v, %v", got, err)
	}
	if _, err := dir.Set(ctx, "a2", accounts.ProfileUpdate{Username: "ada_01"}); !errors.Is(err, accounts.ErrTaken) {
		t.Fatalf("taken after reopen = %v, want ErrTaken", err)
	}
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "lovelace"}); !errors.Is(err, accounts.ErrUsernameCooldown) {
		t.Fatalf("cooldown after reopen = %v, want ErrUsernameCooldown", err)
	}
	// Editing display name with the same username succeeds without resetting the rename cooldown.
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "ada_01", DisplayName: "Ada L."}); err != nil {
		t.Fatalf("display name edit after reopen = %v", err)
	}
	// Once the original 1h cooldown passes, rename succeeds.
	now = now.Add(30 * time.Minute)
	if _, err := dir.Set(ctx, "a1", accounts.ProfileUpdate{Username: "lovelace", DisplayName: "Ada L."}); err != nil {
		t.Fatalf("rename after cooldown = %v", err)
	}
	// DeleteAccount frees "lovelace" atomically and persists across restart.
	if err := s.DeleteAccount(ctx, "a1"); err != nil {
		t.Fatalf("DeleteAccount = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = sqlitestore.Open(ctx, path)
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

	s, err = sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen 3: %v", err)
	}
	dir = accounts.NewPublicDirectoryWithStore(s)
	got, err = dir.Users(ctx, nil, []string{"lovelace"})
	if err != nil || len(got) != 1 || got[0].AccountID != "a2" || got[0].DisplayName != "Bob" {
		t.Fatalf("reclaimed username after reopen 3 = %+v, %v", got, err)
	}
}

// version4Schema is the schema sqlstore wrote at version 4, before real-name verification and monthly spend existed.
var version4Schema = []string{
	`CREATE TABLE accounts_schema (version INTEGER NOT NULL)`,
	`INSERT INTO accounts_schema (version) VALUES (4)`,
	`CREATE TABLE accounts (id TEXT PRIMARY KEY, email TEXT UNIQUE, email_verified INTEGER NOT NULL DEFAULT 0, password_hash TEXT NOT NULL DEFAULT '', created_at BIGINT NOT NULL, suspended_at BIGINT, suspended_until BIGINT, suspension_reason TEXT NOT NULL DEFAULT '', suspended_by TEXT NOT NULL DEFAULT '')`,
	`CREATE TABLE account_identities (provider TEXT NOT NULL, subject TEXT NOT NULL, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, created_at BIGINT NOT NULL, PRIMARY KEY (provider, subject), UNIQUE (account_id, provider))`,
	`CREATE TABLE account_sessions (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL)`,
	`CREATE INDEX account_sessions_account ON account_sessions (account_id)`,
	`CREATE TABLE account_codes (id TEXT PRIMARY KEY, account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, kind TEXT NOT NULL, email TEXT NOT NULL, secret_hash TEXT NOT NULL, created_at BIGINT NOT NULL, expires_at BIGINT NOT NULL)`,
	`CREATE INDEX account_codes_account ON account_codes (account_id)`,
	`CREATE TABLE account_public_profiles (account_id TEXT PRIMARY KEY, username TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '', avatar_url TEXT NOT NULL DEFAULT '', lang TEXT NOT NULL DEFAULT '', time_zone TEXT NOT NULL DEFAULT '', metadata_json TEXT NOT NULL DEFAULT '', updated_at BIGINT NOT NULL, username_changed_at BIGINT NOT NULL)`,
	`CREATE UNIQUE INDEX account_public_profiles_username_lower ON account_public_profiles (lower(username))`,
	`INSERT INTO accounts (id, email, email_verified, password_hash, created_at) VALUES ('a1', 'ada@example.com', 1, 'hash', 1795000000000)`,
}

func TestOpenUpgradesVersion4SchemaAndRealNameSpend(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "accounts-v4.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range version4Schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("open a version 4 database: %v", err)
	}
	var version int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version); err != nil || version != sqlstore.SchemaVersion {
		t.Fatalf("schema version after upgrade = %d, %v; want %d", version, err, sqlstore.SchemaVersion)
	}

	verifiedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if err := s.SetRealName(ctx, "a1", &accounts.RealName{
		Status:     accounts.RealNameVerified,
		BirthYear:  2012,
		BirthMonth: 5,
		PI:         "pi-sqlite-1",
		VerifiedAt: verifiedAt,
	}); err != nil {
		t.Fatalf("SetRealName: %v", err)
	}

	// Concurrent spend checks against a 20000 fen cap (5000 fen each -> at most 4 succeed).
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
		t.Fatalf("concurrent SQLite spend successes = %d, want 4", got)
	}
	if _, err := s.CheckAndRecordSpend(ctx, "a1", "2026-12", 100, 5000, 20000); !errors.Is(err, accounts.ErrSpendCapExceeded) {
		t.Fatalf("post-cap SQLite spend err = %v, want ErrSpendCapExceeded", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify RealName and MonthlySpend persisted cleanly.
	s, err = sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = s.Close() }()
	a, err := s.Account(ctx, "a1")
	if err != nil || a.RealName == nil || a.RealName.Status != accounts.RealNameVerified || a.RealName.BirthYear != 2012 || a.RealName.BirthMonth != 5 || a.RealName.PI != "pi-sqlite-1" || !a.RealName.VerifiedAt.Equal(verifiedAt) {
		t.Fatalf("after reopen RealName = %+v, err=%v", a.RealName, err)
	}
	total, err := s.MonthlySpend(ctx, "a1", "2026-12")
	if err != nil || total != 20000 {
		t.Fatalf("after reopen MonthlySpend = (%d, %v), want (20000, nil)", total, err)
	}
}
