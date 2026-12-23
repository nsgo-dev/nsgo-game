package procgen_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

const constraintSeeds = 50

// doorRules is a walled level whose rare door sits between walls on its left and right with floor above and below, so a door can only open through a wall.
func doorRules() *procgen.Rules {
	return &procgen.Rules{
		Version: 1,
		Tiles: []procgen.TileRule{
			{Name: "floor", Weight: 4, Walkable: true},
			{Name: "wall", Weight: 2},
			{Name: "door", Weight: 0.05, Walkable: true},
		},
		Neighbors: []procgen.Neighbor{
			{Left: "floor", Right: "floor"}, {Left: "floor", Right: "wall"}, {Left: "wall", Right: "floor"}, {Left: "wall", Right: "wall"},
			{Left: "wall", Right: "door"}, {Left: "door", Right: "wall"},
			{Up: "floor", Down: "floor"}, {Up: "floor", Down: "wall"}, {Up: "wall", Down: "floor"}, {Up: "wall", Down: "wall"},
			{Up: "floor", Down: "door"}, {Up: "door", Down: "floor"},
		},
	}
}

// assertFollowsRules fails when two adjacent cells of g form a pair rules does not allow, or when its walkable cells are not one region.
func assertFollowsRules(t *testing.T, seed uint64, g *procgen.Grid, rules *procgen.Rules, connected bool) {
	t.Helper()
	pairs := allowedPairs(rules)
	for y := range g.Height {
		for x := range g.Width {
			v := int(g.At(x, y))
			if x+1 < g.Width && !pairs[[3]int{v, int(g.At(x+1, y)), 0}] {
				t.Fatalf("seed %d: (%d,%d) breaks a horizontal rule:\n%s", seed, x, y, g)
			}
			if y+1 < g.Height && !pairs[[3]int{v, int(g.At(x, y+1)), 1}] {
				t.Fatalf("seed %d: (%d,%d) breaks a vertical rule:\n%s", seed, x, y, g)
			}
		}
	}
	if connected && (!g.Connected(rules.Walkable) || g.Count(rules.Walkable) == 0) {
		t.Fatalf("seed %d: walkable tiles disconnected:\n%s", seed, g)
	}
}

