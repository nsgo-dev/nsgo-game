package inventory_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

const canonicalRecipesYAML = `version: 1
recipes:
  - id: hand-torch
    inputs:
      - tag: item.wood
      - tag: item.fuel
    outputs:
      - item: torch
        count: 2
  - id: iron-bar
    name: Iron Bar
    description: Smelted from ore at a forge.
    station: station.forge
    time: 5s
    unlock: blueprint.smelting
    inputs:
      - item: iron-ore
        count: 3
      - tag: item.fuel
    outputs:
      - item: iron-bar
  - id: iron-pickaxe
    station: station.anvil
    time: 15s
    inputs:
      - item: iron-bar
        count: 2
      - tag: item.wood
        count: 2
    outputs:
      - item: pickaxe
        data:
          durability: 100
          label: Fresh Pickaxe
`

func recipeCatalog(t testing.TB) *inventory.Catalog {
	t.Helper()
	cat, err := inventory.Parse([]byte(`version: 1
items:
  - id: iron-ore
    maxStack: 50
    tags: [item.ore]
  - id: coal
    maxStack: 50
    tags: [item.fuel.coal]
  - id: oak-log
    maxStack: 50
    tags: [item.wood.oak, item.fuel.wood]
  - id: iron-bar
    maxStack: 20
  - id: torch
    maxStack: 20
  - id: pickaxe
    data:
      durability:
        min: 0
        max: 100
        default: 100
      label:
        type: string
`))
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func TestParseRecipesRoundTripByteIdentical(t *testing.T) {
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatalf("ParseRecipes: %v", err)
	}
	if book.Len() != 3 {
		t.Fatalf("Len = %d, want 3", book.Len())
	}
	r, ok := book.Recipe("iron-bar")
	if !ok || r.Station != "station.forge" || r.Time != 5*time.Second || r.Unlock != "blueprint.smelting" {
		t.Fatalf("iron-bar = %+v, %v", r, ok)
	}
	out, err := book.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(canonicalRecipesYAML)) {
		t.Fatalf("Encode not byte-identical:\ngot:\n%s\nwant:\n%s", out, canonicalRecipesYAML)
	}
	// Catalog validation passes on matching catalog.
	if err := book.ValidateCatalog(recipeCatalog(t)); err != nil {
		t.Fatalf("ValidateCatalog: %v", err)
	}
}

func TestParseRecipesRejectsInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"empty":          "",
		"no version":     "recipes: []\n",
		"wrong version":  "version: 2\nrecipes: []\n",
		"unknown top":    "version: 1\nextra: true\nrecipes: []\n",
		"unknown recipe": "version: 1\nrecipes:\n  - id: a\n    rarity: rare\n    inputs:\n      - item: x\n    outputs:\n      - item: y\n",
		"duplicate id":   "version: 1\nrecipes:\n  - id: a\n    inputs: [{item: x}]\n    outputs: [{item: y}]\n  - id: a\n    inputs: [{item: x}]\n    outputs: [{item: y}]\n",
		"empty inputs":   "version: 1\nrecipes:\n  - id: a\n    inputs: []\n    outputs: [{item: y}]\n",
		"empty outputs":  "version: 1\nrecipes:\n  - id: a\n    inputs: [{item: x}]\n    outputs: []\n",
		"both item tag":  "version: 1\nrecipes:\n  - id: a\n    inputs: [{item: x, tag: t}]\n    outputs: [{item: y}]\n",
		"neither":        "version: 1\nrecipes:\n  - id: a\n    inputs: [{count: 2}]\n    outputs: [{item: y}]\n",
		"zero in count":  "version: 1\nrecipes:\n  - id: a\n    inputs: [{item: x, count: 0}]\n    outputs: [{item: y}]\n",
		"zero out count": "version: 1\nrecipes:\n  - id: a\n    inputs: [{item: x}]\n    outputs: [{item: y, count: 0}]\n",
		"zero time":      "version: 1\nrecipes:\n  - id: a\n    time: 0s\n    inputs: [{item: x}]\n    outputs: [{item: y}]\n",
		"negative time":  "version: 1\nrecipes:\n  - id: a\n    time: -2s\n    inputs: [{item: x}]\n    outputs: [{item: y}]\n",
		"trailing doc":   "version: 1\nrecipes: []\n---\nversion: 1\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := inventory.ParseRecipes([]byte(src)); err == nil {
				t.Fatalf("ParseRecipes accepted %s", name)
			}
		})
	}
}

