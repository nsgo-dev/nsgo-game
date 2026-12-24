package loot_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/random/randomtest"
	"go.yaml.in/yaml/v3"
)

func mustDrafter(t testing.TB, src string, seed uint64) *loot.Drafter {
	t.Helper()
	pool, err := loot.ParsePool([]byte(src))
	if err != nil {
		t.Fatalf("ParsePool: %v", err)
	}
	d, err := loot.NewDrafter(pool, random.New(seed))
	if err != nil {
		t.Fatalf("NewDrafter: %v", err)
	}
	return d
}

func choiceIDs(o loot.Offer) []string {
	out := make([]string, len(o.Choices))
	for i, c := range o.Choices {
		out[i] = c.ID
	}
	return out
}

func TestDrafterNoDuplicatesInOffer(t *testing.T) {
	const src = `
version: 1
options:
  - id: a
    weight: 50
  - id: b
    weight: 30
  - id: c
    weight: 15
  - id: d
    weight: 4
  - id: e
    weight: 1
`
	d := mustDrafter(t, src, 99)
	for range 2000 {
		o := d.Offer(4)
		if o.Short || o.Requested != 4 || len(o.Choices) != 4 {
			t.Fatalf("unexpected offer: %+v", o)
		}
		seen := map[string]bool{}
		for _, c := range o.Choices {
			if seen[c.ID] {
				t.Fatalf("duplicate choice %q in %v", c.ID, choiceIDs(o))
			}
			seen[c.ID] = true
		}
	}
}

func TestDrafterMaxedBanishedExcludedAndOutOfStockNeverAppear(t *testing.T) {
	const src = `
version: 1
options:
  - id: maxed
    weight: 100
    maxRank: 2
  - id: banished
    weight: 100
  - id: finite
    weight: 100
    copies: 2
  - id: holy
    weight: 10
    maxRank: 3
    excludes:
      - shadow
  - id: shadow
    weight: 100
    excludes:
      - holy
  - id: filler1
    weight: 1
  - id: filler2
    weight: 1
`
	d := mustDrafter(t, src, 7)

	// Max out "maxed".
	for range 2 {
		if err := d.Take("maxed"); err != nil {
			t.Fatalf("Take(maxed): %v", err)
		}
	}
	if err := d.Take("maxed"); !errors.Is(err, loot.ErrMaxRank) {
		t.Fatalf("3rd Take(maxed) = %v, want ErrMaxRank", err)
	}

	// Banish "banished".
	if err := d.Banish("banished"); err != nil {
		t.Fatalf("Banish: %v", err)
	}
	if !d.IsBanished("banished") {
		t.Fatal("IsBanished(banished) = false")
	}
	if err := d.Take("banished"); !errors.Is(err, loot.ErrBanished) {
		t.Fatalf("Take(banished) = %v, want ErrBanished", err)
	}

	// Deplete "finite".
	for range 2 {
		if err := d.Take("finite"); err != nil {
			t.Fatalf("Take(finite): %v", err)
		}
	}
	if rem, fin := d.Stock("finite"); !fin || rem != 0 {
		t.Fatalf("Stock(finite) = (%d, %v), want (0, true)", rem, fin)
	}
	if err := d.Take("finite"); !errors.Is(err, loot.ErrOutOfStock) {
		t.Fatalf("3rd Take(finite) = %v, want ErrOutOfStock", err)
	}

	// Take "holy", which excludes "shadow".
	if err := d.Take("holy"); err != nil {
		t.Fatalf("Take(holy): %v", err)
	}
	if err := d.Take("shadow"); !errors.Is(err, loot.ErrExcluded) {
		t.Fatalf("Take(shadow) = %v, want ErrExcluded", err)
	}

	// Only holy, filler1, filler2 remain eligible (3 options).
	for _, id := range []string{"maxed", "banished", "finite", "shadow"} {
		if d.Eligible(id) {
			t.Fatalf("Eligible(%q) = true, want false", id)
		}
	}
	for range 500 {
		o := d.Offer(4)
		if !o.Short || o.Requested != 4 || len(o.Choices) != 3 {
			t.Fatalf("Offer(4) with 3 eligible = %+v, want Short with 3 choices", o)
		}
		for _, c := range o.Choices {
			if c.ID == "maxed" || c.ID == "banished" || c.ID == "finite" || c.ID == "shadow" {
				t.Fatalf("ineligible option %q appeared in offer", c.ID)
			}
		}
	}

	// Return one copy of "finite" — it becomes eligible again.
	if err := d.Return("finite"); err != nil {
		t.Fatalf("Return(finite): %v", err)
	}
	if rem, fin := d.Stock("finite"); !fin || rem != 1 {
		t.Fatalf("Stock(finite) after Return = (%d, %v), want (1, true)", rem, fin)
	}
	if !d.Eligible("finite") {
		t.Fatal("finite should be eligible after Return")
	}
	o := d.Offer(4)
	if o.Short || len(o.Choices) != 4 || !slices.Contains(choiceIDs(o), "finite") {
		t.Fatalf("Offer(4) after Return = %+v, want finite included and Short=false", o)
	}
}

