package schedule_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func mustLoad(t *testing.T, raw string) *schedule.Schedule {
	t.Helper()
	s, err := schedule.Load([]byte(raw))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestDailyPeriodAndBoundaries(t *testing.T) {
	s := mustLoad(t, `version: 1
resets:
  - name: tokyo
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: utc-default
    every: day
`)
	jst := mustLoc(t, "Asia/Tokyo")

	// 1ns before 04:00 JST belongs to previous day's period.
	before := time.Date(2026, 10, 26, 3, 59, 59, 999999999, jst)
	p, err := s.Period("tokyo", before)
	if err != nil {
		t.Fatalf("Period(before): %v", err)
	}
	wantStart := time.Date(2026, 10, 25, 4, 0, 0, 0, jst)
	wantEnd := time.Date(2026, 10, 26, 4, 0, 0, 0, jst)
	if p.ID != "2026-10-25" || !p.Start.Equal(wantStart) || !p.End.Equal(wantEnd) {
		t.Fatalf("Period(before) = %+v, want ID=2026-10-25 [%s, %s)", p, wantStart, wantEnd)
	}
	if got := s.Next("tokyo", before); !got.Equal(wantEnd) {
		t.Fatalf("Next(before) = %s, want %s", got, wantEnd)
	}

	// Exact boundary 04:00 JST starts the new period; Next advances to tomorrow 04:00.
	at := time.Date(2026, 10, 26, 4, 0, 0, 0, jst)
	p, err = s.Period("tokyo", at)
	if err != nil {
		t.Fatalf("Period(at): %v", err)
	}
	wantNextEnd := time.Date(2026, 10, 27, 4, 0, 0, 0, jst)
	if p.ID != "2026-10-26" || !p.Start.Equal(wantEnd) || !p.End.Equal(wantNextEnd) {
		t.Fatalf("Period(at) = %+v, want ID=2026-10-26 [%s, %s)", p, wantEnd, wantNextEnd)
	}
	if got := s.Next("tokyo", at); !got.Equal(wantNextEnd) {
		t.Fatalf("Next(at) = %s, want %s", got, wantNextEnd)
	}

	// Passing now in UTC produces the exact same period ID and instants as JST.
	pUTC, err := s.Period("tokyo", at.UTC())
	if err != nil {
		t.Fatalf("Period(at.UTC): %v", err)
	}
	if pUTC.ID != p.ID || !pUTC.Start.Equal(p.Start) || !pUTC.End.Equal(p.End) {
		t.Fatalf("Period(at.UTC) = %+v, want %+v", pUTC, p)
	}

	// Default daily reset uses midnight UTC.
	uNow := time.Date(2026, 11, 24, 15, 30, 0, 0, time.UTC)
	up, err := s.Period("utc-default", uNow)
	if err != nil {
		t.Fatalf("Period(utc-default): %v", err)
	}
	if up.ID != "2026-11-24" || !up.Start.Equal(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)) || !up.End.Equal(time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("Period(utc-default) = %+v", up)
	}
}

