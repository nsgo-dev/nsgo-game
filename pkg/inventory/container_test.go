package inventory_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

type S = inventory.Stack

func stk(item string, count int) S { return S{Item: item, Count: count} }

func newBag(t testing.TB, cat *inventory.Catalog, size int) *inventory.Container {
	t.Helper()
	c, err := inventory.NewContainer(cat, size)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantSlots(t *testing.T, c *inventory.Container, want ...S) {
	t.Helper()
	if got := c.Slots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("slots = %v, want %v", got, want)
	}
}

func fill(t *testing.T, c *inventory.Container, stacks ...S) {
	t.Helper()
	st := inventory.ContainerState{}
	for i, s := range stacks {
		if !s.Empty() {
			st.Slots = append(st.Slots, inventory.SlotState{Slot: i, Item: s.Item, Count: s.Count, Data: s.Data})
		}
	}
	if err := c.Restore(st); err != nil {
		t.Fatal(err)
	}
}

func TestAddTopsUpStacksThenFillsEmptySlots(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 4)
	fill(t, bag, S{}, stk("potion", 15), stk("arrow", 3), stk("potion", 19))

	rem, err := bag.Add("potion", 12)
	if err != nil || rem != 0 {
		t.Fatalf("Add = %d, %v", rem, err)
	}
	// 5 top up slot 1, 1 tops up slot 3, the remaining 6 go to the first empty slot.
	wantSlots(t, bag, stk("potion", 6), stk("potion", 20), stk("arrow", 3), stk("potion", 20))

	rem, err = bag.Add("potion", 30)
	if err != nil || rem != 16 {
		t.Fatalf("Add overflow = %d, %v; want 16 remaining", rem, err)
	}
	wantSlots(t, bag, stk("potion", 20), stk("potion", 20), stk("arrow", 3), stk("potion", 20))
	if bag.Count("potion") != 60 || bag.Room("potion") != 0 || bag.Room("arrow") != 96 {
		t.Fatalf("Count/Room = %d/%d/%d", bag.Count("potion"), bag.Room("potion"), bag.Room("arrow"))
	}
	if bag.Room("sword") != 0 {
		t.Fatal("Room of unknown item is not 0")
	}
}

func TestAddSplitsLargeCountsAcrossEmptySlots(t *testing.T) {
	bag := newBag(t, testCatalog(t), 3)
	if rem, err := bag.Add("iron-helm", 2); err != nil || rem != 0 {
		t.Fatalf("Add helm = %d, %v", rem, err)
	}
	wantSlots(t, bag, stk("iron-helm", 1), stk("iron-helm", 1), S{})
	if rem, err := bag.Add("arrow", 150); err != nil || rem != 51 {
		t.Fatalf("Add arrows = %d, %v; want 51 remaining", rem, err)
	}
	wantSlots(t, bag, stk("iron-helm", 1), stk("iron-helm", 1), stk("arrow", 99))
}

func TestAddAllIsAllOrNothing(t *testing.T) {
	bag := newBag(t, testCatalog(t), 2)
	fill(t, bag, stk("potion", 10), stk("old-key", 1))
	if err := bag.AddAll("potion", 11); !errors.Is(err, inventory.ErrFull) {
		t.Fatalf("AddAll over room = %v, want ErrFull", err)
	}
	wantSlots(t, bag, stk("potion", 10), stk("old-key", 1))
	if err := bag.AddAll("potion", 10); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("potion", 20), stk("old-key", 1))
	if err := bag.AddAll("sword", 1); !errors.Is(err, inventory.ErrUnknownItem) {
		t.Fatalf("AddAll unknown = %v", err)
	}
}

func TestRemoveTakesFromLastSlotBackwards(t *testing.T) {
	bag := newBag(t, testCatalog(t), 4)
	fill(t, bag, stk("arrow", 50), stk("potion", 2), stk("arrow", 10), stk("arrow", 5))
	if err := bag.Remove("arrow", 20); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("arrow", 45), stk("potion", 2), S{}, S{})
	if err := bag.Remove("arrow", 46); !errors.Is(err, inventory.ErrNotEnough) {
		t.Fatalf("Remove too many = %v", err)
	}
	wantSlots(t, bag, stk("arrow", 45), stk("potion", 2), S{}, S{})
	if err := bag.Remove("arrow", -1); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("Remove -1 = %v", err)
	}
}

func TestRemoveAt(t *testing.T) {
	bag := newBag(t, testCatalog(t), 2)
	fill(t, bag, stk("arrow", 10))
	got, err := bag.RemoveAt(0, 4)
	if err != nil || !got.Equal(stk("arrow", 4)) {
		t.Fatalf("RemoveAt = %v, %v", got, err)
	}
	if _, err := bag.RemoveAt(0, 7); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("RemoveAt too many = %v", err)
	}
	if _, err := bag.RemoveAt(1, 1); !errors.Is(err, inventory.ErrEmptySlot) {
		t.Fatalf("RemoveAt empty = %v", err)
	}
	if _, err := bag.RemoveAt(0, 6); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, S{})
	if !bag.IsEmpty() {
		t.Fatal("IsEmpty = false")
	}
}

