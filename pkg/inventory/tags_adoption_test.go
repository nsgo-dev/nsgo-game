package inventory_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func TestItemDefHierarchicalTagsAndValidation(t *testing.T) {
	cat, err := inventory.Parse([]byte(`version: 1
items:
  - id: health_potion
    tags: [item.consumable.healing, rarity.common]
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	potion, ok := cat.Item("health_potion")
	if !ok {
		t.Fatal("missing health_potion")
	}
	if !potion.HasTag("item.consumable.healing") || !potion.HasTag("item.consumable") || !potion.HasTag("item") {
		t.Fatal("expected hierarchical parent match on item tags")
	}
	if potion.HasTag("item.consumable.mana") || potion.HasTag("item.con") {
		t.Fatal("unexpected tag match")
	}
	if !potion.HasExactTag("item.consumable.healing") || potion.HasExactTag("item.consumable") {
		t.Fatal("HasExactTag mismatch")
	}

	reg, err := tags.NewRegistry(
		tags.Definition{Name: "item.consumable.healing"},
		tags.Definition{Name: "rarity.common"},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if err := cat.ValidateTags(reg); err != nil {
		t.Fatalf("ValidateTags failed on valid catalog: %v", err)
	}
	cont, err := potion.TagContainer(reg)
	if err != nil {
		t.Fatalf("TagContainer: %v", err)
	}
	if !cont.Has(reg.MustLookup("item.consumable")) {
		t.Fatal("TagContainer did not match implied parent")
	}

	badCat, err := inventory.Parse([]byte(`version: 1
items:
  - id: bad_potion
    tags: [item.consumable.healng]
`))
	if err != nil {
		t.Fatalf("Parse badCat: %v", err)
	}
	err = badCat.ValidateTags(reg)
	if err == nil {
		t.Fatal("expected ValidateTags error")
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("expected *loaderr.Error, got %T", err)
	}
	if le.Field != "items[0].tags[0]" || !strings.Contains(le.Fix, "item.consumable.healing") {
		t.Fatalf("unexpected loaderr: %+v", le)
	}
}
