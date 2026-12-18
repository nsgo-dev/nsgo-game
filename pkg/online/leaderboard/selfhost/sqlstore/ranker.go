package sqlstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

type rankKey struct {
	account  string
	score    int64
	subscore int64
	achieved int64
}

func keyBefore(order selfhost.Order, a, b rankKey) bool {
	if a.score != b.score {
		if order == selfhost.Ascending {
			return a.score < b.score
		}
		return a.score > b.score
	}
	if a.subscore != b.subscore {
		return a.subscore > b.subscore
	}
	if a.achieved != b.achieved {
		return a.achieved < b.achieved
	}
	return a.account < b.account
}

func entryKey(e selfhost.Entry) rankKey {
	return rankKey{
		account:  e.Account,
		score:    e.Score,
		subscore: e.Subscore,
		achieved: e.Achieved.UTC().UnixNano(),
	}
}

func scanEntry(account string, score, subscore, achievedNS int64, meta string) selfhost.Entry {
	e := selfhost.Entry{
		Account:  account,
		Score:    score,
		Subscore: subscore,
		Achieved: time.Unix(0, achievedNS).UTC(),
	}
	if meta != "" {
		e.Metadata = json.RawMessage(meta)
	}
	return e
}

func countHiddenBetter(order selfhost.Order, hidden []rankKey, target rankKey) int {
	n := 0
	for _, h := range hidden {
		if keyBefore(order, h, target) {
			n++
		}
	}
	return n
}

func isInHidden(hidden []rankKey, account string) bool {
	for _, h := range hidden {
		if h.account == account {
			return true
		}
	}
	return false
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// beginReadTx opens a read-only snapshot transaction so multi-statement ranking
// queries observe one consistent view of leaderboard_records, leaderboard_period_counts
// and leaderboard_hidden. On Postgres REPEATABLE READ READ ONLY pins one MVCC snapshot
// without write locks or serialization errors; on SQLite a read-only transaction pins
// one WAL snapshot.
func (s *Store) beginReadTx(ctx context.Context) (*sql.Tx, error) {
	opts := &sql.TxOptions{ReadOnly: true}
	if s.d.Name == "postgres" {
		opts.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: read tx: %w", err)
	}
	return tx, nil
}

// hiddenEntries returns the active hidden accounts that have an entry in (board, period)
// and are excluded for filter. Returns nil without querying when filter.IncludeHidden is true.
func (s *Store) hiddenEntries(ctx context.Context, q querier, board, period string, filter selfhost.RankFilter) ([]rankKey, error) {
	if filter.IncludeHidden {
		return nil, nil
	}
	var b strings.Builder
	b.WriteString(`SELECT r.account,r.score,r.subscore,r.achieved FROM leaderboard_hidden h JOIN leaderboard_records r ON r.board=h.board AND r.account=h.account WHERE h.board=? AND r.period=?`)
	args := []any{board, period}
	if !filter.Now.IsZero() {
		b.WriteString(` AND (h.hidden_until=0 OR h.hidden_until>?)`)
		args = append(args, filter.Now.UTC().UnixNano())
	}
	if filter.Viewer != "" {
		b.WriteString(` AND h.account!=?`)
		args = append(args, filter.Viewer)
	}
	rows, err := q.QueryContext(ctx, s.q(b.String()), args...)
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: hidden entries: %w", err)
	}
	defer rows.Close()
	var out []rankKey
	for rows.Next() {
		var k rankKey
		if err := rows.Scan(&k.account, &k.score, &k.subscore, &k.achieved); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: hidden entries: %w", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: hidden entries: %w", err)
	}
	return out, nil
}

// appendHiddenNotExists appends a NOT EXISTS clause against leaderboard_hidden for alias "r"
// and appends the matching placeholder arguments to args.
func appendHiddenNotExists(b *strings.Builder, filter selfhost.RankFilter, args *[]any) {
	b.WriteString(` AND NOT EXISTS (SELECT 1 FROM leaderboard_hidden h WHERE h.board=r.board AND h.account=r.account`)
	if !filter.Now.IsZero() {
		b.WriteString(` AND (h.hidden_until=0 OR h.hidden_until>?)`)
		*args = append(*args, filter.Now.UTC().UnixNano())
	}
	if filter.Viewer != "" {
		b.WriteString(` AND h.account!=?`)
		*args = append(*args, filter.Viewer)
	}
	b.WriteByte(')')
}

