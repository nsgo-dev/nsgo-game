package datatable_test

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// testElement is a named string type whose UnmarshalText validates allowed names.
type testElement string

func (e *testElement) UnmarshalText(b []byte) error {
	s := string(b)
	switch s {
	case "fire", "water", "earth", "air":
		*e = testElement(s)
		return nil
	default:
		return fmt.Errorf("unknown element %q", s)
	}
}

func (e testElement) MarshalText() ([]byte, error) {
	return []byte(e), nil
}

// testColor is a struct type implementing TextUnmarshaler and value-receiver TextMarshaler.
type testColor struct {
	R, G, B uint8
}

func (c *testColor) UnmarshalText(b []byte) error {
	s := string(b)
	if len(s) != 7 || s[0] != '#' {
		return fmt.Errorf("invalid hex color %q", s)
	}
	r, err := strconv.ParseUint(s[1:3], 16, 8)
	if err != nil {
		return fmt.Errorf("invalid red channel in %q: %w", s, err)
	}
	g, err := strconv.ParseUint(s[3:5], 16, 8)
	if err != nil {
		return fmt.Errorf("invalid green channel in %q: %w", s, err)
	}
	bl, err := strconv.ParseUint(s[5:7], 16, 8)
	if err != nil {
		return fmt.Errorf("invalid blue channel in %q: %w", s, err)
	}
	c.R, c.G, c.B = uint8(r), uint8(g), uint8(bl)
	return nil
}

func (c testColor) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)), nil
}

// testSemVer is a struct type with pointer-receiver MarshalText and UnmarshalText.
type testSemVer struct {
	Major int
	Minor int
}

func (v *testSemVer) UnmarshalText(b []byte) error {
	maj, min, ok := strings.Cut(string(b), ".")
	if !ok {
		return fmt.Errorf("invalid semver %q", string(b))
	}
	a, err := strconv.Atoi(maj)
	if err != nil || a < 0 {
		return fmt.Errorf("invalid major version in %q", string(b))
	}
	m, err := strconv.Atoi(min)
	if err != nil || m < 0 {
		return fmt.Errorf("invalid minor version in %q", string(b))
	}
	v.Major, v.Minor = a, m
	return nil
}

func (v *testSemVer) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("%d.%d", v.Major, v.Minor)), nil
}

type constrainedEnemy struct {
	ID       string      `table:"id" schema:"required,minLength=2"`
	Kind     string      `table:"kind" schema:"const=enemy"`
	Rarity   string      `table:"rarity" schema:"enum=common|rare|epic"`
	HP       int         `table:"hp" schema:"minimum=1,maximum=1000"`
	CritRate float64     `table:"crit_rate" schema:"exclusiveMinimum=0,exclusiveMaximum=1"`
	Scale    float32     `table:"scale" schema:"minimum=0.1,maximum=0.3"`
	Tags     []string    `table:"tags" schema:"minItems=1,maxItems=3"`
	OptBonus *int        `table:"opt_bonus" schema:"minimum=1"`
	Element  testElement `table:"element" schema:"enum=fire|water"`
	Tint     testColor   `table:"tint" schema:"minLength=7"`
}