func TestMoveToEmptyMergeSwap(t *testing.T) {
	bag := newBag(t, testCatalog(t), 4)
	fill(t, bag, stk("potion", 15), S{}, stk("potion", 12), stk("arrow", 7))

	if err := bag.Move(0, 1); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("potion", 15), stk("potion", 12), stk("arrow", 7))

	// Merge: slot 1 has room for 5 of the 12, the other 7 stay.
	if err := bag.Move(2, 1); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("potion", 20), stk("potion", 7), stk("arrow", 7))

	// Onto a full stack of the same item: nothing changes.
	if err := bag.Move(2, 1); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("potion", 20), stk("potion", 7), stk("arrow", 7))

	// Different item: swap.
	if err := bag.Move(3, 1); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("arrow", 7), stk("potion", 7), stk("potion", 20))

	// Onto a full stack nothing moves; the other way round fills the partial stack.
	if err := bag.Move(2, 3); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("arrow", 7), stk("potion", 7), stk("potion", 20))
	if err := bag.Move(3, 2); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("arrow", 7), stk("potion", 20), stk("potion", 7))

	if err := bag.Move(1, 1); err != nil {
		t.Fatal(err)
	}
	if err := bag.Move(0, 1); !errors.Is(err, inventory.ErrEmptySlot) {
		t.Fatalf("Move from empty = %v", err)
	}
	if err := bag.Move(-1, 1); !errors.Is(err, inventory.ErrSlotOutOfRange) {
		t.Fatalf("Move from -1 = %v", err)
	}
}

func TestMoveAcrossContainers(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 2)
	chest := newBag(t, cat, 2)
	fill(t, bag, stk("arrow", 90), stk("old-key", 1))
	fill(t, chest, stk("arrow", 20))
	if err := bag.MoveTo(0, chest, 0); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("arrow", 11), stk("old-key", 1))
	wantSlots(t, chest, stk("arrow", 99), S{})
	if err := bag.MoveTo(1, chest, 0); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("arrow", 11), stk("arrow", 99))
	wantSlots(t, chest, stk("old-key", 1), S{})

	other := newBag(t, testCatalog(t), 2)
	if err := bag.MoveTo(0, other, 0); !errors.Is(err, inventory.ErrCatalogMismatch) {
		t.Fatalf("MoveTo other catalog = %v", err)
	}
}

func TestSplit(t *testing.T) {
	bag := newBag(t, testCatalog(t), 4)
	fill(t, bag, stk("arrow", 40), S{}, stk("arrow", 90), stk("potion", 1))
	if err := bag.Split(0, 1, 15); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("arrow", 25), stk("arrow", 15), stk("arrow", 90), stk("potion", 1))
	if err := bag.Split(0, 2, 10); !errors.Is(err, inventory.ErrSlotOccupied) {
		t.Fatalf("Split over max = %v", err)
	}
	if err := bag.Split(0, 3, 1); !errors.Is(err, inventory.ErrSlotOccupied) {
		t.Fatalf("Split onto other item = %v", err)
	}
	if err := bag.Split(0, 2, 9); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("arrow", 16), stk("arrow", 15), stk("arrow", 99), stk("potion", 1))
	if err := bag.Split(0, 1, 17); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("Split too many = %v", err)
	}
	if err := bag.Split(0, 1, 0); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("Split 0 = %v", err)
	}
	if err := bag.Split(0, 1, 16); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, stk("arrow", 31), stk("arrow", 99), stk("potion", 1))
}

func TestTransferQuickMovesWhatFits(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 1)
	chest := newBag(t, cat, 2)
	fill(t, bag, stk("arrow", 80))
	fill(t, chest, stk("potion", 1), stk("arrow", 50))
	moved, err := bag.Transfer(0, chest)
	if err != nil || moved != 49 {
		t.Fatalf("Transfer = %d, %v; want 49", moved, err)
	}
	wantSlots(t, bag, stk("arrow", 31))
	wantSlots(t, chest, stk("potion", 1), stk("arrow", 99))
	if _, err := bag.Transfer(0, bag); err == nil {
		t.Fatal("Transfer into itself accepted")
	}
	if _, err := chest.Transfer(0, bag); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, chest, stk("potion", 1), stk("arrow", 99))
}

