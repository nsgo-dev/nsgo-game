package schedule

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// FormatVersion is the schedule.yaml schema version this package reads and writes.
const FormatVersion = 1

// ErrUnknownReset is returned by Schedule.Period when no reset with the requested name exists.
var ErrUnknownReset = errors.New("schedule: unknown reset")

// Cadence is how often a recurring reset fires.
type Cadence string

const (
	// EveryDay resets once per calendar day at Reset.At in Reset.TZ.
	EveryDay Cadence = "day"
	// EveryWeek resets once per week on Reset.On at Reset.At in Reset.TZ.
	EveryWeek Cadence = "week"
	// EveryMonth resets on the first day of each calendar month at Reset.At in Reset.TZ.
	EveryMonth Cadence = "month"
)

const (
	dayPeriodLayout   = "2006-01-02"
	monthPeriodLayout = "2006-01"

	fixSchedule        = "write schedule.yaml starting with version: 1 and optional resets and events lists"
	fixScheduleVersion = "set version: 1 at the top of schedule.yaml"
	fixClockTime       = `write a 24-hour "HH:MM" wall-clock time such as "04:00" or omit at for "00:00"`
	fixTimeZone        = `set tz to an IANA time zone such as "UTC" or "Asia/Tokyo", or omit it for "UTC"`
	fixWeekday         = `set on to a lowercase English weekday such as "monday", or omit it for "monday"`
	fixTimestamp       = "write an RFC 3339 timestamp with an explicit time-zone offset such as 2026-10-24T04:00:00+09:00 or 2026-10-24T00:00:00Z"
)

// Schedule holds a game's wall-clock recurring resets and limited-time event windows.
//
// The YAML schema is versioned (version: 1), refuses unknown fields, duplicate keys
// and trailing documents, preserves declared optional fields, and marshals
// deterministically with 2-space indentation so loading and saving changes nothing.
type Schedule struct {
	// Version is the schema version; it must equal FormatVersion (1).
	Version int `yaml:"version"`
	// Resets lists named recurring resets in declaration order.
	Resets []Reset `yaml:"resets,omitempty"`
	// Events lists limited-time event windows in declaration order.
	Events []Event `yaml:"events,omitempty"`
}

// Reset declares one named recurring wall-clock reset.
type Reset struct {
	// Name uniquely identifies the reset for Schedule.Period and Schedule.Next.
	Name string `yaml:"name"`
	// Every is the cadence: "day", "week" or "month".
	Every Cadence `yaml:"every"`
	// On is the lowercase English weekday a weekly reset fires on (default "monday" when empty). Only "week" resets may set it.
	On string `yaml:"on,omitempty"`
	// At is the local wall-clock time of day in 24-hour "HH:MM" form (00:00..23:59). Empty means "00:00".
	At string `yaml:"at,omitempty"`
	// TZ is an IANA time zone name such as "Asia/Tokyo" or "UTC" ("Local" is refused). Empty means "UTC".
	TZ string `yaml:"tz,omitempty"`
}

// Event declares one limited-time window active on the half-open interval [Start, End).
type Event struct {
	// ID uniquely identifies the event within the schedule.
	ID string `yaml:"id"`
	// Start is the inclusive instant the event opens.
	Start time.Time `yaml:"start"`
	// End is the exclusive instant the event closes; it must be strictly after Start.
	End time.Time `yaml:"end"`
}

// Period is one half-open interval [Start, End) of a recurring reset.
type Period struct {
	// ID is the stable key for the period in the reset's time zone:
	// "YYYY-MM-DD" for daily and weekly resets, or "YYYY-MM" for monthly resets.
	ID string
	// Start is the inclusive instant the period begins, in the reset's time zone.
	Start time.Time
	// End is the exclusive instant the next period begins, in the reset's time zone.
	End time.Time
}