func TestDrafterRequiresGating(t *testing.T) {
	const src = `
version: 1
options:
  - id: whip
    weight: 10
    maxRank: 3
  - id: heart
    weight: 10
    maxRank: 1
  - id: evolution
    weight: 1000
    maxRank: 1
    requires:
      - id: whip
        rank: 3
      - id: heart
        rank: 1
  - id: filler
    weight: 1
`
	d := mustDrafter(t, src, 123)

	// Unmet initially.
	if d.Eligible("evolution") {
		t.Fatal("evolution eligible before prerequisites")
	}
	if err := d.Take("evolution"); !errors.Is(err, loot.ErrUnmetRequirement) {
		t.Fatalf("Take(evolution) = %v, want ErrUnmetRequirement", err)
	}
	for range 100 {
		if slices.Contains(choiceIDs(d.Offer(3)), "evolution") {
			t.Fatal("evolution offered before prerequisites met")
		}
	}

	// Partially met: whip rank 3, heart rank 0.
	for range 3 {
		if err := d.Take("whip"); err != nil {
			t.Fatal(err)
		}
	}
	if d.Eligible("evolution") {
		t.Fatal("evolution eligible without heart")
	}
	for range 100 {
		if slices.Contains(choiceIDs(d.Offer(3)), "evolution") {
			t.Fatal("evolution offered without heart")
		}
	}

	// Meet heart rank 1: now whip and heart are maxed, only evolution and filler remain.
	if err := d.Take("heart"); err != nil {
		t.Fatal(err)
	}
	if !d.Eligible("evolution") {
		t.Fatal("evolution should be eligible once prerequisites are met")
	}
	o := d.Offer(3)
	if !o.Short || len(o.Choices) != 2 {
		t.Fatalf("Offer(3) = %+v, want 2 choices with Short=true", o)
	}
	if !slices.Contains(choiceIDs(o), "evolution") {
		t.Fatalf("evolution missing from offer %v", choiceIDs(o))
	}
	if err := d.Take("evolution"); err != nil {
		t.Fatalf("Take(evolution): %v", err)
	}
	if d.Rank("evolution") != 1 {
		t.Fatalf("Rank(evolution) = %d, want 1", d.Rank("evolution"))
	}
}

