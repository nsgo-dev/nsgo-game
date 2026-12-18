//go:build !js && !wasip1

package pgstore_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/storetest"
)

// dsnEnv names the environment variable holding a Postgres URL the tests may create and drop schemas in. Without it the Postgres tests skip.
const dsnEnv = "LEADERBOARD_POSTGRES_DSN"

// schemaDSN creates a schema in the test database, drops it when the test ends, and returns a DSN whose search_path is that schema.
func schemaDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv(dsnEnv)
	if dsn == "" {
		t.Skipf("set %s to a Postgres URL to run the Postgres store tests", dsnEnv)
	}
	ctx := context.Background()
	admin, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "leaderboard_test_" + hex.EncodeToString(b[:])
	if _, err := admin.DB().ExecContext(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.DB().ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`) })
	u, err := url.Parse(dsn)
	if err != nil || !strings.HasPrefix(u.Scheme, "postgres") {
		t.Fatalf("%s must be a postgres:// URL", dsnEnv)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func TestPostgresRankerContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) selfhost.Ranker {
		dsn := schemaDSN(t)
		s, err := pgstore.Open(context.Background(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

const workerDSNEnv = "LEADERBOARD_TEST_WORKER_DSN"
const workerIDEnv = "LEADERBOARD_TEST_WORKER_ID"

// TestTwoProcessWorker is the subprocess entry point for TestTwoProcessesShareBoardWithoutLosingBestScore.
func TestTwoProcessWorker(t *testing.T) {
	dsn := os.Getenv(workerDSNEnv)
	if dsn == "" {
		return
	}
	id, err := strconv.Atoi(os.Getenv(workerIDEnv))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	descB := selfhost.Board{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime}
	ascB := selfhost.Board{Name: "race", Order: selfhost.Ascending, Reset: selfhost.AllTime}
	incB := selfhost.Board{Name: "points", Order: selfhost.Descending, Operator: selfhost.OperatorIncrement, Reset: selfhost.AllTime}
	base := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC)

	// Submit interleaved scores in both ascending and descending sequences so
	// worse scores arrive after better ones from the peer process.
	for i := 1; i <= 100; i++ {
		sc := int64(i*2 - id) // worker 1: odd 1..199, worker 2: even 0..198
		if sc < 1 {
			sc = 200
		}
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board: descB, Period: selfhost.AllTimePeriod, Account: "ada", Score: sc, Achieved: base.Add(time.Duration(i) * time.Millisecond),
		}); err != nil {
			t.Fatalf("worker %d desc submit %d: %v", id, sc, err)
		}
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board: ascB, Period: selfhost.AllTimePeriod, Account: "ada", Score: sc, Achieved: base.Add(time.Duration(i) * time.Millisecond),
		}); err != nil {
			t.Fatalf("worker %d asc submit %d: %v", id, sc, err)
		}
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board: incB, Period: selfhost.AllTimePeriod, Account: "ada", Score: 3, Achieved: base.Add(time.Duration(i) * time.Millisecond),
		}); err != nil {
			t.Fatalf("worker %d inc submit %d: %v", id, i, err)
		}
	}
	// Follow up with deliberately worse scores from both processes.
	for _, worse := range []int64{50, 10, 1} {
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board: descB, Period: selfhost.AllTimePeriod, Account: "ada", Score: worse, Achieved: base.Add(time.Second),
		}); err != nil {
			t.Fatalf("worker %d worse desc: %v", id, err)
		}
	}
	for _, worse := range []int64{500, 1000} {
		if _, err := s.Submit(ctx, selfhost.RankSubmission{
			Board: ascB, Period: selfhost.AllTimePeriod, Account: "ada", Score: worse, Achieved: base.Add(time.Second),
		}); err != nil {
			t.Fatalf("worker %d worse asc: %v", id, err)
		}
	}
}

func TestTwoProcessesShareBoardWithoutLosingBestScore(t *testing.T) {
	dsn := schemaDSN(t)
	ctx := context.Background()

	// Ensure schema is migrated before spawning both OS processes concurrently.
	initStore, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	_ = initStore.Close()

	cmds := make([]*exec.Cmd, 2)
	for i := range cmds {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTwoProcessWorker$")
		cmd.Env = append(os.Environ(),
			workerDSNEnv+"="+dsn,
			fmt.Sprintf("%s=%d", workerIDEnv, i),
		)
		cmds[i] = cmd
	}
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, len(cmds))
	for _, cmd := range cmds {
		go func(c *exec.Cmd) {
			out, err := c.CombinedOutput()
			done <- result{out: out, err: err}
		}(cmd)
	}
	for range cmds {
		res := <-done
		if res.err != nil {
			t.Fatalf("worker failed: %v\n%s", res.err, res.out)
		}
	}

	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	descB := selfhost.Board{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime}
	ascB := selfhost.Board{Name: "race", Order: selfhost.Ascending, Reset: selfhost.AllTime}
	incB := selfhost.Board{Name: "points", Order: selfhost.Descending, Operator: selfhost.OperatorIncrement, Reset: selfhost.AllTime}

	if got, err := s.Rank(ctx, descB, selfhost.AllTimePeriod, "ada", selfhost.RankFilter{}); err != nil || got.Score != 200 {
		t.Fatalf("desc best after two processes = %+v, %v; want 200", got, err)
	}
	if got, err := s.Rank(ctx, ascB, selfhost.AllTimePeriod, "ada", selfhost.RankFilter{}); err != nil || got.Score != 1 {
		t.Fatalf("asc best after two processes = %+v, %v; want 1", got, err)
	}
	if got, err := s.Rank(ctx, incB, selfhost.AllTimePeriod, "ada", selfhost.RankFilter{}); err != nil || got.Score != 600 {
		t.Fatalf("inc sum after two processes = %+v, %v; want 600", got, err)
	}

	// Verify two independent Service instances see each other's scores, hides, deletes and resets immediately without restart.
	cfg, err := selfhost.ParseConfig([]byte("version: 1\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\n  - name: weekly\n    order: descending\n    reset: weekly\n"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 25, 15, 30, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	s2, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	svc1, err := selfhost.New(ctx, cfg, selfhost.Options{Store: s, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	svc2, err := selfhost.New(ctx, cfg, selfhost.Options{Store: s2, Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc1.Submit(ctx, selfhost.Submission{Board: "high-score", Account: "bob", Score: 150}); err != nil {
		t.Fatal(err)
	}
	page, err := svc2.Top(ctx, "high-score", "", 0, 10)
	if err != nil || page.Total != 2 || page.Entries[0].Account != "ada" || page.Entries[1].Account != "bob" {
		t.Fatalf("svc2.Top = %+v, %v", page, err)
	}
	if _, err := svc1.Hide(ctx, selfhost.Hidden{Board: "high-score", Account: "ada", Reason: "review"}); err != nil {
		t.Fatal(err)
	}
	page, err = svc2.Top(ctx, "high-score", "", 0, 10)
	if err != nil || page.Total != 1 || page.Entries[0].Account != "bob" || page.Entries[0].Rank != 1 {
		t.Fatalf("svc2.Top after hide = %+v, %v", page, err)
	}
	if _, err := svc1.Submit(ctx, selfhost.Submission{Board: "weekly", Account: "ada", Score: 77}); err != nil {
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

func TestOperatorChangesSurviveARestart(t *testing.T) {
	dsn := schemaDSN(t)
	checkOperatorChanges(t, func() *sqlstore.Store {
		s, err := pgstore.Open(context.Background(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestDeleteAccountAndHiddenInPostgres(t *testing.T) {
	dsn := schemaDSN(t)
	ctx := context.Background()
	s, err := pgstore.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	for _, p := range []string{"2026-11-16", "2026-11-23"} {
		for _, a := range []string{"ada", "bob"} {
			if err := s.Save(ctx, selfhost.Record{Board: "weekly", Period: p, Account: a, Score: 1, Achieved: at}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.DeleteAccount(ctx, "weekly", "2026-11-23", "ada"); err != nil {
		t.Fatal(err)
	}
	if rows, err := s.Records(ctx, "weekly", "2026-11-16"); err != nil || len(rows) != 2 {
		t.Fatalf("another period lost a record: %+v, %v", rows, err)
	}
	if err := s.DeleteAccount(ctx, "weekly", "", "bob"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"2026-11-16", "2026-11-23"} {
		rows, err := s.Records(ctx, "weekly", p)
		var names []string
		for _, r := range rows {
			names = append(names, r.Account)
		}
		want := []string{"ada"}
		if p == "2026-11-23" {
			want = nil
		}
		if err != nil || !slices.Equal(names, want) {
			t.Fatalf("%s after deleting = %v, %v; want %v", p, names, err, want)
		}
	}
	h := selfhost.Hidden{Board: "weekly", Account: "ada", Reason: "first", At: at}
	if err := s.SaveHidden(ctx, h); err != nil {
		t.Fatal(err)
	}
	h.Reason, h.Until = "second", at.Add(time.Hour)
	if err := s.SaveHidden(ctx, h); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.SaveReset(ctx, selfhost.BoardReset{Board: "weekly", At: at}); err != nil {
			t.Fatal(err)
		}
	}
	st, err := s.LoadAdmin(ctx)
	if err != nil || len(st.Hidden) != 1 || st.Hidden[0].Reason != "second" || !st.Hidden[0].Until.Equal(h.Until) || len(st.Resets) != 1 {
		t.Fatalf("admin state = %+v, %v", st, err)
	}
	if err := s.DeleteHidden(ctx, "weekly", "ada"); err != nil {
		t.Fatal(err)
	}
	if st, err := s.LoadAdmin(ctx); err != nil || len(st.Hidden) != 0 {
		t.Fatalf("admin state after unhiding = %+v, %v", st, err)
	}
}

// checkOperatorChanges deletes, hides and resets through one service on a store from open, closes the store, and checks that a service on a store open returns again finds every change. sqlitestore's tests run the same steps.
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
