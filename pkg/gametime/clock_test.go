package gametime_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"go.yaml.in/yaml/v3"
)

func TestClockStepAndSkip(t *testing.T) {
	c := gametime.Clock{DayLength: 24 * time.Second, DaysPerSeason: 2, Day: 1}
	c.Step(time.Second)
	if n := c.Now(); n.Hour != 1 {
		t.Fatal(n)
	}
	c.SkipTo(23)
	c.Step(2 * time.Second)
	if c.Season != 0 || c.Day != 2 {
		t.Fatalf("clock=%+v", c)
	}
}

func TestClockRejectsInvalidSleepHour(t *testing.T) {
	c := gametime.Clock{DayLength: 24 * time.Second, Day: 1, Minute: 120}
	c.SkipTo(-1)
	c.SkipTo(24)
	if got := c.Now(); got.Day != 1 || got.Hour != 2 || got.Minute != 0 {
		t.Fatalf("clock changed for invalid sleep hour: %+v", got)
	}
}

func TestClockFrameStepsAccumulate(t *testing.T) {
	// One in-game minute per real second: a 60 Hz frame is a sixtieth of a minute.
	frame := time.Second / 60
	frames := gametime.Clock{DayLength: 24 * time.Minute, Day: 1}
	for range 60 * 90 {
		frames.Step(frame)
	}
	once := gametime.Clock{DayLength: 24 * time.Minute, Day: 1}
	once.Step(60 * 90 * frame)
	if frames != once {
		t.Fatalf("frame steps = %+v, one step = %+v", frames, once)
	}
	if got := frames.Now(); got.Hour != 1 || got.Minute != 29 {
		t.Fatalf("after 90 s of frames Now = %+v, want 01:29 (the last frame's rounding is still in Partial)", got)
	}
}

func TestClockLongStepRollsDaysAndSeasons(t *testing.T) {
	c := gametime.Clock{DayLength: time.Minute, DaysPerSeason: 3, Day: 1}
	c.Step(7*time.Minute + 30*time.Second)
	if c.Season != 2 || c.Day != 2 || c.Minute != 720 || c.Partial != 0 {
		t.Fatalf("clock = %+v, want season 2 day 2 minute 720", c)
	}
}

