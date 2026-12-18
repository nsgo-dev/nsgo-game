package mergegame_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
)

func TestRoundTripAndNext(t *testing.T) {
	d := mergegame.Document{Version: 1, Chains: []mergegame.Chain{{ID: "plants", Tiers: []mergegame.Tier{{ID: "seed", Value: 1}, {ID: "sprout", Value: 3}, {ID: "tree", Value: 10}}}}}
	data, err := mergegame.Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := mergegame.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if next, ok := got.Next("plants", "seed"); !ok || next.ID != "sprout" {
		t.Fatalf("next = %#v,%v", next, ok)
	}
	if _, ok := got.Next("plants", "tree"); ok {
		t.Fatal("final tier has a next tier")
	}
}

func TestParseRejectsUnknownAndDuplicateData(t *testing.T) {
	_, err := mergegame.Parse([]byte("version: 1\nchains:\n- id: plants\n  tiers:\n  - id: seed\n    value: 1\n    typo: true\n  - id: tree\n    value: 2\n"))
	if err == nil || !strings.Contains(err.Error(), `unknown field "typo"`) {
		t.Fatalf("error = %v", err)
	}
	_, err = mergegame.Parse([]byte("version: 1\nchains:\n- id: plants\n  tiers:\n  - id: seed\n    value: 1\n  - id: seed\n    value: 2\n"))
	if err == nil || !strings.Contains(err.Error(), "repeats tier") {
		t.Fatalf("error = %v", err)
	}
}

func TestFormatsRefuseInvalidFields(t *testing.T) {
	gen := "version: 1\ngenerators:\n  - chain: tools\n    tier: pouch\n    energy: 1\n    charges: 2\n    recharge: 1m0s\n    outputs:\n      - chain: plants\n        tier: seed\n        weight: 1\n"
	ord := "version: 1\norders:\n  - id: a\n    level: 1\n    items:\n      - chain: plants\n        tier: seed\n        count: 1\n    coins: 1\n    xp: 1\n"
	cases := []struct {
		name, doc, field string
		parse            func([]byte) error
	}{
		{"chain value", "version: 1\nchains:\n  - id: plants\n    tiers:\n      - id: seed\n        value: -1\n      - id: tree\n        value: 2\n", "chains[0].tiers[0].value", func(b []byte) error { _, err := mergegame.Parse(b); return err }},
		{"charges", strings.Replace(gen, "charges: 2", "charges: 0", 1), "generators[0].charges", parseGenerators},
		{"recharge", strings.Replace(gen, "recharge: 1m0s", "recharge: 1500ms", 1), "generators[0].recharge", parseGenerators},
		{"energy", strings.Replace(gen, "energy: 1", "energy: -1", 1), "generators[0].energy", parseGenerators},
		{"weight", strings.Replace(gen, "weight: 1", "weight: 0", 1), "generators[0].outputs[0].weight", parseGenerators},
		{"output tier", strings.Replace(gen, "tier: seed", "tier: ' seed'", 1), "generators[0].outputs[0].tier", parseGenerators},
		{"level", strings.Replace(ord, "level: 1", "level: 0", 1), "orders[0].level", parseOrders},
		{"count", strings.Replace(ord, "count: 1", "count: 0", 1), "orders[0].items[0].count", parseOrders},
		{"coins", strings.Replace(ord, "coins: 1", "coins: -1", 1), "orders[0].coins", parseOrders},
		{"order id", strings.Replace(ord, "id: a", "id: ''", 1), "orders[0].id", parseOrders},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loaderrtest.ExpectField(t, c.parse([]byte(c.doc)), "", []byte(c.doc), c.field)
		})
	}
}

func TestChecksFindUnknownItems(t *testing.T) {
	chains, gens, orders := garden(t)
	gens.Generators[0].Outputs[1].Item.Tier = "bush"
	if err := gens.Check(chains); !errors.Is(err, mergegame.ErrUnknownItem) || !strings.Contains(err.Error(), "generators[0].outputs[1].tier") {
		t.Fatalf("Generators.Check = %v", err)
	}
	orders.Orders[1].Items[0].Item.Chain = "gems"
	if err := orders.Check(chains); !errors.Is(err, mergegame.ErrUnknownItem) || !strings.Contains(err.Error(), "orders[1].items[0].tier") {
		t.Fatalf("Orders.Check = %v", err)
	}
	if tier, ok := chains.Tier("plants", "sapling"); !ok || tier.Value != 5 {
		t.Fatalf("Tier = %+v, %v", tier, ok)
	}
	if _, ok := chains.Tier("plants", "bush"); ok {
		t.Fatal("Tier found an unknown tier")
	}
}

func parseGenerators(b []byte) error { _, err := mergegame.ParseGenerators(b); return err }

func parseOrders(b []byte) error { _, err := mergegame.ParseOrders(b); return err }
