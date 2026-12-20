// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore persists social friend/invite/block edges and friend codes in a SQL database
// over database/sql, shared by the SQLite (package sqlitestore) and Postgres (package pgstore) stores.
//
// The schema is five tables, created by New when missing and versioned in social_schema:
//   - social_schema: version
//   - social_edges: (account, other) primary key, state, updated_at (Unix ms UTC), indexed on (account, state, other)
//   - social_friend_codes: account primary key, code (unique), created_at (Unix ms UTC)
//   - social_groups (version 2): id primary key, name, name_key (unique, social.GroupNameKey), description, avatar_url, lang, is_open (0 or 1), max_members, member_count, metadata (JSON text), created_at (Unix ms UTC)
//   - social_group_members (version 2): (group_id, account) primary key, role, updated_at (Unix ms UTC), indexed on (account, group_id) and (group_id, role, account)
//
// Each relationship pair is stored as two directed rows (account->other and other->account) and
// updated atomically inside one database transaction. Each group call runs in one transaction too, and New upgrades a version 1 database by adding the group tables.
package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

// SchemaVersion is the schema version New creates and accepts. Databases with a newer schema version are refused.
const SchemaVersion = 2

// Dialect describes what differs between SQL databases supported by Store.
type Dialect struct {
	// Name names the database in error messages.
	Name string
	// Numbered is true for "$1" placeholders (Postgres) and false for "?" (SQLite).
	Numbered bool
	// IsUnique reports whether err is a unique or primary key constraint violation.
	IsUnique func(err error) bool
	// MigrateLock, when set, runs first in the migration transaction to serialize concurrent migrations.
	MigrateLock string
	// LockKey, when set, runs inside write transactions with one int64 lock key per touched account,
	// in strictly ascending key order, to serialize concurrent writes across processes without deadlock.
	LockKey string
	// Collate, when set, is appended to text comparisons and ORDER BY clauses on other so cursor
	// pagination uses byte order regardless of the database locale (for example ` COLLATE "C"` on Postgres).
	Collate string
}

// Store is a social.Store backed by a SQL database.
type Store struct {
	db *sql.DB
	d  Dialect
}

var (
	_ social.Store      = (*Store)(nil)
	_ social.GroupStore = (*Store)(nil)
)

