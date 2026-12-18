// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks a selfhost.Ranker implementation against the contract
// the self-hosted leaderboard service relies on. A ranker's tests call Run with
// a function that opens an empty Ranker.
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

var epoch = time.Date(2026, 11, 24, 9, 30, 0, 0, time.UTC)

// Run runs the Ranker contract suite as subtests of t, each on a fresh empty
// ranker returned by open.
func Run(t *testing.T, open func(t *testing.T) selfhost.Ranker) {
	tests := []struct {
		name string
		f    func(*testing.T, selfhost.Ranker)
	}{
		{"Empty", testEmpty},
		{"BestScoreDescending", testBestScoreDescending},
		{"BestScoreAscending", testBestScoreAscending},
		{"TieBreakOrder", testTieBreakOrder},
		{"Operators", testOperators},
		{"TopPagination", testTopPagination},
		{"AroundWindow", testAroundWindow},
		{"FriendsAndRank", testFriendsAndRank},
		{"DropPeriod", testDropPeriod},
		{"ConcurrentBestScore", testConcurrentBestScore},
		{"ConcurrentIncrement", testConcurrentIncrement},
		{"ConcurrentReadsAndWrites", testConcurrentReadsAndWrites},
		{"HiddenVisibility", testHiddenVisibility},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.f(t, open(t))
		})
	}
}

func descBoard(name string) selfhost.Board {
	return selfhost.Board{Name: name, Order: selfhost.Descending, Reset: selfhost.AllTime}
}

func ascBoard(name string) selfhost.Board {
	return selfhost.Board{Name: name, Order: selfhost.Ascending, Reset: selfhost.AllTime}
}

func mustSubmit(t *testing.T, r selfhost.Ranker, sub selfhost.RankSubmission) selfhost.RankResult {
	t.Helper()
	res, err := r.Submit(context.Background(), sub)
	if err != nil {
		t.Fatalf("Submit(%s, %s, %d): %v", sub.Board.Name, sub.Account, sub.Score, err)
	}
	return res
}

func accountsOf(entries []selfhost.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Account
	}
	return out
}

func ranksOf(entries []selfhost.Entry) []int {
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.Rank
	}
	return out
}

func testEmpty(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("scores")
	f := selfhost.RankFilter{Now: epoch}

	entries, total, err := r.Top(ctx, b, "all", 0, 10, f)
	if err != nil || total != 0 || len(entries) != 0 {
		t.Fatalf("Top(empty) = %v, %d, %v", entries, total, err)
	}
	if got, err := r.Total(ctx, b, "all", f); err != nil || got != 0 {
		t.Fatalf("Total(empty) = %d, %v", got, err)
	}
	if _, err := r.Rank(ctx, b, "all", "ada", f); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("Rank(empty) = %v, want ErrNotRanked", err)
	}
	if _, _, err := r.Around(ctx, b, "all", "ada", 3, f); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("Around(empty) = %v, want ErrNotRanked", err)
	}
	entries, total, err = r.Friends(ctx, b, "all", []string{"ada", "bob"}, f)
	if err != nil || total != 0 || len(entries) != 0 {
		t.Fatalf("Friends(empty) = %v, %d, %v", entries, total, err)
	}
	if dropped, err := r.DropPeriod(ctx, "scores", "all"); err != nil || dropped != 0 {
		t.Fatalf("DropPeriod(empty) = %d, %v", dropped, err)
	}
}

