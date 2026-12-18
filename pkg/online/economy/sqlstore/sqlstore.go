// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore is an economy.RecordStore over database/sql, shared by SQLite (package sqlitestore, modernc.org/sqlite) and Postgres (package pgstore, github.com/jackc/pgx/v5). It imports no driver itself, so New works with any *sql.DB of a supported dialect.
//
// The schema is two tables, created by New when missing and versioned in economy_schema:
//   - economy_schema: single integer schema version
//   - economy_records: server-owned records keyed by (owner, collection, record_key), holding JSON value, monotonic version, read/write permissions and Unix millisecond updated_at
//
// Every Apply runs inside one SQL transaction that verifies every expected version before applying puts and deletes, returning records.ErrChanged on conflict. On Postgres, Apply acquires transaction-level advisory locks on the distinct owners touched by the transaction in sorted order to serialize concurrent mutations without deadlocks.
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/records"
)

// SchemaVersion is the schema version New creates and accepts.
const SchemaVersion = 1

// Dialect captures the SQL differences between SQLite and Postgres.
type Dialect struct {
	// Name names the database in errors.
	Name string
	// Numbered is true for "$1" placeholders, false for "?".
	Numbered bool
	// MigrateLock, when set, runs first in the migration transaction to serialize multi-process startup.
	MigrateLock string
	// LockOwner, when set, runs first in each Apply transaction for each distinct owner in ascending order.
	LockOwner string
}

// SQLite is SQLite's dialect. A SQLite store uses one connection with immediate transactions (sqlitestore.Open), serializing writes without an advisory lock.
var SQLite = Dialect{Name: "sqlite"}

// Postgres is Postgres's dialect. Its locks use the class key 1701015406 ("econ" in ASCII).
var Postgres = Dialect{
	Name:        "postgres",
	Numbered:    true,
	MigrateLock: `SELECT pg_advisory_xact_lock(1701015406)`,
	LockOwner:   `SELECT pg_advisory_xact_lock(1701015406, hashtext(?))`,
}

// Stats is an alias of economy.Stats.
type Stats = economy.Stats

// Store is an economy.RecordStore backed by a SQL database.
type Store struct {
	db  *sql.DB
	d   Dialect
	now func() time.Time
}

var _ economy.RecordStore = (*Store)(nil)

func schema() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS economy_schema (version INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS economy_records (
			owner TEXT NOT NULL,
			collection TEXT NOT NULL,
			record_key TEXT NOT NULL,
			value TEXT NOT NULL,
			version BIGINT NOT NULL,
			read_perm INTEGER NOT NULL,
			write_perm INTEGER NOT NULL,
			updated_at BIGINT NOT NULL,
			PRIMARY KEY (owner, collection, record_key)
		)`,
		`CREATE INDEX IF NOT EXISTS economy_records_owner_collection ON economy_records (owner, collection, record_key)`,
	}
}

// New returns a Store on db, creating the schema when missing and refusing a schema newer than SchemaVersion.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.Name == "" {
		return nil, errors.New("sqlstore: need a database and a dialect with a name")
	}
	s := &Store{db: db, d: d}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the store's underlying *sql.DB.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the store's database handle.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Store) q(query string) string {
	if !s.d.Numbered {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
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
	return fmt.Errorf("sqlstore(%s): %s: %w", s.d.Name, op, err)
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
	for _, stmt := range schema() {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return s.wrap("migrate", err)
		}
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM economy_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO economy_schema (version) VALUES (?)`), SchemaVersion); err != nil {
			return s.wrap("migrate", err)
		}
	case err != nil:
		return s.wrap("migrate", err)
	case version != SchemaVersion:
		return fmt.Errorf("sqlstore(%s): unsupported schema version %d (want %d)", s.d.Name, version, SchemaVersion)
	}
	if err := tx.Commit(); err != nil {
		return s.wrap("migrate", err)
	}
	return nil
}

// Get implements economy.RecordStore.
func (s *Store) Get(ctx context.Context, owner, collection, key string) (records.Record, error) {
	if err := ctx.Err(); err != nil {
		return records.Record{}, err
	}
	var (
		val       string
		ver       int64
		readPerm  int
		writePerm int
		updatedMs int64
	)
	err := s.db.QueryRowContext(
		ctx,
		s.q(`SELECT value, version, read_perm, write_perm, updated_at FROM economy_records WHERE owner = ? AND collection = ? AND record_key = ?`),
		owner, collection, key,
	).Scan(&val, &ver, &readPerm, &writePerm, &updatedMs)
	if errors.Is(err, sql.ErrNoRows) {
		return records.Record{}, records.ErrNotFound
	}
	if err != nil {
		return records.Record{}, s.wrap("get", err)
	}
	return records.Record{
		Owner:      owner,
		Collection: collection,
		Key:        key,
		Value:      json.RawMessage(val),
		Version:    ver,
		Read:       records.Permission(readPerm),
		Write:      records.Permission(writePerm),
		Updated:    time.UnixMilli(updatedMs).UTC(),
	}, nil
}

