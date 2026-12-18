package datatable_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

type skillRow struct {
	ID      string       `table:"id,key"`
	Base    float64      `table:"base"`
	Damage  *expr.Expr   `table:"damage,expr,vars=base|level|atk"`
	Unlock  *expr.Expr   `table:"unlock,expr,vars=level|has_key:bool|class:string"`
	Bonuses []*expr.Expr `table:"bonuses,vars=level"`
}

func TestExprColumnYAMLCSVJSONAndRoundTrip(t *testing.T) {
	const yamlSrc = `version: 1
rows:
  - id: fireball
    base: 20
    damage: base * 2 + level * 5 + floor(atk * 0.5)
    unlock: level >= 3 && (has_key || class == "mage")
    bonuses: [level * 2, "clamp(level, 1, 5)"]
  - id: slash
    base: 10
    damage: 15
    unlock: true
    bonuses: []
  - id: wait
    base: 0
    damage: null
    unlock: null
    bonuses: []
`
	rows, err := datatable.LoadYAML[skillRow]("skills.yaml", []byte(yamlSrc))
	if err != nil {
		t.Fatalf("LoadYAML: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("len(rows) = %d, want 3", len(rows))
	}

	env := &expr.Env{Vars: func(name string) (expr.Value, bool) {
		switch name {
		case "base":
			return expr.Number(rows[0].Base), true
		case "level":
			return expr.Number(4), true
		case "atk":
			return expr.Number(15), true
		case "has_key":
			return expr.Bool(false), true
		case "class":
			return expr.String("mage"), true
		}
		return expr.Value{}, false
	}}

	dmg, err := rows[0].Damage.Number(env)
	if err != nil || dmg != 67 {
		t.Fatalf("fireball damage = (%v, %v), want 67", dmg, err)
	}
	ok, err := rows[0].Unlock.Bool(env)
	if err != nil || !ok {
		t.Fatalf("fireball unlock = (%v, %v), want true", ok, err)
	}
	if len(rows[0].Bonuses) != 2 {
		t.Fatalf("fireball bonuses len = %d, want 2", len(rows[0].Bonuses))
	}
	if b0, err := rows[0].Bonuses[0].Number(env); err != nil || b0 != 8 {
		t.Fatalf("fireball bonuses[0] = (%v, %v), want 8", b0, err)
	}
	if b1, err := rows[0].Bonuses[1].Number(env); err != nil || b1 != 4 {
		t.Fatalf("fireball bonuses[1] = (%v, %v), want 4", b1, err)
	}

	if d1, err := rows[1].Damage.Number(env); err != nil || d1 != 15 {
		t.Fatalf("slash damage = (%v, %v), want 15", d1, err)
	}
	if u1, err := rows[1].Unlock.Bool(env); err != nil || !u1 {
		t.Fatalf("slash unlock = (%v, %v), want true", u1, err)
	}
	if rows[2].Damage != nil || rows[2].Unlock != nil {
		t.Fatalf("wait nil expressions = (%v, %v), want nil", rows[2].Damage, rows[2].Unlock)
	}

	// Deterministic round-trip through MarshalYAML -> LoadYAML -> MarshalYAML.
	encoded1, err := datatable.MarshalYAML(rows)
	if err != nil {
		t.Fatalf("MarshalYAML(1): %v", err)
	}
	reloaded, err := datatable.LoadYAML[skillRow]("skills.yaml", encoded1)
	if err != nil {
		t.Fatalf("LoadYAML(round-trip): %v", err)
	}
	encoded2, err := datatable.MarshalYAML(reloaded)
	if err != nil {
		t.Fatalf("MarshalYAML(2): %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded1, encoded2)
	}

	// CSV loading with empty cell -> nil and valid formula -> *expr.Expr.
	const csvSrc = "id,base,damage,unlock\nfireball,20,base * 2 + level,level >= 2\nwait,0,,\n"
	csvRows, err := datatable.LoadCSV[skillRow]("skills.csv", []byte(csvSrc))
	if err != nil {
		t.Fatalf("LoadCSV: %v", err)
	}
	if got, err := csvRows[0].Damage.Number(env); err != nil || got != 44 {
		t.Fatalf("csv fireball damage = (%v, %v), want 44", got, err)
	}
	if csvRows[1].Damage != nil || csvRows[1].Unlock != nil {
		t.Fatalf("csv wait empty exprs = (%v, %v), want nil", csvRows[1].Damage, csvRows[1].Unlock)
	}

	// JSON loading with string, number, bool, and null cells.
	const jsonSrc = `[{"id":"fireball","base":20,"damage":"base + level","unlock":true},{"id":"wait","base":0,"damage":null}]`
	jsonRows, err := datatable.LoadJSON[skillRow]("skills.json", []byte(jsonSrc))
	if err != nil {
		t.Fatalf("LoadJSON: %v", err)
	}
	if got, err := jsonRows[0].Damage.Number(env); err != nil || got != 24 {
		t.Fatalf("json fireball damage = (%v, %v), want 24", got, err)
	}
	if jsonRows[1].Damage != nil {
		t.Fatalf("json wait damage = %v, want nil", jsonRows[1].Damage)
	}
}

func TestExprColumnErrorsReportFileLineAndColumn(t *testing.T) {
	t.Run("YAML quoted syntax error", func(t *testing.T) {
		// Line 4: `    damage: "base + )"` -> opening quote at col 13, ')' is pos 8 -> col 21.
		const src = "version: 1\nrows:\n  - id: fireball\n    damage: \"base + )\"\n"
		_, err := datatable.LoadYAML[skillRow]("skills.yaml", []byte(src))
		if err == nil {
			t.Fatal("LoadYAML succeeded, want error")
		}
		var le *loaderr.Error
		if !errors.As(err, &le) {
			t.Fatalf("err = %T %v, want *loaderr.Error", err, err)
		}
		if le.File != "skills.yaml" || le.Line != 4 || le.Column != 21 {
			t.Fatalf("location = %s:%d:%d, want skills.yaml:4:21 (err=%v)", le.File, le.Line, le.Column, err)
		}
		var ce *datatable.CellError
		if !errors.As(err, &ce) || ce.Row != 1 || ce.Field != "damage" {
			t.Fatalf("CellError = %+v, want row 1 field damage", ce)
		}
		var pe *expr.ParseError
		if !errors.As(err, &pe) || pe.Pos != 8 {
			t.Fatalf("ParseError = %+v, want Pos 8", pe)
		}
	})

	t.Run("YAML plain unknown variable", func(t *testing.T) {
		// Line 4: `    damage: base + typo` -> plain scalar starts at col 13, "typo" is pos 8 -> col 20.
		const src = "version: 1\nrows:\n  - id: fireball\n    damage: base + typo\n"
		_, err := datatable.LoadYAML[skillRow]("skills.yaml", []byte(src))
		if err == nil {
			t.Fatal("LoadYAML succeeded, want error")
		}
		var le *loaderr.Error
		if !errors.As(err, &le) || le.File != "skills.yaml" || le.Line != 4 || le.Column != 20 {
			t.Fatalf("location = %+v, want skills.yaml:4:20 (err=%v)", le, err)
		}
		if !strings.Contains(err.Error(), `unknown variable "typo"`) {
			t.Fatalf("err = %v, want unknown variable message", err)
		}
	})

	t.Run("YAML type mismatch", func(t *testing.T) {
		const src = "version: 1\nrows:\n  - id: fireball\n    unlock: level + has_key\n"
		_, err := datatable.LoadYAML[skillRow]("skills.yaml", []byte(src))
		if err == nil {
			t.Fatal("LoadYAML succeeded, want type mismatch error")
		}
		var pe *expr.ParseError
		if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "numbers") {
			t.Fatalf("err = %v, want numeric type error", err)
		}
	})

	t.Run("YAML cost limit", func(t *testing.T) {
		long := strings.Repeat("1 + ", expr.MaxNodes) + "1"
		src := "version: 1\nrows:\n  - id: fireball\n    damage: " + long + "\n"
		_, err := datatable.LoadYAML[skillRow]("skills.yaml", []byte(src))
		if !errors.Is(err, expr.ErrCostLimit) {
			t.Fatalf("err = %v, want ErrCostLimit", err)
		}
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Line != 4 || le.Column != 13 {
			t.Fatalf("location = %+v, want line 4 col 13", le)
		}
	})

	t.Run("CSV position", func(t *testing.T) {
		const src = "id,base,damage\nfireball,20,base + typo\n"
		_, err := datatable.LoadCSV[skillRow]("skills.csv", []byte(src))
		if err == nil {
			t.Fatal("LoadCSV succeeded, want error")
		}
		var le *loaderr.Error
		// Row 2: "fireball,20," is 12 bytes, damage starts at col 13, "typo" is pos 8 -> col 20.
		if !errors.As(err, &le) || le.File != "skills.csv" || le.Line != 2 || le.Column != 20 {
			t.Fatalf("CSV location = %+v, want skills.csv:2:20 (err=%v)", le, err)
		}
	})

	t.Run("JSON position", func(t *testing.T) {
		const src = "[\n  {\n    \"id\": \"fireball\",\n    \"damage\": \"base + typo\"\n  }\n]\n"
		_, err := datatable.LoadJSON[skillRow]("skills.json", []byte(src))
		if err == nil {
			t.Fatal("LoadJSON succeeded, want error")
		}
		var le *loaderr.Error
		if !errors.As(err, &le) || le.File != "skills.json" || le.Line != 4 || le.Column < 1 {
			t.Fatalf("JSON location = %+v, want skills.json:4:col (err=%v)", le, err)
		}
	})
}

func TestExprColumnRowTypeCheckFSAndSchema(t *testing.T) {
	rt, err := datatable.RowTypeFor[skillRow]()
	if err != nil {
		t.Fatalf("RowTypeFor: %v", err)
	}
	spec, ok := rt.Column("damage")
	if !ok || spec.Kind != datatable.KindExpr || spec.Kind.String() != "expr" || !spec.Nullable {
		t.Fatalf("damage ColumnSpec = (%+v, %v), want KindExpr nullable", spec, ok)
	}

	// ParseCellText validates against the column's declared vars.
	v, err := rt.ParseCellText("skills.yaml", 0, "damage", "base * 2 + level")
	if err != nil || v.Kind != datatable.KindExpr || v.Text != "base * 2 + level" {
		t.Fatalf("ParseCellText(valid) = (%+v, %v)", v, err)
	}
	if _, err := rt.ParseCellText("skills.yaml", 0, "damage", "base + nope"); err == nil {
		t.Fatal("ParseCellText(unknown var) succeeded, want error")
	}
	if v, err := rt.ParseCellText("skills.yaml", 0, "damage", ""); err != nil || v.Kind != datatable.KindNull {
		t.Fatalf("ParseCellText(empty nullable) = (%+v, %v), want KindNull", v, err)
	}

	// Registry.CheckFS reports exact file, line, and column for bad expression cells.
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[skillRow](reg, "data/skills.yaml"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"data/skills.yaml": &fstest.MapFile{
			Data: []byte("version: 1\nrows:\n  - id: fireball\n    damage: base + typo\n"),
		},
	}
	problems := reg.CheckFS(fsys)
	if len(problems) != 1 {
		t.Fatalf("CheckFS problems = %+v, want 1", problems)
	}
	if problems[0].File != "data/skills.yaml" || problems[0].Line != 4 || problems[0].Column != 20 {
		t.Fatalf("CheckFS problem = %+v, want data/skills.yaml:4:20", problems[0])
	}

	// Schema[skillRow] generates valid JSON Schema with string/null for *expr.Expr.
	schema, err := datatable.Schema[skillRow](jsonschema.Options{Title: "Skills"})
	if err != nil {
		t.Fatalf("Schema[skillRow]: %v", err)
	}
	raw, err := schema.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if !strings.Contains(string(raw), `"damage"`) {
		t.Fatalf("schema JSON missing damage column: %s", raw)
	}
}

func TestExprColumnTagValidation(t *testing.T) {
	type badExprField struct {
		Name string `table:"name,expr"`
	}
	if _, err := datatable.LoadYAML[badExprField]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("expr tag on string field succeeded")
	}

	type badVarsField struct {
		Name string `table:"name,vars=atk"`
	}
	if _, err := datatable.LoadYAML[badVarsField]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("vars tag on string field succeeded")
	}

	type badVarsKind struct {
		Formula *expr.Expr `table:"formula,vars=atk:float"`
	}
	if _, err := datatable.LoadYAML[badVarsKind]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("unknown var kind succeeded")
	}

	type badVarsDup struct {
		Formula *expr.Expr `table:"formula,vars=atk|atk"`
	}
	if _, err := datatable.LoadYAML[badVarsDup]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("duplicate var name succeeded")
	}

	type badVarsEmpty struct {
		Formula *expr.Expr `table:"formula,vars="`
	}
	if _, err := datatable.LoadYAML[badVarsEmpty]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("empty vars succeeded")
	}

	type badIgnored struct {
		Formula *expr.Expr `table:"-,expr"`
	}
	if _, err := datatable.LoadYAML[badIgnored]("a.yaml", []byte("version: 1\nrows: []\n")); err == nil {
		t.Fatal("ignored field with expr tag succeeded")
	}
}