func TestDrafterEmpiricalDistribution100k(t *testing.T) {
	// 4 options with weights 50, 30, 15, 5 (sum = 100).
	// For an ordered 2-choice offer without replacement (Plackett-Luce):
	// P(first=i, second=j) = (w_i / W) * (w_j / (W - w_i)) for i != j.
	const src = `
version: 1
options:
  - id: a
    weight: 50
  - id: b
    weight: 30
  - id: c
    weight: 15
  - id: d
    weight: 5
`
	ws := []float64{50, 30, 15, 5}
	ids := map[string]int{"a": 0, "b": 1, "c": 2, "d": 3}
	const n = 100_000

	d := mustDrafter(t, src, 42)
	firstObs := make([]int, 4)
	pairObs := make([]int, 12)
	pairIdx := [4][4]int{}
	pairProb := make([]float64, 12)
	p := 0
	for i := range 4 {
		for j := range 4 {
			if i == j {
				continue
			}
			pairIdx[i][j] = p
			pairProb[p] = (ws[i] / 100.0) * (ws[j] / (100.0 - ws[i]))
			p++
		}
	}

	for range n {
		o := d.Offer(2)
		if len(o.Choices) != 2 || o.Short {
			t.Fatalf("unexpected offer: %+v", o)
		}
		i, j := ids[o.Choices[0].ID], ids[o.Choices[1].ID]
		if i == j {
			t.Fatal("duplicate choice")
		}
		firstObs[i]++
		pairObs[pairIdx[i][j]]++
	}

	firstProbs := []float64{0.50, 0.30, 0.15, 0.05}
	if x := chiSquare(firstObs, firstProbs, n); !(x <= chiCritical[3]) {
		t.Errorf("first-slot chi-square %.2f over %v exceeds %.2f", x, firstObs, chiCritical[3])
	}
	// 11 degrees of freedom, 0.1% upper tail critical value is 31.264.
	if x := chiSquare(pairObs, pairProb, n); !(x <= 31.264) {
		t.Errorf("ordered-pair chi-square %.2f over %v exceeds 31.264", x, pairObs)
	}
}

func TestDrafterRarityCurveShiftsDistribution(t *testing.T) {
	// Deliberately asymmetric number of options per rarity (3 commons, 1 rare, 1 epic)
	// to verify rarity weights are honored per rarity tier rather than diluted by option count.
	const src = `
version: 1
levelName: wave
rarityCurve:
  - at: 1
    weights:
      common: 80
      rare: 20
  - at: 5
    weights:
      common: 50
      epic: 15
      rare: 35
options:
  - id: c1
    weight: 1
    rarity: common
  - id: c2
    weight: 1
    rarity: common
  - id: c3
    weight: 1
    rarity: common
  - id: r1
    weight: 1
    rarity: rare
  - id: e1
    weight: 1
    rarity: epic
`
	d := mustDrafter(t, src, 2026)
	if d.LevelName() != "wave" {
		t.Fatalf("LevelName = %q, want wave", d.LevelName())
	}
	if d.Level() != 1 {
		t.Fatalf("initial Level = %d, want 1", d.Level())
	}
	if d.Eligible("e1") {
		t.Fatal("epic option should not be eligible at wave 1 when absent from rarityCurve")
	}
	if err := d.Lock("e1"); err == nil {
		t.Fatal("Lock accepted option with zero rarity weight at wave 1")
	}

	const n = 100_000
	obsWave1 := make([]int, 2) // 0=common, 1=rare
	for range n {
		o := d.Offer(1)
		switch o.Choices[0].Rarity {
		case "common":
			obsWave1[0]++
		case "rare":
			obsWave1[1]++
		default:
			t.Fatalf("unexpected rarity %q at wave 1", o.Choices[0].Rarity)
		}
	}
	if x := chiSquare(obsWave1, []float64{0.80, 0.20}, n); !(x <= chiCritical[1]) {
		t.Errorf("wave 1 rarity chi-square %.2f over %v exceeds %.2f", x, obsWave1, chiCritical[1])
	}

	// Wave 4 still uses the at:1 step; wave 5 switches to at:5.
	d.SetLevel(4)
	if d.Eligible("e1") {
		t.Fatal("epic should still be ineligible at wave 4")
	}
	d.SetLevel(5)
	if !d.Eligible("e1") {
		t.Fatal("epic should be eligible at wave 5")
	}
	obsWave5 := make([]int, 3) // 0=common, 1=rare, 2=epic
	for range n {
		o := d.Offer(1)
		switch o.Choices[0].Rarity {
		case "common":
			obsWave5[0]++
		case "rare":
			obsWave5[1]++
		case "epic":
			obsWave5[2]++
		}
	}
	if x := chiSquare(obsWave5, []float64{0.50, 0.35, 0.15}, n); !(x <= chiCritical[2]) {
		t.Errorf("wave 5 rarity chi-square %.2f over %v exceeds %.2f", x, obsWave5, chiCritical[2])
	}
}