func TestContainerRestoreRejectsBadStateUnchanged(t *testing.T) {
	bag := newBag(t, testCatalog(t), 3)
	fill(t, bag, stk("arrow", 5))
	bad := []inventory.ContainerState{
		{Slots: []inventory.SlotState{{Slot: 3, Item: "arrow", Count: 1}}},
		{Slots: []inventory.SlotState{{Slot: -1, Item: "arrow", Count: 1}}},
		{Slots: []inventory.SlotState{{Slot: 0, Item: "sword", Count: 1}}},
		{Slots: []inventory.SlotState{{Slot: 0, Item: "arrow", Count: 0}}},
		{Slots: []inventory.SlotState{{Slot: 0, Item: "arrow", Count: 100}}},
		{Slots: []inventory.SlotState{{Slot: 1, Item: "arrow", Count: 1}, {Slot: 1, Item: "potion", Count: 1}}},
	}
	for i, st := range bad {
		if err := bag.Restore(st); err == nil {
			t.Fatalf("Restore %d accepted %+v", i, st)
		}
		wantSlots(t, bag, stk("arrow", 5), S{}, S{})
	}
	if err := bag.Restore(inventory.ContainerState{}); err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, S{}, S{}, S{})
}

// TestRandomOperationsKeepInvariants runs a seeded sequence of every operation over two containers and checks after each step that no stack exceeds its maximum, empty slots are zero values, and items are only created by Add and destroyed by Remove.
func TestRandomOperationsKeepInvariants(t *testing.T) {
	cat := testCatalog(t)
	items := []string{"potion", "arrow", "iron-helm", "gold-ring", "silver-ring", "old-key"}
	a := newBag(t, cat, 6)
	b := newBag(t, cat, 4)
	gear := newGear(t, cat)
	rng := rand.New(rand.NewPCG(515, 1))
	total := map[string]int{}
	for step := range 5000 {
		item := items[rng.IntN(len(items))]
		n := rng.IntN(40) + 1
		src, dst := a, b
		if rng.IntN(2) == 0 {
			src, dst = b, a
		}
		i, j := rng.IntN(src.Len()), rng.IntN(dst.Len())
		slot := gearSlots[rng.IntN(len(gearSlots))].Name
		switch rng.IntN(9) {
		case 0:
			rem, err := src.Add(item, n)
			if err != nil {
				t.Fatal(err)
			}
			total[item] += n - rem
		case 1:
			if err := src.Remove(item, n); err == nil {
				total[item] -= n
			}
		case 2:
			if s, err := src.RemoveAt(i, n); err == nil {
				total[s.Item] -= s.Count
			}
		case 3:
			_ = src.MoveTo(i, dst, j)
		case 4:
			_ = src.SplitTo(i, dst, j, n)
		case 5:
			_, _ = src.Transfer(i, dst)
		case 6:
			_ = src.Move(i, rng.IntN(src.Len()))
		case 7:
			_ = gear.Equip(slot, src, i)
		case 8:
			_ = gear.Unequip(slot, dst)
		}
		for _, c := range []*inventory.Container{a, b} {
			for k, s := range c.Slots() {
				if s.Empty() {
					continue
				}
				def, ok := cat.Item(s.Item)
				if !ok || s.Count < 1 || s.Count > def.EffectiveMaxStack() {
					t.Fatalf("step %d: slot %d holds invalid stack %v", step, k, s)
				}
			}
		}
		equipped := map[string]int{}
		for _, s := range gearSlots {
			if it, ok := gear.Equipped(s.Name); ok {
				if !gear.CanEquip(s.Name, it) {
					t.Fatalf("step %d: %q equipped in %q", step, it, s.Name)
				}
				equipped[it]++
			}
		}
		for _, it := range items {
			if got := a.Count(it) + b.Count(it) + equipped[it]; got != total[it] {
				t.Fatalf("step %d: %s count = %d, want %d", step, it, got, total[it])
			}
		}
	}
}

func BenchmarkAddRemove(b *testing.B) {
	cat := testCatalog(b)
	bag := newBag(b, cat, 40)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := bag.Add("arrow", 500); err != nil {
			b.Fatal(err)
		}
		if err := bag.Remove("arrow", 500); err != nil {
			b.Fatal(err)
		}
	}
}

func ExampleContainer_Add() {
	cat, _ := inventory.Parse([]byte("version: 1\nitems:\n  - id: arrow\n    maxStack: 99\n"))
	quiver, _ := inventory.NewContainer(cat, 2)
	left, _ := quiver.Add("arrow", 250)
	fmt.Println(quiver.Slot(0).Item, quiver.Slot(0).Count, quiver.Slot(1).Count, left)
	// Output: arrow 99 99 52
}

func TestRestoreMigratedRenamesAndRetiresItems(t *testing.T) {
	cat, err := inventory.NewCatalog(inventory.ItemDef{ID: "sword"}, inventory.ItemDef{ID: "axe"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := inventory.NewContainer(cat, 3)
	if err != nil {
		t.Fatal(err)
	}
	report, err := c.RestoreMigrated(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "old-sword", Count: 1}, {Slot: 1, Item: "old-axe", Count: 1}}}, map[string]string{"old-sword": "sword", "old-axe": "axe"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Slot(0).Item != "sword" || c.Slot(1).Item != "axe" || len(report.Changes) != 2 {
		t.Fatalf("slots=%+v report=%+v", c.Slots(), report)
	}
	report, err = c.RestoreMigrated(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "old-sword", Count: 1}}}, map[string]string{}, map[string]struct{}{"old-sword": {}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Slot(0).Empty() || len(report.Changes) != 1 {
		t.Fatalf("retired slots=%+v report=%+v", c.Slots(), report)
	}
}
func TestRestoreMigratedRejectsRenameCycles(t *testing.T) {
	cat, err := inventory.NewCatalog(inventory.ItemDef{ID: "sword"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := inventory.NewContainer(cat, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RestoreMigrated(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "a", Count: 1}}}, map[string]string{"a": "b", "b": "a"}, nil); err == nil {
		t.Fatal("RestoreMigrated accepted a rename cycle")
	}
}

