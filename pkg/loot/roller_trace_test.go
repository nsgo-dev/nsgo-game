package loot_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

func mustRollTrace(t testing.TB, r *loot.Roller, table string) ([]loot.Drop, []loot.Pick) {
	t.Helper()
	drops, picks, err := r.AppendRollTrace(nil, nil, table)
	if err != nil {
		t.Fatalf("AppendRollTrace(%q): %v", table, err)
	}
	return drops, picks
}

// TestAppendRollTraceMatchesAppendRoll rolls the same seed with and without a trace across nested tables, count and rolls ranges, nothing entries and hard and soft pity, and checks the drops, the stream and the pity counters never diverge.
func TestAppendRollTraceMatchesAppendRoll(t *testing.T) {
	lib := mustLibrary(t, hardPityDoc+`
  - name: soft
    entries:
      - item: rare
        weight: 0.01
      - item: common
        weight: 1
    pity:
      - name: rare
        item: rare
        softFrom: 3
        softStep: 0.5
  - name: boss
    guaranteed:
      - table: soft
        count: {min: 0, max: 2}
    rolls: {min: 1, max: 3}
    entries:
      - table: banner
        weight: 1
        count: {min: 1, max: 2}
      - table: soft
        weight: 1
      - nothing: true
        weight: 1
`)
	plain := loot.NewRoller(lib, random.New(41))
	traced := loot.NewRoller(lib, random.New(41))
	var want, got []loot.Drop
	var picks []loot.Pick
	for i := range 2000 {
		table := []string{"boss", "banner", "soft"}[i%3]
		var err error
		if want, err = plain.AppendRoll(want[:0], table); err != nil {
			t.Fatal(err)
		}
		if got, picks, err = traced.AppendRollTrace(got[:0], picks[:0], table); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("roll %d of %q: traced drops %+v, untraced %+v", i, table, got, want)
		}
		if len(picks) == 0 {
			t.Fatalf("roll %d of %q: empty trace", i, table)
		}
		if plain.Stream().State() != traced.Stream().State() {
			t.Fatalf("roll %d of %q: the trace changed stream consumption", i, table)
		}
		if !reflect.DeepEqual(plain.State(), traced.State()) {
			t.Fatalf("roll %d of %q: the trace changed the pity counters", i, table)
		}
	}
}

// TestRollTraceReportsHardPity checks, for several GuaranteeAt values, that Forced is true exactly on the picks where the hard rule fires, that it names the rule, and that natural hits of the target are reported as picks of the same entry without Forced.
func TestRollTraceReportsHardPity(t *testing.T) {
	for _, n := range []int{1, 2, 5, 10} {
		t.Run(fmt.Sprintf("guaranteeAt=%d", n), func(t *testing.T) {
			lib := mustLibrary(t, fmt.Sprintf(`
version: 1
tables:
  - name: banner
    entries:
      - item: common
        weight: 6
      - item: rare
        weight: 1
    pity:
      - name: rare-pity
        item: rare
        guaranteeAt: %d
`, n))
			r := loot.NewRoller(lib, random.New(uint64(n)))
			forced, natural := 0, 0
			for pull := range 3000 {
				misses, _ := r.Misses("banner", "rare-pity")
				drops, picks := mustRollTrace(t, r, "banner")
				if len(picks) != 1 || len(drops) != 1 {
					t.Fatalf("pull %d: picks %+v, drops %+v", pull, picks, drops)
				}
				p := picks[0]
				wantEntry := map[string]int{"common": 0, "rare": 1}[drops[0].Item]
				if p.Table != "banner" || p.Entry != wantEntry {
					t.Fatalf("pull %d: pick %+v for drop %q", pull, p, drops[0].Item)
				}
				wantForced := misses+1 >= n
				if p.Forced != wantForced {
					t.Fatalf("pull %d: Forced = %v after %d misses, want %v", pull, p.Forced, misses, wantForced)
				}
				switch {
				case p.Forced:
					if p.Rule != "rare-pity" || p.Entry != 1 {
						t.Fatalf("pull %d: forced pick %+v", pull, p)
					}
					forced++
				case p.Rule != "":
					t.Fatalf("pull %d: unforced pick names rule %q", pull, p.Rule)
				case p.Entry == 1:
					natural++
				}
			}
			if forced == 0 {
				t.Fatal("the hard rule never fired")
			}
			if n > 1 && natural == 0 {
				t.Fatal("the target was never picked without pity")
			}
		})
	}
}

