package gametime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// ScheduleFormatVersion is the schema version of daily schedule YAML files read by [ParseSchedules] and written by [EncodeSchedules].
	ScheduleFormatVersion = 1

	// ScheduleSchemaURL is where the JSON Schema of version 1 daily schedule files is published.
	ScheduleSchemaURL = "https://nsgo.games/schemas/schedules.v1.json"

	fixSchedule     = "write the schedule book as version: 1 YAML with actors and ordered entries ({at, days, season, place, activity})"
	fixReadSchedule = "check that the schedule file exists and is readable"
)

// ErrInvalidSchedule reports that a YAML schedule document breaks the schema: a wrong version, missing or duplicate actor IDs, empty entry lists, malformed times, duplicate days, or missing places.
var ErrInvalidSchedule = errors.New("gametime: invalid schedule")

// ScheduleEntry is one scheduled time slot for an actor (NPC routine or shop hours).
type ScheduleEntry struct {
	// At is the start time in zero-padded "HH:MM" 24-hour form (for example "08:00" or "17:30").
	At string `yaml:"at" schema:"required"`
	// Days optionally restricts this entry to matching weekday names (for example ["mon", "tue", "wed", "thu", "fri"]) or one-based day-of-season numbers written as decimal strings (for example "1", "15"). Empty matches every day.
	Days []string `yaml:"days,omitempty,flow"`
	// Season optionally restricts this entry to a named season (for example "summer"). Empty matches every season.
	Season string `yaml:"season,omitempty"`
	// Place is the location identifier where the actor is during this entry (for example "bakery" or "home").
	Place string `yaml:"place" schema:"required"`
	// Activity describes what the actor is doing during this entry (for example "open", "work", "sleep").
	Activity string `yaml:"activity,omitempty"`
}

// ActorSchedule is one actor's ordered list of daily schedule entries.
type ActorSchedule struct {
	// Actor uniquely identifies the NPC, shop, or building within the [ScheduleBook].
	Actor string `yaml:"actor" schema:"required"`
	// Entries lists the actor's schedule entries in evaluation order. At least one entry is required.
	Entries []ScheduleEntry `yaml:"entries" schema:"required"`
}

// ScheduleBook is the root of a versioned YAML daily schedules file.
type ScheduleBook struct {
	// Version is the schema version; it must equal ScheduleFormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Actors lists each actor's daily schedule in declaration order.
	Actors []ActorSchedule `yaml:"actors,omitempty"`
}

// ParseSchedules decodes and validates a versioned YAML daily schedules file. Unknown fields and trailing YAML documents are refused. Errors are *loaderr.Error values wrapping [ErrInvalidSchedule].
func ParseSchedules(data []byte) (*ScheduleBook, error) {
	book, err := parseSchedules(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixSchedule)
	}
	return book, nil
}

func parseSchedules(data []byte) (*ScheduleBook, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fixSchedule, "%w: empty document", ErrInvalidSchedule)
		e.Line = 1
		return nil, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var book ScheduleBook
	if err := dec.Decode(&book); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidSchedule, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the schedule file; remove the trailing --- document", "%w: unexpected trailing YAML document", ErrInvalidSchedule)
		}
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidSchedule, err)
	}
	if err := ValidateSchedules(&book); err != nil {
		return nil, err
	}
	normalizeScheduleBook(&book)
	return &book, nil
}

func normalizeScheduleBook(b *ScheduleBook) {
	if len(b.Actors) == 0 {
		b.Actors = nil
		return
	}
	for i := range b.Actors {
		for j := range b.Actors[i].Entries {
			if len(b.Actors[i].Entries[j].Days) == 0 {
				b.Actors[i].Entries[j].Days = nil
			}
		}
	}
}

// LoadSchedulesFS reads and parses the YAML schedule book at name in fsys. Errors are *loaderr.Error values naming name.
func LoadSchedulesFS(fsys fs.FS, name string) (*ScheduleBook, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("gametime: read %s: %w", name, err), name, nil, fixReadSchedule)
	}
	book, err := ParseSchedules(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return book, nil
}