func TestDailyPeriodsAcrossDST(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	s := mustLoad(t, `version: 1
resets:
  - name: ny-0400
    every: day
    at: "04:00"
    tz: America/New_York
  - name: ny-gap
    every: day
    at: "02:30"
    tz: America/New_York
  - name: ny-fold
    every: day
    at: "01:30"
    tz: America/New_York
`)

	t.Run("spring forward 23h day", func(t *testing.T) {
		// 2026-03-08 is US spring-forward (01:59:59 EST -> 03:00:00 EDT).
		// Period 2026-03-07 runs 2026-03-07 04:00 EST (09:00Z) to 2026-03-08 04:00 EDT (08:00Z) = 23h.
		before := time.Date(2026, 3, 8, 7, 59, 59, 0, time.UTC) // 03:59:59 EDT
		p, err := s.Period("ny-0400", before)
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-03-07" {
			t.Fatalf("ID = %q, want 2026-03-07", p.ID)
		}
		if d := p.End.Sub(p.Start); d != 23*time.Hour {
			t.Fatalf("spring-forward period duration = %v, want 23h", d)
		}
		if p.Start.Before(before) && !before.Before(p.End) {
			t.Fatalf("now %s not in [%s, %s)", before, p.Start, p.End)
		}

		// Exact 04:00 EDT (08:00Z) opens 2026-03-08.
		at := time.Date(2026, 3, 8, 8, 0, 0, 0, time.UTC)
		p2, err := s.Period("ny-0400", at)
		if err != nil {
			t.Fatalf("Period(at): %v", err)
		}
		if p2.ID != "2026-03-08" || !p2.Start.Equal(p.End) {
			t.Fatalf("Period(at) = %+v, want ID=2026-03-08 Start=%s", p2, p.End)
		}
		if d := p2.End.Sub(p2.Start); d != 24*time.Hour {
			t.Fatalf("day after spring-forward duration = %v, want 24h", d)
		}
	})

	t.Run("fall back 25h day", func(t *testing.T) {
		// 2026-11-01 is US fall-back (01:59:59 EDT -> 01:00:00 EST).
		// Period 2026-10-31 runs 2026-10-31 04:00 EDT (08:00Z) to 2026-11-01 04:00 EST (09:00Z) = 25h.
		duringFold := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC) // 01:30 EST (second 1:30)
		p, err := s.Period("ny-0400", duringFold)
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-10-31" {
			t.Fatalf("ID = %q, want 2026-10-31", p.ID)
		}
		if d := p.End.Sub(p.Start); d != 25*time.Hour {
			t.Fatalf("fall-back period duration = %v, want 25h", d)
		}

		// Exact 04:00 EST (09:00Z) opens 2026-11-01.
		at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
		p2, err := s.Period("ny-0400", at)
		if err != nil {
			t.Fatalf("Period(at): %v", err)
		}
		if p2.ID != "2026-11-01" || !p2.Start.Equal(p.End) {
			t.Fatalf("Period(at) = %+v, want ID=2026-11-01 Start=%s", p2, p.End)
		}
	})

	t.Run("spring forward gap at 02:30 keeps half-open partition", func(t *testing.T) {
		// On 2026-03-08 in America/New_York, 02:30 does not exist; Go resolves time.Date(2026,3,8,2,30)
		// to 07:30Z (03:30 EDT). Every instant around it must satisfy Start <= now < End with no gap.
		boundary := time.Date(2026, 3, 8, 2, 30, 0, 0, ny)
		before := boundary.Add(-15 * time.Minute) // 03:15 EDT — note Hour()==3 > 2!
		p1, err := s.Period("ny-gap", before)
		if err != nil {
			t.Fatalf("Period(before): %v", err)
		}
		if p1.ID != "2026-03-07" || before.Before(p1.Start) || !before.Before(p1.End) || !p1.End.Equal(boundary) {
			t.Fatalf("Period(before) = %+v for now=%s (boundary=%s)", p1, before, boundary)
		}
		p2, err := s.Period("ny-gap", boundary)
		if err != nil {
			t.Fatalf("Period(at): %v", err)
		}
		if p2.ID != "2026-03-08" || !p2.Start.Equal(boundary) || boundary.Before(p2.Start) || !boundary.Before(p2.End) {
			t.Fatalf("Period(at) = %+v for now=%s", p2, boundary)
		}
	})

	t.Run("fall back fold at 01:30 resets once not twice", func(t *testing.T) {
		// On 2026-11-01 in America/New_York, 01:30 occurs at 05:30Z (EDT) and again at 06:30Z (EST).
		first0130 := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
		second0130 := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)

		pBefore, err := s.Period("ny-fold", first0130.Add(-time.Second))
		if err != nil {
			t.Fatalf("Period(before): %v", err)
		}
		if pBefore.ID != "2026-10-31" || !pBefore.End.Equal(first0130) {
			t.Fatalf("Period(before) = %+v, want ID=2026-10-31 End=%s", pBefore, first0130)
		}

		pFirst, err := s.Period("ny-fold", first0130)
		if err != nil {
			t.Fatalf("Period(first): %v", err)
		}
		pSecond, err := s.Period("ny-fold", second0130)
		if err != nil {
			t.Fatalf("Period(second): %v", err)
		}
		if pFirst.ID != "2026-11-01" || pSecond.ID != "2026-11-01" || !pFirst.Start.Equal(pSecond.Start) || !pFirst.End.Equal(pSecond.End) {
			t.Fatalf("fold caused duplicate reset: first=%+v second=%+v", pFirst, pSecond)
		}
		if d := pFirst.End.Sub(pFirst.Start); d != 25*time.Hour {
			t.Fatalf("fall-back fold period duration = %v, want 25h", d)
		}
	})
}

