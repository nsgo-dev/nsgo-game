// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore is a wechatpay.DeliveryStore over database/sql, written once for SQLite and Postgres and opened through a driver package: sqlitestore (with the pure-Go modernc.org/sqlite driver) or pgstore (with github.com/jackc/pgx/v5). It imports no driver itself, so New works with any *sql.DB of a supported dialect.
//
// The schema is one table, created by New when missing and versioned in wechatpay_schema:
//   - wechatpay_deliveries: out_trade_no (the key), the push's raw Payload in payload, and delivered_at in Unix milliseconds
//
// Put inserts with ON CONFLICT DO NOTHING, so the first record of an order stays. On Postgres the store is also a wechatpay.DeliveryLocker: Lock takes a transaction-level advisory lock on the order, so a Handler in each of several processes delivers an order once.
package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay"
)

// SchemaVersion is the schema version New creates and accepts.
const SchemaVersion = 1

// Dialect is what differs between SQL databases.
type Dialect struct {
	// Name names the database in errors.
	Name string
	// Numbered is true for "$1" placeholders, false for "?".
	Numbered bool
	// Blob is the column type of a byte string, such as BLOB or BYTEA.
	Blob string
	// MigrateLock, when set, runs first in the migration's transaction to serialize migrations of several processes.
	MigrateLock string
	// LockOrder, when set, runs in the transaction Lock opens with the OutTradeNo as its one parameter and holds a lock on the order until the transaction ends. Without it Lock only returns, which suits a database one process uses.
	LockOrder string
}

// SQLite is SQLite's dialect. A SQLite store serves one process (sqlitestore.Open), whose Handler already serializes the handling of each order, so its Lock does not lock.
var SQLite = Dialect{Name: "sqlite", Blob: "BLOB"}

// Postgres is Postgres's dialect. Its locks use the arbitrary class key 2004381817 ("wxpy" in ASCII).
var Postgres = Dialect{
	Name:        "postgres",
	Numbered:    true,
	Blob:        "BYTEA",
	MigrateLock: `SELECT pg_advisory_xact_lock(2004381817)`,
	LockOrder:   `SELECT pg_advisory_xact_lock(2004381817, hashtext(?))`,
}

// Store is a wechatpay.DeliveryStore in a SQL database.
type Store struct {
	db *sql.DB
	d  Dialect
}

var (
	_ wechatpay.DeliveryStore  = (*Store)(nil)
	_ wechatpay.DeliveryLocker = (*Store)(nil)
)

func schema(d Dialect) []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS wechatpay_schema (version INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS wechatpay_deliveries (
			out_trade_no TEXT NOT NULL PRIMARY KEY,
			payload ` + d.Blob + ` NOT NULL,
			delivered_at BIGINT NOT NULL
		)`,
	}
}

// New returns a store on db, creating the schema when it is missing. It refuses a database whose schema is newer than SchemaVersion.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.Name == "" || d.Blob == "" {
		return nil, errors.New("sqlstore: need a database and a dialect with a name and a blob type")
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
	for _, stmt := range schema(s.d) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return s.wrap("migrate", err)
		}
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM wechatpay_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO wechatpay_schema (version) VALUES (?)`), SchemaVersion); err != nil {
			return s.wrap("migrate", err)
		}
	case err != nil:
		return s.wrap("migrate", err)
	case version > SchemaVersion:
		return fmt.Errorf("sqlstore: %s schema version %d is newer than %d", s.d.Name, version, SchemaVersion)
	}
	return s.wrap("migrate", tx.Commit())
}

// DB returns the store's database.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the store's database.
func (s *Store) Close() error { return s.db.Close() }

// Get implements wechatpay.DeliveryStore.
func (s *Store) Get(ctx context.Context, outTradeNo string) ([]byte, bool, error) {
	var payload []byte
	err := s.db.QueryRowContext(ctx, s.q(`SELECT payload FROM wechatpay_deliveries WHERE out_trade_no = ?`), outTradeNo).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, s.wrap("get", err)
	}
	if payload == nil {
		payload = []byte{}
	}
	return payload, true, nil
}

// Put implements wechatpay.DeliveryStore: it records outTradeNo as delivered now, and keeps the first record of an order already recorded.
func (s *Store) Put(ctx context.Context, outTradeNo string, payload []byte) error {
	if payload == nil {
		payload = []byte{}
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO wechatpay_deliveries (out_trade_no, payload, delivered_at) VALUES (?, ?, ?) ON CONFLICT (out_trade_no) DO NOTHING`), outTradeNo, payload, time.Now().UnixMilli())
	return s.wrap("put", err)
}

// Lock implements wechatpay.DeliveryLocker. With the dialect's LockOrder it opens a transaction holding the order's lock, which unlock rolls back; the transaction holds one of the database's connections until then, and ends by itself when ctx does. Get and Put take a second connection meanwhile, so a pool capped with SetMaxOpenConns must allow two connections for each order handled at once: with every connection holding a lock, Get waits until ctx ends. Without LockOrder it returns at once.
func (s *Store) Lock(ctx context.Context, outTradeNo string) (func(), error) {
	if s.d.LockOrder == "" {
		return func() {}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, s.wrap("lock", err)
	}
	if _, err := tx.ExecContext(ctx, s.q(s.d.LockOrder), outTradeNo); err != nil {
		_ = tx.Rollback()
		return nil, s.wrap("lock", err)
	}
	return func() { _ = tx.Rollback() }, nil
}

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
