// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore is an accounts.Store over database/sql, shared by the SQLite (package sqlitestore) and Postgres (package pgstore) stores. Open a store with one of those; use this package directly only to add another SQL database through a Dialect.
//
// The schema is six tables, created by New when missing and versioned in accounts_schema:
//   - accounts: id, email (unique, null for none), email_verified, password_hash, created_at, the suspension columns (suspended_at, suspended_until, suspension_reason, suspended_by), and the real-name verification columns (realname_status, realname_birth_year, realname_birth_month, realname_pi, realname_verified_at)
//   - account_identities: provider and subject (the key), account_id (unique per provider), created_at
//   - account_sessions: id, account_id, secret_hash, created_at
//   - account_codes: id, account_id, kind, email, secret_hash, created_at, expires_at
//   - account_public_profiles: account_id, username (case-insensitively unique), display_name, avatar_url, lang, time_zone, metadata_json, updated_at, username_changed_at
//   - account_monthly_spend: account_id, month ("YYYY-MM" CST), total_fen
//
// Times are Unix milliseconds. Uniqueness is enforced by the database's constraints, so concurrent services sharing one database cannot give one email address, identity or username to two accounts.
package sqlstore

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
)

// SchemaVersion is the schema version New creates and accepts. Version 2 added the suspension columns of accounts; version 3 added email_verified and account_codes; version 4 added account_public_profiles; version 5 added the real-name verification columns of accounts and account_monthly_spend. New upgrades version 1, 2, 3 and 4 databases in place.
const SchemaVersion = 5

// Dialect is what differs between SQL databases.
type Dialect struct {
	// Name names the database in errors.
	Name string
	// Numbered is true for "$1" placeholders, false for "?".
	Numbered bool
	// IsUnique reports whether err is a unique or primary key constraint violation.
	IsUnique func(err error) bool
	// MigrateLock, when set, runs first in the migration's transaction to serialize migrations of several processes, such as Postgres's pg_advisory_xact_lock.
	MigrateLock string
	// RowLock is appended to a SELECT of one account in a transaction to lock its row until the transaction ends, such as Postgres's " FOR UPDATE". The store reads the account this way before it checks and changes its credentials and sessions, so that UnlinkIdentity, ChangePasswordHash and CreateSession on one account run one at a time. Leave it empty only for a database whose write transactions already run one at a time, such as SQLite with _txlock=immediate.
	RowLock string
}

// Store is an accounts.Store in a SQL database.
type Store struct {
	db *sql.DB
	d  Dialect
}

