package mergegame_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/random/randomtest"
)

var (
	seed    = mergegame.Item{Chain: "plants", Tier: "seed"}
	sprout  = mergegame.Item{Chain: "plants", Tier: "sprout"}
	sapling = mergegame.Item{Chain: "plants", Tier: "sapling"}
	tree    = mergegame.Item{Chain: "plants", Tier: "tree"}
	pouch   = mergegame.Item{Chain: "tools", Tier: "pouch"}
)

// garden loads the chains, generators and orders of testdata, checked against each other.
func garden(t *testing.T) (mergegame.Document, mergegame.Generators, mergegame.Orders) {
	t.Helper()
	read := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	chains, err := mergegame.Parse(read("testdata/chains/garden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	gens, err := mergegame.ParseGenerators(read("testdata/generators/garden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	orders, err := mergegame.ParseOrders(read("testdata/orders/garden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := gens.Check(chains); err != nil {
		t.Fatal(err)
	}
	if err := orders.Check(chains); err != nil {
		t.Fatal(err)
	}
	return chains, gens, orders
}

func newBoard(t *testing.T, w, h int) *mergegame.Board {
	t.Helper()
	b, err := mergegame.NewBoard(w, h)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func place(t *testing.T, b *mergegame.Board, it mergegame.Item, cells ...mergegame.Cell) {
	t.Helper()
	for _, c := range cells {
		if err := b.Place(c, it); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewBoardRefusesBadSizes(t *testing.T) {
	for _, size := range [][2]int{{0, 3}, {3, 0}, {mergegame.MaxBoardSide + 1, 1}, {-1, -1}} {
		if _, err := mergegame.NewBoard(size[0], size[1]); err == nil {
			t.Errorf("NewBoard(%d, %d) succeeded", size[0], size[1])
		}
	}
}

func TestMoveMergesSwapsAndMoves(t *testing.T) {
	chains, _, _ := garden(t)
	b := newBoard(t, 3, 3)
	place(t, b, seed, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 1, Y: 0})
	place(t, b, pouch, mergegame.Cell{X: 2, Y: 0})

	m, err := b.Move(chains, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 1, Y: 0})
	if err != nil || m.Kind != mergegame.Merged || m.Item != sprout {
		t.Fatalf("merge = %+v, %v", m, err)
	}
	if !b.At(mergegame.Cell{X: 0, Y: 0}).IsZero() || b.At(mergegame.Cell{X: 1, Y: 0}) != sprout {
		t.Fatalf("after merge: %v %v", b.At(mergegame.Cell{X: 0, Y: 0}), b.At(mergegame.Cell{X: 1, Y: 0}))
	}

	m, err = b.Move(chains, mergegame.Cell{X: 1, Y: 0}, mergegame.Cell{X: 2, Y: 0})
	if err != nil || m.Kind != mergegame.Swapped {
		t.Fatalf("swap = %+v, %v", m, err)
	}
	if b.At(mergegame.Cell{X: 1, Y: 0}) != pouch || b.At(mergegame.Cell{X: 2, Y: 0}) != sprout {
		t.Fatal("swap did not exchange the items")
	}

	m, err = b.Move(chains, mergegame.Cell{X: 2, Y: 0}, mergegame.Cell{X: 2, Y: 2})
	if err != nil || m.Kind != mergegame.Moved || b.At(mergegame.Cell{X: 2, Y: 2}) != sprout {
		t.Fatalf("move = %+v, %v", m, err)
	}
	if got := m.Kind.String(); got != "moved" {
		t.Errorf("Kind.String() = %q", got)
	}
}

func TestMoveTopTiersSwapInsteadOfMerging(t *testing.T) {
	chains, _, _ := garden(t)
	b := newBoard(t, 2, 1)
	place(t, b, tree, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 1, Y: 0})
	m, err := b.Move(chains, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 1, Y: 0})
	if err != nil || m.Kind != mergegame.Swapped || b.Count(tree) != 2 {
		t.Fatalf("top tier move = %+v, %v, %d trees", m, err, b.Count(tree))
	}
}

func TestMoveRefusals(t *testing.T) {
	chains, _, _ := garden(t)
	b := newBoard(t, 3, 1)
	place(t, b, seed, mergegame.Cell{X: 0, Y: 0})
	if err := b.Lock(mergegame.Cell{X: 2, Y: 0}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		from, to mergegame.Cell
		want     error
	}{
		{mergegame.Cell{X: 1, Y: 0}, mergegame.Cell{X: 0, Y: 0}, mergegame.ErrEmpty},
		{mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 2, Y: 0}, mergegame.ErrLocked},
		{mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 5, Y: 0}, mergegame.ErrOutside},
	}
	for _, c := range cases {
		if _, err := b.Move(chains, c.from, c.to); !errors.Is(err, c.want) {
			t.Errorf("Move(%v, %v) = %v, want %v", c.from, c.to, err, c.want)
		}
	}
	if _, err := b.Move(chains, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 0, Y: 0}); err == nil {
		t.Error("a move onto itself succeeded")
	}
	place(t, b, mergegame.Item{Chain: "gems", Tier: "shard"}, mergegame.Cell{X: 1, Y: 0})
	if _, err := b.Move(chains, mergegame.Cell{X: 1, Y: 0}, mergegame.Cell{X: 0, Y: 0}); !errors.Is(err, mergegame.ErrUnknownItem) {
		t.Errorf("moving an unknown item = %v", err)
	}
	if b.At(mergegame.Cell{X: 0, Y: 0}) != seed {
		t.Error("a refused move changed the board")
	}
}

