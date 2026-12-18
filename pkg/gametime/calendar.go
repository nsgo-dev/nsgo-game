package gametime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// CalendarFormatVersion is the schema version of versioned YAML calendar files that [ParseCalendar] reads and [EncodeCalendar] writes.
	CalendarFormatVersion = 1

	// CalendarSchemaURL is where the JSON Schema of version 1 calendar files is published.
	CalendarSchemaURL = "https://nsgo.games/schemas/calendar.v1.json"

	defaultMinutesPerHour = 60
	defaultHoursPerDay    = 24

	fixCalendar     = "write the calendar as version: 1 YAML with a positive realPerGameMinute and valid seasons, weekdays, and day hours"
	fixReadCalendar = "check that the calendar file exists and is readable"
)

// ErrInvalidCalendar reports that a YAML calendar document breaks the schema: a wrong version, non-positive or overflowing time units, invalid day start/end hours, non-positive realPerGameMinute, or empty/duplicate season or weekday names.
var ErrInvalidCalendar = errors.New("gametime: invalid calendar")

// SeasonDef defines one named season and its length in days within a [Calendar].
type SeasonDef struct {
	// Name uniquely identifies the season (for example "spring", "summer", "autumn", "winter").
	Name string `yaml:"name" schema:"required"`
	// Days is the number of days in the season; must be at least 1.
	Days int `yaml:"days" schema:"required,minimum=1"`
}

// Calendar defines the rules of an in-game calendar in versioned YAML.
type Calendar struct {
	// Version is the schema version; it must equal CalendarFormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// MinutesPerHour is how many in-game minutes make one hour; 0 defaults to 60.
	MinutesPerHour int `yaml:"minutesPerHour,omitempty" schema:"minimum=1"`
	// HoursPerDay is how many in-game hours make one full clock day; 0 defaults to 24.
	HoursPerDay int `yaml:"hoursPerDay,omitempty" schema:"minimum=1"`
	// DayStartHour is the hour at which a new day begins, in [0, HoursPerDay). Zero starts at 00:00.
	DayStartHour int `yaml:"dayStartHour,omitempty" schema:"minimum=0"`
	// DayEndHour is the hour at which a day ends (for example 26 or 2 for 02:00 next morning when DayStartHour is 6). Zero defaults to DayStartHour + HoursPerDay (a full clock day).
	DayEndHour int `yaml:"dayEndHour,omitempty" schema:"minimum=1"`
	// RealPerGameMinute is the real-time duration of one in-game minute (for example "10s" or "1s"). Must be positive.
	RealPerGameMinute time.Duration `yaml:"realPerGameMinute" schema:"required"`
	// Seasons lists the named seasons in order; each has a unique name and positive day count.
	Seasons []SeasonDef `yaml:"seasons,omitempty"`
	// Weekdays lists the weekday names in order (for example ["mon", "tue", "wed", "thu", "fri", "sat", "sun"]).
	Weekdays []string `yaml:"weekdays,omitempty,flow"`
}

// DefaultCalendar returns a validated 4-season, 28-day-per-season, 7-weekday calendar with 60 minutes per hour, 24 hours per day, and 1 real second per in-game minute.
func DefaultCalendar() *Calendar {
	return &Calendar{
		Version:           CalendarFormatVersion,
		MinutesPerHour:    defaultMinutesPerHour,
		HoursPerDay:       defaultHoursPerDay,
		RealPerGameMinute: time.Second,
		Seasons: []SeasonDef{
			{Name: "spring", Days: 28},
			{Name: "summer", Days: 28},
			{Name: "autumn", Days: 28},
			{Name: "winter", Days: 28},
		},
		Weekdays: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"},
	}
}

// Clone returns a deep copy of c, or nil if c is nil.
func (c *Calendar) Clone() *Calendar {
	if c == nil {
		return nil
	}
	cp := *c
	if len(c.Seasons) > 0 {
		cp.Seasons = make([]SeasonDef, len(c.Seasons))
		copy(cp.Seasons, c.Seasons)
	} else {
		cp.Seasons = nil
	}
	if len(c.Weekdays) > 0 {
		cp.Weekdays = make([]string, len(c.Weekdays))
		copy(cp.Weekdays, c.Weekdays)
	} else {
		cp.Weekdays = nil
	}
	return &cp
}