func testBestScoreDescending(t *testing.T, r selfhost.Ranker) {
	b := descBoard("scores")
	res := mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 100, Subscore: 1,
		Metadata: json.RawMessage(`{"v":1}`), Achieved: epoch,
	})
	if !res.Improved || res.Total != 1 || res.Entry.Rank != 1 || res.Entry.Score != 100 || res.Entry.Subscore != 1 || string(res.Entry.Metadata) != `{"v":1}` {
		t.Fatalf("first submit = %+v", res)
	}

	// Worse score is ignored.
	res = mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 90, Subscore: 9,
		Metadata: json.RawMessage(`{"v":2}`), Achieved: epoch.Add(time.Second),
	})
	if res.Improved || res.Entry.Score != 100 || res.Entry.Subscore != 1 || string(res.Entry.Metadata) != `{"v":1}` || !res.Entry.Achieved.Equal(epoch) {
		t.Fatalf("worse submit = %+v", res)
	}

	// Equal score with equal subscore keeps the earlier achievement.
	res = mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 100, Subscore: 1,
		Metadata: json.RawMessage(`{"v":3}`), Achieved: epoch.Add(2 * time.Second),
	})
	if res.Improved || !res.Entry.Achieved.Equal(epoch) || string(res.Entry.Metadata) != `{"v":1}` {
		t.Fatalf("tie submit = %+v", res)
	}

	// Equal score with strictly higher subscore replaces score, subscore, metadata and achieved.
	t3 := epoch.Add(3 * time.Second)
	res = mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 100, Subscore: 5,
		Metadata: json.RawMessage(`{"v":4}`), Achieved: t3,
	})
	if !res.Improved || res.Entry.Subscore != 5 || string(res.Entry.Metadata) != `{"v":4}` || !res.Entry.Achieved.Equal(t3) {
		t.Fatalf("higher subscore submit = %+v", res)
	}

	// Equal score with lower subscore is ignored.
	res = mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 100, Subscore: 4, Achieved: epoch.Add(4 * time.Second),
	})
	if res.Improved || res.Entry.Subscore != 5 {
		t.Fatalf("lower subscore submit = %+v", res)
	}

	// Better score replaces everything, including clearing metadata when nil.
	t5 := epoch.Add(5 * time.Second)
	res = mustSubmit(t, r, selfhost.RankSubmission{
		Board: b, Period: "all", Account: "ada", Score: 250, Subscore: 0, Achieved: t5,
	})
	if !res.Improved || res.Entry.Score != 250 || res.Entry.Subscore != 0 || len(res.Entry.Metadata) != 0 || !res.Entry.Achieved.Equal(t5) {
		t.Fatalf("better submit = %+v", res)
	}
}

func testBestScoreAscending(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := ascBoard("race")
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "ada", Score: 500, Subscore: 1, Achieved: epoch})
	res := mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "ada", Score: 600, Subscore: 9, Achieved: epoch.Add(time.Second)})
	if res.Improved || res.Entry.Score != 500 {
		t.Fatalf("higher time on ascending board = %+v", res)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "ada", Score: 500, Subscore: 3, Achieved: epoch.Add(2 * time.Second)})
	if !res.Improved || res.Entry.Subscore != 3 {
		t.Fatalf("equal time with higher subscore = %+v", res)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "ada", Score: 420, Achieved: epoch.Add(3 * time.Second)})
	if !res.Improved || res.Entry.Score != 420 {
		t.Fatalf("lower time on ascending board = %+v", res)
	}
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "bob", Score: 410, Achieved: epoch.Add(4 * time.Second)})
	entries, total, err := r.Top(ctx, b, "all", 0, 10, selfhost.RankFilter{Now: epoch})
	if err != nil || total != 2 || !slices.Equal(accountsOf(entries), []string{"bob", "ada"}) {
		t.Fatalf("Top(asc) = %v, %d, %v", entries, total, err)
	}
}

