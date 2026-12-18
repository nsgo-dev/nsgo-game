package editor_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type pasteEnemyRow struct {
	ID       string        `table:"enemy_id,key" schema:"required,minLength=1"`
	Name     string        `table:"display_name"`
	HP       int           `table:"hp" schema:"minimum=1"`
	Speed    float64       `table:"move_speed"`
	Boss     bool          `table:"is_boss"`
	Tags     []string      `table:"tags"`
	Cooldown time.Duration `table:"cooldown"`
}

func TestParseAndFormatDataTableTSV(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want [][]string
	}{
		{
			name: "empty",
			in:   "",
			want: nil,
		},
		{
			name: "simple CRLF with trailing newline",
			in:   "goblin\t45\t3.5\r\ndragon\t1200\t6.25\r\n",
			want: [][]string{
				{"goblin", "45", "3.5"},
				{"dragon", "1200", "6.25"},
			},
		},
		{
			name: "quoted tabs, embedded newlines, and escaped quotes",
			in:   "\"Cave\tGoblin\"\t\"Line 1\nLine 2\"\t\"Line A\r\nLine B\"\t\"He said \"\"boo\"\"\"\n",
			want: [][]string{
				{"Cave\tGoblin", "Line 1\nLine 2", "Line A\nLine B", `He said "boo"`},
			},
		},
		{
			name: "ragged rows and trailing empty cells",
			in:   "a\tb\tc\nd\te\nf\t\n",
			want: [][]string{
				{"a", "b", "c"},
				{"d", "e"},
				{"f", ""},
			},
		},
		{
			name: "middle blank line preserved",
			in:   "first\n\nthird\n",
			want: [][]string{
				{"first"},
				{""},
				{"third"},
			},
		},
		{
			name: "utf8 BOM stripped",
			in:   "\xef\xbb\xbfid\thp\ngoblin\t45\n",
			want: [][]string{
				{"id", "hp"},
				{"goblin", "45"},
			},
		},
		{
			name: "CR-only row endings and bare quote in unquoted field",
			in:   "a\t3\" pipe\rb\t4\r",
			want: [][]string{
				{"a", `3" pipe`},
				{"b", "4"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := editor.ParseDataTableTSV(tc.in)
			if err != nil {
				t.Fatalf("ParseDataTableTSV: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseDataTableTSV = %#v, want %#v", got, tc.want)
			}
			if len(got) > 0 {
				formatted := editor.FormatDataTableTSV(got)
				roundTripped, err := editor.ParseDataTableTSV(formatted)
				if err != nil {
					t.Fatalf("round-trip ParseDataTableTSV(%q): %v", formatted, err)
				}
				if !reflect.DeepEqual(roundTripped, got) {
					t.Fatalf("round-trip = %#v, want %#v (formatted=%q)", roundTripped, got, formatted)
				}
			}
		})
	}

	// Malformed quoted fields return clear errors.
	for _, bad := range []struct {
		name string
		in   string
		want string
	}{
		{"unterminated quote", "a\t\"unterminated", "unterminated quoted field"},
		{"garbage after closing quote", "\"abc\"x\t1", "unexpected character"},
	} {
		t.Run(bad.name, func(t *testing.T) {
			_, err := editor.ParseDataTableTSV(bad.in)
			if err == nil || !strings.Contains(err.Error(), bad.want) {
				t.Fatalf("ParseDataTableTSV(%q) err = %v, want substring %q", bad.in, err, bad.want)
			}
		})
	}
}