func (s *Store) rawTotal(ctx context.Context, q querier, board, period string) (int, error) {
	var total int
	err := q.QueryRowContext(ctx, s.q(`SELECT total FROM leaderboard_period_counts WHERE board=? AND period=?`), board, period).Scan(&total)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("leaderboard sqlstore: total: %w", err)
	}
	return total, nil
}

// countBetter returns the number of rows in (board, period) strictly ahead of target
// in order, using four pure index-only range scans on leaderboard_rank_desc / leaderboard_rank_asc.
func (s *Store) countBetter(ctx context.Context, q querier, board, period string, order selfhost.Order, target rankKey) (int, error) {
	scoreOp := ">"
	if order == selfhost.Ascending {
		scoreOp = "<"
	}
	col := s.accountCollate()
	query := `SELECT ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score` + scoreOp + `?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore>?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved<?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved=? AND account` + col + `<?)`
	var n int
	err := q.QueryRowContext(ctx, s.q(query),
		board, period, target.score,
		board, period, target.score, target.subscore,
		board, period, target.score, target.subscore, target.achieved,
		board, period, target.score, target.subscore, target.achieved, target.account,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("leaderboard sqlstore: rank: %w", err)
	}
	return n, nil
}

// countBetween returns the number of rows in (board, period) strictly between a and b,
// where keyBefore(order, a, b) is true.
func (s *Store) countBetween(ctx context.Context, q querier, board, period string, order selfhost.Order, a, b rankKey) (int, error) {
	col := s.accountCollate()
	if a.score == b.score {
		query := `SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=?` +
			` AND (subscore<? OR (subscore=? AND achieved>?) OR (subscore=? AND achieved=? AND account` + col + `>?))` +
			` AND (subscore>? OR (subscore=? AND achieved<?) OR (subscore=? AND achieved=? AND account` + col + `<?))`
		var n int
		err := q.QueryRowContext(ctx, s.q(query),
			board, period, a.score,
			a.subscore, a.subscore, a.achieved, a.subscore, a.achieved, a.account,
			b.subscore, b.subscore, b.achieved, b.subscore, b.achieved, b.account,
		).Scan(&n)
		if err != nil {
			return 0, fmt.Errorf("leaderboard sqlstore: rank between: %w", err)
		}
		return n, nil
	}
	var scoreRange string
	if order == selfhost.Ascending {
		scoreRange = `score>? AND score<?`
	} else {
		scoreRange = `score<? AND score>?`
	}
	query := `SELECT ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore<?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved>?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved=? AND account` + col + `>?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND ` + scoreRange + `) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore>?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved<?) + ` +
		`(SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score=? AND subscore=? AND achieved=? AND account` + col + `<?)`
	var n int
	err := q.QueryRowContext(ctx, s.q(query),
		board, period, a.score, a.subscore,
		board, period, a.score, a.subscore, a.achieved,
		board, period, a.score, a.subscore, a.achieved, a.account,
		board, period, a.score, b.score,
		board, period, b.score, b.subscore,
		board, period, b.score, b.subscore, b.achieved,
		board, period, b.score, b.subscore, b.achieved, b.account,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("leaderboard sqlstore: rank between: %w", err)
	}
	return n, nil
}

func (s *Store) lookupEntry(ctx context.Context, q querier, board, period, account string) (selfhost.Entry, bool, error) {
	var score, sub, ach int64
	var meta string
	err := q.QueryRowContext(ctx, s.q(`SELECT score,subscore,achieved,metadata FROM leaderboard_records WHERE board=? AND period=? AND account=?`), board, period, account).Scan(&score, &sub, &ach, &meta)
	if errors.Is(err, sql.ErrNoRows) {
		return selfhost.Entry{}, false, nil
	}
	if err != nil {
		return selfhost.Entry{}, false, fmt.Errorf("leaderboard sqlstore: lookup: %w", err)
	}
	return scanEntry(account, score, sub, ach, meta), true, nil
}

