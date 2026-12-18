package inventory_test

import (
	"cmp"
	"errors"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
)

func exchangeCatalog(t testing.TB) *inventory.Catalog {
	t.Helper()
	cat, err := inventory.Parse([]byte(`version: 1
items:
  - id: iron-ore
    maxStack: 10
    tags: [item.ore]
  - id: coal
    maxStack: 10
    tags: [item.fuel.coal]
  - id: oak-log
    maxStack: 10
    tags: [item.wood.oak, item.fuel.wood]
  - id: pine-log
    maxStack: 10
    tags: [item.wood.pine]
  - id: iron-bar
    maxStack: 5
  - id: pickaxe
    data:
      durability:
        min: 0
        max: 100
        default: 100
  - id: slag
    maxStack: 5
`))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestExchangeAcrossContainersAndTagInputs(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 2)
	chest := newBag(t, cat, 3)

	if err := bag.AddAll("iron-ore", 2); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("iron-ore", 3); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("coal", 2); err != nil {
		t.Fatal(err)
	}

	// Consumes 3 ore across bag+chest and 1 hierarchical tag "item.fuel" (matching coal's "item.fuel.coal").
	ex := inventory.Exchange{
		From: []*inventory.Container{bag, chest},
		To:   []*inventory.Container{bag},
		Take: []inventory.Ingredient{
			{Item: "iron-ore", Count: 3},
			{Tag: "item.fuel", Count: 1},
		},
		Give: []inventory.Stack{
			{Item: "iron-bar", Count: 1},
		},
	}
	plan, err := ex.Plan()
	if err != nil || !plan.OK() {
		t.Fatalf("Plan = %+v, %v", plan, err)
	}
	// Plan did not mutate either container.
	if bag.Count("iron-ore") != 2 || chest.Count("iron-ore") != 3 || chest.Count("coal") != 2 {
		t.Fatal("Plan mutated containers")
	}

	applied, err := ex.Apply()
	if err != nil || !applied.OK() {
		t.Fatalf("Apply = %+v, %v", applied, err)
	}
	if bag.Count("iron-ore") != 0 || chest.Count("iron-ore") != 2 || chest.Count("coal") != 1 || bag.Count("iron-bar") != 1 {
		t.Fatalf("after Apply: bag=%+v chest=%+v", bag.Slots(), chest.Slots())
	}
}

func TestExchangeUnfitOutputsChangesNothing(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 1)
	chest := newBag(t, cat, 1)

	if err := bag.AddAll("iron-ore", 5); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("coal", 2); err != nil {
		t.Fatal(err)
	}

	bagBefore := bag.Slots()
	chestBefore := chest.Slots()

	// Consuming 2 ore leaves 3 ore in bag's only slot and 1 coal in chest's only slot,
	// so neither iron-bar nor slag can fit!
	ex := inventory.Exchange{
		From: []*inventory.Container{bag, chest},
		Take: []inventory.Ingredient{
			{Item: "iron-ore", Count: 2},
			{Tag: "item.fuel", Count: 1},
		},
		Give: []inventory.Stack{
			{Item: "iron-bar", Count: 2},
			{Item: "slag", Count: 1},
		},
	}
	plan, err := ex.Apply()
	if !errors.Is(err, inventory.ErrFull) {
		t.Fatalf("Apply = %v, want ErrFull", err)
	}
	if plan.OK() || len(plan.Missing) != 0 || len(plan.Unfit) != 2 {
		t.Fatalf("Plan = %+v, want 2 unfit outputs", plan)
	}
	if plan.Unfit[0].Output.Item != "iron-bar" || plan.Unfit[0].Overflow != 2 || plan.Unfit[1].Output.Item != "slag" || plan.Unfit[1].Overflow != 1 {
		t.Fatalf("Unfit details = %+v", plan.Unfit)
	}
	if !reflect.DeepEqual(bag.Slots(), bagBefore) || !reflect.DeepEqual(chest.Slots(), chestBefore) {
		t.Fatalf("failed Exchange mutated containers: bag=%+v chest=%+v", bag.Slots(), chest.Slots())
	}
}

func TestExchangeMissingInputsReportsExactShortfalls(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 3)
	if err := bag.AddAll("iron-ore", 1); err != nil {
		t.Fatal(err)
	}
	before := bag.Slots()
	ex := inventory.Exchange{
		From: []*inventory.Container{bag},
		Take: []inventory.Ingredient{
			{Item: "iron-ore", Count: 4},
			{Tag: "item.fuel", Count: 2},
		},
		Give: []inventory.Stack{{Item: "iron-bar", Count: 1}},
	}
	plan, err := ex.Apply()
	if !errors.Is(err, inventory.ErrNotEnough) {
		t.Fatalf("Apply = %v, want ErrNotEnough", err)
	}
	if len(plan.Missing) != 2 {
		t.Fatalf("Missing = %+v", plan.Missing)
	}
	if plan.Missing[0].Have != 1 || plan.Missing[0].Missing != 3 || plan.Missing[1].Have != 0 || plan.Missing[1].Missing != 2 {
		t.Fatalf("Missing details = %+v", plan.Missing)
	}
	if !reflect.DeepEqual(bag.Slots(), before) {
		t.Fatal("failed Exchange mutated container")
	}
}