type scheduleWire struct {
	Version int         `yaml:"version"`
	Resets  []Reset     `yaml:"resets,omitempty"`
	Events  []eventWire `yaml:"events,omitempty"`
}

type eventWire struct {
	ID    string    `yaml:"id"`
	Start yaml.Node `yaml:"start"`
	End   yaml.Node `yaml:"end"`
}

// Load parses and validates a strict versioned schedule.yaml document.
// Unknown fields, duplicate keys, trailing YAML documents, missing or unsupported
// versions, invalid cadences, unknown time zones, invalid timestamps, overlapping
// event IDs and event windows whose end is not after start are refused with a
// *loaderr.Error naming the line, field and fix.
func Load(data []byte) (*Schedule, error) {
	s, err := load(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixSchedule)
	}
	return s, nil
}

func load(data []byte) (*Schedule, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixSchedule, "schedule: empty schedule.yaml")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var wire scheduleWire
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("schedule: parse: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep a single YAML document in schedule.yaml and remove any trailing --- separator", "schedule: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("schedule: parse: %w", err)
	}
	events := make([]Event, len(wire.Events))
	for i, ew := range wire.Events {
		start, err := parseTimestampNode(ew.Start, loaderr.Path("events", i, "start"), "start")
		if err != nil {
			return nil, err
		}
		end, err := parseTimestampNode(ew.End, loaderr.Path("events", i, "end"), "end")
		if err != nil {
			return nil, err
		}
		events[i] = Event{
			ID:    ew.ID,
			Start: start,
			End:   end,
		}
	}
	if len(events) == 0 {
		events = nil
	}
	s := &Schedule{
		Version: wire.Version,
		Resets:  wire.Resets,
		Events:  events,
	}
	if len(s.Resets) == 0 {
		s.Resets = nil
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return s, nil
}

func parseTimestampNode(n yaml.Node, field, label string) (time.Time, error) {
	if n.Kind == 0 {
		return time.Time{}, loaderr.Errorf(field, fixTimestamp, "schedule: event %s is required", label)
	}
	if n.Kind != yaml.ScalarNode || (n.ShortTag() != "!!timestamp" && n.ShortTag() != "!!str") {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("schedule: invalid %s timestamp %q", label, n.Value),
			Fix:     fixTimestamp,
		}
	}
	t, err := time.Parse(time.RFC3339Nano, n.Value)
	if err != nil {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("schedule: invalid %s timestamp %q: %v", label, n.Value, err),
			Fix:     fixTimestamp,
			Err:     err,
		}
	}
	return t, nil
}

// Validate checks that s is a complete version 1 schedule.
func (s *Schedule) Validate() error {
	if s == nil {
		return loaderr.Errorf("", fixSchedule, "schedule: nil schedule")
	}
	if s.Version != FormatVersion {
		return loaderr.Errorf("version", fixScheduleVersion, "schedule: unsupported version %d (want %d)", s.Version, FormatVersion)
	}
	seenResets := make(map[string]struct{}, len(s.Resets))
	for i, r := range s.Resets {
		prefix := fmt.Sprintf("resets[%d]", i)
		if err := r.validateAt(prefix); err != nil {
			return err
		}
		if _, dup := seenResets[r.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each reset a unique name", "schedule: duplicate reset name %q", r.Name)
		}
		seenResets[r.Name] = struct{}{}
	}
	seenEvents := make(map[string]struct{}, len(s.Events))
	for i, ev := range s.Events {
		prefix := fmt.Sprintf("events[%d]", i)
		if err := ev.validateAt(prefix); err != nil {
			return err
		}
		if _, dup := seenEvents[ev.ID]; dup {
			return loaderr.Errorf(prefix+".id", "give each event a unique id", "schedule: duplicate event id %q", ev.ID)
		}
		seenEvents[ev.ID] = struct{}{}
	}
	return nil
}