// Submit atomically records sub in sub.Board's sub.Period as a single SQL upsert
// statement and returns the resulting ranked entry and visible total.
func (s *Store) Submit(ctx context.Context, sub selfhost.RankSubmission) (selfhost.RankResult, error) {
	if err := ctx.Err(); err != nil {
		return selfhost.RankResult{}, err
	}
	achieved := sub.Achieved.UTC()
	achievedNS := achieved.UnixNano()
	metaStr := string(sub.Metadata)

	var (
		entry    selfhost.Entry
		improved bool
		needRead bool
	)

	switch sub.Board.Operator {
	case "", selfhost.OperatorBest:
		op := ">"
		if sub.Board.Order == selfhost.Ascending {
			op = "<"
		}
		stmt := `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata WHERE excluded.score ` + op + ` leaderboard_records.score OR (excluded.score = leaderboard_records.score AND excluded.subscore > leaderboard_records.subscore)`
		res, err := s.db.ExecContext(ctx, s.q(stmt), sub.Board.Name, sub.Period, sub.Account, sub.Score, achievedNS, sub.Subscore, metaStr)
		if err != nil {
			return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: submit: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: submit: %w", err)
		}
		improved = n > 0
		if improved {
			entry = scanEntry(sub.Account, sub.Score, sub.Subscore, achievedNS, metaStr)
		} else {
			needRead = true
		}

	case selfhost.OperatorSet:
		stmt := `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata`
		if _, err := s.db.ExecContext(ctx, s.q(stmt), sub.Board.Name, sub.Period, sub.Account, sub.Score, achievedNS, sub.Subscore, metaStr); err != nil {
			return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: submit: %w", err)
		}
		improved = true
		entry = scanEntry(sub.Account, sub.Score, sub.Subscore, achievedNS, metaStr)

	case selfhost.OperatorIncrement:
		if sub.Score < 0 || sub.Score > selfhost.MaxSafeScore {
			return selfhost.RankResult{}, selfhost.ErrScoreOutOfRange
		}
		maxOld := selfhost.MaxSafeScore - sub.Score
		stmt := `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=leaderboard_records.score+excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata WHERE leaderboard_records.score<=? RETURNING score`
		var finalScore int64
		err := s.db.QueryRowContext(ctx, s.q(stmt), sub.Board.Name, sub.Period, sub.Account, sub.Score, achievedNS, sub.Subscore, metaStr, maxOld).Scan(&finalScore)
		if errors.Is(err, sql.ErrNoRows) {
			return selfhost.RankResult{}, selfhost.ErrScoreOutOfRange
		}
		if err != nil {
			return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: submit: %w", err)
		}
		improved = true
		entry = scanEntry(sub.Account, finalScore, sub.Subscore, achievedNS, metaStr)

	case selfhost.OperatorDecrement:
		if sub.Score < 0 || sub.Score > selfhost.MaxSafeScore {
			return selfhost.RankResult{}, selfhost.ErrScoreOutOfRange
		}
		minOld := -selfhost.MaxSafeScore + sub.Score
		stmt := `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES (?,?,?,?,?,?,?) ON CONFLICT(board,period,account) DO UPDATE SET score=leaderboard_records.score-excluded.score,achieved=excluded.achieved,subscore=excluded.subscore,metadata=excluded.metadata WHERE leaderboard_records.score>=? RETURNING score`
		var finalScore int64
		err := s.db.QueryRowContext(ctx, s.q(stmt), sub.Board.Name, sub.Period, sub.Account, sub.Score, achievedNS, sub.Subscore, metaStr, minOld).Scan(&finalScore)
		if errors.Is(err, sql.ErrNoRows) {
			return selfhost.RankResult{}, selfhost.ErrScoreOutOfRange
		}
		if err != nil {
			return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: submit: %w", err)
		}
		improved = true
		entry = scanEntry(sub.Account, finalScore, sub.Subscore, achievedNS, metaStr)

	default:
		return selfhost.RankResult{}, fmt.Errorf("leaderboard sqlstore: unknown operator %q", sub.Board.Operator)
	}

	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return selfhost.RankResult{}, err
	}
	defer tx.Rollback()

	if needRead {
		var ok bool
		entry, ok, err = s.lookupEntry(ctx, tx, sub.Board.Name, sub.Period, sub.Account)
		if err != nil {
			return selfhost.RankResult{}, err
		}
		if !ok {
			return selfhost.RankResult{}, selfhost.ErrNotRanked
		}
	}

	filter := selfhost.RankFilter{Viewer: sub.Account, Now: achieved}
	hidden, err := s.hiddenEntries(ctx, tx, sub.Board.Name, sub.Period, filter)
	if err != nil {
		return selfhost.RankResult{}, err
	}
	rawBetter, err := s.countBetter(ctx, tx, sub.Board.Name, sub.Period, sub.Board.Order, entryKey(entry))
	if err != nil {
		return selfhost.RankResult{}, err
	}
	rawTotal, err := s.rawTotal(ctx, tx, sub.Board.Name, sub.Period)
	if err != nil {
		return selfhost.RankResult{}, err
	}
	entry.Rank = 1 + rawBetter - countHiddenBetter(sub.Board.Order, hidden, entryKey(entry))
	return selfhost.RankResult{Entry: entry, Total: rawTotal - len(hidden), Improved: improved}, nil
}