// EncodeSchedules validates b and writes it in canonical deterministic YAML (2-space indentation, fixed field order, flow-style days).
func EncodeSchedules(b *ScheduleBook) ([]byte, error) {
	if err := ValidateSchedules(b); err != nil {
		return nil, err
	}
	cp := cloneScheduleBook(b)
	normalizeScheduleBook(cp)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("gametime: encode schedules: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gametime: encode schedules: %w", err)
	}
	return buf.Bytes(), nil
}

func cloneScheduleBook(b *ScheduleBook) *ScheduleBook {
	if b == nil {
		return nil
	}
	cp := &ScheduleBook{Version: b.Version}
	if len(b.Actors) > 0 {
		cp.Actors = make([]ActorSchedule, len(b.Actors))
		for i, a := range b.Actors {
			cp.Actors[i].Actor = a.Actor
			if len(a.Entries) > 0 {
				cp.Actors[i].Entries = make([]ScheduleEntry, len(a.Entries))
				for j, e := range a.Entries {
					eCopy := e
					if len(e.Days) > 0 {
						eCopy.Days = slices.Clone(e.Days)
					} else {
						eCopy.Days = nil
					}
					cp.Actors[i].Entries[j] = eCopy
				}
			}
		}
	}
	return cp
}

// ValidateSchedules checks b against the version 1 schedule schema. Errors are *loaderr.Error values wrapping [ErrInvalidSchedule].
func ValidateSchedules(b *ScheduleBook) error {
	return validateScheduleBook(b, nil)
}

// ValidateWithCalendar validates b against both the schedule schema and cal's declared seasons, weekdays, hour/minute bounds, and active day window.
func (b *ScheduleBook) ValidateWithCalendar(cal *Calendar) error {
	if err := ValidateCalendar(cal); err != nil {
		return err
	}
	return validateScheduleBook(b, cal)
}