func TestLockAndUnlock(t *testing.T) {
	b := newBoard(t, 2, 1)
	place(t, b, seed, mergegame.Cell{X: 0, Y: 0})
	if err := b.Lock(mergegame.Cell{X: 0, Y: 0}); !errors.Is(err, mergegame.ErrOccupied) {
		t.Fatalf("locking an occupied cell = %v", err)
	}
	c := mergegame.Cell{X: 1, Y: 0}
	if err := b.Lock(c); err != nil {
		t.Fatal(err)
	}
	if err := b.Place(c, seed); !errors.Is(err, mergegame.ErrLocked) {
		t.Fatalf("placing on a locked cell = %v", err)
	}
	if _, ok := b.FreeCellNear(c); ok {
		t.Fatal("a locked cell counts as free")
	}
	if err := b.Unlock(c); err != nil {
		t.Fatal(err)
	}
	if got, ok := b.FreeCellNear(mergegame.Cell{}); !ok || got != c {
		t.Fatalf("FreeCellNear after unlock = %v, %v", got, ok)
	}
}

func TestFreeCellNearIsDeterministic(t *testing.T) {
	b := newBoard(t, 3, 3)
	place(t, b, seed, mergegame.Cell{X: 1, Y: 1})
	// Four cells are at distance 1; the first by row and column wins.
	if got, _ := b.FreeCellNear(mergegame.Cell{X: 1, Y: 1}); got != (mergegame.Cell{X: 1, Y: 0}) {
		t.Fatalf("FreeCellNear = %v", got)
	}
	if got, _ := b.FreeCellNear(mergegame.Cell{X: 9, Y: 9}); got != (mergegame.Cell{X: 2, Y: 2}) {
		t.Fatalf("FreeCellNear from outside = %v", got)
	}
}

func TestSellAndUndo(t *testing.T) {
	chains, _, _ := garden(t)
	b := newBoard(t, 2, 1)
	c := mergegame.Cell{X: 0, Y: 0}
	place(t, b, sapling, c)
	if _, err := b.UndoSell(); !errors.Is(err, mergegame.ErrNoSale) {
		t.Fatalf("undo without a sale = %v", err)
	}
	s, err := b.Sell(chains, c)
	if err != nil || s.Value != 5 || s.Item != sapling || !b.At(c).IsZero() {
		t.Fatalf("Sell = %+v, %v", s, err)
	}
	if last, ok := b.LastSale(); !ok || last != s {
		t.Fatalf("LastSale = %+v, %v", last, ok)
	}
	// The cell was taken in the meantime: the item comes back beside it.
	place(t, b, seed, c)
	back, err := b.UndoSell()
	if err != nil || back.Cell != (mergegame.Cell{X: 1, Y: 0}) || b.At(back.Cell) != sapling || back.Value != 5 {
		t.Fatalf("UndoSell = %+v, %v", back, err)
	}
	if _, ok := b.LastSale(); ok {
		t.Fatal("a sale can be undone twice")
	}
	if _, err := b.Sell(chains, mergegame.Cell{X: 0, Y: 0}); err != nil {
		t.Fatal(err)
	}
	place(t, b, seed, c)
	if _, err := b.Remove(mergegame.Cell{X: 1, Y: 0}); err != nil {
		t.Fatal(err)
	}
	place(t, b, tree, mergegame.Cell{X: 1, Y: 0})
	if _, err := b.UndoSell(); !errors.Is(err, mergegame.ErrBoardFull) {
		t.Fatalf("undo on a full board = %v", err)
	}
	if _, ok := b.LastSale(); !ok {
		t.Fatal("a failed undo dropped the sale")
	}
}

