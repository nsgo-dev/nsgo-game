// Package sqlstore is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sqlstore persists and ranks self-hosted leaderboard records in SQLite or Postgres.
package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

// SchemaVersion is the version of the leaderboard schema New migrates a database to.
// Version 2 adds each record's subscore and metadata; version 3 adds the tables of
// hidden accounts and manual resets; version 4 replaces the legacy leaderboard_order
// index with directional ranking indexes (leaderboard_rank_desc and leaderboard_rank_asc)
// matching the exact tie-break order.
const SchemaVersion = 4

// Dialect is what differs between the SQL databases a Store supports: the name, the column type of blobs, whether placeholders are numbered ($1) rather than ?, and the statements, if any, that lock the migration and one record in a transaction.
type Dialect struct {
	Name, Blob              string
	Numbered                bool
	MigrateLock, LockRecord string
}

// SQLite is the dialect of SQLite databases.
var SQLite = Dialect{Name: "sqlite", Blob: "BLOB"}

// Postgres is the dialect of Postgres databases.
var Postgres = Dialect{Name: "postgres", Blob: "BIGINT", Numbered: true, MigrateLock: `SELECT pg_advisory_xact_lock(16801680)`, LockRecord: `SELECT pg_advisory_xact_lock(16801680, hashtext(?))`}

// Store is a selfhost.Store and selfhost.Ranker in an SQL database: one row per
// board, period and account in leaderboard_records, with directional ranking indexes
// for SQL-side Top, Around, Rank and Friends queries, one row per hidden account in
// leaderboard_hidden, and one per manual reset in leaderboard_resets.
type Store struct {
	db     *sql.DB
	d      Dialect
	mu     sync.RWMutex
	boards map[string]selfhost.Board
}

var (
	_ selfhost.Store  = (*Store)(nil)
	_ selfhost.Ranker = (*Store)(nil)
)