// Total returns the number of visible entries in board's period.
func (s *Store) Total(ctx context.Context, board selfhost.Board, period string, filter selfhost.RankFilter) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if filter.IncludeHidden {
		return s.rawTotal(ctx, s.db, board.Name, period)
	}
	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	rawTotal, err := s.rawTotal(ctx, tx, board.Name, period)
	if err != nil {
		return 0, err
	}
	if rawTotal == 0 {
		return 0, nil
	}
	hidden, err := s.hiddenEntries(ctx, tx, board.Name, period, filter)
	if err != nil {
		return 0, err
	}
	return rawTotal - len(hidden), nil
}

// Top returns up to limit entries from 1-based rank offset+1 onward in rank order.
func (s *Store) Top(ctx context.Context, board selfhost.Board, period string, offset, limit int, filter selfhost.RankFilter) ([]selfhost.Entry, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	rawTotal, err := s.rawTotal(ctx, tx, board.Name, period)
	if err != nil {
		return nil, 0, err
	}
	var hidden []rankKey
	if !filter.IncludeHidden && rawTotal > 0 {
		hidden, err = s.hiddenEntries(ctx, tx, board.Name, period, filter)
		if err != nil {
			return nil, 0, err
		}
	}
	total := rawTotal - len(hidden)
	if offset < 0 || limit <= 0 || offset >= total {
		return []selfhost.Entry{}, total, nil
	}

	scoreDir := "DESC"
	if board.Order == selfhost.Ascending {
		scoreDir = "ASC"
	}
	col := s.accountCollate()
	var qb strings.Builder
	qb.WriteString(`SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=?`)
	args := []any{board.Name, period}
	if len(hidden) > 0 {
		appendHiddenNotExists(&qb, filter, &args)
	}
	qb.WriteString(` ORDER BY r.score ` + scoreDir + `,r.subscore DESC,r.achieved ASC,r.account` + col + ` ASC LIMIT ? OFFSET ?`)
	args = append(args, limit, offset)

	rows, err := tx.QueryContext(ctx, s.q(qb.String()), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("leaderboard sqlstore: top: %w", err)
	}
	defer rows.Close()
	entries := make([]selfhost.Entry, 0, min(limit, total-offset))
	rank := offset + 1
	for rows.Next() {
		var account, meta string
		var score, sub, ach int64
		if err := rows.Scan(&account, &score, &sub, &ach, &meta); err != nil {
			return nil, 0, fmt.Errorf("leaderboard sqlstore: top: %w", err)
		}
		e := scanEntry(account, score, sub, ach, meta)
		e.Rank = rank
		entries = append(entries, e)
		rank++
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("leaderboard sqlstore: top: %w", err)
	}
	return entries, total, nil
}