func TestConstraintsEnforcedAcrossFormatsAndValidateCell(t *testing.T) {
	validYAML := `version: 1
rows:
  - id: goblin
    kind: enemy
    rarity: common
    hp: 45
    crit_rate: 0.25
    scale: 0.3
    tags: [melee]
    opt_bonus: 5
    element: fire
    tint: "#ff8800"
  - id: 火竜
    kind: enemy
    rarity: epic
    hp: 1000
    crit_rate: 0.5
    scale: 0.1
    tags: [boss, fire, flying]
    opt_bonus: null
    element: water
    tint: "#00aaff"
`
	rows, err := datatable.LoadYAML[constrainedEnemy]("enemies.yaml", []byte(validYAML))
	if err != nil {
		t.Fatalf("LoadYAML(valid): %v", err)
	}
	if len(rows) != 2 || rows[0].Element != "fire" || rows[0].Tint != (testColor{0xff, 0x88, 0x00}) || rows[1].OptBonus != nil {
		t.Fatalf("unexpected rows: %+v", rows)
	}

	// Empty tables are valid even when a column is required.
	for _, tc := range []struct {
		name string
		load func() ([]constrainedEnemy, error)
	}{
		{"YAML", func() ([]constrainedEnemy, error) {
			return datatable.LoadYAML[constrainedEnemy]("e.yaml", []byte("version: 1\nrows: []\n"))
		}},
		{"JSON", func() ([]constrainedEnemy, error) {
			return datatable.LoadJSON[constrainedEnemy]("e.json", []byte("[]"))
		}},
		{"CSV", func() ([]constrainedEnemy, error) {
			return datatable.LoadCSV[constrainedEnemy]("e.csv", []byte("hp\n"))
		}},
	} {
		if got, err := tc.load(); err != nil || len(got) != 0 {
			t.Fatalf("%s empty table = %v, %v", tc.name, got, err)
		}
	}

	// Omitted optional constrained fields do not fail.
	if _, err := datatable.LoadYAML[constrainedEnemy]("e.yaml", []byte("version: 1\nrows:\n  - id: slime\n")); err != nil {
		t.Fatalf("LoadYAML with omitted optional columns failed: %v", err)
	}
	if _, err := datatable.LoadJSON[constrainedEnemy]("e.json", []byte(`[{"id": "slime"}]`)); err != nil {
		t.Fatalf("LoadJSON with omitted optional columns failed: %v", err)
	}
	if _, err := datatable.LoadCSV[constrainedEnemy]("e.csv", []byte("id\nslime\n")); err != nil {
		t.Fatalf("LoadCSV with omitted optional columns failed: %v", err)
	}

	rt, err := datatable.RowTypeFor[constrainedEnemy]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}

	cases := []struct {
		name       string
		field      string
		yaml       string
		yamlLine   int
		json       string
		jsonLine   int
		csv        string
		csvLine    int
		cellVal    *datatable.Value // nil for row-level required check
		rowMissing bool
	}{
		{
			name:       "required",
			field:      "id",
			yaml:       "version: 1\nrows:\n  - hp: 10\n",
			yamlLine:   3,
			json:       "[\n  {\"hp\": 10}\n]",
			jsonLine:   2,
			csv:        "hp\n10\n",
			csvLine:    2,
			rowMissing: true,
		},
		{
			name:     "minLength ascii",
			field:    "id",
			yaml:     "version: 1\nrows:\n  - id: a\n",
			yamlLine: 3,
			json:     "[\n  {\n    \"id\": \"a\"\n  }\n]",
			jsonLine: 3,
			csv:      "id\na\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.StringValue("a")),
		},
		{
			name:     "minLength multibyte rune",
			field:    "id",
			yaml:     "version: 1\nrows:\n  - id: 火\n",
			yamlLine: 3,
			json:     "[\n  {\n    \"id\": \"火\"\n  }\n]",
			jsonLine: 3,
			csv:      "id\n火\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.StringValue("火")),
		},
		{
			name:     "const",
			field:    "kind",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    kind: npc\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"kind\": \"npc\"\n  }\n]",
			jsonLine: 4,
			csv:      "id,kind\ngoblin,npc\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.StringValue("npc")),
		},
		{
			name:     "enum",
			field:    "rarity",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    rarity: legendary\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"rarity\": \"legendary\"\n  }\n]",
			jsonLine: 4,
			csv:      "id,rarity\ngoblin,legendary\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.StringValue("legendary")),
		},
		{
			name:     "enum on TextUnmarshaler",
			field:    "element",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    element: earth\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"element\": \"earth\"\n  }\n]",
			jsonLine: 4,
			csv:      "id,element\ngoblin,earth\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.StringValue("earth")),
		},
		{
			name:     "minimum",
			field:    "hp",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    hp: 0\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"hp\": 0\n  }\n]",
			jsonLine: 4,
			csv:      "id,hp\ngoblin,0\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.IntValue(0)),
		},
		{
			name:     "maximum",
			field:    "hp",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    hp: 1001\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"hp\": 1001\n  }\n]",
			jsonLine: 4,
			csv:      "id,hp\ngoblin,1001\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.IntValue(1001)),
		},
		{
			name:     "exclusiveMinimum boundary",
			field:    "crit_rate",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    crit_rate: 0\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"crit_rate\": 0\n  }\n]",
			jsonLine: 4,
			csv:      "id,crit_rate\ngoblin,0\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.FloatValue(0)),
		},
		{
			name:     "exclusiveMaximum boundary",
			field:    "crit_rate",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    crit_rate: 1\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"crit_rate\": 1\n  }\n]",
			jsonLine: 4,
			csv:      "id,crit_rate\ngoblin,1\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.FloatValue(1)),
		},
		{
			name:     "float32 maximum",
			field:    "scale",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    scale: 0.35\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"scale\": 0.35\n  }\n]",
			jsonLine: 4,
			csv:      "id,scale\ngoblin,0.35\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.FloatValue(0.35)),
		},
		{
			name:     "minItems",
			field:    "tags",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    tags: []\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"tags\": []\n  }\n]",
			jsonLine: 4,
			csv:      "id,tags\ngoblin,\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.ListValue()),
		},
		{
			name:     "maxItems",
			field:    "tags",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    tags: [a, b, c, d]\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"tags\": [\"a\", \"b\", \"c\", \"d\"]\n  }\n]",
			jsonLine: 4,
			csv:      "id,tags\ngoblin,a;b;c;d\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.ListValue(datatable.StringValue("a"), datatable.StringValue("b"), datatable.StringValue("c"), datatable.StringValue("d"))),
		},
		{
			name:     "pointer minimum",
			field:    "opt_bonus",
			yaml:     "version: 1\nrows:\n  - id: goblin\n    opt_bonus: 0\n",
			yamlLine: 4,
			json:     "[\n  {\n    \"id\": \"goblin\",\n    \"opt_bonus\": 0\n  }\n]",
			jsonLine: 4,
			csv:      "id,opt_bonus\ngoblin,0\n",
			csvLine:  2,
			cellVal:  ptrVal(datatable.IntValue(0)),
		},
	}

	checkErr := func(t *testing.T, err error, file string, line int, wantField string) {
		t.Helper()
		loaderrtest.Expect(t, err, file, line)
		if !errors.Is(err, datatable.ErrConstraint) {
			t.Fatalf("error = %v, want errors.Is(_, datatable.ErrConstraint)", err)
		}
		var ce *datatable.CellError
		if !errors.As(err, &ce) || ce.File != file || ce.Row != 1 || ce.Field != wantField {
			t.Fatalf("CellError = %#v, want file %q row 1 field %q", ce, file, wantField)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("YAML", func(t *testing.T) {
				_, err := datatable.LoadYAML[constrainedEnemy]("enemies.yaml", []byte(tc.yaml))
				checkErr(t, err, "enemies.yaml", tc.yamlLine, tc.field)
			})
			t.Run("JSON", func(t *testing.T) {
				_, err := datatable.LoadJSON[constrainedEnemy]("enemies.json", []byte(tc.json))
				checkErr(t, err, "enemies.json", tc.jsonLine, tc.field)
			})
			t.Run("CSV", func(t *testing.T) {
				_, err := datatable.LoadCSV[constrainedEnemy]("enemies.csv", []byte(tc.csv))
				checkErr(t, err, "enemies.csv", tc.csvLine, tc.field)
			})
			t.Run("ValidateDocument", func(t *testing.T) {
				doc, err := datatable.ParseDocument("enemies.yaml", []byte(tc.yaml))
				if err != nil {
					t.Fatalf("ParseDocument: %v", err)
				}
				err = rt.ValidateDocument("enemies.yaml", doc)
				if !errors.Is(err, datatable.ErrConstraint) {
					t.Fatalf("ValidateDocument error = %v, want ErrConstraint", err)
				}
				var ce *datatable.CellError
				if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != tc.field {
					t.Fatalf("ValidateDocument CellError = %#v, want row 1 field %q", ce, tc.field)
				}
			})
			if tc.cellVal != nil {
				t.Run("ValidateCell", func(t *testing.T) {
					err := rt.ValidateCell("enemies.yaml", 0, tc.field, *tc.cellVal)
					if !errors.Is(err, datatable.ErrConstraint) {
						t.Fatalf("ValidateCell error = %v, want ErrConstraint", err)
					}
					var ce *datatable.CellError
					if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != tc.field {
						t.Fatalf("ValidateCell CellError = %#v, want row 1 field %q", ce, tc.field)
					}
				})
			}
			if tc.rowMissing {
				t.Run("ValidateRow", func(t *testing.T) {
					err := rt.ValidateRow("enemies.yaml", 0, datatable.Row{
						Cells: []datatable.Cell{{Key: "hp", Value: datatable.IntValue(10)}},
					})
					if !errors.Is(err, datatable.ErrConstraint) {
						t.Fatalf("ValidateRow error = %v, want ErrConstraint", err)
					}
					var ce *datatable.CellError
					if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != tc.field {
						t.Fatalf("ValidateRow CellError = %#v, want row 1 field %q", ce, tc.field)
					}
				})
			}
		})
	}

	// CheckFS also surfaces constraint violations with line/column.
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[constrainedEnemy](reg, "enemies.yaml"); err != nil {
		t.Fatalf("RegisterRowType: %v", err)
	}
	fsys := fstest.MapFS{
		"enemies.yaml": {Data: []byte("version: 1\nrows:\n  - id: goblin\n    hp: -5\n")},
	}
	problems := reg.CheckFS(fsys)
	if len(problems) != 1 || problems[0].Line != 4 || !strings.Contains(problems[0].Message, "minimum") {
		t.Fatalf("CheckFS problems = %+v, want 1 problem at line 4 about minimum", problems)
	}

	// ParseCellText rejects constraint violations and allows valid edits.
	if _, err := rt.ParseCellText("enemies.yaml", 0, "hp", "-5"); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("ParseCellText(-5) = %v, want ErrConstraint", err)
	}
	if _, err := rt.ParseCellText("enemies.yaml", 0, "hp", "50"); err != nil {
		t.Fatalf("ParseCellText(50) = %v", err)
	}
	// Clearing a nullable pointer column succeeds even if it has a minimum constraint.
	if v, err := rt.ParseCellText("enemies.yaml", 0, "opt_bonus", ""); err != nil || v.Kind != datatable.KindNull {
		t.Fatalf("ParseCellText(opt_bonus, empty) = %v, %v", v, err)
	}
}

