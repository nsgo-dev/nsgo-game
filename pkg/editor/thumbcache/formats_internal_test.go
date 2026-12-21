package thumbcache

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
)

// TestManifestExamplesOnFormatsPage loads each example of the thumbnail cache manifest entry on the File Formats page through the manifest a Service reads from its CacheDir on start, which drops a manifest it cannot use.
func TestManifestExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "editor/thumbcache", "json") {
		cacheDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cacheDir, manifestFileName), ex.Data, 0o644); err != nil {
			t.Fatal(err)
		}
		s := New(Config{ProjectRoot: t.TempDir(), CacheDir: cacheDir, Workers: 1})
		s.diskMu.Lock()
		n := len(s.diskEntries)
		s.diskMu.Unlock()
		if err := s.Close(); err != nil {
			t.Errorf("%s:%d: Close: %v", ex.Page, ex.Line, err)
		}
		if n == 0 {
			t.Errorf("%s:%d: the example loaded no entries; check its version, rendererVersion (%s) and entries", ex.Page, ex.Line, RendererVersion)
		}
		if _, err := os.Stat(filepath.Join(cacheDir, manifestFileName)); err != nil {
			t.Errorf("%s:%d: the Service discarded the example manifest: %v", ex.Page, ex.Line, err)
		}
	}
}
