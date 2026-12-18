package inventory_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

const dataItemsYAML = `version: 1
items:
  - id: pickaxe
    name: Iron Pickaxe
    equip: tool
    data:
      durability:
        min: 0
        max: 100
        default: 100
      label:
        type: string
  - id: fish
    name: River Fish
    maxStack: 5
    data:
      quality:
        min: 1
        max: 3
        default: 1
  - id: watering-can
    data:
      water:
        max: 40
`

func TestCatalogDataFieldsRoundTripAndValidation(t *testing.T) {
	cat, err := inventory.Parse([]byte(dataItemsYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := cat.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	want := inventory.SchemaComment(inventory.MinVersion) + "\n" + dataItemsYAML
	if !bytes.Equal(encoded, []byte(want)) {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", encoded, want)
	}
	pick, ok := cat.Item("pickaxe")
	if !ok {
		t.Fatal("missing pickaxe")
	}
	if pick.Data["durability"].EffectiveType() != inventory.DataNumber || *pick.Data["durability"].Max != 100 {
		t.Fatalf("durability def = %+v", pick.Data["durability"])
	}
	if pick.Data["label"].EffectiveType() != inventory.DataString {
		t.Fatalf("label def = %+v", pick.Data["label"])
	}

	// Reject malformed data field declarations.
	badYAML := map[string]string{
		"bad type":          "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        type: bool\n",
		"string with max":   "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        type: string\n        max: 10\n",
		"string with min":   "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        type: string\n        min: 1\n",
		"min > max":         "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        min: 10\n        max: 5\n",
		"default wrong typ": "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        type: string\n        default: 5\n",
		"default > max":     "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        max: 10\n        default: 12\n",
		"default < min":     "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        min: 1\n        default: 0\n",
		"default bool":      "version: 1\nitems:\n  - id: a\n    data:\n      x:\n        default: true\n",
		"invalid field key": "version: 1\nitems:\n  - id: a\n    data:\n      \"bad key\":\n        max: 10\n",
	}
	for name, src := range badYAML {
		t.Run(name, func(t *testing.T) {
			if _, err := inventory.Parse([]byte(src)); err == nil {
				t.Fatalf("Parse accepted %s", name)
			}
		})
	}

	// Programmatic non-finite bounds rejected.
	nan := math.NaN()
	if _, err := inventory.NewCatalog(inventory.ItemDef{
		ID:   "bad",
		Data: map[string]inventory.DataField{"d": {Max: &nan}},
	}); err == nil {
		t.Fatal("NewCatalog accepted NaN max")
	}
}

func TestStackDataNoMergeMoveSplitTransferAndSnapshot(t *testing.T) {
	cat, err := inventory.Parse([]byte(dataItemsYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 6)
	chest := newBag(t, cat, 4)

	// Add applies default quality: 1.
	if err := bag.AddAll("fish", 2); err != nil {
		t.Fatal(err)
	}
	q, ok := bag.Slot(0).Data.Number("quality")
	if !ok || q != 1 {
		t.Fatalf("default quality = %v (%v), want 1", q, ok)
	}

	// Adding quality 3 fish NEVER merges with quality 1 fish.
	if err := bag.AddAllWithData("fish", 3, inventory.StackData{"quality": inventory.NumberData(3)}); err != nil {
		t.Fatal(err)
	}
	if bag.Slot(0).Count != 2 || bag.Slot(1).Count != 3 {
		t.Fatalf("stacks with different data merged: %+v", bag.Slots())
	}
	// Adding more quality 3 fish DOES merge into slot 1 up to MaxStack (5).
	if err := bag.AddAllWithData("fish", 2, inventory.StackData{"quality": inventory.NumberData(3)}); err != nil {
		t.Fatal(err)
	}
	if bag.Slot(1).Count != 5 {
		t.Fatalf("equal data did not merge: %+v", bag.Slots())
	}

	// Moving quality 3 fish onto quality 1 fish SWAPS them instead of merging.
	if err := bag.Move(1, 0); err != nil {
		t.Fatal(err)
	}
	if q0, _ := bag.Slot(0).Data.Number("quality"); q0 != 3 || bag.Slot(0).Count != 5 {
		t.Fatalf("after swap slot 0 = %+v", bag.Slot(0))
	}
	if q1, _ := bag.Slot(1).Data.Number("quality"); q1 != 1 || bag.Slot(1).Count != 2 {
		t.Fatalf("after swap slot 1 = %+v", bag.Slot(1))
	}

	// Split copies data independently; mutating the split copy does not change the original.
	if err := bag.Split(0, 2, 2); err != nil {
		t.Fatal(err)
	}
	if bag.Slot(0).Count != 3 || bag.Slot(2).Count != 2 {
		t.Fatalf("after split: %+v", bag.Slots())
	}
	if err := bag.SetDataField(2, "quality", inventory.NumberData(2)); err != nil {
		t.Fatal(err)
	}
	if q0, _ := bag.Slot(0).Data.Number("quality"); q0 != 3 {
		t.Fatalf("SetDataField mutated original stack: %+v", bag.Slot(0))
	}
	// Split onto a slot with different data is refused.
	if err := bag.Split(0, 2, 1); !errors.Is(err, inventory.ErrSlotOccupied) {
		t.Fatalf("Split onto different data = %v, want ErrSlotOccupied", err)
	}

	// Add damaged pickaxe with custom name; verify Transfer preserves data.
	pickData := inventory.StackData{
		"durability": inventory.NumberData(37),
		"label":      inventory.StringData("Old Reliable"),
	}
	if err := bag.AddAllWithData("pickaxe", 1, pickData); err != nil {
		t.Fatal(err)
	}
	moved, err := bag.Transfer(3, chest)
	if err != nil || moved != 1 {
		t.Fatalf("Transfer = %d, %v", moved, err)
	}
	gotPick := chest.Slot(0)
	if d, _ := gotPick.Data.Number("durability"); d != 37 {
		t.Fatalf("transferred pickaxe durability = %v, want 37", d)
	}
	if s, _ := gotPick.Data.String("label"); s != "Old Reliable" {
		t.Fatalf("transferred pickaxe label = %q", s)
	}
	// Mutating returned Slot().Data copy must not affect chest.
	gotPick.Data["durability"] = inventory.NumberData(1)
	if d, _ := chest.Slot(0).Data.Number("durability"); d != 37 {
		t.Fatalf("external mutation leaked into container: %v", d)
	}

	// Validation rejects unknown fields, wrong types, and out-of-bounds values.
	if _, err := bag.AddWithData("fish", 1, inventory.StackData{"unknown": inventory.NumberData(1)}); !errors.Is(err, inventory.ErrInvalidData) {
		t.Fatalf("unknown field err = %v", err)
	}
	if _, err := bag.AddWithData("fish", 1, inventory.StackData{"quality": inventory.NumberData(5)}); !errors.Is(err, inventory.ErrInvalidData) {
		t.Fatalf("out-of-range err = %v", err)
	}
	if _, err := bag.AddWithData("fish", 1, inventory.StackData{"quality": inventory.StringData("high")}); !errors.Is(err, inventory.ErrInvalidData) {
		t.Fatalf("wrong type err = %v", err)
	}

	// Snapshot round-trip through save.FileStore keeps per-stack data identically.
	dir := t.TempDir()
	store := save.NewFileStore(dir)
	type slotSave struct {
		Bag   inventory.ContainerState `json:"bag"`
		Chest inventory.ContainerState `json:"chest"`
	}
	orig := slotSave{Bag: bag.Snapshot(), Chest: chest.Snapshot()}
	if err := store.Save("s1", orig); err != nil {
		t.Fatal(err)
	}
	var loaded slotSave
	if err := store.Load("s1", &loaded); err != nil {
		t.Fatal(err)
	}
	bag2 := newBag(t, cat, 6)
	chest2 := newBag(t, cat, 4)
	if err := bag2.Restore(loaded.Bag); err != nil {
		t.Fatal(err)
	}
	if err := chest2.Restore(loaded.Chest); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bag2.Slots(), bag.Slots()) || !reflect.DeepEqual(chest2.Slots(), chest.Slots()) {
		t.Fatalf("restored mismatch:\nbag=%+v want %+v\nchest=%+v want %+v", bag2.Slots(), bag.Slots(), chest2.Slots(), chest.Slots())
	}

	// Restore rejects bad data without modifying the container.
	badState := inventory.ContainerState{
		Slots: []inventory.SlotState{{
			Slot:  0,
			Item:  "fish",
			Count: 1,
			Data:  inventory.StackData{"quality": inventory.NumberData(99)},
		}},
	}
	before := bag2.Slots()
	if err := bag2.Restore(badState); !errors.Is(err, inventory.ErrInvalidData) {
		t.Fatalf("Restore bad data = %v, want ErrInvalidData", err)
	}
	if !reflect.DeepEqual(bag2.Slots(), before) {
		t.Fatal("Restore mutated container on invalid data")
	}

	// JSON marshaling of DataValue rejects null and booleans.
	var dv inventory.DataValue
	for _, raw := range []string{"null", "true", "[]", "{}"} {
		if err := json.Unmarshal([]byte(raw), &dv); err == nil {
			t.Fatalf("DataValue accepted %s", raw)
		}
	}
	_ = filepath.Join(dir, "s1.json")
}

func TestEquipmentPreservesStackData(t *testing.T) {
	cat, err := inventory.Parse([]byte(dataItemsYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 3)
	gear, err := inventory.NewEquipment(cat, inventory.EquipSlot{Name: "tool", Kind: "tool"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAllWithData("pickaxe", 1, inventory.StackData{
		"durability": inventory.NumberData(42),
		"label":      inventory.StringData("Miner"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := bag.AddAllWithData("pickaxe", 1, inventory.StackData{
		"durability": inventory.NumberData(100),
	}); err != nil {
		t.Fatal(err)
	}
	if err := gear.Equip("tool", bag, 0); err != nil {
		t.Fatal(err)
	}
	eq, ok := gear.EquippedStack("tool")
	if !ok {
		t.Fatal("tool not equipped")
	}
	if d, _ := eq.Data.Number("durability"); d != 42 {
		t.Fatalf("equipped durability = %v, want 42", d)
	}
	// Swapping with another pickaxe of different durability swaps them (not a no-op).
	if err := gear.Equip("tool", bag, 1); err != nil {
		t.Fatal(err)
	}
	eq, _ = gear.EquippedStack("tool")
	if d, _ := eq.Data.Number("durability"); d != 100 {
		t.Fatalf("swapped durability = %v, want 100", d)
	}
	if d, _ := bag.Slot(1).Data.Number("durability"); d != 42 {
		t.Fatalf("returned pickaxe durability = %v, want 42", d)
	}
	// Mutating equipped durability and round-tripping through Snapshot/Restore.
	if err := gear.SetDataField("tool", "durability", inventory.NumberData(88)); err != nil {
		t.Fatal(err)
	}
	snap := gear.Snapshot()
	gear2, _ := inventory.NewEquipment(cat, inventory.EquipSlot{Name: "tool", Kind: "tool"})
	if err := gear2.Restore(snap); err != nil {
		t.Fatal(err)
	}
	eq2, _ := gear2.EquippedStack("tool")
	if d, _ := eq2.Data.Number("durability"); d != 88 {
		t.Fatalf("restored equipped durability = %v, want 88", d)
	}
	// Unequip preserves durability back into container.
	if err := gear2.Unequip("tool", bag); err != nil {
		t.Fatal(err)
	}
	if d, _ := bag.Slot(0).Data.Number("durability"); d != 88 {
		t.Fatalf("unequipped durability = %v, want 88", d)
	}
}
