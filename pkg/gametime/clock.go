// Package gametime is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package gametime provides deterministic in-game calendar clocks, versioned YAML calendar and daily-schedule formats, timed calendar events, day-night lighting gradients for 2D and 3D scenes, and variable bindings for flow, dialogue, and quests.
package gametime

import (
	"fmt"
	"math"
	"math/bits"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
)

// Date is a snapshot value of the current in-game calendar date and time.
type Date struct {
	// Year is the one-based calendar year (0 on a bare Clock literal without a Calendar unless set).
	Year int
	// Season is the zero-based season index.
	Season int
	// SeasonName is the current season's name from the Calendar, or empty when unnamed.
	SeasonName string
	// Day is the one-based day within the current season.
	Day int
	// Weekday is the zero-based weekday index within the Calendar's weekdays, or 0 when unnamed.
	Weekday int
	// WeekdayName is the current weekday's name from the Calendar, or empty when unnamed.
	WeekdayName string
	// Hour is the in-game hour within [0, HoursPerDay).
	Hour int
	// Minute is the in-game minute within [0, MinutesPerHour).
	Minute int
}

// ClockString formats the time-of-day portion of d as zero-padded "HH:MM".
func (d Date) ClockString() string {
	return fmt.Sprintf("%02d:%02d", d.Hour, d.Minute)
}

// String returns a human-readable summary of d.
func (d Date) String() string {
	switch {
	case d.Year > 0 && d.SeasonName != "" && d.WeekdayName != "":
		return fmt.Sprintf("Year %d %s Day %d %s %02d:%02d", d.Year, d.SeasonName, d.Day, d.WeekdayName, d.Hour, d.Minute)
	case d.Year > 0 && d.SeasonName != "":
		return fmt.Sprintf("Year %d %s Day %d %02d:%02d", d.Year, d.SeasonName, d.Day, d.Hour, d.Minute)
	case d.Year > 0:
		return fmt.Sprintf("Year %d Season %d Day %d %02d:%02d", d.Year, d.Season, d.Day, d.Hour, d.Minute)
	default:
		return fmt.Sprintf("Day %d %02d:%02d", d.Day, d.Hour, d.Minute)
	}
}

// Clock advances a deterministic in-game calendar without reading the device clock.
//
// Construct a Clock with [NewClock] for a full versioned [Calendar] (named seasons, weekdays, custom hours/minutes, and day start/end hours), or as a plain struct literal with DayLength and DaysPerSeason for simple 24-hour clocks.
type Clock struct {
	// DayLength is the real duration of one in-game day (or active day when a Calendar configures DayStartHour/DayEndHour).
	DayLength time.Duration
	// DaysPerSeason is the number of days before Season advances when no Calendar is attached. Zero disables rollover.
	DaysPerSeason int
	// Year is the one-based current year for Calendar clocks (0 on bare struct literals unless set).
	Year int
	// Season is the zero-based current season.
	Season int
	// Day is the one-based current day within the season.
	Day int
	// Minute is the current minute offset within the active day cycle. For a standard 24-hour day starting at 00:00, Minute is in [0, 1440). For a Calendar with DayStartHour > 0 and DayEndHour extending past midnight (for example 06:00 to 02:00), Minute lies in [DayStartHour*MinutesPerHour, EffectiveDayEndHour*MinutesPerHour) and [Clock.Now] wraps Hour modulo HoursPerDay.
	Minute int
	// Partial is the progress toward the next in-game minute. For Calendar clocks created with [NewClock], Partial is in [0, Calendar.RealPerGameMinute) in nanoseconds. For bare Clock literals without a Calendar, Partial is in [0, DayLength) as the fraction Partial/DayLength of one minute. Step keeps it so that many short steps add up to the same time as one long step, and a saved and restored clock keeps stepping as one that was never saved.
	Partial time.Duration
	// Paused stops Step, StepAtRate, and loop/scheduler hooks from advancing the clock when true.
	Paused bool
	// ProcessMode controls how the clock responds to gameloop.Loop and entities.Scheduler pause states (ProcessPausable by default, ProcessWhenPaused, or ProcessAlways).
	ProcessMode entities.ProcessMode

	calendar  *Calendar
	totalDays int64
	rt        *clockRuntime
}