func TestExprColumnWithSchemaConstraints(t *testing.T) {
	type constrainedSkill struct {
		ID      string       `table:"id,key" schema:"required,minLength=1"`
		Damage  *expr.Expr   `table:"damage,expr,vars=base|level" schema:"required,minLength=3"`
		Bonuses []*expr.Expr `table:"bonuses,vars=level" schema:"minItems=1,maxItems=2"`
	}

	const validYAML = `version: 1
rows:
  - id: fireball
    damage: base + level
    bonuses: [level * 2]
`
	rows, err := datatable.LoadYAML[constrainedSkill]("skills.yaml", []byte(validYAML))
	if err != nil || len(rows) != 1 {
		t.Fatalf("LoadYAML(valid) = (%d rows, %v), want 1 row", len(rows), err)
	}

	// Missing required expression column fails with ErrConstraint.
	const missingRequired = `version: 1
rows:
  - id: fireball
    bonuses: [level * 2]
`
	if _, err := datatable.LoadYAML[constrainedSkill]("skills.yaml", []byte(missingRequired)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("missing required expr err = %v, want ErrConstraint", err)
	}

	// Short expression violates minLength constraint.
	const shortExpr = `version: 1
rows:
  - id: fireball
    damage: "1"
    bonuses: [level * 2]
`
	if _, err := datatable.LoadYAML[constrainedSkill]("skills.yaml", []byte(shortExpr)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("minLength expr err = %v, want ErrConstraint", err)
	}

	// Slice minItems / maxItems constraints apply to []*expr.Expr.
	const emptyBonuses = `version: 1
rows:
  - id: fireball
    damage: base + level
    bonuses: []
`
	if _, err := datatable.LoadYAML[constrainedSkill]("skills.yaml", []byte(emptyBonuses)); !errors.Is(err, datatable.ErrConstraint) {
		t.Fatalf("minItems []*expr.Expr err = %v, want ErrConstraint", err)
	}

	// CheckFS enforces both expression parsing and schema constraints together.
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[constrainedSkill](reg, "data/skills.yaml"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"data/skills.yaml": &fstest.MapFile{Data: []byte(shortExpr)},
	}
	if problems := reg.CheckFS(fsys); len(problems) != 1 || problems[0].Line != 4 {
		t.Fatalf("CheckFS(shortExpr) = %+v, want 1 problem on line 4", problems)
	}
}