func TestBookValidateCatalogAndTags(t *testing.T) {
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	smallCat, err := inventory.NewCatalog(inventory.ItemDef{ID: "iron-ore"})
	if err != nil {
		t.Fatal(err)
	}
	if err := book.ValidateCatalog(smallCat); err == nil {
		t.Fatal("ValidateCatalog accepted missing output item")
	}

	reg, err := tags.NewRegistry(
		tags.Definition{Name: "station.forge"},
		tags.Definition{Name: "station.anvil"},
		tags.Definition{Name: "item.wood"},
		tags.Definition{Name: "item.fuel"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := book.ValidateTags(reg); err != nil {
		t.Fatalf("ValidateTags: %v", err)
	}

	missingReg, err := tags.NewRegistry(
		tags.Definition{Name: "station.forge"},
		tags.Definition{Name: "item.wood"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := book.ValidateTags(missingReg); err == nil {
		t.Fatal("ValidateTags accepted undeclared tag")
	}
}

func TestBookCraftableStationsUnlocksAndMultiContainerCounts(t *testing.T) {
	cat := recipeCatalog(t)
	book, err := inventory.ParseRecipes([]byte(canonicalRecipesYAML))
	if err != nil {
		t.Fatal(err)
	}
	bag := newBag(t, cat, 3)
	chest := newBag(t, cat, 3)

	if err := bag.AddAll("iron-ore", 7); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("coal", 3); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("oak-log", 2); err != nil {
		t.Fatal(err)
	}
	containers := []*inventory.Container{bag, chest}

	// No station: only hand-torch matches (oak-log satisfies item.wood, coal satisfies item.fuel -> 2 times).
	hand := book.Craftable(containers, "")
	if len(hand) != 1 || hand[0].Recipe.ID != "hand-torch" || hand[0].Times != 2 {
		t.Fatalf("Craftable(hand) = %+v, want hand-torch x2", hand)
	}

	// Child station tag "station.forge.master" satisfies "station.forge" (and hand-torch too).
	forge := book.Craftable(containers, "station.forge.master")
	if len(forge) != 2 {
		t.Fatalf("Craftable(forge.master) = %+v, want 2 recipes", forge)
	}
	if forge[0].Recipe.ID != "hand-torch" || forge[1].Recipe.ID != "iron-bar" || forge[1].Times != 2 {
		t.Fatalf("Craftable(forge.master) = %+v, want iron-bar x2", forge)
	}

	// CraftableUnlocked filters iron-bar until blueprint.smelting is unlocked.
	locked := book.CraftableUnlocked(containers, "station.forge", func(key string) bool { return false })
	if len(locked) != 1 || locked[0].Recipe.ID != "hand-torch" {
		t.Fatalf("CraftableUnlocked(locked) = %+v", locked)
	}
	unlocked := book.CraftableUnlocked(containers, "station.forge", func(key string) bool { return key == "blueprint.smelting" })
	if len(unlocked) != 2 || unlocked[1].Recipe.ID != "iron-bar" {
		t.Fatalf("CraftableUnlocked(unlocked) = %+v", unlocked)
	}

	// Craft iron-bar once across bag+chest.
	plan, err := book.Craft("iron-bar", containers, []*inventory.Container{bag})
	if err != nil || !plan.OK() {
		t.Fatalf("Craft(iron-bar) = %+v, %v", plan, err)
	}
	if bag.Count("iron-bar") != 1 || bag.Count("iron-ore") != 4 {
		t.Fatalf("after Craft: bag=%+v chest=%+v", bag.Slots(), chest.Slots())
	}

	// Craft iron-pickaxe produces per-stack data (durability: 100, label: "Fresh Pickaxe").
	if err := bag.AddAll("iron-bar", 1); err != nil {
		t.Fatal(err)
	}
	if err := chest.AddAll("oak-log", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := book.Craft("iron-pickaxe", containers, []*inventory.Container{bag}); err != nil {
		t.Fatal(err)
	}
	var foundPick inventory.Stack
	for _, s := range bag.Slots() {
		if s.Item == "pickaxe" {
			foundPick = s
		}
	}
	if foundPick.Empty() {
		t.Fatalf("pickaxe not found in bag: %+v", bag.Slots())
	}
	if d, _ := foundPick.Data.Number("durability"); d != 100 {
		t.Fatalf("pickaxe durability = %v", d)
	}
	if lbl, _ := foundPick.Data.String("label"); lbl != "Fresh Pickaxe" {
		t.Fatalf("pickaxe label = %q", lbl)
	}

	// Large craft count (>16) uses binary search accurately bounded by container capacity.
	bulkBag := newBag(t, cat, 2)
	if err := bulkBag.AddAll("coal", 50); err != nil {
		t.Fatal(err)
	}
	bulkChest := newBag(t, cat, 3)
	if err := bulkChest.AddAll("iron-ore", 100); err != nil {
		t.Fatal(err)
	}
	// Total 100 ore / 3 = 33 possible from inputs, 50 coal, 1 empty slot in bulkBag (20 iron-bar) + 1 empty slot in bulkChest (20 iron-bar) => 33!
	maxN, err := book.MaxCrafts("iron-bar", []*inventory.Container{bulkBag, bulkChest}, nil)
	if err != nil || maxN != 33 {
		t.Fatalf("MaxCrafts(bulk) = %d, %v; want 33", maxN, err)
	}
	// Output only to bulkBag (coal stays in slot 0, only 1 empty slot -> maxStack 20 iron-bar):
	maxBagOnly, err := book.MaxCrafts("iron-bar", []*inventory.Container{bulkBag, bulkChest}, []*inventory.Container{bulkBag})
	if err != nil || maxBagOnly != 20 {
		t.Fatalf("MaxCrafts(bagOnly) = %d, %v; want 20", maxBagOnly, err)
	}

	if _, err := book.Craft("missing-recipe", containers, nil); !errors.Is(err, inventory.ErrUnknownRecipe) {
		t.Fatalf("unknown recipe err = %v", err)
	}
}

func TestRecipeSchemaValidatesAndRejectsUnknownFields(t *testing.T) {
	s, err := inventory.RecipeSchema(jsonschema.Options{ID: inventory.RecipeSchemaURL})
	if err != nil {
		t.Fatalf("RecipeSchema: %v", err)
	}
	if s.Property("version") == nil || s.Property("recipes") == nil {
		t.Fatalf("RecipeSchema missing properties: %+v", s.Properties)
	}
	if s.AdditionalProperties == nil {
		t.Fatal("RecipeSchema allows unknown top-level fields")
	}
	if err := s.Validate(map[string]any{
		"version": 1,
		"recipes": []any{
			map[string]any{
				"id":      "iron-bar",
				"station": "station.forge",
				"time":    "5s",
				"unlock":  "blueprint.smelting",
				"inputs":  []any{map[string]any{"item": "iron-ore", "count": 3}, map[string]any{"tag": "item.fuel"}},
				"outputs": []any{map[string]any{"item": "iron-bar", "data": map[string]any{"quality": 2}}},
			},
		},
	}); err != nil {
		t.Fatalf("RecipeSchema rejected valid doc: %v", err)
	}
	if err := s.Validate(map[string]any{
		"version": 1,
		"unknown": true,
		"recipes": []any{},
	}); err == nil {
		t.Fatal("RecipeSchema accepted unknown top-level field")
	}
	var nilBook *inventory.Book
	if _, err := nilBook.Encode(); err == nil {
		t.Fatal("nil Book.Encode succeeded")
	}
}

func FuzzParseRecipes(f *testing.F) {
	f.Add([]byte(canonicalRecipesYAML))
	f.Add([]byte("version: 1\nrecipes: []\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := inventory.ParseRecipes(data)
		if err != nil {
			return
		}
		out, err := b.Encode()
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		again, err := inventory.ParseRecipes(out)
		if err != nil {
			t.Fatalf("ParseRecipes(Encode): %v\n%s", err, out)
		}
		out2, err := again.Encode()
		if err != nil {
			t.Fatalf("Encode 2: %v", err)
		}
		if !bytes.Equal(out, out2) {
			t.Fatalf("Encode not deterministic:\n%s\n---\n%s", out, out2)
		}
	})
}
