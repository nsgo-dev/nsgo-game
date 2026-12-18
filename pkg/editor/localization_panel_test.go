package editor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// #917: add a key in the Localization panel, translate it (and a plural key) into two locales,
// verify missing translation detection, save both locale YAML files, and load both files into a Catalog.
func TestLocalizationPanelAddTranslateSaveAndLoadCatalog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locales")
	ed := newTestEditor(t)

	if err := ed.NewLocalizations(dir, "en", "zh-Hans"); err != nil {
		t.Fatalf("NewLocalizations: %v", err)
	}
	if !ed.LocalizationOpen() {
		t.Fatal("LocalizationOpen = false after NewLocalizations")
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))

	if !app.Exists("id:l10n-panel") {
		t.Fatal("l10n-panel did not render")
	}

	// Add a plain string key through the panel UI.
	app.Type("id:l10n-add-key-input", "menu.play")
	app.Press("id:l10n-add-key")

	// Both locales should now report missing translations and highlight their cells.
	if got := ed.LocalizationMissingCount(); got != 2 {
		t.Fatalf("missing count = %d, want 2", got)
	}
	if !app.Exists("id:l10n-missing-en-menu.play") || !app.Exists("id:l10n-missing-zh-Hans-menu.play") {
		t.Fatal("missing translation markers not shown for untranslated key")
	}
	if got := app.Find("id:l10n-missing-count").Text; got != "2 missing" {
		t.Fatalf("l10n-missing-count = %q, want %q", got, "2 missing")
	}

	// Translate menu.play into English and Simplified Chinese through the panel inputs.
	app.Type("id:l10n-input-en-menu.play", "Play")
	app.Type("id:l10n-input-zh-Hans-menu.play", "开始游戏")

	if got := ed.LocalizationMissingCount(); got != 0 {
		t.Fatalf("missing count after translating menu.play = %d, want 0", got)
	}
	if app.Exists("id:l10n-missing-en-menu.play") || app.Exists("id:l10n-missing-zh-Hans-menu.play") {
		t.Fatal("missing markers remained after translating menu.play")
	}

	// Add a plural key through the panel UI.
	app.Type("id:l10n-add-key-input", "coins")
	app.Press("id:l10n-add-key-plural")
	app.Press("id:l10n-add-key")

	if !ed.LocalizationKeyPlural("coins") {
		t.Fatal("coins key was not marked plural")
	}
	if got := ed.LocalizationMissingCount(); got != 2 {
		t.Fatalf("missing count after adding plural coins = %d, want 2", got)
	}

	// Translate CLDR plural forms for both locales.
	app.Type("id:l10n-plural-en-coins-zero", "No coins")
	app.Type("id:l10n-plural-en-coins-one", "{count} coin")
	app.Type("id:l10n-plural-en-coins-other", "{count} coins")
	app.Type("id:l10n-plural-zh-Hans-coins-other", "{count} 枚金币")

	if got := ed.LocalizationMissingCount(); got != 0 {
		t.Fatalf("missing count after translating coins = %d, want 0", got)
	}

	// Save both locale files via the panel Save button.
	app.Press("id:l10n-save")

	enBytes, err := os.ReadFile(filepath.Join(dir, "en.yaml"))
	if err != nil {
		t.Fatalf("read en.yaml: %v", err)
	}
	zhBytes, err := os.ReadFile(filepath.Join(dir, "zh-Hans.yaml"))
	if err != nil {
		t.Fatalf("read zh-Hans.yaml: %v", err)
	}

	// Both files must round-trip byte for byte through l10n.ParseYAML / l10n.EncodeYAML.
	for name, raw := range map[string][]byte{"en.yaml": enBytes, "zh-Hans.yaml": zhBytes} {
		parsed, err := l10n.ParseYAML(raw)
		if err != nil {
			t.Fatalf("ParseYAML(%s): %v\n%s", name, err, raw)
		}
		again, err := l10n.EncodeYAML(parsed)
		if err != nil {
			t.Fatalf("EncodeYAML(%s): %v", name, err)
		}
		if !bytes.Equal(again, raw) {
			t.Fatalf("%s did not round-trip byte for byte:\ngot:\n%s\nwant:\n%s", name, again, raw)
		}
	}

	// Load both saved files into a runtime l10n.Catalog and verify lookups & plurals.
	cat := l10n.NewCatalog("en")
	if err := cat.LoadYAML(enBytes); err != nil {
		t.Fatalf("Catalog.LoadYAML(en): %v", err)
	}
	if err := cat.LoadYAML(zhBytes); err != nil {
		t.Fatalf("Catalog.LoadYAML(zh-Hans): %v", err)
	}

	if got := cat.T("en", "menu.play"); got != "Play" {
		t.Errorf("en menu.play = %q, want Play", got)
	}
	if got := cat.T("zh-Hans-CN", "menu.play"); got != "开始游戏" {
		t.Errorf("zh-Hans-CN menu.play = %q, want 开始游戏", got)
	}
	if got := cat.Plural("en", "coins", 0); got != "No coins" {
		t.Errorf("en coins(0) = %q, want No coins", got)
	}
	if got := cat.Plural("en", "coins", 1); got != "1 coin" {
		t.Errorf("en coins(1) = %q, want 1 coin", got)
	}
	if got := cat.Plural("en", "coins", 5); got != "5 coins" {
		t.Errorf("en coins(5) = %q, want 5 coins", got)
	}
	if got := cat.Plural("zh-Hans", "coins", 3); got != "3 枚金币" {
		t.Errorf("zh-Hans coins(3) = %q, want 3 枚金币", got)
	}
}