func TestFillTakesItemsOrChangesNothing(t *testing.T) {
	_, _, orders := garden(t)
	orchard := orders.Orders[1]
	b := newBoard(t, 3, 2)
	place(t, b, tree, mergegame.Cell{X: 2, Y: 1}, mergegame.Cell{X: 0, Y: 1})
	before := b.State()
	if b.CanFill(orchard) {
		t.Fatal("CanFill without the sprout")
	}
	if _, err := b.Fill(orchard); !errors.Is(err, mergegame.ErrMissingItems) {
		t.Fatalf("Fill = %v", err)
	}
	if !reflect.DeepEqual(b.State(), before) {
		t.Fatal("a refused fill changed the board")
	}
	place(t, b, sprout, mergegame.Cell{X: 1, Y: 0}, mergegame.Cell{X: 0, Y: 0})
	cells, err := b.Fill(orchard)
	if err != nil {
		t.Fatal(err)
	}
	want := []mergegame.Cell{{X: 0, Y: 1}, {X: 2, Y: 1}, {X: 0, Y: 0}}
	if !reflect.DeepEqual(cells, want) {
		t.Fatalf("Fill took %v, want %v", cells, want)
	}
	if b.Count(tree) != 0 || b.Count(sprout) != 1 {
		t.Fatal("Fill took the wrong items")
	}
	if got := orders.Offered(1); len(got) != 1 || got[0].ID != "first-sapling" {
		t.Fatalf("Offered(1) = %v", got)
	}
}

func TestFillCountsAnItemListedTwiceOnce(t *testing.T) {
	b := newBoard(t, 2, 1)
	place(t, b, tree, mergegame.Cell{X: 0, Y: 0})
	o := mergegame.Order{ID: "twice", Level: 1, Items: []mergegame.Request{{Item: tree, Count: 1}, {Item: tree, Count: 1}}}
	before := b.State()
	if b.CanFill(o) {
		t.Fatal("CanFill with one tree for two")
	}
	if _, err := b.Fill(o); !errors.Is(err, mergegame.ErrMissingItems) {
		t.Fatalf("Fill = %v", err)
	}
	if !reflect.DeepEqual(b.State(), before) {
		t.Fatal("a refused fill changed the board")
	}
}

// TestEnergyRunsOutAndRefillsWhileClosed taps a generator until energy runs out, saves the board and meters, and restores them after a simulated absence.
func TestEnergyRunsOutAndRefillsWhileClosed(t *testing.T) {
	chains, gens, _ := garden(t)
	gen, ok := gens.Generator(pouch)
	if !ok {
		t.Fatal("pouch is not a generator")
	}
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	energy := idle.Meter{Max: 3, Interval: 2 * time.Minute, ValueNow: 3}
	charges := gen.Meter()
	rng := random.New(7)
	b := newBoard(t, 4, 2)
	at := mergegame.Cell{X: 0, Y: 0}
	place(t, b, pouch, at)

	for i := range 3 {
		dest, it, err := b.Tap(at, gen, &energy, &charges, rng, start)
		if err != nil {
			t.Fatalf("tap %d: %v", i, err)
		}
		if b.At(dest) != it || (it != seed && it != sprout) {
			t.Fatalf("tap %d placed %v on %v", i, it, dest)
		}
	}
	if _, _, err := b.Tap(at, gen, &energy, &charges, rng, start); !errors.Is(err, mergegame.ErrNoEnergy) {
		t.Fatalf("tap without energy = %v", err)
	}
	if got := charges.Value(start); got != gen.Charges-3 {
		t.Fatalf("charges = %d, want %d", got, gen.Charges-3)
	}

	// Close the game: save everything as text, then restore it four minutes later.
	data, err := mergegame.EncodeBoard(b.State())
	if err != nil {
		t.Fatal(err)
	}
	energyState, chargeState := energy.State(), charges.State()
	saved, err := mergegame.ParseBoard(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := saved.Check(chains); err != nil {
		t.Fatal(err)
	}
	restored, err := mergegame.RestoreBoard(saved)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.State(), b.State()) {
		t.Fatal("the restored board differs")
	}
	energy2 := idle.Meter{Max: 3, Interval: 2 * time.Minute}
	if err := energy2.Restore(energyState); err != nil {
		t.Fatal(err)
	}
	charges2 := gen.Meter()
	if err := charges2.Restore(chargeState); err != nil {
		t.Fatal(err)
	}
	later := start.Add(4*time.Minute + 30*time.Second)
	if got := energy2.Value(later); got != 2 {
		t.Fatalf("energy after the absence = %d, want 2", got)
	}
	if _, _, err := restored.Tap(at, gen, &energy2, &charges2, rng, later); err != nil {
		t.Fatalf("tap after the refill: %v", err)
	}
}

