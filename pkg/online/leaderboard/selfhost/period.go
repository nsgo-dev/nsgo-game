package selfhost

import (
	"slices"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

// AllTimePeriod is the ID of an all-time board's only period.
const AllTimePeriod = "all"

// periodLayout is the form of a daily or weekly board's period ID: the board's local start date.
const periodLayout = "2006-01-02"

// monthLayout is the form of a monthly board's period ID: the board's local start month.
const monthLayout = "2006-01"

// Period is one stretch of a board between resets.
type Period struct {
	// ID names the period: AllTimePeriod for an all-time board, otherwise the board's local start date (UTC by default), such as "2026-11-23" or "2026-11".
	ID string
	// Start is when the period starts (UTC instant); zero for an all-time board.
	Start time.Time
	// End is when the next period starts (UTC instant); zero for an all-time board.
	End time.Time
}

// scheduleReset returns the wall-clock schedule.Reset that drives a resetting board's periods.
func (b Board) scheduleReset() schedule.Reset {
	var every schedule.Cadence
	switch b.Reset {
	case Daily:
		every = schedule.EveryDay
	case Weekly:
		every = schedule.EveryWeek
	case Monthly:
		every = schedule.EveryMonth
	}
	name := b.Name
	if name == "" {
		name = "board"
	}
	return schedule.Reset{
		Name:  name,
		Every: every,
		On:    b.WeekStart,
		At:    b.At,
		TZ:    b.TZ,
	}
}

func fromSchedulePeriod(p schedule.Period) Period {
	return Period{
		ID:    p.ID,
		Start: p.Start.UTC(),
		End:   p.End.UTC(),
	}
}

// periodAt returns the board's period that holds t.
func (b Board) periodAt(t time.Time) Period {
	if b.Reset == AllTime {
		return Period{ID: AllTimePeriod}
	}
	p, err := b.scheduleReset().Period(t)
	if err != nil {
		return Period{}
	}
	return fromSchedulePeriod(p)
}

// previous returns the period k periods before p on a resetting board.
func (b Board) previous(p Period, k int) Period {
	if b.Reset == AllTime || k <= 0 {
		return p
	}
	prev, err := b.scheduleReset().Previous(schedule.Period{
		ID:    p.ID,
		Start: p.Start,
		End:   p.End,
	}, k)
	if err != nil {
		return Period{}
	}
	return fromSchedulePeriod(prev)
}

// aligned returns the board's period with ID id, and reports whether id names one: AllTimePeriod on an all-time board, otherwise a date a period starts on under the board's reset and weekStart. A period stored under another reset or weekStart does not align.
func (b Board) aligned(id string) (Period, bool) {
	if b.Reset == AllTime {
		return Period{ID: AllTimePeriod}, id == AllTimePeriod
	}
	p, ok := b.scheduleReset().ParsePeriod(id)
	if !ok {
		return Period{}, false
	}
	return fromSchedulePeriod(p), true
}

// The methods below are the board's periods with its manual resets: a reset at r ends the period in force at r and begins one with ID resetPeriodID(r) that runs to the end of the period the board's reset would have ended anyway. All-time boards have no manual resets. b.mu must be held.

// periodAt returns the board's period that holds t.
func (b *board) periodAt(t time.Time) Period {
	p := b.def.periodAt(t)
	if len(b.resets) == 0 || b.def.Reset == AllTime {
		return p
	}
	// i is the first reset after t.
	i := sort.Search(len(b.resets), func(i int) bool { return b.resets[i].After(t) })
	if i > 0 && !b.resets[i-1].Before(p.Start) {
		r := b.resets[i-1]
		p = Period{ID: resetPeriodID(r), Start: r, End: p.End}
	}
	if i < len(b.resets) && b.resets[i].Before(p.End) {
		p.End = b.resets[i]
	}
	return p
}

// previous returns the period k periods before p.
func (b *board) previous(p Period, k int) Period {
	if len(b.resets) == 0 {
		return b.def.previous(p, k)
	}
	for ; k > 0; k-- {
		p = b.periodAt(p.Start.Add(-time.Nanosecond))
	}
	return p
}

// oldestKept returns the start of the earliest period the board keeps readable while cur is its current period.
func (b *board) oldestKept(cur Period) time.Time {
	return b.previous(cur, b.def.keep()).Start
}

// aligned returns the board's period with ID id, and reports whether id names one: one the board's reset and weekStart begin, or one a manual reset of the board began.
func (b *board) aligned(id string) (Period, bool) {
	if b.def.Reset != AllTime {
		if r, ok := parseResetPeriodID(id); ok {
			if _, found := slices.BinarySearchFunc(b.resets, r, time.Time.Compare); found {
				return b.periodAt(r), true
			}
			return Period{}, false
		}
	}
	p, ok := b.def.aligned(id)
	if !ok || len(b.resets) == 0 || b.def.Reset == AllTime {
		return p, ok
	}
	// A manual reset may have cut the period short, or, at its very start, replaced it.
	q := b.periodAt(p.Start)
	return q, q.ID == id
}

// readable returns the period of the board that query names, given the current period: "" or "current", "previous", or a period ID still kept. It reports false when the board has no such period, or no longer keeps it.
func (b *board) readable(query string, cur Period) (Period, bool) {
	switch query {
	case "", "current", cur.ID:
		return cur, true
	case "previous":
		if b.def.Reset == AllTime {
			return Period{}, false
		}
		return b.previous(cur, 1), true
	}
	if b.def.Reset == AllTime {
		return Period{}, false
	}
	p, ok := b.aligned(query)
	if !ok || !p.Start.Before(cur.Start) || p.Start.Before(b.oldestKept(cur)) {
		return Period{}, false
	}
	return p, true
}

// expired reports whether id names a period of the board that starts before oldest, the start of the earliest period the board keeps. Only such a period may be dropped from the store: one that does not align, or one later than the current period because the clock was behind, is left alone.
func (b *board) expired(id string, oldest time.Time) bool {
	if b.def.Reset == AllTime {
		return false
	}
	p, ok := b.aligned(id)
	return ok && p.Start.Before(oldest)
}