// Marshal validates s and encodes it as deterministic 2-space YAML.
func (s *Schedule) Marshal() ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	clean := Schedule{
		Version: s.Version,
	}
	if len(s.Resets) > 0 {
		clean.Resets = s.Resets
	}
	if len(s.Events) > 0 {
		clean.Events = make([]Event, len(s.Events))
		for i, ev := range s.Events {
			clean.Events[i] = Event{
				ID:    ev.ID,
				Start: ev.Start.Round(0),
				End:   ev.End.Round(0),
			}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(clean); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("schedule: marshal: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("schedule: marshal: %w", err)
	}
	return buf.Bytes(), nil
}

// Period returns the reset's half-open period [Start, End) that contains now.
// Period.ID is the local start date ("YYYY-MM-DD" for daily and weekly resets,
// "YYYY-MM" for monthly resets).
func (s *Schedule) Period(reset string, now time.Time) (Period, error) {
	if s == nil {
		return Period{}, fmt.Errorf("%w: %q", ErrUnknownReset, reset)
	}
	for _, r := range s.Resets {
		if r.Name == reset {
			return r.Period(now)
		}
	}
	return Period{}, fmt.Errorf("%w: %q", ErrUnknownReset, reset)
}

// Next returns the next wall-clock reset instant strictly after now for the named reset.
// It returns the zero time if s is nil, the reset name does not exist, or the reset is invalid.
func (s *Schedule) Next(reset string, now time.Time) time.Time {
	p, err := s.Period(reset, now)
	if err != nil {
		return time.Time{}
	}
	return p.End
}

// Active returns every event whose half-open window [Start, End) contains now,
// in declaration order.
func (s *Schedule) Active(now time.Time) []Event {
	if s == nil || len(s.Events) == 0 {
		return nil
	}
	var active []Event
	for _, ev := range s.Events {
		if !now.Before(ev.Start) && now.Before(ev.End) {
			active = append(active, ev)
		}
	}
	return active
}

// Validate checks that r has a valid name, cadence, weekday, wall-clock time and time zone.
func (r Reset) Validate() error {
	return r.validateAt("")
}

func (r Reset) validateAt(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Name) != r.Name {
		return loaderr.Errorf(field("name"), "set name to a non-empty identifier without leading or trailing spaces", "schedule: invalid reset name %q", r.Name)
	}
	switch r.Every {
	case EveryDay, EveryWeek, EveryMonth:
	default:
		return loaderr.Errorf(field("every"), `set every to "day", "week" or "month"`, "schedule: reset %q: unsupported cadence %q", r.Name, r.Every)
	}
	if r.On != "" {
		if r.Every != EveryWeek {
			return loaderr.Errorf(field("on"), `remove on or set every: week`, "schedule: reset %q: only a weekly reset may set on", r.Name)
		}
		if _, ok := weekdays[r.On]; !ok {
			return loaderr.Errorf(field("on"), fixWeekday, "schedule: reset %q: invalid weekday %q", r.Name, r.On)
		}
	}
	if r.At != "" {
		if _, _, err := parseClock(r.At); err != nil {
			return loaderr.Errorf(field("at"), fixClockTime, "schedule: reset %q: %v", r.Name, err)
		}
	}
	if r.TZ != "" {
		if _, err := loadLocation(r.TZ); err != nil {
			return loaderr.Errorf(field("tz"), fixTimeZone, "schedule: reset %q: %v", r.Name, err)
		}
	}
	return nil
}

func (ev Event) validateAt(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.ID) != ev.ID {
		return loaderr.Errorf(field("id"), "set id to a non-empty identifier without leading or trailing spaces", "schedule: invalid event id %q", ev.ID)
	}
	if ev.Start.IsZero() {
		return loaderr.Errorf(field("start"), fixTimestamp, "schedule: event %q: start is required", ev.ID)
	}
	if ev.End.IsZero() {
		return loaderr.Errorf(field("end"), fixTimestamp, "schedule: event %q: end is required", ev.ID)
	}
	if !ev.End.After(ev.Start) {
		return loaderr.Errorf(field("end"), "set end strictly after start", "schedule: event %q: end (%s) must be after start (%s)", ev.ID, ev.End.Format(time.RFC3339), ev.Start.Format(time.RFC3339))
	}
	return nil
}

