package inventory_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/nsgo-dev/game/pkg/inventory"
	"github.com/nsgo-dev/game/pkg/save"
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
