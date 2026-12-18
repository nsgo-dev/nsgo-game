package progression_test

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestProgressRecordThresholdsNextAndTotals(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: p1
    levels:
      - id: alpha
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: beta
        stars:
          metric: score
          direction: higher
          one: 100
          two: 200
          three: 400
        unlock:
          after: [alpha]
  - id: p2
    unlock:
      stars: 4
    levels:
      - id: gamma
`))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}

	p := progression.NewProgress(m)
	next, ok := p.Next(progression.UnlockContext{})
	if !ok || next.ID != "alpha" {
		t.Fatalf("initial Next = (%+v, %v), want alpha", next, ok)
	}

	// Lower-is-better metric computes 1 star at 7 moves, then improves at 4 moves (2 stars), rejects 6 moves.
	if !p.Record("alpha", progression.Result{Value: progression.Metric(7)}) {
		t.Fatal("first record for alpha should improve")
	}
	if got := p.Stars("alpha"); got != 1 {
		t.Fatalf("alpha stars = %d, want 1", got)
	}
	if !p.Record("alpha", progression.Result{Value: progression.Metric(4)}) {
		t.Fatal("4 moves should improve on 7 moves")
	}
	if got := p.Stars("alpha"); got != 2 {
		t.Fatalf("alpha stars = %d, want 2", got)
	}
	if p.Record("alpha", progression.Result{Value: progression.Metric(6)}) {
		t.Fatal("6 moves should not beat 4 moves")
	}
	// Zero value is valid for lower-is-better and improves metric even at 3 stars.
	if !p.Record("alpha", progression.Result{Value: progression.Metric(3)}) {
		t.Fatal("3 moves should earn 3 stars")
	}
	if !p.Record("alpha", progression.Result{Value: progression.Metric(0)}) {
		t.Fatal("0 moves should beat 3 moves")
	}
	best, hasBest := p.Best("alpha")
	if !hasBest || best.Stars != 3 || best.Value == nil || *best.Value != 0 {
		t.Fatalf("alpha Best = (%+v, %v), want 3 stars value 0", best, hasBest)
	}

	next, ok = p.Next(progression.UnlockContext{})
	if !ok || next.ID != "beta" {
		t.Fatalf("Next after alpha = (%+v, %v), want beta", next, ok)
	}

	// Score below 1-star threshold records 0 stars so beta stays unwon.
	p.Record("beta", progression.Result{Value: progression.Metric(50)})
	if got := p.Stars("beta"); got != 0 {
		t.Fatalf("beta stars below threshold = %d, want 0", got)
	}
	p.Record("beta", progression.Result{Value: progression.Metric(250)})
	if got := p.Stars("beta"); got != 2 {
		t.Fatalf("beta stars = %d, want 2", got)
	}

	totals, ok := p.PackTotals("p1")
	if !ok {
		t.Fatal("PackTotals(p1) missing")
	}
	if totals.EarnedStars != 5 || totals.MaxStars != 6 || totals.CompletedLevels != 2 || totals.TotalLevels != 2 {
		t.Fatalf("PackTotals(p1) = %+v", totals)
	}
	if p.TotalStars() != 5 {
		t.Fatalf("TotalStars = %d, want 5", p.TotalStars())
	}

	next, ok = p.Next(progression.UnlockContext{})
	if !ok || next.ID != "gamma" {
		t.Fatalf("Next after 5 stars = (%+v, %v), want gamma", next, ok)
	}
	p.Record("gamma", progression.Result{Stars: 3})
	if _, ok := p.Next(progression.UnlockContext{}); ok {
		t.Fatal("Next should return false once every unlocked level is won")
	}
}

func TestManifestReorderAndUnknownLevelPreservation(t *testing.T) {
	v1, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: p1
    levels:
      - id: first
      - id: seasonal
        stars:
          metric: score
          direction: higher
          two: 100
          three: 200
      - id: second
`))
	if err != nil {
		t.Fatal(err)
	}

	p := progression.NewProgress(v1)
	p.Record("first", progression.Result{Stars: 2})
	p.Record("seasonal", progression.Result{Stars: 3, Value: progression.Metric(350)})
	p.Record("second", progression.Result{Stars: 1})

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}

	// Update manifest: remove "seasonal" and reorder "second" before "first".
	v2, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: p1
    levels:
      - id: second
      - id: first