// NewClock constructs a [Clock] governed by cal, starting at Year 1, Season 0, Day 1, and cal.DayStartHour:00. Passing nil uses [DefaultCalendar]. Cal is validated and cloned so later mutations to cal do not affect the clock.
func NewClock(cal *Calendar) (*Clock, error) {
	if cal == nil {
		cal = DefaultCalendar()
	}
	if err := ValidateCalendar(cal); err != nil {
		return nil, err
	}
	cp := cal.Clone()
	normalizeCalendar(cp)
	dps := 0
	if len(cp.Seasons) > 0 {
		dps = cp.Seasons[0].Days
	}
	return &Clock{
		DayLength:     cp.DayLength(),
		DaysPerSeason: dps,
		Year:          1,
		Season:        0,
		Day:           1,
		Minute:        cp.EffectiveDayStartHour() * cp.EffectiveMinutesPerHour(),
		calendar:      cp,
	}, nil
}

// Calendar returns a defensive copy of the clock's [Calendar], or nil if the clock was constructed without one.
func (c *Clock) Calendar() *Calendar {
	if c == nil || c.calendar == nil {
		return nil
	}
	return c.calendar.Clone()
}

// SetPaused pauses or resumes the clock directly.
func (c *Clock) SetPaused(paused bool) {
	if c == nil {
		return
	}
	c.Paused = paused
}

// SetProcessMode configures how the clock interacts with [gameloop.Loop] and [entities.Scheduler] pause states. Unrecognized mode values are ignored.
func (c *Clock) SetProcessMode(mode entities.ProcessMode) {
	if c == nil {
		return
	}
	switch mode {
	case entities.ProcessPausable, entities.ProcessWhenPaused, entities.ProcessAlways:
		c.ProcessMode = mode
	}
}

func (c Clock) minutesPerHour() int {
	if c.calendar != nil {
		return c.calendar.EffectiveMinutesPerHour()
	}
	return defaultMinutesPerHour
}

func (c Clock) hoursPerDay() int {
	if c.calendar != nil {
		return c.calendar.EffectiveHoursPerDay()
	}
	return defaultHoursPerDay
}

func (c Clock) minutesPerDay() int {
	return c.hoursPerDay() * c.minutesPerHour()
}

func (c Clock) dayStartMin() int {
	if c.calendar != nil {
		return c.calendar.EffectiveDayStartHour() * c.calendar.EffectiveMinutesPerHour()
	}
	return 0
}

func (c Clock) dayEndMin() int {
	if c.calendar != nil {
		return c.calendar.EffectiveDayEndHour() * c.calendar.EffectiveMinutesPerHour()
	}
	return defaultHoursPerDay * defaultMinutesPerHour
}

func (c Clock) activeDayMinutes() int {
	return c.dayEndMin() - c.dayStartMin()
}

func (c Clock) currentSeasonDays() int {
	if c.calendar != nil && len(c.calendar.Seasons) > 0 {
		idx := c.Season % len(c.calendar.Seasons)
		if idx < 0 {
			idx += len(c.calendar.Seasons)
		}
		return c.calendar.Seasons[idx].Days
	}
	return c.DaysPerSeason
}

func (c Clock) dateAt(year, season, day, minute int, totalDays int64) Date {
	mph := c.minutesPerHour()
	mpd := c.minutesPerDay()
	wrapped := minute % mpd
	if wrapped < 0 {
		wrapped += mpd
	}
	d := Date{
		Year:   year,
		Season: season,
		Day:    day,
		Hour:   wrapped / mph,
		Minute: wrapped % mph,
	}
	if c.calendar != nil {
		if n := len(c.calendar.Seasons); n > 0 {
			idx := season % n
			if idx < 0 {
				idx += n
			}
			d.Season = idx
			d.SeasonName = c.calendar.Seasons[idx].Name
		}
		if n := len(c.calendar.Weekdays); n > 0 {
			wd := int(totalDays % int64(n))
			if wd < 0 {
				wd += n
			}
			d.Weekday = wd
			d.WeekdayName = c.calendar.Weekdays[wd]
		}
	}
	return d
}

// Now returns the current in-game date and time.
func (c Clock) Now() Date {
	return c.dateAt(c.Year, c.Season, c.Day, c.Minute, c.totalDays)
}