func testTieBreakOrder(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		board selfhost.Board
		subs  []selfhost.RankSubmission
		want  []string
	}{
		{
			name:  "descending",
			board: descBoard("tie-desc"),
			subs: []selfhost.RankSubmission{
				// Score 200 beats 100.
				{Account: "z-top", Score: 200, Subscore: 0, Achieved: epoch.Add(10 * time.Second)},
				// Score 100, higher subscore 5 beats 2.
				{Account: "sub-hi", Score: 100, Subscore: 5, Achieved: epoch.Add(9 * time.Second)},
				// Score 100, subscore 2, earlier achieved wins.
				{Account: "early", Score: 100, Subscore: 2, Achieved: epoch.Add(1 * time.Second)},
				// Score 100, subscore 2, same achieved: UTF-8 byte order ("09" < "B" < "a-b" < "ab").
				{Account: "ab", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "a-b", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "B", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "09", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				// Lower score.
				{Account: "low", Score: 50, Subscore: 99, Achieved: epoch},
			},
			want: []string{"z-top", "sub-hi", "early", "09", "B", "a-b", "ab", "low"},
		},
		{
			name:  "ascending",
			board: ascBoard("tie-asc"),
			subs: []selfhost.RankSubmission{
				{Account: "fast", Score: 50, Subscore: 0, Achieved: epoch.Add(10 * time.Second)},
				{Account: "sub-hi", Score: 100, Subscore: 5, Achieved: epoch.Add(9 * time.Second)},
				{Account: "early", Score: 100, Subscore: 2, Achieved: epoch.Add(1 * time.Second)},
				{Account: "ab", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "a-b", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "B", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "09", Score: 100, Subscore: 2, Achieved: epoch.Add(2 * time.Second)},
				{Account: "slow", Score: 200, Subscore: 99, Achieved: epoch},
			},
			want: []string{"fast", "sub-hi", "early", "09", "B", "a-b", "ab", "slow"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, sub := range tc.subs {
				sub.Board = tc.board
				sub.Period = "all"
				mustSubmit(t, r, sub)
			}
			f := selfhost.RankFilter{Now: epoch}
			top, total, err := r.Top(ctx, tc.board, "all", 0, 20, f)
			if err != nil || total != len(tc.want) || !slices.Equal(accountsOf(top), tc.want) {
				t.Fatalf("Top = %v (total=%d, err=%v), want %v", accountsOf(top), total, err, tc.want)
			}
			for i, acct := range tc.want {
				got, err := r.Rank(ctx, tc.board, "all", acct, f)
				if err != nil || got.Rank != i+1 {
					t.Fatalf("Rank(%s) = %+v, %v; want rank %d", acct, got, err, i+1)
				}
				// Around every tied entry must match Top slice identically.
				around, atotal, err := r.Around(ctx, tc.board, "all", acct, 2, f)
				if err != nil || atotal != len(tc.want) {
					t.Fatalf("Around(%s) = %v, %d, %v", acct, accountsOf(around), atotal, err)
				}
				first := max(0, min(i-2, len(tc.want)-5))
				wantWin := tc.want[first : first+5]
				if !slices.Equal(accountsOf(around), wantWin) {
					t.Fatalf("Around(%s) = %v, want %v", acct, accountsOf(around), wantWin)
				}
				for j, e := range around {
					if e.Rank != first+j+1 {
						t.Fatalf("Around(%s)[%d].Rank = %d, want %d", acct, j, e.Rank, first+j+1)
					}
				}
			}
			friends, ftotal, err := r.Friends(ctx, tc.board, "all", tc.want, f)
			if err != nil || ftotal != len(tc.want) || !slices.Equal(accountsOf(friends), tc.want) {
				t.Fatalf("Friends = %v (total=%d, err=%v), want %v", accountsOf(friends), ftotal, err, tc.want)
			}
			for i, e := range friends {
				if e.Rank != i+1 {
					t.Fatalf("Friends[%d].Rank = %d, want %d", i, e.Rank, i+1)
				}
			}
		})
	}
}