type customTextRow struct {
	ID       string        `table:"id" schema:"required,minLength=1"`
	Element  testElement   `table:"element"`
	Tint     testColor     `table:"tint"`
	OptTint  *testColor    `table:"opt_tint"`
	Version  testSemVer    `table:"version"`
	Elements []testElement `table:"elements"`
}

func TestTextUnmarshalerNamedStringAndStruct(t *testing.T) {
	opt := testColor{R: 0x11, G: 0x22, B: 0x33}
	want := []customTextRow{
		{
			ID:       "blaze",
			Element:  "fire",
			Tint:     testColor{R: 0xff, G: 0x45, B: 0x00},
			OptTint:  &opt,
			Version:  testSemVer{Major: 1, Minor: 2},
			Elements: []testElement{"fire", "air"},
		},
		{
			ID:       "tide",
			Element:  "water",
			Tint:     testColor{R: 0x00, G: 0x80, B: 0xff},
			OptTint:  nil,
			Version:  testSemVer{Major: 2, Minor: 0},
			Elements: []testElement{},
		},
	}

	// MarshalYAML writes TextMarshaler fields via MarshalText and round-trips deterministically.
	yamlBytes, err := datatable.MarshalYAML(want)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}
	gotYAML, err := datatable.LoadYAML[customTextRow]("custom.yaml", yamlBytes)
	if err != nil {
		t.Fatalf("LoadYAML(MarshalYAML): %v\n%s", err, yamlBytes)
	}
	if !reflect.DeepEqual(gotYAML, want) {
		t.Fatalf("YAML round-trip =\n%+v\nwant\n%+v\nyaml:\n%s", gotYAML, want, yamlBytes)
	}
	again, err := datatable.MarshalYAML(gotYAML)
	if err != nil || string(again) != string(yamlBytes) {
		t.Fatalf("second MarshalYAML differed (err=%v):\nfirst:\n%s\nsecond:\n%s", err, yamlBytes, again)
	}

	// LoadCSV decodes named string, struct, pointer, and slice TextUnmarshaler fields.
	csvData := "id,element,tint,opt_tint,version,elements\n" +
		"blaze,fire,#ff4500,#112233,1.2,fire;air\n" +
		"tide,water,#0080ff,,2.0,\n"
	gotCSV, err := datatable.LoadCSV[customTextRow]("custom.csv", []byte(csvData))
	if err != nil {
		t.Fatalf("LoadCSV: %v", err)
	}
	wantCSV := append([]customTextRow(nil), want...)
	wantCSV[1].Elements = nil
	if !reflect.DeepEqual(gotCSV, wantCSV) {
		t.Fatalf("LoadCSV =\n%+v\nwant\n%+v", gotCSV, wantCSV)
	}

	// LoadJSON decodes named string, struct, pointer, and slice TextUnmarshaler fields.
	jsonData := `[
		{"id":"blaze","element":"fire","tint":"#ff4500","opt_tint":"#112233","version":"1.2","elements":["fire","air"]},
		{"id":"tide","element":"water","tint":"#0080ff","opt_tint":null,"version":"2.0","elements":[]}
	]`
	gotJSON, err := datatable.LoadJSON[customTextRow]("custom.json", []byte(jsonData))
	if err != nil {
		t.Fatalf("LoadJSON: %v", err)
	}
	if !reflect.DeepEqual(gotJSON, want) {
		t.Fatalf("LoadJSON =\n%+v\nwant\n%+v", gotJSON, want)
	}

	// UnmarshalText errors are surfaced in YAML, CSV, JSON, and ValidateCell (not bypassed by SetString).
	t.Run("named string UnmarshalText rejects invalid value", func(t *testing.T) {
		if _, err := datatable.LoadYAML[customTextRow]("custom.yaml", []byte("version: 1\nrows:\n  - id: a\n    element: plasma\n")); err == nil || !strings.Contains(err.Error(), "unknown element") {
			t.Fatalf("LoadYAML invalid element = %v", err)
		}
		if _, err := datatable.LoadCSV[customTextRow]("custom.csv", []byte("id,element\na,plasma\n")); err == nil || !strings.Contains(err.Error(), "unknown element") {
			t.Fatalf("LoadCSV invalid element = %v", err)
		}
		if _, err := datatable.LoadJSON[customTextRow]("custom.json", []byte(`[{"id":"a","element":"plasma"}]`)); err == nil || !strings.Contains(err.Error(), "unknown element") {
			t.Fatalf("LoadJSON invalid element = %v", err)
		}
	})
	t.Run("struct UnmarshalText rejects invalid value", func(t *testing.T) {
		if _, err := datatable.LoadYAML[customTextRow]("custom.yaml", []byte("version: 1\nrows:\n  - id: a\n    tint: not-a-color\n")); err == nil || !strings.Contains(err.Error(), "invalid hex color") {
			t.Fatalf("LoadYAML invalid tint = %v", err)
		}
		if _, err := datatable.LoadCSV[customTextRow]("custom.csv", []byte("id,tint\na,not-a-color\n")); err == nil || !strings.Contains(err.Error(), "invalid hex color") {
			t.Fatalf("LoadCSV invalid tint = %v", err)
		}
		if _, err := datatable.LoadJSON[customTextRow]("custom.json", []byte(`[{"id":"a","tint":"not-a-color"}]`)); err == nil || !strings.Contains(err.Error(), "invalid hex color") {
			t.Fatalf("LoadJSON invalid tint = %v", err)
		}
		if _, err := datatable.LoadJSON[customTextRow]("custom.json", []byte(`[{"id":"a","tint":123}]`)); err == nil || !strings.Contains(err.Error(), "expected string") {
			t.Fatalf("LoadJSON non-string tint = %v", err)
		}
	})

	// classifyGoType reports TextUnmarshaler fields as KindString (and slice as KindList of KindString).
	rt, err := datatable.RowTypeFor[customTextRow]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}
	wantKinds := map[string]struct {
		kind, elem datatable.ValueKind
		nullable   bool
	}{
		"element":  {datatable.KindString, datatable.KindNull, false},
		"tint":     {datatable.KindString, datatable.KindNull, false},
		"opt_tint": {datatable.KindString, datatable.KindNull, true},
		"version":  {datatable.KindString, datatable.KindNull, false},
		"elements": {datatable.KindList, datatable.KindString, false},
	}
	for col, wk := range wantKinds {
		spec, ok := rt.Column(col)
		if !ok {
			t.Fatalf("Column(%q) not found", col)
		}
		if spec.Kind != wk.kind || spec.ElemKind != wk.elem || spec.Nullable != wk.nullable {
			t.Fatalf("Column(%q) = {Kind:%v ElemKind:%v Nullable:%v}, want %+v", col, spec.Kind, spec.ElemKind, spec.Nullable, wk)
		}
	}
	if err := rt.ValidateCell("custom.yaml", 0, "element", datatable.StringValue("plasma")); err == nil || !strings.Contains(err.Error(), "unknown element") {
		t.Fatalf("ValidateCell invalid element = %v", err)
	}
	if err := rt.ValidateCell("custom.yaml", 0, "tint", datatable.StringValue("#123456")); err != nil {
		t.Fatalf("ValidateCell valid tint = %v", err)
	}
	if err := rt.ValidateCell("custom.yaml", 0, "tint", datatable.StringValue("bad")); err == nil || !strings.Contains(err.Error(), "invalid hex color") {
		t.Fatalf("ValidateCell invalid tint = %v", err)
	}
	if v, err := rt.ParseCellText("custom.yaml", 0, "version", "3.4"); err != nil || v.Kind != datatable.KindString || v.Text != "3.4" {
		t.Fatalf("ParseCellText(version, 3.4) = %v, %v", v, err)
	}
	if _, err := rt.ParseCellText("custom.yaml", 0, "version", "bad"); err == nil {
		t.Fatal("ParseCellText(version, bad) succeeded, want error")
	}

	// Schema describes TextMarshaler fields as string and validates canonical MarshalYAML output.
	s, err := datatable.Schema[customTextRow](jsonschema.Options{})
	if err != nil {
		t.Fatalf("Schema: %v", err)
	}
	rowSchema := s.Definitions["customTextRow"]
	for _, col := range []string{"element", "tint", "opt_tint", "version"} {
		prop := rowSchema.Property(col)
		if prop == nil || !reflect.DeepEqual(prop.Types, []jsonschema.Type{jsonschema.TypeString}) {
			t.Fatalf("Schema property %q = %+v, want string", col, prop)
		}
	}
	if elems := rowSchema.Property("elements"); elems == nil || elems.Items == nil || !reflect.DeepEqual(elems.Items.Types, []jsonschema.Type{jsonschema.TypeString}) {
		t.Fatalf("Schema property elements = %+v, want array of string", elems)
	}
	if len(s.Definitions) != 1 {
		t.Fatalf("Schema definitions = %v, want only customTextRow", s.Definitions)
	}
	// Non-null canonical row validates under Schema.
	nonNullRows := []customTextRow{want[0]}
	nonNullYAML, err := datatable.MarshalYAML(nonNullRows)
	if err != nil {
		t.Fatalf("MarshalYAML(nonNull): %v", err)
	}
	if err := s.ValidateYAML(nonNullYAML); err != nil {
		t.Fatalf("Schema.ValidateYAML(MarshalYAML): %v\n%s", err, nonNullYAML)
	}
}

