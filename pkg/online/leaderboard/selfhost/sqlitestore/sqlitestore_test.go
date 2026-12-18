package sqlitestore_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/storetest"
)

func TestSQLiteRankerContract(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker {
			s, err := sqlitestore.Open(context.Background(), ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		})
	})
	t.Run("wal-file", func(t *testing.T) {
		storetest.Run(t, func(t *testing.T) selfhost.Ranker {
			s, err := sqlitestore.Open(context.Background(), filepath.Join(t.TempDir(), "lb.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			return s
		})
	})
}

func TestConcurrentBestScore(t *testing.T) {
	ctx := context.Background()
	s, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Configure([]selfhost.Board{{Name: "scores", Order: selfhost.Descending}})
	var wg sync.WaitGroup
	for i := int64(1); i <= 32; i++ {
		wg.Add(1)
		go func(score int64) {
			defer wg.Done()
			if err := s.Save(ctx, selfhost.Record{Board: "scores", Period: "all", Account: "ada", Score: score, Achieved: time.Unix(score, 0)}); err != nil {
				t.Errorf("save: %v", err)
			}
		}(i)
	}
	wg.Wait()
	records, err := s.Records(ctx, "scores", "all")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].Score != 32 {
		t.Fatalf("records=%+v", records)
	}
}

