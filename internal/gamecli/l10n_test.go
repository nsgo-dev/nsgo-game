package gamecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupL10nProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"locales/en.yaml": `# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  intro.lines: |-
    Line 1
    Line 2
  menu.play: Play
  obsolete.tip: Old tip
plurals:
  coins:
    zero: No coins
    one: '{count} coin'
    other: '{count} coins'
`,
		"locales/ja.yaml": `# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
version: 1
locale: ja
strings:
  hud.score: スコア：{score}
  intro.lines: |-
    1行目
    2行目
  menu.play: プレイ
plurals:
  coins:
    zero: コインなし
    other: '{count} 枚のコイン'
`,
		"hud.go": `package main

import "github.com/nsgo-dev/nsgo-game/pkg/l10n"

func render(loc *l10n.Localizer) {
	_ = loc.T("hud.score", l10n.Param("score", 42))
	_ = loc.T("hud.scroe")
	_ = loc.T("intro.lines")
	_ = loc.Plural("coins", 3)
}
`,
		"screens/title.screen.yaml": `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: play
    type: button
    textKey: menu.play
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func l10nTestApp() (*app, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return &app{stdout: &stdout, stderr: &stderr}, &stdout, &stderr
}

func TestL10nCSVAndPORoundTripAndImportValidation(t *testing.T) {
	dir := setupL10nProject(t)
	enOrig, err := os.ReadFile(filepath.Join(dir, "locales", "en.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	jaOrig, err := os.ReadFile(filepath.Join(dir, "locales", "ja.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Export CSV and import back with no edits -> no changes and YAML stays byte-identical.
	csvPath := filepath.Join(dir, "build", "strings.csv")
	a, stdout, stderr := l10nTestApp()
	if code := run([]string{"l10n", "export", "-in", dir, "-format", "csv", "-out", csvPath}, a); code != 0 {
		t.Fatalf("l10n export csv exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), csvPath) {
		t.Fatalf("export csv stdout = %q, want %s", stdout.String(), csvPath)
	}

	a, stdout, stderr = l10nTestApp()
	if code := run([]string{"l10n", "import", "-in", dir, csvPath}, a); code != 0 {
		t.Fatalf("l10n import csv exit %d (stderr: %s)", code, stderr)
	}
	if strings.TrimSpace(stdout.String()) != "no changes" {
		t.Fatalf("unchanged csv import stdout = %q, want 'no changes'", stdout.String())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "locales", "en.yaml")); !bytes.Equal(got, enOrig) {
		t.Fatalf("en.yaml changed on unchanged CSV round trip")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "locales", "ja.yaml")); !bytes.Equal(got, jaOrig) {
		t.Fatalf("ja.yaml changed on unchanged CSV round trip")
	}

	// 2. Export PO for ja and import back with no edits -> byte-stable.
	poPath := filepath.Join(dir, "build", "ja.po")
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "export", "-in", dir, "-format", "po", "-locale", "ja", "-out", poPath}, a); code != 0 {
		t.Fatalf("l10n export po exit %d (stderr: %s)", code, stderr)
	}
	poFirst, err := os.ReadFile(poPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(poFirst), `msgctxt "hud.score"`) || !strings.Contains(string(poFirst), `msgid "Score: {score}"`) {
		t.Fatalf("unexpected ja.po:\n%s", poFirst)
	}

	a, stdout, stderr = l10nTestApp()
	if code := run([]string{"l10n", "import", "-in", dir, poPath}, a); code != 0 {
		t.Fatalf("l10n import po exit %d (stderr: %s)", code, stderr)
	}
	if strings.TrimSpace(stdout.String()) != "no changes" {
		t.Fatalf("unchanged po import stdout = %q, want 'no changes'", stdout.String())
	}

	// 3. Edit translation in PO and import -> updates ja.yaml canonically.
	editedPO := strings.Replace(string(poFirst), `msgstr "プレイ"`, `msgstr "ゲーム開始"`, 1)
	if err := os.WriteFile(poPath, []byte(editedPO), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "import", "-in", dir, poPath}, a); code != 0 {
		t.Fatalf("l10n import edited po exit %d (stderr: %s)", code, stderr)
	}
	jaAfter, err := os.ReadFile(filepath.Join(dir, "locales", "ja.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jaAfter), "menu.play: ゲーム開始") {
		t.Fatalf("ja.yaml did not receive updated menu.play:\n%s", jaAfter)
	}

	// 4. Dropped placeholder in PO is refused with key and locale, leaving ja.yaml untouched.
	badPO := strings.Replace(editedPO, `msgstr "スコア：{score}"`, `msgstr "スコア："`, 1)
	badPOPath := filepath.Join(dir, "build", "bad_ja.po")
	if err := os.WriteFile(badPOPath, []byte(badPO), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "import", "-in", dir, badPOPath}, a); code != 1 {
		t.Fatalf("import with dropped placeholder exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "hud.score") || !strings.Contains(stderr.String(), "ja") {
		t.Fatalf("dropped placeholder stderr = %q, want key hud.score and locale ja", stderr.String())
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "locales", "ja.yaml")); !bytes.Equal(got, jaAfter) {
		t.Fatal("ja.yaml was modified despite rejected placeholder")
	}

	// 5. Unknown locale in PO or CSV is refused.
	unknownPO := strings.Replace(editedPO, `"Language: ja\n"`, `"Language: fr\n"`, 1)
	unknownPOPath := filepath.Join(dir, "build", "fr.po")
	if err := os.WriteFile(unknownPOPath, []byte(unknownPO), 0o644); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "import", "-in", dir, unknownPOPath}, a); code != 1 {
		t.Fatalf("import unknown locale exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `unknown locale "fr"`) {
		t.Fatalf("unknown locale stderr = %q", stderr.String())
	}

	// 6. Export POT template includes extracted code keys too.
	potPath := filepath.Join(dir, "build", "messages.pot")
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "export", "-in", dir, "-format", "pot", "-out", potPath}, a); code != 0 {
		t.Fatalf("l10n export pot exit %d (stderr: %s)", code, stderr)
	}
	potBytes, err := os.ReadFile(potPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(potBytes), `msgctxt "hud.scroe"`) || !strings.Contains(string(potBytes), `#: hud.go:7`) {
		t.Fatalf("POT template missing extracted Go key/reference:\n%s", potBytes)
	}
}