// New migrates db's leaderboard schema to SchemaVersion under dialect d and returns a store over it. A schema newer than SchemaVersion is refused.
func New(ctx context.Context, db *sql.DB, d Dialect) (*Store, error) {
	if db == nil || d.Name == "" || d.Blob == "" {
		return nil, errors.New("leaderboard sqlstore: need database and dialect")
	}
	s := &Store{db: db, d: d, boards: map[string]selfhost.Board{}}
	if err := s.migrate(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// DB returns the store's database.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the store's database.
func (s *Store) Close() error { return s.db.Close() }

// Configure tells the store each board's order and operator for Store.Save. On a best board Save keeps the better score, the lowest of an ascending board and the highest of any other, with a higher subscore breaking a tie; on a set, increment or decrement board Save stores the record the service computed.
func (s *Store) Configure(boards []selfhost.Board) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range boards {
		s.boards[b.Name] = b
	}
}

func (s *Store) boardConfig(name string) selfhost.Board {
	s.mu.RLock()
	b := s.boards[name]
	s.mu.RUnlock()
	return b
}

func (s *Store) accountCollate() string {
	if s.d.Name == "postgres" {
		return ` COLLATE "C"`
	}
	return ""
}

func (s *Store) q(q string) string {
	if !s.d.Numbered {
		return q
	}
	n := 0
	out := make([]byte, 0, len(q))
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			n++
			out = append(out, '$')
			out = append(out, fmt.Sprint(n)...)
		} else {
			out = append(out, q[i])
		}
	}
	return string(out)
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("leaderboard sqlstore: migrate: %w", err)
	}
	defer tx.Rollback()
	if s.d.MigrateLock != "" {
		if _, err = tx.ExecContext(ctx, s.d.MigrateLock); err != nil {
			return fmt.Errorf("leaderboard sqlstore: migrate: %w", err)
		}
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS leaderboard_schema (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("leaderboard sqlstore: migrate: %w", err)
	}
	var v int
	err = tx.QueryRowContext(ctx, `SELECT version FROM leaderboard_schema`).Scan(&v)
	fresh := errors.Is(err, sql.ErrNoRows)
	if err != nil && !fresh {
		return fmt.Errorf("leaderboard sqlstore: migrate: %w", err)
	}
	if v > SchemaVersion {
		return fmt.Errorf("leaderboard sqlstore: schema version %d is newer than %d", v, SchemaVersion)
	}
	col := s.accountCollate()
	descIdx := `CREATE INDEX IF NOT EXISTS leaderboard_rank_desc ON leaderboard_records(board,period,score DESC,subscore DESC,achieved ASC,account` + col + ` ASC)`
	ascIdx := `CREATE INDEX IF NOT EXISTS leaderboard_rank_asc ON leaderboard_records(board,period,score ASC,subscore DESC,achieved ASC,account` + col + ` ASC)`
	countsTbl := `CREATE TABLE IF NOT EXISTS leaderboard_period_counts (board TEXT NOT NULL, period TEXT NOT NULL, total BIGINT NOT NULL, PRIMARY KEY(board,period))`
	var triggerStmts []string
	if s.d.Name == "postgres" {
		triggerStmts = []string{
			`CREATE OR REPLACE FUNCTION leaderboard_records_count_ins() RETURNS TRIGGER AS $$ BEGIN INSERT INTO leaderboard_period_counts(board,period,total) SELECT board,period,COUNT(*) FROM new_rows GROUP BY board,period ON CONFLICT(board,period) DO UPDATE SET total=leaderboard_period_counts.total+excluded.total; RETURN NULL; END; $$ LANGUAGE plpgsql`,
			`DROP TRIGGER IF EXISTS leaderboard_records_ai ON leaderboard_records`,
			`CREATE TRIGGER leaderboard_records_ai AFTER INSERT ON leaderboard_records REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION leaderboard_records_count_ins()`,
			`CREATE OR REPLACE FUNCTION leaderboard_records_count_del() RETURNS TRIGGER AS $$ BEGIN UPDATE leaderboard_period_counts c SET total=c.total-d.cnt FROM (SELECT board,period,COUNT(*) AS cnt FROM old_rows GROUP BY board,period) d WHERE c.board=d.board AND c.period=d.period; DELETE FROM leaderboard_period_counts c USING (SELECT DISTINCT board,period FROM old_rows) d WHERE c.board=d.board AND c.period=d.period AND c.total<=0; RETURN NULL; END; $$ LANGUAGE plpgsql`,
			`DROP TRIGGER IF EXISTS leaderboard_records_ad ON leaderboard_records`,
			`CREATE TRIGGER leaderboard_records_ad AFTER DELETE ON leaderboard_records REFERENCING OLD TABLE AS old_rows FOR EACH STATEMENT EXECUTE FUNCTION leaderboard_records_count_del()`,
		}
	} else {
		triggerStmts = []string{
			`CREATE TRIGGER IF NOT EXISTS leaderboard_records_ai AFTER INSERT ON leaderboard_records BEGIN INSERT INTO leaderboard_period_counts(board,period,total) VALUES (NEW.board,NEW.period,1) ON CONFLICT(board,period) DO UPDATE SET total=leaderboard_period_counts.total+1; END`,
			`CREATE TRIGGER IF NOT EXISTS leaderboard_records_ad AFTER DELETE ON leaderboard_records BEGIN UPDATE leaderboard_period_counts SET total=total-1 WHERE board=OLD.board AND period=OLD.period; DELETE FROM leaderboard_period_counts WHERE board=OLD.board AND period=OLD.period AND total<=0; END`,
		}
	}
	var stmts []string
	switch {
	case fresh:
		stmts = []string{
			`CREATE TABLE IF NOT EXISTS leaderboard_records (board TEXT NOT NULL, period TEXT NOT NULL, account TEXT NOT NULL, score BIGINT NOT NULL, achieved BIGINT NOT NULL, subscore BIGINT NOT NULL DEFAULT 0, metadata TEXT NOT NULL DEFAULT '', PRIMARY KEY(board,period,account))`,
			descIdx,
			ascIdx,
			countsTbl,
		}
		stmts = append(stmts, triggerStmts...)
	case v < 2:
		// Version 1 rows have no subscore or metadata; they read as zero and none.
		stmts = []string{
			`ALTER TABLE leaderboard_records ADD COLUMN subscore BIGINT NOT NULL DEFAULT 0`,
			`ALTER TABLE leaderboard_records ADD COLUMN metadata TEXT NOT NULL DEFAULT ''`,
		}
	}
	if fresh || v < 3 {
		// hidden_until is 0 for a hiding without an end; times are Unix nanoseconds.
		stmts = append(stmts,
			`CREATE TABLE IF NOT EXISTS leaderboard_hidden (board TEXT NOT NULL, account TEXT NOT NULL, hidden_until BIGINT NOT NULL, reason TEXT NOT NULL, actor TEXT NOT NULL, hidden_at BIGINT NOT NULL, PRIMARY KEY(board,account))`,
			`CREATE TABLE IF NOT EXISTS leaderboard_resets (board TEXT NOT NULL, reset_at BIGINT NOT NULL, PRIMARY KEY(board,reset_at))`,
		)
	}
	if !fresh && v < 4 {
		stmts = append(stmts,
			`DROP INDEX IF EXISTS leaderboard_order`,
			descIdx,
			ascIdx,
			countsTbl,
			`INSERT INTO leaderboard_period_counts(board,period,total) SELECT board,period,COUNT(*) FROM leaderboard_records GROUP BY board,period ON CONFLICT(board,period) DO UPDATE SET total=excluded.total`,
		)
		stmts = append(stmts, triggerStmts...)
	}
	switch {
	case fresh:
		stmts = append(stmts, s.q(`INSERT INTO leaderboard_schema(version) VALUES (?)`))
	case v < SchemaVersion:
		stmts = append(stmts, s.q(`UPDATE leaderboard_schema SET version=?`))
	}
	for i, st := range stmts {
		if i == len(stmts)-1 {
			_, err = tx.ExecContext(ctx, st, SchemaVersion)
		} else {
			_, err = tx.ExecContext(ctx, st)
		}
		if err != nil {
			return fmt.Errorf("leaderboard sqlstore: migrate: %w", err)
		}
	}
	return tx.Commit()
}

