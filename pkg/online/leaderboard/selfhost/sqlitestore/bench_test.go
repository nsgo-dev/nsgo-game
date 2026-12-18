//go:build !js && !wasip1

package sqlitestore_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
)

const millionEntries = 1_000_000

var benchBoard = selfhost.Board{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime}

var sqliteMillion struct {
	once     sync.Once
	dir      string
	store    *sqlstore.Store
	accounts []string
	err      error
}

func openSQLiteMillion(b *testing.B) (*sqlstore.Store, []string) {
	b.Helper()
	sqliteMillion.once.Do(func() {
		dir, err := os.MkdirTemp("", "nsgo-leaderboard-sqlite-bench-*")
		if err != nil {
			sqliteMillion.err = err
			return
		}
		sqliteMillion.dir = dir
		ctx := context.Background()
		s, err := sqlitestore.Open(ctx, filepath.Join(dir, "bench.db"))
		if err != nil {
			sqliteMillion.err = err
			return
		}
		// Bulk-populate 1,000,000 rows in one transaction with the same PCG seed
		// used by selfhost/bench_test.go so the score distribution is comparable.
		tx, err := s.DB().BeginTx(ctx, nil)
		if err != nil {
			_ = s.Close()
			sqliteMillion.err = err
			return
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO leaderboard_records(board,period,account,score,achieved,subscore,metadata) VALUES ('high-score','all',?,?,?,0,'')`)
		if err != nil {
			_ = tx.Rollback()
			_ = s.Close()
			sqliteMillion.err = err
			return
		}
		rng := rand.New(rand.NewPCG(558, 1))
		baseNS := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC).UnixNano()
		accounts := make([]string, millionEntries)
		for i := range accounts {
			acct := fmt.Sprintf("acct-%07d", i)
			accounts[i] = acct
			if _, err := stmt.ExecContext(ctx, acct, rng.Int64N(10_000_000), baseNS+int64(i)); err != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				_ = s.Close()
				sqliteMillion.err = err
				return
			}
		}
		_ = stmt.Close()
		if err := tx.Commit(); err != nil {
			_ = s.Close()
			sqliteMillion.err = err
			return
		}
		if _, err := s.DB().ExecContext(ctx, `ANALYZE`); err != nil {
			_ = s.Close()
			sqliteMillion.err = err
			return
		}
		sqliteMillion.store = s
		sqliteMillion.accounts = accounts
	})
	if sqliteMillion.err != nil {
		b.Fatal(sqliteMillion.err)
	}
	return sqliteMillion.store, sqliteMillion.accounts
}

func BenchmarkSQLiteTop100OfAMillion(b *testing.B) {
	s, _ := openSQLiteMillion(b)
	ctx := context.Background()
	filter := selfhost.RankFilter{Now: time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		entries, total, err := s.Top(ctx, benchBoard, selfhost.AllTimePeriod, 0, 100, filter)
		if err != nil || len(entries) != 100 || total < millionEntries {
			b.Fatalf("Top = %d of %d, %v", len(entries), total, err)
		}
	}
	b.ReportMetric(float64(b.Elapsed()/time.Duration(b.N))/float64(time.Millisecond), "ms/op")
}

func BenchmarkSQLiteAroundMeInAMillion(b *testing.B) {
	s, accounts := openSQLiteMillion(b)
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(2, 2))
	filter := selfhost.RankFilter{Now: time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		acct := accounts[rng.IntN(len(accounts))]
		entries, _, err := s.Around(ctx, benchBoard, selfhost.AllTimePeriod, acct, 10, filter)
		if err != nil || len(entries) != 21 {
			b.Fatalf("Around(%s) = %d entries, %v", acct, len(entries), err)
		}
	}
	b.ReportMetric(float64(b.Elapsed()/time.Duration(b.N))/float64(time.Millisecond), "ms/op")
}

func BenchmarkSQLiteSubmitIntoAMillion(b *testing.B) {
	s, accounts := openSQLiteMillion(b)
	ctx := context.Background()
	rng := rand.New(rand.NewPCG(4, 4))
	now := time.Date(2026, 11, 25, 16, 0, 0, 0, time.UTC)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		acct := accounts[rng.IntN(len(accounts))]
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board:    benchBoard,
			Period:   selfhost.AllTimePeriod,
			Account:  acct,
			Score:    10_000_000 + rng.Int64N(1_000_000),
			Achieved: now,
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(b.Elapsed()/time.Duration(b.N))/float64(time.Millisecond), "ms/op")
}