// Rank returns account's entry at its 1-based rank in board's period, or selfhost.ErrNotRanked.
func (s *Store) Rank(ctx context.Context, board selfhost.Board, period, account string, filter selfhost.RankFilter) (selfhost.Entry, error) {
	if err := ctx.Err(); err != nil {
		return selfhost.Entry{}, err
	}
	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return selfhost.Entry{}, err
	}
	defer tx.Rollback()

	entry, ok, err := s.lookupEntry(ctx, tx, board.Name, period, account)
	if err != nil {
		return selfhost.Entry{}, err
	}
	if !ok {
		return selfhost.Entry{}, selfhost.ErrNotRanked
	}
	hidden, err := s.hiddenEntries(ctx, tx, board.Name, period, filter)
	if err != nil {
		return selfhost.Entry{}, err
	}
	if isInHidden(hidden, account) {
		return selfhost.Entry{}, selfhost.ErrNotRanked
	}
	rawBetter, err := s.countBetter(ctx, tx, board.Name, period, board.Order, entryKey(entry))
	if err != nil {
		return selfhost.Entry{}, err
	}
	entry.Rank = 1 + rawBetter - countHiddenBetter(board.Order, hidden, entryKey(entry))
	return entry, nil
}

// Around returns account's entry with up to radius entries on each side using keyset
// index seeks so deep ranks avoid scanning the prefix of the board.
func (s *Store) Around(ctx context.Context, board selfhost.Board, period, account string, radius int, filter selfhost.RankFilter) ([]selfhost.Entry, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	entry, ok, err := s.lookupEntry(ctx, tx, board.Name, period, account)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return nil, 0, selfhost.ErrNotRanked
	}
	hidden, err := s.hiddenEntries(ctx, tx, board.Name, period, filter)
	if err != nil {
		return nil, 0, err
	}
	if isInHidden(hidden, account) {
		return nil, 0, selfhost.ErrNotRanked
	}
	target := entryKey(entry)
	rawBetter, err := s.countBetter(ctx, tx, board.Name, period, board.Order, target)
	if err != nil {
		return nil, 0, err
	}
	rawTotal, err := s.rawTotal(ctx, tx, board.Name, period)
	if err != nil {
		return nil, 0, err
	}
	total := rawTotal - len(hidden)
	entry.Rank = 1 + rawBetter - countHiddenBetter(board.Order, hidden, target)
	if radius < 0 {
		return []selfhost.Entry{}, total, nil
	}
	if radius == 0 {
		return []selfhost.Entry{entry}, total, nil
	}

	first := max(1, min(entry.Rank-radius, total-2*radius))
	want := 2*radius + 1
	beforeCount := max(0, entry.Rank-first)
	afterCount := max(0, min(total-entry.Rank, want-1-beforeCount))

	useHidden := len(hidden) > 0
	var before, after []selfhost.Entry
	if beforeCount > 0 {
		before, err = s.keysetNeighbors(ctx, tx, board, period, target, beforeCount, true, useHidden, filter)
		if err != nil {
			return nil, 0, err
		}
		slices.Reverse(before)
	}
	if afterCount > 0 {
		after, err = s.keysetNeighbors(ctx, tx, board, period, target, afterCount, false, useHidden, filter)
		if err != nil {
			return nil, 0, err
		}
	}

	out := make([]selfhost.Entry, 0, len(before)+1+len(after))
	startRank := entry.Rank - len(before)
	for i := range before {
		before[i].Rank = startRank + i
		out = append(out, before[i])
	}
	out = append(out, entry)
	for i := range after {
		after[i].Rank = entry.Rank + 1 + i
		out = append(out, after[i])
	}
	return out, total, nil
}