func testOperators(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	setB := selfhost.Board{Name: "set-b", Order: selfhost.Descending, Operator: selfhost.OperatorSet}
	mustSubmit(t, r, selfhost.RankSubmission{Board: setB, Period: "all", Account: "ada", Score: 1500, Metadata: json.RawMessage(`{"tier":1}`), Achieved: epoch})
	res := mustSubmit(t, r, selfhost.RankSubmission{Board: setB, Period: "all", Account: "ada", Score: 1400, Achieved: epoch.Add(time.Second)})
	if !res.Improved || res.Entry.Score != 1400 || len(res.Entry.Metadata) != 0 {
		t.Fatalf("set lower score = %+v", res)
	}

	incB := selfhost.Board{Name: "inc-b", Order: selfhost.Descending, Operator: selfhost.OperatorIncrement}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: incB, Period: "all", Account: "fresh-inc", Score: -1, Achieved: epoch}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("inc negative on fresh = %v, want ErrScoreOutOfRange", err)
	}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: incB, Period: "all", Account: "fresh-inc", Score: selfhost.MaxSafeScore + 1, Achieved: epoch}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("inc >MaxSafeScore on fresh = %v, want ErrScoreOutOfRange", err)
	}
	if _, err := r.Rank(ctx, incB, "all", "fresh-inc", selfhost.RankFilter{}); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("fresh-inc should remain unranked after rejected submits, got err=%v", err)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: incB, Period: "all", Account: "ada", Score: 10, Achieved: epoch})
	if !res.Improved || res.Entry.Score != 10 {
		t.Fatalf("inc first = %+v", res)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: incB, Period: "all", Account: "ada", Score: 25, Achieved: epoch.Add(time.Second)})
	if !res.Improved || res.Entry.Score != 35 {
		t.Fatalf("inc second = %+v", res)
	}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: incB, Period: "all", Account: "ada", Score: selfhost.MaxSafeScore, Achieved: epoch.Add(2 * time.Second)}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("inc overflow = %v, want ErrScoreOutOfRange", err)
	}
	if got, err := r.Rank(ctx, incB, "all", "ada", selfhost.RankFilter{}); err != nil || got.Score != 35 {
		t.Fatalf("after inc overflow = %+v, %v", got, err)
	}

	decB := selfhost.Board{Name: "dec-b", Order: selfhost.Ascending, Operator: selfhost.OperatorDecrement}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: decB, Period: "all", Account: "fresh-dec", Score: -1, Achieved: epoch}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("dec negative on fresh = %v, want ErrScoreOutOfRange", err)
	}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: decB, Period: "all", Account: "fresh-dec", Score: selfhost.MaxSafeScore + 1, Achieved: epoch}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("dec >MaxSafeScore on fresh = %v, want ErrScoreOutOfRange", err)
	}
	if _, err := r.Rank(ctx, decB, "all", "fresh-dec", selfhost.RankFilter{}); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("fresh-dec should remain unranked after rejected submits, got err=%v", err)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: decB, Period: "all", Account: "ada", Score: 100, Achieved: epoch})
	if !res.Improved || res.Entry.Score != 100 {
		t.Fatalf("dec first = %+v", res)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: decB, Period: "all", Account: "ada", Score: 40, Achieved: epoch.Add(time.Second)})
	if !res.Improved || res.Entry.Score != 60 {
		t.Fatalf("dec second = %+v", res)
	}
	res = mustSubmit(t, r, selfhost.RankSubmission{Board: decB, Period: "all", Account: "ada", Score: 100, Achieved: epoch.Add(2 * time.Second)})
	if !res.Improved || res.Entry.Score != -40 {
		t.Fatalf("dec negative result = %+v", res)
	}
	if _, err := r.Submit(ctx, selfhost.RankSubmission{Board: decB, Period: "all", Account: "ada", Score: selfhost.MaxSafeScore, Achieved: epoch.Add(3 * time.Second)}); !errors.Is(err, selfhost.ErrScoreOutOfRange) {
		t.Fatalf("dec underflow = %v, want ErrScoreOutOfRange", err)
	}
	if got, err := r.Rank(ctx, decB, "all", "ada", selfhost.RankFilter{}); err != nil || got.Score != -40 {
		t.Fatalf("after dec underflow = %+v, %v", got, err)
	}
}

func testTopPagination(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("scores")
	for i := 1; i <= 10; i++ {
		mustSubmit(t, r, selfhost.RankSubmission{
			Board: b, Period: "2026-11-23", Account: fmt.Sprintf("p%02d", i), Score: int64(i * 10), Achieved: epoch,
		})
	}
	// Separate period and board must not leak.
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "2026-11-16", Account: "old", Score: 9999, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: descBoard("other"), Period: "2026-11-23", Account: "other", Score: 9999, Achieved: epoch})

	f := selfhost.RankFilter{Now: epoch}
	p1, total, err := r.Top(ctx, b, "2026-11-23", 0, 3, f)
	if err != nil || total != 10 || !slices.Equal(accountsOf(p1), []string{"p10", "p09", "p08"}) || !slices.Equal(ranksOf(p1), []int{1, 2, 3}) {
		t.Fatalf("page 1 = %v %v total=%d err=%v", accountsOf(p1), ranksOf(p1), total, err)
	}
	p2, total, err := r.Top(ctx, b, "2026-11-23", 3, 4, f)
	if err != nil || total != 10 || !slices.Equal(accountsOf(p2), []string{"p07", "p06", "p05", "p04"}) || !slices.Equal(ranksOf(p2), []int{4, 5, 6, 7}) {
		t.Fatalf("page 2 = %v %v total=%d err=%v", accountsOf(p2), ranksOf(p2), total, err)
	}
	p3, total, err := r.Top(ctx, b, "2026-11-23", 8, 5, f)
	if err != nil || total != 10 || !slices.Equal(accountsOf(p3), []string{"p02", "p01"}) || !slices.Equal(ranksOf(p3), []int{9, 10}) {
		t.Fatalf("page 3 = %v %v total=%d err=%v", accountsOf(p3), ranksOf(p3), total, err)
	}
	past, total, err := r.Top(ctx, b, "2026-11-23", 10, 5, f)
	if err != nil || total != 10 || len(past) != 0 {
		t.Fatalf("past end = %v total=%d err=%v", past, total, err)
	}
}