func TestDrafterFiniteCopiesWeightScalesWithRemainingStock(t *testing.T) {
	const src = `
version: 1
options:
  - id: knight
    weight: 1
    copies: 10
  - id: archer
    weight: 1
    copies: 10
`
	d := mustDrafter(t, src, 314)
	// Buy 8 knights: 2 knights left vs 10 archers left -> expected 2/12 vs 10/12.
	for range 8 {
		if err := d.Take("knight"); err != nil {
			t.Fatal(err)
		}
	}
	const n = 100_000
	obs := make([]int, 2)
	for range n {
		o := d.Offer(1)
		if o.Choices[0].ID == "knight" {
			obs[0]++
		} else {
			obs[1]++
		}
	}
	want := []float64{2.0 / 12.0, 10.0 / 12.0}
	if x := chiSquare(obs, want, n); !(x <= chiCritical[1]) {
		t.Errorf("depleted-stock chi-square %.2f over %v exceeds %.2f", x, obs, chiCritical[1])
	}

	// Return 8 knights back to full stock -> 10 vs 10 (50/50); returning a 9th fails.
	for range 8 {
		if err := d.Return("knight"); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Return("knight"); !errors.Is(err, loot.ErrStockFull) {
		t.Fatalf("Return at full stock = %v, want ErrStockFull", err)
	}
}

func TestDrafterLockUnlockAndReroll(t *testing.T) {
	const src = `
version: 1
options:
  - id: a
    weight: 1
  - id: b
    weight: 1
  - id: c
    weight: 1
  - id: d
    weight: 1
  - id: e
    weight: 1
`
	d := mustDrafter(t, src, 55)

	// Reroll before any Offer is a no-op that does not advance the stream.
	before := d.Stream().State()
	if empty := d.Reroll(); len(empty.Choices) != 0 || empty.Requested != 0 || empty.Short {
		t.Fatalf("Reroll before Offer = %+v", empty)
	}
	if d.Stream().State() != before {
		t.Fatal("Reroll before Offer advanced stream")
	}

	o1 := d.Offer(3)
	pinned := o1.Choices[1].ID
	if err := d.Lock(pinned); err != nil {
		t.Fatalf("Lock(%q): %v", pinned, err)
	}
	if !d.IsLocked(pinned) {
		t.Fatal("IsLocked returned false")
	}
	// CurrentOffer reflects the lock immediately.
	cur := d.CurrentOffer()
	if !cur.Choices[1].Locked {
		t.Fatalf("CurrentOffer did not reflect lock: %+v", cur)
	}

	// Reroll keeps pinned choice in slot 0 and fills remaining 2 slots distinctly.
	for range 10 {
		o2 := d.Reroll()
		if len(o2.Choices) != 3 || o2.Short {
			t.Fatalf("Reroll = %+v", o2)
		}
		if o2.Choices[0].ID != pinned || !o2.Choices[0].Locked {
			t.Fatalf("pinned %q not kept at slot 0: %+v", pinned, o2)
		}
		ids := choiceIDs(o2)
		if ids[1] == pinned || ids[2] == pinned || ids[1] == ids[2] {
			t.Fatalf("duplicate in rerolled offer: %v", ids)
		}
	}

	// Taking the locked choice clears its lock and removes it from CurrentOffer.
	if err := d.Take(pinned); err != nil {
		t.Fatal(err)
	}
	if d.IsLocked(pinned) {
		t.Fatal("Take did not clear lock")
	}
	if slices.Contains(choiceIDs(d.CurrentOffer()), pinned) {
		t.Fatal("Take did not remove option from CurrentOffer")
	}

	// Locking two choices and requesting Offer(1) returns only 1 choice without exceeding k.
	if err := d.Lock("a"); err != nil {
		t.Fatal(err)
	}
	if err := d.Lock("b"); err != nil {
		t.Fatal(err)
	}
	oSmall := d.Offer(1)
	if len(oSmall.Choices) != 1 || oSmall.Short {
		t.Fatalf("Offer(1) with 2 locked = %+v", oSmall)
	}
	if err := d.Unlock("a"); err != nil {
		t.Fatal(err)
	}
	if err := d.Unlock("b"); err != nil {
		t.Fatal(err)
	}
	if d.IsLocked("a") || d.IsLocked("b") {
		t.Fatal("Unlock did not clear locks")
	}
}

func TestDrafterDeterministicAndStateRoundTrip(t *testing.T) {
	const src = `
version: 1
name: shop
levelName: level
rarityCurve:
  - at: 1
    weights:
      common: 75
      rare: 25
  - at: 3
    weights:
      common: 50
      epic: 15
      rare: 35
options:
  - id: knight
    weight: 2
    rarity: common
    maxRank: 6
    copies: 10
  - id: archer
    weight: 2
    rarity: common
    maxRank: 6
    copies: 10
  - id: spearman
    weight: 1
    rarity: common
    copies: 10
  - id: mage
    weight: 1
    rarity: rare
    copies: 6
  - id: cleric
    weight: 1
    rarity: rare
    copies: 6
  - id: dragon
    weight: 1
    rarity: epic
    maxRank: 2
    copies: 3
    requires:
      - id: knight
        rank: 1
`
	pool, err := loot.ParsePool([]byte(src))
	if err != nil {
		t.Fatal(err)
	}

	run := func(splitStep int) []loot.Offer {
		d, err := loot.NewDrafter(pool, random.New(777))
		if err != nil {
			t.Fatal(err)
		}
		var history []loot.Offer
		checkpoint := func(step int) {
			if step != splitStep {
				return
			}
			// Round-trip DrafterState through JSON and YAML.
			rawJSON, err := json.Marshal(d.State())
			if err != nil {
				t.Fatal(err)
			}
			var fromJSON loot.DrafterState
			if err := json.Unmarshal(rawJSON, &fromJSON); err != nil {
				t.Fatal(err)
			}
			rawYAML, err := yaml.Marshal(fromJSON)
			if err != nil {
				t.Fatal(err)
			}
			var fromYAML loot.DrafterState
			if err := yaml.Unmarshal(rawYAML, &fromYAML); err != nil {
				t.Fatal(err)
			}
			d2, err := loot.NewDrafter(pool, random.New(0))
			if err != nil {
				t.Fatal(err)
			}
			if err := d2.SetState(fromYAML); err != nil {
				t.Fatalf("SetState at step %d: %v", step, err)
			}
			d = d2
		}

		for step := range 12 {
			checkpoint(step)
			switch step {
			case 0:
				history = append(history, d.Offer(3))
			case 1:
				o := d.CurrentOffer()
				if len(o.Choices) > 0 {
					_ = d.Lock(o.Choices[0].ID)
				}
				history = append(history, d.Reroll())
			case 2:
				_ = d.Take("knight")
				history = append(history, d.Offer(3))
			case 3:
				d.SetLevel(3)
				history = append(history, d.Offer(4))
			case 4:
				_ = d.Banish("spearman")
				history = append(history, d.Reroll())
			case 5:
				o := d.CurrentOffer()
				if len(o.Choices) > 0 {
					_ = d.Take(o.Choices[0].ID)
				}
				history = append(history, d.Offer(4))
			case 6:
				_ = d.Return("knight")
				history = append(history, d.Offer(4))
			default:
				history = append(history, d.Offer(3))
			}
		}
		return history
	}

	whole := run(-1)
	for step := range 12 {
		got := run(step)
		if !reflect.DeepEqual(got, whole) {
			t.Fatalf("saving and restoring at step %d changed offers:\ngot:  %+v\nwant: %+v", step, got, whole)
		}
	}
	randomtest.AssertDeterministic(t, 4, func() []loot.Offer { return run(-1) })
}

func TestDrafterSetStateValidationAndForwardCompat(t *testing.T) {
	const src = `
version: 1
options:
  - id: a
    weight: 1
    maxRank: 2
    copies: 5
  - id: b
    weight: 1
`
	d := mustDrafter(t, src, 1)
	if err := d.Take("a"); err != nil {
		t.Fatal(err)
	}
	before := d.State()

	// Invalid states must be refused without mutating d.
	bad := []loot.DrafterState{
		{OfferSize: -1},
		{OfferSize: loot.MaxCount + 1},
		{Ranks: map[string]int{"a": -1}},
		{Ranks: map[string]int{"a": 3}},
		{Ranks: map[string]int{"b": loot.MaxCount + 1}},
		{Stock: map[string]int{"a": -1}},
		{Stock: map[string]int{"a": 6}},
		{Stock: map[string]int{"b": loot.MaxCount + 1}},
	}
	for i, st := range bad {
		if err := d.SetState(st); err == nil {
			t.Errorf("case %d: SetState accepted invalid state %+v", i, st)
		}
		if !reflect.DeepEqual(d.State(), before) {
			t.Fatalf("case %d: failed SetState mutated drafter", i)
		}
	}

	// Unknown IDs from older pool versions are ignored; missing finite stock defaults to full.
	compat := loot.DrafterState{
		Stream:   random.New(9).State(),
		Ranks:    map[string]int{"removed": 2, "b": 1},
		Stock:    map[string]int{"removed": 3},
		Banished: []string{"removed"},
		Locked:   []string{"removed"},
		Offer:    []string{"removed", "b"},
	}
	if err := d.SetState(compat); err != nil {
		t.Fatalf("SetState with stale IDs failed: %v", err)
	}
	if d.Rank("b") != 1 || d.Rank("a") != 0 {
		t.Fatalf("ranks after compat SetState: a=%d b=%d", d.Rank("a"), d.Rank("b"))
	}
	if rem, fin := d.Stock("a"); !fin || rem != 5 {
		t.Fatalf("missing finite stock should default to full (5), got (%d, %v)", rem, fin)
	}
}

func TestDrafterErrorsAndPoolImmutability(t *testing.T) {
	pool, err := loot.ParsePool([]byte(`
version: 1
options:
  - id: a
    weight: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loot.NewDrafter(nil, random.New(1)); err == nil {
		t.Fatal("NewDrafter(nil, stream) succeeded")
	}
	if _, err := loot.NewDrafter(pool, nil); err == nil {
		t.Fatal("NewDrafter(pool, nil) succeeded")
	}
	d, err := loot.NewDrafter(pool, random.New(1))
	if err != nil {
		t.Fatal(err)
	}

	// Mutating pool after NewDrafter must not affect d.
	pool.Options[0].ID = "mutated"
	pool.Options[0].Weight = 999
	o := d.Offer(1)
	if len(o.Choices) != 1 || o.Choices[0].ID != "a" {
		t.Fatalf("pool edit affected drafter: %+v", o)
	}

	// Unknown option errors.
	if err := d.Take("nope"); !errors.Is(err, loot.ErrUnknownOption) {
		t.Fatalf("Take(nope) = %v", err)
	}
	if err := d.Banish("nope"); !errors.Is(err, loot.ErrUnknownOption) {
		t.Fatalf("Banish(nope) = %v", err)
	}
	if err := d.Lock("nope"); !errors.Is(err, loot.ErrUnknownOption) {
		t.Fatalf("Lock(nope) = %v", err)
	}
	if err := d.Unlock("nope"); !errors.Is(err, loot.ErrUnknownOption) {
		t.Fatalf("Unlock(nope) = %v", err)
	}
	if err := d.Return("nope"); !errors.Is(err, loot.ErrUnknownOption) {
		t.Fatalf("Return(nope) = %v", err)
	}
	if err := d.Return("a"); !errors.Is(err, loot.ErrStockFull) {
		t.Fatalf("Return(a) at rank 0 = %v, want ErrStockFull", err)
	}
	if err := d.Take("a"); err != nil {
		t.Fatal(err)
	}
	if err := d.Return("a"); err != nil {
		t.Fatalf("Return(a) after Take = %v", err)
	}
	if d.Rank("a") != 0 {
		t.Fatalf("Rank(a) after Return = %d, want 0", d.Rank("a"))
	}

	// Offer(0) and Offer(-3) clear active offer without Short.
	if o0 := d.Offer(0); len(o0.Choices) != 0 || o0.Requested != 0 || o0.Short {
		t.Fatalf("Offer(0) = %+v", o0)
	}
	if oNeg := d.Offer(-3); len(oNeg.Choices) != 0 || oNeg.Requested != 0 || oNeg.Short {
		t.Fatalf("Offer(-3) = %+v", oNeg)
	}
	// Offer with k far larger than the pool size caps allocations and reports Short=true.
	if oHuge := d.Offer(1 << 30); len(oHuge.Choices) != 1 || oHuge.Requested != 1<<30 || !oHuge.Short {
		t.Fatalf("Offer(1<<30) = %+v", oHuge)
	}
	// Offer when all options are banished returns Short=true with empty choices.
	if err := d.Banish("a"); err != nil {
		t.Fatal(err)
	}
	if empty := d.Offer(3); len(empty.Choices) != 0 || empty.Requested != 3 || !empty.Short {
		t.Fatalf("Offer(3) on exhausted pool = %+v", empty)
	}
}

func TestDrafterIneligibleLocksAndActiveOfferPruning(t *testing.T) {
	const src = `
version: 1
rarityCurve:
  - at: 1
    weights:
      common: 100
  - at: 3
    weights:
      common: 50
      epic: 50
options:
  - id: base
    weight: 10
    rarity: common
    copies: 2
  - id: evo
    weight: 10
    rarity: common
    requires:
      - id: base
        rank: 1
  - id: holy
    weight: 10
    rarity: common
    excludes:
      - shadow
  - id: shadow
    weight: 10
    rarity: common
    excludes:
      - holy
  - id: dragon
    weight: 10
    rarity: epic
`
	d := mustDrafter(t, src, 88)

	// Unlock evo by taking base, offer and lock evo, then Return(base) so evo's requirement becomes unmet.
	if err := d.Take("base"); err != nil {
		t.Fatal(err)
	}
	_ = d.Offer(4)
	if err := d.Lock("evo"); err != nil {
		t.Fatalf("Lock(evo): %v", err)
	}
	if err := d.Return("base"); err != nil {
		t.Fatalf("Return(base): %v", err)
	}
	if d.IsLocked("evo") {
		t.Fatal("Return(base) did not unlock dependent evo")
	}
	if slices.Contains(choiceIDs(d.CurrentOffer()), "evo") {
		t.Fatal("Return(base) did not prune dependent evo from CurrentOffer")
	}
	if slices.Contains(choiceIDs(d.Reroll()), "evo") {
		t.Fatal("Reroll offered evo after prerequisite was returned")
	}

	// Taking holy excludes locked shadow and prunes shadow from CurrentOffer.
	_ = d.Offer(3)
	if err := d.Lock("shadow"); err != nil {
		t.Fatal(err)
	}
	if err := d.Take("holy"); err != nil {
		t.Fatal(err)
	}
	if d.IsLocked("shadow") || slices.Contains(choiceIDs(d.CurrentOffer()), "shadow") {
		t.Fatal("Take(holy) did not unlock or prune excluded shadow")
	}

	// Banish clears lock and removes from active offer.
	_ = d.Offer(3)
	if err := d.Lock("holy"); err != nil {
		t.Fatal(err)
	}
	if err := d.Banish("holy"); err != nil {
		t.Fatal(err)
	}
	if d.IsLocked("holy") || slices.Contains(choiceIDs(d.CurrentOffer()), "holy") {
		t.Fatal("Banish did not clear lock or remove from CurrentOffer")
	}

	// Locking dragon at level 3 then lowering level to 1 (epic weight 0) unlocks dragon on Reroll.
	d.SetLevel(3)
	_ = d.Offer(3)
	if err := d.Lock("dragon"); err != nil {
		t.Fatal(err)
	}
	d.SetLevel(1)
	o := d.Reroll()
	if d.IsLocked("dragon") || slices.Contains(choiceIDs(o), "dragon") {
		t.Fatalf("Reroll at level 1 kept zero-weight locked dragon: %+v", o)
	}
}
