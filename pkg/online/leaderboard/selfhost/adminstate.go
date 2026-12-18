package selfhost

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// AdminStateVersion is the version of the operator state file (AdminState) this package reads and writes.
const AdminStateVersion = 1

// MaxHideReason is the longest reason, in bytes, an operator may give for hiding an account.
const MaxHideReason = 256

// Hidden is an operator's hiding of an account on a board. While it is in force, the board's pages leave the account out for everyone but the account itself, which still sees its own entry and rank.
type Hidden struct {
	// Board is the board's name.
	Board string `yaml:"board"`
	// Account is the hidden account's ID.
	Account string `yaml:"account"`
	// Until is when the hiding ends; zero hides the account until an operator unhides it.
	Until time.Time `yaml:"until,omitempty"`
	// Reason is the operator's note, up to MaxHideReason bytes; it is never shown to players.
	Reason string `yaml:"reason,omitempty"`
	// By is the operator who hid the account, as an audit record names it ("op:ada").
	By string `yaml:"by,omitempty"`
	// At is when the account was hidden.
	At time.Time `yaml:"at"`
}

// Active reports whether h hides its account at now.
func (h Hidden) Active(now time.Time) bool {
	return h.Until.IsZero() || now.Before(h.Until)
}

// BoardReset is an operator's reset of a daily, weekly or monthly board: the period in force at At ended there and a new one began, running to the end of the period the board's reset would have ended anyway.
type BoardReset struct {
	// Board is the board's name.
	Board string `yaml:"board"`
	// At is when the new period began, in whole seconds.
	At time.Time `yaml:"at"`
}

// AdminState is what operators changed on the boards beside their scores: the hidden accounts and the manual resets. A Store keeps it; FileStore writes it as _admin.yaml in its directory, a name no board directory can take because board names begin with a letter or digit:
//
//	version: 1
//	hidden:
//	  - board: weekly-sprint
//	    account: acct-9
//	    until: 2026-12-07T00:00:00Z
//	    reason: under review
//	    by: op:ada
//	    at: 2026-11-30T10:00:00Z
//	resets:
//	  - board: weekly-sprint
//	    at: 2026-11-25T10:00:00Z
//
// Unknown fields, duplicate keys and trailing documents are refused. Marshal writes times in UTC, the hidden accounts sorted by board and account and the resets by board and time, so a file in that form reads back and writes again byte for byte.
type AdminState struct {
	// Version is the schema version; it must be AdminStateVersion.
	Version int `yaml:"version"`
	// Hidden are the hidden accounts, at most one per board and account.
	Hidden []Hidden `yaml:"hidden,omitempty"`
	// Resets are the manual resets, at most one per board and time.
	Resets []BoardReset `yaml:"resets,omitempty"`
}