func testAroundWindow(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("scores")
	for i := 1; i <= 7; i++ {
		mustSubmit(t, r, selfhost.RankSubmission{
			Board: b, Period: "all", Account: fmt.Sprintf("p%d", i), Score: int64((8 - i) * 10), Achieved: epoch,
		})
	}
	f := selfhost.RankFilter{Now: epoch}

	// Middle: p4 (rank 4), radius 2 -> p2..p6 (ranks 2..6).
	got, total, err := r.Around(ctx, b, "all", "p4", 2, f)
	if err != nil || total != 7 || !slices.Equal(accountsOf(got), []string{"p2", "p3", "p4", "p5", "p6"}) || !slices.Equal(ranksOf(got), []int{2, 3, 4, 5, 6}) {
		t.Fatalf("Around(p4, 2) = %v %v total=%d err=%v", accountsOf(got), ranksOf(got), total, err)
	}
	// Top edge: p1 (rank 1), radius 2 -> p1..p5 (ranks 1..5).
	got, total, err = r.Around(ctx, b, "all", "p1", 2, f)
	if err != nil || total != 7 || !slices.Equal(accountsOf(got), []string{"p1", "p2", "p3", "p4", "p5"}) || !slices.Equal(ranksOf(got), []int{1, 2, 3, 4, 5}) {
		t.Fatalf("Around(p1, 2) = %v %v total=%d err=%v", accountsOf(got), ranksOf(got), total, err)
	}
	// Bottom edge: p7 (rank 7), radius 2 -> p3..p7 (ranks 3..7).
	got, total, err = r.Around(ctx, b, "all", "p7", 2, f)
	if err != nil || total != 7 || !slices.Equal(accountsOf(got), []string{"p3", "p4", "p5", "p6", "p7"}) || !slices.Equal(ranksOf(got), []int{3, 4, 5, 6, 7}) {
		t.Fatalf("Around(p7, 2) = %v %v total=%d err=%v", accountsOf(got), ranksOf(got), total, err)
	}
	// Radius 0 -> only p4.
	got, total, err = r.Around(ctx, b, "all", "p4", 0, f)
	if err != nil || total != 7 || !slices.Equal(accountsOf(got), []string{"p4"}) || !slices.Equal(ranksOf(got), []int{4}) {
		t.Fatalf("Around(p4, 0) = %v %v total=%d err=%v", accountsOf(got), ranksOf(got), total, err)
	}
	// Negative radius -> empty window with valid total.
	got, total, err = r.Around(ctx, b, "all", "p4", -1, f)
	if err != nil || total != 7 || len(got) != 0 {
		t.Fatalf("Around(p4, -1) = %v total=%d err=%v", got, total, err)
	}
	// Radius larger than board -> whole board.
	got, total, err = r.Around(ctx, b, "all", "p4", 20, f)
	if err != nil || total != 7 || len(got) != 7 {
		t.Fatalf("Around(p4, 20) = %d total=%d err=%v", len(got), total, err)
	}
	// Unranked account.
	if _, _, err := r.Around(ctx, b, "all", "missing", 2, f); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("Around(missing) = %v, want ErrNotRanked", err)
	}
}

