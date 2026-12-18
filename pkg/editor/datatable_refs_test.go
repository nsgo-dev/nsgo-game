package editor_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type testBossRow struct {
	ID string `table:"id,key"`
	HP int    `table:"hp"`
}

type testMonsterRow struct {
	ID string `table:"id,key"`
	HP int    `table:"hp"`
}

type testDungeonRow struct {
	ID       string   `table:"id,key"`
	Boss     string   `table:"boss,ref=bosses"`
	Monsters []string `table:"monster_pool,ref=monsters"`
}

const sampleBossesTable = `# Boss definitions
version: 1
rows:
  - id: owl
    hp: 80
  - id: wyrm
    hp: 400
`

const sampleMonstersTable = `version: 1
rows:
  - id: rat
    hp: 3
  - id: slime
    hp: 5
  - id: bat
    hp: 7
`

const sampleDungeonsTable = `# Dungeon roster
version: 1
rows:
  - id: mine
    boss: owl # night boss
    monster_pool: [rat, slime]
  - id: spire
    boss: wyrm
    monster_pool: [slime, bat]
`

func writeRefTableProject(t *testing.T) (string, string, string, string) {
	t.Helper()
	dir := writeEditorProject(t)
	bossesPath := filepath.Join(dir, "data", "enemy_bosses.yaml")
	monstersPath := filepath.Join(dir, "data", "monsters.yaml")
	dungeonsPath := filepath.Join(dir, "data", "dungeons.yaml")
	if err := os.MkdirAll(filepath.Dir(bossesPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, body := range map[string]string{
		bossesPath:   sampleBossesTable,
		monstersPath: sampleMonstersTable,
		dungeonsPath: sampleDungeonsTable,
	} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, bossesPath, monstersPath, dungeonsPath
}

func registerRefTables(t *testing.T, ed *editor.Editor) {
	t.Helper()
	if err := editor.RegisterNamedDataTableType[testBossRow](ed, "bosses", "data/enemy_bosses.yaml"); err != nil {
		t.Fatalf("RegisterNamedDataTableType(bosses): %v", err)
	}
	if err := editor.RegisterDataTableType[testMonsterRow](ed, "data/monsters.yaml"); err != nil {
		t.Fatalf("RegisterDataTableType(monsters): %v", err)
	}
	if err := editor.RegisterDataTableType[testDungeonRow](ed, "data/dungeons.yaml"); err != nil {
		t.Fatalf("RegisterDataTableType(dungeons): %v", err)
	}
}

func TestDataTableRefPickerAndJumpInUI(t *testing.T) {
	dir, _, _, _ := writeRefTableProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	registerRefTables(t, ed)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/dungeons.yaml"); err != nil {
		t.Fatal(err)
	}

	cols := ed.DataTableColumns()
	if len(cols) != 3 || !cols[0].IsKey || cols[1].RefTable != "bosses" || cols[2].RefTable != "monsters" {
		t.Fatalf("DataTableColumns = %+v", cols)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	// Pick a boss key from the ref picker.
	app.Press("id:datatable-cell-0-boss")
	app.Press("role:option wyrm")
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "boss"); v.Text != "wyrm" {
		t.Fatalf("boss after picker = %+v, want wyrm", v)
	}

	// Append a monster key via the list-ref add picker.
	app.Press("id:datatable-cell-0-monster_pool-add")
	app.Press("role:option bat")
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "monster_pool"); v.Display() != "rat, slime, bat" {
		t.Fatalf("monster_pool after picker = %q, want rat, slime, bat", v.Display())
	}

	// Jump to the referenced boss row (wyrm is row 1 in data/enemy_bosses.yaml).
	app.Press("id:datatable-cell-0-boss-jump")
	app.Settle()
	if got := filepath.Base(ed.DataTablePath()); got != "enemy_bosses.yaml" {
		t.Fatalf("DataTablePath after jump = %q, want enemy_bosses.yaml", got)
	}
	if got := ed.DataTableSelectedRow(); got != 1 {
		t.Fatalf("DataTableSelectedRow after jump = %d, want 1", got)
	}

	// Undo jumps back to dungeons.yaml.
	if !ed.Undo() {
		t.Fatal("Undo after jump failed")
	}
	app.Settle()
	if got := filepath.Base(ed.DataTablePath()); got != "dungeons.yaml" {
		t.Fatalf("DataTablePath after undo jump = %q, want dungeons.yaml", got)
	}

	// Jump from list ref lands on monsters.yaml row 0 (rat).
	app.Press("id:datatable-cell-0-monster_pool-jump")
	app.Settle()
	if got := filepath.Base(ed.DataTablePath()); got != "monsters.yaml" || ed.DataTableSelectedRow() != 0 {
		t.Fatalf("list jump landed on %q row %d, want monsters.yaml row 0", ed.DataTablePath(), ed.DataTableSelectedRow())
	}
}