func validateScheduleBook(b *ScheduleBook, cal *Calendar) error {
	if b == nil {
		return loaderr.Errorf("", fixSchedule, "%w: nil schedule book", ErrInvalidSchedule)
	}
	if b.Version != ScheduleFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ScheduleFormatVersion), "%w: unsupported version %d (want %d)", ErrInvalidSchedule, b.Version, ScheduleFormatVersion)
	}
	hours := defaultHoursPerDay
	mph := defaultMinutesPerHour
	if cal != nil {
		hours = cal.EffectiveHoursPerDay()
		mph = cal.EffectiveMinutesPerHour()
	}

	actorsSeen := make(map[string]struct{}, len(b.Actors))
	for i := range b.Actors {
		a := &b.Actors[i]
		aPath := loaderr.Path("actors", i)
		if err := validateTrimmedID(a.Actor); err != nil {
			return loaderr.Errorf(loaderr.Join(aPath, "actor"), "give each actor a non-empty id without leading or trailing spaces", "%w: actor %d: %v", ErrInvalidSchedule, i, err)
		}
		if _, dup := actorsSeen[a.Actor]; dup {
			return loaderr.Errorf(loaderr.Join(aPath, "actor"), "give each actor a unique id", "%w: duplicate actor %q", ErrInvalidSchedule, a.Actor)
		}
		actorsSeen[a.Actor] = struct{}{}
		if len(a.Entries) == 0 {
			return loaderr.Errorf(loaderr.Join(aPath, "entries"), "add at least one schedule entry for the actor", "%w: actor %q has no entries", ErrInvalidSchedule, a.Actor)
		}
		for j := range a.Entries {
			e := &a.Entries[j]
			ePath := loaderr.Join(aPath, "entries", j)
			h, m, err := parseClockTime(e.At, hours, mph)
			if err != nil {
				return loaderr.Errorf(loaderr.Join(ePath, "at"), `write a zero-padded "HH:MM" time such as "08:00"`, "%w: actor %q entry %d at: %v", ErrInvalidSchedule, a.Actor, j, err)
			}
			if cal != nil {
				tmp := Clock{calendar: cal}
				if _, ok := tmp.resolveActiveMinute(h, m, true); !ok {
					return loaderr.Errorf(loaderr.Join(ePath, "at"), "use an at time inside the calendar's active day", "%w: actor %q entry %d at %q falls outside calendar active day", ErrInvalidSchedule, a.Actor, j, e.At)
				}
			}
			if err := validateTrimmedID(e.Place); err != nil {
				return loaderr.Errorf(loaderr.Join(ePath, "place"), "give the entry a non-empty place without leading or trailing spaces", "%w: actor %q entry %d place: %v", ErrInvalidSchedule, a.Actor, j, err)
			}
			if e.Season != "" {
				if err := validateTrimmedID(e.Season); err != nil {
					return loaderr.Errorf(loaderr.Join(ePath, "season"), "remove leading or trailing spaces from season", "%w: actor %q entry %d season: %v", ErrInvalidSchedule, a.Actor, j, err)
				}
				if cal != nil && len(cal.Seasons) > 0 && cal.SeasonIndex(e.Season) < 0 {
					return loaderr.Errorf(loaderr.Join(ePath, "season"), "name a season declared in the calendar", "%w: actor %q entry %d references unknown season %q", ErrInvalidSchedule, a.Actor, j, e.Season)
				}
			}
			if e.Activity != "" {
				if err := validateTrimmedID(e.Activity); err != nil {
					return loaderr.Errorf(loaderr.Join(ePath, "activity"), "remove leading or trailing spaces from activity", "%w: actor %q entry %d activity: %v", ErrInvalidSchedule, a.Actor, j, err)
				}
			}
			daysSeen := make(map[string]struct{}, len(e.Days))
			for k, day := range e.Days {
				dPath := loaderr.Join(ePath, "days", k)
				if err := validateTrimmedID(day); err != nil {
					return loaderr.Errorf(dPath, "give each day entry a non-empty weekday name or day number", "%w: actor %q entry %d day %d: %v", ErrInvalidSchedule, a.Actor, j, k, err)
				}
				if _, dup := daysSeen[day]; dup {
					return loaderr.Errorf(dPath, "remove the duplicate day filter", "%w: actor %q entry %d lists day %q twice", ErrInvalidSchedule, a.Actor, j, day)
				}
				daysSeen[day] = struct{}{}
				if cal != nil && cal.WeekdayIndex(day) >= 0 {
					continue
				}
				// Resolve compares numeric filters against strconv.Itoa(day), so a number must be written in that canonical form ("1", not "01" or "+1") to ever match.
				if dayNum, numErr := strconv.Atoi(day); numErr == nil {
					if dayNum < 1 {
						return loaderr.Errorf(dPath, "use a day number >= 1 or a declared weekday name", "%w: actor %q entry %d has non-positive day %q", ErrInvalidSchedule, a.Actor, j, day)
					}
					if canonical := strconv.Itoa(dayNum); canonical != day {
						return loaderr.Errorf(dPath, fmt.Sprintf("write the day number as %q", canonical), "%w: actor %q entry %d has non-canonical day number %q", ErrInvalidSchedule, a.Actor, j, day)
					}
				} else if cal != nil && len(cal.Weekdays) > 0 {
					return loaderr.Errorf(dPath, "name a weekday declared in the calendar or a 1-based day number", "%w: actor %q entry %d references unknown weekday %q", ErrInvalidSchedule, a.Actor, j, day)
				}
			}
		}
	}
	return nil
}

// Actor returns the [ActorSchedule] for id, or nil if b is nil or does not define id.
func (b *ScheduleBook) Actor(id string) *ActorSchedule {
	if b == nil {
		return nil
	}
	for i := range b.Actors {
		if b.Actors[i].Actor == id {
			return &b.Actors[i]
		}
	}
	return nil
}