// schema holds version 1's statements, after the social_schema table.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS social_schema (version INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS social_edges (
		account TEXT NOT NULL,
		other TEXT NOT NULL,
		state TEXT NOT NULL,
		updated_at BIGINT NOT NULL,
		PRIMARY KEY (account, other)
	)`,
	`CREATE INDEX IF NOT EXISTS social_edges_account_state ON social_edges (account, state, other)`,
	`CREATE TABLE IF NOT EXISTS social_friend_codes (
		account TEXT PRIMARY KEY,
		code TEXT NOT NULL UNIQUE,
		created_at BIGINT NOT NULL
	)`,
}

// groupSchema holds the statements version 2 adds.
var groupSchema = []string{
	`CREATE TABLE IF NOT EXISTS social_groups (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		name_key TEXT NOT NULL UNIQUE,
		description TEXT NOT NULL,
		avatar_url TEXT NOT NULL,
		lang TEXT NOT NULL,
		is_open INTEGER NOT NULL,
		max_members INTEGER NOT NULL,
		member_count INTEGER NOT NULL,
		metadata TEXT NOT NULL,
		created_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS social_group_members (
		group_id TEXT NOT NULL REFERENCES social_groups (id) ON DELETE CASCADE,
		account TEXT NOT NULL,
		role TEXT NOT NULL,
		updated_at BIGINT NOT NULL,
		PRIMARY KEY (group_id, account)
	)`,
	`CREATE INDEX IF NOT EXISTS social_group_members_account ON social_group_members (account, group_id)`,
	`CREATE INDEX IF NOT EXISTS social_group_members_role ON social_group_members (group_id, role, account)`,
}

// New migrates db to SchemaVersion under dialect d and returns a Store over it.
// A database with a schema version newer than SchemaVersion is refused.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.Name == "" || d.IsUnique == nil {
		return nil, errors.New("social sqlstore: need a database and a dialect with Name and IsUnique")
	}
	s := &Store{db: db, d: d}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the underlying database handle.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the underlying database handle.
func (s *Store) Close() error { return s.db.Close() }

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
	if _, err := tx.ExecContext(ctx, schema[0]); err != nil {
		return s.wrap("migrate", err)
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM social_schema LIMIT 1`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		for _, stmt := range slices.Concat(schema[1:], groupSchema) {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return s.wrap("migrate", err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO social_schema (version) VALUES (?)`), SchemaVersion); err != nil {
			return s.wrap("migrate", err)
		}
	case err != nil:
		return s.wrap("migrate", err)
	case version > SchemaVersion:
		return fmt.Errorf("social sqlstore (%s): schema version %d is newer than supported version %d", s.d.Name, version, SchemaVersion)
	case version < 1:
		return fmt.Errorf("social sqlstore (%s): invalid schema version %d", s.d.Name, version)
	case version == 1:
		for _, stmt := range groupSchema {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return s.wrap("migrate", err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE social_schema SET version = ?`), SchemaVersion); err != nil {
			return s.wrap("migrate", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("migrate", err)
	}
	return nil
}

// AddFriend atomically invites other on account's behalf or promotes a received invite into mutual StateFriend.
func (s *Store) AddFriend(ctx context.Context, account, other string, limits social.AddLimits, now time.Time) (social.AddResult, error) {
	if err := validatePair(account, other); err != nil {
		return "", err
	}
	ts := normalizeTime(now).UnixMilli()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", s.wrap("add friend", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.lockAccounts(ctx, tx, account, other); err != nil {
		return "", s.wrap("add friend", err)
	}

	abState, baState, err := s.pairStatesTx(ctx, tx, account, other)
	if err != nil {
		return "", s.wrap("add friend", err)
	}
	if abState == social.StateBlocked || baState == social.StateBlocked {
		return "", social.ErrBlocked
	}
	switch abState {
	case social.StateFriend, social.StateInviteSent:
		return social.AddUnchanged, nil
	case social.StateInviteReceived:
		if limits.MaxFriends > 0 {
			ca, err := s.countStateTx(ctx, tx, account, social.StateFriend)
			if err != nil {
				return "", s.wrap("add friend", err)
			}
			cb, err := s.countStateTx(ctx, tx, other, social.StateFriend)
			if err != nil {
				return "", s.wrap("add friend", err)
			}
			if ca >= limits.MaxFriends || cb >= limits.MaxFriends {
				return "", social.ErrLimit
			}
		}
		if err := s.upsertEdgeTx(ctx, tx, account, other, social.StateFriend, ts); err != nil {
			return "", s.wrap("add friend", err)
		}
		if err := s.upsertEdgeTx(ctx, tx, other, account, social.StateFriend, ts); err != nil {
			return "", s.wrap("add friend", err)
		}
		if err := tx.Commit(); err != nil {
			return "", s.wrap("add friend", err)
		}
		return social.AddAccepted, nil
	}

	if limits.MaxPendingInvites > 0 {
		sent, err := s.countStateTx(ctx, tx, account, social.StateInviteSent)
		if err != nil {
			return "", s.wrap("add friend", err)
		}
		if sent >= limits.MaxPendingInvites {
			return "", social.ErrLimit
		}
	}
	if limits.MaxFriends > 0 {
		friends, err := s.countStateTx(ctx, tx, account, social.StateFriend)
		if err != nil {
			return "", s.wrap("add friend", err)
		}
		if friends >= limits.MaxFriends {
			return "", social.ErrLimit
		}
	}
	if err := s.upsertEdgeTx(ctx, tx, account, other, social.StateInviteSent, ts); err != nil {
		return "", s.wrap("add friend", err)
	}
	if err := s.upsertEdgeTx(ctx, tx, other, account, social.StateInviteReceived, ts); err != nil {
		return "", s.wrap("add friend", err)
	}
	if err := tx.Commit(); err != nil {
		return "", s.wrap("add friend", err)
	}
	return social.AddInvited, nil
}