var (
	_ accounts.Store              = (*Store)(nil)
	_ accounts.PublicProfileStore = (*Store)(nil)
	_ accounts.RealNameStore      = (*Store)(nil)
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS accounts_schema (version INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS accounts (
		id TEXT PRIMARY KEY,
		email TEXT UNIQUE,
		password_hash TEXT NOT NULL DEFAULT '',
		created_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS account_identities (
		provider TEXT NOT NULL,
		subject TEXT NOT NULL,
		account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
		created_at BIGINT NOT NULL,
		PRIMARY KEY (provider, subject),
		UNIQUE (account_id, provider)
	)`,
	`CREATE TABLE IF NOT EXISTS account_sessions (
		id TEXT PRIMARY KEY,
		account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
		secret_hash TEXT NOT NULL,
		created_at BIGINT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS account_sessions_account ON account_sessions (account_id)`,
}

// upgrades[v] takes a version v+1 schema to version v+2; schema creates version 1.
var upgrades = [][]string{
	{
		`ALTER TABLE accounts ADD COLUMN suspended_at BIGINT`,
		`ALTER TABLE accounts ADD COLUMN suspended_until BIGINT`,
		`ALTER TABLE accounts ADD COLUMN suspension_reason TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE accounts ADD COLUMN suspended_by TEXT NOT NULL DEFAULT ''`,
	},
	{
		`ALTER TABLE accounts ADD COLUMN email_verified INTEGER NOT NULL DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS account_codes (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			email TEXT NOT NULL,
			secret_hash TEXT NOT NULL,
			created_at BIGINT NOT NULL,
			expires_at BIGINT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS account_codes_account ON account_codes (account_id)`,
	},
	{
		`CREATE TABLE IF NOT EXISTS account_public_profiles (
			account_id TEXT PRIMARY KEY,
			username TEXT NOT NULL,
			display_name TEXT NOT NULL DEFAULT '',
			avatar_url TEXT NOT NULL DEFAULT '',
			lang TEXT NOT NULL DEFAULT '',
			time_zone TEXT NOT NULL DEFAULT '',
			metadata_json TEXT NOT NULL DEFAULT '',
			updated_at BIGINT NOT NULL,
			username_changed_at BIGINT NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS account_public_profiles_username_lower ON account_public_profiles (lower(username))`,
	},
	{
		`ALTER TABLE accounts ADD COLUMN realname_status TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE accounts ADD COLUMN realname_birth_year INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE accounts ADD COLUMN realname_birth_month INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE accounts ADD COLUMN realname_pi TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE accounts ADD COLUMN realname_verified_at BIGINT`,
		`CREATE TABLE IF NOT EXISTS account_monthly_spend (
			account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			month TEXT NOT NULL,
			total_fen BIGINT NOT NULL DEFAULT 0 CHECK (total_fen >= 0),
			PRIMARY KEY (account_id, month)
		)`,
	},
}

// accountColumns are the columns scanAccount reads, in its order.
const accountColumns = `id, email, email_verified, password_hash, created_at, suspended_at, suspended_until, suspension_reason, suspended_by, realname_status, realname_birth_year, realname_birth_month, realname_pi, realname_verified_at`

// New returns a store on db, creating the schema when it is missing. It refuses a database whose schema is newer than SchemaVersion.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.IsUnique == nil {
		return nil, errors.New("sqlstore: need a database and a dialect with IsUnique")
	}
	s := &Store{db: db, d: d}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("migrate", err)
	}
	defer func() { _ = tx.Rollback() }()
	if s.d.MigrateLock != "" {
		if _, err := tx.ExecContext(ctx, s.d.MigrateLock); err != nil {
			return s.wrap("migrate", err)
		}
	}
	for _, stmt := range schema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return s.wrap("migrate", err)
		}
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM accounts_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// A new database: schema has just created version 1.
		version = 1
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO accounts_schema (version) VALUES (?)`), version); err != nil {
			return s.wrap("migrate", err)
		}
	case err != nil:
		return s.wrap("migrate", err)
	case version > SchemaVersion:
		return fmt.Errorf("sqlstore: %s schema version %d is newer than %d", s.d.Name, version, SchemaVersion)
	case version < 1:
		return fmt.Errorf("sqlstore: %s schema version %d is not a version this store wrote", s.d.Name, version)
	}
	if version == SchemaVersion {
		return s.wrap("migrate", tx.Commit())
	}
	for _, step := range upgrades[version-1:] {
		for _, stmt := range step {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return s.wrap("migrate", err)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE accounts_schema SET version = ?`), SchemaVersion); err != nil {
		return s.wrap("migrate", err)
	}
	return s.wrap("migrate", tx.Commit())
}

// DB returns the store's database.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the store's database.
func (s *Store) Close() error { return s.db.Close() }

// Stats is how much a store holds, for a service's metrics.
type Stats struct {
	// Accounts is the number of accounts.
	Accounts int64
	// Sessions is the number of open device sessions: sessions signed in and not yet signed out, replaced or ended with their account.
	Sessions int64
}

// Stats counts the store's accounts and sessions. It reads both tables in full, so call it at a scrape's pace, not per request.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := scanStats(ctx, s.db, &st)
	return st, s.wrap("stats", err)
}

// ReadStats is Store.Stats on db, another handle on a store's database, such as the read-only one sqlitestore.OpenReader opens, so the full scans run beside the store's connection rather than on it.
func ReadStats(ctx context.Context, db *sql.DB) (Stats, error) {
	var st Stats
	if err := scanStats(ctx, db, &st); err != nil {
		return Stats{}, fmt.Errorf("sqlstore: stats: %w", err)
	}
	return st, nil
}

func scanStats(ctx context.Context, db *sql.DB, st *Stats) error {
	return db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM accounts), (SELECT COUNT(*) FROM account_sessions)`).Scan(&st.Accounts, &st.Sessions)
}

// q rewrites "?" placeholders for the dialect.
func (s *Store) q(query string) string {
	if !s.d.Numbered {
		return query
	}
	var b strings.Builder
	n := 0
	for _, c := range query {
		if c == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (s *Store) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("sqlstore: %s %s: %w", s.d.Name, op, err)
}

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func millis(t time.Time) int64 { return t.UnixMilli() }

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateAccount implements accounts.Store.
func (s *Store) CreateAccount(ctx context.Context, a accounts.Account, passwordHash string, identities ...accounts.Identity) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("create account", err)
	}
	defer func() { _ = tx.Rollback() }()
	since, until, reason, by := suspensionColumns(a.Suspension)
	rnStatus, rnYear, rnMonth, rnPI, rnVerifiedAt := realNameColumns(a.RealName)
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO accounts (id, email, email_verified, password_hash, created_at, suspended_at, suspended_until, suspension_reason, suspended_by, realname_status, realname_birth_year, realname_birth_month, realname_pi, realname_verified_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		a.ID, nullable(a.Email), boolInt(a.EmailVerified), passwordHash, millis(a.Created), since, until, reason, by, rnStatus, rnYear, rnMonth, rnPI, rnVerifiedAt); err != nil {
		if s.d.IsUnique(err) {
			return accounts.ErrTaken
		}
		return s.wrap("create account", err)
	}
	for _, id := range identities {
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO account_identities (provider, subject, account_id, created_at) VALUES (?, ?, ?, ?)`),
			id.Provider, id.Subject, a.ID, millis(a.Created)); err != nil {
			if s.d.IsUnique(err) {
				return accounts.ErrTaken
			}
			return s.wrap("create account", err)
		}
	}
	return s.wrap("create account", tx.Commit())
}

// suspensionColumns are the values of the suspension columns for sp.
func suspensionColumns(sp *accounts.Suspension) (since, until any, reason, by string) {
	if sp == nil {
		return nil, nil, "", ""
	}
	if !sp.Until.IsZero() {
		until = millis(sp.Until)
	}
	return millis(sp.Since), until, sp.Reason, sp.Actor
}

// realNameColumns are the values of the real-name verification columns for rn.
func realNameColumns(rn *accounts.RealName) (status string, birthYear, birthMonth int, pi string, verifiedAt any) {
	if rn == nil || rn.Status == accounts.RealNameUnverified {
		return "", 0, 0, "", nil
	}
	if !rn.VerifiedAt.IsZero() {
		verifiedAt = millis(rn.VerifiedAt)
	}
	return string(rn.Status), rn.BirthYear, rn.BirthMonth, rn.PI, verifiedAt
}

// scanner is a *sql.Row or *sql.Rows.
type scanner interface{ Scan(dest ...any) error }

// scanAccountRow reads the accountColumns of one row.
func scanAccountRow(row scanner) (accounts.Account, string, error) {
	var a accounts.Account
	var email, reason, by sql.NullString
	var emailVerified int
	var hash string
	var created int64
	var since, until sql.NullInt64
	var rnStatus, rnPI string
	var rnYear, rnMonth int
	var rnVerifiedAt sql.NullInt64
	if err := row.Scan(&a.ID, &email, &emailVerified, &hash, &created, &since, &until, &reason, &by, &rnStatus, &rnYear, &rnMonth, &rnPI, &rnVerifiedAt); err != nil {
		return accounts.Account{}, "", err
	}
	a.Email = email.String
	a.EmailVerified = emailVerified != 0
	a.Created = fromMillis(created)
	if since.Valid {
		a.Suspension = &accounts.Suspension{Since: fromMillis(since.Int64), Reason: reason.String, Actor: by.String}
		if until.Valid {
			a.Suspension.Until = fromMillis(until.Int64)
		}
	}
	if rnStatus != "" {
		rn := &accounts.RealName{
			Status:     accounts.RealNameStatus(rnStatus),
			BirthYear:  rnYear,
			BirthMonth: rnMonth,
			PI:         rnPI,
		}
		if rnVerifiedAt.Valid {
			rn.VerifiedAt = fromMillis(rnVerifiedAt.Int64)
		}
		a.RealName = rn
	}
	return a, hash, nil
}

func (s *Store) scanAccount(row *sql.Row) (accounts.Account, string, error) {
	a, hash, err := scanAccountRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return accounts.Account{}, "", accounts.ErrNotFound
	}
	if err != nil {
		return accounts.Account{}, "", s.wrap("read account", err)
	}
	return a, hash, nil
}

// Account implements accounts.Store.
func (s *Store) Account(ctx context.Context, id string) (accounts.Account, error) {
	a, _, err := s.scanAccount(s.db.QueryRowContext(ctx, s.q(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`), id))
	return a, err
}