func TestWFCFixedPinsCells(t *testing.T) {
	rules := doorRules()
	door, floor := uint32(rules.Index("door")), uint32(rules.Index("floor"))
	cfg := procgen.WFCConfig{
		Width: 16, Height: 12, Rules: rules,
		Fixed: map[procgen.Point][]string{
			{X: 0, Y: 5}:  {"door"},
			{X: 15, Y: 7}: {"door"},
			{X: 8, Y: 0}:  {"door"},
			{X: 7, Y: 6}:  {"floor"},
		},
	}
	for seed := range uint64(constraintSeeds) {
		g, err := procgen.WFC(random.New(seed), cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for _, p := range []procgen.Point{{X: 0, Y: 5}, {X: 15, Y: 7}, {X: 8, Y: 0}} {
			if g.At(p.X, p.Y) != door {
				t.Fatalf("seed %d: pinned cell %v is not a door:\n%s", seed, p, g)
			}
		}
		if g.At(7, 6) != floor {
			t.Fatalf("seed %d: pinned cell (7,6) is not floor:\n%s", seed, g)
		}
		assertFollowsRules(t, seed, g, rules, true)
		again, _ := procgen.WFC(random.New(seed), cfg)
		if !g.Equal(again) {
			t.Fatalf("seed %d: two runs differ", seed)
		}
	}
}

func TestWFCFixedAllowsAnyListedTile(t *testing.T) {
	rules := loadRules(t)
	pillar, water := uint32(rules.Index("pillar")), uint32(rules.Index("water"))
	seen := map[uint32]bool{}
	for seed := range uint64(constraintSeeds) {
		cfg := procgen.WFCConfig{Width: 10, Height: 8, Rules: rules, AllowDisconnected: true, Fixed: map[procgen.Point][]string{{X: 4, Y: 3}: {"pillar", "water"}}}
		g, err := procgen.WFC(random.New(seed), cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		v := g.At(4, 3)
		if v != pillar && v != water {
			t.Fatalf("seed %d: pinned cell (4,3) = %d, want pillar or water:\n%s", seed, v, g)
		}
		seen[v] = true
		assertFollowsRules(t, seed, g, rules, false)
	}
	if !seen[pillar] || !seen[water] {
		t.Fatalf("pinned cell took only %v over %d seeds, want both listed tiles", seen, constraintSeeds)
	}
}

func TestWFCBorderClosesTheLevel(t *testing.T) {
	rules := loadRules(t)
	water := uint32(rules.Index("water"))
	cfg := procgen.WFCConfig{Width: 14, Height: 10, Rules: rules, Border: []string{"water"}}
	for seed := range uint64(constraintSeeds) {
		g, err := procgen.WFC(random.New(seed), cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for y := range g.Height {
			for x := range g.Width {
				if (x == 0 || y == 0 || x == g.Width-1 || y == g.Height-1) && g.At(x, y) != water {
					t.Fatalf("seed %d: edge cell (%d,%d) is not water:\n%s", seed, x, y, g)
				}
			}
		}
		assertFollowsRules(t, seed, g, rules, true)
	}
}

func TestWFCBorderAndFixedTogether(t *testing.T) {
	rules := doorRules()
	wall, door := uint32(rules.Index("wall")), uint32(rules.Index("door"))
	// The border is all wall but for the pinned door, which the pin opens in the top wall, so the level is closed but for that one entrance.
	cfg := procgen.WFCConfig{Width: 12, Height: 9, Rules: rules, Border: []string{"wall"}, Fixed: map[procgen.Point][]string{{X: 5, Y: 0}: {"door"}, {X: 6, Y: 4}: {"floor"}}}
	for seed := range uint64(constraintSeeds) {
		g, err := procgen.WFC(random.New(seed), cfg)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if g.At(5, 0) != door {
			t.Fatalf("seed %d: pinned entrance is not a door:\n%s", seed, g)
		}
		for y := range g.Height {
			for x := range g.Width {
				if v := g.At(x, y); (x == 0 || y == 0 || x == g.Width-1 || y == g.Height-1) && (x != 5 || y != 0) && v != wall {
					t.Fatalf("seed %d: edge cell (%d,%d) = %d, want wall:\n%s", seed, x, y, v, g)
				}
			}
		}
		assertFollowsRules(t, seed, g, rules, true)
	}
}

func TestWFCImpossibleConstraints(t *testing.T) {
	door := doorRules()
	for name, cfg := range map[string]procgen.WFCConfig{
		// Doors may not sit side by side.
		"adjacent doors": {Width: 8, Height: 6, Rules: door, Fixed: map[procgen.Point][]string{{X: 3, Y: 3}: {"door"}, {X: 4, Y: 3}: {"door"}}},
		// A door needs floor above it, but the whole top row is wall.
		"door under wall border": {Width: 5, Height: 5, Rules: door, Border: []string{"wall"}, Fixed: map[procgen.Point][]string{{X: 2, Y: 1}: {"door"}}},
		// The pin replaces the wall border on the left edge, but a door there needs floor above it, where the border is wall.
		"door pinned into a side border": {Width: 5, Height: 5, Rules: door, Border: []string{"wall"}, Fixed: map[procgen.Point][]string{{X: 0, Y: 2}: {"door"}}},
		// Pillars may not touch, so a border of pillars contradicts at once.
		"pillar border": {Width: 6, Height: 6, Rules: loadRules(t), Border: []string{"pillar"}},
	} {
		if _, err := procgen.WFC(random.New(1), cfg); !errors.Is(err, procgen.ErrNoSolution) {
			t.Errorf("%s: error = %v, want ErrNoSolution", name, err)
		}
	}
}

func TestWFCConstraintsInvalidConfig(t *testing.T) {
	rules := loadRules(t)
	for name, cfg := range map[string]procgen.WFCConfig{
		"unknown border tile": {Width: 4, Height: 4, Rules: rules, Border: []string{"lava"}},
		"unknown fixed tile":  {Width: 4, Height: 4, Rules: rules, Fixed: map[procgen.Point][]string{{X: 1, Y: 1}: {"floor", "lava"}}},
		"empty fixed list":    {Width: 4, Height: 4, Rules: rules, Fixed: map[procgen.Point][]string{{X: 1, Y: 1}: nil}},
		"pin left of level":   {Width: 4, Height: 4, Rules: rules, Fixed: map[procgen.Point][]string{{X: -1, Y: 1}: {"floor"}}},
		"pin below level":     {Width: 4, Height: 4, Rules: rules, Fixed: map[procgen.Point][]string{{X: 1, Y: 4}: {"floor"}}},
	} {
		if _, err := procgen.WFC(random.New(1), cfg); !errors.Is(err, procgen.ErrInvalidConfig) {
			t.Errorf("%s: error = %v, want ErrInvalidConfig", name, err)
		}
	}
}

func TestWFCEmptyConstraintsKeepOutput(t *testing.T) {
	rules := loadRules(t)
	for seed := range uint64(constraintSeeds) {
		plain, err := procgen.WFC(random.New(seed), procgen.WFCConfig{Width: 24, Height: 16, Rules: rules})
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		empty, err := procgen.WFC(random.New(seed), procgen.WFCConfig{Width: 24, Height: 16, Rules: rules, Fixed: map[procgen.Point][]string{}, Border: []string{}})
		if err != nil {
			t.Fatalf("seed %d with empty Fixed and Border: %v", seed, err)
		}
		if !plain.Equal(empty) {
			t.Fatalf("seed %d: empty Fixed and Border changed the level", seed)
		}
	}
}

// TestWFCConstraintsWithoutEffectKeepOutput checks that pinning a cell to every tile, which restricts nothing, solves exactly like no pin: the constrained start fills the same counts, buckets and walk state as the unconstrained one.
func TestWFCConstraintsWithoutEffectKeepOutput(t *testing.T) {
	rules := loadRules(t)
	all := make([]string, len(rules.Tiles))
	for i, tile := range rules.Tiles {
		all[i] = tile.Name
	}
	for _, disconnected := range []bool{false, true} {
		for seed := range uint64(constraintSeeds) {
			cfg := procgen.WFCConfig{Width: 20, Height: 14, Rules: rules, AllowDisconnected: disconnected}
			plain, err := procgen.WFC(random.New(seed), cfg)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			cfg.Fixed = map[procgen.Point][]string{{X: 3, Y: 2}: all}
			cfg.Border = all
			pinned, err := procgen.WFC(random.New(seed), cfg)
			if err != nil {
				t.Fatalf("seed %d pinned: %v", seed, err)
			}
			if !plain.Equal(pinned) {
				t.Fatalf("seed %d (AllowDisconnected %v): a pin to every tile changed the level:\nplain\n%s\npinned\n%s", seed, disconnected, plain, pinned)
			}
		}
	}
}

func TestWFCFixedManyTiles(t *testing.T) {
	// 70 tiles spill the bitsets into a second word; each tile may only sit next to itself or its successor.
	rules := &procgen.Rules{Version: 1}
	names := make([]string, 70)
	for i := range names {
		names[i] = "t" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		rules.Tiles = append(rules.Tiles, procgen.TileRule{Name: names[i], Weight: 1, Walkable: true})
	}
	for i, a := range names {
		for _, b := range []string{a, names[(i+1)%len(names)]} {
			rules.Neighbors = append(rules.Neighbors, procgen.Neighbor{Left: a, Right: b}, procgen.Neighbor{Up: a, Down: b})
		}
	}
	// Tiles only climb by one per step right or down, so the pins sit close enough in the order for a path between them, and both name tiles of the second word.
	pins := map[procgen.Point]string{{X: 6, Y: 6}: names[66], {X: 0, Y: 0}: names[64]}
	fixed := map[procgen.Point][]string{}
	for p, name := range pins {
		fixed[p] = []string{name}
	}
	for seed := range uint64(10) {
		g, err := procgen.WFC(random.New(seed), procgen.WFCConfig{Width: 12, Height: 12, Rules: rules, Fixed: fixed})
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for p, name := range pins {
			if got := g.At(p.X, p.Y); got != uint32(rules.Index(name)) {
				t.Fatalf("seed %d: pinned cell %v = %s, want %s", seed, p, names[got], name)
			}
		}
	}
}
