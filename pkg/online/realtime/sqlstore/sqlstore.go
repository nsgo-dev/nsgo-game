// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore implements realtime.Store over database/sql for SQLite and
// Postgres, opened through a driver package (sqlitestore or pgstore). It
// imports no SQL driver itself, so New works with any *sql.DB matching a
// supported Dialect.
//
// The schema holds two tables created by New when missing and versioned in
// realtime_schema:
//   - realtime_schema: schema version integer (currently SchemaVersion = 1)
//   - realtime_notifications: monotonic ID, account_id, code, subject, sender,
//     JSON content text, and created_at Unix milliseconds, indexed by
//     (account_id, id DESC) for newest-first cursor pagination.
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
)

// SchemaVersion is the schema version New creates and accepts.
const SchemaVersion = 1

// Dialect describes the SQL syntax differences between supported databases.
type Dialect struct {
	// Name names the database in errors.
	Name string
	// Numbered is true for "$1" placeholders (Postgres), false for "?" (SQLite).
	Numbered bool
	// IDColumn is the primary-key monotonic column definition (e.g. "INTEGER PRIMARY KEY AUTOINCREMENT" or "BIGSERIAL PRIMARY KEY").
	IDColumn string
	// MigrateLock, when set, runs first in the migration transaction to serialize concurrent schema migrations across processes.
	MigrateLock string
}

// SQLite is SQLite's dialect.
var SQLite = Dialect{
	Name:     "sqlite",
	IDColumn: "INTEGER PRIMARY KEY AUTOINCREMENT",
}

// Postgres is Postgres's dialect. Its migration advisory lock uses class key 1919710317 ("rltm" in ASCII).
var Postgres = Dialect{
	Name:        "postgres",
	Numbered:    true,
	IDColumn:    "BIGSERIAL PRIMARY KEY",
	MigrateLock: `SELECT pg_advisory_xact_lock(1919710317)`,
}

// Store is a SQL-backed realtime.Store. It is safe for concurrent use.
type Store struct {
	db *sql.DB
	d  Dialect
}

var _ realtime.Store = (*Store)(nil)

func schemaStatements(d Dialect) []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS realtime_schema (version INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS realtime_notifications (
			id ` + d.IDColumn + `,
			account_id TEXT NOT NULL,
			code INTEGER NOT NULL,
			subject TEXT NOT NULL,
			sender TEXT NOT NULL,
			content TEXT NOT NULL,
			created_at BIGINT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS realtime_notifications_account_id_idx
			ON realtime_notifications (account_id, id DESC)`,
	}
}

// New returns a Store on db, creating the schema when missing and refusing
// databases whose schema version is newer than SchemaVersion.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.Name == "" || d.IDColumn == "" {
		return nil, errors.New("sqlstore: need a database and a dialect with a name and ID column")
	}
	s := &Store{db: db, d: d}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the underlying *sql.DB.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the underlying *sql.DB.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) q(query string) string {
	if !s.d.Numbered {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	n := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			n++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func (s *Store) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("sqlstore(%s) %s: %w", s.d.Name, op, err)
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
	for _, stmt := range schemaStatements(s.d) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return s.wrap("migrate", err)
		}
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM realtime_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO realtime_schema (version) VALUES (?)`), SchemaVersion); err != nil {
			return s.wrap("migrate", err)
		}
	case err != nil:
		return s.wrap("migrate", err)
	case version > SchemaVersion:
		return fmt.Errorf("sqlstore(%s): schema version %d is newer than supported %d", s.d.Name, version, SchemaVersion)
	case version < 1:
		return fmt.Errorf("sqlstore(%s): invalid schema version %d", s.d.Name, version)
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("migrate", err)
	}
	return nil
}

// Save persists n, returning the stored copy with its assigned monotonic ID.
func (s *Store) Save(ctx context.Context, n realtime.Notification) (realtime.Notification, error) {
	if err := realtime.ValidateNotification(n); err != nil {
		return realtime.Notification{}, err
	}
	stored := realtime.CloneNotification(n)
	stored.Persistent = true
	if stored.Created.IsZero() {
		stored.Created = time.Now().UTC().Truncate(time.Millisecond)
	} else {
		stored.Created = stored.Created.UTC().Truncate(time.Millisecond)
	}

	var id int64
	err := s.db.QueryRowContext(
		ctx,
		s.q(`INSERT INTO realtime_notifications (account_id, code, subject, sender, content, created_at)
			VALUES (?, ?, ?, ?, ?, ?) RETURNING id`),
		stored.To,
		stored.Code,
		stored.Subject,
		stored.Sender,
		string(stored.Content),
		stored.Created.UnixMilli(),
	).Scan(&id)
	if err != nil {
		return realtime.Notification{}, s.wrap("save", err)
	}
	if id <= 0 {
		return realtime.Notification{}, fmt.Errorf("sqlstore(%s) save: invalid generated id %d", s.d.Name, id)
	}
	stored.ID = uint64(id)
	return realtime.CloneNotification(stored), nil
}