func TestWeeklyAndMonthlyPeriodsAcrossDST(t *testing.T) {
	s := mustLoad(t, `version: 1
resets:
  - name: weekly-ny
    every: week
    on: monday
    at: "04:00"
    tz: America/New_York
  - name: weekly-default-on
    every: week
  - name: monthly-ny
    every: month
    at: "04:00"
    tz: America/New_York
`)

	t.Run("weekly across spring forward is 167h", func(t *testing.T) {
		// Week of Monday 2026-03-02 04:00 EST -> Monday 2026-03-09 04:00 EDT = 167h.
		mid := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
		p, err := s.Period("weekly-ny", mid)
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-03-02" {
			t.Fatalf("ID = %q, want 2026-03-02", p.ID)
		}
		if d := p.End.Sub(p.Start); d != 167*time.Hour {
			t.Fatalf("spring-forward week duration = %v, want 167h", d)
		}
		// 1ns before Monday 2026-03-09 04:00 EDT (08:00Z) is still 2026-03-02.
		pPre, _ := s.Period("weekly-ny", p.End.Add(-time.Nanosecond))
		if pPre.ID != "2026-03-02" {
			t.Fatalf("1ns before end ID = %q, want 2026-03-02", pPre.ID)
		}
		// Exact Monday 2026-03-09 04:00 EDT starts 2026-03-09.
		pNext, _ := s.Period("weekly-ny", p.End)
		if pNext.ID != "2026-03-09" || !pNext.Start.Equal(p.End) {
			t.Fatalf("at boundary = %+v, want 2026-03-09", pNext)
		}
		if next := s.Next("weekly-ny", p.End); !next.Equal(pNext.End) {
			t.Fatalf("Next at boundary = %s, want %s", next, pNext.End)
		}
	})

	t.Run("weekly across fall back is 169h", func(t *testing.T) {
		// Week of Monday 2026-10-26 04:00 EDT -> Monday 2026-11-02 04:00 EST = 169h.
		mid := time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC)
		p, err := s.Period("weekly-ny", mid)
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-10-26" {
			t.Fatalf("ID = %q, want 2026-10-26", p.ID)
		}
		if d := p.End.Sub(p.Start); d != 169*time.Hour {
			t.Fatalf("fall-back week duration = %v, want 169h", d)
		}
	})

	t.Run("weekly default on is monday UTC midnight", func(t *testing.T) {
		// 2026-11-22 is Sunday -> belongs to Monday 2026-11-16.
		sun := time.Date(2026, 11, 22, 23, 59, 59, 0, time.UTC)
		p, err := s.Period("weekly-default-on", sun)
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-11-16" {
			t.Fatalf("ID = %q, want 2026-11-16", p.ID)
		}
		mon := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
		p2, err := s.Period("weekly-default-on", mon)
		if err != nil {
			t.Fatalf("Period(mon): %v", err)
		}
		if p2.ID != "2026-11-23" {
			t.Fatalf("ID = %q, want 2026-11-23", p2.ID)
		}
	})

	t.Run("monthly across DST and boundary", func(t *testing.T) {
		// March 2026 in NY: 2026-03-01 04:00 EST -> 2026-04-01 04:00 EDT = 31*24 - 1 = 743h.
		p, err := s.Period("monthly-ny", time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatalf("Period: %v", err)
		}
		if p.ID != "2026-03" {
			t.Fatalf("ID = %q, want 2026-03", p.ID)
		}
		if d := p.End.Sub(p.Start); d != 743*time.Hour {
			t.Fatalf("March 2026 NY duration = %v, want 743h", d)
		}
		// Before 04:00 EST on March 1 belongs to 2026-02.
		pFeb, err := s.Period("monthly-ny", p.Start.Add(-time.Nanosecond))
		if err != nil {
			t.Fatalf("Period(Feb): %v", err)
		}
		if pFeb.ID != "2026-02" || !pFeb.End.Equal(p.Start) {
			t.Fatalf("Period(Feb) = %+v", pFeb)
		}
	})
}