func TestDataTableKeyRenameOffersAndRewritesReferencesInOneUndoStep(t *testing.T) {
	dir, bossesPath, _, dungeonsPath := writeRefTableProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	registerRefTables(t, ed)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/enemy_bosses.yaml"); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	// Rename primary key "owl" -> "great_owl" in the grid.
	app.Clear("id:datatable-cell-0-id")
	app.Type("id:datatable-cell-0-id", "great_owl")
	app.Submit("id:datatable-cell-0-id")
	app.Settle()

	offer, ok := ed.DataTableKeyRenameOffer()
	if !ok || offer.OldKey != "owl" || offer.NewKey != "great_owl" || offer.RefCount != 1 || len(offer.Files) != 1 || offer.Files[0] != "data/dungeons.yaml" {
		t.Fatalf("DataTableKeyRenameOffer = %+v, %t", offer, ok)
	}
	if !app.Exists("id:datatable-rename-refs-banner") {
		t.Fatal("expected datatable-rename-refs-banner after renaming referenced key")
	}

	// Accept the offer to rewrite references in one undo step.
	app.Press("id:datatable-rename-refs-apply")
	app.Settle()

	if _, ok := ed.DataTableKeyRenameOffer(); ok || app.Exists("id:datatable-rename-refs-banner") {
		t.Fatal("rename offer banner should clear after applying")
	}

	bossesAfter, err := os.ReadFile(bossesPath)
	if err != nil {
		t.Fatal(err)
	}
	dungeonsAfter, err := os.ReadFile(dungeonsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bossesAfter), "  - id: great_owl\n") {
		t.Fatalf("bosses.yaml missing renamed key:\n%s", bossesAfter)
	}
	if n := countChangedLines(sampleBossesTable, string(bossesAfter)); n != 1 {
		t.Fatalf("bosses.yaml changed %d lines, want 1:\n%s", n, bossesAfter)
	}
	if !strings.Contains(string(dungeonsAfter), "    boss: great_owl # night boss\n") {
		t.Fatalf("dungeons.yaml missing rewritten reference or comment:\n%s", dungeonsAfter)
	}
	if n := countChangedLines(sampleDungeonsTable, string(dungeonsAfter)); n != 1 {
		t.Fatalf("dungeons.yaml changed %d lines, want 1:\n%s", n, dungeonsAfter)
	}

	// Validate the entire project directory with Registry.CheckFS: 0 problems!
	reg := datatable.NewRegistry()
	_ = datatable.RegisterNamedRowType[testBossRow](reg, "bosses", "data/enemy_bosses.yaml")
	_ = datatable.RegisterRowType[testMonsterRow](reg, "data/monsters.yaml")
	_ = datatable.RegisterRowType[testDungeonRow](reg, "data/dungeons.yaml")
	if probs := reg.CheckFS(os.DirFS(dir)); len(probs) != 0 {
		t.Fatalf("CheckFS after rename rewrite = %+v, want clean", probs)
	}

	// A SINGLE Undo restores BOTH bosses.yaml (in memory and on disk) and dungeons.yaml byte-for-byte!
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "id"); v.Text != "owl" {
		t.Fatalf("in-memory boss id after single Undo = %+v, want owl", v)
	}
	bossesUndone, _ := os.ReadFile(bossesPath)
	dungeonsUndone, _ := os.ReadFile(dungeonsPath)
	if !bytes.Equal(bossesUndone, []byte(sampleBossesTable)) {
		t.Fatalf("bosses.yaml not restored byte-for-byte on Undo:\n%s", bossesUndone)
	}
	if !bytes.Equal(dungeonsUndone, []byte(sampleDungeonsTable)) {
		t.Fatalf("dungeons.yaml not restored byte-for-byte on Undo:\n%s", dungeonsUndone)
	}

	// A SINGLE Redo re-applies BOTH!
	if !ed.Redo() {
		t.Fatal("Redo failed")
	}
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "id"); v.Text != "great_owl" {
		t.Fatalf("in-memory boss id after single Redo = %+v, want great_owl", v)
	}
	dungeonsRedone, _ := os.ReadFile(dungeonsPath)
	if !bytes.Equal(dungeonsRedone, dungeonsAfter) {
		t.Fatalf("dungeons.yaml not restored on Redo:\n%s", dungeonsRedone)
	}
}

