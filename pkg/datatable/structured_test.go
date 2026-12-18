package datatable_test

import (
	"bytes"
	"encoding"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

type questReward struct {
	Item  string `table:"item" schema:"required,minLength=1"`
	Count int    `table:"count" schema:"minimum=1"`
}

type questRow struct {
	ID      string         `table:"id,key"`
	Rewards []questReward  `table:"rewards"`
	Stats   map[string]int `table:"stats"`
}

const canonicalQuestsYAML = datatable.SchemaComment + `
version: 1
rows:
  - id: wolves
    rewards:
      - {item: gold, count: 50}
      - {item: pelt, count: 2}
    stats: {attack: 3, hp: 40}
`

func TestStructuredYAMLCanonicalRoundTrip(t *testing.T) {
	want := []questRow{
		{
			ID: "wolves",
			Rewards: []questReward{
				{Item: "gold", Count: 50},
				{Item: "pelt", Count: 2},
			},
			Stats: map[string]int{
				"hp":     40,
				"attack": 3,
			},
		},
	}

	got, err := datatable.MarshalYAML(want)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	if string(got) != canonicalQuestsYAML {
		t.Fatalf("MarshalYAML =\n%s\nwant\n%s", got, canonicalQuestsYAML)
	}

	loaded, err := datatable.LoadYAML[questRow]("quests.yaml", got)
	if err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}
	if !reflect.DeepEqual(loaded, want) {
		t.Fatalf("LoadYAML =\n%#v\nwant\n%#v", loaded, want)
	}

	// Deterministic across repeated saves (map keys stay sorted).
	for range 8 {
		again, err := datatable.MarshalYAML(loaded)
		if err != nil {
			t.Fatalf("MarshalYAML repeat: %v", err)
		}
		if !bytes.Equal(again, got) {
			t.Fatalf("MarshalYAML not deterministic:\ngot:\n%s\nwant:\n%s", again, got)
		}
	}
}

type statKey struct {
	Group string
	Name  string
}

func (k statKey) MarshalText() ([]byte, error) {
	if k.Group == "" || k.Name == "" {
		return nil, errors.New("stat key requires group and name")
	}
	return []byte(k.Group + "." + k.Name), nil
}

func (k *statKey) UnmarshalText(text []byte) error {
	g, n, ok := strings.Cut(string(text), ".")
	if !ok || g == "" || n == "" {
		return errors.New("stat key must be group.name")
	}
	k.Group, k.Name = g, n
	return nil
}

func TestStructuredNestedStructsMapsBlockStyleAndTextMarshalerKeys(t *testing.T) {
	type originMeta struct {
		Zone string `table:"zone"`
	}
	type bossSpec struct {
		originMeta
		Name        string `table:"name"`
		Description string `table:"description"`
	}
	type encounterRow struct {
		ID     string    `table:"id"`
		Boss   *bossSpec `table:"boss"`
		Inline struct {
			Rank  int    `table:"rank"`
			Title string `table:"title"`
		} `table:"inline"`
		Modifiers map[statKey]float64      `table:"modifiers"`
		EmptyMap  map[string]int           `table:"empty_map"`
		EmptyList []questReward            `table:"empty_list"`
		Groups    map[string][]questReward `table:"groups"`
	}

	rows := []encounterRow{
		{
			ID: "citadel",
			Boss: &bossSpec{
				originMeta:  originMeta{Zone: "north_keep"},
				Name:        "Iron Warden",
				Description: "Guards the inner gate with heavy armor and a sweeping halberd",
			},
			Inline: struct {
				Rank  int    `table:"rank"`
				Title string `table:"title"`
			}{Rank: 5, Title: "Elite"},
			Modifiers: map[statKey]float64{
				{Group: "def", Name: "armor"}: 1.5,
				{Group: "atk", Name: "crit"}:  0.25,
			},
			Groups: map[string][]questReward{
				"bonus": {{Item: "gem", Count: 1}},
				"base":  {{Item: "gold", Count: 100}},
			},
		},
		{
			ID: "empty_case",
		},
	}

	data, err := datatable.MarshalYAML(rows)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	s := string(data)
	// Long boss struct must be written in block style; compact inline struct in flow style.
	if !strings.Contains(s, "    boss:\n      zone: north_keep\n      name: Iron Warden\n") {
		t.Fatalf("expected long nested struct in block style:\n%s", s)
	}
	if !strings.Contains(s, "    inline: {rank: 5, title: Elite}\n") {
		t.Fatalf("expected compact inline struct in flow style:\n%s", s)
	}
	// TextMarshaler keys sorted: atk.crit before def.armor.
	if !strings.Contains(s, "    modifiers: {atk.crit: 0.25, def.armor: 1.5}\n") {
		t.Fatalf("expected sorted TextMarshaler map keys:\n%s", s)
	}
	// Empty map and nil list written deterministically as {} and [].
	if !strings.Contains(s, "    empty_map: {}\n") || !strings.Contains(s, "    empty_list: []\n") {
		t.Fatalf("expected empty map {} and empty list []:\n%s", s)
	}
	// Nil pointer struct written as null.
	if !strings.Contains(s, "    boss: null\n") {
		t.Fatalf("expected nil struct pointer as null:\n%s", s)
	}

	loaded, err := datatable.LoadYAML[encounterRow]("encounters.yaml", data)
	if err != nil {
		t.Fatalf("LoadYAML: %v\n%s", err, data)
	}
	again, err := datatable.MarshalYAML(loaded)
	if err != nil {
		t.Fatalf("MarshalYAML again: %v", err)
	}
	if !bytes.Equal(again, data) {
		t.Fatalf("round-trip changed bytes:\nfirst:\n%s\nsecond:\n%s", data, again)
	}
}