// Resolve returns the active [ScheduleEntry] for actor at date at, or (ScheduleEntry{}, false) if actor is unknown or no matching entry has started by at.
//
// Matching entries filter by Season (empty matches all) and Days (empty matches all, otherwise matches at.WeekdayName or decimal at.Day). Among matching entries whose At time is <= at, the latest time wins; ties at the same At time prefer higher specificity (season+days > season or days > generic), and equal specificity prefers the later entry in list order.
func (b *ScheduleBook) Resolve(actor string, at Date) (ScheduleEntry, bool) {
	return b.ResolveForCalendar(actor, at, nil)
}

// ResolveClock returns the active [ScheduleEntry] for actor at c.Now(), honoring c's Calendar (including extended active days that wrap past midnight, such as 06:00 to 02:00).
func (b *ScheduleBook) ResolveClock(actor string, c *Clock) (ScheduleEntry, bool) {
	if b == nil || c == nil {
		return ScheduleEntry{}, false
	}
	return b.ResolveForCalendar(actor, c.Now(), c.calendar)
}

// ResolveForCalendar returns the active [ScheduleEntry] for actor at date at under cal's hour/minute and day-start rules. When cal is nil, standard 24-hour 00:00..24:00 rules apply.
func (b *ScheduleBook) ResolveForCalendar(actor string, at Date, cal *Calendar) (ScheduleEntry, bool) {
	sched := b.Actor(actor)
	if sched == nil {
		return ScheduleEntry{}, false
	}
	return sched.ResolveForCalendar(at, cal)
}

// Resolve returns the active [ScheduleEntry] in s at date at under standard 24-hour 00:00..24:00 rules.
func (s *ActorSchedule) Resolve(at Date) (ScheduleEntry, bool) {
	return s.ResolveForCalendar(at, nil)
}

// ResolveForCalendar returns the active [ScheduleEntry] in s at date at under cal's rules.
func (s *ActorSchedule) ResolveForCalendar(at Date, cal *Calendar) (ScheduleEntry, bool) {
	if s == nil || len(s.Entries) == 0 {
		return ScheduleEntry{}, false
	}
	hours := defaultHoursPerDay
	mph := defaultMinutesPerHour
	if cal != nil {
		hours = cal.EffectiveHoursPerDay()
		mph = cal.EffectiveMinutesPerHour()
	}
	tmp := Clock{calendar: cal}
	nowMin, ok := tmp.resolveActiveMinute(at.Hour, at.Minute, true)
	if !ok {
		nowMin = at.Hour*mph + at.Minute
	}
	dayStr := strconv.Itoa(at.Day)

	bestIdx := -1
	bestMin := -1
	bestSpec := -1

	for i := range s.Entries {
		e := &s.Entries[i]
		if e.Season != "" && e.Season != at.SeasonName {
			continue
		}
		if len(e.Days) > 0 && !scheduleDaysMatch(e.Days, at.WeekdayName, dayStr) {
			continue
		}
		eh, em, err := parseClockTime(e.At, hours, mph)
		if err != nil {
			continue
		}
		entryMin, ok := tmp.resolveActiveMinute(eh, em, true)
		if !ok {
			entryMin = eh*mph + em
		}
		if entryMin > nowMin {
			continue
		}
		spec := 0
		if e.Season != "" {
			spec++
		}
		if len(e.Days) > 0 {
			spec++
		}
		if bestIdx < 0 || entryMin > bestMin || (entryMin == bestMin && spec >= bestSpec) {
			bestIdx = i
			bestMin = entryMin
			bestSpec = spec
		}
	}
	if bestIdx < 0 {
		return ScheduleEntry{}, false
	}
	chosen := s.Entries[bestIdx]
	if len(chosen.Days) > 0 {
		chosen.Days = slices.Clone(chosen.Days)
	}
	return chosen, true
}

func scheduleDaysMatch(days []string, weekdayName, dayStr string) bool {
	for _, d := range days {
		if (weekdayName != "" && d == weekdayName) || d == dayStr {
			return true
		}
	}
	return false
}