func TestRestoreMigratedSplitsRenamedStack(t *testing.T) {
	cat, err := inventory.NewCatalog(inventory.ItemDef{ID: "new", MaxStack: 2})
	if err != nil {
		t.Fatal(err)
	}
	c, err := inventory.NewContainer(cat, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RestoreMigrated(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "old", Count: 5}}}, map[string]string{"old": "new"}, nil); err != nil {
		t.Fatal(err)
	}
	if c.Slot(0).Count != 2 || c.Slot(1).Count != 2 || c.Slot(2).Count != 1 {
		t.Fatalf("split slots = %+v", c.Slots())
	}
}

func TestRestoreMigratedSplitSkipsSlotsLaterEntriesHold(t *testing.T) {
	cat, err := inventory.NewCatalog(inventory.ItemDef{ID: "new", MaxStack: 2}, inventory.ItemDef{ID: "sword"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := inventory.NewContainer(cat, 3)
	if err != nil {
		t.Fatal(err)
	}
	st := inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "old", Count: 3}, {Slot: 1, Item: "sword", Count: 1}}}
	if _, err := c.RestoreMigrated(st, map[string]string{"old": "new"}, nil); err != nil {
		t.Fatal(err)
	}
	if !c.Slot(0).Equal(stk("new", 2)) || !c.Slot(1).Equal(stk("sword", 1)) || !c.Slot(2).Equal(stk("new", 1)) {
		t.Fatalf("slots = %+v", c.Slots())
	}
}

const contentCatalog = `version: 2
renamed:
  rusty: sword
retired:
  - id: torch
    replacement: lantern
  - id: map
items:
  - id: sword
    maxStack: 2
  - id: lantern
  - id: potion
    maxStack: 5
`

func parseContentCatalog(t testing.TB) *inventory.Catalog {
	t.Helper()
	cat, err := inventory.Parse([]byte(contentCatalog))
	if err != nil {
		t.Fatalf("Parse content catalog: %v", err)
	}
	return cat
}

func TestRestoreContentAppliesCatalogDeclarations(t *testing.T) {
	cat := parseContentCatalog(t)
	bag := newBag(t, cat, 5)
	st := inventory.ContainerState{Slots: []inventory.SlotState{
		{Slot: 0, Item: "rusty", Count: 3},
		{Slot: 1, Item: "torch", Count: 1},
		{Slot: 2, Item: "map", Count: 2},
		{Slot: 3, Item: "potion", Count: 1},
	}}
	report, err := bag.RestoreContent(st)
	if err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag,
		stk("sword", 2), stk("lantern", 1), stk("sword", 1), stk("potion", 1), S{},
	)
	want := []inventory.RestoreChange{
		{Slot: "0", From: "rusty", To: "sword", Count: 3},
		{Slot: "1", From: "torch", To: "lantern", Count: 1},
		{Slot: "2", From: "map", Count: 2},
	}
	if !reflect.DeepEqual(report.Changes, want) {
		t.Fatalf("report = %+v, want %+v", report.Changes, want)
	}

	// Restore stays strict and refuses the same save.
	strict := newBag(t, cat, 5)
	if err := strict.Restore(st); !errors.Is(err, inventory.ErrUnknownItem) {
		t.Fatalf("strict Restore = %v, want ErrUnknownItem", err)
	}
	if !strict.IsEmpty() {
		t.Fatalf("strict Restore changed the container: %v", strict.Slots())
	}
}

func TestRestoreContentSplitsStackAboveLoweredMaxStack(t *testing.T) {
	cat, err := inventory.Parse([]byte(`version: 2
renamed:
  old-stack: stack
items:
  - id: stack
    maxStack: 2
`))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 3)
	report, err := bag.RestoreContent(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "old-stack", Count: 5}}})
	if err != nil {
		t.Fatal(err)
	}
	wantSlots(t, bag, stk("stack", 2), stk("stack", 2), stk("stack", 1))
	want := []inventory.RestoreChange{{Slot: "0", From: "old-stack", To: "stack", Count: 5}}
	if !reflect.DeepEqual(report.Changes, want) {
		t.Fatalf("report = %+v, want %+v", report.Changes, want)
	}
}

