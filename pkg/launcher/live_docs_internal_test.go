package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

// TestReadLiveDocExcerptSkipsFrontMatter checks that a page's front matter never shows as its excerpt, on a page that has it and on one that does not.
func TestReadLiveDocExcerptSkipsFrontMatter(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "en"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string]string{
		"front.md": "---\ntitle: Loop\ndescription: Run updates.\norder: 3\n---\n\nFirst paragraph.\n\n```go\ncode()\n```\n\n## Heading\n\nSecond paragraph.\n\nThird.\n",
		"plain.md": "# Loop\n\nFirst paragraph.\n\n---\n\nSecond paragraph.\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, "en", name), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := readLiveDocExcerpt(dir, LanguageEN, "front.md"), "First paragraph.\n\nSecond paragraph."; got != want {
		t.Errorf("with front matter: %q, want %q", got, want)
	}
	if got, want := readLiveDocExcerpt(dir, LanguageEN, "plain.md"), "First paragraph.\n\n---"; got != want {
		t.Errorf("without front matter: %q, want %q", got, want)
	}
}
