package cards_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cards"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
)

func TestCardHierarchicalTagsAndSlotAccepts(t *testing.T) {
	var b cards.Board
	hand := &cards.Slot{ID: "hand", Rect: math2d.Rect{W: 200, H: 100}}
	spellSlot := &cards.Slot{
		ID:      "spells",
		Rect:    math2d.Rect{X: 250, W: 200, H: 100},
		Accepts: []string{"card.spell"},
	}
	if err := b.AddSlot(hand); err != nil {
		t.Fatal(err)
	}
	if err := b.AddSlot(spellSlot); err != nil {
		t.Fatal(err)
	}

	fireball := &cards.Card{ID: "fireball", Tags: []string{"card.spell.fire"}}
	knight := &cards.Card{ID: "knight", Tags: []string{"card.unit.melee"}}
	if err := b.Add(fireball, hand, -1); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(knight, hand, -1); err != nil {
		t.Fatal(err)
	}

	if !fireball.HasTag("card.spell") || !fireball.HasTag("card") || !fireball.HasExactTag("card.spell.fire") {
		t.Fatal("expected hierarchical parent match on card")
	}
	if fireball.HasExactTag("card.spell") || fireball.HasTag("card.sp") {
		t.Fatal("unexpected card tag match")
	}
	if !b.CanDrop(fireball, spellSlot) {
		t.Fatal("slot accepting card.spell should accept card.spell.fire")
	}
	if b.CanDrop(knight, spellSlot) {
		t.Fatal("slot accepting card.spell must not accept card.unit.melee")
	}

	reg, err := tags.NewRegistry(tags.Definition{Name: "card.spell.fire"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := fireball.TagContainer(reg)
	if err != nil {
		t.Fatalf("TagContainer: %v", err)
	}
	if !c.Has(reg.MustLookup("card.spell")) {
		t.Fatal("TagContainer did not match implied parent")
	}
}