func TestDataTableTSVPastePreviewRefusalAndOneStepUndo(t *testing.T) {
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.RegisterDataTableType[pasteEnemyRow](ed, "data/enemies.yaml"); err != nil {
		t.Fatalf("RegisterDataTableType: %v", err)
	}
	if err := ed.OpenDataTableYAML("data/enemies.yaml", []byte(sampleEnemiesTable)); err != nil {
		t.Fatalf("OpenDataTableYAML: %v", err)
	}

	// 1. Paste with invalid cells (bad int + schema minimum=1 violation) shows preview and refuses Apply.
	ed.SetDataTableSelectedCell(0, "hp")
	badTSV := "not-a-num\t4.0\n0\t5.0\n"
	preview, err := ed.PreviewDataTablePasteTSV(badTSV)
	if err != nil {
		t.Fatalf("PreviewDataTablePasteTSV: %v", err)
	}
	if preview.RowCount != 2 || preview.ColCount != 2 || preview.UpdatedRows != 2 || preview.AddedRows != 0 {
		t.Fatalf("preview dims = %+v, want 2x2 updating 2 rows", preview)
	}
	if preview.Valid() || preview.InvalidCount() != 2 {
		t.Fatalf("preview.Valid=%v InvalidCount=%d, want false / 2", preview.Valid(), preview.InvalidCount())
	}
	var ce *datatable.CellError
	if !errors.As(preview.Cells[0].Err, &ce) || ce.Row != 1 || ce.Field != "hp" {
		t.Fatalf("cell 0 err = %v, want CellError row 1 hp", preview.Cells[0].Err)
	}
	if !errors.As(preview.Cells[2].Err, &ce) || ce.Row != 2 || ce.Field != "hp" || !errors.Is(ce, datatable.ErrConstraint) {
		t.Fatalf("cell 2 err = %v, want ErrConstraint CellError row 2 hp", preview.Cells[2].Err)
	}
	if err := ed.ApplyDataTablePaste(); err == nil {
		t.Fatal("ApplyDataTablePaste succeeded with invalid cells")
	}
	// Document must be byte-for-byte unchanged after refusal.
	raw, err := ed.SaveDataTableYAML()
	if err != nil || !bytes.Equal(raw, []byte(sampleEnemiesTable)) {
		t.Fatalf("refused paste altered document bytes: err=%v", err)
	}

	// 2. Paste exceeding table width is refused.
	tooWide, err := ed.PreviewDataTablePasteAt(0, "cooldown", "1s\textra")
	if err != nil {
		t.Fatalf("PreviewDataTablePasteAt too wide: %v", err)
	}
	if tooWide.Valid() || ed.ApplyDataTablePaste() == nil {
		t.Fatal("expected out-of-width paste to be invalid and refused")
	}

	// 3. Paste creating a duplicate primary key is refused.
	dupKey, err := ed.PreviewDataTablePasteAt(1, "enemy_id", "goblin\n")
	if err != nil {
		t.Fatalf("PreviewDataTablePasteAt duplicate key: %v", err)
	}
	if dupKey.Valid() || ed.ApplyDataTablePaste() == nil {
		t.Fatal("expected duplicate primary key paste to be refused")
	}
	ed.CancelDataTablePaste()

	// 4. Valid ragged TSV starting at row 2 (slime) updates row 2 and appends 2 new rows in one undo step.
	// Row 2 has only 3 pasted cells (leaving move_speed..cooldown intact); rows 3 and 4 are newly added.
	validTSV := strings.Join([]string{
		"slime\tKing Slime\t95",
		"orc\t\"Orc\tGuard\"\t120\t2.5\tfalse\tmelee, brute\t750ms",
		"lich\t\"Dark\nLich\"\t800\t4.0\ttrue\tundead, boss\t1.5s",
	}, "\n") + "\n"

	preview, err = ed.PreviewDataTablePasteAt(2, "enemy_id", validTSV)
	if err != nil {
		t.Fatalf("PreviewDataTablePasteAt valid: %v", err)
	}
	if !preview.Valid() {
		t.Fatalf("expected valid preview, got invalid=%d cells=%+v rowErrs=%v", preview.InvalidCount(), preview.Cells, preview.RowErrors)
	}
	if preview.RowCount != 3 || preview.ColCount != 7 || preview.UpdatedRows != 1 || preview.AddedRows != 2 {
		t.Fatalf("preview summary = %+v, want 3x7 updating 1 and adding 2", preview)
	}
	if err := ed.ApplyDataTablePaste(); err != nil {
		t.Fatalf("ApplyDataTablePaste: %v", err)
	}
	if _, open := ed.DataTablePastePreview(); open {
		t.Fatal("paste preview should close after apply")
	}

	doc := ed.DataTable()
	if doc.RowCount() != 5 {
		t.Fatalf("RowCount = %d, want 5", doc.RowCount())
	}
	// Ragged row 2 updated name/hp while keeping move_speed=1.5 untouched.
	if v, _ := doc.Cell(2, "display_name"); v.Text != "King Slime" {
		t.Fatalf("row 2 display_name = %+v, want King Slime", v)
	}
	if v, _ := doc.Cell(2, "hp"); v.Text != "95" {
		t.Fatalf("row 2 hp = %+v, want 95", v)
	}
	if v, _ := doc.Cell(2, "move_speed"); v.Text != "1.5" {
		t.Fatalf("row 2 move_speed = %+v, want 1.5 preserved", v)
	}
	// Newly appended rows preserve quoted tab and embedded newline.
	if v, _ := doc.Cell(3, "display_name"); v.Text != "Orc\tGuard" {
		t.Fatalf("row 3 display_name = %+v, want quoted tab", v)
	}
	if v, _ := doc.Cell(4, "display_name"); v.Text != "Dark\nLich" {
		t.Fatalf("row 4 display_name = %+v, want embedded newline", v)
	}

	// Emitted YAML loads cleanly with datatable.LoadYAML.
	afterBytes, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatalf("SaveDataTableYAML: %v", err)
	}
	loaded, err := datatable.LoadYAML[pasteEnemyRow]("data/enemies.yaml", afterBytes)
	if err != nil {
		t.Fatalf("LoadYAML after paste: %v\n%s", err, afterBytes)
	}
	if len(loaded) != 5 || loaded[3].ID != "orc" || loaded[4].ID != "lich" {
		t.Fatalf("loaded = %+v", loaded)
	}

	// One Undo step restores exact original bytes and row count.
	if !ed.Undo() {
		t.Fatal("Undo failed")
	}
	undone, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(undone, []byte(sampleEnemiesTable)) {
		t.Fatalf("single Undo did not restore exact original bytes:\n%s", undone)
	}

	// One Redo step restores the entire paste.
	if !ed.Redo() {
		t.Fatal("Redo failed")
	}
	redone, err := ed.SaveDataTableYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(redone, afterBytes) {
		t.Fatalf("single Redo did not restore pasted bytes")
	}
}