// TimeOfDay returns the continuous fractional hour of day in [0, HoursPerDay), including sub-minute progress from Partial, for smooth day-night lighting interpolation.
func (c *Clock) TimeOfDay() float64 {
	if c == nil {
		return 0
	}
	mph := float64(c.minutesPerHour())
	hpd := float64(c.hoursPerDay())
	mpd := float64(c.minutesPerDay())
	wrapped := math.Mod(float64(c.Minute), mpd)
	if wrapped < 0 {
		wrapped += mpd
	}
	var fracMin float64
	if c.calendar != nil && c.calendar.RealPerGameMinute > 0 {
		if c.Partial > 0 {
			fracMin = float64(c.Partial) / float64(c.calendar.RealPerGameMinute)
		}
	} else if c.DayLength > 0 && c.Partial > 0 {
		fracMin = float64(c.Partial) / float64(c.DayLength)
	}
	if fracMin < 0 || math.IsNaN(fracMin) || math.IsInf(fracMin, 0) {
		fracMin = 0
	} else if fracMin >= 1 {
		fracMin = math.Nextafter(1, 0)
	}
	hour := (wrapped + fracMin) / mph
	hour = math.Mod(hour, hpd)
	if hour <= 0 || hour >= hpd || math.IsNaN(hour) || math.IsInf(hour, 0) {
		return 0
	}
	return hour
}

// Step advances the clock by dt. Non-positive durations, nil or paused clocks, and clocks without a positive DayLength / RealPerGameMinute are ignored. Time shorter than an in-game minute is kept in Partial rather than dropped, so many short steps advance the clock as far as one step of their total length.
func (c *Clock) Step(dt time.Duration) {
	if c == nil || c.Paused || dt <= 0 {
		return
	}
	if c.calendar != nil {
		c.stepCalendar(dt)
		return
	}
	c.stepLegacy(dt)
}

// StepForPauseState advances the clock by dt when !c.Paused and c.ProcessMode runs under the given paused state:
// ProcessPausable runs when !paused, ProcessWhenPaused runs when paused, and ProcessAlways runs in both states.
func (c *Clock) StepForPauseState(paused bool, dt time.Duration) {
	if c == nil || c.Paused || dt <= 0 {
		return
	}
	if !modeRunsIn(c.ProcessMode, paused) {
		return
	}
	c.Step(dt)
}

// StepPaused advances the clock by dt for a paused simulation step (matching [entities.Scheduler.StepPaused] and [gameloop.Loop.PausedUpdate]): it advances only when ProcessMode is ProcessWhenPaused or ProcessAlways.
func (c *Clock) StepPaused(dt time.Duration) {
	c.StepForPauseState(true, dt)
}

// StepAtRate advances the clock by one fixed step at rate Hz (exact 1/rate seconds), tracking any sub-nanosecond rational remainder so 30 Hz and 60 Hz loops stay in exact nanosecond agreement.
func (c *Clock) StepAtRate(rate int) {
	if c == nil || c.Paused || rate <= 0 {
		return
	}
	const secondNanos = int64(time.Second)
	den := int64(rate)
	base := secondNanos / den
	rem := secondNanos % den
	if rem == 0 {
		c.Step(time.Duration(base))
		return
	}
	rt := c.ensureRuntime()
	if rt.subDen <= 0 {
		rt.subDen = den
		rt.subNum = 0
	} else if rt.subDen != den {
		if rt.subNum < 0 || rt.subNum >= rt.subDen {
			rt.subNum = 0
		}
		hi, lo := bits.Mul64(uint64(rt.subNum), uint64(den))
		q, _ := bits.Div64(hi, lo, uint64(rt.subDen))
		rt.subNum = int64(q)
		rt.subDen = den
	}
	if rt.subNum < 0 || rt.subNum >= rt.subDen {
		rt.subNum = 0
	}
	sum := uint64(rt.subNum) + uint64(rem)
	if sum >= uint64(rt.subDen) {
		sum -= uint64(rt.subDen)
		base++
	}
	rt.subNum = int64(sum)
	c.Step(time.Duration(base))
}

