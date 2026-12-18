package progression_test

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func TestManifestRoundTripAndLocalization(t *testing.T) {
	m := progression.Manifest{
		Version: progression.ManifestVersion,
		Packs: []progression.LevelPack{
			{
				ID:      "meadow",
				Name:    map[string]string{"en": "Meadow", "zh": "草地"},
				NameKey: "pack.meadow",
				Levels: []progression.LevelSpec{
					{
						ID:   "meadow-1",
						Name: map[string]string{"en": "First Light", "zh": "初光"},
						File: "levels/meadow-1.yaml",
						Stars: &progression.StarThresholds{
							Metric:    "moves",
							Direction: progression.LowerIsBetter,
							Two:       5,
							Three:     3,
						},
					},
					{
						ID:   "meadow-2",
						Name: map[string]string{"en": "Detour"},
						File: "levels/meadow-2.yaml",
						Stars: &progression.StarThresholds{
							Metric:    "score",
							Direction: progression.HigherIsBetter,
							One:       progression.Metric(500),
							Two:       1200,
							Three:     2500,
						},
						Unlock: &progression.UnlockRule{After: []string{"meadow-1"}},
					},
				},
			},
		},
	}

	first, err := progression.EncodeManifest(m)
	if err != nil {
		t.Fatalf("EncodeManifest: %v", err)
	}
	parsed, err := progression.ParseManifest(first)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	second, err := progression.EncodeManifest(parsed)
	if err != nil {
		t.Fatalf("second EncodeManifest: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("EncodeManifest round-trip changed bytes:\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	pack, ok := parsed.Pack("meadow")
	if !ok {
		t.Fatal("Pack(meadow) not found")
	}
	if got := pack.LocalizedName("zh-Hans"); got != "草地" {
		t.Fatalf("LocalizedName(zh-Hans) = %q, want 草地", got)
	}
	if got := pack.LocalizedName("fr"); got != "Meadow" {
		t.Fatalf("LocalizedName(fr) fallback = %q, want Meadow", got)
	}
	_, l2, ok := parsed.Level("meadow-2")
	if !ok || l2.File != "levels/meadow-2.yaml" {
		t.Fatalf("Level(meadow-2) = (%+v, %v)", l2, ok)
	}
	if got := l2.LocalizedName("ja"); got != "Detour" {
		t.Fatalf("LocalizedName(ja) = %q, want Detour", got)
	}
}

func TestManifestStarThresholdsBothDirections(t *testing.T) {
	higher := progression.StarThresholds{
		Metric:    "score",
		Direction: progression.HigherIsBetter,
		One:       progression.Metric(100),
		Two:       250,
		Three:     500,
	}
	for _, tc := range []struct {
		val  float64
		want int
	}{
		{0, 0},
		{99.9, 0},
		{100, 1},
		{249, 1},
		{250, 2},
		{499, 2},
		{500, 3},
		{900, 3},
		{math.NaN(), 0},
	} {
		if got := higher.Evaluate(tc.val); got != tc.want {
			t.Errorf("higher.Evaluate(%v) = %d, want %d", tc.val, got, tc.want)
		}
	}

	lowerWithOne := progression.StarThresholds{
		Metric:    "time",
		Direction: progression.LowerIsBetter,
		One:       progression.Metric(60),
		Two:       40,
		Three:     25,
	}
	for _, tc := range []struct {
		val  float64
		want int
	}{
		{75, 0},
		{60.1, 0},
		{60, 1},
		{41, 1},
		{40, 2},
		{26, 2},
		{25, 3},
		{0, 3},
	} {
		if got := lowerWithOne.Evaluate(tc.val); got != tc.want {
			t.Errorf("lowerWithOne.Evaluate(%v) = %d, want %d", tc.val, got, tc.want)
		}
	}

	lowerNoOne := progression.StarThresholds{
		Metric:    "moves",
		Direction: progression.LowerIsBetter,
		Two:       5,
		Three:     3,
	}
	for _, tc := range []struct {
		val  float64
		want int
	}{
		{20, 1},
		{6, 1},
		{5, 2},
		{4, 2},
		{3, 3},
		{1, 3},
	} {
		if got := lowerNoOne.Evaluate(tc.val); got != tc.want {
			t.Errorf("lowerNoOne.Evaluate(%v) = %d, want %d", tc.val, got, tc.want)
		}
	}
}

func TestManifestUnlockRulesPackAndLevel(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: world-1
    levels:
      - id: w1-1
      - id: w1-2
        unlock:
          after: [w1-1]
      - id: w1-bonus
        unlock:
          stars: 4
  - id: world-2
    unlock:
      after: [world-1]
      stars: 5
      owned: dlc-world-2
      from: "2026-12-01T00:00:00Z"
    levels:
      - id: w2-1
      - id: w2-2
        unlock:
          after: [w2-1]
          from: "2026-12-15"
`))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}

	p := progression.NewProgress(m)
	beforeLaunch := time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC)
	dec01 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	dec15 := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	owned := map[string]bool{"dlc-world-2": true}

	if !p.Unlocked("world-1", progression.UnlockContext{}) {
		t.Fatal("world-1 should be unlocked")
	}
	if !p.Unlocked("w1-1", progression.UnlockContext{}) {
		t.Fatal("w1-1 should be unlocked")
	}
	if p.Unlocked("w1-2", progression.UnlockContext{}) {
		t.Fatal("w1-2 should be locked before w1-1 is won")
	}
	if p.Unlocked("w1-bonus", progression.UnlockContext{}) {
		t.Fatal("w1-bonus should be locked before 4 stars")
	}

	p.Record("w1-1", progression.Result{Stars: 3})
	if !p.Unlocked("w1-2", progression.UnlockContext{}) {
		t.Fatal("w1-2 should unlock after w1-1")
	}
	if p.Unlocked("w1-bonus", progression.UnlockContext{}) {
		t.Fatal("w1-bonus should still be locked with 3 stars")
	}

	p.Record("w1-2", progression.Result{Stars: 2})
	if !p.Unlocked("w1-bonus", progression.UnlockContext{}) {
		t.Fatal("w1-bonus should unlock at 5 stars")
	}

	// world-2 requires world-1 completed (including w1-bonus), 5 stars, owned, and from >= 2026-12-01.
	if p.Unlocked("world-2", progression.UnlockContext{Now: dec15, Owned: owned}) {
		t.Fatal("world-2 should stay locked until w1-bonus is also completed")
	}
	p.Record("w1-bonus", progression.Result{Stars: 1})

	// Missing ownership
	if p.Unlocked("world-2", progression.UnlockContext{Now: dec01}) {
		t.Fatal("world-2 should stay locked without owned entitlement")
	}
	// Missing/zero Now or before release date
	if p.Unlocked("world-2", progression.UnlockContext{Owned: owned}) {
		t.Fatal("world-2 should stay locked when Now is zero")
	}
	if p.Unlocked("world-2", progression.UnlockContext{Now: beforeLaunch, Owned: owned}) {
		t.Fatal("world-2 should stay locked before from date")
	}
	// All satisfied -> world-2 and w2-1 unlock, w2-2 still locked (after w2-1 + dec15).
	if !p.Unlocked("world-2", progression.UnlockContext{Now: dec01, Owned: owned}) {
		t.Fatal("world-2 should unlock when all conditions pass")
	}
	if !p.Unlocked("w2-1", progression.UnlockContext{Now: dec01, Owned: owned}) {
		t.Fatal("w2-1 should unlock with world-2")
	}
	if p.Unlocked("w2-2", progression.UnlockContext{Now: dec01, Owned: owned}) {
		t.Fatal("w2-2 should be locked before w2-1 and dec15")
	}

	p.Record("w2-1", progression.Result{Stars: 2})
	if p.Unlocked("w2-2", progression.UnlockContext{Now: dec01, Owned: owned}) {
		t.Fatal("w2-2 should stay locked before 2026-12-15")
	}
	if !p.Unlocked("w2-2", progression.UnlockContext{Now: dec15, Owned: owned}) {
		t.Fatal("w2-2 should unlock on 2026-12-15 after w2-1")
	}
	// Even if w2-2's own rule passes, revoking world-2 ownership locks w2-2 via its containing pack!
	if p.Unlocked("w2-2", progression.UnlockContext{Now: dec15}) {
		t.Fatal("w2-2 must be locked when its containing pack world-2 is locked")
	}
}

func TestManifestValidationRefusesErrors(t *testing.T) {
	cases := map[string]struct {
		src   string
		field string
	}{
		"wrong version": {
			src:   "version: 2\npacks:\n  - id: p\n    levels:\n      - id: l\n",
			field: "version",
		},
		"empty packs": {
			src:   "version: 1\npacks: []\n",
			field: "packs",
		},
		"duplicate pack and level id": {
			src:   "version: 1\npacks:\n  - id: same\n    levels:\n      - id: same\n",
			field: "packs[0].levels[0].id",
		},
		"higher thresholds out of order": {
			src:   "version: 1\npacks:\n  - id: p\n    levels:\n      - id: l\n        stars:\n          metric: score\n          direction: higher\n          two: 300\n          three: 200\n",
			field: "packs[0].levels[0].stars.two",
		},
		"lower thresholds out of order": {
			src:   "version: 1\npacks:\n  - id: p\n    levels:\n      - id: l\n        stars:\n          metric: moves\n          direction: lower\n          two: 3\n          three: 5\n",
			field: "packs[0].levels[0].stars.three",
		},
		"unknown after ref": {
			src:   "version: 1\npacks:\n  - id: p\n    levels:\n      - id: l\n        unlock:\n          after: [missing]\n",
			field: "packs[0].levels[0].unlock.after[0]",
		},
		"invalid from date": {
			src:   "version: 1\npacks:\n  - id: p\n    unlock:\n      from: tomorrow\n    levels:\n      - id: l\n",
			field: "packs[0].unlock.from",
		},
		"dependency cycle": {
			src:   "version: 1\npacks:\n  - id: p\n    unlock:\n      after: [l]\n    levels:\n      - id: l\n",
			field: "packs",
		},
	}

	for name, tc := range cases {
		_, err := progression.ParseManifest([]byte(tc.src))
		le, ok := loaderr.As(err)
		if !ok || le.Field != tc.field {
			t.Errorf("%s: err = %v, want *loaderr.Error for field %q", name, err, tc.field)
		}
	}

	for name, src := range map[string]string{
		"unknown top field":   "version: 1\nextra: true\npacks:\n  - id: p\n    levels:\n      - id: l\n",
		"unknown level field": "version: 1\npacks:\n  - id: p\n    levels:\n      - id: l\n        par: 3\n",
		"trailing doc":        "version: 1\npacks:\n  - id: p\n    levels:\n      - id: l\n---\nversion: 1\n",
	} {
		if _, err := progression.ParseManifest([]byte(src)); err == nil {
			t.Errorf("%s: ParseManifest accepted invalid YAML", name)
		} else if _, ok := loaderr.As(err); !ok {
			t.Errorf("%s: err %v is not a *loaderr.Error", name, err)
		}
	}
}

func TestManifestThresholdAndValidationEdgeCases(t *testing.T) {
	// Equal and negative thresholds are valid in both directions.
	equalHigher := progression.StarThresholds{
		Metric:    "delta",
		Direction: progression.HigherIsBetter,
		One:       progression.Metric(-10),
		Two:       0,
		Three:     0,
	}
	if got := equalHigher.Evaluate(-11); got != 0 {
		t.Fatalf("equalHigher(-11) = %d, want 0", got)
	}
	if got := equalHigher.Evaluate(-10); got != 1 {
		t.Fatalf("equalHigher(-10) = %d, want 1", got)
	}
	if got := equalHigher.Evaluate(0); got != 3 {
		t.Fatalf("equalHigher(0) = %d, want 3", got)
	}
	if got := equalHigher.Evaluate(math.Inf(1)); got != 3 {
		t.Fatalf("equalHigher(+Inf) = %d, want 3", got)
	}
	if got := equalHigher.Evaluate(math.Inf(-1)); got != 0 {
		t.Fatalf("equalHigher(-Inf) = %d, want 0", got)
	}

	equalLower := progression.StarThresholds{
		Metric:    "time",
		Direction: progression.LowerIsBetter,
		One:       progression.Metric(10),
		Two:       10,
		Three:     10,
	}
	if got := equalLower.Evaluate(10); got != 3 {
		t.Fatalf("equalLower(10) = %d, want 3", got)
	}
	if got := equalLower.Evaluate(10.1); got != 0 {
		t.Fatalf("equalLower(10.1) = %d, want 0", got)
	}
	if got := equalLower.Evaluate(math.Inf(-1)); got != 3 {
		t.Fatalf("equalLower(-Inf) = %d, want 3", got)
	}
	if got := equalLower.Evaluate(math.Inf(1)); got != 0 {
		t.Fatalf("equalLower(+Inf) = %d, want 0", got)
	}

	for name, tc := range map[string]struct {
		src   string
		field string
	}{
		"multi-hop cycle": {
			src:   "version: 1\npacks:\n  - id: p1\n    unlock:\n      after: [l2]\n    levels:\n      - id: l1\n  - id: p2\n    unlock:\n      after: [p1]\n    levels:\n      - id: l2\n",
			field: "packs",
		},
		"duplicate after entry": {
			src:   "version: 1\npacks:\n  - id: p1\n    levels:\n      - id: l1\n      - id: l2\n        unlock:\n          after: [l1, l1]\n",
			field: "packs[0].levels[1].unlock.after[1]",
		},
		"duplicate pack ids": {
			src:   "version: 1\npacks:\n  - id: p1\n    levels:\n      - id: l1\n  - id: p1\n    levels:\n      - id: l2\n",
			field: "packs[1].id",
		},
		"non-finite threshold": {
			src:   "version: 1\npacks:\n  - id: p1\n    levels:\n      - id: l1\n        stars:\n          metric: score\n          two: .nan\n          three: 100\n",
			field: "packs[0].levels[0].stars.two",
		},
	} {
		_, err := progression.ParseManifest([]byte(tc.src))
		le, ok := loaderr.As(err)
		if !ok || le.Field != tc.field {
			t.Errorf("%s: err = %v, want *loaderr.Error for field %q", name, err, tc.field)
		}
	}
}