func TestDataTableTSVCopyOutRoundTrip(t *testing.T) {
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.RegisterDataTableType[pasteEnemyRow](ed, "data/enemies.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableYAML("data/enemies.yaml", []byte(sampleEnemiesTable)); err != nil {
		t.Fatal(err)
	}

	var clipboard string
	ed.WriteClipboard = func(text string) { clipboard = text }
	ed.ReadClipboard = func(done func(string)) { done(clipboard) }

	// Copy a 2x3 rectangle (rows 0..1, cols display_name..move_speed).
	ed.SetDataTableSelection(editor.DataTableRange{
		StartRow: 0, EndRow: 1,
		StartCol: 1, EndCol: 3,
	})
	copied, err := ed.CopyDataTableTSV()
	if err != nil {
		t.Fatalf("CopyDataTableTSV: %v", err)
	}
	wantRect := "Cave Goblin\t45\t3.5\nAncient Wyrm\t1200\t6.25"
	if copied != wantRect || clipboard != wantRect {
		t.Fatalf("copied = %q (clipboard=%q), want %q", copied, clipboard, wantRect)
	}

	// Paste that clipboard block at row 1, display_name (updating row 1 and adding row 3 with default key? No, row 2 slime!)
	ed.SetDataTableSelectedCell(1, "display_name")
	preview, err := ed.PasteDataTableFromClipboard()
	if err != nil {
		t.Fatalf("PasteDataTableFromClipboard: %v", err)
	}
	if !preview.Valid() || preview.RowCount != 2 || preview.ColCount != 3 || preview.AddedRows != 0 {
		t.Fatalf("round-trip preview = %+v", preview)
	}
	if err := ed.ApplyDataTablePaste(); err != nil {
		t.Fatalf("ApplyDataTablePaste: %v", err)
	}
	if v, _ := ed.DataTable().Cell(1, "hp"); v.Text != "45" {
		t.Fatalf("row 1 hp = %+v, want 45", v)
	}
	if v, _ := ed.DataTable().Cell(2, "display_name"); v.Text != "Ancient Wyrm" {
		t.Fatalf("row 2 display_name = %+v, want Ancient Wyrm", v)
	}

	// Copy whole table when no cell or row is selected.
	ed.SetDataTableSelectedRow(-1)
	whole, err := ed.CopyDataTableTSV()
	if err != nil {
		t.Fatalf("CopyDataTableTSV whole table: %v", err)
	}
	parsedWhole, err := editor.ParseDataTableTSV(whole)
	if err != nil {
		t.Fatalf("ParseDataTableTSV whole: %v", err)
	}
	if len(parsedWhole) != 3 || len(parsedWhole[0]) != 7 {
		t.Fatalf("whole table TSV dims = %dx%d, want 3x7", len(parsedWhole), len(parsedWhole[0]))
	}
}