func TestSchemaAndLoaderAgreeOnConstraintsAndTextTypes(t *testing.T) {
	s, err := datatable.Schema[constrainedEnemy](jsonschema.Options{})
	if err != nil {
		t.Fatalf("Schema: %v", err)
	}
	rt, err := datatable.RowTypeFor[constrainedEnemy]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}

	fixtures := []struct {
		name  string
		yaml  string
		valid bool
	}{
		{
			name:  "minimal valid row",
			yaml:  "version: 1\nrows:\n  - id: goblin\n",
			valid: true,
		},
		{
			name:  "full valid row",
			yaml:  "version: 1\nrows:\n  - id: dragon\n    kind: enemy\n    rarity: epic\n    hp: 1000\n    crit_rate: 0.5\n    scale: 0.3\n    tags: [boss, fire]\n    opt_bonus: 1\n    element: fire\n    tint: \"#ff0000\"\n",
			valid: true,
		},
		{
			name:  "missing required id",
			yaml:  "version: 1\nrows:\n  - hp: 50\n",
			valid: false,
		},
		{
			name:  "short id",
			yaml:  "version: 1\nrows:\n  - id: a\n",
			valid: false,
		},
		{
			name:  "short multibyte id",
			yaml:  "version: 1\nrows:\n  - id: 竜\n",
			valid: false,
		},
		{
			name:  "wrong const",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    kind: ally\n",
			valid: false,
		},
		{
			name:  "invalid enum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    rarity: mythic\n",
			valid: false,
		},
		{
			name:  "below minimum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    hp: 0\n",
			valid: false,
		},
		{
			name:  "above maximum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    hp: 1001\n",
			valid: false,
		},
		{
			name:  "at exclusiveMinimum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    crit_rate: 0\n",
			valid: false,
		},
		{
			name:  "at exclusiveMaximum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    crit_rate: 1\n",
			valid: false,
		},
		{
			name:  "below minItems",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    tags: []\n",
			valid: false,
		},
		{
			name:  "above maxItems",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    tags: [a, b, c, d]\n",
			valid: false,
		},
		{
			name:  "pointer below minimum",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    opt_bonus: 0\n",
			valid: false,
		},
		{
			name:  "enum violation on TextUnmarshaler",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    element: air\n",
			valid: false,
		},
		{
			name:  "mapping for TextMarshaler struct",
			yaml:  "version: 1\nrows:\n  - id: goblin\n    tint: {r: 255, g: 0, b: 0}\n",
			valid: false,
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			schemaErr := s.ValidateYAML([]byte(fx.yaml))
			_, loadErr := datatable.LoadYAML[constrainedEnemy]("enemies.yaml", []byte(fx.yaml))
			doc, docParseErr := datatable.ParseDocument("enemies.yaml", []byte(fx.yaml))
			var docValErr error
			if docParseErr == nil {
				docValErr = rt.ValidateDocument("enemies.yaml", doc)
			} else {
				docValErr = docParseErr
			}
			if fx.valid {
				if schemaErr != nil || loadErr != nil || docValErr != nil {
					t.Fatalf("expected all valid; schemaErr=%v loadErr=%v docValErr=%v", schemaErr, loadErr, docValErr)
				}
				return
			}
			if schemaErr == nil || loadErr == nil || docValErr == nil {
				t.Fatalf("expected all invalid; schemaErr=%v loadErr=%v docValErr=%v", schemaErr, loadErr, docValErr)
			}
		})
	}
}

