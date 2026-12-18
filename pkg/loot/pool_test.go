package loot_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
)

const canonicalPoolDoc = `version: 1
name: upgrades
levelName: wave
rarityCurve:
  - at: 1
    weights:
      common: 75
      rare: 25
  - at: 5
    weights:
      common: 50
      epic: 15
      rare: 35
options:
  - id: whip
    weight: 40
    rarity: common
    maxRank: 5
  - id: hollow-heart
    weight: 30
    rarity: common
    maxRank: 1
  - id: garlic
    weight: 30
    rarity: rare
    maxRank: 5
    excludes:
      - bible
  - id: bible
    weight: 30
    rarity: rare
    maxRank: 5
    excludes:
      - garlic
  - id: bloody-tear
    weight: 20
    rarity: epic
    maxRank: 1
    copies: 1
    requires:
      - id: whip
        rank: 5
      - id: hollow-heart
        rank: 1
`

func TestEncodePoolIsCanonicalAndRoundTrips(t *testing.T) {
	pool, err := loot.ParsePool([]byte(canonicalPoolDoc))
	if err != nil {
		t.Fatal(err)
	}
	want := &loot.Pool{
		Version:   1,
		Name:      "upgrades",
		LevelName: "wave",
		RarityCurve: []loot.RarityStep{
			{At: 1, Weights: map[string]float64{"common": 75, "rare": 25}},
			{At: 5, Weights: map[string]float64{"common": 50, "epic": 15, "rare": 35}},
		},
		Options: []loot.Option{
			{ID: "whip", Weight: 40, Rarity: "common", MaxRank: 5},
			{ID: "hollow-heart", Weight: 30, Rarity: "common", MaxRank: 1},
			{ID: "garlic", Weight: 30, Rarity: "rare", MaxRank: 5, Excludes: []string{"bible"}},
			{ID: "bible", Weight: 30, Rarity: "rare", MaxRank: 5, Excludes: []string{"garlic"}},
			{
				ID:      "bloody-tear",
				Weight:  20,
				Rarity:  "epic",
				MaxRank: 1,
				Copies:  1,
				Requires: []loot.Requirement{
					{ID: "whip", Rank: 5},
					{ID: "hollow-heart", Rank: 1},
				},
			},
		},
	}
	if !reflect.DeepEqual(pool, want) {
		t.Fatalf("ParsePool = %#v\nwant %#v", pool, want)
	}
	out, err := loot.EncodePool(pool)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != canonicalPoolDoc {
		t.Fatalf("EncodePool changed canonical text:\n%s", out)
	}
	again, err := loot.ParsePool(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, pool) {
		t.Fatal("round trip changed the pool")
	}
}

