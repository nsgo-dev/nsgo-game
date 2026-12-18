//go:build !js && !wasip1

// Package pgstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package pgstore implements analytics.Sink over PostgreSQL using the
// github.com/jackc/pgx/v5 driver. Events are stored in a single table
// (analytics_events) with JSONB properties and a partial unique index on
// (install_id, seq) for idempotent batch ingestion across multiple collector
// replicas. Per-account custom properties and first-seen/last-seen timestamps
// are stored in analytics_profiles with atomic JSONB merges.
package pgstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

// SchemaVersion is the database schema version migrated by New and Open.
const SchemaVersion = 1

// migrateLockKey is the transaction-level advisory lock key ("anly" in ASCII)
// used to serialize schema migrations across collector replicas.
const migrateLockKey = 1634626681

var schemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS analytics_schema (
		version INTEGER NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS analytics_events (
		id BIGSERIAL PRIMARY KEY,
		v INTEGER NOT NULL,
		received_at TIMESTAMPTZ NOT NULL,
		event_time TIMESTAMPTZ NOT NULL,
		name TEXT NOT NULL,
		account TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT '',
		install_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		seq BIGINT NOT NULL DEFAULT 0,
		app_version TEXT NOT NULL DEFAULT '',
		platform TEXT NOT NULL DEFAULT '',
		locale TEXT NOT NULL DEFAULT '',
		properties JSONB NOT NULL DEFAULT '{}'::jsonb
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS analytics_events_install_seq_idx
		ON analytics_events (install_id, seq)
		WHERE install_id <> '' AND seq > 0`,
	`CREATE INDEX IF NOT EXISTS analytics_events_account_time_idx
		ON analytics_events (account, event_time)
		WHERE account <> ''`,
	`CREATE INDEX IF NOT EXISTS analytics_events_name_time_idx
		ON analytics_events (name, event_time)`,
	`CREATE TABLE IF NOT EXISTS analytics_profiles (
		account TEXT PRIMARY KEY,
		first_seen TIMESTAMPTZ NOT NULL,
		last_seen TIMESTAMPTZ NOT NULL,
		properties JSONB NOT NULL DEFAULT '{}'::jsonb
	)`,
}

const insertEventSQL = `INSERT INTO analytics_events (
	v, received_at, event_time, name, account, source,
	install_id, session_id, seq, app_version, platform, locale, properties
) VALUES (
	$1, $2, $3, $4, $5, $6,
	$7, $8, $9, $10, $11, $12, $13::jsonb
) ON CONFLICT (install_id, seq) WHERE install_id <> '' AND seq > 0 DO NOTHING`

const upsertProfileSQL = `INSERT INTO analytics_profiles (account, first_seen, last_seen, properties)
VALUES ($1, $2, $3, $4::jsonb)
ON CONFLICT (account) DO UPDATE SET
	first_seen = LEAST(analytics_profiles.first_seen, EXCLUDED.first_seen),
	last_seen = GREATEST(analytics_profiles.last_seen, EXCLUDED.last_seen),
	properties = analytics_profiles.properties || EXCLUDED.properties
RETURNING first_seen, last_seen, properties`

const selectProfileSQL = `SELECT first_seen, last_seen, properties
FROM analytics_profiles
WHERE account = $1`

// Sink is a PostgreSQL-backed analytics.Sink.
type Sink struct {
	db *sql.DB
}

var _ analytics.Sink = (*Sink)(nil)

// Open connects to the Postgres database named by dsn, migrates the analytics
// schema and returns a Sink over it. Keep the DSN out of logs and flags; read
// it from the environment or a secret file. Close the Sink when done.
func Open(ctx context.Context, dsn string) (*Sink, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("analytics pgstore: cannot parse Postgres DSN")
	}
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("analytics pgstore: connect: %w", err)
	}
	s, err := New(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// New migrates the analytics schema on an existing PostgreSQL *sql.DB and
// returns a Sink backed by it.
func New(ctx context.Context, db *sql.DB) (*Sink, error) {
	if db == nil {
		return nil, errors.New("analytics pgstore: nil *sql.DB")
	}
	s := &Sink{db: db}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the underlying *sql.DB for health checks or tests.
func (s *Sink) DB() *sql.DB { return s.db }

// Close closes the underlying database connection pool.
func (s *Sink) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Sink) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("analytics pgstore: begin migrate: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, fmt.Sprintf("SELECT pg_advisory_xact_lock(%d)", migrateLockKey)); err != nil {
		return fmt.Errorf("analytics pgstore: migrate lock: %w", err)
	}
	for _, stmt := range schemaDDL {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("analytics pgstore: migrate ddl: %w", err)
		}
	}
	var version int
	err = tx.QueryRowContext(ctx, `SELECT version FROM analytics_schema`).Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `INSERT INTO analytics_schema (version) VALUES ($1)`, SchemaVersion); err != nil {
			return fmt.Errorf("analytics pgstore: record schema version: %w", err)
		}
	case err != nil:
		return fmt.Errorf("analytics pgstore: read schema version: %w", err)
	case version > SchemaVersion:
		return fmt.Errorf("analytics pgstore: database schema version %d is newer than supported %d", version, SchemaVersion)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("analytics pgstore: commit migrate: %w", err)
	}
	return nil
}

// WriteEvents inserts non-duplicate records into analytics_events in one
// transaction, deduplicating by (install_id, seq) via ON CONFLICT DO NOTHING.
func (s *Sink) WriteEvents(ctx context.Context, records []analytics.Record) (int, error) {
	if len(records) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("analytics pgstore: begin write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, insertEventSQL)
	if err != nil {
		return 0, fmt.Errorf("analytics pgstore: prepare insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	accepted := 0
	for _, r := range records {
		if r.Seq > math.MaxInt64 {
			return 0, fmt.Errorf("analytics pgstore: %w: seq exceeds max int64", analytics.ErrInvalidContext)
		}
		v := r.V
		if v == 0 {
			v = analytics.RecordVersion
		}
		propsJSON, err := marshalPropsJSON(r.Properties)
		if err != nil {
			return 0, fmt.Errorf("analytics pgstore: marshal properties: %w", err)
		}
		res, err := stmt.ExecContext(
			ctx,
			v,
			r.ReceivedAt.UTC(),
			r.Time.UTC(),
			r.Name,
			r.Account,
			r.Source,
			r.Install,
			r.Session,
			int64(r.Seq),
			r.AppVersion,
			r.Platform,
			r.Locale,
			propsJSON,
		)
		if err != nil {
			return 0, fmt.Errorf("analytics pgstore: insert event %q: %w", r.Name, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("analytics pgstore: rows affected: %w", err)
		}
		accepted += int(n)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("analytics pgstore: commit write: %w", err)
	}
	return accepted, nil
}

// UpdateProfile atomically updates account's first-seen/last-seen bounds and
// merges props into analytics_profiles.properties via JSONB concatenation.
func (s *Sink) UpdateProfile(ctx context.Context, account string, seenAt time.Time, props map[string]any) (analytics.AccountProfile, error) {
	if account == "" {
		return analytics.AccountProfile{}, analytics.ErrInvalidAccount
	}
	propsJSON, err := marshalPropsJSON(props)
	if err != nil {
		return analytics.AccountProfile{}, fmt.Errorf("analytics pgstore: marshal profile properties: %w", err)
	}
	seenAt = seenAt.UTC()
	var firstSeen, lastSeen time.Time
	var rawProps []byte
	err = s.db.QueryRowContext(ctx, upsertProfileSQL, account, seenAt, seenAt, propsJSON).Scan(&firstSeen, &lastSeen, &rawProps)
	if err != nil {
		return analytics.AccountProfile{}, fmt.Errorf("analytics pgstore: upsert profile: %w", err)
	}
	decoded, err := unmarshalPropsJSON(rawProps)
	if err != nil {
		return analytics.AccountProfile{}, err
	}
	return analytics.AccountProfile{
		Account:    account,
		FirstSeen:  firstSeen.UTC(),
		LastSeen:   lastSeen.UTC(),
		Properties: decoded,
	}, nil
}

// Profile returns the stored AccountProfile for account, or analytics.ErrProfileNotFound.
func (s *Sink) Profile(ctx context.Context, account string) (analytics.AccountProfile, error) {
	if account == "" {
		return analytics.AccountProfile{}, analytics.ErrInvalidAccount
	}
	var firstSeen, lastSeen time.Time
	var rawProps []byte
	err := s.db.QueryRowContext(ctx, selectProfileSQL, account).Scan(&firstSeen, &lastSeen, &rawProps)
	if errors.Is(err, sql.ErrNoRows) {
		return analytics.AccountProfile{}, analytics.ErrProfileNotFound
	}
	if err != nil {
		return analytics.AccountProfile{}, fmt.Errorf("analytics pgstore: select profile: %w", err)
	}
	decoded, err := unmarshalPropsJSON(rawProps)
	if err != nil {
		return analytics.AccountProfile{}, err
	}
	return analytics.AccountProfile{
		Account:    account,
		FirstSeen:  firstSeen.UTC(),
		LastSeen:   lastSeen.UTC(),
		Properties: decoded,
	}, nil
}

func marshalPropsJSON(props map[string]any) (string, error) {
	if len(props) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(props)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalPropsJSON(raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("analytics pgstore: decode properties jsonb: %w", err)
	}
	if len(m) == 0 {
		return nil, nil
	}
	for k, v := range m {
		if n, ok := v.(json.Number); ok {
			if i, err := n.Int64(); err == nil {
				m[k] = i
			} else if f, err := n.Float64(); err == nil {
				m[k] = f
			}
		}
	}
	return m, nil
}