`))
	if err != nil {
		t.Fatal(err)
	}

	var loaded progression.Progress
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	loaded.Bind(v2)

	// Reordered levels keep their progress; removed level is ignored in totals and Next.
	if loaded.Stars("first") != 2 || loaded.Stars("second") != 1 {
		t.Fatalf("reordered stars = first:%d second:%d", loaded.Stars("first"), loaded.Stars("second"))
	}
	if loaded.TotalStars() != 3 {
		t.Fatalf("TotalStars with seasonal removed = %d, want 3", loaded.TotalStars())
	}
	totals, ok := loaded.PackTotals("p1")
	if !ok || totals.EarnedStars != 3 || totals.TotalLevels != 2 {
		t.Fatalf("PackTotals with seasonal removed = %+v", totals)
	}

	// Saving and reloading preserves the unknown "seasonal" record until a later manifest restores it.
	raw2, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	var restored progression.Progress
	if err := json.Unmarshal(raw2, &restored); err != nil {
		t.Fatal(err)
	}
	restored.Bind(v1)
	if restored.TotalStars() != 6 {
		t.Fatalf("TotalStars after seasonal returns = %d, want 6", restored.TotalStars())
	}
	best, ok := restored.Best("seasonal")
	if !ok || best.Stars != 3 || best.Value == nil || *best.Value != 350 {
		t.Fatalf("seasonal Best lost = (%+v, %v)", best, ok)
	}
}

func TestCloudMergeBestPerLevelWins(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: p1
    levels:
      - id: score-lvl
        stars:
          metric: score
          direction: higher
          two: 100
          three: 200
      - id: speed-lvl
        stars:
          metric: time
          direction: lower
          two: 30
          three: 15
      - id: bonus-lvl
`))
	if err != nil {
		t.Fatal(err)
	}

	deviceA := progression.NewProgress(m)
	deviceA.Record("score-lvl", progression.Result{Stars: 2, Value: progression.Metric(150)})
	deviceA.Record("speed-lvl", progression.Result{Stars: 3, Value: progression.Metric(12.5)})
	deviceA.Record("retired-a", progression.Result{Stars: 2, Value: progression.Metric(80)})

	deviceB := progression.NewProgress(m)
	deviceB.Record("score-lvl", progression.Result{Stars: 3, Value: progression.Metric(260)})
	deviceB.Record("speed-lvl", progression.Result{Stars: 2, Value: progression.Metric(22.0)})
	deviceB.Record("bonus-lvl", progression.Result{Stars: 1})
	deviceB.Record("retired-b", progression.Result{Stars: 3, Value: progression.Metric(99)})

	ab := progression.Merge(deviceA, deviceB, m)
	ba := progression.Merge(deviceB, deviceA, m)
	if !reflect.DeepEqual(ab.Levels, ba.Levels) {
		t.Fatalf("Merge is not commutative:\nAB: %+v\nBA: %+v", ab.Levels, ba.Levels)
	}

	if got := ab.Stars("score-lvl"); got != 3 {
		t.Fatalf("merged score-lvl stars = %d, want 3", got)
	}
	if b, _ := ab.Best("score-lvl"); b.Value == nil || *b.Value != 260 {
		t.Fatalf("merged score-lvl value = %v, want 260", b.Value)
	}
	if got := ab.Stars("speed-lvl"); got != 3 {
		t.Fatalf("merged speed-lvl stars = %d, want 3", got)
	}
	if b, _ := ab.Best("speed-lvl"); b.Value == nil || *b.Value != 12.5 {
		t.Fatalf("merged speed-lvl value = %v, want 12.5", b.Value)
	}
	if ab.Stars("bonus-lvl") != 1 || ab.Stars("retired-a") != 2 || ab.Stars("retired-b") != 3 {
		t.Fatalf("merged levels missing entries: %+v", ab.Levels)
	}

	// Idempotent merge.
	again := progression.Merge(ab, ab, m)
	if !reflect.DeepEqual(again.Levels, ab.Levels) {
		t.Fatal("Merge is not idempotent")
	}
}

func TestSaveAndLoadProgressThroughSaveStore(t *testing.T) {
	var store *save.Store
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store = save.NewStorageStore(cx.Storage(), "progressiontest", save.WithVersion(progression.ProgressVersion))
		return core.View{}
	})

	if _, err := progression.LoadProgress(store, "progress"); !errors.Is(err, save.ErrNotFound) {
		t.Fatalf("initial LoadProgress err = %v, want ErrNotFound", err)
	}

	p := progression.NewProgress()
	p.Record("meadow-1", progression.Result{Stars: 3, Value: progression.Metric(3)})
	p.Record("retired-lvl", progression.Result{Stars: 1})
	if err := progression.SaveProgress(store, "progress", p); err != nil {
		t.Fatalf("SaveProgress: %v", err)
	}

	// Copy storage to simulate restart.
	kept := map[string]string{}
	st := app.Storage()
	for _, k := range st.Keys() {
		kept[k], _ = st.GetItem(k)
	}
	var store2 *save.Store
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store2 = save.NewStorageStore(cx.Storage(), "progressiontest", save.WithVersion(progression.ProgressVersion))
		return core.View{}
	}, nsgotest.Storage(kept))

	loaded, err := progression.LoadProgress(store2, "progress")
	if err != nil {
		t.Fatalf("LoadProgress: %v", err)
	}
	if !reflect.DeepEqual(loaded.Levels, p.Levels) {
		t.Fatalf("loaded = %+v, want %+v", loaded.Levels, p.Levels)
	}

	// Reject unknown JSON fields cleanly.
	var bad progression.Progress
	if err := json.Unmarshal([]byte(`{"version":1,"unknown":123}`), &bad); err == nil {
		t.Fatal("UnmarshalJSON accepted unknown field")
	}
}