// AttachLoop connects c to l's fixed update streams using exact rational step accounting (1/l.StepRate() seconds per step), honoring c.Paused and c.ProcessMode across l.Update, l.PausedUpdate, and l.RealUpdate. Calling the returned detach function restores l's prior callbacks.
func (c *Clock) AttachLoop(l *gameloop.Loop) (detach func()) {
	if c == nil || l == nil {
		return func() {}
	}
	prevUpdate := l.Update
	prevPaused := l.PausedUpdate
	prevReal := l.RealUpdate

	l.Update = func(dt time.Duration) {
		if !c.Paused && c.ProcessMode == entities.ProcessPausable {
			c.StepAtRate(l.StepRate())
		}
		if prevUpdate != nil {
			prevUpdate(dt)
		}
	}
	l.PausedUpdate = func(dt time.Duration) {
		if !c.Paused && c.ProcessMode == entities.ProcessWhenPaused {
			c.StepAtRate(l.StepRate())
		}
		if prevPaused != nil {
			prevPaused(dt)
		}
	}
	l.RealUpdate = func(dt time.Duration) {
		if !c.Paused && c.ProcessMode == entities.ProcessAlways {
			c.StepAtRate(l.StepRate())
		}
		if prevReal != nil {
			prevReal(dt)
		}
	}

	detached := false
	return func() {
		if detached {
			return
		}
		detached = true
		l.Update = prevUpdate
		l.PausedUpdate = prevPaused
		l.RealUpdate = prevReal
	}
}

// RegisterSystem registers c as a named system on s with [entities.Mode](c.ProcessMode) plus any extra opts.
func (c *Clock) RegisterSystem(s *entities.Scheduler, name string, opts ...entities.SystemOption) error {
	if c == nil {
		return fmt.Errorf("gametime: nil clock")
	}
	if s == nil {
		return fmt.Errorf("gametime: nil scheduler")
	}
	allOpts := make([]entities.SystemOption, 0, len(opts)+1)
	allOpts = append(allOpts, entities.Mode(c.ProcessMode))
	allOpts = append(allOpts, opts...)
	return s.AddSystem(name, func(_ *entities.World, dt time.Duration) {
		c.Step(dt)
	}, allOpts...)
}

func modeRunsIn(mode entities.ProcessMode, paused bool) bool {
	if paused {
		return mode == entities.ProcessWhenPaused || mode == entities.ProcessAlways
	}
	return mode == entities.ProcessPausable || mode == entities.ProcessAlways
}

func (c *Clock) stepLegacy(dt time.Duration) {
	if c.DayLength <= 0 {
		return
	}
	day := uint64(c.DayLength)
	partial := c.Partial % c.DayLength
	if partial < 0 {
		partial += c.DayLength
	}
	days := uint64(dt) / day
	// rest*1440 + partial < day*1441, so the quotient fits and Div64 cannot panic.
	hi, lo := bits.Mul64(uint64(dt)%day, 1440)
	lo, carry := bits.Add64(lo, uint64(partial), 0)
	minutes, rem := bits.Div64(hi+carry, lo, day)
	c.advanceMinutes(days, minutes, time.Duration(rem), true)
}

func (c *Clock) stepCalendar(dt time.Duration) {
	perMin := c.calendar.RealPerGameMinute
	if perMin <= 0 {
		return
	}
	partial := c.Partial % perMin
	if partial < 0 {
		partial += perMin
	}
	// Both dt and partial fit in non-negative int64 and partial < perMin, so dt + partial < 2^64.
	total := uint64(dt) + uint64(partial)
	totalMinutes := total / uint64(perMin)
	rem := time.Duration(total % uint64(perMin))
	active := uint64(c.activeDayMinutes())
	days := totalMinutes / active
	minutes := totalMinutes % active
	c.advanceMinutes(days, minutes, rem, true)
}

// SkipTo advances to the next occurrence of hour:00, or to that hour today when it has not passed yet. Invalid hours outside [0, HoursPerDay) or outside the Calendar's active day window are ignored. Events crossed between the current time and the destination fire once per crossing in chronological order.
func (c *Clock) SkipTo(hour int) {
	c.SkipToTime(hour, 0)
}