// Load calls fn with every stored record, ordered by board, period and account, stopping at fn's first error.
func (s *Store) Load(ctx context.Context, fn func(selfhost.Record) error) error {
	rows, err := s.db.QueryContext(ctx, `SELECT board,period,account,score,achieved,subscore,metadata FROM leaderboard_records ORDER BY board,period,account`)
	if err != nil {
		return fmt.Errorf("leaderboard sqlstore: load: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b, p, a, meta string
		var score, ns, sub int64
		if err := rows.Scan(&b, &p, &a, &score, &ns, &sub, &meta); err != nil {
			return fmt.Errorf("leaderboard sqlstore: load: %w", err)
		}
		rec := selfhost.Record{Board: b, Period: p, Account: a, Score: score, Subscore: sub, Achieved: time.Unix(0, ns).UTC()}
		if meta != "" {
			rec.Metadata = json.RawMessage(meta)
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Save stores rec as one atomic upsert statement. On a best board it leaves the stored record when the account already has a better score in that period, or an equal score with an equal or higher subscore, so concurrent writers keep the best; on any other board it replaces the record.
func (s *Store) Save(ctx context.Context, rec selfhost.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b := s.boardConfig(rec.Board)
	var stmt string
	if b.Operator != "" && b.Operator != selfhost.OperatorBest {
		stmt = `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata`
	} else {
		op := ">"
		if b.Order == selfhost.Ascending {
			op = "<"
		}
		stmt = `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata WHERE excluded.score ` + op + ` leaderboard_records.score OR (excluded.score = leaderboard_records.score AND excluded.subscore > leaderboard_records.subscore)`
	}
	if _, err := s.db.ExecContext(ctx, s.q(stmt), rec.Board, rec.Period, rec.Account, rec.Score, rec.Achieved.UTC().UnixNano(), rec.Subscore, string(rec.Metadata)); err != nil {
		return fmt.Errorf("leaderboard sqlstore: save: %w", err)
	}
	return nil
}

// Drop deletes every record of board in period.
func (s *Store) Drop(ctx context.Context, board, period string) error {
	_, err := s.DropPeriod(ctx, board, period)
	return err
}

// DeleteAccount deletes the account's record in board's period, or in every period of board when period is empty.
func (s *Store) DeleteAccount(ctx context.Context, board, period, account string) error {
	var err error
	if period == "" {
		_, err = s.db.ExecContext(ctx, s.q(`DELETE FROM leaderboard_records WHERE board=? AND account=?`), board, account)
	} else {
		_, err = s.db.ExecContext(ctx, s.q(`DELETE FROM leaderboard_records WHERE board=? AND period=? AND account=?`), board, period, account)
	}
	if err != nil {
		return fmt.Errorf("leaderboard sqlstore: delete account: %w", err)
	}
	return nil
}

// LoadAdmin returns the hidden accounts, ordered by board and account, and the manual resets, ordered by board and time.
func (s *Store) LoadAdmin(ctx context.Context) (selfhost.AdminState, error) {
	st := selfhost.AdminState{Version: selfhost.AdminStateVersion}
	rows, err := s.db.QueryContext(ctx, `SELECT board,account,hidden_until,reason,actor,hidden_at FROM leaderboard_hidden ORDER BY board,account`)
	if err != nil {
		return st, fmt.Errorf("leaderboard sqlstore: load hidden: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h selfhost.Hidden
		var until, at int64
		if err := rows.Scan(&h.Board, &h.Account, &until, &h.Reason, &h.By, &at); err != nil {
			return st, fmt.Errorf("leaderboard sqlstore: load hidden: %w", err)
		}
		if until != 0 {
			h.Until = time.Unix(0, until).UTC()
		}
		h.At = time.Unix(0, at).UTC()
		st.Hidden = append(st.Hidden, h)
	}
	if err := rows.Err(); err != nil {
		return st, fmt.Errorf("leaderboard sqlstore: load hidden: %w", err)
	}
	resets, err := s.db.QueryContext(ctx, `SELECT board,reset_at FROM leaderboard_resets ORDER BY board,reset_at`)
	if err != nil {
		return st, fmt.Errorf("leaderboard sqlstore: load resets: %w", err)
	}
	defer resets.Close()
	for resets.Next() {
		var r selfhost.BoardReset
		var at int64
		if err := resets.Scan(&r.Board, &at); err != nil {
			return st, fmt.Errorf("leaderboard sqlstore: load resets: %w", err)
		}
		r.At = time.Unix(0, at).UTC()
		st.Resets = append(st.Resets, r)
	}
	if err := resets.Err(); err != nil {
		return st, fmt.Errorf("leaderboard sqlstore: load resets: %w", err)
	}
	return st, nil
}

// SaveHidden stores h, replacing an earlier hiding of the same board and account.
func (s *Store) SaveHidden(ctx context.Context, h selfhost.Hidden) error {
	var until int64
	if !h.Until.IsZero() {
		until = h.Until.UnixNano()
	}
	_, err := s.db.ExecContext(ctx, s.q(`INSERT INTO leaderboard_hidden(board,account,hidden_until,reason,actor,hidden_at) VALUES (?,?,?,?,?,?) ON CONFLICT(board,account) DO UPDATE SET hidden_until=excluded.hidden_until,reason=excluded.reason,actor=excluded.actor,hidden_at=excluded.hidden_at`), h.Board, h.Account, until, h.Reason, h.By, h.At.UnixNano())
	if err != nil {
		return fmt.Errorf("leaderboard sqlstore: hide: %w", err)
	}
	return nil
}

// DeleteHidden deletes the hiding of the account on board.
func (s *Store) DeleteHidden(ctx context.Context, board, account string) error {
	if _, err := s.db.ExecContext(ctx, s.q(`DELETE FROM leaderboard_hidden WHERE board=? AND account=?`), board, account); err != nil {
		return fmt.Errorf("leaderboard sqlstore: unhide: %w", err)
	}
	return nil
}

// SaveReset stores a manual reset; storing the same board and time again changes nothing.
func (s *Store) SaveReset(ctx context.Context, r selfhost.BoardReset) error {
	if _, err := s.db.ExecContext(ctx, s.q(`INSERT INTO leaderboard_resets(board,reset_at) VALUES (?,?) ON CONFLICT(board,reset_at) DO NOTHING`), r.Board, r.At.UnixNano()); err != nil {
		return fmt.Errorf("leaderboard sqlstore: reset: %w", err)
	}
	return nil
}

// Records returns records in deterministic order and is intended for diagnostics and tests.
func (s *Store) Records(ctx context.Context, board, period string) ([]selfhost.Record, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT board,period,account,score,achieved,subscore,metadata FROM leaderboard_records WHERE board=? AND period=? ORDER BY account`), board, period)
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: records: %w", err)
	}
	defer rows.Close()
	var out []selfhost.Record
	for rows.Next() {
		var b, p, a, meta string
		var score, ns, sub int64
		if err := rows.Scan(&b, &p, &a, &score, &ns, &sub, &meta); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: records: %w", err)
		}
		rec := selfhost.Record{Board: b, Period: p, Account: a, Score: score, Subscore: sub, Achieved: time.Unix(0, ns).UTC()}
		if meta != "" {
			rec.Metadata = json.RawMessage(meta)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: records: %w", err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out, nil
}