// keysetNeighbors fetches up to limit rows strictly ahead of target (when before is true,
// returned in reverse rank order closest-first) or strictly behind target (when before is
// false, returned in rank order closest-first) using four exact index-range seeks combined
// into one round trip.
func (s *Store) keysetNeighbors(ctx context.Context, q querier, board selfhost.Board, period string, target rankKey, limit int, before, useHidden bool, filter selfhost.RankFilter) ([]selfhost.Entry, error) {
	col := s.accountCollate()
	var (
		acctOp, acctDir string
		achOp, achDir   string
		subOp, subDir   string
		scoreOp         string
		scoreDir        string
	)
	if before {
		acctOp, acctDir = "<", "DESC"
		achOp, achDir = "<", "DESC"
		subOp, subDir = ">", "ASC"
		if board.Order == selfhost.Ascending {
			scoreOp, scoreDir = "<", "DESC"
		} else {
			scoreOp, scoreDir = ">", "ASC"
		}
	} else {
		acctOp, acctDir = ">", "ASC"
		achOp, achDir = ">", "ASC"
		subOp, subDir = "<", "DESC"
		if board.Order == selfhost.Ascending {
			scoreOp, scoreDir = ">", "ASC"
		} else {
			scoreOp, scoreDir = "<", "DESC"
		}
	}

	var qb strings.Builder
	var args []any
	addBranch := func(bucket int, cond, orderBy string, condArgs ...any) {
		if bucket > 1 {
			qb.WriteString(` UNION ALL `)
		}
		qb.WriteString(fmt.Sprintf(`SELECT account,score,subscore,achieved,metadata,%d AS bucket FROM (SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=? AND `, bucket))
		args = append(args, board.Name, period)
		qb.WriteString(cond)
		args = append(args, condArgs...)
		if useHidden {
			appendHiddenNotExists(&qb, filter, &args)
		}
		qb.WriteString(` ORDER BY ` + orderBy + ` LIMIT ?) AS b` + fmt.Sprint(bucket))
		args = append(args, limit)
	}

	qb.WriteString(`SELECT account,score,subscore,achieved,metadata FROM (`)
	addBranch(1,
		`r.score=? AND r.subscore=? AND r.achieved=? AND r.account`+col+acctOp+`?`,
		`r.account`+col+` `+acctDir,
		target.score, target.subscore, target.achieved, target.account,
	)
	addBranch(2,
		`r.score=? AND r.subscore=? AND r.achieved`+achOp+`?`,
		`r.achieved `+achDir+`,r.account`+col+` `+acctDir,
		target.score, target.subscore, target.achieved,
	)
	addBranch(3,
		`r.score=? AND r.subscore`+subOp+`?`,
		`r.subscore `+subDir+`,r.achieved `+achDir+`,r.account`+col+` `+acctDir,
		target.score, target.subscore,
	)
	addBranch(4,
		`r.score`+scoreOp+`?`,
		`r.score `+scoreDir+`,r.subscore `+subDir+`,r.achieved `+achDir+`,r.account`+col+` `+acctDir,
		target.score,
	)
	qb.WriteString(`) AS combined ORDER BY bucket ASC,score ` + scoreDir + `,subscore ` + subDir + `,achieved ` + achDir + `,account` + col + ` ` + acctDir + ` LIMIT ?`)
	args = append(args, limit)

	rows, err := q.QueryContext(ctx, s.q(qb.String()), args...)
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: around: %w", err)
	}
	defer rows.Close()
	out := make([]selfhost.Entry, 0, limit)
	for rows.Next() {
		var account, meta string
		var score, sub, ach int64
		if err := rows.Scan(&account, &score, &sub, &ach, &meta); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: around: %w", err)
		}
		out = append(out, scanEntry(account, score, sub, ach, meta))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: around: %w", err)
	}
	return out, nil
}