func TestPoolEmptyListsRoundTrip(t *testing.T) {
	const src = "version: 1\nrarityCurve: []\noptions:\n  - id: a\n    weight: 1\n    requires: []\n    excludes: []\n"
	pool, err := loot.ParsePool([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := loot.EncodePool(pool)
	if err != nil {
		t.Fatal(err)
	}
	again, err := loot.ParsePool(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pool, again) {
		t.Fatalf("ParsePool(EncodePool(pool)) = %#v\nwant %#v", again, pool)
	}
}

func TestParsePoolRejects(t *testing.T) {
	const head = "version: 1\noptions:\n"
	cases := []struct {
		name, src, want string
	}{
		{"empty", "  \n", "empty pool document"},
		{"version", "version: 2\noptions:\n  - id: a\n    weight: 1\n", "unsupported pool version 2"},
		{"missing version", "options:\n  - id: a\n    weight: 1\n", "unsupported pool version 0"},
		{"no options", "version: 1\noptions: []\n", "at least one option"},
		{"unknown top field", "version: 1\nbonus: true\noptions:\n  - id: a\n    weight: 1\n", `unknown field "bonus"`},
		{"unknown option field", head + "  - id: a\n    weight: 1\n    tier: 2\n", `unknown field "tier"`},
		{"unknown requirement field", head + "  - id: a\n    weight: 1\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 1\n        extra: 1\n", `unknown field "extra"`},
		{"trailing document", head + "  - id: a\n    weight: 1\n---\nversion: 1\n", "trailing YAML document"},
		{"duplicate key", head + "  - id: a\n    id: b\n    weight: 1\n", "already defined"},
		{"padded name", "version: 1\nname: ' shop '\noptions:\n  - id: a\n    weight: 1\n", "surrounding spaces"},
		{"padded levelName", "version: 1\nlevelName: ' wave'\noptions:\n  - id: a\n    weight: 1\n", "surrounding spaces"},
		{"blank id", head + "  - id: ''\n    weight: 1\n", "must be non-empty"},
		{"padded id", head + "  - id: ' a'\n    weight: 1\n", "surrounding spaces"},
		{"duplicate id", head + "  - id: a\n    weight: 1\n  - id: a\n    weight: 2\n", "duplicate option id"},
		{"zero weight", head + "  - id: a\n", "weight 0"},
		{"negative weight", head + "  - id: a\n    weight: -1\n", "weight -1"},
		{"nan weight", head + "  - id: a\n    weight: .nan\n", "weight NaN"},
		{"inf weight", head + "  - id: a\n    weight: .inf\n", "weight +Inf"},
		{"negative maxRank", head + "  - id: a\n    weight: 1\n    maxRank: -1\n", "maxRank -1"},
		{"negative copies", head + "  - id: a\n    weight: 1\n    copies: -2\n", "copies -2"},
		{"padded rarity", head + "  - id: a\n    weight: 1\n    rarity: ' rare'\n", "surrounding spaces"},
		{"curve negative at", "version: 1\nrarityCurve:\n  - at: -1\n    weights:\n      common: 1\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", "at -1 must be >= 0"},
		{"curve unsorted at", "version: 1\nrarityCurve:\n  - at: 3\n    weights:\n      common: 1\n  - at: 3\n    weights:\n      common: 2\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", "must be greater than previous"},
		{"curve empty weights", "version: 1\nrarityCurve:\n  - at: 1\n    weights: {}\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", "weights must not be empty"},
		{"curve all zero weights", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: 0\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", "at least one rarity weight must be positive"},
		{"curve negative weight", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: -1\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", `rarity "common" weight -1`},
		{"curve nan weight", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: .nan\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", `rarity "common" weight NaN`},
		{"curve inf weight", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: .inf\noptions:\n  - id: a\n    weight: 1\n    rarity: common\n", `rarity "common" weight +Inf`},
		{"curve missing option rarity", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: 1\noptions:\n  - id: a\n    weight: 1\n", "rarity is required"},
		{"curve unknown option rarity", "version: 1\nrarityCurve:\n  - at: 1\n    weights:\n      common: 1\noptions:\n  - id: a\n    weight: 1\n    rarity: rare\n", `unknown rarity "rare"`},
		{"requires self", head + "  - id: a\n    weight: 1\n    requires:\n      - id: a\n        rank: 1\n", "cannot require itself"},
		{"requires unknown", head + "  - id: a\n    weight: 1\n    requires:\n      - id: missing\n        rank: 1\n", `unknown option "missing"`},
		{"requires duplicate", head + "  - id: a\n    weight: 1\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 1\n      - id: a\n        rank: 2\n", `duplicate requirement "a"`},
		{"requires zero rank", head + "  - id: a\n    weight: 1\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 0\n", "rank 0 must be in"},
		{"requires exceeds maxRank", head + "  - id: a\n    weight: 1\n    maxRank: 2\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 3\n", `exceeds "a" maxRank 2`},
		{"requires cycle", head + "  - id: a\n    weight: 1\n    requires:\n      - id: b\n        rank: 1\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 1\n", "requirement cycle"},
		{"excludes self", head + "  - id: a\n    weight: 1\n    excludes:\n      - a\n", "cannot exclude itself"},
		{"excludes unknown", head + "  - id: a\n    weight: 1\n    excludes:\n      - missing\n", `unknown option "missing"`},
		{"excludes duplicate", head + "  - id: a\n    weight: 1\n  - id: b\n    weight: 1\n    excludes:\n      - a\n      - a\n", `duplicate exclusion "a"`},
		{"requires and excludes same", head + "  - id: a\n    weight: 1\n  - id: b\n    weight: 1\n    requires:\n      - id: a\n        rank: 1\n    excludes:\n      - a\n", `option "a" is also in requires`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loot.ParsePool([]byte(tc.src))
			if err == nil {
				t.Fatalf("ParsePool accepted:\n%s", tc.src)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func TestEncodePoolValidates(t *testing.T) {
	if _, err := loot.EncodePool(nil); err == nil {
		t.Fatal("EncodePool(nil) succeeded")
	}
	if _, err := loot.EncodePool(&loot.Pool{Version: 1, Options: []loot.Option{{ID: "a"}}}); err == nil {
		t.Fatal("EncodePool accepted zero weight")
	}
	tooMany := &loot.Pool{Version: 1, Options: make([]loot.Option, loot.MaxPoolOptions+1)}
	for i := range tooMany.Options {
		tooMany.Options[i] = loot.Option{ID: fmt.Sprintf("o%d", i), Weight: 1}
	}
	if err := loot.ValidatePool(tooMany); err == nil {
		t.Fatal("ValidatePool accepted more than MaxPoolOptions")
	}
}