func TestPreviousAndParsePeriod(t *testing.T) {
	r := schedule.Reset{
		Name:  "ny-daily",
		Every: schedule.EveryDay,
		At:    "04:00",
		TZ:    "America/New_York",
	}
	cur, err := r.Period(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Period: %v", err)
	}
	if cur.ID != "2026-03-08" {
		t.Fatalf("cur.ID = %q, want 2026-03-08", cur.ID)
	}
	prev, err := r.Previous(cur, 1)
	if err != nil {
		t.Fatalf("Previous(1): %v", err)
	}
	if prev.ID != "2026-03-07" || !prev.End.Equal(cur.Start) || prev.End.Sub(prev.Start) != 23*time.Hour {
		t.Fatalf("prev = %+v, want 2026-03-07 (23h ending at %s)", prev, cur.Start)
	}
	same, err := r.Previous(cur, 0)
	if err != nil || same != cur {
		t.Fatalf("Previous(0) = %+v, %v", same, err)
	}

	weekly := schedule.Reset{
		Name:  "sun",
		Every: schedule.EveryWeek,
		On:    "sunday",
		At:    "04:00",
		TZ:    "Asia/Tokyo",
	}
	if p, ok := weekly.ParsePeriod("2026-11-22"); !ok || p.ID != "2026-11-22" {
		t.Fatalf("ParsePeriod(sunday) = %+v, %v", p, ok)
	}
	if _, ok := weekly.ParsePeriod("2026-11-23"); ok {
		t.Fatal("ParsePeriod accepted Monday for Sunday weekly reset")
	}
	if _, ok := weekly.ParsePeriod("2026-11"); ok {
		t.Fatal("ParsePeriod accepted month ID for weekly reset")
	}
}

func TestActiveEventsHalfOpen(t *testing.T) {
	s := mustLoad(t, `version: 1
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
  - id: double-xp
    start: 2026-10-30T00:00:00Z
    end: 2026-11-02T00:00:00Z
`)
	jst := mustLoc(t, "Asia/Tokyo")
	start := time.Date(2026, 10, 24, 4, 0, 0, 0, jst)
	end := time.Date(2026, 11, 1, 4, 0, 0, 0, jst)

	// Before start: inactive.
	if got := s.Active(start.Add(-time.Nanosecond)); len(got) != 0 {
		t.Fatalf("Active(before start) = %+v, want empty", got)
	}
	// Exact start: active (inclusive).
	if got := s.Active(start); len(got) != 1 || got[0].ID != "halloween-2026" {
		t.Fatalf("Active(at start) = %+v, want [halloween-2026]", got)
	}
	// Overlapping window: both active in declaration order.
	overlap := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	if got := s.Active(overlap); len(got) != 2 || got[0].ID != "halloween-2026" || got[1].ID != "double-xp" {
		t.Fatalf("Active(overlap) = %+v, want [halloween-2026, double-xp]", got)
	}
	// 1ns before halloween end: both still active.
	if got := s.Active(end.Add(-time.Nanosecond)); len(got) != 2 {
		t.Fatalf("Active(1ns before end) = %+v, want 2 events", got)
	}
	// Exact halloween end: halloween inactive (exclusive), double-xp still active.
	if got := s.Active(end); len(got) != 1 || got[0].ID != "double-xp" {
		t.Fatalf("Active(at end) = %+v, want [double-xp]", got)
	}
}

func TestUnknownResetAndNilSchedule(t *testing.T) {
	var nilSched *schedule.Schedule
	if _, err := nilSched.Period("daily", time.Now()); !errors.Is(err, schedule.ErrUnknownReset) {
		t.Fatalf("nil.Period err = %v, want ErrUnknownReset", err)
	}
	if got := nilSched.Next("daily", time.Now()); !got.IsZero() {
		t.Fatalf("nil.Next = %s, want zero", got)
	}
	if got := nilSched.Active(time.Now()); got != nil {
		t.Fatalf("nil.Active = %v, want nil", got)
	}

	s := mustLoad(t, "version: 1\n")
	if _, err := s.Period("missing", time.Now()); !errors.Is(err, schedule.ErrUnknownReset) {
		t.Fatalf("Period(missing) err = %v, want ErrUnknownReset", err)
	}
	if got := s.Next("missing", time.Now()); !got.IsZero() {
		t.Fatalf("Next(missing) = %s, want zero", got)
	}
}

