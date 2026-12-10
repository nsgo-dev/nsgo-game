package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTroubleshootingDocumentsGameErrors(t *testing.T) {
	docs, err := filepath.Abs("../../docs/public")
	if err != nil {
		t.Fatal(err)
	}
	// newGameDir writes dev.example.test to nsgo.yaml. Change only the ID in
	// game.yaml so project check reports the same mismatch as the guide.
	t.Chdir(newGameDir(t, strings.Replace(assetsProjectHead, "dev.example.test", "dev.example.updated", 1)))
	for _, args := range [][]string{{"project", "check"}, {"credits"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			if code := run(args, a); code != 1 || stderr.Len() == 0 {
				t.Fatalf("game %v exited %d with stderr %q, want a diagnostic", args, code, stderr.String())
			}
			message := strings.TrimSuffix(stderr.String(), "\n")
			for _, lang := range []string{"en", "zh"} {
				path := filepath.Join(docs, lang, "troubleshooting.md")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				guide := strings.ReplaceAll(string(data), "\r\n", "\n")
				if !strings.Contains(guide, "\n### `"+message+"`\n") {
					t.Errorf("docs/public/%s/troubleshooting.md lacks the exact diagnostic %q", lang, message)
				}
			}
		})
	}
}