func TestStructuredYAMLErrorPathsAndConstraints(t *testing.T) {
	cases := []struct {
		name         string
		yaml         string
		wantRow      int
		wantField    string
		wantLoadPath string
		wantLine     int
		wantIs       error
		wantSubstr   string
	}{
		{
			name:    "unknown field in list of structs",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, count: 50}\n      - {item: pelt, bogus: 2}\n",
			wantRow: 1, wantField: "rewards[1].bogus", wantLoadPath: "rows[0].rewards[1].bogus", wantLine: 6,
			wantIs: datatable.ErrUnknownField,
		},
		{
			name:    "duplicate field by case in nested struct",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, count: 50, Count: 10}\n",
			wantRow: 1, wantField: "rewards[0].Count", wantLoadPath: "rows[0].rewards[0].Count", wantLine: 5,
			wantIs: datatable.ErrDuplicateField,
		},
		{
			name:    "type mismatch in list of structs",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, count: 50}\n      - {item: pelt, count: lots}\n",
			wantRow: 1, wantField: "rewards[1].count", wantLoadPath: "rows[0].rewards[1].count", wantLine: 6,
			wantSubstr: "invalid int",
		},
		{
			name:    "nested struct minimum constraint",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, count: 0}\n",
			wantRow: 1, wantField: "rewards[0].count", wantLoadPath: "rows[0].rewards[0].count", wantLine: 5,
			wantIs: datatable.ErrConstraint,
		},
		{
			name:    "nested struct required constraint",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {count: 5}\n",
			wantRow: 1, wantField: "rewards[0].item", wantLoadPath: "rows[0].rewards[0].item", wantLine: 5,
			wantIs: datatable.ErrConstraint,
		},
		{
			name:    "duplicate key in map",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    stats:\n      hp: 40\n      hp: 50\n",
			wantRow: 1, wantField: "stats.hp", wantLoadPath: "rows[0].stats.hp", wantLine: 6,
			wantIs: datatable.ErrDuplicateField,
		},
		{
			name:    "type mismatch in map value",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    stats: {attack: 3, hp: strong}\n",
			wantRow: 1, wantField: "stats.hp", wantLoadPath: "rows[0].stats.hp", wantLine: 4,
			wantSubstr: "invalid int",
		},
		{
			name:    "merge key in nested struct",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards:\n      - &r {item: gold, count: 1}\n      - {<<: *r, count: 2}\n",
			wantRow: 1, wantField: "rewards[1].<<", wantLoadPath: "rows[0].rewards[1].<<", wantLine: 6,
			wantSubstr: "merge keys",
		},
		{
			name:    "scalar given for list of structs",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    rewards: gold;pelt\n",
			wantRow: 1, wantField: "rewards", wantLoadPath: "rows[0].rewards", wantLine: 4,
			wantSubstr: "expected sequence",
		},
		{
			name:    "scalar given for map",
			yaml:    "version: 1\nrows:\n  - id: wolves\n    stats: hp=40\n",
			wantRow: 1, wantField: "stats", wantLoadPath: "rows[0].stats", wantLine: 4,
			wantSubstr: "expected mapping",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := datatable.LoadYAML[questRow]("quests.yaml", []byte(tc.yaml))
			if err == nil {
				t.Fatalf("LoadYAML succeeded, want error")
			}
			var ce *datatable.CellError
			if !errors.As(err, &ce) {
				t.Fatalf("error = %T (%v), want *CellError", err, err)
			}
			if ce.Row != tc.wantRow || ce.Field != tc.wantField {
				t.Fatalf("CellError = row %d field %q, want row %d field %q (full: %v)", ce.Row, ce.Field, tc.wantRow, tc.wantField, err)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("error = %v, want errors.Is %v", err, tc.wantIs)
			}
			if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T", err)
			}
			if le.Line != tc.wantLine {
				t.Fatalf("loaderr.Line = %d, want %d (err: %v)", le.Line, tc.wantLine, err)
			}
			if le.Field != tc.wantLoadPath {
				t.Fatalf("loaderr.Field = %q, want %q", le.Field, tc.wantLoadPath)
			}
		})
	}
}

