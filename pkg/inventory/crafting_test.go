package inventory_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"testing"
)

func TestCraftAtomic(t *testing.T) {
	cat, _ := inventory.NewCatalog(inventory.ItemDef{ID: "ore", MaxStack: 5}, inventory.ItemDef{ID: "bar", MaxStack: 5})
	bag, _ := inventory.NewContainer(cat, 2)
	bag.Add("ore", 2)
	if err := inventory.Craft(bag, inventory.Recipe{ID: "smelt", Inputs: []inventory.Stack{{Item: "ore", Count: 2}}, Outputs: []inventory.Stack{{Item: "bar", Count: 1}}}); err != nil {
		t.Fatal(err)
	}
	if bag.Count("ore") != 0 || bag.Count("bar") != 1 {
		t.Fatal(bag.Slots())
	}
	before := bag.Slots()
	if err := inventory.Craft(bag, inventory.Recipe{ID: "bad", Inputs: []inventory.Stack{{Item: "bar", Count: 1}}, Outputs: []inventory.Stack{{Item: "ore", Count: 99}}}); err == nil {
		t.Fatal("overflow accepted")
	}
	if got := bag.Slots(); len(got) != len(before) || !got[0].Equal(before[0]) || !got[1].Equal(before[1]) {
		t.Fatal("failed craft changed inventory")
	}
}
