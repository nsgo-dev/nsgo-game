package antiaddiction

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// FormatVersion is the holiday calendar YAML schema version this package reads and writes.
const FormatVersion = 1

const (
	calendarDateLayout = "2006-01-02"
	fixCalendar        = "write a holiday calendar starting with version: 1 and optional holidays and workdays YYYY-MM-DD date lists"
	fixCalendarVersion = "set version: 1 at the top of the holiday calendar"
	fixCalendarDate    = `write a calendar date in "YYYY-MM-DD" form such as "2026-10-01"`
)

// Calendar holds the mainland China statutory holiday and adjusted workday overrides used to decide minor play-time windows.
//
// The YAML schema is versioned (version: 1), refuses unknown fields, duplicate keys,
// duplicate or conflicting dates, and trailing documents, and marshals deterministically
// with 2-space indentation so loading and saving changes nothing.
type Calendar struct {
	// Version is the schema version; it must equal FormatVersion (1).
	Version int `yaml:"version"`
	// Holidays lists statutory holiday dates ("YYYY-MM-DD" in Beijing time) on which minors may play 20:00-21:00 CST.
	Holidays []string `yaml:"holidays,omitempty"`
	// Workdays lists adjusted make-up workday dates ("YYYY-MM-DD" in Beijing time) that override the default Friday-to-Sunday window when configured.
	Workdays []string `yaml:"workdays,omitempty"`

	holidaySet map[string]bool
	workdaySet map[string]bool
}

// ParseCalendar decodes and validates a strict versioned holiday calendar YAML document.
func ParseCalendar(data []byte) (*Calendar, error) {
	c, err := parseCalendar(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCalendar)
	}
	return c, nil
}

// LoadCalendarFromRoot reads and parses a holiday calendar file from root, validating name with fs.ValidPath.
func LoadCalendarFromRoot(root *os.Root, name string) (*Calendar, error) {
	if root == nil {
		return nil, loaderr.Errorf("", "open the calendar directory with os.OpenRoot before loading", "antiaddiction: calendar root is nil")
	}
	if !fs.ValidPath(name) || name == "." {
		return nil, loaderr.Errorf("", "pass a clean relative file path such as calendar.yaml", "antiaddiction: invalid calendar path %q", name)
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("antiaddiction: read calendar %q: %w", name, err)
	}
	c, err := parseCalendar(data)
	if err != nil {
		return nil, loaderr.Locate(err, name, data, fixCalendar)
	}
	return c, nil
}

func parseCalendar(data []byte) (*Calendar, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixCalendar, "antiaddiction: empty holiday calendar")
	}
	// Check duplicate YAML keys before decoding into struct.
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("antiaddiction: calendar: %w", err)
	}
	if err := checkDuplicateKeys(&doc); err != nil {
		return nil, err
	}

	var c Calendar
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("antiaddiction: calendar: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep a single YAML document in the holiday calendar and remove any --- separator", "antiaddiction: calendar: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("antiaddiction: calendar: %w", err)
	}
	if len(c.Holidays) == 0 {
		c.Holidays = nil
	}
	if len(c.Workdays) == 0 {
		c.Workdays = nil
	}
	if err := c.compile(); err != nil {
		return nil, err
	}
	return &c, nil
}