func TestSavePartContentAppliesCatalogOnLoad(t *testing.T) {
	cat := parseContentCatalog(t)
	bag := newBag(t, cat, 3)
	var reports []inventory.RestoreReport
	part := bag.SavePartContent(func(r inventory.RestoreReport) { reports = append(reports, r) })
	staged, ok := part.(save.StagedPart)
	if !ok {
		t.Fatalf("SavePartContent returned %T, want save.StagedPart", part)
	}
	raw, err := json.Marshal(inventory.ContainerState{Slots: []inventory.SlotState{
		{Slot: 0, Item: "rusty", Count: 3},
		{Slot: 1, Item: "map", Count: 1},
	}})
	if err != nil {
		t.Fatal(err)
	}
	apply, err := staged.PrepareLoad(raw)
	if err != nil {
		t.Fatal(err)
	}
	apply()
	wantSlots(t, bag, stk("sword", 2), stk("sword", 1), S{})
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	want := []inventory.RestoreChange{
		{Slot: "0", From: "rusty", To: "sword", Count: 3},
		{Slot: "1", From: "map", Count: 1},
	}
	if !reflect.DeepEqual(reports[0].Changes, want) {
		t.Fatalf("report = %+v, want %+v", reports[0].Changes, want)
	}
}

func TestRestoreMigratedRejectsNonPositiveCount(t *testing.T) {
	cat := parseContentCatalog(t)
	bag := newBag(t, cat, 4)
	fill(t, bag, stk("potion", 2))

	cases := []struct {
		name    string
		st      inventory.ContainerState
		wantErr error
	}{
		{
			name:    "known item zero count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "potion", Count: 0}}},
			wantErr: inventory.ErrInvalidCount,
		},
		{
			name:    "known item negative count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "potion", Count: -3}}},
			wantErr: inventory.ErrInvalidCount,
		},
		{
			name:    "renamed item zero count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "rusty", Count: 0}}},
			wantErr: inventory.ErrInvalidCount,
		},
		{
			name:    "renamed item negative count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "rusty", Count: -1}}},
			wantErr: inventory.ErrInvalidCount,
		},
		{
			name:    "replaced retired item zero count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "torch", Count: 0}}},
			wantErr: inventory.ErrInvalidCount,
		},
		{
			name:    "unknown non-retired item zero count",
			st:      inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "unknown", Count: 0}}},
			wantErr: inventory.ErrUnknownItem,
		},
	}

	for _, tc := range cases {
		t.Run("RestoreContent/"+tc.name, func(t *testing.T) {
			if _, err := bag.RestoreContent(tc.st); !errors.Is(err, tc.wantErr) {
				t.Fatalf("RestoreContent(%+v) = %v, want %v", tc.st, err, tc.wantErr)
			}
			wantSlots(t, bag, stk("potion", 2), S{}, S{}, S{})
		})
		t.Run("RestoreMigrated/"+tc.name, func(t *testing.T) {
			renamed := map[string]string{"rusty": "sword", "torch": "lantern"}
			retired := map[string]struct{}{"map": {}}
			if _, err := bag.RestoreMigrated(tc.st, renamed, retired); !errors.Is(err, tc.wantErr) {
				t.Fatalf("RestoreMigrated(%+v) = %v, want %v", tc.st, err, tc.wantErr)
			}
			wantSlots(t, bag, stk("potion", 2), S{}, S{}, S{})
		})
	}

	// SavePartContent routes through prepareMigrated and must reject non-positive counts too.
	called := false
	staged := bag.SavePartContent(func(inventory.RestoreReport) { called = true }).(save.StagedPart)
	raw, err := json.Marshal(inventory.ContainerState{Slots: []inventory.SlotState{{Slot: 0, Item: "potion", Count: 0}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staged.PrepareLoad(raw); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("SavePartContent.PrepareLoad(count=0) = %v, want ErrInvalidCount", err)
	}
	if called {
		t.Fatal("SavePartContent callback ran on error")
	}
	wantSlots(t, bag, stk("potion", 2), S{}, S{}, S{})

	// Retired items stay count-agnostic and are still dropped and reported.
	retiredState := inventory.ContainerState{Slots: []inventory.SlotState{
		{Slot: 0, Item: "map", Count: 0},
		{Slot: 1, Item: "map", Count: -2},
		{Slot: 2, Item: "potion", Count: 1},
	}}
	wantChanges := []inventory.RestoreChange{
		{Slot: "0", From: "map", Count: 0},
		{Slot: "1", From: "map", Count: -2},
	}
	report, err := bag.RestoreContent(retiredState)
	if err != nil {
		t.Fatalf("RestoreContent retired non-positive counts: %v", err)
	}
	wantSlots(t, bag, S{}, S{}, stk("potion", 1), S{})
	if !reflect.DeepEqual(report.Changes, wantChanges) {
		t.Fatalf("RestoreContent report = %+v, want %+v", report.Changes, wantChanges)
	}

	report, err = bag.RestoreMigrated(retiredState, nil, map[string]struct{}{"map": {}})
	if err != nil {
		t.Fatalf("RestoreMigrated retired non-positive counts: %v", err)
	}
	wantSlots(t, bag, S{}, S{}, stk("potion", 1), S{})
	if !reflect.DeepEqual(report.Changes, wantChanges) {
		t.Fatalf("RestoreMigrated report = %+v, want %+v", report.Changes, wantChanges)
	}
}

func TestAddAtPlacesIntoTargetSlotOnly(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 4)
	fill(t, bag, stk("potion", 5), S{}, S{}, stk("arrow", 10))

	// Placing into empty slot 2 must not merge into slot 0 or spill into slot 1.
	rem, err := bag.AddAt(2, "potion", 12, nil)
	if err != nil || rem != 0 {
		t.Fatalf("AddAt empty = %d, %v", rem, err)
	}
	wantSlots(t, bag, stk("potion", 5), S{}, stk("potion", 12), stk("arrow", 10))

	// Merging into compatible slot 2 caps at MaxStack (20) and returns the overflow without touching slot 0 or slot 1.
	rem, err = bag.AddAt(2, "potion", 15, nil)
	if err != nil || rem != 7 {
		t.Fatalf("AddAt merge overflow = %d, %v; want 7, nil", rem, err)
	}
	wantSlots(t, bag, stk("potion", 5), S{}, stk("potion", 20), stk("arrow", 10))

	// Already-full compatible slot returns full count with nil error and leaves container unchanged.
	rem, err = bag.AddAt(2, "potion", 4, nil)
	if err != nil || rem != 4 {
		t.Fatalf("AddAt full compatible = %d, %v; want 4, nil", rem, err)
	}
	wantSlots(t, bag, stk("potion", 5), S{}, stk("potion", 20), stk("arrow", 10))

	// Overflow on an empty slot caps at MaxStack without touching other empty slots.
	bag2 := newBag(t, cat, 3)
	rem, err = bag2.AddAt(1, "potion", 25, nil)
	if err != nil || rem != 5 {
		t.Fatalf("AddAt empty overflow = %d, %v; want 5, nil", rem, err)
	}
	wantSlots(t, bag2, S{}, stk("potion", 20), S{})

	// Error cases leave the container unchanged and return count as remaining.
	before := bag.Slots()
	if rem, err := bag.AddAt(-1, "potion", 3, nil); !errors.Is(err, inventory.ErrSlotOutOfRange) || rem != 3 {
		t.Fatalf("AddAt(-1) = %d, %v; want 3, ErrSlotOutOfRange", rem, err)
	}
	if rem, err := bag.AddAt(4, "potion", 3, nil); !errors.Is(err, inventory.ErrSlotOutOfRange) || rem != 3 {
		t.Fatalf("AddAt(4) = %d, %v; want 3, ErrSlotOutOfRange", rem, err)
	}
	if rem, err := bag.AddAt(1, "sword", 3, nil); !errors.Is(err, inventory.ErrUnknownItem) || rem != 3 {
		t.Fatalf("AddAt unknown = %d, %v; want 3, ErrUnknownItem", rem, err)
	}
	if rem, err := bag.AddAt(1, "potion", 0, nil); !errors.Is(err, inventory.ErrInvalidCount) || rem != 0 {
		t.Fatalf("AddAt count 0 = %d, %v; want 0, ErrInvalidCount", rem, err)
	}
	if rem, err := bag.AddAt(1, "potion", -2, nil); !errors.Is(err, inventory.ErrInvalidCount) || rem != -2 {
		t.Fatalf("AddAt count -2 = %d, %v; want -2, ErrInvalidCount", rem, err)
	}
	if rem, err := bag.AddAt(3, "potion", 3, nil); !errors.Is(err, inventory.ErrSlotOccupied) || rem != 3 {
		t.Fatalf("AddAt different item = %d, %v; want 3, ErrSlotOccupied", rem, err)
	}
	wantSlots(t, bag, before...)
}