func TestExchangeExactInputsReservedBeforeOverlappingTagInputs(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 4)
	if err := bag.AddAll("oak-log", 2); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAll("pine-log", 2); err != nil {
		t.Fatal(err)
	}
	// Even though tag "item.wood" comes first and matches oak-log, exact "oak-log" is reserved first!
	ex := inventory.Exchange{
		From: []*inventory.Container{bag},
		Take: []inventory.Ingredient{
			{Tag: "item.wood", Count: 2},
			{Item: "oak-log", Count: 2},
		},
		Give: []inventory.Stack{{Item: "iron-bar", Count: 1}},
	}
	if plan, err := ex.Apply(); err != nil || !plan.OK() {
		t.Fatalf("Apply = %+v, %v", plan, err)
	}
	if bag.Count("oak-log") != 0 || bag.Count("pine-log") != 0 || bag.Count("iron-bar") != 1 {
		t.Fatalf("slots = %+v", bag.Slots())
	}
}

func TestExchangeCompareSlotsPrefersLowestDurability(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 3)
	if err := bag.AddAllWithData("pickaxe", 1, inventory.StackData{"durability": inventory.NumberData(90)}); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAllWithData("pickaxe", 1, inventory.StackData{"durability": inventory.NumberData(15)}); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAllWithData("pickaxe", 1, inventory.StackData{"durability": inventory.NumberData(60)}); err != nil {
		t.Fatal(err)
	}

	ex := inventory.Exchange{
		From: []*inventory.Container{bag},
		Take: []inventory.Ingredient{{Item: "pickaxe", Count: 1}},
		Give: []inventory.Stack{{Item: "iron-bar", Count: 1}},
		CompareSlots: func(a, b inventory.SlotRef) int {
			da, _ := a.Stack.Data.Number("durability")
			db, _ := b.Stack.Data.Number("durability")
			return cmp.Compare(da, db)
		},
	}
	plan, err := ex.Apply()
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Taken) != 1 || plan.Taken[0].Slot != 1 {
		t.Fatalf("Taken = %+v, want slot 1 (durability 15)", plan.Taken)
	}
	if d0, _ := bag.Slot(0).Data.Number("durability"); d0 != 90 {
		t.Fatalf("slot 0 durability = %v", d0)
	}
	if d2, _ := bag.Slot(2).Data.Number("durability"); d2 != 60 {
		t.Fatalf("slot 2 durability = %v", d2)
	}
}

func TestExchangeDeduplicatesRepeatedContainers(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 2)
	if err := bag.AddAll("iron-ore", 2); err != nil {
		t.Fatal(err)
	}
	// Passing bag twice must not pretend there are 4 ore.
	ex := inventory.Exchange{
		From: []*inventory.Container{bag, bag},
		Take: []inventory.Ingredient{{Item: "iron-ore", Count: 3}},
		Give: []inventory.Stack{{Item: "iron-bar", Count: 1}},
	}
	plan, err := ex.Apply()
	if !errors.Is(err, inventory.ErrNotEnough) || len(plan.Missing) != 1 || plan.Missing[0].Have != 2 {
		t.Fatalf("duplicate container exchange = %+v, %v", plan, err)
	}
}

func TestExchangeRejectsNegativeCountsAndEmptyOutputs(t *testing.T) {
	cat := exchangeCatalog(t)
	bag := newBag(t, cat, 2)
	if err := bag.AddAll("iron-ore", 2); err != nil {
		t.Fatal(err)
	}
	before := bag.Slots()

	if _, err := (inventory.Exchange{
		From: []*inventory.Container{bag},
		Take: []inventory.Ingredient{{Item: "iron-ore", Count: -1}},
	}).Apply(); !errors.Is(err, inventory.ErrInvalidCount) {
		t.Fatalf("negative Take count = %v, want ErrInvalidCount", err)
	}
	for _, badCount := range []int{0, -3} {
		if _, err := (inventory.Exchange{
			From: []*inventory.Container{bag},
			Give: []inventory.Stack{{Item: "iron-bar", Count: badCount}},
		}).Apply(); !errors.Is(err, inventory.ErrInvalidCount) {
			t.Fatalf("Give count %d = %v, want ErrInvalidCount", badCount, err)
		}
	}
	if !reflect.DeepEqual(bag.Slots(), before) {
		t.Fatal("invalid Exchange mutated container")
	}

	// Empty From with non-empty To works for pure grants.
	if plan, err := (inventory.Exchange{
		To:   []*inventory.Container{bag},
		Give: []inventory.Stack{{Item: "iron-bar", Count: 2}},
	}).Apply(); err != nil || !plan.OK() || bag.Count("iron-bar") != 2 {
		t.Fatalf("pure-give Exchange = %+v, %v, count=%d", plan, err, bag.Count("iron-bar"))
	}
}
