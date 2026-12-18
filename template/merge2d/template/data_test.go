package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestGameDataShape checks what the template promises: a 7×9 board, three chains of eight tiers, two generators on the starting board, and energy that refills every two minutes.
func TestGameDataShape(t *testing.T) {
	if b := Game.Levels.Board; b.Width != 7 || b.Height != 9 {
		t.Fatalf("board %dx%d, want 7x9", b.Width, b.Height)
	}
	eight := 0
	for _, c := range Game.Chains.Chains {
		if len(c.Tiers) == 8 {
			eight++
		}
	}
	if eight != 3 {
		t.Fatalf("%d chains of eight tiers, want 3", eight)
	}
	generators := 0
	for _, p := range Game.Levels.Start {
		if Game.isGenerator(p.Item) {
			generators++
		}
	}
	if generators != 2 {
		t.Fatalf("%d generators on the starting board, want 2", generators)
	}
	if Game.Levels.Energy.Refill != 2*time.Minute {
		t.Fatalf("energy refills every %v, want 2m", Game.Levels.Energy.Refill)
	}
	if Game.Levels.Hold != 4 {
		t.Fatalf("hold = %d, want 4", Game.Levels.Hold)
	}
}

// TestDataFilesAreCanonical checks that every data file is in the form its encoder writes, so a tool that saves it changes nothing, and prints that form when one is not.
func TestDataFilesAreCanonical(t *testing.T) {
	encode := map[string]func() ([]byte, error){
		"data/chains.yaml":     func() ([]byte, error) { return mergegame.Encode(Game.Chains) },
		"data/generators.yaml": func() ([]byte, error) { return mergegame.EncodeGenerators(Game.Generators) },
		"data/orders.yaml":     func() ([]byte, error) { return mergegame.EncodeOrders(Game.Orders) },
		"data/levels.yaml":     func() ([]byte, error) { return EncodeLevels(Game.Levels) },
	}
	raw := map[string][]byte{"data/chains.yaml": chainsYAML, "data/generators.yaml": generatorsYAML, "data/orders.yaml": ordersYAML, "data/levels.yaml": levelsYAML}
	for file, enc := range encode {
		if got, err := enc(); err != nil || !bytes.Equal(got, raw[file]) {
			t.Errorf("%s is not canonical (%v); want:\n%s", file, err, got)
		}
	}
}