func TestClock30HzAnd60HzParityAndEvents(t *testing.T) {
	cal := &gametime.Calendar{
		Version:           gametime.CalendarFormatVersion,
		MinutesPerHour:    60,
		HoursPerDay:       24,
		DayStartHour:      6,
		DayEndHour:        26, // 06:00 to 02:00 next morning (20h = 1200 game minutes)
		RealPerGameMinute: 100 * time.Millisecond,
		Seasons: []gametime.SeasonDef{
			{Name: "spring", Days: 2},
			{Name: "summer", Days: 2},
		},
		Weekdays: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
	}

	runAtRate := func(rate int) (gametime.Date, time.Duration, []string) {
		clk, err := gametime.NewClock(cal)
		if err != nil {
			t.Fatal(err)
		}
		var log []string
		if _, err := clk.At("08:00", func(d gametime.Date) {
			log = append(log, "at08:"+d.String())
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := clk.At("02:00", func(d gametime.Date) {
			log = append(log, "passout:"+d.String())
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := clk.Every(1, func(d gametime.Date) {
			log = append(log, "day:"+d.String())
		}); err != nil {
			t.Fatal(err)
		}
		clk.OnSeason(func(d gametime.Date) {
			log = append(log, "season:"+d.String())
		})
		clk.OnDayEnd(func(d gametime.Date) {
			log = append(log, "end:"+d.String())
		})

		loop := &gameloop.Loop{Rate: rate}
		detach := clk.AttachLoop(loop)
		defer detach()

		// Run 250 real seconds = 2500 game minutes = 2 active days (2400 min) + 100 min -> Day 1 of summer, 07:40.
		loop.StepNow(rate * 250)
		return clk.Now(), clk.Partial, log
	}

	d30, p30, log30 := runAtRate(30)
	d60, p60, log60 := runAtRate(60)

	if d30 != d60 {
		t.Fatalf("30 Hz date %+v != 60 Hz date %+v", d30, d60)
	}
	if p30 != p60 {
		t.Fatalf("30 Hz partial %v != 60 Hz partial %v", p30, p60)
	}
	if !slices.Equal(log30, log60) {
		t.Fatalf("30 Hz events differ from 60 Hz:\n30Hz: %v\n60Hz: %v", log30, log60)
	}
	// Verify expected final date: Year 1 summer Day 1 wed 07:40.
	if d60.Year != 1 || d60.SeasonName != "summer" || d60.Day != 1 || d60.WeekdayName != "wed" || d60.Hour != 7 || d60.Minute != 40 {
		t.Fatalf("unexpected final date: %+v", d60)
	}
	// Verify each event fired once per crossing in chronological order.
	wantLog := []string{
		"at08:Year 1 spring Day 1 mon 08:00",
		"passout:Year 1 spring Day 1 mon 02:00",
		"end:Year 1 spring Day 1 mon 02:00",
		"day:Year 1 spring Day 2 tue 06:00",
		"at08:Year 1 spring Day 2 tue 08:00",
		"passout:Year 1 spring Day 2 tue 02:00",
		"end:Year 1 spring Day 2 tue 02:00",
		"season:Year 1 summer Day 1 wed 06:00",
		"day:Year 1 summer Day 1 wed 06:00",
	}
	if !slices.Equal(log60, wantLog) {
		t.Fatalf("events =\n%v\nwant:\n%v", log60, wantLog)
	}
}

func TestClockSkipSeveralDaysFiresEachEventOncePerCrossing(t *testing.T) {
	cal := &gametime.Calendar{
		Version:           1,
		MinutesPerHour:    60,
		HoursPerDay:       24,
		DayStartHour:      6,
		DayEndHour:        2, // wrapped notation equivalent to 26
		RealPerGameMinute: time.Second,
		Seasons: []gametime.SeasonDef{
			{Name: "spring", Days: 2},
			{Name: "summer", Days: 2},
		},
		Weekdays: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
	}
	clk, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}

	var at06, at12, every1, every2, seasons []gametime.Date
	if _, err := clk.At("06:00", func(d gametime.Date) { at06 = append(at06, d) }); err != nil {
		t.Fatal(err)
	}
	if _, err := clk.At("12:00", func(d gametime.Date) { at12 = append(at12, d) }); err != nil {
		t.Fatal(err)
	}
	if _, err := clk.Every(1, func(d gametime.Date) { every1 = append(every1, d) }); err != nil {
		t.Fatal(err)
	}
	if _, err := clk.Every(2, func(d gametime.Date) { every2 = append(every2, d) }); err != nil {
		t.Fatal(err)
	}
	clk.OnSeason(func(d gametime.Date) { seasons = append(seasons, d) })

	// Skip 5 whole days from Year 1 spring Day 1 06:00 -> Year 2 spring Day 2 sat 06:00.
	clk.SkipDays(5)

	if got := clk.Now(); got.Year != 2 || got.SeasonName != "spring" || got.Day != 2 || got.WeekdayName != "sat" || got.Hour != 6 || got.Minute != 0 {
		t.Fatalf("after SkipDays(5) Now = %+v", got)
	}
	if len(at06) != 5 {
		t.Fatalf("At(06:00) count = %d, want 5 (%v)", len(at06), at06)
	}
	if len(at12) != 5 {
		t.Fatalf("At(12:00) count = %d, want 5 (%v)", len(at12), at12)
	}
	if len(every1) != 5 {
		t.Fatalf("Every(1) count = %d, want 5", len(every1))
	}
	if len(every2) != 2 {
		t.Fatalf("Every(2) count = %d, want 2", len(every2))
	}
	// Crossed spring->summer (Day 3), summer->spring Year 2 (Day 5) => 2 season crossings.
	if len(seasons) != 2 || seasons[0].SeasonName != "summer" || seasons[1].SeasonName != "spring" || seasons[1].Year != 2 {
		t.Fatalf("seasons = %+v, want [summer Y1, spring Y2]", seasons)
	}

	// Sleeping with SkipTo(6) from 06:00 advances exactly one day and fires each daily event once.
	clk.SkipTo(6)
	if len(at06) != 6 || len(at12) != 6 || len(every1) != 6 || len(every2) != 3 {
		t.Fatalf("after SkipTo(6): at06=%d at12=%d every1=%d every2=%d", len(at06), len(at12), len(every1), len(every2))
	}

	// Sleeping to an unreachable dead-zone hour (04:00 on a 06:00..02:00 calendar) is a no-op.
	before := clk.Now()
	clk.SkipTo(4)
	if clk.Now() != before {
		t.Fatalf("SkipTo(4) changed clock from %+v to %+v", before, clk.Now())
	}
}

func TestClockSnapshotRestoreResumesExactly(t *testing.T) {
	cal := gametime.DefaultCalendar()
	orig, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}
	orig.SetProcessMode(entities.ProcessAlways)

	var origEvents []gametime.Date
	if _, err := orig.At("09:00", func(d gametime.Date) { origEvents = append(origEvents, d) }); err != nil {
		t.Fatal(err)
	}
	if _, err := orig.Every(3, func(d gametime.Date) { origEvents = append(origEvents, d) }); err != nil {
		t.Fatal(err)
	}

	// Step mid-second at 60 Hz so both Partial and rational sub-step remainder are non-zero.
	for range 60*500 + 17 {
		orig.StepAtRate(60)
	}
	snap := orig.Snapshot()

	// Round-trip through JSON and YAML.
	jsonBytes, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON gametime.Snapshot
	if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	yamlBytes, err := yaml.Marshal(snap)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var fromYAML gametime.Snapshot
	if err := yaml.Unmarshal(yamlBytes, &fromYAML); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if fromJSON != snap || fromYAML != snap {
		t.Fatalf("snapshot round-trip mismatch:\norig=%+v\njson=%+v\nyaml=%+v", snap, fromJSON, fromYAML)
	}

	restored, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}
	var restoredEvents []gametime.Date
	if _, err := restored.At("09:00", func(d gametime.Date) { restoredEvents = append(restoredEvents, d) }); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Every(3, func(d gametime.Date) { restoredEvents = append(restoredEvents, d) }); err != nil {
		t.Fatal(err)
	}
	if err := restored.Restore(fromJSON); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(restoredEvents) != 0 {
		t.Fatalf("Restore must not fire events, got %v", restoredEvents)
	}
	if restored.Now() != orig.Now() || restored.Partial != orig.Partial || restored.ProcessMode != orig.ProcessMode {
		t.Fatalf("restored state mismatch: got %+v vs %+v", restored.Snapshot(), orig.Snapshot())
	}

	// Continue stepping both clocks across 4 days at 60 Hz: both must stay identical.
	origEvents = nil
	restoredEvents = nil
	for range 60 * 60 * 24 * 4 {
		orig.StepAtRate(60)
		restored.StepAtRate(60)
	}
	if restored.Now() != orig.Now() || restored.Partial != orig.Partial {
		t.Fatalf("diverged after restore: orig=%+v restored=%+v", orig.Snapshot(), restored.Snapshot())
	}
	if !slices.Equal(origEvents, restoredEvents) {
		t.Fatalf("events diverged after restore:\norig=%v\nrestored=%v", origEvents, restoredEvents)
	}

	// Invalid snapshots fail atomically without mutating the clock.
	before := restored.Snapshot()
	badSnaps := []gametime.Snapshot{
		{Version: 99, Year: 1, Day: 1},
		{Version: 1, Year: 0, Day: 1},
		{Version: 1, Year: 1, Season: 9, Day: 1},
		{Version: 1, Year: 1, Day: 99},
		{Version: 1, Year: 1, Day: 1, Minute: -1},
		{Version: 1, Year: 1, Day: 1, PartialNanos: int64(cal.RealPerGameMinute)},
		{Version: 1, Year: 1, Day: 1, ProcessMode: "bogus"},
		{Version: 1, Year: 1, Day: 1, SubStepNum: 5, SubStepDen: 3},
	}
	for i, bad := range badSnaps {
		if err := restored.Restore(bad); !errors.Is(err, gametime.ErrInvalidSnapshot) {
			t.Errorf("bad[%d]: got %v, want ErrInvalidSnapshot", i, err)
		}
	}
	if restored.Snapshot() != before {
		t.Fatalf("invalid Restore mutated clock: got %+v, want %+v", restored.Snapshot(), before)
	}
}

func TestClockProcessModesWithLoopAndScheduler(t *testing.T) {
	cal := gametime.DefaultCalendar()
	pausable, _ := gametime.NewClock(cal)
	whenPaused, _ := gametime.NewClock(cal)
	whenPaused.SetProcessMode(entities.ProcessWhenPaused)
	always, _ := gametime.NewClock(cal)
	always.SetProcessMode(entities.ProcessAlways)

	// Test with gameloop.Loop driven by nsgotest frames across unpaused and paused phases.
	loop := &gameloop.Loop{Rate: 60}
	d1 := pausable.AttachLoop(loop)
	d2 := whenPaused.AttachLoop(loop)
	d3 := always.AttachLoop(loop)
	defer d1()
	defer d2()
	defer d3()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		loop.Run(cx)
		return core.View{}
	})

	// Unpaused: 1.0 real second = 1 game minute.
	app.Advance(time.Second)
	if pausable.Now().Minute != 1 || whenPaused.Now().Minute != 0 || always.Now().Minute != 1 {
		t.Fatalf("unpaused 1s: pausable=%d whenPaused=%d always=%d", pausable.Now().Minute, whenPaused.Now().Minute, always.Now().Minute)
	}

	// Pause the loop: another 1.0 real second.
	app.Post(func() { loop.SetPaused(true) })
	app.Settle()
	app.Advance(time.Second)
	if pausable.Now().Minute != 1 || whenPaused.Now().Minute != 1 || always.Now().Minute != 2 {
		t.Fatalf("paused 1s: pausable=%d whenPaused=%d always=%d", pausable.Now().Minute, whenPaused.Now().Minute, always.Now().Minute)
	}

	// Direct Clock.SetPaused(true) stops even a ProcessAlways clock.
	app.Post(func() { always.SetPaused(true) })
	app.Settle()
	app.Advance(time.Second)
	if always.Now().Minute != 2 {
		t.Fatalf("clock-paused always advanced to minute %d, want 2", always.Now().Minute)
	}

	// Test RegisterSystem with entities.Scheduler (Step vs StepPaused).
	sClk, _ := gametime.NewClock(cal)
	sClk.SetProcessMode(entities.ProcessWhenPaused)
	sched := entities.NewScheduler()
	world := entities.NewWorld()
	if err := sClk.RegisterSystem(sched, "clock"); err != nil {
		t.Fatalf("RegisterSystem: %v", err)
	}
	if err := sched.Step(world, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if sClk.Now().Minute != 0 {
		t.Fatalf("ProcessWhenPaused advanced during Scheduler.Step: %+v", sClk.Now())
	}
	if err := sched.StepPaused(world, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if sClk.Now().Minute != 2 {
		t.Fatalf("ProcessWhenPaused after Scheduler.StepPaused = %+v, want minute 2", sClk.Now())
	}
}

func TestClockReentrantCallbackMutations(t *testing.T) {
	cal := gametime.DefaultCalendar()
	clk, _ := gametime.NewClock(cal)

	var fired []string
	var h1, h2 *gametime.EventHandle
	var err error

	// h1 cancels itself and h2, and registers a new listener at the same time (which must not fire retroactively).
	h1, err = clk.At("06:00", func(d gametime.Date) {
		fired = append(fired, "h1:"+d.ClockString())
		h1.Cancel()
		h2.Cancel()
		_, _ = clk.At("06:00", func(d2 gametime.Date) {
			fired = append(fired, "late:"+d2.ClockString())
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	h2, err = clk.At("06:00", func(d gametime.Date) {
		fired = append(fired, "h2:"+d.ClockString())
	})
	if err != nil {
		t.Fatal(err)
	}

	clk.SkipDays(2)
	// Day 1: h1 fires, cancels h2, registers "late" (must not fire on Day 1).
	// Day 2: only "late" fires!
	want := []string{"h1:06:00", "late:06:00"}
	if !slices.Equal(fired, want) {
		t.Fatalf("re-entrant cancel/add fired = %v, want %v", fired, want)
	}

	// Pausing inside a callback halts remaining Step advancement.
	clk2, _ := gametime.NewClock(cal)
	hits := 0
	_, _ = clk2.At("08:00", func(gametime.Date) {
		hits++
		clk2.SetPaused(true)
	})
	_, _ = clk2.At("12:00", func(gametime.Date) {
		hits += 100
	})
	clk2.Step(24 * time.Minute) // full day, but paused at 08:00
	if hits != 1 || clk2.Now().Hour != 8 || clk2.Now().Minute != 0 {
		t.Fatalf("pause in callback: hits=%d now=%+v, want hits=1 08:00", hits, clk2.Now())
	}

	// Re-entrant Restore inside callback aborts outer dispatch cleanly.
	clk3, _ := gametime.NewClock(cal)
	snap := clk3.Snapshot()
	afterRestoreHits := 0
	_, _ = clk3.At("06:00", func(gametime.Date) {
		_ = clk3.Restore(snap)
	})
	_, _ = clk3.At("12:00", func(gametime.Date) {
		afterRestoreHits++
	})
	clk3.Step(24 * time.Minute)
	if afterRestoreHits != 0 || clk3.Now().Hour != 0 {
		t.Fatalf("restore in callback: afterRestoreHits=%d now=%+v", afterRestoreHits, clk3.Now())
	}
}

func TestClockGuardsNilOverflowAndInvalidInputs(t *testing.T) {
	// Nil clock safety.
	var nilClk *gametime.Clock
	nilClk.Step(time.Second)
	nilClk.StepAtRate(60)
	nilClk.StepPaused(time.Second)
	nilClk.SkipTo(6)
	nilClk.SkipDays(2)
	nilClk.SetPaused(true)
	nilClk.SetProcessMode(entities.ProcessAlways)
	if nilClk.TimeOfDay() != 0 {
		t.Fatal("nil TimeOfDay should be 0")
	}
	if _, err := nilClk.At("06:00", func(gametime.Date) {}); !errors.Is(err, gametime.ErrInvalidTime) {
		t.Fatalf("nil At err = %v", err)
	}
	if _, err := nilClk.Every(1, func(gametime.Date) {}); !errors.Is(err, gametime.ErrInvalidInterval) {
		t.Fatalf("nil Every err = %v", err)
	}
	if err := nilClk.Restore(gametime.Snapshot{Version: 1}); !errors.Is(err, gametime.ErrInvalidSnapshot) {
		t.Fatalf("nil Restore err = %v", err)
	}

	// Zero / negative day length and non-positive dt do nothing.
	bad := gametime.Clock{DayLength: -time.Second, Day: 1}
	bad.Step(time.Hour)
	if bad.Day != 1 || bad.Minute != 0 {
		t.Fatalf("negative DayLength moved clock: %+v", bad)
	}

	// Huge math.MaxInt64 Step does not panic or overflow negative.
	cal := &gametime.Calendar{
		Version:           1,
		RealPerGameMinute: time.Nanosecond,
		Seasons:           []gametime.SeasonDef{{Name: "spring", Days: 10}},
		Weekdays:          []string{"mon", "tue"},
	}
	huge, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}
	huge.Step(math.MaxInt64)
	if huge.Year < 1 || huge.Day < 1 || huge.Season < 0 {
		t.Fatalf("huge Step corrupted clock: %+v", huge)
	}

	// Invalid At / Every arguments.
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	for _, badTime := range []string{"", "6:00", "24:00", "12:60", "ab:cd", "12:00:00"} {
		if _, err := clk.At(badTime, func(gametime.Date) {}); !errors.Is(err, gametime.ErrInvalidTime) {
			t.Errorf("At(%q) err = %v, want ErrInvalidTime", badTime, err)
		}
	}
	if _, err := clk.Every(0, func(gametime.Date) {}); !errors.Is(err, gametime.ErrInvalidInterval) {
		t.Fatalf("Every(0) err = %v, want ErrInvalidInterval", err)
	}
}

func TestCalendarValidateRefusesInt64WraparoundOverflow(t *testing.T) {
	if math.MaxInt > math.MaxInt32 {
		// 6700417 * 2753074036096 wraps signed 64-bit multiplication to +6700417.
		bigHours := int64(2753074036096)
		mulOverflow := &gametime.Calendar{
			Version:           gametime.CalendarFormatVersion,
			MinutesPerHour:    6700417,
			HoursPerDay:       int(bigHours),
			RealPerGameMinute: time.Second,
		}
		if err := gametime.ValidateCalendar(mulOverflow); !errors.Is(err, gametime.ErrInvalidCalendar) {
			t.Fatalf("mulOverflow ValidateCalendar = %v, want ErrInvalidCalendar", err)
		}
	}

	// 10 + math.MaxInt wraps signed 64-bit addition to negative on 64-bit platforms and exceeds MaxInt32 on 32-bit.
	sumOverflow := &gametime.Calendar{
		Version:           gametime.CalendarFormatVersion,
		RealPerGameMinute: time.Second,
		Seasons: []gametime.SeasonDef{
			{Name: "spring", Days: 10},
			{Name: "summer", Days: math.MaxInt},
		},
	}
	if err := gametime.ValidateCalendar(sumOverflow); !errors.Is(err, gametime.ErrInvalidCalendar) {
		t.Fatalf("sumOverflow ValidateCalendar = %v, want ErrInvalidCalendar", err)
	}
}

func TestClockLegacyZeroDayAndMutatedFieldSafety(t *testing.T) {
	// Zero-value Day (0) with DaysPerSeason advances to Day 1 on first full day, matching legacy behavior.
	c := gametime.Clock{DayLength: time.Minute, DaysPerSeason: 3}
	c.Step(time.Minute)
	if c.Season != 0 || c.Day != 1 {
		t.Fatalf("after 1 day from Day 0: season=%d day=%d, want season=0 day=1", c.Season, c.Day)
	}
	c2 := gametime.Clock{DayLength: time.Minute, DaysPerSeason: 3}
	c2.Step(4 * time.Minute)
	if c2.Season != 1 || c2.Day != 1 {
		t.Fatalf("after 4 days from Day 0: season=%d day=%d, want season=1 day=1", c2.Season, c2.Day)
	}

	// Mutated out-of-range fields on a calendar clock must not panic or underflow.
	clk, err := gametime.NewClock(gametime.DefaultCalendar())
	if err != nil {
		t.Fatal(err)
	}
	clk.Year = -5
	clk.Season = 99
	clk.Day = 999
	clk.Step(2 * clk.DayLength)
	if clk.Season < 0 || clk.Season >= 4 || clk.Day < 1 || clk.Day > 28 {
		t.Fatalf("mutated calendar clock after Step: %+v", clk)
	}
}

func TestClockDayEndPauseSkipToAndSnapshotRoundTrip(t *testing.T) {
	cal := &gametime.Calendar{
		Version:           1,
		MinutesPerHour:    60,
		HoursPerDay:       24,
		DayStartHour:      6,
		DayEndHour:        26, // 06:00..02:00 next morning
		RealPerGameMinute: time.Second,
		Seasons:           []gametime.SeasonDef{{Name: "spring", Days: 28}},
		Weekdays:          []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
	}

	// 1. Pausing inside OnDayEnd must allow Snapshot/Restore and never re-fire OnDayEnd on resume.
	clk, err := gametime.NewClock(cal)
	if err != nil {
		t.Fatal(err)
	}
	var dayEnds, every1 int
	clk.OnDayEnd(func(d gametime.Date) {
		dayEnds++
		clk.SetPaused(true)
	})
	if _, err := clk.Every(1, func(gametime.Date) { every1++ }); err != nil {
		t.Fatal(err)
	}
	clk.Step(20 * time.Minute) // crosses Day 1 end (02:00) and pauses inside OnDayEnd
	if dayEnds != 1 || every1 != 0 || !clk.Paused {
		t.Fatalf("after pause in OnDayEnd: dayEnds=%d every1=%d paused=%v", dayEnds, every1, clk.Paused)
	}
	snap := clk.Snapshot()
	if err := clk.Restore(snap); err != nil {
		t.Fatalf("Restore of snapshot taken at dayEnd failed: %v", err)
	}
	// Reject snapshot at dayEnd with non-zero PartialNanos.
	badSnap := snap
	badSnap.PartialNanos = 1
	if err := clk.Restore(badSnap); !errors.Is(err, gametime.ErrInvalidSnapshot) {
		t.Fatalf("Restore at dayEnd with partial>0: got %v, want ErrInvalidSnapshot", err)
	}

	// Resume without Restore (same runtime): must not fire OnDayEnd a second time for Day 1.
	clk2, _ := gametime.NewClock(cal)
	dayEnds2, every2 := 0, 0
	clk2.OnDayEnd(func(gametime.Date) {
		dayEnds2++
		clk2.SetPaused(true)
	})
	_, _ = clk2.Every(1, func(gametime.Date) { every2++ })
	clk2.Step(20 * time.Minute)
	clk2.SetPaused(false)
	clk2.Step(time.Second) // rolls into Day 2 06:01
	if dayEnds2 != 1 || every2 != 1 || clk2.Now().Day != 2 || clk2.Now().Hour != 6 || clk2.Now().Minute != 1 {
		t.Fatalf("after resume from OnDayEnd: dayEnds=%d every=%d now=%+v", dayEnds2, every2, clk2.Now())
	}

	// 2. Re-entrant SkipTo(6) inside OnDayEnd must advance cleanly to Day 2 06:00 without recursing or replaying Day 1.
	clk3, _ := gametime.NewClock(cal)
	var log []string
	_, _ = clk3.At("08:00", func(d gametime.Date) { log = append(log, "08:"+d.String()) })
	clk3.OnDayEnd(func(d gametime.Date) {
		log = append(log, "end:"+d.String())
		clk3.SkipTo(6)
	})
	clk3.Step(20 * time.Minute)
	wantLog := []string{
		"08:Year 1 spring Day 1 mon 08:00",
		"end:Year 1 spring Day 1 mon 02:00",
	}
	if !slices.Equal(log, wantLog) || clk3.Now().Day != 2 || clk3.Now().Hour != 6 || clk3.Now().Minute != 0 {
		t.Fatalf("SkipTo in OnDayEnd: log=%v now=%+v", log, clk3.Now())
	}
}

func TestClockReentrantStepAndFutureAtRegistration(t *testing.T) {
	cal := gametime.DefaultCalendar()
	clk, _ := gametime.NewClock(cal)

	// Re-entrant Step inside At("06:00") must abort outer dispatch so 06:02 is not fired twice or moved backwards.
	var fired []string
	_, _ = clk.At("06:00", func(d gametime.Date) {
		fired = append(fired, "06:00")
		clk.Step(3 * time.Second) // advances to 06:03
	})
	_, _ = clk.At("06:02", func(d gametime.Date) {
		fired = append(fired, "06:02")
	})
	_, _ = clk.At("06:04", func(d gametime.Date) {
		fired = append(fired, "06:04")
	})
	clk.Step(400 * time.Second) // would reach 06:40 if not aborted by inner Step
	if !slices.Equal(fired, []string{"06:00", "06:02"}) || clk.Now().Hour != 6 || clk.Now().Minute != 3 {
		t.Fatalf("re-entrant Step: fired=%v now=%+v, want [06:00 06:02] at 06:03", fired, clk.Now())
	}

	// Registering a future At("08:00") inside At("06:00") fires at 08:00 on the same day.
	clk2, _ := gametime.NewClock(cal)
	var sameDay []string
	_, _ = clk2.At("06:00", func(d gametime.Date) {
		sameDay = append(sameDay, "06:00")
		_, _ = clk2.At("08:00", func(d2 gametime.Date) {
			sameDay = append(sameDay, "08:00")
		})
	})
	clk2.Step(10 * 60 * time.Second) // 00:00 -> 10:00
	if !slices.Equal(sameDay, []string{"06:00", "08:00"}) {
		t.Fatalf("future At registration: got %v, want [06:00 08:00]", sameDay)
	}
}

func TestClockLargeSnapshotOverflowGuards(t *testing.T) {
	cal := gametime.DefaultCalendar()
	clk, _ := gametime.NewClock(cal)

	// Large SubStepDen + SubStepNum near math.MaxInt64 must not overflow or panic in StepAtRate.
	snap := clk.Snapshot()
	snap.SubStepNum = math.MaxInt64 - 1
	snap.SubStepDen = math.MaxInt64
	if err := clk.Restore(snap); err != nil {
		t.Fatalf("Restore max SubStep: %v", err)
	}
	clk.StepAtRate(math.MaxInt)
	clk.StepAtRate(60)
	after := clk.Snapshot()
	if after.SubStepNum < 0 || (after.SubStepDen > 0 && after.SubStepNum >= after.SubStepDen) {
		t.Fatalf("corrupted sub-step after max-rate StepAtRate: %+v", after)
	}

	// TotalDays near math.MaxInt64 must not overflow Every(days).nextDay into negative values.
	clk2, _ := gametime.NewClock(cal)
	snap2 := clk2.Snapshot()
	snap2.TotalDays = math.MaxInt64 - 2
	if err := clk2.Restore(snap2); err != nil {
		t.Fatalf("Restore max TotalDays: %v", err)
	}
	everyHits := 0
	if _, err := clk2.Every(5, func(gametime.Date) { everyHits++ }); err != nil {
		t.Fatal(err)
	}
	clk2.SkipDays(5)
	if everyHits != 0 {
		t.Fatalf("Every(5) at TotalDays=MaxInt64-2 fired %d times (expected 0 without wraparound)", everyHits)
	}
}