// ParseAdminState decodes and validates an operator state file. Errors name the line and field.
func ParseAdminState(data []byte) (AdminState, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return AdminState{}, loaderr.Locate(loaderr.Errorf("version", fmt.Sprintf("start the file with version: %d", AdminStateVersion), "selfhost: admin state: empty file"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var s AdminState
	if err := dec.Decode(&s); err != nil {
		return AdminState{}, loaderr.Locate(fmt.Errorf("selfhost: admin state: %w", err), "", data, "check the YAML syntax and field names of the operator state file")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return AdminState{}, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the operator state file", "selfhost: admin state: unexpected trailing content"), "", data, "")
	}
	for i := range s.Hidden {
		h := &s.Hidden[i]
		h.At = h.At.UTC()
		if !h.Until.IsZero() {
			h.Until = h.Until.UTC()
		}
	}
	for i := range s.Resets {
		s.Resets[i].At = s.Resets[i].At.UTC()
	}
	if err := s.Validate(); err != nil {
		return AdminState{}, loaderr.Locate(err, "", data, "")
	}
	return s, nil
}

// Validate checks the version, that every board name and account ID is valid, that reasons fit MaxHideReason, that times are set (a reset's in whole seconds), and that no board and account, or board and reset time, appears twice.
func (s AdminState) Validate() error {
	switch {
	case s.Version == 0:
		return loaderr.Errorf("version", fmt.Sprintf("add version: %d", AdminStateVersion), "selfhost: admin state: missing version")
	case s.Version != AdminStateVersion:
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d; this build reads no other", AdminStateVersion), "selfhost: admin state: unsupported version %d", s.Version)
	}
	seen := map[[2]string]bool{}
	for i, h := range s.Hidden {
		path := fmt.Sprintf("hidden[%d]", i)
		if err := h.validate(path); err != nil {
			return err
		}
		k := [2]string{h.Board, h.Account}
		if seen[k] {
			return loaderr.Errorf(path+".account", "keep one entry per board and account", "selfhost: admin state: account %q is hidden twice on board %q", h.Account, h.Board)
		}
		seen[k] = true
	}
	resets := map[string]bool{}
	for i, r := range s.Resets {
		path := fmt.Sprintf("resets[%d]", i)
		if !validName(r.Board) {
			return loaderr.Errorf(path+".board", "set board to a board's name", "selfhost: admin state: invalid board name %q", r.Board)
		}
		if r.At.IsZero() || !inNanoRange(r.At) || !r.At.Equal(r.At.Truncate(time.Second)) {
			return loaderr.Errorf(path+".at", "set at to an RFC 3339 time in whole seconds", "selfhost: admin state: reset of board %q needs a time in whole seconds", r.Board)
		}
		k := r.Board + "\x00" + resetPeriodID(r.At)
		if resets[k] {
			return loaderr.Errorf(path+".at", "keep one reset per board and time", "selfhost: admin state: board %q is reset twice at %s", r.Board, r.At.Format(time.RFC3339))
		}
		resets[k] = true
	}
	return nil
}

func (h Hidden) validate(path string) error {
	if !validName(h.Board) {
		return loaderr.Errorf(path+".board", "set board to a board's name", "selfhost: admin state: invalid board name %q", h.Board)
	}
	if !validAccount(h.Account) {
		return loaderr.Errorf(path+".account", fmt.Sprintf("set account to 1 to %d bytes of UTF-8 without control characters", MaxAccountLength), "selfhost: admin state: invalid account ID %q", h.Account)
	}
	if !validNote(h.Reason, MaxHideReason) {
		return loaderr.Errorf(path+".reason", fmt.Sprintf("keep reason to %d bytes of UTF-8 without control characters", MaxHideReason), "selfhost: admin state: invalid reason for account %q", h.Account)
	}
	if !validNote(h.By, MaxAccountLength) {
		return loaderr.Errorf(path+".by", "set by to the operator, such as op:ada", "selfhost: admin state: invalid operator for account %q", h.Account)
	}
	if h.At.IsZero() || !inNanoRange(h.At) {
		return loaderr.Errorf(path+".at", "set at to the RFC 3339 time the account was hidden", "selfhost: admin state: account %q has no time it was hidden", h.Account)
	}
	if !h.Until.IsZero() && !inNanoRange(h.Until) {
		return loaderr.Errorf(path+".until", "set until to an RFC 3339 time or remove it", "selfhost: admin state: account %q is hidden until a time out of range", h.Account)
	}
	return nil
}

// validNote reports whether s is at most limit bytes of UTF-8 without control characters; empty is valid.
func validNote(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

// Marshal validates s and encodes it as deterministic 2-space YAML: times in UTC, hidden accounts sorted by board and account, resets by board and time.
func (s AdminState) Marshal() ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	c := AdminState{Version: s.Version, Hidden: slices.Clone(s.Hidden), Resets: slices.Clone(s.Resets)}
	for i := range c.Hidden {
		c.Hidden[i].At = c.Hidden[i].At.UTC()
		if !c.Hidden[i].Until.IsZero() {
			c.Hidden[i].Until = c.Hidden[i].Until.UTC()
		}
	}
	for i := range c.Resets {
		c.Resets[i].At = c.Resets[i].At.UTC()
	}
	sortHidden(c.Hidden)
	slices.SortFunc(c.Resets, func(a, b BoardReset) int {
		if c := strings.Compare(a.Board, b.Board); c != 0 {
			return c
		}
		return a.At.Compare(b.At)
	})
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("selfhost: admin state: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("selfhost: admin state: %w", err)
	}
	return buf.Bytes(), nil
}

// sortHidden sorts hidden accounts by board, then account.
func sortHidden(h []Hidden) {
	slices.SortFunc(h, func(a, b Hidden) int {
		if c := strings.Compare(a.Board, b.Board); c != 0 {
			return c
		}
		return strings.Compare(a.Account, b.Account)
	})
}

// resetPeriodLayout is the form of the ID of a period a manual reset began: the reset's UTC time in ISO 8601 basic format, which sorts after the date of the period it split and holds no character a file name may not.
const resetPeriodLayout = "20060102T150405Z"

// resetPeriodID returns the ID of the period a manual reset at t began.
func resetPeriodID(t time.Time) string { return t.UTC().Format(resetPeriodLayout) }

// parseResetPeriodID returns the time of the manual reset whose period has ID id, and false when id is not in that form.
func parseResetPeriodID(id string) (time.Time, bool) {
	t, err := time.Parse(resetPeriodLayout, id)
	return t, err == nil && t.Format(resetPeriodLayout) == id
}
