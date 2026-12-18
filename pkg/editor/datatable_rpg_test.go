package editor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const sampleRPGDatabase = `version: 1
classes:
  - id: hero
    name: Hero
    maxLevel: 10
    levelXP: 100
    stats:
      hp:
        - 20
        - 26
    skills:
      - id: slash
        level: 1
actors:
  - id: ren
    name: Ren
    class: hero
    level: 1
skills:
  - id: slash
    name: Slash
    scope: one_enemy
    formula: a.attack * 2 - b.defense
enemies:
  - id: slime
    name: Moss Slime
    hp: 12
    attack: 4
    defense: 1
    experience: 3
    gold: 2
  - id: boar
    name: Thornhide
    hp: 24
    attack: 8
    defense: 2
troops:
  - id: meadow
    members:
      - enemy: slime
        x: 0
        "y": 0
`

func TestDataTableOpensAndEditsRPGDatabaseFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rpg.yaml")
	if err := os.WriteFile(path, []byte(sampleRPGDatabase), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableFile(path); err != nil {
		t.Fatalf("OpenDataTableFile(rpg.yaml): %v", err)
	}
	if got := ed.DataTableRPGCategory(); got != "classes" {
		t.Fatalf("initial DataTableRPGCategory = %q, want classes", got)
	}
	if got := ed.DataTableRPGCategories(); !slices.Equal(got, []string{"classes", "actors", "skills", "enemies", "troops"}) {
		t.Fatalf("DataTableRPGCategories = %v", got)
	}
	// Saving without edits preserves exact bytes.
	unedited, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(unedited, []byte(sampleRPGDatabase)) {
		t.Fatalf("unedited save changed bytes:\ngot:\n%s", unedited)
	}

	// Switch to enemies category, edit slime HP, verify validation refuses hp=0, and verify undo/redo.
	if err := ed.SetDataTableRPGCategory("enemies"); err != nil {
		t.Fatalf("SetDataTableRPGCategory(enemies): %v", err)
	}
	if ed.DataTable().RowCount() != 2 {
		t.Fatalf("enemies RowCount = %d, want 2", ed.DataTable().RowCount())
	}
	if err := ed.SetDataTableCellText(0, "hp", "0"); err == nil {
		t.Fatal("expected hp=0 to be refused by rpgdata validation")
	}
	if err := ed.SetDataTableCellText(0, "hp", "18"); err != nil {
		t.Fatalf("SetDataTableCellText(0, hp, 18): %v", err)
	}
	if !ed.DataTableDirty() {
		t.Fatal("expected DataTableDirty after edit")
	}
	saved, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	db, err := rpgdata.Parse(saved)
	if err != nil {
		t.Fatalf("saved RPG YAML failed rpgdata.Parse: %v", err)
	}
	if db.Enemy("slime").HP != 18 {
		t.Fatalf("slime HP after save = %d, want 18", db.Enemy("slime").HP)
	}
	// Nested fields from other categories survived untouched.
	if db.Class("hero").StatAt("hp", 2) != 26 || len(db.Troops[0].Members) != 1 {
		t.Fatalf("nested fields were lost on save: %+v", db)
	}

	// Undo restores slime HP back to 12.
	ed.Undo()
	undone, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	db, err = rpgdata.Parse(undone)
	if err != nil {
		t.Fatal(err)
	}
	if db.Enemy("slime").HP != 12 {
		t.Fatalf("slime HP after undo = %d, want 12", db.Enemy("slime").HP)
	}

	// Add, move, and delete enemy row.
	idx, err := ed.AddDataTableRow()
	if err != nil || idx != 2 {
		t.Fatalf("AddDataTableRow = %d, %v", idx, err)
	}
	if err := ed.MoveDataTableRow(2, 0); err != nil {
		t.Fatalf("MoveDataTableRow: %v", err)
	}
	if err := ed.DeleteDataTableRow(0); err != nil {
		t.Fatalf("DeleteDataTableRow: %v", err)
	}
	if ed.DataTable().RowCount() != 2 {
		t.Fatalf("RowCount after add/move/delete = %d, want 2", ed.DataTable().RowCount())
	}
}

func TestDataTableOpensPerCategoryRPGFilesAndUI(t *testing.T) {
	const enemiesYAML = `version: 1
enemies:
  - id: goblin
    name: Goblin
    hp: 15
    attack: 5
    defense: 1
    experience: 10
    gold: 4
`
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableYAML("data/enemies.yaml", []byte(enemiesYAML)); err != nil {
		t.Fatalf("OpenDataTableYAML(enemies.yaml): %v", err)
	}
	if got := ed.DataTableRPGCategories(); !slices.Equal(got, []string{"enemies"}) {
		t.Fatalf("single-category file categories = %v, want [enemies]", got)
	}
	if err := ed.SetDataTableCellText(0, "gold", "9"); err != nil {
		t.Fatalf("SetDataTableCellText(gold=9): %v", err)
	}
	out, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	ef, err := rpgdata.ParseEnemies(out)
	if err != nil {
		t.Fatalf("ParseEnemies after edit: %v", err)
	}
	if ef.Enemies[0].Gold != 9 {
		t.Fatalf("goblin gold = %d, want 9", ef.Enemies[0].Gold)
	}

	// Verify category switching buttons render and work in EditorView for a combined database.
	if err := ed.OpenDataTableYAML("data/rpg.yaml", []byte(sampleRPGDatabase)); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	if !app.Exists("id:datatable-rpg-categories") {
		t.Fatal("expected datatable-rpg-categories bar for combined rpgdata file")
	}
	app.Press("id:datatable-rpg-cat-enemies")
	app.Settle()
	if got := ed.DataTableRPGCategory(); got != "enemies" {
		t.Fatalf("category after clicking enemies tab = %q, want enemies", got)
	}

	// Verify Chinese localization translates RPG category tabs.
	ed.SetLanguage(editor.LanguageChinese)
	app.Settle()
	if !app.Exists("text:敌人") || !app.Exists("text:职业") || !app.Exists("text:敌群") {
		t.Fatal("expected localized Chinese RPG category tab labels")
	}
}