// AccountByEmail implements accounts.Store.
func (s *Store) AccountByEmail(ctx context.Context, email string) (accounts.Account, string, error) {
	if email == "" {
		return accounts.Account{}, "", accounts.ErrNotFound
	}
	return s.scanAccount(s.db.QueryRowContext(ctx, s.q(`SELECT `+accountColumns+` FROM accounts WHERE email = ?`), email))
}

// SetEmail implements accounts.Store.
func (s *Store) SetEmail(ctx context.Context, id, email, passwordHash string) error {
	if email == "" {
		return accounts.ErrInvalidEmail
	}
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE accounts SET email = ?, password_hash = ? WHERE id = ? AND email IS NULL`), email, passwordHash, id)
	if err != nil {
		if s.d.IsUnique(err) {
			return accounts.ErrTaken
		}
		return s.wrap("set email", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return s.wrap("set email", err)
	} else if n == 1 {
		return nil
	}
	if _, err := s.Account(ctx, id); err != nil {
		return err
	}
	return accounts.ErrAlreadyLinked
}

// lockAccount reads account id and its password hash in tx, locking its row until tx ends (Dialect.RowLock), or returns accounts.ErrNotFound.
func (s *Store) lockAccount(ctx context.Context, tx *sql.Tx, op, id string) (accounts.Account, string, error) {
	a, hash, err := scanAccountRow(tx.QueryRowContext(ctx, s.q(`SELECT `+accountColumns+` FROM accounts WHERE id = ?`+s.d.RowLock), id))
	if errors.Is(err, sql.ErrNoRows) {
		return accounts.Account{}, "", accounts.ErrNotFound
	}
	return a, hash, s.wrap(op, err)
}

// SetPasswordHash implements accounts.Store.
func (s *Store) SetPasswordHash(ctx context.Context, id, oldHash, newHash string) error {
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE accounts SET password_hash = ? WHERE id = ? AND email IS NOT NULL AND password_hash = ?`), newHash, id, oldHash)
	if err != nil {
		return s.wrap("set password hash", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return s.wrap("set password hash", err)
	}
	if n == 0 {
		return accounts.ErrNotFound
	}
	return nil
}

// ChangePasswordHash implements accounts.Store. It locks the account's row, so a CreateSession of the account waits for it or runs before it.
func (s *Store) ChangePasswordHash(ctx context.Context, id, passwordHash, keepSession string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("change password hash", err)
	}
	defer func() { _ = tx.Rollback() }()
	a, _, err := s.lockAccount(ctx, tx, "change password hash", id)
	if err != nil {
		return err
	}
	if a.Email == "" {
		return accounts.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE accounts SET password_hash = ? WHERE id = ?`), passwordHash, id); err != nil {
		return s.wrap("change password hash", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_sessions WHERE account_id = ? AND id <> ?`), id, keepSession); err != nil {
		return s.wrap("change password hash", err)
	}
	return s.wrap("change password hash", tx.Commit())
}