func TestProgressEdgeCasesAndAssociativity(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: p1
    unlock:
      from: "2026-12-01T00:00:00Z"
    levels:
      - id: l1
        stars: {metric: moves, direction: lower, two: 5, three: 3}
      - id: l2
        stars: {metric: score, direction: higher, two: 100, three: 200}
`))
	if err != nil {
		t.Fatal(err)
	}

	p := progression.NewProgress(m)
	// Reject invalid IDs, non-finite metrics, and empty zero-star attempts.
	for _, tc := range []struct {
		id  string
		res progression.Result
	}{
		{"", progression.Result{Stars: 1}},
		{" l1 ", progression.Result{Stars: 1}},
		{"l1", progression.Result{Value: progression.Metric(math.NaN())}},
		{"l1", progression.Result{Value: progression.Metric(math.Inf(1))}},
		{"l1", progression.Result{Value: progression.Metric(math.Inf(-1))}},
		{"l1", progression.Result{Stars: 0}},
	} {
		if p.Record(tc.id, tc.res) {
			t.Errorf("Record(%q, %+v) unexpectedly succeeded", tc.id, tc.res)
		}
	}

	// Non-UTC UnlockContext.Now instant comparison against UTC from timestamp.
	jst := time.FixedZone("JST", 9*3600)
	beforeUTC := time.Date(2026, 12, 1, 8, 59, 59, 0, jst) // 2026-11-30T23:59:59Z
	exactUTC := time.Date(2026, 12, 1, 9, 0, 0, 0, jst)    // 2026-12-01T00:00:00Z
	if p.Unlocked("p1", progression.UnlockContext{Now: beforeUTC}) {
		t.Fatal("p1 should remain locked 1s before UTC release in JST")
	}
	if !p.Unlocked("p1", progression.UnlockContext{Now: exactUTC}) {
		t.Fatal("p1 should unlock at exact UTC instant in JST")
	}

	// 3-way Merge associativity.
	a := progression.NewProgress(m)
	a.Record("l1", progression.Result{Value: progression.Metric(6)})
	a.Record("l2", progression.Result{Value: progression.Metric(120)})
	b := progression.NewProgress(m)
	b.Record("l1", progression.Result{Value: progression.Metric(4)})
	b.Record("unknown-1", progression.Result{Stars: 2})
	c := progression.NewProgress(m)
	c.Record("l1", progression.Result{Value: progression.Metric(2)})
	c.Record("l2", progression.Result{Value: progression.Metric(250)})

	left := progression.Merge(progression.Merge(a, b, m), c, m)
	right := progression.Merge(a, progression.Merge(b, c, m), m)
	if !reflect.DeepEqual(left.Levels, right.Levels) {
		t.Fatalf("Merge is not associative:\nleft:  %+v\nright: %+v", left.Levels, right.Levels)
	}
	if left.Merge(left) {
		t.Fatal("self-merge should report false")
	}

	// Strict JSON validation: missing version, future version, invalid stars, trailing tokens.
	for _, raw := range []string{
		`{}`,
		`{"levels":{"l1":{"stars":2}}}`,
		`{"version":2}`,
		`{"version":1,"levels":{"l1":{"stars":4}}}`,
		`{"version":1}{"version":1}`,
	} {
		var dst progression.Progress
		if err := json.Unmarshal([]byte(raw), &dst); err == nil {
			t.Errorf("UnmarshalJSON accepted invalid input %s", raw)
		}
	}

	// Nil store guards.
	if err := progression.SaveProgress(nil, "slot", p); err == nil {
		t.Fatal("SaveProgress(nil, ...) should fail")
	}
	if _, err := progression.LoadProgress(nil, "slot"); err == nil {
		t.Fatal("LoadProgress(nil, ...) should fail")
	}
}