func TestAddAtWithStackData(t *testing.T) {
	cat, err := inventory.Parse([]byte(dataItemsYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 3)

	// Nil data applies declared default (quality = 1).
	rem, err := bag.AddAt(1, "fish", 2, nil)
	if err != nil || rem != 0 {
		t.Fatalf("AddAt default data = %d, %v", rem, err)
	}
	if q, ok := bag.Slot(1).Data.Number("quality"); !ok || q != 1 || bag.Slot(1).Count != 2 {
		t.Fatalf("slot 1 = %+v", bag.Slot(1))
	}

	// Explicit matching default data merges into slot 1.
	rem, err = bag.AddAt(1, "fish", 2, inventory.StackData{"quality": inventory.NumberData(1)})
	if err != nil || rem != 0 {
		t.Fatalf("AddAt equal data = %d, %v", rem, err)
	}
	if bag.Slot(1).Count != 4 {
		t.Fatalf("slot 1 count = %d, want 4", bag.Slot(1).Count)
	}

	// Different data refuses to merge with ErrSlotOccupied and leaves slot unchanged.
	rem, err = bag.AddAt(1, "fish", 1, inventory.StackData{"quality": inventory.NumberData(3)})
	if !errors.Is(err, inventory.ErrSlotOccupied) || rem != 1 {
		t.Fatalf("AddAt different data = %d, %v; want 1, ErrSlotOccupied", rem, err)
	}
	if bag.Slot(1).Count != 4 {
		t.Fatalf("slot 1 mutated on ErrSlotOccupied: %+v", bag.Slot(1))
	}

	// Invalid data returns ErrInvalidData without modifying the slot.
	rem, err = bag.AddAt(0, "fish", 1, inventory.StackData{"quality": inventory.NumberData(99)})
	if !errors.Is(err, inventory.ErrInvalidData) || rem != 1 {
		t.Fatalf("AddAt invalid data = %d, %v; want 1, ErrInvalidData", rem, err)
	}
	if !bag.Slot(0).Empty() {
		t.Fatalf("slot 0 mutated on ErrInvalidData: %+v", bag.Slot(0))
	}

	// Caller mutating passed StackData map after AddAt does not mutate stored data.
	input := inventory.StackData{"quality": inventory.NumberData(3)}
	rem, err = bag.AddAt(2, "fish", 2, input)
	if err != nil || rem != 0 {
		t.Fatalf("AddAt q3 = %d, %v", rem, err)
	}
	input["quality"] = inventory.NumberData(1)
	if q, ok := bag.Slot(2).Data.Number("quality"); !ok || q != 3 {
		t.Fatalf("stored data aliased caller map: %+v", bag.Slot(2))
	}
}

func TestAddWithOptionsCanMergeVeto(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 4)
	// Slot 0 holds soulbound potions, slot 2 holds unbound potions.
	fill(t, bag, stk("potion", 10), S{}, stk("potion", 15), stk("arrow", 5))
	soulbound := []bool{true, false, false, false}

	// Adding 12 unbound potions must veto slot 0, top up slot 2 by 5, and place the remaining 7 into empty slot 1.
	rem, err := bag.AddWithOptions("potion", 12, inventory.AddOptions{
		CanMerge: func(slot int, _ inventory.Stack) bool {
			return !soulbound[slot]
		},
	})
	if err != nil || rem != 0 {
		t.Fatalf("AddWithOptions unbound = %d, %v", rem, err)
	}
	wantSlots(t, bag, stk("potion", 10), stk("potion", 7), stk("potion", 20), stk("arrow", 5))

	// Adding 6 soulbound potions merges into soulbound slot 0 only, leaving unbound slot 1 untouched.
	rem, err = bag.AddWithOptions("potion", 6, inventory.AddOptions{
		CanMerge: func(slot int, _ inventory.Stack) bool {
			return soulbound[slot]
		},
	})
	if err != nil || rem != 0 {
		t.Fatalf("AddWithOptions soulbound = %d, %v", rem, err)
	}
	wantSlots(t, bag, stk("potion", 16), stk("potion", 7), stk("potion", 20), stk("arrow", 5))

	// Vetoing every merge leaves all partial stacks untouched and returns full overflow when no empty slots remain.
	rem, err = bag.AddWithOptions("potion", 5, inventory.AddOptions{
		CanMerge: func(int, inventory.Stack) bool { return false },
	})
	if err != nil || rem != 5 {
		t.Fatalf("AddWithOptions veto all = %d, %v; want 5, nil", rem, err)
	}
	wantSlots(t, bag, stk("potion", 16), stk("potion", 7), stk("potion", 20), stk("arrow", 5))

	// Zero AddOptions matches Add behavior.
	rem, err = bag.AddWithOptions("potion", 10, inventory.AddOptions{})
	if err != nil || rem != 0 {
		t.Fatalf("AddWithOptions zero = %d, %v", rem, err)
	}
	wantSlots(t, bag, stk("potion", 20), stk("potion", 13), stk("potion", 20), stk("arrow", 5))
}