func TestDataTableKeyRenameListAndIntegerRefsAndDuplicateKeyRefusal(t *testing.T) {
	dir, _, monstersPath, dungeonsPath := writeRefTableProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	registerRefTables(t, ed)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/monsters.yaml"); err != nil {
		t.Fatal(err)
	}

	// Duplicate primary key edit is refused.
	if err := ed.SetDataTableCellText(0, "id", "slime"); !errors.Is(err, datatable.ErrDuplicateKey) {
		t.Fatalf("duplicate key edit error = %v, want ErrDuplicateKey", err)
	}

	// AddDataTableRow on a keyed table chooses unique default keys so repeated adds succeed.
	idx1, err := ed.AddDataTableRow()
	if err != nil || idx1 != 3 {
		t.Fatalf("AddDataTableRow #1 = %d, %v", idx1, err)
	}
	idx2, err := ed.AddDataTableRow()
	if err != nil || idx2 != 4 {
		t.Fatalf("AddDataTableRow #2 = %d, %v", idx2, err)
	}
	ed.Undo()
	ed.Undo()

	// Rename "slime" -> "ooze" directly with rewriteRefs=true (referenced in TWO list cells in dungeons.yaml!).
	if err := ed.RenameDataTableKey(1, "ooze", true); err != nil {
		t.Fatalf("RenameDataTableKey: %v", err)
	}
	dungeonsAfter, _ := os.ReadFile(dungeonsPath)
	if !strings.Contains(string(dungeonsAfter), "monster_pool: [rat, ooze]") || !strings.Contains(string(dungeonsAfter), "monster_pool: [ooze, bat]") {
		t.Fatalf("list references not rewritten:\n%s", dungeonsAfter)
	}
	// Single Undo restores both monsters.yaml and dungeons.yaml!
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	monstersUndone, _ := os.ReadFile(monstersPath)
	dungeonsUndone, _ := os.ReadFile(dungeonsPath)
	if !bytes.Equal(monstersUndone, []byte(sampleMonstersTable)) || !bytes.Equal(dungeonsUndone, []byte(sampleDungeonsTable)) {
		t.Fatalf("Undo did not restore original bytes")
	}

	// Dismissing an offer keeps the key edit and clears the offer.
	if err := ed.SetDataTableCellText(1, "id", "gel"); err != nil {
		t.Fatalf("SetDataTableCellText: %v", err)
	}
	if _, ok := ed.DataTableKeyRenameOffer(); !ok {
		t.Fatal("expected rename offer for slime -> gel")
	}
	ed.DismissDataTableKeyRenameOffer()
	if _, ok := ed.DataTableKeyRenameOffer(); ok {
		t.Fatal("offer not cleared after DismissDataTableKeyRenameOffer")
	}
	if v, _ := ed.DataTable().Cell(1, "id"); v.Text != "gel" {
		t.Fatalf("key edit lost after dismiss: %+v", v)
	}

	// Integer primary keys and integer scalar/list references preserve numeric YAML encoding.
	type intItem struct {
		ID   int    `table:"id,key"`
		Name string `table:"name"`
	}
	type intDrop struct {
		ID    int   `table:"id,key"`
		Main  int   `table:"main,ref=int_items"`
		Bonus []int `table:"bonus,ref=int_items"`
	}
	intItemsPath := filepath.Join(dir, "data", "int_items.yaml")
	intDropsPath := filepath.Join(dir, "data", "int_drops.yaml")
	if err := os.WriteFile(intItemsPath, []byte("version: 1\nrows:\n  - id: 1\n    name: Potion\n  - id: 2\n    name: Ether\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(intDropsPath, []byte("version: 1\nrows:\n  - id: 10\n    main: 1\n    bonus: [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := editor.RegisterDataTableType[intItem](ed, "data/int_items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := editor.RegisterDataTableType[intDrop](ed, "data/int_drops.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/int_items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.RenameDataTableKey(0, "42", true); err != nil {
		t.Fatalf("RenameDataTableKey(int): %v", err)
	}
	dropsRaw, _ := os.ReadFile(intDropsPath)
	drops, err := datatable.LoadYAML[intDrop](intDropsPath, dropsRaw)
	if err != nil {
		t.Fatalf("LoadYAML after int key rename: %v\n%s", err, dropsRaw)
	}
	if len(drops) != 1 || drops[0].Main != 42 || len(drops[0].Bonus) != 2 || drops[0].Bonus[0] != 42 || drops[0].Bonus[1] != 2 {
		t.Fatalf("loaded drops after int key rename = %+v", drops)
	}
}

func TestDataTableAddRowConstrainedKeyFailsFast(t *testing.T) {
	type enumKeyRow struct {
		ID string `table:"id,key" schema:"required,enum=alpha|beta"`
	}
	type boundedIntKeyRow struct {
		ID int `table:"id,key" schema:"minimum=1,maximum=1"`
	}

	t.Run("string enum constraint", func(t *testing.T) {
		ed, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		if err := editor.RegisterDataTableType[enumKeyRow](ed, "enum.yaml"); err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenDataTableYAML("enum.yaml", []byte("version: 1\nrows:\n  - id: alpha\n")); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.AddDataTableRow(); !errors.Is(err, datatable.ErrConstraint) {
			t.Fatalf("AddDataTableRow error = %v, want ErrConstraint", err)
		}
	})

	t.Run("bounded integer range exhausted", func(t *testing.T) {
		ed, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		if err := editor.RegisterDataTableType[boundedIntKeyRow](ed, "bounded.yaml"); err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenDataTableYAML("bounded.yaml", []byte("version: 1\nrows:\n  - id: 1\n")); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.AddDataTableRow(); !errors.Is(err, datatable.ErrConstraint) {
			t.Fatalf("AddDataTableRow error = %v, want ErrConstraint", err)
		}
	})
}

func TestDataTableKeyRenameIgnoresUnrelatedBrokenTableAndHandlesPreSavedUndo(t *testing.T) {
	type questRow struct {
		ID   string `table:"id,key"`
		Item string `table:"item,ref=items"`
	}

	dir, bossesPath, _, dungeonsPath := writeRefTableProject(t)
	// Write a broken unrelated YAML file that references "items" (not "bosses").
	brokenQuestPath := filepath.Join(dir, "data", "quests.yaml")
	if err := os.WriteFile(brokenQuestPath, []byte("version: 1\nrows: [unterminated\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	registerRefTables(t, ed)
	if err := editor.RegisterDataTableType[questRow](ed, "data/quests.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/enemy_bosses.yaml"); err != nil {
		t.Fatal(err)
	}

	// Rename key, then save the open table BEFORE accepting "Rewrite References".
	if err := ed.SetDataTableCellText(0, "id", "great_owl"); err != nil {
		t.Fatalf("SetDataTableCellText: %v", err)
	}
	if err := ed.SaveDataTableFile(bossesPath); err != nil {
		t.Fatalf("SaveDataTableFile: %v", err)
	}
	if err := ed.ApplyDataTableKeyRenameRefs(); err != nil {
		t.Fatalf("ApplyDataTableKeyRenameRefs: %v", err)
	}

	// Single Undo must revert BOTH enemy_bosses.yaml and dungeons.yaml on disk consistently.
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	bossesUndone, err := os.ReadFile(bossesPath)
	if err != nil {
		t.Fatal(err)
	}
	dungeonsUndone, err := os.ReadFile(dungeonsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bossesUndone, []byte(sampleBossesTable)) {
		t.Fatalf("bosses.yaml not reverted on Undo after pre-save:\n%s", bossesUndone)
	}
	if !bytes.Equal(dungeonsUndone, []byte(sampleDungeonsTable)) {
		t.Fatalf("dungeons.yaml not reverted on Undo after pre-save:\n%s", dungeonsUndone)
	}
}