// LinkIdentity implements accounts.Store.
func (s *Store) LinkIdentity(ctx context.Context, id string, identity accounts.Identity, at time.Time) error {
	if _, err := s.Account(ctx, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO account_identities (provider, subject, account_id, created_at) VALUES (?, ?, ?, ?)`),
		identity.Provider, identity.Subject, id, millis(at))
	if err == nil {
		return nil
	}
	if !s.d.IsUnique(err) {
		return s.wrap("link identity", err)
	}
	owner, err := s.AccountByIdentity(ctx, identity)
	switch {
	case err == nil && owner.ID == id:
		return nil
	case err == nil:
		return accounts.ErrTaken
	case errors.Is(err, accounts.ErrNotFound):
		// The (account, provider) constraint refused it: the account has another identity of the provider.
		return accounts.ErrAlreadyLinked
	default:
		return err
	}
}

// UnlinkIdentity implements accounts.Store. It locks the account's row before it counts the account's credentials, so two unlinks of one account run one at a time and the second sees what the first removed.
func (s *Store) UnlinkIdentity(ctx context.Context, id, provider string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("unlink identity", err)
	}
	defer func() { _ = tx.Rollback() }()
	a, _, err := s.lockAccount(ctx, tx, "unlink identity", id)
	if err != nil {
		return err
	}
	var found, others int
	if err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(CASE WHEN provider = ? THEN 1 END), COUNT(CASE WHEN provider <> ? THEN 1 END) FROM account_identities WHERE account_id = ?`),
		provider, provider, id).Scan(&found, &others); err != nil {
		return s.wrap("unlink identity", err)
	}
	if found == 0 {
		return accounts.ErrNotFound
	}
	if a.Email == "" && others == 0 {
		return accounts.ErrLastCredential
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_identities WHERE account_id = ? AND provider = ?`), id, provider); err != nil {
		return s.wrap("unlink identity", err)
	}
	return s.wrap("unlink identity", tx.Commit())
}

// AccountByIdentity implements accounts.Store.
func (s *Store) AccountByIdentity(ctx context.Context, identity accounts.Identity) (accounts.Account, error) {
	a, _, err := s.scanAccount(s.db.QueryRowContext(ctx, s.q(`SELECT `+accountColumns+` FROM accounts
		WHERE id = (SELECT account_id FROM account_identities WHERE provider = ? AND subject = ?)`), identity.Provider, identity.Subject))
	return a, err
}

// Identities implements accounts.Store.
func (s *Store) Identities(ctx context.Context, id string) ([]accounts.Identity, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT provider, subject FROM account_identities WHERE account_id = ? ORDER BY provider`), id)
	if err != nil {
		return nil, s.wrap("identities", err)
	}
	defer func() { _ = rows.Close() }()
	var out []accounts.Identity
	for rows.Next() {
		var i accounts.Identity
		if err := rows.Scan(&i.Provider, &i.Subject); err != nil {
			return nil, s.wrap("identities", err)
		}
		out = append(out, i)
	}
	return out, s.wrap("identities", rows.Err())
}

// CreateSession implements accounts.Store. It locks the account's row, so it runs either before a ChangePasswordHash or SetSuspension of the account or after it, never in between.
func (s *Store) CreateSession(ctx context.Context, sess accounts.Session) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("create session", err)
	}
	defer func() { _ = tx.Rollback() }()
	a, hash, err := s.lockAccount(ctx, tx, "create session", sess.AccountID)
	if err != nil {
		return err
	}
	if sess.PasswordHash != "" && sess.PasswordHash != hash {
		return accounts.ErrInvalidCredentials
	}
	if a.Suspension.ActiveAt(sess.Created) {
		return accounts.ErrSuspended
	}
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO account_sessions (id, account_id, secret_hash, created_at) VALUES (?, ?, ?, ?)`),
		sess.ID, sess.AccountID, sess.SecretHash, millis(sess.Created)); err != nil {
		if s.d.IsUnique(err) {
			return accounts.ErrTaken
		}
		return s.wrap("create session", err)
	}
	return s.wrap("create session", tx.Commit())
}

// Session implements accounts.Store.
func (s *Store) Session(ctx context.Context, id string) (accounts.Session, error) {
	var sess accounts.Session
	var created int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT id, account_id, secret_hash, created_at FROM account_sessions WHERE id = ?`), id).
		Scan(&sess.ID, &sess.AccountID, &sess.SecretHash, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return accounts.Session{}, accounts.ErrNotFound
	}
	if err != nil {
		return accounts.Session{}, s.wrap("session", err)
	}
	sess.Created = fromMillis(created)
	return sess, nil
}

// DeleteSession implements accounts.Store.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM account_sessions WHERE id = ?`), id)
	if err != nil {
		return s.wrap("delete session", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return s.wrap("delete session", err)
	}
	if n == 0 {
		return accounts.ErrNotFound
	}
	return nil
}

