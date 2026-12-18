package selfhost_test

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
)

// TestDefaultBoardsKeepUTCMidnightPeriodIDs proves that daily, weekly and monthly
// boards without at/tz produce the exact same UTC-midnight period IDs and bounds
// as before periods were delegated to pkg/online/liveops/schedule.
func TestDefaultBoardsKeepUTCMidnightPeriodIDs(t *testing.T) {
	cfg, err := selfhost.ParseConfig([]byte(`version: 1
boards:
  - name: all
    order: descending
    reset: allTime
  - name: daily
    order: descending
    reset: daily
    keep: 3
  - name: weekly-mon
    order: descending
    reset: weekly
    keep: 3
  - name: weekly-sun
    order: descending
    reset: weekly
    weekStart: sunday
    keep: 3
  - name: monthly
    order: descending
    reset: monthly
    keep: 3
`))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	// Probe timestamps across normal days, year/month boundaries, leap day, and US DST dates.
	probes := []time.Time{
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC), // US spring-forward day
		time.Date(2026, 3, 8, 23, 59, 59, 0, time.UTC),
		time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC), // US fall-back day
		time.Date(2026, 11, 22, 23, 59, 59, 0, time.UTC),
		time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC),
		time.Date(2028, 2, 29, 12, 0, 0, 0, time.UTC), // leap day
		time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC),
	}

	legacyDaily := func(at time.Time) (string, time.Time, time.Time) {
		u := at.UTC()
		s := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
		return s.Format("2006-01-02"), s, s.Add(24 * time.Hour)
	}
	legacyWeekly := func(at time.Time, ws time.Weekday) (string, time.Time, time.Time) {
		u := at.UTC()
		s := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
		back := (int(s.Weekday()) - int(ws) + 7) % 7
		s = s.AddDate(0, 0, -back)
		return s.Format("2006-01-02"), s, s.Add(7 * 24 * time.Hour)
	}
	legacyMonthly := func(at time.Time) (string, time.Time, time.Time) {
		u := at.UTC()
		s := time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
		return s.Format("2006-01"), s, s.AddDate(0, 1, 0)
	}

	for _, probe := range probes {
		svc, err := selfhost.New(context.Background(), cfg, selfhost.Options{
			Store: selfhost.NewMemoryStore(),
			Now:   func() time.Time { return probe },
		})
		if err != nil {
			t.Fatalf("New(%s): %v", probe, err)
		}
		boards := svc.Boards(context.Background())
		byName := make(map[string]selfhost.BoardInfo, len(boards))
		for _, b := range boards {
			byName[b.Board.Name] = b
		}

		if cur := byName["all"].Current; cur.ID != selfhost.AllTimePeriod || !cur.Start.IsZero() || !cur.End.IsZero() {
			t.Fatalf("all at %s = %+v", probe, cur)
		}
		dID, dStart, dEnd := legacyDaily(probe)
		if cur := byName["daily"].Current; cur.ID != dID || !cur.Start.Equal(dStart) || !cur.End.Equal(dEnd) {
			t.Fatalf("daily at %s = %+v, want %s [%s, %s)", probe, cur, dID, dStart, dEnd)
		}
		wmID, wmStart, wmEnd := legacyWeekly(probe, time.Monday)
		if cur := byName["weekly-mon"].Current; cur.ID != wmID || !cur.Start.Equal(wmStart) || !cur.End.Equal(wmEnd) {
			t.Fatalf("weekly-mon at %s = %+v, want %s [%s, %s)", probe, cur, wmID, wmStart, wmEnd)
		}
		wsID, wsStart, wsEnd := legacyWeekly(probe, time.Sunday)
		if cur := byName["weekly-sun"].Current; cur.ID != wsID || !cur.Start.Equal(wsStart) || !cur.End.Equal(wsEnd) {
			t.Fatalf("weekly-sun at %s = %+v, want %s [%s, %s)", probe, cur, wsID, wsStart, wsEnd)
		}
		mID, mStart, mEnd := legacyMonthly(probe)
		if cur := byName["monthly"].Current; cur.ID != mID || !cur.Start.Equal(mStart) || !cur.End.Equal(mEnd) {
			t.Fatalf("monthly at %s = %+v, want %s [%s, %s)", probe, cur, mID, mStart, mEnd)
		}
	}
}

