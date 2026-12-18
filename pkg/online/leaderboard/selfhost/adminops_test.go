package selfhost_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

// stores returns a function per store kind that opens the same store again, as a restarted service does.
func stores(t *testing.T) map[string]func() selfhost.Store {
	mem := selfhost.NewMemoryStore()
	dir := t.TempDir()
	return map[string]func() selfhost.Store{
		"memory": func() selfhost.Store { return mem },
		"file":   func() selfhost.Store { return openFileStore(t, dir) },
	}
}

// ranked renders a page as "rank.account" in rank order, followed by "of" and the page's total.
func ranked(t testing.TB, p selfhost.Page, err error) string {
	t.Helper()
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	var b strings.Builder
	for _, e := range p.Entries {
		fmt.Fprintf(&b, "%d.%s ", e.Rank, e.Account)
	}
	fmt.Fprintf(&b, "of %d", p.Total)
	return b.String()
}

func TestDeleteAccountClosesRanksAndSurvivesARestart(t *testing.T) {
	ctx := context.Background()
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := &clock{t0}
			svc := newService(t, open(), c)
			for i, a := range []string{"ada", "bob", "cy"} {
				submit(t, svc, "high-score", a, int64(30-10*i))
			}
			submit(t, svc, "weekly", "bob", 7)
			c.advance(7 * 24 * time.Hour)
			submit(t, svc, "weekly", "bob", 9)
			submit(t, svc, "weekly", "ada", 8)

			d, err := svc.DeleteAccount(ctx, "high-score", "current", "bob")
			if err != nil || !slices.Equal(d.Periods(), []string{selfhost.AllTimePeriod}) || d.Entries[0].Score != 20 || d.Entries[0].Account != "bob" || !d.Entries[0].Achieved.Equal(t0) || d.Hidden != nil {
				t.Fatalf("delete from high-score = %+v, %v", d, err)
			}
			check := func(svc *selfhost.Service) {
				t.Helper()
				p, err := svc.Top(ctx, "high-score", "", 0, 10)
				if got := ranked(t, p, err); got != "1.ada 2.cy of 2" {
					t.Fatalf("top after delete = %q", got)
				}
				p, err = svc.Around(ctx, "high-score", "", "cy", 1)
				if got := ranked(t, p, err); got != "1.ada 2.cy of 2" {
					t.Fatalf("around after delete = %q", got)
				}
				if _, err := svc.Rank(ctx, "high-score", "", "bob"); !errors.Is(err, selfhost.ErrNotRanked) {
					t.Fatalf("rank of a deleted entry = %v", err)
				}
			}
			check(svc)

			d, err = svc.DeleteAccount(ctx, "weekly", selfhost.AllPeriods, "bob")
			if err != nil || !slices.Equal(d.Periods(), []string{"2026-11-30", "2026-11-23"}) || d.Entries[0].Score != 9 || d.Entries[1].Score != 7 {
				t.Fatalf("delete from every weekly period = %+v, %v", d, err)
			}
			// Erasing is idempotent: nothing left to remove is not an error.
			if d, err := svc.DeleteAccount(ctx, "weekly", selfhost.AllPeriods, "bob"); err != nil || len(d.Entries) != 0 {
				t.Fatalf("deleting again = %+v, %v", d, err)
			}
			if _, err := svc.DeleteAccount(ctx, "weekly", "current", "bob"); !errors.Is(err, selfhost.ErrNotRanked) {
				t.Fatalf("deleting from a period without the entry = %v, want ErrNotRanked", err)
			}
			if _, err := svc.DeleteAccount(ctx, "weekly", "2026-11-16", "ada"); !errors.Is(err, selfhost.ErrUnknownPeriod) {
				t.Fatalf("deleting from a period not kept = %v", err)
			}

			restarted := newService(t, open(), c)
			check(restarted)
			if got := top(t, restarted, "weekly", ""); !slices.Equal(got, []string{"ada:8"}) {
				t.Fatalf("weekly after restart = %v", got)
			}
			if got := top(t, restarted, "weekly", "previous"); len(got) != 0 {
				t.Fatalf("previous week after restart = %v", got)
			}
		})
	}
}