// Friends returns the visible entries of accounts in rank order, each carrying its
// 1-based rank on the whole period. Ranks are computed across disjoint intervals between
// consecutive friends so the total index scan stays bounded by a single pass.
func (s *Store) Friends(ctx context.Context, board selfhost.Board, period string, accounts []string, filter selfhost.RankFilter) ([]selfhost.Entry, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	tx, err := s.beginReadTx(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	rawTotal, err := s.rawTotal(ctx, tx, board.Name, period)
	if err != nil {
		return nil, 0, err
	}
	var hidden []rankKey
	if !filter.IncludeHidden && rawTotal > 0 {
		hidden, err = s.hiddenEntries(ctx, tx, board.Name, period, filter)
		if err != nil {
			return nil, 0, err
		}
	}
	total := rawTotal - len(hidden)
	if len(accounts) == 0 || total == 0 {
		return []selfhost.Entry{}, total, nil
	}

	unique := make([]string, 0, len(accounts))
	seen := make(map[string]bool, len(accounts))
	for _, a := range accounts {
		if seen[a] || isInHidden(hidden, a) {
			continue
		}
		seen[a] = true
		unique = append(unique, a)
	}
	if len(unique) == 0 {
		return []selfhost.Entry{}, total, nil
	}

	found := make([]selfhost.Entry, 0, len(unique))
	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		chunk := unique[start:min(start+chunkSize, len(unique))]
		var qb strings.Builder
		qb.WriteString(`SELECT account,score,subscore,achieved,metadata FROM leaderboard_records WHERE board=? AND period=? AND account IN (`)
		args := make([]any, 0, 2+len(chunk))
		args = append(args, board.Name, period)
		for i, a := range chunk {
			if i > 0 {
				qb.WriteByte(',')
			}
			qb.WriteByte('?')
			args = append(args, a)
		}
		qb.WriteByte(')')
		rows, err := tx.QueryContext(ctx, s.q(qb.String()), args...)
		if err != nil {
			return nil, 0, fmt.Errorf("leaderboard sqlstore: friends: %w", err)
		}
		for rows.Next() {
			var account, meta string
			var score, sub, ach int64
			if err := rows.Scan(&account, &score, &sub, &ach, &meta); err != nil {
				_ = rows.Close()
				return nil, 0, fmt.Errorf("leaderboard sqlstore: friends: %w", err)
			}
			found = append(found, scanEntry(account, score, sub, ach, meta))
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, 0, fmt.Errorf("leaderboard sqlstore: friends: %w", err)
		}
		_ = rows.Close()
	}
	if len(found) == 0 {
		return []selfhost.Entry{}, total, nil
	}

	slices.SortFunc(found, func(a, b selfhost.Entry) int {
		ka, kb := entryKey(a), entryKey(b)
		if keyBefore(board.Order, ka, kb) {
			return -1
		}
		if keyBefore(board.Order, kb, ka) {
			return 1
		}
		return 0
	})

	prevKey := entryKey(found[0])
	rawBetter, err := s.countBetter(ctx, tx, board.Name, period, board.Order, prevKey)
	if err != nil {
		return nil, 0, err
	}
	prevRawRank := 1 + rawBetter
	found[0].Rank = prevRawRank - countHiddenBetter(board.Order, hidden, prevKey)
	for i := 1; i < len(found); i++ {
		curKey := entryKey(found[i])
		between, err := s.countBetween(ctx, tx, board.Name, period, board.Order, prevKey, curKey)
		if err != nil {
			return nil, 0, err
		}
		rawRank := prevRawRank + 1 + between
		found[i].Rank = rawRank - countHiddenBetter(board.Order, hidden, curKey)
		prevRawRank = rawRank
		prevKey = curKey
	}
	return found, total, nil
}

// DropPeriod deletes every record of board in period and returns how many rows were removed.
func (s *Store) DropPeriod(ctx context.Context, board, period string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx, s.q(`DELETE FROM leaderboard_records WHERE board=? AND period=?`), board, period)
	if err != nil {
		return 0, fmt.Errorf("leaderboard sqlstore: drop: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("leaderboard sqlstore: drop: %w", err)
	}
	return int(n), nil
}

// Periods returns the distinct (board, period) pairs held by the store, sorted,
// or only those of board when board is non-empty.
func (s *Store) Periods(ctx context.Context, board string) ([][2]string, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if board == "" {
		rows, err = s.db.QueryContext(ctx, `SELECT board,period FROM leaderboard_period_counts WHERE total>0 ORDER BY board,period`)
	} else {
		rows, err = s.db.QueryContext(ctx, s.q(`SELECT board,period FROM leaderboard_period_counts WHERE board=? AND total>0 ORDER BY period`), board)
	}
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: periods: %w", err)
	}
	defer rows.Close()
	var out [][2]string
	for rows.Next() {
		var b, p string
		if err := rows.Scan(&b, &p); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: periods: %w", err)
		}
		out = append(out, [2]string{b, p})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: periods: %w", err)
	}
	return out, nil
}