// SkipToTime advances to the next occurrence of hour:minute, or to that time today when it has not passed yet. Invalid times outside the active day window are ignored.
func (c *Clock) SkipToTime(hour, minute int) {
	if c == nil {
		return
	}
	hours := c.hoursPerDay()
	mph := c.minutesPerHour()
	if hour < 0 || hour >= hours || minute < 0 || minute >= mph {
		return
	}
	targetMin, ok := c.resolveActiveMinute(hour, minute, false)
	if !ok {
		return
	}
	startMin := c.dayStartMin()
	endMin := c.dayEndMin()
	active := endMin - startMin
	if c.Minute < startMin || c.Minute > endMin {
		c.Minute = startMin
	}
	var deltaMinutes uint64
	if targetMin <= c.Minute {
		deltaMinutes = uint64((endMin - c.Minute) + (targetMin - startMin))
	} else {
		deltaMinutes = uint64(targetMin - c.Minute)
	}
	days := deltaMinutes / uint64(active)
	mins := deltaMinutes % uint64(active)
	if c.rt != nil {
		c.rt.generation++
	}
	c.advanceMinutes(days, mins, 0, false)
}

// SkipDays advances the clock by days whole active days, preserving the time of day and clearing Partial. Non-positive values or a nil clock are ignored. Every event crossed fires once per crossing.
func (c *Clock) SkipDays(days int) {
	if c == nil || days <= 0 {
		return
	}
	if c.rt != nil {
		c.rt.generation++
	}
	c.advanceMinutes(uint64(days), 0, 0, false)
}

// resolveActiveMinute maps wall clock (hour, minute) into the active day range [startMin, endMin) (or [startMin, endMin] when allowDayEnd is true and the day is shorter than a full clock cycle).
func (c Clock) resolveActiveMinute(hour, minute int, allowDayEnd bool) (int, bool) {
	mph := c.minutesPerHour()
	mpd := c.minutesPerDay()
	startMin := c.dayStartMin()
	endMin := c.dayEndMin()
	raw := hour*mph + minute
	if raw >= startMin && raw < endMin {
		return raw, true
	}
	if allowDayEnd && raw == endMin && endMin-startMin < mpd {
		return endMin, true
	}
	shifted := raw + mpd
	if shifted >= startMin && shifted < endMin {
		return shifted, true
	}
	if allowDayEnd && shifted == endMin && endMin-startMin < mpd {
		return endMin, true
	}
	return 0, false
}

// advanceMinutes moves the clock forward by (days whole active days + extraMinutes), sets Partial to newPartial, dispatches all crossed events once per crossing in chronological order, and syncs any bound flow.Vars.
func (c *Clock) advanceMinutes(days, extraMinutes uint64, newPartial time.Duration, stopOnPause bool) {
	startMin := c.dayStartMin()
	endMin := c.dayEndMin()
	active := uint64(endMin - startMin)
	if active == 0 {
		return
	}
	if c.rt != nil && c.rt.dispatchDepth > 0 {
		c.rt.generation++
	}
	if c.Minute < startMin {
		c.Minute = startMin
	}

	// Fold extraMinutes that cross day boundaries into days + finalMin.
	offset := uint64(c.Minute - startMin)
	sumOffset := offset + extraMinutes
	extraDays := sumOffset / active
	finalMin := startMin + int(sumOffset%active)

	totalDaysDelta := days
	if extraDays > math.MaxUint64-totalDaysDelta {
		totalDaysDelta = math.MaxUint64
	} else {
		totalDaysDelta += extraDays
	}

	if totalDaysDelta == 0 && finalMin == c.Minute {
		c.Partial = newPartial
		return
	}

	if c.rt == nil || !c.rt.hasEvents() {
		c.advanceFast(totalDaysDelta, finalMin, newPartial)
		c.syncBoundVars()
		return
	}

	c.advanceWithEvents(totalDaysDelta, finalMin, newPartial, stopOnPause)
}

func (c *Clock) advanceFast(daysDelta uint64, finalMin int, newPartial time.Duration) {
	if daysDelta > 0 {
		c.addDaysFast(daysDelta)
	}
	c.Minute = finalMin
	c.Partial = newPartial
	if c.calendar == nil {
		c.normalizeLegacy()
	}
}

func addIntSaturating(cur int, delta uint64) int {
	if cur < 0 {
		neg := uint64(-(int64(cur) + 1)) + 1
		if delta < neg {
			return cur + int(delta)
		}
		delta -= neg
		cur = 0
	}
	if delta > uint64(math.MaxInt-cur) {
		return math.MaxInt
	}
	return cur + int(delta)
}

