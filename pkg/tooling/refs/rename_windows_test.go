//go:build windows

package refs_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// TestApplyWaitsForAFileAnotherReaderHoldsOpen covers the Windows case where a background reader, such as the editor's problem check, has a file open while a move renames it: Windows refuses the rename until the reader closes the file, so Apply must wait instead of failing.
func TestApplyWaitsForAFileAnotherReaderHoldsOpen(t *testing.T) {
	dir := t.TempDir()
	from := filepath.Join(dir, "stone.material.yaml")
	if err := os.WriteFile(from, []byte("type: material\nversion: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = f.Close()
	}()
	plan := &refs.Plan{Moves: []refs.Move{{From: "stone.material.yaml", To: "rock.material.yaml"}}}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply while the file was open for 200ms: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "rock.material.yaml")); err != nil {
		t.Fatalf("moved file: %v", err)
	}
}
