//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
)

const millionEntries = 1_000_000

var benchBoard = selfhost.Board{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime}

var pgMillion struct {
	once     sync.Once
	store    *sqlstore.Store
	accounts []string
	skip     bool
	err      error
}

func openPostgresMillion(b *testing.B) (*sqlstore.Store, []string) {
	b.Helper()
	pgMillion.once.Do(func() {
		dsn := os.Getenv(dsnEnv)
		if dsn == "" {
			pgMillion.skip = true
			return
		}
		ctx := context.Background()
		admin, err := pgstore.Open(ctx, dsn)
		if err != nil {
			pgMillion.err = err
			return
		}
		defer admin.Close()

		var rb [6]byte
		_, _ = crand.Read(rb[:])
		schema := "leaderboard_bench_" + hex.EncodeToString(rb[:])
		if _, err := admin.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
			pgMillion.err = err
			return
		}
		u, err := url.Parse(dsn)
		if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
			pgMillion.err = fmt.Errorf("%s must be a postgres:// URL", dsnEnv)
			return
		}
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()

		s, err := pgstore.Open(ctx, u.String())
		if err != nil {
			pgMillion.err = err
			return
		}
		baseNS := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC).UnixNano()
		if _, err := s.DB().ExecContext(ctx, `
			INSERT INTO leaderboard_records(board, period, account, score, achieved, subscore, metadata)
			SELECT
				'high-score',
				'all',
				'acct-' || lpad(i::text, 7, '0'),
				((i::bigint * 2654435761) % 10000000),
				$1 + i,
				0,
				''
			FROM generate_series(0, $2 - 1) AS i`, baseNS, millionEntries); err != nil {
			_ = s.Close()
			pgMillion.err = err
			return
		}
		if _, err := s.DB().ExecContext(ctx, `ANALYZE leaderboard_records`); err != nil {
			_ = s.Close()
			pgMillion.err = err
			return
		}
		accounts := make([]string, millionEntries)
		for i := range accounts {
			accounts[i] = fmt.Sprintf("acct-%07d", i)
		}
		pgMillion.store = s
		pgMillion.accounts = accounts
	})
	if pgMillion.skip {
		b.Skipf("set %s to a Postgres URL to run Postgres benchmarks", dsnEnv)
	}
	if pgMillion.err != nil {
		b.Fatal(pgMillion.err)
	}
	return pgMillion.store, pgMillion.accounts
}

func BenchmarkPostgresTop100OfAMillion(b *testing.B) {
	s, _ := openPostgresMillion(b)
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

func BenchmarkPostgresAroundMeInAMillion(b *testing.B) {
	s, accounts := openPostgresMillion(b)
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

func BenchmarkPostgresSubmitIntoAMillion(b *testing.B) {
	s, accounts := openPostgresMillion(b)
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