func TestStructuredAdversarialGuards(t *testing.T) {
	t.Run("recursive Go struct type terminates in RowTypeFor and enforces YAML depth limit", func(t *testing.T) {
		type treeNode struct {
			Name string    `table:"name"`
			Next *treeNode `table:"next"`
		}
		if _, err := datatable.RowTypeFor[treeNode](); err != nil {
			t.Fatalf("RowTypeFor[treeNode]: %v", err)
		}
		// Build a 40-level deep YAML mapping exceeding maxYAMLDepth (32).
		var sb strings.Builder
		sb.WriteString("version: 1\nrows:\n  - name: root\n")
		for i := range 40 {
			sb.WriteString(strings.Repeat("  ", i+2))
			sb.WriteString("next:\n")
		}
		sb.WriteString(strings.Repeat("  ", 42))
		sb.WriteString("name: leaf\n")

		if _, err := datatable.LoadYAML[treeNode]("deep.yaml", []byte(sb.String())); err == nil || !strings.Contains(err.Error(), "nesting limit") {
			t.Fatalf("LoadYAML(deep) = %v, want nesting limit error", err)
		}
		if _, err := datatable.ParseDocument("deep.yaml", []byte(sb.String())); err == nil || !strings.Contains(err.Error(), "nesting limit") {
			t.Fatalf("ParseDocument(deep) = %v, want nesting limit error", err)
		}
		// Cyclic YAML alias.
		cyclic := "version: 1\nrows:\n  - &n\n    name: loop\n    next: *n\n"
		if _, err := datatable.LoadYAML[treeNode]("cyclic.yaml", []byte(cyclic)); err == nil || !strings.Contains(err.Error(), "nesting limit") {
			t.Fatalf("LoadYAML(cyclic) = %v, want nesting limit error", err)
		}
	})

	t.Run("NaN and Inf rejected in nested YAML load and marshal with nested path", func(t *testing.T) {
		type drop struct {
			Item   string  `table:"item"`
			Weight float64 `table:"weight"`
		}
		type lootRow struct {
			ID    string `table:"id"`
			Drops []drop `table:"drops"`
		}
		rows := []lootRow{
			{ID: "a", Drops: []drop{{Item: "gold", Weight: 1.0}, {Item: "gem", Weight: math.NaN()}}},
		}
		_, err := datatable.MarshalYAML(rows)
		var ce *datatable.CellError
		if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != "drops[1].weight" {
			t.Fatalf("MarshalYAML(nested NaN) = %v, want CellError at row 1 field drops[1].weight", err)
		}
		if _, err := datatable.LoadYAML[lootRow]("loot.yaml", []byte("version: 1\nrows:\n  - id: a\n    drops:\n      - {item: gold, weight: .inf}\n")); !errors.As(err, &ce) || ce.Field != "drops[0].weight" {
			t.Fatalf("LoadYAML(nested .inf) = %v, want CellError at drops[0].weight", err)
		}
		if _, err := datatable.ParseDocument("loot.yaml", []byte("version: 1\nrows:\n  - id: a\n    drops:\n      - {item: gold, weight: .nan}\n")); !errors.As(err, &ce) || ce.Field != "drops[0].weight" {
			t.Fatalf("ParseDocument(nested .nan) = %v, want CellError at drops[0].weight", err)
		}
	})

	t.Run("negative zero normalized inside nested structs and maps", func(t *testing.T) {
		type vecRow struct {
			ID     string `table:"id"`
			Offset struct {
				X float64 `table:"x"`
			} `table:"offset"`
			Weights map[string]float64 `table:"weights"`
		}
		negZero := math.Copysign(0, -1)
		in := []vecRow{{ID: "a", Weights: map[string]float64{"k": negZero}}}
		in[0].Offset.X = negZero
		data, err := datatable.MarshalYAML(in)
		if err != nil {
			t.Fatalf("MarshalYAML: %v", err)
		}
		if strings.Contains(string(data), "-0") {
			t.Fatalf("MarshalYAML emitted -0:\n%s", data)
		}
		loaded, err := datatable.LoadYAML[vecRow]("vec.yaml", []byte("version: 1\nrows:\n  - id: a\n    offset: {x: -0.0}\n    weights: {k: -0.0}\n"))
		if err != nil {
			t.Fatalf("LoadYAML: %v", err)
		}
		if math.Signbit(loaded[0].Offset.X) || math.Signbit(loaded[0].Weights["k"]) {
			t.Fatalf("LoadYAML preserved -0.0: %+v", loaded[0])
		}
	})

	t.Run("nested struct primary key and shadowed column refused", func(t *testing.T) {
		type badKeyInner struct {
			ID string `table:"id,key"`
		}
		type badKeyOuter struct {
			ID    string      `table:"id,key"`
			Inner badKeyInner `table:"inner"`
		}
		if _, err := datatable.LoadYAML[badKeyOuter]("t.yaml", []byte("version: 1\nrows: []\n")); err == nil || !strings.Contains(err.Error(), "primary key") {
			t.Fatalf("LoadYAML(nested key) = %v, want primary key error", err)
		}
		if _, err := datatable.RowTypeFor[badKeyOuter](); err == nil {
			t.Fatal("RowTypeFor(nested key) succeeded, want error")
		}

		type badShadowInner struct {
			A int `table:"x"`
			B int `table:"x"`
		}
		type badShadowOuter struct {
			ID    string         `table:"id"`
			Inner badShadowInner `table:"inner"`
		}
		if _, err := datatable.MarshalYAML([]badShadowOuter{{ID: "a"}}); err == nil || !strings.Contains(err.Error(), `column "x"`) {
			t.Fatalf("MarshalYAML(nested shadow) = %v, want shadowed column error", err)
		}
	})
}

func TestCSVRefusesNestedFieldsPointingToYAML(t *testing.T) {
	type inner struct {
		A int `table:"a"`
	}
	type rowWithStruct struct {
		ID    string `table:"id"`
		Inner inner  `table:"inner"`
	}
	cases := []struct {
		name string
		run  func() error
	}{
		{
			name: "slice of structs non-empty",
			run: func() error {
				_, err := datatable.LoadCSV[questRow]("quests.csv", []byte("id,rewards\nwolves,gold:50\n"))
				return err
			},
		},
		{
			name: "slice of structs empty cell",
			run: func() error {
				_, err := datatable.LoadCSV[questRow]("quests.csv", []byte("id,rewards\nwolves,\n"))
				return err
			},
		},
		{
			name: "map column",
			run: func() error {
				_, err := datatable.LoadCSV[questRow]("quests.csv", []byte("id,stats\nwolves,attack:3\n"))
				return err
			},
		},
		{
			name: "nested struct column",
			run: func() error {
				_, err := datatable.LoadCSV[rowWithStruct]("s.csv", []byte("id,inner\na,1\n"))
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			if err == nil {
				t.Fatal("LoadCSV accepted nested field, want error")
			}
			if !strings.Contains(err.Error(), "YAML") {
				t.Fatalf("error = %q, want message pointing to YAML", err.Error())
			}
			le, ok := loaderr.As(err)
			if !ok || !strings.Contains(le.Fix, "YAML") {
				t.Fatalf("expected *loaderr.Error with YAML fix, got %v", err)
			}
		})
	}
}