// TestLevelsAreRefused checks that data/levels.yaml is read strictly: an unknown field, another version, and a curve, region, start or reward the game cannot play are each refused with what is wrong.
func TestLevelsAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"unknown field", "version: 1\n", "version: 1\ncolor: red\n", "field color not found"},
		{"version", "version: 1\n", "version: 2\n", "version 2, want 1"},
		{"board", "width: 7\n", "width: 70\n", "board 70x9"},
		{"energy", "max: 30\n", "max: 0\n", "energy.max 0"},
		{"refill", "refill: 2m0s\n", "refill: 1500ms\n", "energy.refill 1.5s"},
		{"negative hold", "hold: 4\n", "hold: -1\n", "hold -1"},
		{"too many hold slots", "hold: 4\n", "hold: 9\n", "hold 9"},
		{"level order", "level: 3\n", "level: 4\n", "level 4, want 3"},
		{"xp", "xp: 32\n", "xp: 12\n", "xp 12, want more than"},
		{"region outside", "width: 7\n        height: 1\n    energy: 10\n  - level: 3", "width: 8\n        height: 1\n    energy: 10\n  - level: 3", "not a rectangle inside"},
		{"start on a locked cell", "  - x: 2\n    \"y\": 4\n", "  - x: 2\n    \"y\": 7\n", "opens at level 2"},
		{"two starting items on a cell", "  - x: 2\n    \"y\": 3\n", "  - x: 1\n    \"y\": 3\n", "two items on (1,3)"},
		{"trailing document", "    energy: 20\n", "    energy: 20\n---\nversion: 1\n", "more than one document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(string(levelsYAML), tc.from) {
				t.Fatalf("data/levels.yaml has no %q to change", tc.from)
			}
			data := strings.Replace(string(levelsYAML), tc.from, tc.to, 1)
			_, err := ParseLevels([]byte(data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestDataMustAgree checks that the files are checked against each other: a reward, an order or a generator output that names a tier no chain has is refused.
func TestDataMustAgree(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		chains, generators, orders, lvl string
		want                            string
	}{
		{name: "reward", lvl: strings.Replace(string(levelsYAML), "    items:\n      - chain: mill\n        tier: mill\n", "    items:\n      - chain: mill\n        tier: windmill\n", 1), want: "levels[3].items[0]"},
		{name: "order", orders: strings.Replace(string(ordersYAML), "tier: sprout", "tier: shoot", 1), want: "data/orders.yaml"},
		{name: "generator", generators: strings.Replace(string(generatorsYAML), "tier: seed", "tier: pip", 1), want: "data/generators.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pick := func(s string, def []byte) []byte {
				if s == "" {
					return def
				}
				return []byte(s)
			}
			_, err := loadGameData(pick(tc.chains, chainsYAML), pick(tc.generators, generatorsYAML), pick(tc.orders, ordersYAML), pick(tc.lvl, levelsYAML))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestOrdersCycle checks the order bar: three different orders, each delivered one replaced by the next offered that is not on the bar, starting over at the end of the list.
func TestOrdersCycle(t *testing.T) {
	g := newGarden(Game)
	if g.orders != [orderSlots]string{"first-sprout", "flour-sack", "green-tea"} {
		t.Fatalf("a new bar holds %v", g.orders)
	}
	seen := map[string]bool{}
	for range 2 * len(Game.Orders.Offered(1)) {
		g.orders[1] = ""
		g.fillOrders(Game)
		if g.orders[1] == g.orders[0] || g.orders[1] == g.orders[2] || g.orders[1] == "" {
			t.Fatalf("the bar holds %v", g.orders)
		}
		seen[g.orders[1]] = true
	}
	if len(seen) != len(Game.Orders.Offered(1))-2 {
		t.Fatalf("slot 1 cycled through %d orders, want every level 1 order but the other two slots'", len(seen))
	}
}

// TestRestoreRepairsWhatTheDataChanged checks that a save keeps working when the data changes under it: an order that no longer exists is replaced, a generator without a meter gets a full one, and a meter on a cell without a generator is dropped.
func TestRestoreRepairsWhatTheDataChanged(t *testing.T) {
	g := newGarden(Game)
	s, err := g.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.Orders[2] = "retired-order"
	s.Charges = append(s.Charges[:0], savedCharges{X: 0, Y: 2, Meter: s.Charges[0].Meter})
	r, err := restore(Game, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.orders[2] == "" || r.orders[2] == "retired-order" || r.orders[0] != "first-sprout" {
		t.Fatalf("the restored bar holds %v", r.orders)
	}
	if len(r.charges) != 2 || r.charges[basket] == nil || r.charges[mill] == nil {
		t.Fatalf("the restored meters are on %v", r.charges)
	}
	s.Board = strings.Replace(s.Board, "tier: seed", "tier: pip", 1)
	if _, err := restore(Game, s); err == nil {
		t.Fatal("restored a board with an item no chain has")
	}
}

// TestSwapCarriesCharges swaps the basket with a seed and the mill, and checks each generator's meter follows it.
func TestSwapCarriesCharges(t *testing.T) {
	g := newGarden(Game)
	now := time.Unix(1_800_000_000, 0)
	g.charges[basket].Spend(5, now)
	if _, err := g.move(Game, basket, seedA); err != nil {
		t.Fatal(err)
	}
	if m := g.charges[seedA]; m == nil || m.Value(now) != 7 || g.charges[basket] != nil {
		t.Fatal("the basket's meter did not follow it to the seed's cell")
	}
	if _, err := g.move(Game, seedA, mill); err != nil {
		t.Fatal(err)
	}
	if g.charges[mill].Value(now) != 7 || g.charges[seedA].Value(now) != 12 {
		t.Fatal("swapping the basket and the mill did not swap their meters")
	}
}

// TestV1SaveMigratesToV2 checks that a version 1 save written before the hold area existed loads cleanly under saveVersion 2 with an empty hold area.
func TestV1SaveMigratesToV2(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	g := newGarden(Game)
	g.coins = 42
	g.xp = 12
	snap, err := g.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	st := nsgotest.Start(t, func(*core.Scope) core.Node { return core.View{} }).Storage()
	v1 := save.NewStorageStore(st, savePrefix, save.WithVersion(1))
	if err := v1.Save(saveSlot, snap); err != nil {
		t.Fatal(err)
	}
	loaded, err := newGardenStore(st).Load(Game, now)
	if err != nil {
		t.Fatalf("v1 save did not migrate: %v", err)
	}
	if loaded.coins != 42 || loaded.xp != 12 || len(loaded.hold) != Game.Levels.Hold {
		t.Fatalf("migrated coins=%d xp=%d hold=%d", loaded.coins, loaded.xp, len(loaded.hold))
	}
	for i, h := range loaded.hold {
		if !h.item.IsZero() {
			t.Fatalf("migrated hold[%d] = %v, want empty", i, h.item)
		}
	}
}

// TestRestoreRefusesBadHold checks that restoring a save refuses out-of-range, duplicate or unknown items in the hold area.
func TestRestoreRefusesBadHold(t *testing.T) {
	g := newGarden(Game)
	base, err := g.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		hold []savedHoldSlot
		want string
	}{
		{"outside", []savedHoldSlot{{Slot: 4, Chain: "flower", Tier: "seed"}}, "outside"},
		{"negative", []savedHoldSlot{{Slot: -1, Chain: "flower", Tier: "seed"}}, "outside"},
		{"duplicate", []savedHoldSlot{{Slot: 0, Chain: "flower", Tier: "seed"}, {Slot: 0, Chain: "tea", Tier: "leaf"}}, "listed twice"},
		{"unknown item", []savedHoldSlot{{Slot: 0, Chain: "flower", Tier: "pip"}}, "not a tier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			s.Hold = tc.hold
			_, err := restore(Game, s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("restore error = %v, want %q", err, tc.want)
			}
		})
	}
	t.Run("disabled hold area", func(t *testing.T) {
		noHold := *Game
		noHold.Levels.Hold = 0
		s := base
		s.Hold = []savedHoldSlot{{Slot: 0, Chain: "flower", Tier: "seed"}}
		_, err := restore(&noHold, s)
		if err == nil || !strings.Contains(err.Error(), "empty hold area") {
			t.Fatalf("restore error = %v, want empty hold area", err)
		}
	})
}