func TestHiddenAccountIsLeftOutOfOtherPlayersPages(t *testing.T) {
	ctx := context.Background()
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := &clock{t0}
			svc := newService(t, open(), c)
			for i, a := range []string{"ada", "bob", "cy", "dee"} {
				submit(t, svc, "high-score", a, int64(40-10*i))
			}
			h, err := svc.Hide(ctx, selfhost.Hidden{Board: "high-score", Account: "bob", Reason: "under review", By: "op:ada"})
			if err != nil || !h.At.Equal(t0) || h.By != "op:ada" {
				t.Fatalf("hide = %+v, %v", h, err)
			}
			check := func(svc *selfhost.Service) {
				t.Helper()
				p, err := svc.Top(ctx, "high-score", "", 0, 10)
				if got := ranked(t, p, err); got != "1.ada 2.cy 3.dee of 3" {
					t.Fatalf("top for everyone = %q", got)
				}
				p, err = svc.TopAs(ctx, "cy", "high-score", "", 1, 1)
				if got := ranked(t, p, err); got != "2.cy of 3" {
					t.Fatalf("second entry for cy = %q", got)
				}
				p, err = svc.TopAs(ctx, "bob", "high-score", "", 0, 10)
				if got := ranked(t, p, err); got != "1.ada 2.bob 3.cy 4.dee of 4" {
					t.Fatalf("top for bob = %q", got)
				}
				p, err = svc.Around(ctx, "high-score", "", "dee", 1)
				if got := ranked(t, p, err); got != "1.ada 2.cy 3.dee of 3" {
					t.Fatalf("around dee = %q", got)
				}
				p, err = svc.Around(ctx, "high-score", "", "bob", 0)
				if got := ranked(t, p, err); got != "2.bob of 4" {
					t.Fatalf("around bob = %q", got)
				}
				p, err = svc.Friends(ctx, "high-score", "", []string{"bob", "dee"})
				if got := ranked(t, p, err); got != "3.dee of 3" {
					t.Fatalf("friends = %q", got)
				}
				p, err = svc.FriendsAs(ctx, "bob", "high-score", "", []string{"bob", "dee"})
				if got := ranked(t, p, err); got != "2.bob 4.dee of 4" {
					t.Fatalf("friends for bob = %q", got)
				}
			}
			check(svc)
			if res := submit(t, svc, "high-score", "dee", 25); res.Entry.Rank != 2 || res.Total != 3 {
				t.Fatalf("dee's submission = rank %d of %d, want 2 of 3", res.Entry.Rank, res.Total)
			}
			if res := submit(t, svc, "high-score", "bob", 41); res.Entry.Rank != 1 || res.Total != 4 {
				t.Fatalf("bob's own submission = rank %d of %d, want 1 of 4", res.Entry.Rank, res.Total)
			}

			hidden, err := svc.HiddenAccounts(ctx, "high-score")
			if err != nil || len(hidden) != 1 || hidden[0].Account != "bob" || hidden[0].Reason != "under review" {
				t.Fatalf("hidden = %+v, %v", hidden, err)
			}
			// bob scored 41 since, so he sees himself first, and nobody else sees him.
			restarted := newService(t, open(), c)
			p, err := restarted.Top(ctx, "high-score", "", 0, 10)
			if got := ranked(t, p, err); got != "1.ada 2.dee 3.cy of 3" {
				t.Fatalf("top after restart = %q", got)
			}
			p, err = restarted.TopAs(ctx, "bob", "high-score", "", 0, 1)
			if got := ranked(t, p, err); got != "1.bob of 4" {
				t.Fatalf("bob's top after restart = %q", got)
			}

			if err := restarted.Unhide(ctx, "high-score", "bob"); err != nil {
				t.Fatal(err)
			}
			if err := restarted.Unhide(ctx, "high-score", "bob"); !errors.Is(err, selfhost.ErrNotHidden) {
				t.Fatalf("unhiding again = %v", err)
			}
			if got := top(t, newService(t, open(), c), "high-score", ""); len(got) != 4 {
				t.Fatalf("top after unhiding and a restart = %v", got)
			}
		})
	}
}