func TestBoardCustomAtAndTZ(t *testing.T) {
	const raw = `version: 1
boards:
  - name: tokyo-daily
    order: descending
    reset: daily
    at: "04:00"
    tz: Asia/Tokyo
    keep: 2
  - name: ny-weekly
    order: descending
    reset: weekly
    weekStart: monday
    at: "04:00"
    tz: America/New_York
    keep: 2
`
	cfg, err := selfhost.ParseConfig([]byte(raw))
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}
	out, err := cfg.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(out) != raw {
		t.Fatalf("Marshal round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, raw)
	}

	// Start at 2026-03-08 12:00:00Z to verify NY weekly board across US spring-forward DST
	// (2026-03-02 04:00 EST -> 2026-03-09 04:00 EDT = 167h).
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	svc, err := selfhost.New(context.Background(), cfg, selfhost.Options{
		Store: selfhost.NewMemoryStore(),
		Now:   func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	nyPage, err := svc.Top(context.Background(), "ny-weekly", "current", 0, 10)
	if err != nil {
		t.Fatalf("Top(ny-weekly spring): %v", err)
	}
	if nyPage.Period.ID != "2026-03-02" || nyPage.Period.End.Sub(nyPage.Period.Start) != 167*time.Hour {
		t.Fatalf("ny-weekly spring DST period = %+v (dur=%v), want 2026-03-02 (167h)", nyPage.Period, nyPage.Period.End.Sub(nyPage.Period.Start))
	}

	// Advance to 2026-10-26 03:59:59 JST = 2026-10-25 18:59:59 UTC.
	now = time.Date(2026, 10, 25, 18, 59, 59, 0, time.UTC)
	res, err := svc.Submit(context.Background(), selfhost.Submission{
		Board:   "tokyo-daily",
		Account: "alice",
		Score:   100,
	})
	if err != nil {
		t.Fatalf("Submit before reset: %v", err)
	}
	if res.Period.ID != "2026-10-25" {
		t.Fatalf("before 04:00 JST period = %q, want 2026-10-25", res.Period.ID)
	}

	// Advance 1 second to 2026-10-26 04:00:00 JST = 2026-10-25 19:00:00 UTC.
	now = time.Date(2026, 10, 25, 19, 0, 0, 0, time.UTC)
	res2, err := svc.Submit(context.Background(), selfhost.Submission{
		Board:   "tokyo-daily",
		Account: "bob",
		Score:   200,
	})
	if err != nil {
		t.Fatalf("Submit at reset: %v", err)
	}
	if res2.Period.ID != "2026-10-26" {
		t.Fatalf("at 04:00 JST period = %q, want 2026-10-26", res2.Period.ID)
	}
	prev, err := svc.Top(context.Background(), "tokyo-daily", "previous", 0, 10)
	if err != nil {
		t.Fatalf("Top(previous): %v", err)
	}
	if prev.Period.ID != "2026-10-25" || len(prev.Entries) != 1 || prev.Entries[0].Account != "alice" {
		t.Fatalf("previous page = %+v, want alice in 2026-10-25", prev)
	}

	// Advance to 2026-11-01 15:00:00Z to verify NY weekly board across US fall-back DST
	// (2026-10-26 04:00 EDT -> 2026-11-02 04:00 EST = 169h).
	now = time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC)
	nyFall, err := svc.Top(context.Background(), "ny-weekly", "current", 0, 10)
	if err != nil {
		t.Fatalf("Top(ny-weekly fall): %v", err)
	}
	if nyFall.Period.ID != "2026-10-26" || nyFall.Period.End.Sub(nyFall.Period.Start) != 169*time.Hour {
		t.Fatalf("ny-weekly fall DST period = %+v (dur=%v), want 2026-10-26 (169h)", nyFall.Period, nyFall.Period.End.Sub(nyFall.Period.Start))
	}
}

func TestConfigRefusesInvalidAtAndTZ(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		field string
	}{
		{
			name:  "at on allTime",
			yaml:  "version: 1\nboards:\n  - name: b\n    order: descending\n    reset: allTime\n    at: \"04:00\"\n",
			field: "boards[0].at",
		},
		{
			name:  "tz on allTime",
			yaml:  "version: 1\nboards:\n  - name: b\n    order: descending\n    reset: allTime\n    tz: Asia/Tokyo\n",
			field: "boards[0].tz",
		},
		{
			name:  "invalid at",
			yaml:  "version: 1\nboards:\n  - name: b\n    order: descending\n    reset: daily\n    at: \"25:00\"\n",
			field: "boards[0].at",
		},
		{
			name:  "unknown tz",
			yaml:  "version: 1\nboards:\n  - name: b\n    order: descending\n    reset: daily\n    tz: Mars/Olympus\n",
			field: "boards[0].tz",
		},
		{
			name:  "local tz refused",
			yaml:  "version: 1\nboards:\n  - name: b\n    order: descending\n    reset: daily\n    tz: Local\n",
			field: "boards[0].tz",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := selfhost.ParseConfig(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
}
