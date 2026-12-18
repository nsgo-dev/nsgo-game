package progression_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func TestPackRoundTripAndUnlocks(t *testing.T) {
	p := progression.Pack{Version: 1, Levels: []progression.Level{{ID: "one", Stars: 3}, {ID: "two", Stars: 3, UnlockAt: 2}}}
	b, err := progression.Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := progression.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Unlocked("one", 0) || got.Unlocked("two", 1) || !got.Unlocked("two", 2) {
		t.Fatal("unlock thresholds are wrong")
	}
}

func TestPackRejectsInvalidLevel(t *testing.T) {
	_, err := progression.Parse([]byte("version: 1\nlevels:\n- id: one\n  stars: 4\n"))
	if err == nil {
		t.Fatal("invalid stars were accepted")
	}
}

func TestPackRejectsWhitespaceIDs(t *testing.T) {
	pack := progression.Pack{Version: 1, Levels: []progression.Level{{ID: " level-1", Stars: 1}}}
	if err := pack.Validate(); err == nil {
		t.Fatal("Validate accepted a level ID with surrounding whitespace")
	}
}

func TestParseRefusesBadPacks(t *testing.T) {
	for name, tc := range map[string]struct{ src, field string }{
		"duplicate id":      {"version: 1\nlevels:\n- {id: one, stars: 1}\n- {id: one, stars: 2}\n", "levels[1].id"},
		"negative unlockAt": {"version: 1\nlevels:\n- {id: one, stars: 1, unlockAt: -1}\n", "levels[0].unlockAt"},
		"wrong version":     {"version: 2\nlevels:\n- {id: one, stars: 1}\n", "version"},
		"empty pack":        {"version: 1\n", "levels"},
	} {
		_, err := progression.Parse([]byte(tc.src))
		le, ok := loaderr.As(err)
		if !ok || le.Field != tc.field {
			t.Errorf("%s: err = %v, want a *loaderr.Error for %s", name, err, tc.field)
		}
	}
	for name, src := range map[string]string{
		"unknown field":     "version: 1\nlevels:\n- {id: one, stars: 1, best: 3}\n",
		"trailing document": "version: 1\nlevels:\n- {id: one, stars: 1}\n---\nversion: 1\n",
	} {
		if _, err := progression.Parse([]byte(src)); err == nil {
			t.Errorf("%s: Parse accepted\n%s", name, src)
		} else if _, ok := loaderr.As(err); !ok {
			t.Errorf("%s: err %v is not a *loaderr.Error", name, err)
		}
	}
}