func testFriendsAndRank(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("scores")
	// Mix distinct scores and ties so Friends tests both score ranges and equal-score intervals.
	entries := []selfhost.RankSubmission{
		{Board: b, Period: "all", Account: "a1", Score: 500, Achieved: epoch},
		{Board: b, Period: "all", Account: "a2", Score: 400, Subscore: 2, Achieved: epoch},
		{Board: b, Period: "all", Account: "a3", Score: 400, Subscore: 1, Achieved: epoch},
		{Board: b, Period: "all", Account: "a4", Score: 400, Subscore: 1, Achieved: epoch.Add(time.Second)},
		{Board: b, Period: "all", Account: "a5", Score: 300, Achieved: epoch},
		{Board: b, Period: "all", Account: "a6", Score: 200, Achieved: epoch},
		{Board: b, Period: "all", Account: "a7", Score: 100, Achieved: epoch},
	}
	for _, s := range entries {
		mustSubmit(t, r, s)
	}
	f := selfhost.RankFilter{Now: epoch}
	got, total, err := r.Friends(ctx, b, "all", []string{"a7", "a4", "missing", "a2", "a4", "a3"}, f)
	if err != nil || total != 7 {
		t.Fatalf("Friends = %v total=%d err=%v", got, total, err)
	}
	if !slices.Equal(accountsOf(got), []string{"a2", "a3", "a4", "a7"}) || !slices.Equal(ranksOf(got), []int{2, 3, 4, 7}) {
		t.Fatalf("Friends = %v ranks=%v, want [a2 a3 a4 a7] [2 3 4 7]", accountsOf(got), ranksOf(got))
	}
	empty, total, err := r.Friends(ctx, b, "all", nil, f)
	if err != nil || total != 7 || len(empty) != 0 {
		t.Fatalf("Friends(nil) = %v total=%d err=%v", empty, total, err)
	}
}

func testDropPeriod(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("weekly")
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "2026-11-16", Account: "ada", Score: 10, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "2026-11-16", Account: "bob", Score: 20, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "2026-11-23", Account: "ada", Score: 30, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: descBoard("other"), Period: "2026-11-16", Account: "ada", Score: 40, Achieved: epoch})

	dropped, err := r.DropPeriod(ctx, "weekly", "2026-11-16")
	if err != nil || dropped != 2 {
		t.Fatalf("DropPeriod = %d, %v; want 2", dropped, err)
	}
	if dropped, err := r.DropPeriod(ctx, "weekly", "2026-11-16"); err != nil || dropped != 0 {
		t.Fatalf("DropPeriod(again) = %d, %v; want 0", dropped, err)
	}
	f := selfhost.RankFilter{Now: epoch}
	if n, err := r.Total(ctx, b, "2026-11-16", f); err != nil || n != 0 {
		t.Fatalf("dropped period total = %d, %v", n, err)
	}
	if n, err := r.Total(ctx, b, "2026-11-23", f); err != nil || n != 1 {
		t.Fatalf("kept period total = %d, %v", n, err)
	}
	if n, err := r.Total(ctx, descBoard("other"), "2026-11-16", f); err != nil || n != 1 {
		t.Fatalf("other board total = %d, %v", n, err)
	}
}

func testConcurrentBestScore(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		board selfhost.Board
		want  int64
	}{
		{"descending", descBoard("conc-desc"), 32},
		{"ascending", ascBoard("conc-asc"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wg sync.WaitGroup
			for score := int64(1); score <= 32; score++ {
				wg.Add(1)
				go func(sc int64) {
					defer wg.Done()
					if _, err := r.Submit(ctx, selfhost.RankSubmission{
						Board: tc.board, Period: "all", Account: "ada", Score: sc, Achieved: epoch.Add(time.Duration(sc) * time.Millisecond),
					}); err != nil {
						t.Errorf("Submit(%d): %v", sc, err)
					}
				}(score)
			}
			wg.Wait()
			got, err := r.Rank(ctx, tc.board, "all", "ada", selfhost.RankFilter{})
			if err != nil || got.Score != tc.want || got.Rank != 1 {
				t.Fatalf("after concurrent submits = %+v, %v; want score %d", got, err, tc.want)
			}
		})
	}
}

