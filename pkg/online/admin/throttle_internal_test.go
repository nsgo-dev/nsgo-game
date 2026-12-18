package admin

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

func newThrottleServer(t *testing.T, now *time.Time) *Server {
	t.Helper()
	s, err := New(Options{
		Operators: &Operators{Version: OperatorsVersion, Operators: []Operator{{ID: "vic", Role: RoleViewer}, {ID: "ada", Role: RoleOwner}}},
		Audit:     discardAudit{},
		Now:       func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type discardAudit struct{}

func (discardAudit) Log(audit.Record) {}

// TestFailureTableOverflowKeepsLocks checks that filling the failure table with IDs that are not operators neither lifts an operator's lock nor stops operators signing in.
func TestFailureTableOverflowKeepsLocks(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s := newThrottleServer(t, &now)
	for range maxFailures {
		if !s.reserve("vic", true) {
			t.Fatal("vic refused before its lock")
		}
		s.settle("vic", attemptRefused)
	}
	if s.reserve("vic", true) {
		t.Fatal("vic not locked")
	}
	// Spray IDs that are not operators until the table is full of entries that are neither locked nor in flight, then of ones that are.
	for i := range 2 * maxFailureEntries {
		id := "x" + strconv.Itoa(i)
		if s.reserve(id, false) {
			s.settle(id, attemptRefused)
		}
	}
	if s.reserve("vic", true) {
		t.Error("the lock was lifted by a full failure table")
	}
	if len(s.failures) > maxFailureEntries+1 {
		t.Errorf("failure table holds %d entries", len(s.failures))
	}
	// Fill the table with locked IDs: one that is not an operator is refused, an operator is not.
	for k := range s.failures {
		if strings.HasPrefix(k, "x") {
			delete(s.failures, k)
		}
	}
	for i := 0; len(s.failures) < maxFailureEntries; i++ {
		id := "y" + strconv.Itoa(i)
		for range maxFailures {
			if s.reserve(id, false) {
				s.settle(id, attemptRefused)
			}
		}
	}
	if s.reserve("stranger", false) {
		t.Error("a new ID that is not an operator was admitted to a table full of locks")
	}
	if !s.reserve("ada", true) {
		t.Error("an operator was refused because the table is full")
	}
	s.settle("ada", attemptAccepted)
	if _, ok := s.failures["ada"]; ok {
		t.Error("an accepted sign-in left its entry")
	}
	// An attempt that checked nothing neither counts nor clears.
	now = now.Add(lockout + time.Second)
	s.reserve("vic", true)
	s.settle("vic", attemptRefused)
	s.reserve("vic", true)
	s.settle("vic", attemptUnchecked)
	if f := s.failures["vic"]; f == nil || f.count != 1 || f.pending != 0 {
		t.Errorf("vic's entry %+v, want one refusal and none in flight", f)
	}
}

// TestFileStampSeesSameSizeChanges checks that a reload notices a rewrite of the operators file with content of the same size and modification time, as a password change is.
func TestFileStampSeesSameSizeChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operators.yaml")
	mod := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	write := func(data string) fileStamp {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
		return stampOf(path)
	}
	if a, b := write("password: aaaa\n"), write("password: bbbb\n"); a == b {
		t.Error("same stamp for different content of the same size and time")
	}
	if stampOf(filepath.Join(t.TempDir(), "missing")).ok {
		t.Error("a missing file has a stamp")
	}
}