func TestHidingEndsAtItsUntil(t *testing.T) {
	ctx := context.Background()
	store := selfhost.NewMemoryStore()
	c := &clock{t0}
	svc := newService(t, store, c)
	submit(t, svc, "high-score", "ada", 10)
	submit(t, svc, "high-score", "bob", 5)
	for _, bad := range []selfhost.Hidden{
		{Board: "high-score", Account: "ada", Until: t0},
		{Board: "high-score", Account: "ada", Reason: strings.Repeat("x", selfhost.MaxHideReason+1)},
		{Board: "high-score", Account: "ada", Reason: "tab\there"},
	} {
		if _, err := svc.Hide(ctx, bad); !errors.Is(err, selfhost.ErrInvalidHide) {
			t.Errorf("hide %+v = %v, want ErrInvalidHide", bad, err)
		}
	}
	if _, err := svc.Hide(ctx, selfhost.Hidden{Board: "missing", Account: "ada"}); !errors.Is(err, selfhost.ErrUnknownBoard) {
		t.Fatalf("hide on a missing board = %v", err)
	}
	if _, err := svc.Hide(ctx, selfhost.Hidden{Board: "high-score", Account: "ada", Until: t0.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got := top(t, svc, "high-score", ""); !slices.Equal(got, []string{"bob:5"}) {
		t.Fatalf("top while hidden = %v", got)
	}
	c.advance(time.Hour)
	if got := top(t, svc, "high-score", ""); !slices.Equal(got, []string{"ada:10", "bob:5"}) {
		t.Fatalf("top once the hiding ended = %v", got)
	}
	if err := svc.Unhide(ctx, "high-score", "ada"); !errors.Is(err, selfhost.ErrNotHidden) {
		t.Fatalf("unhiding a lapsed hiding = %v", err)
	}
	newService(t, store, c)
	st, err := store.LoadAdmin(ctx)
	if err != nil || len(st.Hidden) != 0 {
		t.Fatalf("a restart left the lapsed hiding in the store: %+v, %v", st, err)
	}
}

func TestResetBoardStartsANewPeriodAndKeepsThePreviousOne(t *testing.T) {
	ctx := context.Background()
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := &clock{t0}
			svc := newService(t, open(), c)
			submit(t, svc, "weekly", "ada", 10)
			c.advance(time.Hour)
			res, err := svc.ResetBoard(ctx, "weekly")
			cur := res.Current
			first := t0.Add(time.Hour)
			if err != nil || cur.ID != "20261125T163000Z" || !cur.Start.Equal(first) || !cur.End.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) || res.Previous.ID != "2026-11-23" || !res.Previous.End.Equal(first) || res.Removed != 0 {
				t.Fatalf("reset = %+v, %v", res, err)
			}
			if _, err := svc.ResetBoard(ctx, "weekly"); !errors.Is(err, selfhost.ErrResetTooSoon) {
				t.Fatalf("a second reset in the same second = %v", err)
			}
			if got := top(t, svc, "weekly", ""); len(got) != 0 {
				t.Fatalf("current period after the reset = %v", got)
			}
			p, err := svc.Top(ctx, "weekly", "previous", 0, 10)
			if err != nil || p.Period.ID != "2026-11-23" || !p.Period.End.Equal(first) || len(p.Entries) != 1 {
				t.Fatalf("previous period = %+v, %v", p, err)
			}
			submit(t, svc, "weekly", "bob", 5)

			c.advance(time.Hour)
			// keep: 1, so the second reset drops the week's first period and ada's entry in it.
			if res, err = svc.ResetBoard(ctx, "weekly"); err != nil || res.Current.ID != "20261125T173000Z" || res.Previous.ID != "20261125T163000Z" || res.Removed != 1 {
				t.Fatalf("second reset = %+v, %v", res, err)
			}
			check := func(svc *selfhost.Service) {
				t.Helper()
				info := svc.Boards(ctx)[1]
				if info.Current.ID != "20261125T173000Z" || len(info.Previous) != 1 || info.Previous[0].ID != "20261125T163000Z" || !info.Previous[0].End.Equal(info.Current.Start) {
					t.Fatalf("weekly board = %+v", info)
				}
				if got := top(t, svc, "weekly", "20261125T163000Z"); !slices.Equal(got, []string{"bob:5"}) {
					t.Fatalf("the first reset's period = %v", got)
				}
				// keep: 1, so the week's first period is gone.
				if _, err := svc.Top(ctx, "weekly", "2026-11-23", 0, 1); !errors.Is(err, selfhost.ErrUnknownPeriod) {
					t.Fatalf("the period before = %v", err)
				}
			}
			check(svc)
			restarted := newService(t, open(), c)
			check(restarted)
			submit(t, restarted, "weekly", "cy", 3)

			// The board's own reset still comes on Monday.
			c.t = time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
			p, err = restarted.Top(ctx, "weekly", "previous", 0, 10)
			if err != nil || p.Period.ID != "20261125T173000Z" || ranking(t, p)[0] != "cy:3" {
				t.Fatalf("previous after the weekly reset = %+v, %v", p, err)
			}
			if info := restarted.Boards(ctx)[1]; info.Current.ID != "2026-11-30" {
				t.Fatalf("current after the weekly reset = %+v", info.Current)
			}
		})
	}
}