func TestInvalidSchemaTagRejected(t *testing.T) {
	type badTag struct {
		ID string `table:"id" schema:"pattern=abc"`
	}
	if _, err := datatable.LoadYAML[badTag]("t.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Error("LoadYAML accepted invalid schema tag")
	}
	if _, err := datatable.LoadCSV[badTag]("t.csv", []byte("id\na\n")); err == nil {
		t.Error("LoadCSV accepted invalid schema tag")
	}
	if _, err := datatable.LoadJSON[badTag]("t.json", []byte(`[{"id":"a"}]`)); err == nil {
		t.Error("LoadJSON accepted invalid schema tag")
	}
	if _, err := datatable.MarshalYAML([]badTag{{ID: "a"}}); err == nil {
		t.Error("MarshalYAML accepted invalid schema tag")
	}
	if _, err := datatable.RowTypeFor[badTag](); err == nil {
		t.Error("RowTypeFor accepted invalid schema tag")
	}
	if _, err := datatable.Schema[badTag](jsonschema.Options{}); err == nil {
		t.Error("Schema accepted invalid schema tag")
	}
}

type decodeOnlyCode struct {
	Raw string
}

func (c *decodeOnlyCode) UnmarshalText(b []byte) error {
	if len(b) == 0 {
		return errors.New("empty code")
	}
	c.Raw = string(b)
	return nil
}