func TestJSONReadsNestedObjectsAndReportsNestedPaths(t *testing.T) {
	src := `[
  {
    "id": "wolves",
    "rewards": [
      {"item": "gold", "count": 50},
      {"item": "pelt", "count": 2}
    ],
    "stats": {"attack": 3, "hp": 40}
  }
]`
	rows, err := datatable.LoadJSON[questRow]("quests.json", []byte(src))
	if err != nil {
		t.Fatalf("LoadJSON: %v", err)
	}
	if len(rows) != 1 || len(rows[0].Rewards) != 2 || rows[0].Rewards[1].Item != "pelt" || rows[0].Stats["hp"] != 40 {
		t.Fatalf("LoadJSON = %+v", rows)
	}

	// Bad nested value in JSON reports exact nested path and line.
	bad := "[\n  {\n    \"id\": \"wolves\",\n    \"rewards\": [\n      {\"item\": \"gold\", \"count\": 50},\n      {\"item\": \"pelt\", \"count\": \"bad\"}\n    ]\n  }\n]\n"
	_, err = datatable.LoadJSON[questRow]("quests.json", []byte(bad))
	var ce *datatable.CellError
	if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != "rewards[1].count" {
		t.Fatalf("LoadJSON bad nested = %v, want CellError at row 1 field rewards[1].count", err)
	}
	if le, ok := loaderr.As(err); !ok || le.Line != 6 {
		t.Fatalf("LoadJSON loaderr = %v, want line 6", err)
	}

	// Nested constraint violation in JSON.
	badMin := `[{"id":"wolves","rewards":[{"item":"gold","count":0}]}]`
	if _, err := datatable.LoadJSON[questRow]("quests.json", []byte(badMin)); !errors.Is(err, datatable.ErrConstraint) || !errors.As(err, &ce) || ce.Field != "rewards[0].count" {
		t.Fatalf("LoadJSON nested constraint = %v, want ErrConstraint at rewards[0].count", err)
	}
}

func TestDocumentKindMapRoundTripSingleLineEditAndRowType(t *testing.T) {
	const src = "# Quest table\nversion: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, count: 50}\n      - {item: pelt, count: 2}\n    stats: {attack: 3, hp: 40} # base stats\n"
	doc, err := datatable.ParseDocument("quests.yaml", []byte(src))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	// Lossless untouched round-trip.
	out, err := doc.Marshal()
	if err != nil || string(out) != src {
		t.Fatalf("untouched Marshal changed bytes:\ngot:\n%s\nwant:\n%s", out, src)
	}
	if got := doc.ColumnKind("stats"); got != datatable.KindMap || got.String() != "map" {
		t.Fatalf("ColumnKind(stats) = %v, want KindMap", got)
	}
	if got := doc.ColumnKind("rewards"); got != datatable.KindList {
		t.Fatalf("ColumnKind(rewards) = %v, want KindList", got)
	}
	statsVal, ok := doc.Cell(0, "stats")
	if !ok || statsVal.Kind != datatable.KindMap || len(statsVal.Map) != 2 {
		t.Fatalf("Cell(0, stats) = %+v, %v", statsVal, ok)
	}
	if disp := statsVal.Display(); disp != "{attack: 3, hp: 40}" {
		t.Fatalf("statsVal.Display() = %q", disp)
	}
	if !statsVal.Equal(statsVal.Clone()) {
		t.Fatal("KindMap Clone not Equal")
	}
	if z := datatable.ZeroValue(datatable.KindMap); z.Kind != datatable.KindMap || z.Display() != "{}" {
		t.Fatalf("ZeroValue(KindMap) = %+v", z)
	}

	// Single-line edit to an inline flow map preserves every other line and inline comment!
	if err := doc.SetCell(0, "stats", datatable.MapValue(
		datatable.Cell{Key: "attack", Value: datatable.IntValue(5)},
		datatable.Cell{Key: "hp", Value: datatable.IntValue(60)},
	)); err != nil {
		t.Fatalf("SetCell(stats): %v", err)
	}
	edited, err := doc.Marshal()
	if err != nil {
		t.Fatalf("Marshal after SetCell: %v", err)
	}
	wantEdited := strings.Replace(src, "{attack: 3, hp: 40}", "{attack: 5, hp: 60}", 1)
	if string(edited) != wantEdited {
		t.Fatalf("single-line map edit:\ngot:\n%s\nwant:\n%s", edited, wantEdited)
	}

	// RowType classification & ParseCellText validation.
	rt, err := datatable.RowTypeFor[questRow]()
	if err != nil {
		t.Fatalf("RowTypeFor[questRow]: %v", err)
	}
	if spec, ok := rt.Column("stats"); !ok || spec.Kind != datatable.KindMap || spec.ElemKind != datatable.KindNumber {
		t.Fatalf("stats ColumnSpec = %+v, %v", spec, ok)
	}
	if spec, ok := rt.Column("rewards"); !ok || spec.Kind != datatable.KindList || spec.ElemKind != datatable.KindMap {
		t.Fatalf("rewards ColumnSpec = %+v, %v", spec, ok)
	}
	if err := rt.ValidateDocument("quests.yaml", doc); err != nil {
		t.Fatalf("ValidateDocument: %v", err)
	}
	if _, err := rt.ParseCellText("quests.yaml", 0, "rewards", "[{item: gem, count: 3}]"); err != nil {
		t.Fatalf("ParseCellText valid rewards: %v", err)
	}
	var ce *datatable.CellError
	if _, err := rt.ParseCellText("quests.yaml", 0, "rewards", "[{item: gem, count: nope}]"); !errors.As(err, &ce) || ce.Field != "rewards[0].count" {
		t.Fatalf("ParseCellText invalid nested count = %v, want rewards[0].count", err)
	}
	if _, err := rt.ParseCellText("quests.yaml", 0, "rewards", "[{item: gem, count: 1, extra: true}]"); !errors.Is(err, datatable.ErrUnknownField) || !errors.As(err, &ce) || ce.Field != "rewards[0].extra" {
		t.Fatalf("ParseCellText unknown nested field = %v, want ErrUnknownField at rewards[0].extra", err)
	}
	if _, err := rt.ParseCellText("quests.yaml", 0, "stats", "{attack: 1, attack: 2}"); !errors.Is(err, datatable.ErrDuplicateField) {
		t.Fatalf("ParseCellText duplicate map key = %v, want ErrDuplicateField", err)
	}
}