// EffectiveMinutesPerHour returns MinutesPerHour when positive, or 60 otherwise.
func (c *Calendar) EffectiveMinutesPerHour() int {
	if c == nil || c.MinutesPerHour <= 0 {
		return defaultMinutesPerHour
	}
	return c.MinutesPerHour
}

// EffectiveHoursPerDay returns HoursPerDay when positive, or 24 otherwise.
func (c *Calendar) EffectiveHoursPerDay() int {
	if c == nil || c.HoursPerDay <= 0 {
		return defaultHoursPerDay
	}
	return c.HoursPerDay
}

// EffectiveDayStartHour returns DayStartHour clamped into [0, EffectiveHoursPerDay()).
func (c *Calendar) EffectiveDayStartHour() int {
	if c == nil || c.DayStartHour <= 0 {
		return 0
	}
	hours := c.EffectiveHoursPerDay()
	if c.DayStartHour >= hours {
		return 0
	}
	return c.DayStartHour
}

// EffectiveDayEndHour returns the active day's end hour offset from 00:00, in (DayStartHour, DayStartHour+HoursPerDay]. When DayEndHour is 0, it returns DayStartHour + HoursPerDay (a full clock day). When 0 < DayEndHour <= DayStartHour, it wraps past midnight to DayEndHour + HoursPerDay.
func (c *Calendar) EffectiveDayEndHour() int {
	hours := c.EffectiveHoursPerDay()
	start := c.EffectiveDayStartHour()
	if c == nil || c.DayEndHour <= 0 {
		return start + hours
	}
	if c.DayEndHour <= start {
		return c.DayEndHour + hours
	}
	if c.DayEndHour > start+hours {
		return start + hours
	}
	return c.DayEndHour
}

// MinutesPerDay returns the number of in-game minutes in one full clock cycle (HoursPerDay * MinutesPerHour).
func (c *Calendar) MinutesPerDay() int {
	return c.EffectiveHoursPerDay() * c.EffectiveMinutesPerHour()
}

// ActiveDayMinutes returns the number of in-game minutes from DayStartHour to EffectiveDayEndHour.
func (c *Calendar) ActiveDayMinutes() int {
	return (c.EffectiveDayEndHour() - c.EffectiveDayStartHour()) * c.EffectiveMinutesPerHour()
}

// DayLength returns the real-time duration of one active in-game day. It returns 0 when c is nil or RealPerGameMinute is non-positive.
func (c *Calendar) DayLength() time.Duration {
	if c == nil || c.RealPerGameMinute <= 0 {
		return 0
	}
	active := int64(c.ActiveDayMinutes())
	perMin := int64(c.RealPerGameMinute)
	if active <= 0 || perMin > math.MaxInt64/active {
		return math.MaxInt64
	}
	return time.Duration(active * perMin)
}

// YearDays returns the total number of days across all declared seasons, or 0 if Seasons is empty.
func (c *Calendar) YearDays() int {
	if c == nil || len(c.Seasons) == 0 {
		return 0
	}
	total := 0
	for _, s := range c.Seasons {
		total += s.Days
	}
	return total
}

// SeasonIndex returns the zero-based index of the named season, or -1 if not found.
func (c *Calendar) SeasonIndex(name string) int {
	if c == nil || name == "" {
		return -1
	}
	for i, s := range c.Seasons {
		if s.Name == name {
			return i
		}
	}
	return -1
}

// WeekdayIndex returns the zero-based index of the named weekday, or -1 if not found.
func (c *Calendar) WeekdayIndex(name string) int {
	if c == nil || name == "" {
		return -1
	}
	for i, w := range c.Weekdays {
		if w == name {
			return i
		}
	}
	return -1
}

// ParseCalendar decodes a versioned YAML calendar and validates it. Unknown fields and trailing YAML documents are refused. Errors are *loaderr.Error values wrapping [ErrInvalidCalendar] with line, field, and fix.
func ParseCalendar(data []byte) (*Calendar, error) {
	cal, err := parseCalendar(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCalendar)
	}
	return cal, nil
}