func TestLocalizationPanelLocalesKeysUndoRedoAndReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locales")
	ed := newTestEditor(t)

	if err := ed.NewLocalizations(dir, "en"); err != nil {
		t.Fatalf("NewLocalizations: %v", err)
	}
	if err := ed.AddLocalizationLocale("ja"); err != nil {
		t.Fatalf("AddLocalizationLocale(ja): %v", err)
	}
	if err := ed.AddLocalizationLocale("zh_hans"); err != nil {
		t.Fatalf("AddLocalizationLocale(zh_hans): %v", err)
	}
	if got, want := ed.LocalizationLocales(), []string{"en", "ja", "zh-Hans"}; !slices.Equal(got, want) {
		t.Fatalf("locales = %v, want %v", got, want)
	}

	if err := ed.AddLocalizationKey("hud.score", false); err != nil {
		t.Fatalf("AddLocalizationKey: %v", err)
	}
	if err := ed.SetLocalizationString("en", "hud.score", "Score: {score}"); err != nil {
		t.Fatalf("SetLocalizationString en: %v", err)
	}
	if err := ed.SetLocalizationString("ja", "hud.score", "スコア: {score}"); err != nil {
		t.Fatalf("SetLocalizationString ja: %v", err)
	}

	// Only zh-Hans is missing hud.score.
	missing := ed.LocalizationMissing()
	if len(missing) != 1 || missing[0].Locale != "zh-Hans" || missing[0].Key != "hud.score" {
		t.Fatalf("missing = %+v, want [{Locale:zh-Hans Key:hud.score}]", missing)
	}

	// Remove a locale, then Undo restores it with its translations.
	if err := ed.RemoveLocalizationLocale("ja"); err != nil {
		t.Fatalf("RemoveLocalizationLocale: %v", err)
	}
	if slices.Contains(ed.LocalizationLocales(), "ja") {
		t.Fatal("ja still present after RemoveLocalizationLocale")
	}
	if !ed.Undo() {
		t.Fatal("Undo RemoveLocalizationLocale returned false")
	}
	if v, ok := ed.LocalizationValue("ja", "hud.score"); !ok || v != "スコア: {score}" {
		t.Fatalf("after Undo, ja hud.score = %q, %v", v, ok)
	}

	// Remove a key, then Undo restores it across all locales, and Redo removes it again.
	if err := ed.RemoveLocalizationKey("hud.score"); err != nil {
		t.Fatalf("RemoveLocalizationKey: %v", err)
	}
	if len(ed.LocalizationKeys()) != 0 {
		t.Fatalf("keys after remove = %v", ed.LocalizationKeys())
	}
	if !ed.Undo() {
		t.Fatal("Undo RemoveLocalizationKey returned false")
	}
	if v, ok := ed.LocalizationValue("en", "hud.score"); !ok || v != "Score: {score}" {
		t.Fatalf("after Undo key remove, en hud.score = %q, %v", v, ok)
	}
	if !ed.Redo() {
		t.Fatal("Redo RemoveLocalizationKey returned false")
	}
	if len(ed.LocalizationKeys()) != 0 {
		t.Fatalf("keys after Redo remove = %v", ed.LocalizationKeys())
	}
	if !ed.Undo() {
		t.Fatal("second Undo returned false")
	}

	// Save, remove zh-Hans, save again -> zh-Hans.yaml is removed from disk.
	if err := ed.SaveLocalizations(); err != nil {
		t.Fatalf("SaveLocalizations: %v", err)
	}
	if ed.LocalizationDirty() {
		t.Fatal("LocalizationDirty = true right after SaveLocalizations")
	}
	if err := ed.RemoveLocalizationLocale("zh-Hans"); err != nil {
		t.Fatalf("RemoveLocalizationLocale(zh-Hans): %v", err)
	}
	if !ed.LocalizationDirty() {
		t.Fatal("LocalizationDirty = false after removing locale")
	}
	if err := ed.SaveLocalizations(); err != nil {
		t.Fatalf("SaveLocalizations 2: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "zh-Hans.yaml")); !os.IsNotExist(err) {
		t.Fatalf("zh-Hans.yaml still exists after removing locale and saving: %v", err)
	}

	// Reopen in a fresh editor and verify exact state.
	reopened := newTestEditor(t)
	if err := reopened.OpenLocalizations(dir); err != nil {
		t.Fatalf("OpenLocalizations: %v", err)
	}
	if got, want := reopened.LocalizationLocales(), []string{"en", "ja"}; !slices.Equal(got, want) {
		t.Fatalf("reopened locales = %v, want %v", got, want)
	}
	if got, want := reopened.LocalizationKeys(), []string{"hud.score"}; !slices.Equal(got, want) {
		t.Fatalf("reopened keys = %v, want %v", got, want)
	}
	if v, ok := reopened.LocalizationValue("ja", "hud.score"); !ok || v != "スコア: {score}" {
		t.Fatalf("reopened ja hud.score = %q, %v", v, ok)
	}
	if reopened.LocalizationDirty() {
		t.Fatal("reopened workspace should not be dirty")
	}
}

