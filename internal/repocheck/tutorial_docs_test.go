package repocheck

import (
	"os"
	"strings"
	"testing"
)

// TestTutorialChapterOneHasCompleteSource checks that both languages' chapter 1 carry, under their complete source heading, game.go and game_test.go exactly as examples/tutorial/ch01-empty-project has them. The Examples workflow builds and tests that directory, so a page that copies from it compiles and its test passes.
func TestTutorialChapterOneHasCompleteSource(t *testing.T) {
	const dir = "examples/tutorial/ch01-empty-project/"
	pages := []struct{ path, heading, colon string }{
		{"docs/public/en/tutorial-01-empty-project.md", "## Complete source files", ":"},
		{"docs/public/zh/tutorial-01-empty-project.md", "## 完整源文件", "："},
	}
	for _, page := range pages {
		data, err := os.ReadFile(page.path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		_, section, ok := strings.Cut(text, "\n"+page.heading+"\n")
		if !ok {
			t.Errorf("%s has no %q section", page.path, page.heading)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for _, file := range []string{"game.go", "game_test.go"} {
			src, err := os.ReadFile(dir + file)
			if err != nil {
				t.Fatal(err)
			}
			want := "`" + file + "`" + page.colon + "\n\n```go\n" + strings.TrimRight(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n") + "\n```\n"
			if !strings.Contains(section, want) {
				t.Errorf("%s: the complete %s block differs from %s%s; copy the file into the page", page.path, file, dir, file)
			}
		}
	}
	for path, want := range map[string]string{
		"docs/public/en/tutorial.md": "excerpts unless a section says Complete source files",
		"docs/public/zh/tutorial.md": "代码块都是摘录，除非某一节标明“完整源文件”",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), want) {
			t.Errorf("%s does not explain excerpted code (%q)", path, want)
		}
	}
}