func TestNestedRefsAndTextKeysInSetAndCheckFS(t *testing.T) {
	type itemRow struct {
		ID string `table:"id,key"`
	}
	type rewardWithRef struct {
		Item  string `table:"item,ref=items"`
		Label string `table:"label,textkey"`
		Count int    `table:"count"`
	}
	type questWithNestedRef struct {
		ID      string                   `table:"id,key"`
		Rewards []rewardWithRef          `table:"rewards"`
		Bonus   *rewardWithRef           `table:"bonus"`
		ByTier  map[string]rewardWithRef `table:"by_tier"`
	}

	// 1. Set.Reload checks nested refs and reports nested field path on dangling ref.
	dir := t.TempDir()
	itemsPath := filepath.Join(dir, "items.yaml")
	questsPath := filepath.Join(dir, "quests.yaml")
	if err := os.WriteFile(itemsPath, []byte("version: 1\nrows:\n  - id: gold\n  - id: pelt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(questsPath, []byte("version: 1\nrows:\n  - id: wolves\n    rewards:\n      - {item: gold, label: reward.gold, count: 10}\n      - {item: missing_item, label: reward.missing, count: 1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set := datatable.NewSet(nil)
	if err := datatable.RegisterTable[itemRow](set, "items", itemsPath); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterTable[questWithNestedRef](set, "quests", questsPath); err != nil {
		t.Fatal(err)
	}
	err := set.Reload()
	var ce *datatable.CellError
	if !errors.Is(err, datatable.ErrDanglingReference) || !errors.As(err, &ce) || ce.Field != "rewards[1].item" {
		t.Fatalf("Set.Reload dangling nested ref = %v, want ErrDanglingReference at rewards[1].item", err)
	}

	// 2. Registry.CheckFS checks nested refs with exact line & column, and nested textkeys per locale!
	reg := datatable.NewRegistry()
	if err := datatable.RegisterNamedRowType[itemRow](reg, "items", "data/items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterNamedRowType[questWithNestedRef](reg, "quests", "data/quests.yaml"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"data/items.yaml": {Data: []byte("version: 1\nrows:\n  - id: gold\n  - id: pelt\n")},
		"data/quests.yaml": {Data: []byte(strings.Join([]string{
			"version: 1",
			"rows:",
			"  - id: wolves",
			"    rewards:",
			"      - {item: gold, label: reward.gold, count: 10}",
			"      - {item: ghost, label: reward.pelt, count: 1}",
		}, "\n") + "\n")},
	}
	problems := reg.CheckFS(fsys)
	if len(problems) != 1 || problems[0].File != "data/quests.yaml" || problems[0].Line != 6 || !strings.Contains(problems[0].Message, "rewards[1].item") {
		t.Fatalf("CheckFS nested ref problems = %+v, want 1 problem at line 6 for rewards[1].item", problems)
	}

	// Fix ref and verify nested textkey check reports missing locale key with exact line!
	fsys["data/quests.yaml"] = &fstest.MapFile{Data: []byte(strings.Join([]string{
		"version: 1",
		"rows:",
		"  - id: wolves",
		"    rewards:",
		"      - {item: gold, label: reward.gold, count: 10}",
		"      - {item: pelt, label: reward.missing, count: 1}",
		"    by_tier:",
		"      hard: {item: gold, label: reward.gold, count: 25}",
	}, "\n") + "\n")}
	fsys["locales/en.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nlocale: en\nstrings:\n  reward.gold: Gold\n")}
	problems = reg.CheckFS(fsys)
	if len(problems) != 1 || problems[0].Line != 6 || !strings.Contains(problems[0].Message, `rewards[1].label "reward.missing"`) {
		t.Fatalf("CheckFS nested textkey problems = %+v, want 1 problem at line 6 for rewards[1].label", problems)
	}
}

func TestStructuredYAMLAliasExpansionAndTopLevelCycleRefused(t *testing.T) {
	// 1. Billion-laughs exponential alias DAG (depth 12 < maxYAMLDepth=32, 6^12 logical nodes)
	// must be rejected quickly in both ParseDocument and LoadYAML.
	var sb strings.Builder
	sb.WriteString("version: 1\nrows:\n  - id: bomb\n    data:\n")
	names := []string{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a11", "a12"}
	sb.WriteString("      " + names[0] + ": &" + names[0] + " {k1: 1, k2: 2, k3: 3, k4: 4, k5: 5, k6: 6}\n")
	for i := 1; i < len(names); i++ {
		p := names[i-1]
		c := names[i]
		sb.WriteString("      " + c + ": &" + c + " {k1: *" + p + ", k2: *" + p + ", k3: *" + p + ", k4: *" + p + ", k5: *" + p + ", k6: *" + p + "}\n")
	}
	bombYAML := []byte(sb.String())

	if _, err := datatable.ParseDocument("bomb.yaml", bombYAML); err == nil || !strings.Contains(err.Error(), "alias expansion limit") {
		t.Fatalf("ParseDocument(billion laughs) err = %v, want alias expansion limit error", err)
	}

	type recMap map[string]recMap
	type bombRow struct {
		ID   string            `table:"id"`
		Data map[string]recMap `table:"data"`
	}
	var typedSB strings.Builder
	typedSB.WriteString("version: 1\nrows:\n  - id: bomb\n    data:\n")
	typedSB.WriteString("      a0: &a0 {k1: {}, k2: {}, k3: {}, k4: {}, k5: {}, k6: {}}\n")
	for i := 1; i < len(names); i++ {
		p := names[i-1]
		c := names[i]
		typedSB.WriteString("      " + c + ": &" + c + " {k1: *" + p + ", k2: *" + p + ", k3: *" + p + ", k4: *" + p + ", k5: *" + p + ", k6: *" + p + "}\n")
	}
	if _, err := datatable.LoadYAML[bombRow]("bomb.yaml", []byte(typedSB.String())); err == nil || !strings.Contains(err.Error(), "alias expansion limit") {
		t.Fatalf("LoadYAML(billion laughs) err = %v, want alias expansion limit error", err)
	}

	// 2. Deep/cyclic alias chain at top-level cell value and rows must be rejected (never silently nil).
	var deepChain strings.Builder
	deepChain.WriteString("version: 1\nrows:\n  - id: c\n    stats: &c0\n      a: &c1 *c0\n")
	type statsRow struct {
		ID    string         `table:"id"`
		Stats map[string]int `table:"stats"`
	}
	if _, err := datatable.LoadYAML[statsRow]("cycle.yaml", []byte(deepChain.String())); err == nil {
		t.Fatal("LoadYAML accepted cyclic alias in cell")
	}
	if _, err := datatable.ParseDocument("cycle.yaml", []byte(deepChain.String())); err == nil {
		t.Fatal("ParseDocument accepted cyclic alias in cell")
	}
}

type selfRecPtr *selfRecPtr
type selfRecSlice []selfRecSlice
type selfRecMap map[string]selfRecMap

func TestStructuredSelfReferentialNonStructTypes(t *testing.T) {
	type ptrRow struct {
		ID string     `table:"id"`
		P  selfRecPtr `table:"p"`
	}
	if _, err := datatable.RowTypeFor[ptrRow](); err == nil {
		t.Fatal("RowTypeFor[ptrRow] accepted cyclic pointer type")
	}
	if _, err := datatable.MarshalYAML([]ptrRow{{ID: "a"}}); err == nil {
		t.Fatal("MarshalYAML[ptrRow] accepted cyclic pointer type")
	}
	if _, err := datatable.LoadCSV[ptrRow]("p.csv", []byte("id,p\na,\n")); err == nil {
		t.Fatal("LoadCSV[ptrRow] accepted cyclic pointer type")
	}

	type sliceRow struct {
		ID string       `table:"id"`
		S  selfRecSlice `table:"s"`
	}
	if _, err := datatable.RowTypeFor[sliceRow](); err != nil {
		t.Fatalf("RowTypeFor[sliceRow]: %v", err)
	}
	wantSlice := []sliceRow{{ID: "a", S: selfRecSlice{selfRecSlice{}}}}
	rawS, err := datatable.MarshalYAML(wantSlice)
	if err != nil {
		t.Fatalf("MarshalYAML[sliceRow]: %v", err)
	}
	gotS, err := datatable.LoadYAML[sliceRow]("s.yaml", rawS)
	if err != nil || !reflect.DeepEqual(gotS, wantSlice) {
		t.Fatalf("LoadYAML[sliceRow] = (%#v, %v), want %#v", gotS, err, wantSlice)
	}

	type mapRow struct {
		ID string     `table:"id"`
		M  selfRecMap `table:"m"`
	}
	if _, err := datatable.RowTypeFor[mapRow](); err != nil {
		t.Fatalf("RowTypeFor[mapRow]: %v", err)
	}
	wantMap := []mapRow{{ID: "a", M: selfRecMap{"k": selfRecMap{}}}}
	rawM, err := datatable.MarshalYAML(wantMap)
	if err != nil {
		t.Fatalf("MarshalYAML[mapRow]: %v", err)
	}
	gotM, err := datatable.LoadYAML[mapRow]("m.yaml", rawM)
	if err != nil || !reflect.DeepEqual(gotM, wantMap) {
		t.Fatalf("LoadYAML[mapRow] = (%#v, %v), want %#v", gotM, err, wantMap)
	}
}

func TestStructuredPointerAndInterfaceMapKeysRefused(t *testing.T) {
	type ptrKeyMapRow struct {
		ID string           `table:"id"`
		M  map[*statKey]int `table:"m"`
	}
	if _, err := datatable.RowTypeFor[ptrKeyMapRow](); err == nil {
		t.Fatal("RowTypeFor accepted map[*statKey]int")
	}
	if _, err := datatable.LoadYAML[ptrKeyMapRow]("m.yaml", []byte("version: 1\nrows:\n  - id: a\n    m: {atk.crit: 1}\n")); err == nil {
		t.Fatal("LoadYAML accepted map[*statKey]int")
	}
	if _, err := datatable.LoadJSON[ptrKeyMapRow]("m.json", []byte(`[{"id":"a","m":{"atk.crit":1}}]`)); err == nil {
		t.Fatal("LoadJSON accepted map[*statKey]int")
	}
	if _, err := datatable.MarshalYAML([]ptrKeyMapRow{{ID: "a", M: map[*statKey]int{nil: 1}}}); err == nil {
		t.Fatal("MarshalYAML accepted map[*statKey]int")
	}

	type ifaceKeyMapRow struct {
		ID string                         `table:"id"`
		M  map[encoding.TextMarshaler]int `table:"m"`
	}
	if _, err := datatable.RowTypeFor[ifaceKeyMapRow](); err == nil {
		t.Fatal("RowTypeFor accepted interface map key")
	}
	if _, err := datatable.MarshalYAML([]ifaceKeyMapRow{{ID: "a"}}); err == nil {
		t.Fatal("MarshalYAML accepted interface map key")
	}

	type ifaceFieldRow struct {
		ID string                   `table:"id"`
		V  encoding.TextUnmarshaler `table:"v"`
	}
	if _, err := datatable.RowTypeFor[ifaceFieldRow](); err == nil {
		t.Fatal("RowTypeFor accepted interface field implementing TextUnmarshaler")
	}
	if _, err := datatable.LoadYAML[ifaceFieldRow]("i.yaml", []byte("version: 1\nrows:\n  - id: a\n    v: x\n")); err == nil {
		t.Fatal("LoadYAML accepted interface field implementing TextUnmarshaler")
	}
}

type ciTextKey string

func (k *ciTextKey) UnmarshalText(b []byte) error {
	*k = ciTextKey(strings.ToLower(string(b)))
	return nil
}

func TestStructuredJSONDuplicateTextKeyRefused(t *testing.T) {
	type row struct {
		ID string            `table:"id"`
		M  map[ciTextKey]int `table:"m"`
	}
	_, err := datatable.LoadJSON[row]("m.json", []byte(`[{"id":"a","m":{"FOO":1,"foo":2}}]`))
	if !errors.Is(err, datatable.ErrDuplicateField) {
		t.Fatalf("LoadJSON duplicate decoded text key err = %v, want ErrDuplicateField", err)
	}
}

func TestStructuredSideComposition(t *testing.T) {
	type nestedReward struct {
		Item       string  `table:"item" schema:"required,minLength=1"`
		Count      int     `table:"count" schema:"minimum=1"`
		Weight     float64 `table:"weight,server" schema:"required,minimum=0"`
		ClientHint string  `table:"client_hint,client"`
	}
	type nestedMeta struct {
		Tier      int    `table:"tier" schema:"minimum=1"`
		AuditCode string `table:"audit_code,server" schema:"required"`
		Badge     string `table:"badge,client"`
	}
	type questSideRow struct {
		ID            string                  `table:"id,key" schema:"required"`
		Meta          nestedMeta              `table:"meta"`
		Bonus         *nestedMeta             `table:"bonus"`
		Rewards       []nestedReward          `table:"rewards"`
		ByTier        map[string]nestedReward `table:"by_tier"`
		ServerWeights map[string]float64      `table:"server_weights,server" schema:"required"`
		ClientNotes   map[string]string       `table:"client_notes,client"`
	}

	canonical := []questSideRow{
		{
			ID:    "wolves",
			Meta:  nestedMeta{Tier: 2, AuditCode: "srv-audit-1", Badge: "silver"},
			Bonus: &nestedMeta{Tier: 3, AuditCode: "srv-bonus-9", Badge: "gold"},
			Rewards: []nestedReward{
				{Item: "gold", Count: 50, Weight: 0.8, ClientHint: "shiny"},
				{Item: "pelt", Count: 2, Weight: 0.2, ClientHint: "warm"},
			},
			ByTier: map[string]nestedReward{
				"hard":   {Item: "fang", Count: 1, Weight: 0.1, ClientHint: "rare"},
				"normal": {Item: "gold", Count: 10, Weight: 0.9, ClientHint: "common"},
			},
			ServerWeights: map[string]float64{"pity": 0.05},
			ClientNotes:   map[string]string{"ui": "hunt"},
		},
	}

	// 1. MarshalYAMLSide strips both top-level and nested server/client fields cleanly.
	clientYAML, err := datatable.MarshalYAMLSide(canonical, datatable.Client)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Client): %v", err)
	}
	for _, forbidden := range []string{"weight", "audit_code", "srv-audit-1", "srv-bonus-9", "server_weights", "pity"} {
		if strings.Contains(string(clientYAML), forbidden) {
			t.Fatalf("MarshalYAMLSide(Client) leaked %q:\n%s", forbidden, clientYAML)
		}
	}
	for _, expected := range []string{"client_hint", "badge", "client_notes", "shiny", "silver"} {
		if !strings.Contains(string(clientYAML), expected) {
			t.Fatalf("MarshalYAMLSide(Client) missing %q:\n%s", expected, clientYAML)
		}
	}

	serverYAML, err := datatable.MarshalYAMLSide(canonical, datatable.Server)
	if err != nil {
		t.Fatalf("MarshalYAMLSide(Server): %v", err)
	}
	for _, forbidden := range []string{"client_hint", "badge", "client_notes", "shiny", "silver"} {
		if strings.Contains(string(serverYAML), forbidden) {
			t.Fatalf("MarshalYAMLSide(Server) leaked %q:\n%s", forbidden, serverYAML)
		}
	}
	for _, expected := range []string{"weight", "audit_code", "server_weights", "srv-audit-1"} {
		if !strings.Contains(string(serverYAML), expected) {
			t.Fatalf("MarshalYAMLSide(Server) missing %q:\n%s", expected, serverYAML)
		}
	}

	// 2. Client LoadYAML loads stripped YAML back cleanly with zeroed server fields,
	// even though nested server fields have schema:"required".
	loadedClient, err := datatable.LoadYAML[questSideRow]("client_quests.yaml", clientYAML)
	if err != nil {
		t.Fatalf("LoadYAML on client-stripped structured YAML: %v", err)
	}
	if len(loadedClient) != 1 || loadedClient[0].Meta.AuditCode != "" || loadedClient[0].Meta.Badge != "silver" ||
		loadedClient[0].Bonus == nil || loadedClient[0].Bonus.AuditCode != "" ||
		len(loadedClient[0].Rewards) != 2 || loadedClient[0].Rewards[0].Weight != 0 ||
		loadedClient[0].Rewards[0].ClientHint != "shiny" || loadedClient[0].ServerWeights != nil {
		t.Fatalf("loadedClient = %+v", loadedClient)
	}

	// LoadJSON also allows stripped nested server required fields while enforcing Both required fields.
	strippedJSON := `[{"id":"wolves","meta":{"tier":2,"badge":"silver"},"rewards":[{"item":"gold","count":50}]}]`
	loadedJSON, err := datatable.LoadJSON[questSideRow]("client_quests.json", []byte(strippedJSON))
	if err != nil {
		t.Fatalf("LoadJSON on client-stripped structured JSON: %v", err)
	}
	if len(loadedJSON) != 1 || loadedJSON[0].Rewards[0].Weight != 0 {
		t.Fatalf("loadedJSON = %+v", loadedJSON)
	}
	missingBothJSON := `[{"id":"wolves","meta":{"tier":2},"rewards":[{"count":50}]}]`
	if _, err := datatable.LoadJSON[questSideRow]("bad.json", []byte(missingBothJSON)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("LoadJSON missing nested Both required field err = %v, want ErrConstraint", err)
	}

	// 3. Document.FilterSide and Document.MarshalSide strip nested server fields identically
	// and validate required server fields on the canonical input first.
	rt, err := datatable.RowTypeFor[questSideRow]()
	if err != nil {
		t.Fatalf("RowTypeFor[questSideRow]: %v", err)
	}
	fullYAML, err := datatable.MarshalYAML(canonical)
	if err != nil {
		t.Fatalf("MarshalYAML(canonical): %v", err)
	}
	doc, err := datatable.ParseDocument("quests.yaml", fullYAML)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	docClientYAML, err := doc.MarshalSide(rt, datatable.Client)
	if err != nil {
		t.Fatalf("Document.MarshalSide(Client): %v", err)
	}
	if string(docClientYAML) != string(clientYAML) {
		t.Fatalf("Document.MarshalSide(Client) != MarshalYAMLSide(Client):\ngot:\n%s\nwant:\n%s", docClientYAML, clientYAML)
	}

	// 4. Canonical validation (RowType.ValidateDocument, Registry.CheckFS, Schema) MUST still
	// refuse missing required nested server fields!
	clientDoc, err := datatable.ParseDocument("client_quests.yaml", clientYAML)
	if err != nil {
		t.Fatalf("ParseDocument(clientYAML): %v", err)
	}
	if err := rt.ValidateDocument("client_quests.yaml", clientDoc); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("ValidateDocument on stripped nested server required field = %v, want ErrConstraint", err)
	}
	reg := datatable.NewRegistry()
	if err := reg.Register("data/quests.yaml", rt); err != nil {
		t.Fatal(err)
	}
	if probs := reg.CheckFS(fstest.MapFS{"data/quests.yaml": {Data: clientYAML}}); len(probs) == 0 {
		t.Fatal("CheckFS accepted canonical table missing required nested server field")
	}
	s, err := datatable.Schema[questSideRow](jsonschema.Options{})
	if err != nil {
		t.Fatalf("Schema[questSideRow]: %v", err)
	}
	if err := s.ValidateYAML(clientYAML); err == nil {
		t.Fatal("Schema.ValidateYAML accepted canonical table missing required nested server field")
	}

	// 5. Document.CellLine locates nested paths accurately and returns 0 for absent paths.
	if line := doc.CellLine(0, "rewards[1].weight"); line == 0 {
		t.Fatalf("CellLine(0, rewards[1].weight) = 0, want > 0 in:\n%s", fullYAML)
	}
	if line := doc.CellLine(0, "rewards[1].nonexistent"); line != 0 {
		t.Fatalf("CellLine(0, rewards[1].nonexistent) = %d, want 0", line)
	}
	if line := doc.CellLine(0, "nonexistent"); line != 0 {
		t.Fatalf("CellLine(0, nonexistent) = %d, want 0", line)
	}
}