type failingMarshalText struct {
	Raw string
}

func (f *failingMarshalText) UnmarshalText(b []byte) error {
	f.Raw = string(b)
	return nil
}

func (f failingMarshalText) MarshalText() ([]byte, error) {
	return nil, errors.New("cannot marshal text")
}

func TestConstraintEdgeCases(t *testing.T) {
	// Non-string const/enum, embedded struct constraints, TextUnmarshaler-only struct,
	// failing TextMarshaler, CSV empty cells, and CheckFS missing required column.
	type embeddedBase struct {
		ID string `table:"id" schema:"required,minLength=1"`
	}
	type typedRow struct {
		embeddedBase
		Tier   int            `table:"tier" schema:"enum=1|2|3"`
		Flags  uint16         `table:"flags" schema:"const=7"`
		Active bool           `table:"active" schema:"const=true"`
		Ratio  float32        `table:"ratio" schema:"const=0.3"`
		Weight float64        `table:"weight" schema:"enum=0.5|1.5"`
		Code   decodeOnlyCode `table:"code" schema:"enum=alpha|beta,minLength=4"`
		Opt    *int           `table:"opt" schema:"minimum=1"`
	}

	validYAML := "version: 1\nrows:\n  - id: a\n    tier: 2\n    flags: 7\n    active: true\n    ratio: 0.3\n    weight: 1.5\n    code: alpha\n"
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte(validYAML)); err != nil {
		t.Fatalf("LoadYAML(valid typedRow): %v", err)
	}
	validCSV := "id,tier,flags,active,ratio,weight,code,opt\na,2,7,true,0.3,1.5,alpha,\n"
	if rows, err := datatable.LoadCSV[typedRow]("t.csv", []byte(validCSV)); err != nil || len(rows) != 1 || rows[0].Opt != nil || rows[0].Code.Raw != "alpha" {
		t.Fatalf("LoadCSV(valid typedRow) = %+v, %v", rows, err)
	}
	validJSON := `[{"id":"a","tier":2,"flags":7,"active":true,"ratio":0.3,"weight":1.5,"code":"beta","opt":null}]`
	if _, err := datatable.LoadJSON[typedRow]("t.json", []byte(validJSON)); err != nil {
		t.Fatalf("LoadJSON(valid typedRow): %v", err)
	}

	// Violations on embedded required, typed const/enum, CSV empty cell on non-pointer, and decode-only TextUnmarshaler.
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - tier: 2\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("missing embedded required = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadCSV[typedRow]("t.csv", []byte("id,tier\na,\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("CSV empty cell for constrained int = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - id: a\n    flags: 8\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("uint const violation = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - id: a\n    active: false\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("bool const violation = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - id: a\n    ratio: 0.4\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("float32 const violation = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - id: a\n    weight: 2.0\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("float64 enum violation = %v, want ErrConstraint", err)
	}
	if _, err := datatable.LoadYAML[typedRow]("t.yaml", []byte("version: 1\nrows:\n  - id: a\n    code: gamma\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("decode-only TextUnmarshaler enum violation = %v, want ErrConstraint", err)
	}

	// Failing TextMarshaler reports errors in both checkFieldConstraints and MarshalYAML.
	type failRow struct {
		Val failingMarshalText `table:"val" schema:"minLength=1"`
	}
	if _, err := datatable.LoadYAML[failRow]("f.yaml", []byte("version: 1\nrows:\n  - val: ok\n")); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("failing MarshalText during constraint check = %v, want ErrConstraint", err)
	}
	if _, err := datatable.MarshalYAML([]failRow{{Val: failingMarshalText{Raw: "ok"}}}); err == nil || !strings.Contains(err.Error(), "cannot marshal text") {
		t.Fatalf("MarshalYAML failing TextMarshaler = %v", err)
	}

	// CheckFS reports missing required column at the row's line.
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[typedRow](reg, "t.yaml"); err != nil {
		t.Fatalf("RegisterRowType: %v", err)
	}
	fsys := fstest.MapFS{
		"t.yaml": {Data: []byte("version: 1\nrows:\n  - tier: 1\n")},
	}
	problems := reg.CheckFS(fsys)
	if len(problems) != 1 || problems[0].Line != 3 || !strings.Contains(problems[0].Message, "missing required column") {
		t.Fatalf("CheckFS missing required = %+v, want 1 problem at line 3", problems)
	}
}

func ptrVal(v datatable.Value) *datatable.Value { return &v }