func TestAddWithOptionsCanMergeContract(t *testing.T) {
	cat, err := inventory.Parse([]byte(dataItemsYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 6)
	q1 := inventory.StackData{"quality": inventory.NumberData(1)}
	q3 := inventory.StackData{"quality": inventory.NumberData(3)}
	fill(t, bag,
		S{},                                 // 0: empty (must not be checked)
		S{Item: "fish", Count: 5, Data: q1}, // 1: full matching stack (must not be checked)
		S{Item: "fish", Count: 2, Data: q3}, // 2: different data (must not be checked)
		S{Item: "pickaxe", Count: 1},        // 3: different item (must not be checked)
		S{Item: "fish", Count: 3, Data: q1}, // 4: eligible (vetoed)
		S{Item: "fish", Count: 2, Data: q1}, // 5: eligible (accepted)
	)
	var checked []int
	rem, err := bag.AddWithOptions("fish", 2, inventory.AddOptions{
		Data: q1,
		CanMerge: func(slot int, existing inventory.Stack) bool {
			checked = append(checked, slot)
			// Mutating existing.Data must not affect the container.
			existing.Data["quality"] = inventory.NumberData(3)
			return slot == 5
		},
	})
	if err != nil || rem != 0 {
		t.Fatalf("AddWithOptions = %d, %v", rem, err)
	}
	if !reflect.DeepEqual(checked, []int{4, 5}) {
		t.Fatalf("CanMerge checked slots %v, want [4 5]", checked)
	}
	if q, ok := bag.Slot(4).Data.Number("quality"); !ok || q != 1 || bag.Slot(4).Count != 3 {
		t.Fatalf("slot 4 corrupted or mutated: %+v", bag.Slot(4))
	}
	if q, ok := bag.Slot(5).Data.Number("quality"); !ok || q != 1 || bag.Slot(5).Count != 4 {
		t.Fatalf("slot 5 = %+v, want count 4 quality 1", bag.Slot(5))
	}

	// Stops calling CanMerge once remaining reaches 0.
	checked = nil
	rem, err = bag.AddWithOptions("fish", 1, inventory.AddOptions{
		Data: q1,
		CanMerge: func(slot int, _ inventory.Stack) bool {
			checked = append(checked, slot)
			return true
		},
	})
	if err != nil || rem != 0 {
		t.Fatalf("AddWithOptions early stop = %d, %v", rem, err)
	}
	if !reflect.DeepEqual(checked, []int{4}) {
		t.Fatalf("CanMerge early stop checked %v, want [4]", checked)
	}

	// Validation errors do not call CanMerge and leave container unchanged.
	called := false
	opts := inventory.AddOptions{
		CanMerge: func(int, inventory.Stack) bool {
			called = true
			return true
		},
	}
	if _, err := bag.AddWithOptions("unknown", 1, opts); !errors.Is(err, inventory.ErrUnknownItem) {
		t.Fatalf("unknown item = %v", err)
	}
	if _, err := bag.AddWithOptions("fish", 0, opts); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("zero count = %v", err)
	}
	opts.Data = inventory.StackData{"quality": inventory.NumberData(9)}
	if _, err := bag.AddWithOptions("fish", 1, opts); !errors.Is(err, inventory.ErrInvalidData) {
		t.Fatalf("invalid data = %v", err)
	}
	if called {
		t.Fatal("CanMerge was called despite validation error")
	}
}