// AccountRecords returns account's stored records in board's period, or in every
// period of board when period is empty.
func (s *Store) AccountRecords(ctx context.Context, board, period, account string) ([]selfhost.Record, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if period == "" {
		rows, err = s.db.QueryContext(ctx, s.q(`SELECT board,period,account,score,achieved,subscore,metadata FROM leaderboard_records WHERE board=? AND account=? ORDER BY period`), board, account)
	} else {
		rows, err = s.db.QueryContext(ctx, s.q(`SELECT board,period,account,score,achieved,subscore,metadata FROM leaderboard_records WHERE board=? AND period=? AND account=?`), board, period, account)
	}
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: account records: %w", err)
	}
	defer rows.Close()
	var out []selfhost.Record
	for rows.Next() {
		var b, p, a, meta string
		var score, ns, sub int64
		if err := rows.Scan(&b, &p, &a, &score, &ns, &sub, &meta); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: account records: %w", err)
		}
		rec := selfhost.Record{Board: b, Period: p, Account: a, Score: score, Subscore: sub, Achieved: time.Unix(0, ns).UTC()}
		if meta != "" {
			rec.Metadata = json.RawMessage(meta)
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: account records: %w", err)
	}
	return out, nil
}

// Hidden returns the active hidden accounts on board at now, sorted by account.
func (s *Store) Hidden(ctx context.Context, board string, now time.Time) ([]selfhost.Hidden, error) {
	var (
		rows *sql.Rows
		err  error
	)
	col := s.accountCollate()
	if now.IsZero() {
		rows, err = s.db.QueryContext(ctx, s.q(`SELECT board,account,hidden_until,reason,actor,hidden_at FROM leaderboard_hidden WHERE board=? ORDER BY account`+col), board)
	} else {
		rows, err = s.db.QueryContext(ctx, s.q(`SELECT board,account,hidden_until,reason,actor,hidden_at FROM leaderboard_hidden WHERE board=? AND (hidden_until=0 OR hidden_until>?) ORDER BY account`+col), board, now.UTC().UnixNano())
	}
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: hidden: %w", err)
	}
	defer rows.Close()
	out := make([]selfhost.Hidden, 0)
	for rows.Next() {
		var h selfhost.Hidden
		var until, at int64
		if err := rows.Scan(&h.Board, &h.Account, &until, &h.Reason, &h.By, &at); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: hidden: %w", err)
		}
		if until != 0 {
			h.Until = time.Unix(0, until).UTC()
		}
		h.At = time.Unix(0, at).UTC()
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: hidden: %w", err)
	}
	return out, nil
}

// GetHidden returns the stored hiding of account on board, whether or not it has lapsed.
func (s *Store) GetHidden(ctx context.Context, board, account string) (selfhost.Hidden, bool, error) {
	var h selfhost.Hidden
	var until, at int64
	err := s.db.QueryRowContext(ctx, s.q(`SELECT board,account,hidden_until,reason,actor,hidden_at FROM leaderboard_hidden WHERE board=? AND account=?`), board, account).Scan(&h.Board, &h.Account, &until, &h.Reason, &h.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return selfhost.Hidden{}, false, nil
	}
	if err != nil {
		return selfhost.Hidden{}, false, fmt.Errorf("leaderboard sqlstore: get hidden: %w", err)
	}
	if until != 0 {
		h.Until = time.Unix(0, until).UTC()
	}
	h.At = time.Unix(0, at).UTC()
	return h, true, nil
}

// Resets returns the manual reset timestamps of board, ascending.
func (s *Store) Resets(ctx context.Context, board string) ([]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT reset_at FROM leaderboard_resets WHERE board=? ORDER BY reset_at`), board)
	if err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: resets: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var ns int64
		if err := rows.Scan(&ns); err != nil {
			return nil, fmt.Errorf("leaderboard sqlstore: resets: %w", err)
		}
		out = append(out, time.Unix(0, ns).UTC())
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leaderboard sqlstore: resets: %w", err)
	}
	return out, nil
}