func checkDuplicateKeys(node *yaml.Node) error {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.MappingNode {
		seen := make(map[string]bool, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			k := node.Content[i]
			if seen[k.Value] {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Field:   k.Value,
					Problem: fmt.Sprintf("duplicate key %q", k.Value),
					Fix:     fmt.Sprintf("remove the duplicate %q key", k.Value),
				}
			}
			seen[k.Value] = true
		}
	}
	for _, child := range node.Content {
		if err := checkDuplicateKeys(child); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks that c is a valid version 1 holiday calendar.
func (c *Calendar) Validate() error {
	if c == nil {
		return loaderr.Errorf("", fixCalendar, "antiaddiction: nil calendar")
	}
	return c.compile()
}

func (c *Calendar) compile() error {
	if c.Version != FormatVersion {
		return loaderr.Errorf("version", fixCalendarVersion, "antiaddiction: unsupported calendar version %d (want %d)", c.Version, FormatVersion)
	}
	holidays := make(map[string]bool, len(c.Holidays))
	for i, d := range c.Holidays {
		path := fmt.Sprintf("holidays[%d]", i)
		if !validCalendarDate(d) {
			return loaderr.Errorf(path, fixCalendarDate, "antiaddiction: invalid holiday date %q", d)
		}
		if holidays[d] {
			return loaderr.Errorf(path, "remove the duplicate holiday date", "antiaddiction: duplicate holiday date %q", d)
		}
		holidays[d] = true
	}
	workdays := make(map[string]bool, len(c.Workdays))
	for i, d := range c.Workdays {
		path := fmt.Sprintf("workdays[%d]", i)
		if !validCalendarDate(d) {
			return loaderr.Errorf(path, fixCalendarDate, "antiaddiction: invalid workday date %q", d)
		}
		if workdays[d] {
			return loaderr.Errorf(path, "remove the duplicate workday date", "antiaddiction: duplicate workday date %q", d)
		}
		if holidays[d] {
			return loaderr.Errorf(path, "remove the date from either holidays or workdays", "antiaddiction: date %q appears in both holidays and workdays", d)
		}
		workdays[d] = true
	}
	c.holidaySet = holidays
	c.workdaySet = workdays
	return nil
}

func validCalendarDate(s string) bool {
	if len(s) != len(calendarDateLayout) {
		return false
	}
	t, err := time.Parse(calendarDateLayout, s)
	if err != nil {
		return false
	}
	return t.Format(calendarDateLayout) == s
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c *Calendar) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("antiaddiction: calendar: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("antiaddiction: calendar: %w", err)
	}
	return buf.Bytes(), nil
}

// IsAllowedDay reports whether the Beijing-time calendar date of t is an allowed minor play day: any date in Holidays, or Friday, Saturday, or Sunday unless overridden by Workdays. A nil Calendar applies the default Friday-to-Sunday rule with no overrides.
func (c *Calendar) IsAllowedDay(t time.Time) bool {
	n := t.In(beijingZone)
	key := n.Format(calendarDateLayout)
	if c != nil {
		if c.isHoliday(key) {
			return true
		}
		if c.isWorkday(key) {
			return false
		}
	}
	day := n.Weekday()
	return day == time.Friday || day == time.Saturday || day == time.Sunday
}

func (c *Calendar) isHoliday(key string) bool {
	if c.holidaySet != nil {
		return c.holidaySet[key]
	}
	for _, d := range c.Holidays {
		if d == key {
			return true
		}
	}
	return false
}

func (c *Calendar) isWorkday(key string) bool {
	if c.workdaySet != nil {
		return c.workdaySet[key]
	}
	for _, d := range c.Workdays {
		if d == key {
			return true
		}
	}
	return false
}

// Allowed reports whether a player of age may play at now under c: always for an adult (18+), never for a negative age, and for a minor only from 20:00 to 21:00 Beijing time (UTC+8) on allowed days (Holidays, or Friday/Saturday/Sunday not in Workdays). A nil Calendar allows Friday, Saturday, and Sunday with no holiday or workday overrides.
func (c *Calendar) Allowed(age int, now time.Time) (bool, time.Time) {
	if age >= 18 {
		return true, time.Time{}
	}
	if age < 0 {
		return false, time.Time{}
	}
	n := now.In(beijingZone)
	return evalDayWindow(n, c.IsAllowedDay(n))
}

// GraceRemaining returns how much play time remains in the current minor window at now, and whether remaining is within warnBefore (so the game can show a countdown notice before the forced logout at 21:00 CST). Adults and players outside an open window receive (0, false).
func (c *Calendar) GraceRemaining(age int, now time.Time, warnBefore time.Duration) (remaining time.Duration, warn bool) {
	if age < 0 || age >= 18 {
		return 0, false
	}
	ok, until := c.Allowed(age, now)
	if !ok || until.IsZero() {
		return 0, false
	}
	remaining = until.Sub(now)
	if remaining < 0 {
		return 0, false
	}
	return remaining, warnBefore > 0 && remaining <= warnBefore
}