// List implements economy.RecordStore, returning records ordered by key ascending.
func (s *Store) List(ctx context.Context, owner, collection string) ([]records.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(
		ctx,
		s.q(`SELECT record_key, value, version, read_perm, write_perm, updated_at FROM economy_records WHERE owner = ? AND collection = ? ORDER BY record_key ASC`),
		owner, collection,
	)
	if err != nil {
		return nil, s.wrap("list", err)
	}
	defer func() { _ = rows.Close() }()
	out := []records.Record{}
	for rows.Next() {
		var (
			key       string
			val       string
			ver       int64
			readPerm  int
			writePerm int
			updatedMs int64
		)
		if err := rows.Scan(&key, &val, &ver, &readPerm, &writePerm, &updatedMs); err != nil {
			return nil, s.wrap("list", err)
		}
		out = append(out, records.Record{
			Owner:      owner,
			Collection: collection,
			Key:        key,
			Value:      json.RawMessage(val),
			Version:    ver,
			Read:       records.Permission(readPerm),
			Write:      records.Permission(writePerm),
			Updated:    time.UnixMilli(updatedMs).UTC(),
		})
	}
	if err := rows.Err(); err != nil {
		return nil, s.wrap("list", err)
	}
	return out, nil
}

// Apply implements economy.RecordStore atomically inside one SQL transaction.
func (s *Store) Apply(ctx context.Context, tx records.Tx) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(tx.Puts)+len(tx.Deletes))
	ownerSet := make(map[string]bool)
	named := func(o, c, k string) bool {
		id := o + "\x00" + c + "\x00" + k
		if o == "" || c == "" || k == "" || seen[id] {
			return false
		}
		seen[id] = true
		ownerSet[o] = true
		return true
	}
	for _, p := range tx.Puts {
		r := p.Record
		if !named(r.Owner, r.Collection, r.Key) || !json.Valid(r.Value) || p.Expected < records.AnyVersion {
			return records.ErrInvalid
		}
	}
	for _, d := range tx.Deletes {
		if !named(d.Owner, d.Collection, d.Key) || d.Expected < records.AnyVersion {
			return records.ErrInvalid
		}
	}
	if len(tx.Puts) == 0 && len(tx.Deletes) == 0 {
		return nil
	}

	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.wrap("begin", err)
	}
	defer func() { _ = sqlTx.Rollback() }()

	if s.d.LockOwner != "" {
		owners := make([]string, 0, len(ownerSet))
		for o := range ownerSet {
			owners = append(owners, o)
		}
		slices.Sort(owners)
		lockSQL := s.q(s.d.LockOwner)
		for _, o := range owners {
			if _, err := sqlTx.ExecContext(ctx, lockSQL, o); err != nil {
				return s.wrap("lock", err)
			}
		}
	}

	selectVerSQL := s.q(`SELECT version FROM economy_records WHERE owner = ? AND collection = ? AND record_key = ?`)
	checkVersion := func(o, c, k string, expected int64) (int64, bool, error) {
		var cur int64
		err := sqlTx.QueryRowContext(ctx, selectVerSQL, o, c, k).Scan(&cur)
		exists := true
		if errors.Is(err, sql.ErrNoRows) {
			exists = false
			cur = 0
		} else if err != nil {
			return 0, false, s.wrap("check version", err)
		}
		switch {
		case expected == records.AnyVersion:
			return cur, exists, nil
		case expected == 0:
			if exists {
				return 0, false, records.ErrChanged
			}
			return 0, false, nil
		default:
			if !exists || cur != expected {
				return 0, false, records.ErrChanged
			}
			return cur, true, nil
		}
	}

	putVersions := make([]int64, len(tx.Puts))
	for i, p := range tx.Puts {
		cur, exists, err := checkVersion(p.Record.Owner, p.Record.Collection, p.Record.Key, p.Expected)
		if err != nil {
			return err
		}
		if exists {
			putVersions[i] = cur + 1
		} else {
			putVersions[i] = 1
		}
	}
	for _, d := range tx.Deletes {
		if _, _, err := checkVersion(d.Owner, d.Collection, d.Key, d.Expected); err != nil {
			return err
		}
	}

	nowMs := s.clock().UTC().UnixMilli()
	upsertSQL := s.q(`INSERT INTO economy_records (owner, collection, record_key, value, version, read_perm, write_perm, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner, collection, record_key) DO UPDATE SET
			value = excluded.value,
			version = excluded.version,
			read_perm = excluded.read_perm,
			write_perm = excluded.write_perm,
			updated_at = excluded.updated_at`)
	for i, p := range tx.Puts {
		r := p.Record
		if _, err := sqlTx.ExecContext(ctx, upsertSQL, r.Owner, r.Collection, r.Key, string(r.Value), putVersions[i], int(r.Read), int(r.Write), nowMs); err != nil {
			return s.wrap("put", err)
		}
	}

	deleteSQL := s.q(`DELETE FROM economy_records WHERE owner = ? AND collection = ? AND record_key = ?`)
	for _, d := range tx.Deletes {
		if _, err := sqlTx.ExecContext(ctx, deleteSQL, d.Owner, d.Collection, d.Key); err != nil {
			return s.wrap("delete", err)
		}
	}

	if err := sqlTx.Commit(); err != nil {
		return s.wrap("commit", err)
	}
	return nil
}

// Stats returns coarse counts of accounts and ledger entries from the store's handle.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	return ReadStats(ctx, s.db)
}

// ReadStats counts wallet accounts and ledger entries through db (such as a SQLite reader handle or a Postgres pool).
func ReadStats(ctx context.Context, db *sql.DB) (Stats, error) {
	var st Stats
	err := db.QueryRowContext(
		ctx,
		`SELECT
			COALESCE(SUM(CASE WHEN collection = 'economy.wallet' AND record_key = 'state' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN collection = 'economy.history' THEN 1 ELSE 0 END), 0)
		FROM economy_records`,
	).Scan(&st.Accounts, &st.Entries)
	if err != nil {
		return Stats{}, err
	}
	return st, nil
}