type resolvedReset struct {
	every   Cadence
	weekday time.Weekday
	hour    int
	minute  int
	loc     *time.Location
}

func (r Reset) resolve() (resolvedReset, error) {
	switch r.Every {
	case EveryDay, EveryWeek, EveryMonth:
	default:
		return resolvedReset{}, fmt.Errorf("schedule: unsupported cadence %q", r.Every)
	}
	wd := time.Monday
	if r.On != "" {
		if r.Every != EveryWeek {
			return resolvedReset{}, fmt.Errorf("schedule: only a weekly reset may set on")
		}
		var ok bool
		wd, ok = weekdays[r.On]
		if !ok {
			return resolvedReset{}, fmt.Errorf("schedule: invalid weekday %q", r.On)
		}
	}
	hour, minute := 0, 0
	if r.At != "" {
		var err error
		hour, minute, err = parseClock(r.At)
		if err != nil {
			return resolvedReset{}, fmt.Errorf("schedule: %w", err)
		}
	}
	loc, err := loadLocation(r.TZ)
	if err != nil {
		return resolvedReset{}, fmt.Errorf("schedule: %w", err)
	}
	return resolvedReset{
		every:   r.Every,
		weekday: wd,
		hour:    hour,
		minute:  minute,
		loc:     loc,
	}, nil
}

// Period returns r's half-open period [Start, End) containing now.
// Across DST transitions the boundary always lands on the configured local wall-clock
// time (a 23-hour day on spring-forward, a 25-hour day on fall-back, and a single
// boundary when At falls inside a fall-back fold or spring-forward gap).
func (r Reset) Period(now time.Time) (Period, error) {
	rr, err := r.resolve()
	if err != nil {
		return Period{}, err
	}
	return rr.periodAt(now), nil
}

// Next returns the next wall-clock reset instant strictly after now for r.
func (r Reset) Next(now time.Time) (time.Time, error) {
	p, err := r.Period(now)
	if err != nil {
		return time.Time{}, err
	}
	return p.End, nil
}

// Previous returns the period k cadences before p for r (k >= 0).
// When k is 0, it returns p.
func (r Reset) Previous(p Period, k int) (Period, error) {
	rr, err := r.resolve()
	if err != nil {
		return Period{}, err
	}
	if k < 0 {
		return Period{}, fmt.Errorf("schedule: previous count %d must be >= 0", k)
	}
	if k == 0 {
		return p, nil
	}
	cal, ok := rr.parseCalendarID(p.ID)
	if !ok {
		// Fall back to stepping from p.Start if the caller passed a Period without a canonical ID.
		cur := p
		for range k {
			cur = rr.periodAt(cur.Start.Add(-time.Nanosecond))
		}
		return cur, nil
	}
	prevCal := rr.shift(cal, -k)
	return rr.periodForCal(prevCal), nil
}

// ParsePeriod parses a period ID ("YYYY-MM-DD" for daily/weekly resets, "YYYY-MM" for
// monthly resets) and reports whether it aligns with r's cadence and weekday.
func (r Reset) ParsePeriod(id string) (Period, bool) {
	rr, err := r.resolve()
	if err != nil {
		return Period{}, false
	}
	cal, ok := rr.parseCalendarID(id)
	if !ok {
		return Period{}, false
	}
	return rr.periodForCal(cal), true
}

func (rr resolvedReset) boundary(cal time.Time) time.Time {
	return time.Date(cal.Year(), cal.Month(), cal.Day(), rr.hour, rr.minute, 0, 0, rr.loc)
}

