package editor_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type testItemTextKeyRow struct {
	ID   string   `table:"id,key"`
	Name string   `table:"name,textkey"`
	Desc string   `table:"desc,textkey"`
	Tags []string `table:"tags,textkey"`
}

func writeTextKeyTableProject(t *testing.T) string {
	t.Helper()
	dir := writeEditorProject(t)
	files := map[string]string{
		"locales/en.yaml": `version: 1
locale: en
strings:
  item.potion.name: Small Potion
  item.potion.desc: Restores 25 HP.
  item.elixir.name: Elixir
  item.tag.heal: Healing
  item.tag.rare: Rare
`,
		"locales/zh-Hans.yaml": `version: 1
locale: zh-Hans
strings:
  item.potion.name: 小药水
  item.potion.desc: 恢复25点生命值。
  item.tag.heal: 治疗
`,
		"data/items.yaml": `version: 1
rows:
  - id: potion
    name: item.potion.name
    desc: ""
    tags: [item.tag.heal]
  - id: mystery
    name: item.unknown
    desc: item.elixir.name
    tags: []
`,
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDataTableTextKeyResolutionCompletionsAndUI(t *testing.T) {
	dir := writeTextKeyTableProject(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.SetLanguage(editor.LanguageEnglish)
	if err := editor.RegisterDataTableType[testItemTextKeyRow](ed, "data/items.yaml"); err != nil {
		t.Fatalf("RegisterDataTableType: %v", err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenDataTableProjectFile("data/items.yaml"); err != nil {
		t.Fatal(err)
	}

	cols := ed.DataTableColumns()
	if len(cols) != 4 || cols[0].IsTextKey || !cols[1].IsTextKey || !cols[2].IsTextKey || !cols[3].IsTextKey {
		t.Fatalf("DataTableColumns = %+v, want textkey flags on name, desc, tags", cols)
	}

	// English resolution and completions.
	if got, ok := ed.ResolveDataTableTextKey("item.potion.name"); !ok || got != "Small Potion" {
		t.Fatalf("ResolveDataTableTextKey(en) = %q, %t; want Small Potion, true", got, ok)
	}
	if _, ok := ed.ResolveDataTableTextKey("item.unknown"); ok {
		t.Fatal("ResolveDataTableTextKey(item.unknown) = true, want false")
	}
	allKeys := ed.DataTableTextKeys()
	if len(allKeys) != 5 {
		t.Fatalf("DataTableTextKeys = %+v, want 5 keys", allKeys)
	}
	filtered := ed.DataTableTextKeyCompletions("item.tag.")
	if len(filtered) != 2 || filtered[0].Key != "item.tag.heal" || filtered[1].Key != "item.tag.rare" {
		t.Fatalf("DataTableTextKeyCompletions(item.tag.) = %+v", filtered)
	}

	// Switching editor locale to Chinese resolves via zh-Hans and marks keys missing in zh-Hans as unfound.
	ed.SetLanguage(editor.LanguageChinese)
	if got, ok := ed.ResolveDataTableTextKey("item.potion.name"); !ok || got != "小药水" {
		t.Fatalf("ResolveDataTableTextKey(zh) = %q, %t; want 小药水, true", got, ok)
	}
	if _, ok := ed.ResolveDataTableTextKey("item.elixir.name"); ok {
		t.Fatal("ResolveDataTableTextKey(zh, item.elixir.name) = true, want false")
	}

	// Live unsaved edits in Localization panel overlay disk tables immediately.
	if err := ed.OpenLocalizations(filepath.Join(dir, "locales")); err != nil {
		t.Fatalf("OpenLocalizations: %v", err)
	}
	if err := ed.SetLocalizationString("zh-Hans", "item.elixir.name", "万能药"); err != nil {
		t.Fatalf("SetLocalizationString: %v", err)
	}
	if got, ok := ed.ResolveDataTableTextKey("item.elixir.name"); !ok || got != "万能药" {
		t.Fatalf("ResolveDataTableTextKey(zh after live edit) = %q, %t; want 万能药, true", got, ok)
	}

	// Render the Data Table panel and verify resolved preview + completion pickers in UI.
	ed.SetLanguage(editor.LanguageEnglish)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1600, 900))
	app.Press("id:dock-tab-" + editor.PanelDataTable)
	app.Settle()

	if got := app.Find("id:datatable-cell-0-name-preview").Text; got != "Small Potion" {
		t.Fatalf("row 0 name preview (en) = %q, want Small Potion", got)
	}
	if got := app.Find("id:datatable-cell-0-desc-preview").Text; got != "" {
		t.Fatalf("row 0 empty desc preview = %q, want empty", got)
	}
	if got := app.Find("id:datatable-cell-1-name-preview").Text; got != "(missing)" {
		t.Fatalf("row 1 missing name preview (en) = %q, want (missing)", got)
	}

	// Switch editor locale to Chinese and confirm the preview updates next to the key
	// (including the live unsaved edit "万能药" from the Localization panel).
	ed.SetLanguage(editor.LanguageChinese)
	app.Settle()
	if got := app.Find("id:datatable-cell-0-name-preview").Text; got != "小药水" {
		t.Fatalf("row 0 name preview (zh) = %q, want 小药水", got)
	}
	if got := app.Find("id:datatable-cell-1-name-preview").Text; got != "（缺失）" {
		t.Fatalf("row 1 missing name preview (zh) = %q, want （缺失）", got)
	}
	if got := app.Find("id:datatable-cell-1-desc-preview").Text; got != "万能药" {
		t.Fatalf("row 1 desc preview (zh, live overlay) = %q, want 万能药", got)
	}

	// Pick an existing key from the scalar textkey completion picker.
	ed.SetLanguage(editor.LanguageEnglish)
	app.Settle()
	app.Press("id:datatable-cell-0-desc-complete")
	app.Press("role:option item.potion.desc — Restores 25 HP.")
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "desc"); v.Text != "item.potion.desc" {
		t.Fatalf("row 0 desc after completion = %+v, want item.potion.desc", v)
	}
	if got := app.Find("id:datatable-cell-0-desc-preview").Text; got != "Restores 25 HP." {
		t.Fatalf("row 0 desc preview after completion = %q, want Restores 25 HP.", got)
	}

	// Append an existing key from the list textkey completion picker.
	app.Press("id:datatable-cell-0-tags-complete")
	app.Press("role:option item.tag.rare — Rare")
	app.Settle()
	if v, _ := ed.DataTable().Cell(0, "tags"); v.Display() != "item.tag.heal, item.tag.rare" {
		t.Fatalf("row 0 tags after completion = %q, want item.tag.heal, item.tag.rare", v.Display())
	}
	if got := app.Find("id:datatable-cell-0-tags-preview").Text; got != "Healing, Rare" {
		t.Fatalf("row 0 tags preview after completion = %q, want Healing, Rare", got)
	}
}