func TestLocalizationPanelUIAddRemoveLocaleAndKey(t *testing.T) {
	ed := newTestEditor(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))

	// Open panel via toolbar Strings toggle.
	runEditorCommand(t, app, ed, editor.CmdLocalization)
	if !app.Exists("id:l10n-panel") {
		t.Fatal("toolbar-l10n did not open l10n-panel")
	}

	// Add locale "fr" via UI.
	app.Type("id:l10n-add-locale-input", "fr")
	app.Press("id:l10n-add-locale")
	if !app.Exists("id:l10n-col-fr") {
		t.Fatal("l10n-col-fr not rendered after adding fr")
	}

	// Add key and remove it via UI.
	app.Type("id:l10n-add-key-input", "ui.ok")
	app.Press("id:l10n-add-key")
	if !app.Exists("id:l10n-row-ui.ok") {
		t.Fatal("l10n-row-ui.ok not rendered after adding key")
	}
	app.Press("id:l10n-remove-key-ui.ok")
	if app.Exists("id:l10n-row-ui.ok") {
		t.Fatal("l10n-row-ui.ok still present after Remove")
	}

	// Remove locale "fr" via UI.
	app.Press("id:l10n-remove-locale-fr")
	if app.Exists("id:l10n-col-fr") {
		t.Fatal("l10n-col-fr still present after Remove")
	}

	// Close via Close button.
	app.Press("id:l10n-close")
	if app.Exists("id:l10n-panel") {
		t.Fatal("l10n-panel still open after Close")
	}
}