// Get returns account's stored notification id, or realtime.ErrNotFound.
func (s *Store) Get(ctx context.Context, account string, id uint64) (realtime.Notification, error) {
	if err := realtime.ValidateAccount(account); err != nil {
		return realtime.Notification{}, err
	}
	if id == 0 || id > math.MaxInt64 {
		return realtime.Notification{}, realtime.ErrNotFound
	}
	var (
		n         realtime.Notification
		rowID     int64
		content   string
		createdMS int64
	)
	err := s.db.QueryRowContext(
		ctx,
		s.q(`SELECT id, account_id, code, subject, sender, content, created_at
			FROM realtime_notifications WHERE account_id = ? AND id = ?`),
		account,
		int64(id),
	).Scan(&rowID, &n.To, &n.Code, &n.Subject, &n.Sender, &content, &createdMS)
	if errors.Is(err, sql.ErrNoRows) {
		return realtime.Notification{}, realtime.ErrNotFound
	}
	if err != nil {
		return realtime.Notification{}, s.wrap("get", err)
	}
	n.ID = uint64(rowID)
	n.Persistent = true
	n.Created = time.UnixMilli(createdMS).UTC()
	if content != "" {
		n.Content = json.RawMessage(content)
	}
	return n, nil
}

// List returns account's persistent notifications newest first using cursor pagination.
func (s *Store) List(ctx context.Context, account string, cursor string, limit int) (realtime.Page, error) {
	if err := realtime.ValidateAccount(account); err != nil {
		return realtime.Page{}, err
	}
	before, err := realtime.ParseCursor(cursor)
	if err != nil {
		return realtime.Page{}, err
	}
	limit = realtime.NormalizeLimit(limit)

	var rows *sql.Rows
	if before > 0 && before <= math.MaxInt64 {
		rows, err = s.db.QueryContext(
			ctx,
			s.q(`SELECT id, account_id, code, subject, sender, content, created_at
				FROM realtime_notifications
				WHERE account_id = ? AND id < ?
				ORDER BY id DESC
				LIMIT ?`),
			account,
			int64(before),
			limit+1,
		)
	} else {
		rows, err = s.db.QueryContext(
			ctx,
			s.q(`SELECT id, account_id, code, subject, sender, content, created_at
				FROM realtime_notifications
				WHERE account_id = ?
				ORDER BY id DESC
				LIMIT ?`),
			account,
			limit+1,
		)
	}
	if err != nil {
		return realtime.Page{}, s.wrap("list", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]realtime.Notification, 0, limit)
	hasMore := false
	for rows.Next() {
		var (
			n         realtime.Notification
			rowID     int64
			content   string
			createdMS int64
		)
		if err := rows.Scan(&rowID, &n.To, &n.Code, &n.Subject, &n.Sender, &content, &createdMS); err != nil {
			return realtime.Page{}, s.wrap("list", err)
		}
		if len(out) >= limit {
			hasMore = true
			break
		}
		n.ID = uint64(rowID)
		n.Persistent = true
		n.Created = time.UnixMilli(createdMS).UTC()
		if content != "" {
			n.Content = json.RawMessage(content)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return realtime.Page{}, s.wrap("list", err)
	}
	page := realtime.Page{Notifications: out}
	if hasMore && len(out) > 0 {
		page.NextCursor = strconv.FormatUint(out[len(out)-1].ID, 10)
	}
	return page, nil
}

// Delete removes account's persistent notification id, or returns realtime.ErrNotFound.
func (s *Store) Delete(ctx context.Context, account string, id uint64) error {
	if err := realtime.ValidateAccount(account); err != nil {
		return err
	}
	if id == 0 || id > math.MaxInt64 {
		return realtime.ErrNotFound
	}
	res, err := s.db.ExecContext(
		ctx,
		s.q(`DELETE FROM realtime_notifications WHERE account_id = ? AND id = ?`),
		account,
		int64(id),
	)
	if err != nil {
		return s.wrap("delete", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return s.wrap("delete", err)
	}
	if affected == 0 {
		return realtime.ErrNotFound
	}
	return nil
}