func TestBestScoreKeepsTieAndRejectsWorseRetry(t *testing.T) {
	s, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Configure([]selfhost.Board{{Name: "scores", Order: selfhost.Descending}})
	first := selfhost.Record{Board: "scores", Period: "all", Account: "ada", Score: 10, Achieved: time.Unix(20, 0)}
	if err := s.Save(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), selfhost.Record{Board: "scores", Period: "all", Account: "ada", Score: 10, Achieved: time.Unix(10, 0)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), selfhost.Record{Board: "scores", Period: "all", Account: "ada", Score: 9, Achieved: time.Unix(1, 0)}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Records(context.Background(), "scores", "all")
	if err != nil || len(rows) != 1 || !rows[0].Achieved.Equal(first.Achieved) {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestSubscoreMetadataAndOperatorsPersist(t *testing.T) {
	ctx := context.Background()
	s, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Configure([]selfhost.Board{{Name: "best", Order: selfhost.Descending}, {Name: "rating", Order: selfhost.Descending, Operator: selfhost.OperatorSet, Validation: selfhost.SignedByServer}})
	save := func(r selfhost.Record) {
		t.Helper()
		if err := s.Save(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	save(selfhost.Record{Board: "best", Period: "all", Account: "ada", Score: 10, Subscore: 1, Metadata: json.RawMessage(`{"car":"red"}`), Achieved: time.Unix(1, 0)})
	save(selfhost.Record{Board: "best", Period: "all", Account: "ada", Score: 10, Subscore: 3, Metadata: json.RawMessage(`{"car":"blue"}`), Achieved: time.Unix(2, 0)})
	save(selfhost.Record{Board: "best", Period: "all", Account: "ada", Score: 10, Subscore: 2, Achieved: time.Unix(3, 0)})
	rows, err := s.Records(ctx, "best", "all")
	if err != nil || len(rows) != 1 || rows[0].Subscore != 3 || string(rows[0].Metadata) != `{"car":"blue"}` {
		t.Fatalf("best rows=%+v err=%v, want subscore 3 with its metadata", rows, err)
	}
	save(selfhost.Record{Board: "rating", Period: "all", Account: "ada", Score: 1500, Achieved: time.Unix(1, 0)})
	save(selfhost.Record{Board: "rating", Period: "all", Account: "ada", Score: 1400, Achieved: time.Unix(2, 0)})
	rows, err = s.Records(ctx, "rating", "all")
	if err != nil || len(rows) != 1 || rows[0].Score != 1400 || rows[0].Metadata != nil {
		t.Fatalf("set rows=%+v err=%v, want the lower score the service set", rows, err)
	}
}

func TestOpenMigratesVersion1Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lb.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{
		`CREATE TABLE leaderboard_schema (version INTEGER NOT NULL)`,
		`INSERT INTO leaderboard_schema(version) VALUES (1)`,
		`CREATE TABLE leaderboard_records (board TEXT NOT NULL, period TEXT NOT NULL, account TEXT NOT NULL, score BIGINT NOT NULL, achieved BIGINT NOT NULL, PRIMARY KEY(board,period,account))`,
		`INSERT INTO leaderboard_records VALUES ('scores','all','ada',7,5)`,
	} {
		if _, err := db.ExecContext(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.Records(ctx, "scores", "all")
	if err != nil || len(rows) != 1 || rows[0].Score != 7 || rows[0].Subscore != 0 || rows[0].Metadata != nil {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	var v int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM leaderboard_schema`).Scan(&v); err != nil || v != sqlstore.SchemaVersion {
		t.Fatalf("schema version = %d, %v; want %d", v, err, sqlstore.SchemaVersion)
	}
	if err := s.SaveReset(ctx, selfhost.BoardReset{Board: "scores", At: time.Unix(60, 0)}); err != nil {
		t.Fatalf("a migrated database has no resets table: %v", err)
	}
}

func TestOpenMigratesVersion2Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lb.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{
		`CREATE TABLE leaderboard_schema (version INTEGER NOT NULL)`,
		`INSERT INTO leaderboard_schema(version) VALUES (2)`,
		`CREATE TABLE leaderboard_records (board TEXT NOT NULL, period TEXT NOT NULL, account TEXT NOT NULL, score BIGINT NOT NULL, achieved BIGINT NOT NULL, subscore BIGINT NOT NULL DEFAULT 0, metadata TEXT NOT NULL DEFAULT '', PRIMARY KEY(board,period,account))`,
		`INSERT INTO leaderboard_records VALUES ('scores','all','ada',7,5,1,'')`,
	} {
		if _, err := db.ExecContext(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := selfhost.Hidden{Board: "scores", Account: "ada", At: time.Unix(10, 0).UTC()}
	if err := s.SaveHidden(ctx, h); err != nil {
		t.Fatal(err)
	}
	st, err := s.LoadAdmin(ctx)
	if err != nil || len(st.Hidden) != 1 || st.Hidden[0] != h {
		t.Fatalf("admin state after migrating = %+v, %v", st, err)
	}
	rows, err := s.Records(ctx, "scores", "all")
	if err != nil || len(rows) != 1 || rows[0].Subscore != 1 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
}

func TestOperatorChangesSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lb.db")
	checkOperatorChanges(t, func() *sqlstore.Store {
		s, err := sqlitestore.Open(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

// checkOperatorChanges deletes, hides and resets through one service on a store from open, closes the store, and checks that a service on a store open returns again finds every change. pgstore's tests run the same steps.
func checkOperatorChanges(t *testing.T, open func() *sqlstore.Store) {
	t.Helper()
	ctx := context.Background()
	cfg, err := selfhost.ParseConfig([]byte("version: 1\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\n  - name: weekly\n    order: descending\n    reset: weekly\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	newService := func(s *sqlstore.Store) *selfhost.Service {
		svc, err := selfhost.New(ctx, cfg, selfhost.Options{Store: s, Now: clock})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	first := open()
	svc := newService(first)
	for _, sub := range []selfhost.Submission{{Board: "high-score", Account: "ada", Score: 30}, {Board: "high-score", Account: "bob", Score: 20}, {Board: "high-score", Account: "cy", Score: 10}, {Board: "weekly", Account: "ada", Score: 5}} {
		if _, err := svc.Submit(ctx, sub); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.DeleteAccount(ctx, "high-score", selfhost.AllPeriods, "bob"); err != nil {
		t.Fatal(err)
	}
	until := now.Add(48 * time.Hour)
	if _, err := svc.Hide(ctx, selfhost.Hidden{Board: "high-score", Account: "cy", Until: until, Reason: "review", By: "op:ada"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	res, err := svc.ResetBoard(ctx, "weekly")
	if err != nil {
		t.Fatal(err)
	}
	cur := res.Current
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := open()
	defer second.Close()
	svc = newService(second)
	names := func(p selfhost.Page, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range p.Entries {
			out = append(out, e.Account)
		}
		return out
	}
	if got := names(svc.Top(ctx, "high-score", "", 0, 10)); !slices.Equal(got, []string{"ada"}) {
		t.Fatalf("top after a restart = %v, want bob deleted and cy hidden", got)
	}
	if got := names(svc.TopAs(ctx, "cy", "high-score", "", 0, 10)); !slices.Equal(got, []string{"ada", "cy"}) {
		t.Fatalf("cy's top after a restart = %v", got)
	}
	if got := svc.Boards(ctx)[1].Current; got.ID != cur.ID || !got.Start.Equal(cur.Start) || !got.End.Equal(cur.End) {
		t.Fatalf("weekly period after a restart = %+v, want %+v", got, cur)
	}
	if got := names(svc.Top(ctx, "weekly", "previous", 0, 10)); !slices.Equal(got, []string{"ada"}) {
		t.Fatalf("the period the reset ended = %v", got)
	}
	hidden, err := svc.HiddenAccounts(ctx, "high-score")
	if err != nil || len(hidden) != 1 || !hidden[0].Until.Equal(until) || hidden[0].Reason != "review" || hidden[0].By != "op:ada" {
		t.Fatalf("hidden after a restart = %+v, %v", hidden, err)
	}
}

func TestOpenMigratesVersion3Schema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lb.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{
		`CREATE TABLE leaderboard_schema (version INTEGER NOT NULL)`,
		`INSERT INTO leaderboard_schema(version) VALUES (3)`,
		`CREATE TABLE leaderboard_records (board TEXT NOT NULL, period TEXT NOT NULL, account TEXT NOT NULL, score BIGINT NOT NULL, achieved BIGINT NOT NULL, subscore BIGINT NOT NULL DEFAULT 0, metadata TEXT NOT NULL DEFAULT '', PRIMARY KEY(board,period,account))`,
		`CREATE INDEX leaderboard_order ON leaderboard_records(board,period,score,achieved,account)`,
		`CREATE TABLE leaderboard_hidden (board TEXT NOT NULL, account TEXT NOT NULL, hidden_until BIGINT NOT NULL, reason TEXT NOT NULL, actor TEXT NOT NULL, hidden_at BIGINT NOT NULL, PRIMARY KEY(board,account))`,
		`CREATE TABLE leaderboard_resets (board TEXT NOT NULL, reset_at BIGINT NOT NULL, PRIMARY KEY(board,reset_at))`,
		`INSERT INTO leaderboard_records VALUES ('scores','all','ada',42,5,2,'')`,
	} {
		if _, err := db.ExecContext(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	s, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v int
	if err := s.DB().QueryRowContext(ctx, `SELECT version FROM leaderboard_schema`).Scan(&v); err != nil || v != sqlstore.SchemaVersion {
		t.Fatalf("schema version = %d, %v; want %d", v, err, sqlstore.SchemaVersion)
	}
	for _, want := range []string{"leaderboard_rank_desc", "leaderboard_rank_asc"} {
		var name string
		if err := s.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name=?`, want).Scan(&name); err != nil {
			t.Fatalf("missing index %s after v3->v4 migration: %v", want, err)
		}
	}
	var legacy string
	if err := s.DB().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='leaderboard_order'`).Scan(&legacy); err == nil {
		t.Fatal("legacy index leaderboard_order was not dropped")
	}
	got, err := s.Rank(ctx, selfhost.Board{Name: "scores", Order: selfhost.Descending}, "all", "ada", selfhost.RankFilter{})
	if err != nil || got.Rank != 1 || got.Score != 42 || got.Subscore != 2 {
		t.Fatalf("Rank after v3->v4 migration = %+v, %v", got, err)
	}
}

func TestQueryPlansUseRankingIndexes(t *testing.T) {
	ctx := context.Background()
	s, err := sqlitestore.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	explain := func(query string, args ...any) string {
		t.Helper()
		rows, err := s.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			out += detail + "\n"
		}
		return out
	}
	topDesc := explain(`SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=? ORDER BY r.score DESC,r.subscore DESC,r.achieved ASC,r.account ASC LIMIT ? OFFSET ?`, "scores", "all", 100, 0)
	if !contains(topDesc, "leaderboard_rank_desc") || contains(topDesc, "TEMP B-TREE") {
		t.Fatalf("desc top plan does not use leaderboard_rank_desc without sort:\n%s", topDesc)
	}
	topAsc := explain(`SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=? ORDER BY r.score ASC,r.subscore DESC,r.achieved ASC,r.account ASC LIMIT ? OFFSET ?`, "race", "all", 100, 0)
	if !contains(topAsc, "leaderboard_rank_asc") || contains(topAsc, "TEMP B-TREE") {
		t.Fatalf("asc top plan does not use leaderboard_rank_asc without sort:\n%s", topAsc)
	}
	aroundBeforeDesc := explain(`SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=? AND r.score>? ORDER BY r.score ASC,r.subscore ASC,r.achieved DESC,r.account DESC LIMIT ?`, "scores", "all", 5000, 10)
	if !contains(aroundBeforeDesc, "leaderboard_rank_desc") || contains(aroundBeforeDesc, "TEMP B-TREE") {
		t.Fatalf("aroundBeforeDesc plan:\n%s", aroundBeforeDesc)
	}
	aroundAfterDesc := explain(`SELECT r.account,r.score,r.subscore,r.achieved,r.metadata FROM leaderboard_records r WHERE r.board=? AND r.period=? AND r.score<? ORDER BY r.score DESC,r.subscore DESC,r.achieved ASC,r.account ASC LIMIT ?`, "scores", "all", 5000, 10)
	if !contains(aroundAfterDesc, "leaderboard_rank_desc") || contains(aroundAfterDesc, "TEMP B-TREE") {
		t.Fatalf("aroundAfterDesc plan:\n%s", aroundAfterDesc)
	}
	countPlan := explain(`SELECT COUNT(*) FROM leaderboard_records WHERE board=? AND period=? AND score>?`, "scores", "all", 5000)
	if !contains(countPlan, "COVERING INDEX") {
		t.Fatalf("countPlan:\n%s", countPlan)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestTwoServicesShareSQLiteBoard(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "shared.db")
	cfg, err := selfhost.ParseConfig([]byte("version: 1\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\n  - name: weekly\n    order: descending\n    reset: weekly\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	s1, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := sqlitestore.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	svc1, err := selfhost.New(ctx, cfg, selfhost.Options{Store: s1, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	svc2, err := selfhost.New(ctx, cfg, selfhost.Options{Store: s2, Now: clock})
	if err != nil {
		t.Fatal(err)
	}

	// Score submitted on svc1 is immediately ranked by svc2 without restart.
	if _, err := svc1.Submit(ctx, selfhost.Submission{Board: "high-score", Account: "ada", Score: 300}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.Submit(ctx, selfhost.Submission{Board: "high-score", Account: "bob", Score: 200}); err != nil {
		t.Fatal(err)
	}
	// Worse score on svc2 does not overwrite ada's score from svc1.
	res, err := svc2.Submit(ctx, selfhost.Submission{Board: "high-score", Account: "ada", Score: 150})
	if err != nil || res.Improved || res.Entry.Score != 300 || res.Entry.Rank != 1 {
		t.Fatalf("worse submit on svc2 = %+v, %v", res, err)
	}
	page, err := svc2.Top(ctx, "high-score", "", 0, 10)
	if err != nil || page.Total != 2 || len(page.Entries) != 2 || page.Entries[0].Account != "ada" || page.Entries[1].Account != "bob" {
		t.Fatalf("svc2.Top = %+v, %v", page, err)
	}

	// Operator hide on svc1 takes effect immediately on svc2.
	if _, err := svc1.Hide(ctx, selfhost.Hidden{Board: "high-score", Account: "ada", Reason: "check"}); err != nil {
		t.Fatal(err)
	}
	page, err = svc2.Top(ctx, "high-score", "", 0, 10)
	if err != nil || page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].Account != "bob" || page.Entries[0].Rank != 1 {
		t.Fatalf("svc2.Top after svc1.Hide = %+v, %v", page, err)
	}

	// Operator manual reset on svc1 takes effect immediately on svc2.
	if _, err := svc1.Submit(ctx, selfhost.Submission{Board: "weekly", Account: "ada", Score: 50}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	resetRes, err := svc1.ResetBoard(ctx, "weekly")
	if err != nil {
		t.Fatal(err)
	}
	if got := svc2.Boards(ctx)[1].Current; got.ID != resetRes.Current.ID {
		t.Fatalf("svc2 current period after svc1.ResetBoard = %+v, want %+v", got, resetRes.Current)
	}
	prevPage, err := svc2.Top(ctx, "weekly", "previous", 0, 10)
	if err != nil || prevPage.Total != 1 || prevPage.Entries[0].Account != "ada" {
		t.Fatalf("svc2 previous period after svc1.ResetBoard = %+v, %v", prevPage, err)
	}

	// HiddenAccounts returns active hidden accounts in UTF-8 byte order ("09" < "B" < "a-b" < "ab").
	for _, acct := range []string{"ab", "a-b", "B", "09"} {
		if _, err := svc1.Hide(ctx, selfhost.Hidden{Board: "weekly", Account: acct, Reason: "sort"}); err != nil {
			t.Fatal(err)
		}
	}
	hidden, err := svc2.HiddenAccounts(ctx, "weekly")
	if err != nil {
		t.Fatal(err)
	}
	var hiddenNames []string
	for _, h := range hidden {
		hiddenNames = append(hiddenNames, h.Account)
	}
	if !slices.Equal(hiddenNames, []string{"09", "B", "a-b", "ab"}) {
		t.Fatalf("HiddenAccounts order = %v, want [09 B a-b ab]", hiddenNames)
	}
}