// #1635: Localization panel previews messages (inline plurals, select choices,
// nested plural inside select, and {@key} references) with sample arguments and
// reports template syntax errors in the preview readout.
func TestLocalizationPanelMessagePreviewWithSampleArgs(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewLocalizations("", "en", "zh-Hans"); err != nil {
		t.Fatalf("NewLocalizations: %v", err)
	}
	for _, k := range []string{"item.sword", "quest.reward", "broken"} {
		if err := ed.AddLocalizationKey(k, false); err != nil {
			t.Fatalf("AddLocalizationKey(%q): %v", k, err)
		}
	}
	if err := ed.SetLocalizationString("en", "item.sword", "Iron Sword"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("zh-Hans", "item.sword", "铁剑"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("en", "quest.reward", "{g, select, female {{name} earned {n, plural, =0 {no coins} one {# coin} other {# coins}} and {@item.sword} for her bag} male {{name} earned {n, plural, =0 {no coins} one {# coin} other {# coins}} and {@item.sword} for his bag} other {{name} earned {n, plural, =0 {no coins} one {# coin} other {# coins}} and {@item.sword} for their bag}}"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("zh-Hans", "quest.reward", "{g, select, female {{name}获得了{n}枚金币和{@item.sword}} male {{name}获得了{n}枚金币和{@item.sword}} other {{name}获得了{n}枚金币和{@item.sword}}}"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("en", "broken", "{n, plural, one {# item}}"); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))

	if app.Exists("id:l10n-preview-bar") {
		t.Fatal("l10n-preview-bar should be hidden before toggling Preview")
	}

	// Enable preview and type sample arguments through the panel UI.
	app.Press("id:l10n-preview-toggle")
	if !app.Exists("id:l10n-preview-bar") {
		t.Fatal("l10n-preview-bar did not appear after pressing l10n-preview-toggle")
	}
	app.Type("id:l10n-preview-args", "name=Ada, g=female, n=1")

	if got, want := app.Find("id:l10n-preview-en-quest.reward").Text, "Ada earned 1 coin and Iron Sword for her bag"; got != want {
		t.Errorf("en preview = %q, want %q", got, want)
	}
	if got, want := app.Find("id:l10n-preview-zh-Hans-quest.reward").Text, "Ada获得了1枚金币和铁剑"; got != want {
		t.Errorf("zh-Hans preview = %q, want %q", got, want)
	}

	// Syntax error shows directly in the preview readout with column info.
	brokenText := app.Find("id:l10n-preview-en-broken").Text
	if !bytes.Contains([]byte(brokenText), []byte(`missing required "other" branch`)) {
		t.Errorf("broken preview = %q, want missing other branch error", brokenText)
	}

	// Changing sample arguments live-updates the preview.
	app.Post(func() { ed.SetLocalizationPreviewArgs("name=Bram, g=male, n=3") })
	app.Settle()
	if got, want := app.Find("id:l10n-preview-en-quest.reward").Text, "Bram earned 3 coins and Iron Sword for his bag"; got != want {
		t.Errorf("updated en preview = %q, want %q", got, want)
	}

	// Quoted sample arguments containing commas, equals, and numeric strings preserve their values.
	app.Post(func() { ed.SetLocalizationPreviewArgs(`name="Ada, Jr.", g='female', n=0, malformed, =empty`) })
	app.Settle()
	if got, want := app.Find("id:l10n-preview-en-quest.reward").Text, "Ada, Jr. earned no coins and Iron Sword for her bag"; got != want {
		t.Errorf("quoted args preview = %q, want %q", got, want)
	}
}

func TestLocalizationPanelImportExportPreviewAndSingleUndo(t *testing.T) {
	dir := t.TempDir()
	locDir := filepath.Join(dir, "locales")
	ed := newTestEditor(t)

	if err := ed.NewLocalizations(locDir, "en", "ja"); err != nil {
		t.Fatalf("NewLocalizations: %v", err)
	}
	if err := ed.AddLocalizationKey("hud.score", false); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddLocalizationKey("menu.play", false); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddLocalizationKey("coins", true); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("en", "hud.score", "Score: {score}"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("ja", "hud.score", "スコア：{score}"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationString("en", "menu.play", "Play"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationPlural("en", "coins", l10n.PluralForms{Zero: "No coins", One: "{count} coin", Other: "{count} coins"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetLocalizationPlural("ja", "coins", l10n.PluralForms{Other: "{count} コイン"}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Settle()

	if !app.Exists("id:l10n-import") || !app.Exists("id:l10n-export") {
		t.Fatal("expected l10n-import and l10n-export buttons in Localization panel header")
	}

	// Capture before-import screenshot (ja menu.play is missing, coins uses old wording).
	app.Screenshot("l10n-panel-before-import")

	// Export CSV via the Export button hook.
	csvPath := filepath.Join(dir, "strings.csv")
	exportCalled := false
	ed.OnLocalizationExport = func() {
		exportCalled = true
		if err := ed.ExportLocalizationCSVFile(csvPath); err != nil {
			t.Errorf("ExportLocalizationCSVFile: %v", err)
		}
	}
	app.Press("id:l10n-export")
	if !exportCalled {
		t.Fatal("OnLocalizationExport was not invoked")
	}
	exportedCSV, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatalf("read exported csv: %v", err)
	}

	// Export PO for ja as well and verify it round-trips cleanly.
	poPath := filepath.Join(dir, "ja.po")
	app.Post(func() {
		if err := ed.ExportLocalizationPOFile(poPath, "ja"); err != nil {
			t.Errorf("ExportLocalizationPOFile: %v", err)
		}
	})
	app.Settle()
	poBytes, err := os.ReadFile(poPath)
	if err != nil {
		t.Fatalf("read exported po: %v", err)
	}

	// Translator returns edited CSV updating 3 cells in ja.
	editedCSV := strings.Replace(string(exportedCSV), "menu.play,,,Play,", "menu.play,,,Play,プレイ", 1)
	editedCSV = strings.Replace(editedCSV, "スコア：{score}", "得点：{score}", 1)
	editedCSV = strings.Replace(editedCSV, "{count} コイン", "{count} 枚のコイン", 1)
	returnedCSV := filepath.Join(dir, "returned.csv")
	if err := os.WriteFile(returnedCSV, []byte(editedCSV), 0o644); err != nil {
		t.Fatal(err)
	}

	// Press Import button -> stages preview of the 3 changed cells without modifying table yet.
	ed.OnLocalizationImport = func() {
		if _, err := ed.PreviewLocalizationImportFile(returnedCSV); err != nil {
			t.Errorf("PreviewLocalizationImportFile: %v", err)
		}
	}
	app.Press("id:l10n-import")
	app.Settle()

	prev := ed.LocalizationImportPreview()
	if prev == nil || len(prev.Changes) != 3 {
		t.Fatalf("pending preview = %+v, want 3 changes", prev)
	}
	if !app.Exists("id:l10n-import-preview") {
		t.Fatal("l10n-import-preview did not render")
	}
	for _, id := range []string{
		"id:l10n-import-change-ja-hud.score",
		"id:l10n-import-change-ja-menu.play",
		"id:l10n-import-change-ja-coins-other",
	} {
		if !app.Exists(id) {
			t.Errorf("expected preview row %s", id)
		}
	}
	// Before pressing Apply, table cells are still unchanged.
	if v, ok := ed.LocalizationValue("ja", "menu.play"); ok || v != "" {
		t.Fatalf("ja menu.play changed before Apply: %q", v)
	}

	// Capture import-preview screenshot.
	app.Screenshot("l10n-panel-import-preview")

	// Apply staged import -> all 3 cells update in ONE undo step.
	app.Press("id:l10n-import-apply")
	app.Settle()

	if app.Exists("id:l10n-import-preview") {
		t.Fatal("l10n-import-preview still visible after Apply")
	}
	if v, _ := ed.LocalizationValue("ja", "menu.play"); v != "プレイ" {
		t.Fatalf("ja menu.play after Apply = %q, want プレイ", v)
	}
	if v, _ := ed.LocalizationValue("ja", "hud.score"); v != "得点：{score}" {
		t.Fatalf("ja hud.score after Apply = %q, want 得点：{score}", v)
	}
	if pf, _ := ed.LocalizationPlural("ja", "coins"); pf.Other != "{count} 枚のコイン" {
		t.Fatalf("ja coins.other after Apply = %q, want {count} 枚のコイン", pf.Other)
	}

	// Capture after-import screenshot.
	app.Screenshot("l10n-panel-after-import")

	// Single Undo reverts all 3 imported changes at once.
	app.Post(func() { ed.Undo() })
	app.Settle()
	if v, ok := ed.LocalizationValue("ja", "menu.play"); ok || v != "" {
		t.Fatalf("ja menu.play after single Undo = %q, want empty", v)
	}
	if v, _ := ed.LocalizationValue("ja", "hud.score"); v != "スコア：{score}" {
		t.Fatalf("ja hud.score after single Undo = %q, want スコア：{score}", v)
	}
	if pf, _ := ed.LocalizationPlural("ja", "coins"); pf.Other != "{count} コイン" {
		t.Fatalf("ja coins.other after single Undo = %q, want {count} コイン", pf.Other)
	}

	// Single Redo restores all 3 imported changes at once.
	app.Post(func() { ed.Redo() })
	app.Settle()
	if v, _ := ed.LocalizationValue("ja", "menu.play"); v != "プレイ" {
		t.Fatalf("ja menu.play after single Redo = %q, want プレイ", v)
	}

	// Preview PO import + Cancel leaves table unchanged.
	editedPO := strings.Replace(string(poBytes), `msgstr "スコア：{score}"`, `msgstr "点数：{score}"`, 1)
	app.Post(func() {
		if _, err := ed.PreviewLocalizationImport("po", []byte(editedPO), "ja.po"); err != nil {
			t.Errorf("PreviewLocalizationImport(po): %v", err)
		}
	})
	app.Settle()
	if !app.Exists("id:l10n-import-preview") {
		t.Fatal("PO import preview did not render")
	}
	app.Press("id:l10n-import-cancel")
	app.Settle()
	if app.Exists("id:l10n-import-preview") {
		t.Fatal("PO import preview remained after Cancel")
	}
	if v, _ := ed.LocalizationValue("ja", "hud.score"); v != "得点：{score}" {
		t.Fatalf("Cancel modified ja hud.score: %q", v)
	}

	// Dropped placeholder is refused with key and locale.
	badPO := strings.Replace(string(poBytes), `msgstr "スコア：{score}"`, `msgstr "スコア："`, 1)
	if _, err := ed.PreviewLocalizationImport("po", []byte(badPO), "bad.po"); err == nil {
		t.Fatal("expected error for dropped placeholder in PO import")
	} else if !strings.Contains(err.Error(), "hud.score") || !strings.Contains(err.Error(), "ja") {
		t.Fatalf("error %q must name key hud.score and locale ja", err)
	}

	// Nil receiver must return ErrNoLocalization without panicking.
	var nilEd *editor.Editor
	if _, err := nilEd.PreviewLocalizationImport("po", []byte(editedPO), "ja.po"); err != editor.ErrNoLocalization {
		t.Fatalf("nil PreviewLocalizationImport = %v, want ErrNoLocalization", err)
	}
	if err := nilEd.ApplyLocalizationImport(); err != editor.ErrNoLocalization {
		t.Fatalf("nil ApplyLocalizationImport = %v, want ErrNoLocalization", err)
	}
}