func testConcurrentIncrement(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := selfhost.Board{Name: "conc-inc", Order: selfhost.Descending, Operator: selfhost.OperatorIncrement}
	const workers = 32
	const delta = 7
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := r.Submit(ctx, selfhost.RankSubmission{
				Board: b, Period: "all", Account: "ada", Score: delta, Achieved: epoch.Add(time.Duration(i) * time.Millisecond),
			}); err != nil {
				t.Errorf("Submit(%d): %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	got, err := r.Rank(ctx, b, "all", "ada", selfhost.RankFilter{})
	if err != nil || got.Score != workers*delta {
		t.Fatalf("after concurrent increments = %+v, %v; want %d", got, err, workers*delta)
	}
}

func testConcurrentReadsAndWrites(t *testing.T, r selfhost.Ranker) {
	ctx := context.Background()
	b := descBoard("conc-rw")
	accounts := []string{"p1", "p2", "p3", "p4", "p5", "p6"}
	for i, a := range accounts {
		mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: a, Score: int64((i + 1) * 10), Achieved: epoch})
	}

	var wg sync.WaitGroup
	// Writers continuously improve scores across accounts.
	for wi, acct := range accounts[:4] {
		wg.Add(1)
		go func(wi int, acct string) {
			defer wg.Done()
			for step := int64(1); step <= 20; step++ {
				if _, err := r.Submit(ctx, selfhost.RankSubmission{
					Board: b, Period: "all", Account: acct, Score: 100 + step*10 + int64(wi), Achieved: epoch.Add(time.Duration(step) * time.Millisecond),
				}); err != nil {
					t.Errorf("Submit(%s, %d): %v", acct, step, err)
					return
				}
			}
		}(wi, acct)
	}
	// Readers hammer Around, Top, Friends and Total concurrently and check snapshot invariants.
	f := selfhost.RankFilter{Now: epoch}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for step := range 20 {
				target := accounts[step%len(accounts)]
				around, total, err := r.Around(ctx, b, "all", target, 2, f)
				if err != nil {
					t.Errorf("Around(%s): %v", target, err)
					return
				}
				if total < len(around) || len(around) == 0 {
					t.Errorf("Around(%s) invalid total=%d len=%d", target, total, len(around))
					return
				}
				seen := make(map[string]bool, len(around))
				for i, e := range around {
					if e.Rank < 1 || e.Rank > total {
						t.Errorf("Around(%s)[%d].Rank=%d out of [1,%d]", target, i, e.Rank, total)
						return
					}
					if i > 0 && e.Rank != around[i-1].Rank+1 {
						t.Errorf("Around(%s) non-consecutive ranks %v", target, ranksOf(around))
						return
					}
					if seen[e.Account] {
						t.Errorf("Around(%s) returned duplicate account %q in %+v", target, e.Account, around)
						return
					}
					seen[e.Account] = true
				}
				top, topTotal, err := r.Top(ctx, b, "all", 0, 5, f)
				if err != nil {
					t.Errorf("Top: %v", err)
					return
				}
				if topTotal < len(top) {
					t.Errorf("Top invalid total=%d len=%d", topTotal, len(top))
					return
				}
				friends, fTotal, err := r.Friends(ctx, b, "all", accounts, f)
				if err != nil {
					t.Errorf("Friends: %v", err)
					return
				}
				if fTotal < len(friends) {
					t.Errorf("Friends invalid total=%d len=%d", fTotal, len(friends))
					return
				}
				for i, e := range friends {
					if e.Rank < 1 || e.Rank > fTotal || (i > 0 && e.Rank <= friends[i-1].Rank) {
						t.Errorf("Friends invalid ranks %v (total=%d)", ranksOf(friends), fTotal)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

type hiddenStore interface {
	SaveHidden(ctx context.Context, h selfhost.Hidden) error
	DeleteHidden(ctx context.Context, board, account string) error
}

func testHiddenVisibility(t *testing.T, r selfhost.Ranker) {
	hs, ok := r.(hiddenStore)
	if !ok {
		t.Skip("ranker does not store hidden accounts")
	}
	ctx := context.Background()
	b := descBoard("scores")
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "ada", Score: 300, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "bob", Score: 200, Achieved: epoch})
	mustSubmit(t, r, selfhost.RankSubmission{Board: b, Period: "all", Account: "cy", Score: 100, Achieved: epoch})

	until := epoch.Add(time.Hour)
	if err := hs.SaveHidden(ctx, selfhost.Hidden{Board: "scores", Account: "bob", Until: until, At: epoch}); err != nil {
		t.Fatal(err)
	}

	// Another player (cy) does not see bob; cy closes up to rank 2.
	fCy := selfhost.RankFilter{Viewer: "cy", Now: epoch}
	top, total, err := r.Top(ctx, b, "all", 0, 10, fCy)
	if err != nil || total != 2 || !slices.Equal(accountsOf(top), []string{"ada", "cy"}) || !slices.Equal(ranksOf(top), []int{1, 2}) {
		t.Fatalf("Top(cy) = %v %v total=%d err=%v", accountsOf(top), ranksOf(top), total, err)
	}
	if _, err := r.Rank(ctx, b, "all", "bob", fCy); !errors.Is(err, selfhost.ErrNotRanked) {
		t.Fatalf("Rank(bob as cy) = %v, want ErrNotRanked", err)
	}
	aroundCy, total, err := r.Around(ctx, b, "all", "cy", 1, fCy)
	if err != nil || total != 2 || !slices.Equal(accountsOf(aroundCy), []string{"ada", "cy"}) || !slices.Equal(ranksOf(aroundCy), []int{1, 2}) {
		t.Fatalf("Around(cy) = %v %v total=%d err=%v", accountsOf(aroundCy), ranksOf(aroundCy), total, err)
	}
	friendsCy, total, err := r.Friends(ctx, b, "all", []string{"ada", "bob", "cy"}, fCy)
	if err != nil || total != 2 || !slices.Equal(accountsOf(friendsCy), []string{"ada", "cy"}) || !slices.Equal(ranksOf(friendsCy), []int{1, 2}) {
		t.Fatalf("Friends(cy) = %v %v total=%d err=%v", accountsOf(friendsCy), ranksOf(friendsCy), total, err)
	}

	// Hidden player (bob) still sees himself at rank 2 among all 3.
	fBob := selfhost.RankFilter{Viewer: "bob", Now: epoch}
	topBob, total, err := r.Top(ctx, b, "all", 0, 10, fBob)
	if err != nil || total != 3 || !slices.Equal(accountsOf(topBob), []string{"ada", "bob", "cy"}) || !slices.Equal(ranksOf(topBob), []int{1, 2, 3}) {
		t.Fatalf("Top(bob) = %v %v total=%d err=%v", accountsOf(topBob), ranksOf(topBob), total, err)
	}
	aroundBob, total, err := r.Around(ctx, b, "all", "bob", 1, fBob)
	if err != nil || total != 3 || !slices.Equal(accountsOf(aroundBob), []string{"ada", "bob", "cy"}) {
		t.Fatalf("Around(bob) = %v total=%d err=%v", accountsOf(aroundBob), total, err)
	}

	// Operator view (IncludeHidden) sees everyone.
	fAll := selfhost.RankFilter{IncludeHidden: true, Now: epoch}
	if n, err := r.Total(ctx, b, "all", fAll); err != nil || n != 3 {
		t.Fatalf("Total(all) = %d, %v", n, err)
	}

	// After Until expires, cy sees bob again.
	fAfter := selfhost.RankFilter{Viewer: "cy", Now: until}
	topAfter, total, err := r.Top(ctx, b, "all", 0, 10, fAfter)
	if err != nil || total != 3 || !slices.Equal(accountsOf(topAfter), []string{"ada", "bob", "cy"}) {
		t.Fatalf("Top(after until) = %v total=%d err=%v", accountsOf(topAfter), total, err)
	}

	// Permanent hide removed by DeleteHidden.
	if err := hs.SaveHidden(ctx, selfhost.Hidden{Board: "scores", Account: "bob", At: epoch}); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Total(ctx, b, "all", fAfter); err != nil || n != 2 {
		t.Fatalf("Total(permanent hide) = %d, %v", n, err)
	}
	if err := hs.DeleteHidden(ctx, "scores", "bob"); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Total(ctx, b, "all", fAfter); err != nil || n != 3 {
		t.Fatalf("Total(after unhide) = %d, %v", n, err)
	}
}