// DeleteAccount implements accounts.Store. Foreign-key cascades remove all identities, sessions and codes, and the transaction removes any public profile and frees its username atomically.
func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("delete account", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.q(`DELETE FROM accounts WHERE id = ?`), id)
	if err != nil {
		return s.wrap("delete account", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return s.wrap("delete account", err)
	}
	if n == 0 {
		return accounts.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_public_profiles WHERE account_id = ?`), id); err != nil {
		return s.wrap("delete account", err)
	}
	return s.wrap("delete account", tx.Commit())
}

// SearchAccounts implements accounts.Store. A prefix is compared with substr rather than LIKE, so '%' and '_' in it match only themselves. Pages are ordered by the database's ordering of IDs, which for the service's lowercase hex IDs is their byte order.
func (s *Store) SearchAccounts(ctx context.Context, q accounts.AccountQuery, cursor string, limit int) (accounts.AccountPage, error) {
	if limit < 1 || limit > accounts.MaxSearchLimit {
		return accounts.AccountPage{}, accounts.ErrInvalidSearchLimit
	}
	var where strings.Builder
	where.WriteString(`id > ?`)
	args := []any{cursor}
	prefix := func(column, p string) {
		if p != "" {
			fmt.Fprintf(&where, ` AND substr(%s, 1, ?) = ?`, column)
			args = append(args, utf8.RuneCountInString(p), p)
		}
	}
	prefix("id", q.IDPrefix)
	prefix("email", q.EmailPrefix)
	if !q.CreatedFrom.IsZero() {
		where.WriteString(` AND created_at >= ?`)
		args = append(args, millis(q.CreatedFrom))
	}
	if !q.CreatedBefore.IsZero() {
		where.WriteString(` AND created_at < ?`)
		args = append(args, millis(q.CreatedBefore))
	}
	if q.Provider != "" || q.Subject != "" {
		where.WriteString(` AND EXISTS (SELECT 1 FROM account_identities i WHERE i.account_id = accounts.id`)
		if q.Provider != "" {
			where.WriteString(` AND i.provider = ?`)
			args = append(args, q.Provider)
		}
		if q.Subject != "" {
			where.WriteString(` AND i.subject = ?`)
			args = append(args, q.Subject)
		}
		where.WriteString(`)`)
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+accountColumns+` FROM accounts WHERE `+where.String()+` ORDER BY id LIMIT ?`), args...)
	if err != nil {
		return accounts.AccountPage{}, s.wrap("search accounts", err)
	}
	defer func() { _ = rows.Close() }()
	var page accounts.AccountPage
	for rows.Next() {
		a, _, err := scanAccountRow(rows)
		if err != nil {
			return accounts.AccountPage{}, s.wrap("search accounts", err)
		}
		page.Accounts = append(page.Accounts, a)
	}
	if err := rows.Err(); err != nil {
		return accounts.AccountPage{}, s.wrap("search accounts", err)
	}
	if len(page.Accounts) > limit {
		page.Accounts = page.Accounts[:limit]
		page.Next = page.Accounts[limit-1].ID
	}
	return page, nil
}

// SetSuspension implements accounts.Store. It locks the account's row, so a CreateSession of the account runs before it or after it.
func (s *Store) SetSuspension(ctx context.Context, id string, sp *accounts.Suspension) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("set suspension", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := s.lockAccount(ctx, tx, "set suspension", id); err != nil {
		return err
	}
	since, until, reason, by := suspensionColumns(sp)
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE accounts SET suspended_at = ?, suspended_until = ?, suspension_reason = ?, suspended_by = ? WHERE id = ?`),
		since, until, reason, by, id); err != nil {
		return s.wrap("set suspension", err)
	}
	return s.wrap("set suspension", tx.Commit())
}

// RemoveIdentity implements accounts.Store.
func (s *Store) RemoveIdentity(ctx context.Context, id, provider string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM account_identities WHERE account_id = ? AND provider = ?`), id, provider)
	if err != nil {
		return s.wrap("remove identity", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return s.wrap("remove identity", err)
	}
	if n == 0 {
		return accounts.ErrNotFound
	}
	return nil
}

// Sessions implements accounts.Store.
func (s *Store) Sessions(ctx context.Context, id string) ([]accounts.Session, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT id, account_id, secret_hash, created_at FROM account_sessions WHERE account_id = ? ORDER BY created_at, id`), id)
	if err != nil {
		return nil, s.wrap("sessions", err)
	}
	defer func() { _ = rows.Close() }()
	var out []accounts.Session
	for rows.Next() {
		var sess accounts.Session
		var created int64
		if err := rows.Scan(&sess.ID, &sess.AccountID, &sess.SecretHash, &created); err != nil {
			return nil, s.wrap("sessions", err)
		}
		sess.Created = fromMillis(created)
		out = append(out, sess)
	}
	return out, s.wrap("sessions", rows.Err())
}

// DeleteSessions implements accounts.Store. It locks the account's row, so a session the account opens at the same time is either deleted or created after it.
func (s *Store) DeleteSessions(ctx context.Context, id string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, s.wrap("delete sessions", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := s.lockAccount(ctx, tx, "delete sessions", id); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_sessions WHERE account_id = ?`), id)
	if err != nil {
		return 0, s.wrap("delete sessions", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, s.wrap("delete sessions", err)
	}
	return int(n), s.wrap("delete sessions", tx.Commit())
}

// CreateCode implements accounts.Store.
func (s *Store) CreateCode(ctx context.Context, c accounts.Code) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("create code", err)
	}
	defer func() { _ = tx.Rollback() }()
	a, _, err := s.lockAccount(ctx, tx, "create code", c.AccountID)
	if err != nil {
		return err
	}
	if a.Email == "" || a.Email != c.Email {
		return accounts.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_codes WHERE account_id = ? AND expires_at <= ?`), c.AccountID, millis(c.Created)); err != nil {
		return s.wrap("create code", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO account_codes (id, account_id, kind, email, secret_hash, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		c.ID, c.AccountID, c.Kind, c.Email, c.SecretHash, millis(c.Created), millis(c.Expires)); err != nil {
		if s.d.IsUnique(err) {
			return accounts.ErrTaken
		}
		return s.wrap("create code", err)
	}
	return s.wrap("create code", tx.Commit())
}

// Code implements accounts.Store.
func (s *Store) Code(ctx context.Context, id string) (accounts.Code, error) {
	var c accounts.Code
	var created, expires int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT id, account_id, kind, email, secret_hash, created_at, expires_at FROM account_codes WHERE id = ?`), id).
		Scan(&c.ID, &c.AccountID, &c.Kind, &c.Email, &c.SecretHash, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return accounts.Code{}, accounts.ErrNotFound
	}
	if err != nil {
		return accounts.Code{}, s.wrap("code", err)
	}
	c.Created = fromMillis(created)
	c.Expires = fromMillis(expires)
	return c, nil
}

// DeleteCode implements accounts.Store.
func (s *Store) DeleteCode(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM account_codes WHERE id = ?`), id)
	if err != nil {
		return s.wrap("delete code", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return s.wrap("delete code", err)
	}
	if n == 0 {
		return accounts.ErrNotFound
	}
	return nil
}

