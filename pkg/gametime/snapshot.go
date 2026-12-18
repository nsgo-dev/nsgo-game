package gametime

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

// SnapshotVersion is the schema version written and read by [Clock.Snapshot] and [Clock.Restore].
const SnapshotVersion = 1

// ErrInvalidSnapshot reports a malformed or out-of-range [Snapshot] passed to [Clock.Restore].
var ErrInvalidSnapshot = errors.New("gametime: invalid snapshot")

// Snapshot is a plain JSON- and YAML-serializable capture of a [Clock]'s full deterministic state. Restoring a Snapshot resumes stepping at the exact nanosecond progress, date, weekday alignment, pause state, and process mode without firing events for the restored timestamp.
type Snapshot struct {
	// Version is SnapshotVersion (1).
	Version int `json:"version" yaml:"version"`
	// Year is the one-based calendar year (or 0 on legacy bare clocks).
	Year int `json:"year" yaml:"year"`
	// Season is the zero-based season index.
	Season int `json:"season" yaml:"season"`
	// Day is the one-based day within the current season.
	Day int `json:"day" yaml:"day"`
	// Minute is the current minute offset within the active day.
	Minute int `json:"minute" yaml:"minute"`
	// PartialNanos is the sub-minute accumulator (Clock.Partial) in nanoseconds.
	PartialNanos int64 `json:"partialNanos,omitempty" yaml:"partialNanos,omitempty"`
	// TotalDays is the monotonic zero-based day count used for weekday and Every(days) alignment.
	TotalDays int64 `json:"totalDays,omitempty" yaml:"totalDays,omitempty"`
	// Paused records Clock.Paused.
	Paused bool `json:"paused,omitempty" yaml:"paused,omitempty"`
	// ProcessMode records Clock.ProcessMode when non-default ("when_paused" or "always").
	ProcessMode string `json:"processMode,omitempty" yaml:"processMode,omitempty"`
	// SubStepNum is the numerator of the rational sub-nanosecond accumulator used by StepAtRate and AttachLoop.
	SubStepNum int64 `json:"subStepNum,omitempty" yaml:"subStepNum,omitempty"`
	// SubStepDen is the denominator of the rational sub-nanosecond accumulator used by StepAtRate and AttachLoop.
	SubStepDen int64 `json:"subStepDen,omitempty" yaml:"subStepDen,omitempty"`
}

// Snapshot captures c's deterministic state into a plain value suitable for JSON or YAML save slots.
func (c *Clock) Snapshot() Snapshot {
	snap := Snapshot{Version: SnapshotVersion}
	if c == nil {
		return snap
	}
	snap.Year = c.Year
	snap.Season = c.Season
	snap.Day = c.Day
	snap.Minute = c.Minute
	snap.PartialNanos = int64(c.Partial)
	snap.TotalDays = c.totalDays
	snap.Paused = c.Paused
	if c.ProcessMode != entities.ProcessPausable {
		snap.ProcessMode = c.ProcessMode.String()
	}
	if c.rt != nil && c.rt.subDen > 0 && c.rt.subNum > 0 {
		snap.SubStepNum = c.rt.subNum
		snap.SubStepDen = c.rt.subDen
	}
	return snap
}