// RemoveFriend atomically removes a friendship or pending invitation on both sides without lifting blocks.
func (s *Store) RemoveFriend(ctx context.Context, account, other string) (bool, error) {
	if err := validatePair(account, other); err != nil {
		return false, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, s.wrap("remove friend", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.lockAccounts(ctx, tx, account, other); err != nil {
		return false, s.wrap("remove friend", err)
	}

	abState, _, err := s.pairStatesTx(ctx, tx, account, other)
	if err != nil {
		return false, s.wrap("remove friend", err)
	}
	switch abState {
	case social.StateFriend, social.StateInviteSent, social.StateInviteReceived:
		if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM social_edges WHERE (account = ? AND other = ?) OR (account = ? AND other = ?)`), account, other, other, account); err != nil {
			return false, s.wrap("remove friend", err)
		}
		if err := tx.Commit(); err != nil {
			return false, s.wrap("remove friend", err)
		}
		return true, nil
	default:
		return false, nil
	}
}

// Block atomically records account->other as StateBlocked and removes any non-block reverse edge.
func (s *Store) Block(ctx context.Context, account, other string, now time.Time) error {
	if err := validatePair(account, other); err != nil {
		return err
	}
	ts := normalizeTime(now).UnixMilli()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("block", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.lockAccounts(ctx, tx, account, other); err != nil {
		return s.wrap("block", err)
	}

	if err := s.upsertEdgeTx(ctx, tx, account, other, social.StateBlocked, ts); err != nil {
		return s.wrap("block", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM social_edges WHERE account = ? AND other = ? AND state <> ?`), other, account, string(social.StateBlocked)); err != nil {
		return s.wrap("block", err)
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("block", err)
	}
	return nil
}

// Unblock removes account's block on other without touching any block other holds on account.
func (s *Store) Unblock(ctx context.Context, account, other string) (bool, error) {
	if err := validatePair(account, other); err != nil {
		return false, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, s.wrap("unblock", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.lockAccounts(ctx, tx, account); err != nil {
		return false, s.wrap("unblock", err)
	}

	res, err := tx.ExecContext(ctx, s.q(`DELETE FROM social_edges WHERE account = ? AND other = ? AND state = ?`), account, other, string(social.StateBlocked))
	if err != nil {
		return false, s.wrap("unblock", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, s.wrap("unblock", err)
	}
	if err := tx.Commit(); err != nil {
		return false, s.wrap("unblock", err)
	}
	return n > 0, nil
}

// Edge returns account's edge toward other, if present.
func (s *Store) Edge(ctx context.Context, account, other string) (social.Edge, bool, error) {
	if err := validatePair(account, other); err != nil {
		return social.Edge{}, false, err
	}
	var e social.Edge
	var state string
	var updatedMS int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT account, other, state, updated_at FROM social_edges WHERE account = ? AND other = ?`), account, other).
		Scan(&e.Account, &e.Other, &state, &updatedMS)
	if errors.Is(err, sql.ErrNoRows) {
		return social.Edge{}, false, nil
	}
	if err != nil {
		return social.Edge{}, false, s.wrap("edge", err)
	}
	e.State = social.EdgeState(state)
	e.Updated = time.UnixMilli(updatedMS).UTC()
	return e, true, nil
}

// Friends returns up to limit edges of account matching state with Other strictly greater than cursor,
// ordered by Other ascending in byte order.
func (s *Store) Friends(ctx context.Context, account string, state social.EdgeState, cursor string, limit int) (social.EdgePage, error) {
	if !validAccount(account) {
		return social.EdgePage{}, social.ErrInvalidAccount
	}
	if state != "" && !state.Valid() {
		return social.EdgePage{}, social.ErrInvalidQuery
	}
	if !utf8.ValidString(cursor) {
		return social.EdgePage{}, social.ErrInvalidQuery
	}
	if limit < 1 || limit > social.MaxFriendsPageLimit {
		return social.EdgePage{}, social.ErrInvalidQuery
	}

	var b strings.Builder
	args := make([]any, 0, 4)
	b.WriteString(`SELECT account, other, state, updated_at FROM social_edges WHERE account = ?`)
	args = append(args, account)
	if state != "" {
		b.WriteString(` AND state = ?`)
		args = append(args, string(state))
	}
	if cursor != "" {
		b.WriteString(` AND other`)
		b.WriteString(s.d.Collate)
		b.WriteString(` > ?`)
		args = append(args, cursor)
	}
	b.WriteString(` ORDER BY other`)
	b.WriteString(s.d.Collate)
	b.WriteString(` ASC LIMIT ?`)
	args = append(args, limit+1)

	rows, err := s.db.QueryContext(ctx, s.q(b.String()), args...)
	if err != nil {
		return social.EdgePage{}, s.wrap("friends", err)
	}
	defer func() { _ = rows.Close() }()

	edges := []social.Edge{}
	for rows.Next() {
		var e social.Edge
		var st string
		var ms int64
		if err := rows.Scan(&e.Account, &e.Other, &st, &ms); err != nil {
			return social.EdgePage{}, s.wrap("friends", err)
		}
		e.State = social.EdgeState(st)
		e.Updated = time.UnixMilli(ms).UTC()
		edges = append(edges, e)
	}
	if err := rows.Err(); err != nil {
		return social.EdgePage{}, s.wrap("friends", err)
	}

	page := social.EdgePage{Edges: edges}
	if len(edges) > limit {
		page.Edges = edges[:limit]
		page.Next = edges[limit-1].Other
	}
	return page, nil
}

// Blocked reports whether a blocks b or b blocks a.
func (s *Store) Blocked(ctx context.Context, a, b string) (bool, error) {
	if !validAccount(a) || !validAccount(b) || a == b {
		return false, nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT 1 FROM social_edges WHERE ((account = ? AND other = ?) OR (account = ? AND other = ?)) AND state = ? LIMIT 1`),
		a, b, b, a, string(social.StateBlocked)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, s.wrap("blocked", err)
	}
	return true, nil
}

// FriendCode returns account's assigned friend code, or social.ErrNotFound.
func (s *Store) FriendCode(ctx context.Context, account string) (string, error) {
	if !validAccount(account) {
		return "", social.ErrInvalidAccount
	}
	var code string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT code FROM social_friend_codes WHERE account = ?`), account).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return "", social.ErrNotFound
	}
	if err != nil {
		return "", s.wrap("friend code", err)
	}
	return code, nil
}

// SetFriendCode atomically stores code for account if account does not already have one.
func (s *Store) SetFriendCode(ctx context.Context, account, code string, now time.Time) (string, error) {
	if !validAccount(account) {
		return "", social.ErrInvalidAccount
	}
	if code == "" {
		return "", social.ErrInvalidCode
	}
	ts := normalizeTime(now).UnixMilli()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", s.wrap("set friend code", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.lockAccounts(ctx, tx, account); err != nil {
		return "", s.wrap("set friend code", err)
	}

	var existing string
	err = tx.QueryRowContext(ctx, s.q(`SELECT code FROM social_friend_codes WHERE account = ?`), account).Scan(&existing)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", s.wrap("set friend code", err)
	}

	if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO social_friend_codes (account, code, created_at) VALUES (?, ?, ?)`), account, code, ts); err != nil {
		if s.d.IsUnique(err) {
			return "", social.ErrTaken
		}
		return "", s.wrap("set friend code", err)
	}
	if err := tx.Commit(); err != nil {
		return "", s.wrap("set friend code", err)
	}
	return code, nil
}