func TestL10nKeysReportsUsedMissingAndUnused(t *testing.T) {
	dir := setupL10nProject(t)

	// Text output lists used, missing (hud.scroe at hud.go:7), and unused (obsolete.tip).
	a, stdout, stderr := l10nTestApp()
	if code := run([]string{"l10n", "keys", dir}, a); code != 0 {
		t.Fatalf("l10n keys exit %d (stderr: %s)", code, stderr)
	}
	out := stdout.String()
	for _, want := range []string{
		"Used keys (5):",
		"Missing keys (1):",
		`hud.go:7: "hud.scroe"`,
		"Unused keys (1):",
		"obsolete.tip",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("l10n keys output missing %q:\n%s", want, out)
		}
	}

	// With -check, missing keys exit 1.
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "keys", "-check", dir}, a); code != 1 {
		t.Fatalf("l10n keys -check exit %d, want 1 (stderr: %s)", code, stderr)
	}

	// JSON output decodes cleanly.
	a, stdout, stderr = l10nTestApp()
	if code := run([]string{"l10n", "keys", "-format", "json", dir}, a); code != 0 {
		t.Fatalf("l10n keys -format json exit %d (stderr: %s)", code, stderr)
	}
	var report l10nKeysJSONReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, stdout.String())
	}
	if len(report.Missing) != 1 || report.Missing[0].Key != "hud.scroe" || report.Missing[0].Line != 7 {
		t.Fatalf("json missing = %+v", report.Missing)
	}
	if len(report.Unused) != 1 || report.Unused[0].Key != "obsolete.tip" {
		t.Fatalf("json unused = %+v", report.Unused)
	}
}

func TestL10nDirPathTraversalRefused(t *testing.T) {
	dir := setupL10nProject(t)
	a, _, stderr := l10nTestApp()
	if code := run([]string{"l10n", "export", "-in", dir, "-dir", "../outside", "-format", "csv"}, a); code != 1 {
		t.Fatalf("expected traversal -dir in export to fail with exit 1, got %d (stderr: %s)", code, stderr)
	}
	a, _, stderr = l10nTestApp()
	if code := run([]string{"l10n", "keys", "-in", dir, "-dir", "../outside"}, a); code != 1 {
		t.Fatalf("expected traversal -dir in keys to fail with exit 1, got %d (stderr: %s)", code, stderr)
	}
}
