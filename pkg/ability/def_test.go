package ability_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func readSample(t testing.TB) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/hero.abilities.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseSampleAndRoundTripUnchanged(t *testing.T) {
	data := readSample(t)
	set, err := ability.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Abilities) != 4 {
		t.Fatalf("got %d abilities, want 4", len(set.Abilities))
	}
	fb := set.Abilities[0]
	if fb.ID != "fireball" || fb.Action != "cast" || fb.Cooldown != 2*time.Second || fb.CastTime != 500*time.Millisecond {
		t.Fatalf("fireball = %+v", fb)
	}
	if !reflect.DeepEqual(fb.Conditions, []string{"grounded", "!silenced"}) {
		t.Fatalf("fireball conditions = %q", fb.Conditions)
	}
	drain := set.Abilities[2]
	if drain.EffectiveTrigger() != ability.TriggerHold || drain.Costs[1] != (ability.Cost{Resource: "stamina", Amount: 2.5}) {
		t.Fatalf("drain = %+v", drain)
	}
	if set.Abilities[3].MaxChargesOrOne() != 1 || set.Abilities[3].EffectiveTrigger() != ability.TriggerPress {
		t.Fatalf("potion defaults = %+v", set.Abilities[3])
	}

	out, err := ability.Encode(set)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("Encode(Parse(sample)) changed the file:\n--- got\n%s--- want\n%s", out, data)
	}
	again, err := ability.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, set) {
		t.Fatalf("Parse(Encode(set)) = %+v, want %+v", again, set)
	}
}