// Restore validates snap against c's calendar rules and replaces c's state atomically without firing events. Bound [flow.Vars] stores are synchronized to the restored date. If validation fails, c is left untouched and an error wrapping [ErrInvalidSnapshot] is returned.
func (c *Clock) Restore(snap Snapshot) error {
	if c == nil {
		return fmt.Errorf("%w: nil clock", ErrInvalidSnapshot)
	}
	if snap.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d (want %d)", ErrInvalidSnapshot, snap.Version, SnapshotVersion)
	}
	mode, err := parseProcessMode(snap.ProcessMode)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if snap.Season < 0 {
		return fmt.Errorf("%w: negative season %d", ErrInvalidSnapshot, snap.Season)
	}
	if snap.Day < 1 {
		return fmt.Errorf("%w: day must be >= 1, got %d", ErrInvalidSnapshot, snap.Day)
	}
	if snap.TotalDays < 0 {
		return fmt.Errorf("%w: negative totalDays %d", ErrInvalidSnapshot, snap.TotalDays)
	}
	if c.calendar != nil {
		if snap.Year < 1 {
			return fmt.Errorf("%w: year must be >= 1, got %d", ErrInvalidSnapshot, snap.Year)
		}
		if len(c.calendar.Seasons) > 0 {
			if snap.Season >= len(c.calendar.Seasons) {
				return fmt.Errorf("%w: season %d out of range [0, %d)", ErrInvalidSnapshot, snap.Season, len(c.calendar.Seasons))
			}
			maxDay := c.calendar.Seasons[snap.Season].Days
			if snap.Day > maxDay {
				return fmt.Errorf("%w: day %d exceeds season %q length %d", ErrInvalidSnapshot, snap.Day, c.calendar.Seasons[snap.Season].Name, maxDay)
			}
		}
	} else {
		if snap.Year < 0 {
			return fmt.Errorf("%w: negative year %d", ErrInvalidSnapshot, snap.Year)
		}
		if c.DaysPerSeason > 0 && snap.Day > c.DaysPerSeason {
			return fmt.Errorf("%w: day %d exceeds DaysPerSeason %d", ErrInvalidSnapshot, snap.Day, c.DaysPerSeason)
		}
	}
	startMin := c.dayStartMin()
	endMin := c.dayEndMin()
	if snap.Minute < startMin || snap.Minute > endMin {
		return fmt.Errorf("%w: minute %d outside active day [%d, %d]", ErrInvalidSnapshot, snap.Minute, startMin, endMin)
	}
	if snap.PartialNanos < 0 {
		return fmt.Errorf("%w: negative partialNanos %d", ErrInvalidSnapshot, snap.PartialNanos)
	}
	if snap.Minute == endMin && snap.PartialNanos > 0 {
		return fmt.Errorf("%w: partialNanos %d must be 0 at day end minute %d", ErrInvalidSnapshot, snap.PartialNanos, endMin)
	}
	if c.calendar != nil && c.calendar.RealPerGameMinute > 0 {
		if snap.PartialNanos >= int64(c.calendar.RealPerGameMinute) {
			return fmt.Errorf("%w: partialNanos %d >= realPerGameMinute %d", ErrInvalidSnapshot, snap.PartialNanos, c.calendar.RealPerGameMinute)
		}
	} else if c.DayLength > 0 && snap.PartialNanos >= int64(c.DayLength) {
		return fmt.Errorf("%w: partialNanos %d >= DayLength %d", ErrInvalidSnapshot, snap.PartialNanos, c.DayLength)
	}
	if snap.SubStepDen < 0 || snap.SubStepNum < 0 || (snap.SubStepDen == 0 && snap.SubStepNum != 0) || (snap.SubStepDen > 0 && snap.SubStepNum >= snap.SubStepDen) {
		return fmt.Errorf("%w: invalid sub-step fraction %d/%d", ErrInvalidSnapshot, snap.SubStepNum, snap.SubStepDen)
	}

	c.Year = snap.Year
	c.Season = snap.Season
	c.Day = snap.Day
	c.Minute = snap.Minute
	c.Partial = time.Duration(snap.PartialNanos)
	c.totalDays = snap.TotalDays
	c.Paused = snap.Paused
	c.ProcessMode = mode
	if c.calendar != nil && len(c.calendar.Seasons) > 0 {
		c.DaysPerSeason = c.calendar.Seasons[c.Season].Days
	}
	if c.rt != nil || snap.SubStepDen > 0 {
		rt := c.ensureRuntime()
		rt.generation++
		rt.hasDayEndDay = false
		rt.lastDayEndDay = 0
		rt.subNum = snap.SubStepNum
		rt.subDen = snap.SubStepDen
		rt.realignEveryListeners(c.totalDays)
	}
	c.syncBoundVars()
	return nil
}

func parseProcessMode(name string) (entities.ProcessMode, error) {
	switch name {
	case "", "pausable":
		return entities.ProcessPausable, nil
	case "when_paused":
		return entities.ProcessWhenPaused, nil
	case "always":
		return entities.ProcessAlways, nil
	default:
		return entities.ProcessPausable, fmt.Errorf("unknown processMode %q", name)
	}
}