// AccountByFriendCode returns the account owning code, or social.ErrNotFound.
func (s *Store) AccountByFriendCode(ctx context.Context, code string) (string, error) {
	if code == "" {
		return "", social.ErrInvalidCode
	}
	var account string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT account FROM social_friend_codes WHERE code = ?`), code).Scan(&account)
	if errors.Is(err, sql.ErrNoRows) {
		return "", social.ErrNotFound
	}
	if err != nil {
		return "", s.wrap("account by friend code", err)
	}
	return account, nil
}

func (s *Store) pairStatesTx(ctx context.Context, tx *sql.Tx, a, b string) (ab, ba social.EdgeState, err error) {
	rows, err := tx.QueryContext(ctx, s.q(`SELECT account, state FROM social_edges WHERE (account = ? AND other = ?) OR (account = ? AND other = ?)`), a, b, b, a)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var acct, st string
		if err := rows.Scan(&acct, &st); err != nil {
			return "", "", err
		}
		if acct == a {
			ab = social.EdgeState(st)
		} else if acct == b {
			ba = social.EdgeState(st)
		}
	}
	return ab, ba, rows.Err()
}

func (s *Store) countStateTx(ctx context.Context, tx *sql.Tx, account string, state social.EdgeState) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM social_edges WHERE account = ? AND state = ?`), account, string(state)).Scan(&n)
	return n, err
}

func (s *Store) upsertEdgeTx(ctx context.Context, tx *sql.Tx, account, other string, state social.EdgeState, ts int64) error {
	_, err := tx.ExecContext(ctx, s.q(`INSERT INTO social_edges (account, other, state, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT (account, other) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at`),
		account, other, string(state), ts)
	return err
}

func (s *Store) lockAccounts(ctx context.Context, tx *sql.Tx, accounts ...string) error {
	keys := make([]int64, len(accounts))
	for i, a := range accounts {
		keys[i] = accountLockKey(a)
	}
	return s.lockKeys(ctx, tx, keys)
}

// lockKeys takes the dialect's lock on each key in ascending order, so transactions locking overlapping keys never deadlock.
func (s *Store) lockKeys(ctx context.Context, tx *sql.Tx, keys []int64) error {
	if s.d.LockKey == "" || len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	stmt := s.q(s.d.LockKey)
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, stmt, k); err != nil {
			return err
		}
	}
	return nil
}

func accountLockKey(account string) int64 {
	sum := sha256.Sum256([]byte("nsgo-social-account-lock-v1:" + account))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

func (s *Store) q(query string) string {
	if !s.d.Numbered {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func (s *Store) wrap(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("social sqlstore (%s) %s: %w", s.d.Name, op, err)
}

// validAccount reports whether id passes the token subject rule every online service shares, authtoken.ValidSubject, as the social package's own check does.
func validAccount(id string) bool {
	return authtoken.ValidSubject(id) == nil
}

func validatePair(a, b string) error {
	if !validAccount(a) || !validAccount(b) || a == b {
		return social.ErrInvalidAccount
	}
	return nil
}

func normalizeTime(now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	return now.UTC().Truncate(time.Millisecond)
}