// TestRollTraceSoftRampAndOverlappingHardRules checks that a pick a soft ramp made nearly certain, and a pick of the first of two hard rules due at once, are reported as they happened: the soft pick unforced, the later hard rule forcing the next pick.
func TestRollTraceSoftRampAndOverlappingHardRules(t *testing.T) {
	lib := mustLibrary(t, `
version: 1
tables:
  - name: t
    entries:
      - item: rare
        weight: 0.000001
      - item: common
        weight: 1
    pity:
      - name: ramp
        item: rare
        softFrom: 2
        softStep: 1000000
`)
	r := loot.NewRoller(lib, random.New(5))
	sawRare := false
	for pull := range 200 {
		_, picks := mustRollTrace(t, r, "t")
		if picks[0].Forced || picks[0].Rule != "" {
			t.Fatalf("pull %d: a soft rule forced %+v", pull, picks[0])
		}
		sawRare = sawRare || picks[0].Entry == 0
	}
	if !sawRare {
		t.Fatal("the soft ramp never picked the target")
	}

	lib = mustLibrary(t, hardPityDoc)
	r = loot.NewRoller(lib, random.New(11))
	var trace []loot.Pick
	for range 91 {
		var err error
		if _, trace, err = r.AppendRollTrace(nil, trace, "banner"); err != nil {
			t.Fatal(err)
		}
	}
	// Pull 90 is due for both rules; the five-star rule comes first, so the four-star rule forces pull 91 instead.
	for i, want := range map[int][]loot.Pick{
		9:  {{Table: "banner", Entry: 1, Forced: true, Rule: "four"}, {Table: "four-star", Entry: 0}},
		89: {{Table: "banner", Entry: 0, Forced: true, Rule: "five"}, {Table: "five-star", Entry: 0}},
		90: {{Table: "banner", Entry: 1, Forced: true, Rule: "four"}, {Table: "four-star", Entry: 0}},
	} {
		// Each banner pull adds one banner pick plus one nested pick when it lands on a star table; count banner picks to find pull i.
		pull := -1
		for j, p := range trace {
			if p.Table != "banner" {
				continue
			}
			if pull++; pull == i {
				if !reflect.DeepEqual(trace[j:j+2], want) {
					t.Fatalf("pull %d: trace %+v, want %+v", i+1, trace[j:j+2], want)
				}
				break
			}
		}
		if pull != i {
			t.Fatalf("trace has no pull %d", i+1)
		}
	}
}

// TestRollTraceVisitOrder checks that a trace lists the picks of nested tables, including ones a guaranteed entry rolls, right after the pick that reached them, and that it tells apart two entries that both drop nothing.
func TestRollTraceVisitOrder(t *testing.T) {
	lib := mustLibrary(t, `
version: 1
tables:
  - name: boss
    guaranteed:
      - table: gems
    rolls: 2
    entries:
      - table: common
        weight: 1
      - nothing: true
        weight: 1
      - nothing: true
        weight: 1
  - name: gems
    entries:
      - item: ruby
        weight: 1
  - name: common
    entries:
      - item: potion
        weight: 1
      - nothing: true
        weight: 1
`)
	r := loot.NewRoller(lib, random.New(8))
	empties := map[int]int{}
	for roll := range 500 {
		drops, picks := mustRollTrace(t, r, "boss")
		if len(picks) == 0 || picks[0] != (loot.Pick{Table: "gems", Entry: 0}) {
			t.Fatalf("roll %d: trace %+v does not start with the guaranteed gems pick", roll, picks)
		}
		rest := picks[1:]
		potions := 0
		for range 2 {
			if len(rest) == 0 || rest[0].Table != "boss" {
				t.Fatalf("roll %d: trace %+v is missing a boss pick", roll, picks)
			}
			e := rest[0].Entry
			rest = rest[1:]
			if e != 0 {
				empties[e]++
				continue
			}
			if len(rest) == 0 || rest[0].Table != "common" {
				t.Fatalf("roll %d: trace %+v has no common pick after boss picked it", roll, picks)
			}
			if rest[0].Entry == 0 {
				potions++
			}
			rest = rest[1:]
		}
		if len(rest) != 0 {
			t.Fatalf("roll %d: trace %+v has extra picks", roll, picks)
		}
		got := 0
		for _, d := range drops {
			if d.Item == "potion" {
				got++
			}
		}
		if got != potions {
			t.Fatalf("roll %d: %d potion drops, trace says %d", roll, got, potions)
		}
	}
	if empties[1] == 0 || empties[2] == 0 {
		t.Fatalf("the two nothing entries were not told apart: %v", empties)
	}
}

func TestAppendRollTraceUnknownTable(t *testing.T) {
	lib := mustLibrary(t, weightedDoc)
	stream := random.New(9)
	r := loot.NewRoller(lib, stream)
	before := stream.State()
	dst := []loot.Drop{{Item: "kept", Count: 1}}
	trace := []loot.Pick{{Table: "kept"}}
	gotDrops, gotTrace, err := r.AppendRollTrace(dst, trace, "missing")
	if !errors.Is(err, loot.ErrUnknownTable) {
		t.Fatalf("err = %v, want ErrUnknownTable", err)
	}
	if !reflect.DeepEqual(gotDrops, dst) || !reflect.DeepEqual(gotTrace, trace) || stream.State() != before {
		t.Fatal("a failed traced roll changed dst or trace or drew from the stream")
	}
}

func TestAppendRollTraceDoesNotAllocate(t *testing.T) {
	lib := mustLibrary(t, hardPityDoc)
	r := loot.NewRoller(lib, random.New(4))
	buf := make([]loot.Drop, 0, 16)
	trace := make([]loot.Pick, 0, 16)
	allocs := testing.AllocsPerRun(1000, func() {
		buf, trace, _ = r.AppendRollTrace(buf[:0], trace[:0], "banner")
	})
	if allocs != 0 {
		t.Fatalf("AppendRollTrace allocated %.1f times per roll", allocs)
	}
}