func TestEncodeIsCanonicalForOtherSpellings(t *testing.T) {
	set, err := ability.Parse([]byte("version: 1\nabilities:\n  - {id: a, cooldown: 1500ms, castTime: 0.25s}\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := ability.Encode(set)
	if err != nil {
		t.Fatal(err)
	}
	want := "version: 1\nabilities:\n  - id: a\n    cooldown: 1.5s\n    castTime: 250ms\n"
	if string(out) != want {
		t.Fatalf("Encode = %q, want %q", out, want)
	}
	if out2, _ := ability.Encode(set); !bytes.Equal(out, out2) {
		t.Fatal("Encode is not deterministic")
	}
}

func TestParseRefusesInvalidSets(t *testing.T) {
	cases := []struct {
		name, doc, want string
	}{
		{"empty", "  \n", "empty"},
		{"version", "version: 3\nabilities: []\n", "unsupported version 3"},
		{"unknown field", "version: 1\nabilities:\n  - id: a\n    colldown: 1s\n", `unknown field "colldown"`},
		{"unknown top field", "version: 1\nabilites: []\n", `unknown field "abilites"`},
		{"duplicate key", "version: 1\nabilities:\n  - id: a\n    id: b\n", "already defined"},
		{"trailing document", "version: 1\nabilities: []\n---\nversion: 1\n", "trailing"},
		{"duplicate id", "version: 1\nabilities:\n  - id: a\n  - id: a\n", `duplicate ability id "a"`},
		{"empty id", "version: 1\nabilities:\n  - name: x\n", "id: is empty"},
		{"bad id", "version: 1\nabilities:\n  - id: 'a b'\n", "use ASCII letters"},
		{"long id", "version: 1\nabilities:\n  - id: " + strings.Repeat("a", 65) + "\n", "more than 64"},
		{"bad action", "version: 1\nabilities:\n  - id: a\n    action: 'x y'\n", "action"},
		{"bad trigger", "version: 1\nabilities:\n  - id: a\n    action: x\n    trigger: tap\n", `trigger "tap"`},
		{"hold without action", "version: 1\nabilities:\n  - id: a\n    trigger: hold\n", "needs an action"},
		{"negative duration", "version: 1\nabilities:\n  - id: a\n    cooldown: -1s\n", "cooldown -1s"},
		{"huge duration", "version: 1\nabilities:\n  - id: a\n    castTime: 25h\n", "castTime 25h0m0s"},
		{"integer duration", "version: 1\nabilities:\n  - id: a\n    cooldown: 2\n", "cannot use !!int"},
		{"charges without recharge", "version: 1\nabilities:\n  - id: a\n    charges: 2\n", "need a recharge"},
		{"negative charges", "version: 1\nabilities:\n  - id: a\n    charges: -1\n", "charges -1"},
		{"too many charges", "version: 1\nabilities:\n  - id: a\n    charges: 100\n    recharge: 1s\n", "charges 100"},
		{"tick without channel", "version: 1\nabilities:\n  - id: a\n    tickInterval: 1s\n", "needs a channelTime"},
		{"tick longer than channel", "version: 1\nabilities:\n  - id: a\n    channelTime: 1s\n    tickInterval: 2s\n", "longer than channelTime"},
		{"zero cost", "version: 1\nabilities:\n  - id: a\n    costs: [{resource: mana, amount: 0}]\n", "finite positive"},
		{"nan cost", "version: 1\nabilities:\n  - id: a\n    costs: [{resource: mana, amount: .nan}]\n", "finite positive"},
		{"duplicate cost", "version: 1\nabilities:\n  - id: a\n    costs: [{resource: mana, amount: 1}, {resource: mana, amount: 2}]\n", "costed twice"},
		{"empty resource", "version: 1\nabilities:\n  - id: a\n    costs: [{amount: 1}]\n", "resource: is empty"},
		{"bad condition", "version: 1\nabilities:\n  - id: a\n    conditions: ['!']\n", `condition "!"`},
		{"duplicate condition", "version: 1\nabilities:\n  - id: a\n    conditions: [x, '!x']\n", "appears twice"},
		{"param nan", "version: 1\nabilities:\n  - id: a\n    params: {power: .nan}\n", "finite number"},
		{"param inf", "version: 2\nabilities:\n  - id: a\n    params: {power: .inf}\n", "finite number"},
		{"param neg inf", "version: 2\nabilities:\n  - id: a\n    params: {power: -.inf}\n", "finite number"},
		{"param string value", "version: 2\nabilities:\n  - id: a\n    params: {power: high}\n", "cannot use !!str"},
		{"param bool value", "version: 2\nabilities:\n  - id: a\n    params: {enabled: true}\n", "cannot use !!bool"},
		{"param list value", "version: 2\nabilities:\n  - id: a\n    params: {ranks: [1, 2]}\n", "cannot use a !!seq"},
		{"param map value", "version: 2\nabilities:\n  - id: a\n    params: {nested: {x: 1}}\n", "cannot use a !!map"},
		{"param empty key", "version: 2\nabilities:\n  - id: a\n    params: {'': 1}\n", "is empty"},
		{"param bad key", "version: 2\nabilities:\n  - id: a\n    params: {'base power': 1}\n", "use ASCII letters"},
		{"param long key", "version: 2\nabilities:\n  - id: a\n    params: {" + strings.Repeat("p", 65) + ": 1}\n", "more than 64"},
		{"param duplicate key", "version: 2\nabilities:\n  - id: a\n    params:\n      power: 1\n      power: 2\n", "already defined"},
		{"unknown sibling beside params", "version: 2\nabilities:\n  - id: a\n    params: {power: 10}\n    bogus: 1\n", `unknown field "bogus"`},
		{"unknown top beside params", "version: 2\nextra: 1\nabilities:\n  - id: a\n    params: {power: 10}\n", `unknown field "extra"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ability.Parse([]byte(tc.doc))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

func TestValidateLimits(t *testing.T) {
	if err := ability.Validate(nil); err == nil {
		t.Fatal("Validate(nil) succeeded")
	}
	set := &ability.Set{Version: 1, Abilities: make([]ability.Def, ability.MaxAbilities+1)}
	if err := ability.Validate(set); err == nil || !strings.Contains(err.Error(), "more than 1024") {
		t.Fatalf("Validate(too many) = %v", err)
	}
	if _, err := ability.Encode(&ability.Set{Version: 0}); err == nil {
		t.Fatal("Encode accepted an invalid set")
	}
	tooManyParams := make(map[string]float64, ability.MaxParams+1)
	for i := range ability.MaxParams + 1 {
		tooManyParams[fmt.Sprintf("p%d", i)] = float64(i)
	}
	paramSet := &ability.Set{
		Version:   2,
		Abilities: []ability.Def{{ID: "a", Params: tooManyParams}},
	}
	if err := ability.Validate(paramSet); err == nil || !strings.Contains(err.Error(), "more than 256") {
		t.Fatalf("Validate(too many params) = %v", err)
	}
}

func TestParamsParseRoundTripAndJSON(t *testing.T) {
	// Works on both version 1 and version 2 sets, normalizes -0.0 and empty maps,
	// sorts keys deterministically on Encode, and preserves values through JSON.
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			src := fmt.Sprintf(`version: %d
abilities:
  - id: fireball
    cooldown: 2s
    params:
      threat_mult: 1.5
      basePower: 40
      scaling.int: 1.25
      armor-delta: -5.5
      zero: -0.0
  - id: empty-params
    params: {}
  - id: no-params
`, version)
			set, err := ability.Parse([]byte(src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			fb := &set.Abilities[0]
			wantParams := map[string]float64{
				"armor-delta": -5.5,
				"basePower":   40,
				"scaling.int": 1.25,
				"threat_mult": 1.5,
				"zero":        0,
			}
			if !reflect.DeepEqual(fb.Params, wantParams) {
				t.Fatalf("fireball Params = %#v, want %#v", fb.Params, wantParams)
			}
			if math.Signbit(fb.Params["zero"]) {
				t.Fatal("Parse kept negative zero in Params")
			}
			if v, ok := fb.Param("basePower"); !ok || v != 40 {
				t.Fatalf("Param(basePower) = (%v, %v), want (40, true)", v, ok)
			}
			if v, ok := fb.Param("zero"); !ok || v != 0 {
				t.Fatalf("Param(zero) = (%v, %v), want (0, true)", v, ok)
			}
			if _, ok := fb.Param("missing"); ok {
				t.Fatal("Param(missing) returned ok=true")
			}
			var nilDef *ability.Def
			if _, ok := nilDef.Param("basePower"); ok {
				t.Fatal("nil Def.Param returned ok=true")
			}
			if set.Abilities[1].Params != nil {
				t.Fatalf("empty params = %#v, want nil", set.Abilities[1].Params)
			}
			if set.Abilities[2].Params != nil {
				t.Fatalf("omitted params = %#v, want nil", set.Abilities[2].Params)
			}

			// Canonical YAML output sorts param keys alphabetically and omits empty maps.
			out, err := ability.Encode(set)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			wantYAML := fmt.Sprintf(`version: %d
abilities:
  - id: fireball
    cooldown: 2s
    params:
      armor-delta: -5.5
      basePower: 40
      scaling.int: 1.25
      threat_mult: 1.5
      zero: 0
  - id: empty-params
  - id: no-params
`, version)
			if string(out) != wantYAML {
				t.Fatalf("Encode mismatch:\n--- got\n%s--- want\n%s", out, wantYAML)
			}
			again, err := ability.Parse(out)
			if err != nil {
				t.Fatalf("re-Parse: %v", err)
			}
			if !reflect.DeepEqual(again, set) {
				t.Fatalf("YAML round-trip mismatch: got %+v, want %+v", again, set)
			}

			// JSON round-trip preserves Params and omits empty Params.
			jsonBytes, err := json.Marshal(set)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			if !strings.Contains(string(jsonBytes), `"params":{`) {
				t.Fatalf("JSON missing params field: %s", jsonBytes)
			}
			var fromJSON ability.Set
			if err := json.Unmarshal(jsonBytes, &fromJSON); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			if !reflect.DeepEqual(&fromJSON, set) {
				t.Fatalf("JSON round-trip mismatch:\n got: %+v\nwant: %+v", &fromJSON, set)
			}
		})
	}

	// Encoding in-memory negative zero cleans output without mutating caller map.
	inMem := &ability.Set{
		Version: 2,
		Abilities: []ability.Def{{
			ID:     "a",
			Params: map[string]float64{"z": math.Copysign(0, -1)},
		}},
	}
	encoded, err := ability.Encode(inMem)
	if err != nil {
		t.Fatalf("Encode(-0.0): %v", err)
	}
	if strings.Contains(string(encoded), "-0") {
		t.Fatalf("Encode wrote negative zero:\n%s", encoded)
	}
	if !math.Signbit(inMem.Abilities[0].Params["z"]) {
		t.Fatal("Encode mutated caller's Params map")
	}
}

func TestDefAndSetClone(t *testing.T) {
	var nilSet *ability.Set
	if nilSet.Clone() != nil {
		t.Fatal("nil Set.Clone() != nil")
	}

	orig := &ability.Set{
		Version: 2,
		Abilities: []ability.Def{
			{
				ID:        "fireball",
				Name:      "Fireball",
				Action:    "cast",
				Costs:     []ability.Cost{{Resource: "mana", Amount: 20}},
				Cooldown:  2 * time.Second,
				Tags:      []string{"ability.spell", "ability.fire"},
				Requires:  &tags.QueryDoc{All: []tags.QueryTerm{tags.TagTerm("status.grounded")}},
				BlockedBy: &tags.QueryDoc{Any: []tags.QueryTerm{tags.TagTerm("status.stun")}},
				Cancels:   &tags.QueryDoc{Any: []tags.QueryTerm{tags.TagTerm("ability.channel")}},
				Effects:   []ability.EffectRef{{Effect: "burn", To: ability.TargetOther}},
				Cues:      []string{"cue.hit.fire"},
				Params:    map[string]float64{"basePower": 40, "scaling": 1.25},
			},
			{
				ID:     "empty",
				Params: map[string]float64{},
			},
		},
	}

	cp := orig.Clone()
	if !reflect.DeepEqual(cp.Abilities[0], orig.Abilities[0]) {
		t.Fatalf("cloned Def mismatch:\n got: %+v\nwant: %+v", cp.Abilities[0], orig.Abilities[0])
	}
	if cp.Abilities[1].Params != nil {
		t.Fatalf("cloned empty Params = %#v, want nil", cp.Abilities[1].Params)
	}

	// Mutate every reference field on the clone and verify orig is untouched.
	cd := &cp.Abilities[0]
	cd.Costs[0].Amount = 999
	cd.Tags[0] = "changed"
	cd.Requires.All[0].Tag = "changed"
	cd.BlockedBy.Any[0].Tag = "changed"
	cd.Cancels.Any[0].Tag = "changed"
	cd.Effects[0].Effect = "changed"
	cd.Cues[0] = "changed"
	cd.Params["basePower"] = 999
	cd.Params["extra"] = 123

	od := &orig.Abilities[0]
	if od.Costs[0].Amount != 20 || od.Tags[0] != "ability.spell" ||
		od.Requires.All[0].Tag != "status.grounded" ||
		od.BlockedBy.Any[0].Tag != "status.stun" ||
		od.Cancels.Any[0].Tag != "ability.channel" ||
		od.Effects[0].Effect != "burn" || od.Cues[0] != "cue.hit.fire" {
		t.Fatalf("mutating clone affected original non-param fields: %+v", od)
	}
	if od.Params["basePower"] != 40 || len(od.Params) != 2 {
		t.Fatalf("mutating clone affected original Params: %#v", od.Params)
	}
}

func TestCasterParamsIsolationAndLookup(t *testing.T) {
	set, err := ability.Parse([]byte(`version: 2
abilities:
  - id: fireball
    cooldown: 1s
    params:
      basePower: 40
      scaling: 1.5
  - id: dash
`))
	if err != nil {
		t.Fatal(err)
	}
	c, err := ability.NewCaster(set, 60)
	if err != nil {
		t.Fatal(err)
	}

	// Mutating set after NewCaster must not affect the caster.
	set.Abilities[0].Params["basePower"] = 999
	set.Abilities[0].Params["injected"] = 1

	if v, ok := c.Param("fireball", "basePower"); !ok || v != 40 {
		t.Fatalf("Caster.Param(fireball, basePower) = (%v, %v), want (40, true)", v, ok)
	}
	if _, ok := c.Param("fireball", "injected"); ok {
		t.Fatal("Caster saw param injected into set after NewCaster")
	}
	if _, ok := c.Param("dash", "basePower"); ok {
		t.Fatal("Caster.Param on ability without params returned ok=true")
	}
	if _, ok := c.Param("missing", "basePower"); ok {
		t.Fatal("Caster.Param on unknown ability returned ok=true")
	}

	got := c.Params("fireball")
	want := map[string]float64{"basePower": 40, "scaling": 1.5}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Caster.Params(fireball) = %#v, want %#v", got, want)
	}
	// Mutating the returned map must not affect subsequent reads.
	got["basePower"] = 0
	if v, ok := c.Param("fireball", "basePower"); !ok || v != 40 {
		t.Fatalf("mutating Caster.Params affected caster: got (%v, %v)", v, ok)
	}
	if c.Params("dash") != nil || c.Params("missing") != nil {
		t.Fatal("Caster.Params should return nil for abilities without params or unknown IDs")
	}
	var nilCaster *ability.Caster
	if _, ok := nilCaster.Param("fireball", "basePower"); ok || nilCaster.Params("fireball") != nil {
		t.Fatal("nil Caster Param/Params should return zero/nil")
	}

	// Verify Update still allocates 0 bytes when abilities declare params.
	allocs := testing.AllocsPerRun(200, func() {
		c.Update(nil)
	})
	if allocs != 0 {
		t.Fatalf("Caster.Update allocated %v times per step with params, want 0", allocs)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(readSample(f))
	f.Add([]byte("version: 1\nabilities: []\n"))
	f.Add([]byte("version: 1\nabilities:\n  - {id: a, charges: 99, recharge: 24h, channelTime: 1ns, tickInterval: 1ns}\n"))
	f.Add([]byte("version: 1\nabilities:\n  - id: a\n    costs: [{resource: r, amount: 1e308}]\n"))
	f.Add([]byte("version: 2\nabilities:\n  - id: a\n    params: {basePower: 40, scaling.int: 1.25, zero: -0.0}\n"))
	f.Add([]byte("a: &a [*a]"))
	f.Add([]byte("null"))
	f.Fuzz(func(t *testing.T, data []byte) {
		set, err := ability.Parse(data)
		if err != nil {
			return
		}
		out, err := ability.Encode(set)
		if err != nil {
			t.Fatalf("Encode of a parsed set failed: %v", err)
		}
		again, err := ability.Parse(out)
		if err != nil {
			t.Fatalf("Parse of encoded set failed: %v\n%s", err, out)
		}
		if !reflect.DeepEqual(again, set) {
			t.Fatalf("round trip changed the set:\n%+v\n%+v", set, again)
		}
		out2, err := ability.Encode(again)
		if err != nil || !bytes.Equal(out, out2) {
			t.Fatalf("second encode differs (%v):\n%s\n%s", err, out, out2)
		}
		if _, err := ability.NewCaster(set, 0); err != nil {
			t.Fatalf("NewCaster refused a valid set: %v", err)
		}
	})
}