func (rr resolvedReset) shift(cal time.Time, steps int) time.Time {
	switch rr.every {
	case EveryDay:
		return cal.AddDate(0, 0, steps)
	case EveryWeek:
		return cal.AddDate(0, 0, 7*steps)
	case EveryMonth:
		return cal.AddDate(0, steps, 0)
	}
	return cal
}

func (rr resolvedReset) formatID(cal time.Time) string {
	if rr.every == EveryMonth {
		return cal.Format(monthPeriodLayout)
	}
	return cal.Format(dayPeriodLayout)
}

func (rr resolvedReset) parseCalendarID(id string) (time.Time, bool) {
	layout := dayPeriodLayout
	if rr.every == EveryMonth {
		layout = monthPeriodLayout
	}
	cal, err := time.Parse(layout, id)
	if err != nil || cal.Format(layout) != id {
		return time.Time{}, false
	}
	if rr.every == EveryWeek && cal.Weekday() != rr.weekday {
		return time.Time{}, false
	}
	return cal, true
}

func (rr resolvedReset) periodForCal(cal time.Time) Period {
	start := rr.boundary(cal)
	nextCal := rr.shift(cal, 1)
	end := rr.boundary(nextCal)
	for !end.After(start) {
		nextCal = rr.shift(nextCal, 1)
		end = rr.boundary(nextCal)
	}
	return Period{
		ID:    rr.formatID(cal),
		Start: start,
		End:   end,
	}
}

func (rr resolvedReset) periodAt(now time.Time) Period {
	local := now.In(rr.loc)
	var cal time.Time
	switch rr.every {
	case EveryDay:
		cal = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	case EveryWeek:
		cal = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
		back := (int(cal.Weekday()) - int(rr.weekday) + 7) % 7
		cal = cal.AddDate(0, 0, -back)
	case EveryMonth:
		cal = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	start := rr.boundary(cal)
	for now.Before(start) {
		cal = rr.shift(cal, -1)
		start = rr.boundary(cal)
	}
	nextCal := rr.shift(cal, 1)
	end := rr.boundary(nextCal)
	for !now.Before(end) {
		cal = nextCal
		start = end
		nextCal = rr.shift(cal, 1)
		end = rr.boundary(nextCal)
	}
	return Period{
		ID:    rr.formatID(cal),
		Start: start,
		End:   end,
	}
}

var weekdays = map[string]time.Weekday{
	"sunday":    time.Sunday,
	"monday":    time.Monday,
	"tuesday":   time.Tuesday,
	"wednesday": time.Wednesday,
	"thursday":  time.Thursday,
	"friday":    time.Friday,
	"saturday":  time.Saturday,
}

func parseClock(s string) (hour, minute int, err error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, 0, fmt.Errorf("invalid time of day %q (want HH:MM)", s)
	}
	h, err := parseTwoDigits(s[0:2])
	if err != nil || h > 23 {
		return 0, 0, fmt.Errorf("invalid time of day %q (hour must be 00..23)", s)
	}
	m, err := parseTwoDigits(s[3:5])
	if err != nil || m > 59 {
		return 0, 0, fmt.Errorf("invalid time of day %q (minute must be 00..59)", s)
	}
	return h, m, nil
}

func parseTwoDigits(s string) (int, error) {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, strconv.ErrSyntax
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), nil
}

var locCache sync.Map // map[string]*time.Location for validated IANA names only

func loadLocation(tz string) (*time.Location, error) {
	if tz == "" || tz == "UTC" {
		return time.UTC, nil
	}
	if strings.EqualFold(tz, "Local") {
		return nil, fmt.Errorf("time zone %q is not allowed; specify an explicit IANA zone such as UTC or Asia/Tokyo", tz)
	}
	if cached, ok := locCache.Load(tz); ok {
		return cached.(*time.Location), nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q: %w", tz, err)
	}
	locCache.Store(tz, loc)
	return loc, nil
}