func TestDataTableTSVPasteAndCopyUI(t *testing.T) {
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := editor.RegisterDataTableType[pasteEnemyRow](ed, "data/enemies.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableYAML("data/enemies.yaml", []byte(sampleEnemiesTable)); err != nil {
		t.Fatal(err)
	}

	var clipboard string
	ed.WriteClipboard = func(text string) { clipboard = text }
	ed.ReadClipboard = func(done func(string)) { done(clipboard) }

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	if !app.Exists("id:datatable-panel") {
		t.Fatal("expected datatable-panel")
	}

	// Focus cell (0, hp) and copy TSV.
	app.Focus("id:datatable-cell-0-hp")
	app.Settle()
	app.Press("id:datatable-copy-tsv")
	app.Settle()
	if clipboard != "45" {
		t.Fatalf("copied cell clipboard = %q, want %q", clipboard, "45")
	}

	// Invalid TSV on clipboard opens preview with invalid notice and disables/refuses Apply.
	clipboard = "bad-hp\n"
	app.Press("id:datatable-paste-tsv")
	app.Settle()
	if !app.Exists("id:datatable-paste-preview") || !app.Exists("id:datatable-paste-invalid") {
		t.Fatal("expected paste preview and invalid warning")
	}
	if !app.Find("id:datatable-paste-apply").Props.Disabled {
		t.Fatal("expected Apply Paste button to be disabled while paste has invalid cells")
	}
	var applyErr error
	app.Post(func() { applyErr = ed.ApplyDataTablePaste() })
	app.Settle()
	if applyErr == nil {
		t.Fatal("expected ApplyDataTablePaste to refuse invalid preview")
	}
	if v, _ := ed.DataTable().Cell(0, "hp"); v.Text != "45" {
		t.Fatalf("refused UI apply changed hp to %+v", v)
	}
	app.Press("id:datatable-paste-cancel")
	app.Settle()
	if app.Exists("id:datatable-paste-preview") {
		t.Fatal("Cancel did not dismiss paste preview")
	}

	// Valid TSV on clipboard starting at row 2 enemy_id updates row 2 and appends a 4th row.
	app.Post(func() { ed.SetDataTableSelectedCell(2, "enemy_id") })
	app.Settle()
	clipboard = "slime\tSuper Slime\t55\nimp\tFire Imp\t35\t4.0\tfalse\tfire\t400ms\n"
	app.Press("id:datatable-paste-tsv")
	app.Settle()
	if !app.Exists("id:datatable-paste-preview") {
		t.Fatal("expected valid paste preview")
	}
	app.Press("id:datatable-paste-apply")
	app.Settle()
	if app.Exists("id:datatable-paste-preview") {
		t.Fatal("Apply did not dismiss paste preview")
	}
	if ed.DataTable().RowCount() != 4 {
		t.Fatalf("RowCount after UI paste apply = %d, want 4", ed.DataTable().RowCount())
	}
	if v, _ := ed.DataTable().Cell(3, "enemy_id"); v.Text != "imp" {
		t.Fatalf("row 3 enemy_id = %+v, want imp", v)
	}

	// One Undo restores exact original 3 rows.
	undoInUI(app, ed)
	app.Settle()
	if ed.DataTable().RowCount() != 3 {
		t.Fatalf("RowCount after UI Undo = %d, want 3", ed.DataTable().RowCount())
	}
}

func TestDataTableTSVEdgeGuards(t *testing.T) {
	// Nil receiver must return ErrNoDataTable instead of panicking.
	var nilEd *editor.Editor
	if _, err := nilEd.PreviewDataTablePasteAt(0, "hp", "10"); !errors.Is(err, editor.ErrNoDataTable) {
		t.Fatalf("nil PreviewDataTablePasteAt err = %v, want ErrNoDataTable", err)
	}
	if _, err := nilEd.PreviewDataTablePasteTSV("10"); !errors.Is(err, editor.ErrNoDataTable) {
		t.Fatalf("nil PreviewDataTablePasteTSV err = %v, want ErrNoDataTable", err)
	}
	if _, err := nilEd.PasteDataTableFromClipboard(); !errors.Is(err, editor.ErrNoDataTable) {
		t.Fatalf("nil PasteDataTableFromClipboard err = %v, want ErrNoDataTable", err)
	}
	if err := nilEd.ApplyDataTablePaste(); !errors.Is(err, editor.ErrNoDataTable) {
		t.Fatalf("nil ApplyDataTablePaste err = %v, want ErrNoDataTable", err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableYAML("data/enemies.yaml", []byte(sampleEnemiesTable)); err != nil {
		t.Fatal(err)
	}

	// Negative row anchor must be rejected rather than silently clamping to row 0.
	if _, err := ed.PreviewDataTablePasteAt(-1, "hp", "10"); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("negative row anchor err = %v, want out of range error", err)
	}

	// Registering a RowType while a paste preview is open must clear the stale preview.
	if _, err := ed.PreviewDataTablePasteAt(0, "hp", "0"); err != nil {
		t.Fatalf("PreviewDataTablePasteAt untyped: %v", err)
	}
	if _, open := ed.DataTablePastePreview(); !open {
		t.Fatal("expected paste preview to be open before RegisterDataTableType")
	}
	if err := editor.RegisterDataTableType[pasteEnemyRow](ed, "data/enemies.yaml"); err != nil {
		t.Fatalf("RegisterDataTableType: %v", err)
	}
	if _, open := ed.DataTablePastePreview(); open {
		t.Fatal("RegisterDataTableType should clear stale paste preview")
	}
}