func parseCalendar(data []byte) (*Calendar, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fixCalendar, "%w: empty document", ErrInvalidCalendar)
		e.Line = 1
		return nil, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cal Calendar
	if err := dec.Decode(&cal); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidCalendar, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the calendar file; remove the trailing --- document", "%w: unexpected trailing YAML document", ErrInvalidCalendar)
		}
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidCalendar, err)
	}
	if err := ValidateCalendar(&cal); err != nil {
		return nil, err
	}
	normalizeCalendar(&cal)
	return &cal, nil
}

func normalizeCalendar(c *Calendar) {
	if len(c.Seasons) == 0 {
		c.Seasons = nil
	}
	if len(c.Weekdays) == 0 {
		c.Weekdays = nil
	}
}

// LoadCalendarFS reads and parses the YAML calendar at name in fsys. Errors are *loaderr.Error values naming name.
func LoadCalendarFS(fsys fs.FS, name string) (*Calendar, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("gametime: read %s: %w", name, err), name, nil, fixReadCalendar)
	}
	cal, err := ParseCalendar(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return cal, nil
}

// EncodeCalendar validates c and writes it in canonical deterministic YAML (2-space indentation, fixed field order, flow-style weekdays). ParseCalendar(EncodeCalendar(c)) equals c, and EncodeCalendar(ParseCalendar(f)) returns f byte-for-byte when f is already canonical.
func EncodeCalendar(c *Calendar) ([]byte, error) {
	if err := ValidateCalendar(c); err != nil {
		return nil, err
	}
	cp := c.Clone()
	normalizeCalendar(cp)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("gametime: encode calendar: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gametime: encode calendar: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidateCalendar checks c against the version 1 calendar schema. Errors are *loaderr.Error values wrapping [ErrInvalidCalendar].
func ValidateCalendar(c *Calendar) error {
	if c == nil {
		return loaderr.Errorf("", fixCalendar, "%w: nil calendar", ErrInvalidCalendar)
	}
	if c.Version != CalendarFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", CalendarFormatVersion), "%w: unsupported version %d (want %d)", ErrInvalidCalendar, c.Version, CalendarFormatVersion)
	}
	if c.MinutesPerHour < 0 {
		return loaderr.Errorf("minutesPerHour", "set minutesPerHour to a positive integer, or omit it for 60", "%w: minutesPerHour must be positive, got %d", ErrInvalidCalendar, c.MinutesPerHour)
	}
	if c.HoursPerDay < 0 {
		return loaderr.Errorf("hoursPerDay", "set hoursPerDay to a positive integer, or omit it for 24", "%w: hoursPerDay must be positive, got %d", ErrInvalidCalendar, c.HoursPerDay)
	}
	effMin := c.EffectiveMinutesPerHour()
	effHours := c.EffectiveHoursPerDay()
	const maxMinutesPerDay = math.MaxInt32 / 2
	if effMin > maxMinutesPerDay || effHours > maxMinutesPerDay || int64(effMin) > int64(maxMinutesPerDay)/int64(effHours) {
		return loaderr.Errorf("hoursPerDay", "reduce hoursPerDay or minutesPerHour so minutes per day fits within range", "%w: hoursPerDay (%d) * minutesPerHour (%d) overflows supported range", ErrInvalidCalendar, effHours, effMin)
	}
	if c.DayStartHour < 0 || c.DayStartHour >= effHours {
		return loaderr.Errorf("dayStartHour", fmt.Sprintf("set dayStartHour in [0, %d)", effHours), "%w: dayStartHour %d is outside [0, %d)", ErrInvalidCalendar, c.DayStartHour, effHours)
	}
	maxEndHour := c.DayStartHour + effHours
	if c.DayEndHour < 0 || c.DayEndHour > maxEndHour {
		return loaderr.Errorf("dayEndHour", fmt.Sprintf("set dayEndHour in [1, %d], or omit it for a full day", maxEndHour), "%w: dayEndHour %d is outside [1, %d]", ErrInvalidCalendar, c.DayEndHour, maxEndHour)
	}
	if c.RealPerGameMinute <= 0 {
		return loaderr.Errorf("realPerGameMinute", `set realPerGameMinute to a positive Go duration such as "10s" or "1s"`, "%w: realPerGameMinute must be positive, got %v", ErrInvalidCalendar, c.RealPerGameMinute)
	}
	activeMinutes := int64(c.ActiveDayMinutes())
	if activeMinutes <= 0 || int64(c.RealPerGameMinute) > math.MaxInt64/activeMinutes {
		return loaderr.Errorf("realPerGameMinute", "reduce realPerGameMinute or day length so one in-game day fits in a duration", "%w: day length overflows time.Duration", ErrInvalidCalendar)
	}

	seasonNames := make(map[string]struct{}, len(c.Seasons))
	var totalYearDays int64
	for i, s := range c.Seasons {
		base := loaderr.Path("seasons", i)
		if err := validateTrimmedID(s.Name); err != nil {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give each season a non-empty name without leading or trailing spaces", "%w: season %d name: %v", ErrInvalidCalendar, i, err)
		}
		if _, dup := seasonNames[s.Name]; dup {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give each season a unique name", "%w: duplicate season name %q", ErrInvalidCalendar, s.Name)
		}
		seasonNames[s.Name] = struct{}{}
		if s.Days < 1 {
			return loaderr.Errorf(loaderr.Join(base, "days"), "set days to an integer >= 1", "%w: season %q days must be >= 1, got %d", ErrInvalidCalendar, s.Name, s.Days)
		}
		if s.Days > math.MaxInt32 || totalYearDays > math.MaxInt32-int64(s.Days) {
			return loaderr.Errorf(loaderr.Join(base, "days"), "reduce season day counts so days per year fits in int32", "%w: total season days overflows supported range", ErrInvalidCalendar)
		}
		totalYearDays += int64(s.Days)
	}

	weekdayNames := make(map[string]struct{}, len(c.Weekdays))
	for i, w := range c.Weekdays {
		wPath := loaderr.Path("weekdays", i)
		if err := validateTrimmedID(w); err != nil {
			return loaderr.Errorf(wPath, "give each weekday a non-empty name without leading or trailing spaces", "%w: weekday %d: %v", ErrInvalidCalendar, i, err)
		}
		if _, dup := weekdayNames[w]; dup {
			return loaderr.Errorf(wPath, "give each weekday a unique name", "%w: duplicate weekday %q", ErrInvalidCalendar, w)
		}
		weekdayNames[w] = struct{}{}
	}
	return nil
}

func validateTrimmedID(s string) error {
	if s == "" {
		return errors.New("empty")
	}
	if strings.TrimSpace(s) != s {
		return fmt.Errorf("%q has leading or trailing whitespace", s)
	}
	return nil
}

// parseClockTime parses an "HH:MM" clock time string against hoursPerDay and minutesPerHour. Both hour and minute parts must be base-10 non-negative ASCII digit strings (at least 2 digits for minutes, and at least 2 digits for hours when hoursPerDay <= 100) within [0, hoursPerDay) and [0, minutesPerHour).
func parseClockTime(raw string, hoursPerDay, minutesPerHour int) (hour, minute int, err error) {
	hStr, mStr, ok := strings.Cut(raw, ":")
	if !ok || strings.Contains(mStr, ":") {
		return 0, 0, fmt.Errorf("expected HH:MM format, got %q", raw)
	}
	if len(hStr) < 2 || len(mStr) < 2 || !isASCIIDigits(hStr) || !isASCIIDigits(mStr) {
		return 0, 0, fmt.Errorf("expected zero-padded HH:MM digits, got %q", raw)
	}
	h, err := strconv.Atoi(hStr)
	if err != nil || h < 0 || h >= hoursPerDay {
		return 0, 0, fmt.Errorf("hour %q is outside [0, %d)", hStr, hoursPerDay)
	}
	m, err := strconv.Atoi(mStr)
	if err != nil || m < 0 || m >= minutesPerHour {
		return 0, 0, fmt.Errorf("minute %q is outside [0, %d)", mStr, minutesPerHour)
	}
	return h, m, nil
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