func TestTapRefusalsSpendNothing(t *testing.T) {
	_, gens, _ := garden(t)
	gen, _ := gens.Generator(pouch)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rng := random.New(1)
	b := newBoard(t, 2, 1)
	at := mergegame.Cell{X: 0, Y: 0}
	place(t, b, pouch, at)

	energy := idle.Meter{Max: 5, Interval: time.Minute, ValueNow: 5}
	charges := gen.Meter()
	charges.ValueNow = 0
	charges.Anchor, charges.Seen = now, now
	if _, _, err := b.Tap(at, gen, &energy, &charges, rng, now); !errors.Is(err, mergegame.ErrNoCharge) {
		t.Fatalf("tap without charge = %v", err)
	}
	if energy.Value(now) != 5 {
		t.Fatal("a refused tap spent energy")
	}

	charges = gen.Meter()
	place(t, b, seed, mergegame.Cell{X: 1, Y: 0})
	if _, _, err := b.Tap(at, gen, &energy, &charges, rng, now); !errors.Is(err, mergegame.ErrBoardFull) {
		t.Fatalf("tap on a full board = %v", err)
	}
	if _, _, err := b.Tap(mergegame.Cell{X: 1, Y: 0}, gen, &energy, &charges, rng, now); !errors.Is(err, mergegame.ErrNotGenerator) {
		t.Fatalf("tap on a seed = %v", err)
	}
	if energy.Value(now) != 5 || charges.Value(now) != gen.Charges {
		t.Fatal("a refused tap spent energy or charge")
	}
}

func TestTapIsDeterministic(t *testing.T) {
	_, gens, _ := garden(t)
	gen, _ := gens.Generator(pouch)
	gen.Energy = 0
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	run := func() []mergegame.Item {
		b, _ := mergegame.NewBoard(5, 5)
		_ = b.Place(mergegame.Cell{X: 2, Y: 2}, pouch)
		charges := gen.Meter()
		rng := random.New(42)
		var out []mergegame.Item
		for range gen.Charges + 1 {
			if _, it, err := b.Tap(mergegame.Cell{X: 2, Y: 2}, gen, nil, &charges, rng, now); err == nil {
				out = append(out, it)
			}
		}
		return out
	}
	randomtest.AssertDeterministic(t, 3, run)
	if got := len(run()); got != gen.Charges {
		t.Fatalf("taps = %d, want %d, the generator's charges", got, gen.Charges)
	}
}

func TestRestoreBoardRefusesBadStates(t *testing.T) {
	cases := []struct{ name, doc, field string }{
		{"outside", "version: 1\nwidth: 2\nheight: 2\nitems:\n  - x: 2\n    y: 0\n    chain: plants\n    tier: seed\n", "items[0]"},
		{"two items", "version: 1\nwidth: 2\nheight: 2\nitems:\n  - x: 0\n    y: 0\n    chain: plants\n    tier: seed\n  - x: 0\n    y: 0\n    chain: plants\n    tier: tree\n", "items[1]"},
		{"locked item", "version: 1\nwidth: 2\nheight: 2\nlocked:\n  - x: 0\n    y: 0\nitems:\n  - x: 0\n    y: 0\n    chain: plants\n    tier: seed\n", "items[0]"},
		{"size", "version: 1\nwidth: 0\nheight: 2\n", "width"},
		{"blank tier", "version: 1\nwidth: 2\nheight: 2\nitems:\n  - x: 0\n    y: 0\n    chain: plants\n    tier: ''\n", "items[0].tier"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := mergegame.ParseBoard([]byte(c.doc))
			loaderrtest.ExpectField(t, err, "", []byte(c.doc), c.field)
		})
	}
	s, err := mergegame.ParseBoard([]byte("version: 1\nwidth: 2\nheight: 1\nitems:\n  - x: 0\n    y: 0\n    chain: gems\n    tier: shard\n"))
	if err != nil {
		t.Fatal(err)
	}
	chains, _, _ := garden(t)
	if err := s.Check(chains); !errors.Is(err, mergegame.ErrUnknownItem) || !strings.Contains(err.Error(), "items[0].tier") {
		t.Fatalf("Check = %v", err)
	}
}