// VerifyEmailCode implements accounts.Store. It locks the account's row before re-checking and consuming the code, so concurrent verifications with the same code run one at a time and only the first succeeds.
func (s *Store) VerifyEmailCode(ctx context.Context, id, secretHash string, at time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", s.wrap("verify email code", err)
	}
	defer func() { _ = tx.Rollback() }()
	var accountID string
	err = tx.QueryRowContext(ctx, s.q(`SELECT account_id FROM account_codes WHERE id = ? AND kind = ?`), id, accounts.CodeVerifyEmail).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", s.wrap("verify email code", err)
	}
	a, _, err := s.lockAccount(ctx, tx, "verify email code", accountID)
	if errors.Is(err, accounts.ErrNotFound) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", err
	}
	var email, storedHash string
	var expires int64
	err = tx.QueryRowContext(ctx, s.q(`SELECT email, secret_hash, expires_at FROM account_codes WHERE id = ? AND kind = ? AND account_id = ?`),
		id, accounts.CodeVerifyEmail, accountID).Scan(&email, &storedHash, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", s.wrap("verify email code", err)
	}
	if subtle.ConstantTimeCompare([]byte(secretHash), []byte(storedHash)) != 1 {
		return "", accounts.ErrInvalidCode
	}
	if !at.Before(fromMillis(expires)) || a.Email == "" || a.Email != email {
		return "", accounts.ErrInvalidCode
	}
	if a.Suspension.ActiveAt(at) {
		return a.ID, accounts.ErrSuspended
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE accounts SET email_verified = 1 WHERE id = ?`), a.ID); err != nil {
		return "", s.wrap("verify email code", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_codes WHERE account_id = ? AND kind = ?`), a.ID, accounts.CodeVerifyEmail); err != nil {
		return "", s.wrap("verify email code", err)
	}
	if err := tx.Commit(); err != nil {
		return "", s.wrap("verify email code", err)
	}
	return a.ID, nil
}

// ResetPasswordCode implements accounts.Store. It locks the account's row before re-checking the code, replacing the password hash and deleting every session, so a CreateSession or concurrent ResetPasswordCode of the account waits for it or runs before it.
func (s *Store) ResetPasswordCode(ctx context.Context, id, secretHash, passwordHash string, at time.Time) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", s.wrap("reset password code", err)
	}
	defer func() { _ = tx.Rollback() }()
	var accountID string
	err = tx.QueryRowContext(ctx, s.q(`SELECT account_id FROM account_codes WHERE id = ? AND kind = ?`), id, accounts.CodePasswordReset).Scan(&accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", s.wrap("reset password code", err)
	}
	a, _, err := s.lockAccount(ctx, tx, "reset password code", accountID)
	if errors.Is(err, accounts.ErrNotFound) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", err
	}
	var email, storedHash string
	var expires int64
	err = tx.QueryRowContext(ctx, s.q(`SELECT email, secret_hash, expires_at FROM account_codes WHERE id = ? AND kind = ? AND account_id = ?`),
		id, accounts.CodePasswordReset, accountID).Scan(&email, &storedHash, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", accounts.ErrInvalidCode
	}
	if err != nil {
		return "", s.wrap("reset password code", err)
	}
	if subtle.ConstantTimeCompare([]byte(secretHash), []byte(storedHash)) != 1 {
		return "", accounts.ErrInvalidCode
	}
	if !at.Before(fromMillis(expires)) || a.Email == "" || a.Email != email {
		return "", accounts.ErrInvalidCode
	}
	if a.Suspension.ActiveAt(at) {
		return a.ID, accounts.ErrSuspended
	}
	if _, err := tx.ExecContext(ctx, s.q(`UPDATE accounts SET password_hash = ? WHERE id = ?`), passwordHash, a.ID); err != nil {
		return "", s.wrap("reset password code", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_sessions WHERE account_id = ?`), a.ID); err != nil {
		return "", s.wrap("reset password code", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM account_codes WHERE account_id = ? AND kind = ?`), a.ID, accounts.CodePasswordReset); err != nil {
		return "", s.wrap("reset password code", err)
	}
	if err := tx.Commit(); err != nil {
		return "", s.wrap("reset password code", err)
	}
	return a.ID, nil
}

const publicProfileColumns = `account_id, username, display_name, avatar_url, lang, time_zone, metadata_json, updated_at`