func TestAddAllWithOptionsAndRoomWithOptions(t *testing.T) {
	cat := testCatalog(t)
	bag := newBag(t, cat, 3)
	fill(t, bag, stk("potion", 10), stk("potion", 15), S{})
	soulbound := []bool{true, false, false}

	opts := inventory.AddOptions{
		CanMerge: func(slot int, _ inventory.Stack) bool {
			return !soulbound[slot]
		},
	}

	// Slot 0 is vetoed (10 free ignored), slot 1 has 5 free, slot 2 is empty (20 free) => room = 25.
	if got := bag.RoomWithOptions("potion", opts); got != 25 {
		t.Fatalf("RoomWithOptions = %d, want 25", got)
	}
	if got := bag.Room("potion"); got != 35 {
		t.Fatalf("Room = %d, want 35", got)
	}
	if got := bag.RoomWithOptions("unknown", opts); got != 0 {
		t.Fatalf("RoomWithOptions unknown = %d, want 0", got)
	}
	if got := bag.RoomWithOptions("potion", inventory.AddOptions{Data: inventory.StackData{"bad": inventory.NumberData(1)}}); got != 0 {
		t.Fatalf("RoomWithOptions invalid data = %d, want 0", got)
	}

	// 26 does not fit under opts => ErrFull, container untouched.
	if err := bag.AddAllWithOptions("potion", 26, opts); !errors.Is(err, inventory.ErrFull) {
		t.Fatalf("AddAllWithOptions 26 = %v, want ErrFull", err)
	}
	wantSlots(t, bag, stk("potion", 10), stk("potion", 15), S{})

	// 25 fits exactly, evaluating CanMerge once per compatible non-full slot.
	calls := map[int]int{}
	countingOpts := inventory.AddOptions{
		CanMerge: func(slot int, _ inventory.Stack) bool {
			calls[slot]++
			return !soulbound[slot]
		},
	}
	if err := bag.AddAllWithOptions("potion", 25, countingOpts); err != nil {
		t.Fatalf("AddAllWithOptions 25 = %v", err)
	}
	wantSlots(t, bag, stk("potion", 10), stk("potion", 20), stk("potion", 20))
	if calls[0] != 1 || calls[1] != 1 || len(calls) != 2 {
		t.Fatalf("CanMerge calls = %v, want slot 0 and 1 each called once", calls)
	}

	// Validation errors on AddAllWithOptions.
	if err := bag.AddAllWithOptions("unknown", 1, opts); !errors.Is(err, inventory.ErrUnknownItem) {
		t.Fatalf("AddAllWithOptions unknown = %v", err)
	}
	if err := bag.AddAllWithOptions("potion", 0, opts); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("AddAllWithOptions 0 = %v", err)
	}
}