func TestRoundTripLossless(t *testing.T) {
	cases := []string{
		`version: 1
resets:
  - name: daily
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: weekly
    every: week
    "on": monday
    at: "04:00"
    tz: Asia/Tokyo
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
`,
		`version: 1
resets:
  - name: utc-daily
    every: day
  - name: utc-weekly
    every: week
`,
	}
	for i, raw := range cases {
		s := mustLoad(t, raw)
		out, err := s.Marshal()
		if err != nil {
			t.Fatalf("case %d: Marshal: %v", i, err)
		}
		if !bytes.Equal(out, []byte(raw)) {
			t.Fatalf("case %d: round-trip differed:\nwant:\n%s\ngot:\n%s", i, raw, out)
		}
	}
}

func TestLoadValidationRefusals(t *testing.T) {
	cases := map[string]string{
		"empty":                  "",
		"trailing document":      "version: 1\n---\nversion: 1\n",
		"duplicate key":          "version: 1\nversion: 1\n",
		"missing version":        "resets:\n  - name: daily\n    every: day\n",
		"future version":         "version: 2\n",
		"unknown field":          "version: 1\nextra: true\n",
		"empty reset name":       "version: 1\nresets:\n  - name: \"\"\n    every: day\n",
		"duplicate reset name":   "version: 1\nresets:\n  - name: d\n    every: day\n  - name: d\n    every: week\n",
		"invalid cadence":        "version: 1\nresets:\n  - name: d\n    every: hour\n",
		"on on daily":            "version: 1\nresets:\n  - name: d\n    every: day\n    on: monday\n",
		"on on monthly":          "version: 1\nresets:\n  - name: m\n    every: month\n    on: monday\n",
		"capitalized on":         "version: 1\nresets:\n  - name: w\n    every: week\n    on: Monday\n",
		"single digit hour":      "version: 1\nresets:\n  - name: d\n    every: day\n    at: \"4:00\"\n",
		"hour 24":                "version: 1\nresets:\n  - name: d\n    every: day\n    at: \"24:00\"\n",
		"minute 60":              "version: 1\nresets:\n  - name: d\n    every: day\n    at: \"04:60\"\n",
		"unknown timezone":       "version: 1\nresets:\n  - name: d\n    every: day\n    tz: Mars/Olympus\n",
		"local timezone refused": "version: 1\nresets:\n  - name: d\n    every: day\n    tz: Local\n",
		"empty event id":         "version: 1\nevents:\n  - id: \"\"\n    start: 2026-10-24T00:00:00Z\n    end: 2026-10-25T00:00:00Z\n",
		"duplicate event id":     "version: 1\nevents:\n  - id: a\n    start: 2026-10-24T00:00:00Z\n    end: 2026-10-25T00:00:00Z\n  - id: a\n    start: 2026-10-26T00:00:00Z\n    end: 2026-10-27T00:00:00Z\n",
		"missing start":          "version: 1\nevents:\n  - id: a\n    end: 2026-10-25T00:00:00Z\n",
		"missing end":            "version: 1\nevents:\n  - id: a\n    start: 2026-10-24T00:00:00Z\n",
		"date only start":        "version: 1\nevents:\n  - id: a\n    start: 2026-10-24\n    end: 2026-10-25T00:00:00Z\n",
		"offsetless timestamp":   "version: 1\nevents:\n  - id: a\n    start: 2026-10-24T04:00:00\n    end: 2026-10-25T04:00:00Z\n",
		"end before start":       "version: 1\nevents:\n  - id: a\n    start: 2026-10-25T00:00:00Z\n    end: 2026-10-24T00:00:00Z\n",
		"end equals start":       "version: 1\nevents:\n  - id: a\n    start: 2026-10-24T00:00:00Z\n    end: 2026-10-24T00:00:00Z\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := schedule.Load([]byte(raw)); err == nil {
				t.Fatalf("Load accepted invalid input %q:\n%s", name, raw)
			}
		})
	}
}