func (c *Clock) addDaysFast(daysDelta uint64) {
	const maxSafeInt64 = uint64(math.MaxInt64)
	if daysDelta > maxSafeInt64-uint64(max(0, c.totalDays)) {
		c.totalDays = math.MaxInt64
	} else {
		c.totalDays += int64(daysDelta)
	}

	if c.calendar != nil && len(c.calendar.Seasons) > 0 {
		seasons := c.calendar.Seasons
		if c.Season < 0 || c.Season >= len(seasons) {
			c.Season = ((c.Season % len(seasons)) + len(seasons)) % len(seasons)
		}
		if c.Day < 1 {
			c.Day = 1
		} else if c.Day > seasons[c.Season].Days {
			c.Day = seasons[c.Season].Days
		}
		yearDays := uint64(c.calendar.YearDays())
		if yearDays > 0 {
			fullYears := daysDelta / yearDays
			remDays := daysDelta % yearDays
			if fullYears > 0 {
				c.Year = addIntSaturating(c.Year, fullYears)
			}
			for remDays > 0 {
				sDays := uint64(seasons[c.Season].Days)
				leftInSeason := sDays - uint64(c.Day)
				if remDays <= leftInSeason {
					c.Day += int(remDays)
					remDays = 0
				} else {
					remDays -= leftInSeason + 1
					c.Day = 1
					c.Season++
					if c.Season >= len(seasons) {
						c.Season = 0
						if c.Year < math.MaxInt {
							c.Year++
						}
					}
				}
			}
			c.DaysPerSeason = seasons[c.Season].Days
		}
		return
	}

	if c.DaysPerSeason > 0 {
		if c.Day <= 0 {
			var need uint64
			if c.Day == 0 {
				need = 1
			} else {
				need = uint64(-(int64(c.Day) + 1)) + 2
			}
			if daysDelta <= need {
				c.Day = addIntSaturating(c.Day, daysDelta)
				return
			}
			daysDelta -= need
			c.Day = 1
		}
		dps := uint64(c.DaysPerSeason)
		zeroBased := uint64(c.Day - 1)
		if daysDelta > math.MaxUint64-zeroBased {
			daysDelta = math.MaxUint64 - zeroBased
		}
		total := zeroBased + daysDelta
		seasonAdd := total / dps
		c.Day = int(total%dps) + 1
		c.Season = addIntSaturating(c.Season, seasonAdd)
		return
	}

	c.Day = addIntSaturating(c.Day, daysDelta)
}

// stepOneDay rolls the clock forward by exactly one day to dayStartMin and reports whether the season rolled over.
func (c *Clock) stepOneDay() (seasonChanged bool) {
	if c.totalDays < math.MaxInt64 {
		c.totalDays++
	}
	c.Minute = c.dayStartMin()
	if c.calendar != nil && len(c.calendar.Seasons) > 0 {
		seasons := c.calendar.Seasons
		if c.Season < 0 || c.Season >= len(seasons) {
			c.Season = ((c.Season % len(seasons)) + len(seasons)) % len(seasons)
		}
		c.Day++
		if c.Day > seasons[c.Season].Days {
			c.Day = 1
			c.Season++
			if c.Season >= len(seasons) {
				c.Season = 0
				if c.Year < math.MaxInt {
					c.Year++
				}
			}
			c.DaysPerSeason = seasons[c.Season].Days
			return true
		}
		return false
	}
	if c.Day < math.MaxInt {
		c.Day++
	}
	if c.DaysPerSeason > 0 && c.Day > c.DaysPerSeason {
		c.Day = 1
		if c.Season < math.MaxInt {
			c.Season++
		}
		return true
	}
	return false
}

func (c *Clock) normalizeLegacy() {
	for c.Minute >= 1440 {
		c.Minute -= 1440
		if c.Day < math.MaxInt {
			c.Day++
		}
	}
	if c.DayLength <= 0 {
		c.DayLength = 24 * time.Hour
	}
	if c.DaysPerSeason > 0 {
		for c.Day > c.DaysPerSeason {
			c.Day -= c.DaysPerSeason
			if c.Season < math.MaxInt {
				c.Season++
			}
		}
	}
}