func TestResetAllTimeBoardRemovesEveryEntry(t *testing.T) {
	ctx := context.Background()
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := &clock{t0}
			svc := newService(t, open(), c)
			submit(t, svc, "high-score", "ada", 10)
			submit(t, svc, "high-score", "bob", 5)
			res, err := svc.ResetBoard(ctx, "high-score")
			if err != nil || res.Current.ID != selfhost.AllTimePeriod || res.Previous.ID != "" || res.Removed != 2 {
				t.Fatalf("reset = %+v, %v", res, err)
			}
			if got := top(t, svc, "high-score", ""); len(got) != 0 {
				t.Fatalf("top after the reset = %v", got)
			}
			if got := top(t, newService(t, open(), c), "high-score", ""); len(got) != 0 {
				t.Fatalf("top after the reset and a restart = %v", got)
			}
			if _, err := svc.ResetBoard(ctx, "missing"); !errors.Is(err, selfhost.ErrUnknownBoard) {
				t.Fatalf("reset of a missing board = %v", err)
			}
		})
	}
}

func TestDeleteAllPeriodsErasesTheHidingAndSortsByStart(t *testing.T) {
	ctx := context.Background()
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			c := &clock{t0}
			svc := newService(t, open(), c)
			c.advance(time.Hour)
			if _, err := svc.ResetBoard(ctx, "weekly"); err != nil {
				t.Fatal(err)
			}
			submit(t, svc, "weekly", "bob", 5)
			// Monday: the reset's period "20261125T163000Z" is previous, and as a string it sorts after "2026-11-30".
			c.t = time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC)
			submit(t, svc, "weekly", "bob", 6)
			if _, err := svc.Hide(ctx, selfhost.Hidden{Board: "weekly", Account: "bob", Reason: "cheating", By: "op:ada"}); err != nil {
				t.Fatal(err)
			}
			d, err := svc.DeleteAccount(ctx, "weekly", selfhost.AllPeriods, "bob")
			if err != nil || !slices.Equal(d.Periods(), []string{"2026-11-30", "20261125T163000Z"}) {
				t.Fatalf("erase = %+v, %v", d, err)
			}
			if d.Hidden == nil || d.Hidden.Reason != "cheating" {
				t.Fatalf("erase removed hiding %+v", d.Hidden)
			}
			if h, err := svc.HiddenAccounts(ctx, "weekly"); err != nil || len(h) != 0 {
				t.Fatalf("hidden after erase = %+v, %v", h, err)
			}
			st, err := open().LoadAdmin(ctx)
			if err != nil || len(st.Hidden) != 0 {
				t.Fatalf("the store kept the erased account's hiding: %+v, %v", st, err)
			}
			restarted := newService(t, open(), c)
			if h, err := restarted.HiddenAccounts(ctx, "weekly"); err != nil || len(h) != 0 {
				t.Fatalf("hidden after erase and restart = %+v, %v", h, err)
			}
		})
	}
}

func TestResetBoardRefusesATimeBeforeTheLastReset(t *testing.T) {
	ctx := context.Background()
	store := selfhost.NewMemoryStore()
	c := &clock{t0}
	svc := newService(t, store, c)
	c.advance(time.Hour)
	if _, err := svc.ResetBoard(ctx, "weekly"); err != nil {
		t.Fatal(err)
	}
	// The clock steps back across a restart: the current period is the week's first, which the stored reset will cut.
	c.t = t0.Add(30 * time.Minute)
	restarted := newService(t, store, c)
	if _, err := restarted.ResetBoard(ctx, "weekly"); !errors.Is(err, selfhost.ErrResetTooSoon) {
		t.Fatalf("a reset before the last one = %v, want ErrResetTooSoon", err)
	}
	c.t = t0.Add(2 * time.Hour)
	res, err := restarted.ResetBoard(ctx, "weekly")
	if err != nil || res.Current.ID != "20261125T173000Z" || res.Previous.ID != "20261125T163000Z" {
		t.Fatalf("a reset once the clock caught up = %+v, %v", res, err)
	}
}