func encodeMetadata(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeMetadata(raw string) (map[string]any, error) {
	if raw == "" {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func scanPublicProfileRow(row scanner) (accounts.PublicProfile, error) {
	var p accounts.PublicProfile
	var metaRaw string
	var updated int64
	if err := row.Scan(&p.AccountID, &p.Username, &p.DisplayName, &p.AvatarURL, &p.Lang, &p.TimeZone, &metaRaw, &updated); err != nil {
		return accounts.PublicProfile{}, err
	}
	meta, err := decodeMetadata(metaRaw)
	if err != nil {
		return accounts.PublicProfile{}, err
	}
	p.Metadata = meta
	p.Updated = fromMillis(updated)
	return p, nil
}

// SetPublicProfile implements accounts.PublicProfileStore. It locks the account's profile row and relies on the unique username constraints, so concurrent claims, renames and cooldown checks are atomic across processes.
func (s *Store) SetPublicProfile(ctx context.Context, p accounts.PublicProfile, cooldown time.Duration) (accounts.PublicProfile, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return accounts.PublicProfile{}, err
		}
	}
	if p.AccountID == "" {
		return accounts.PublicProfile{}, accounts.ErrNotFound
	}
	if strings.TrimSpace(p.Username) == "" {
		return accounts.PublicProfile{}, accounts.ErrInvalidUsername
	}
	metaJSON, err := encodeMetadata(p.Metadata)
	if err != nil {
		return accounts.PublicProfile{}, s.wrap("set public profile", err)
	}
	storedMeta, err := decodeMetadata(metaJSON)
	if err != nil {
		return accounts.PublicProfile{}, s.wrap("set public profile", err)
	}
	updated := p.Updated.UTC().Truncate(time.Millisecond)
	updatedMs := millis(updated)
	nameLower := strings.ToLower(p.Username)

	const maxAttempts = 4
	for range maxAttempts {
		retry, err := s.setPublicProfileOnce(ctx, p, metaJSON, updated, updatedMs, nameLower, cooldown)
		if err != nil {
			return accounts.PublicProfile{}, err
		}
		if !retry {
			out := p
			out.Metadata = storedMeta
			out.Updated = updated
			return out, nil
		}
	}
	return accounts.PublicProfile{}, accounts.ErrTaken
}

func (s *Store) setPublicProfileOnce(ctx context.Context, p accounts.PublicProfile, metaJSON string, updated time.Time, updatedMs int64, nameLower string, cooldown time.Duration) (retry bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, s.wrap("set public profile", err)
	}
	defer func() { _ = tx.Rollback() }()

	var oldUsername string
	var oldChangedAt int64
	err = tx.QueryRowContext(ctx, s.q(`SELECT username, username_changed_at FROM account_public_profiles WHERE account_id = ?`+s.d.RowLock), p.AccountID).
		Scan(&oldUsername, &oldChangedAt)
	switch {
	case err == nil:
		oldLower := strings.ToLower(oldUsername)
		if oldLower != nameLower && cooldown > 0 && updated.Sub(fromMillis(oldChangedAt)) < cooldown {
			return false, accounts.ErrUsernameCooldown
		}
		changedAt := oldChangedAt
		if oldLower != nameLower {
			changedAt = updatedMs
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE account_public_profiles
			SET username = ?, display_name = ?, avatar_url = ?, lang = ?, time_zone = ?, metadata_json = ?, updated_at = ?, username_changed_at = ?
			WHERE account_id = ?`),
			p.Username, p.DisplayName, p.AvatarURL, p.Lang, p.TimeZone, metaJSON, updatedMs, changedAt, p.AccountID); err != nil {
			if s.d.IsUnique(err) {
				return false, accounts.ErrTaken
			}
			return false, s.wrap("set public profile", err)
		}
		return false, s.wrap("set public profile", tx.Commit())

	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO account_public_profiles
			(account_id, username, display_name, avatar_url, lang, time_zone, metadata_json, updated_at, username_changed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			p.AccountID, p.Username, p.DisplayName, p.AvatarURL, p.Lang, p.TimeZone, metaJSON, updatedMs, updatedMs); err != nil {
			if !s.d.IsUnique(err) {
				return false, s.wrap("set public profile", err)
			}
			_ = tx.Rollback()
			var owner string
			qerr := s.db.QueryRowContext(ctx, s.q(`SELECT account_id FROM account_public_profiles WHERE lower(username) = ?`), nameLower).Scan(&owner)
			switch {
			case qerr == nil && owner != p.AccountID:
				return false, accounts.ErrTaken
			case qerr != nil && !errors.Is(qerr, sql.ErrNoRows):
				return false, s.wrap("set public profile", qerr)
			default:
				// Another transaction inserted a row for the same account_id concurrently (or freed the username): retry so the row-locked UPDATE path enforces cooldown and uniqueness.
				return true, nil
			}
		}
		return false, s.wrap("set public profile", tx.Commit())

	default:
		return false, s.wrap("set public profile", err)
	}
}

func uniqueNonEmpty(vals []string, lower bool) []string {
	if len(vals) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(vals))
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if lower {
			v = strings.ToLower(v)
		}
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}

// PublicProfiles implements accounts.PublicProfileStore.
func (s *Store) PublicProfiles(ctx context.Context, ids []string, usernames []string) ([]accounts.PublicProfile, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	uniqIDs := uniqueNonEmpty(ids, false)
	uniqNames := uniqueNonEmpty(usernames, true)
	if len(uniqIDs) == 0 && len(uniqNames) == 0 {
		return []accounts.PublicProfile{}, nil
	}

	const maxParams = 250
	byID := map[string]accounts.PublicProfile{}
	runQuery := func(where string, args []any) error {
		rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+publicProfileColumns+` FROM account_public_profiles WHERE `+where), args...)
		if err != nil {
			return s.wrap("public profiles", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			p, err := scanPublicProfileRow(rows)
			if err != nil {
				return s.wrap("public profiles", err)
			}
			byID[p.AccountID] = p
		}
		return s.wrap("public profiles", rows.Err())
	}

	if len(uniqIDs)+len(uniqNames) <= maxParams {
		var parts []string
		args := make([]any, 0, len(uniqIDs)+len(uniqNames))
		if len(uniqIDs) > 0 {
			parts = append(parts, `account_id IN (`+placeholders(len(uniqIDs))+`)`)
			for _, id := range uniqIDs {
				args = append(args, id)
			}
		}
		if len(uniqNames) > 0 {
			parts = append(parts, `lower(username) IN (`+placeholders(len(uniqNames))+`)`)
			for _, name := range uniqNames {
				args = append(args, name)
			}
		}
		if err := runQuery(strings.Join(parts, ` OR `), args); err != nil {
			return nil, err
		}
	} else {
		for start := 0; start < len(uniqIDs); start += maxParams {
			chunk := uniqIDs[start:min(start+maxParams, len(uniqIDs))]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			if err := runQuery(`account_id IN (`+placeholders(len(chunk))+`)`, args); err != nil {
				return nil, err
			}
		}
		for start := 0; start < len(uniqNames); start += maxParams {
			chunk := uniqNames[start:min(start+maxParams, len(uniqNames))]
			args := make([]any, len(chunk))
			for i, name := range chunk {
				args[i] = name
			}
			if err := runQuery(`lower(username) IN (`+placeholders(len(chunk))+`)`, args); err != nil {
				return nil, err
			}
		}
	}

	out := make([]accounts.PublicProfile, 0, len(byID))
	for _, p := range byID {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b accounts.PublicProfile) int { return strings.Compare(a.AccountID, b.AccountID) })
	return out, nil
}

// DeletePublicProfile implements accounts.PublicProfileStore.
func (s *Store) DeletePublicProfile(ctx context.Context, accountID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if accountID == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, s.q(`DELETE FROM account_public_profiles WHERE account_id = ?`), accountID); err != nil {
		return s.wrap("delete public profile", err)
	}
	return nil
}

// SetRealName implements accounts.RealNameStore.
func (s *Store) SetRealName(ctx context.Context, id string, rn *accounts.RealName) error {
	rnStatus, rnYear, rnMonth, rnPI, rnVerifiedAt := realNameColumns(rn)
	res, err := s.db.ExecContext(ctx, s.q(`UPDATE accounts SET realname_status = ?, realname_birth_year = ?, realname_birth_month = ?, realname_pi = ?, realname_verified_at = ? WHERE id = ?`),
		rnStatus, rnYear, rnMonth, rnPI, rnVerifiedAt, id)
	if err != nil {
		return s.wrap("set real name", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return s.wrap("set real name", err)
	} else if n == 0 {
		return accounts.ErrNotFound
	}
	return nil
}

// CheckAndRecordSpend implements accounts.RealNameStore. It locks the account row inside the transaction (Dialect.RowLock on Postgres, _txlock=immediate on SQLite) so concurrent purchase requests for the same account cannot bypass monthly spending caps.
func (s *Store) CheckAndRecordSpend(ctx context.Context, id, month string, amountFen, perPaymentCapFen, perMonthCapFen int64) (int64, error) {
	if amountFen <= 0 {
		return 0, accounts.ErrInvalidSpendAmount
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, s.wrap("check and record spend", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, _, err := s.lockAccount(ctx, tx, "check and record spend", id); err != nil {
		return 0, err
	}
	var current int64
	err = tx.QueryRowContext(ctx, s.q(`SELECT total_fen FROM account_monthly_spend WHERE account_id = ? AND month = ?`), id, month).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, s.wrap("check and record spend", err)
	}
	if perPaymentCapFen > 0 && amountFen > perPaymentCapFen {
		return current, accounts.ErrSpendCapExceeded
	}
	if perMonthCapFen > 0 && current > perMonthCapFen-amountFen {
		return current, accounts.ErrSpendCapExceeded
	}
	if amountFen > math.MaxInt64-current {
		return current, accounts.ErrSpendCapExceeded
	}
	next := current + amountFen
	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO account_monthly_spend (account_id, month, total_fen) VALUES (?, ?, ?) ON CONFLICT (account_id, month) DO UPDATE SET total_fen = ?`),
		id, month, next, next); err != nil {
		return 0, s.wrap("check and record spend", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, s.wrap("check and record spend", err)
	}
	return next, nil
}

// MonthlySpend implements accounts.RealNameStore.
func (s *Store) MonthlySpend(ctx context.Context, id, month string) (int64, error) {
	if _, err := s.Account(ctx, id); err != nil {
		return 0, err
	}
	var total int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT total_fen FROM account_monthly_spend WHERE account_id = ? AND month = ?`), id, month).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, s.wrap("monthly spend", err)
	}
	return total, nil
}
