package modding_test

import (
	"archive/zip"
	"errors"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"os"
	"path/filepath"
	"testing"
)

func TestPackDirDeterministic(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "mod.yaml"), []byte("manifestVersion: 2\nid: test-pack\nname: Test\nversion: 1.0.0\nentry: entry.ts\n"), 0644)
	os.WriteFile(filepath.Join(d, "entry.ts"), []byte("export const x = 1"), 0644)
	a, b := filepath.Join(t.TempDir(), "a.zip"), filepath.Join(t.TempDir(), "b.zip")
	if err := modding.PackDir(d, a); err != nil {
		t.Fatal(err)
	}
	if err := modding.PackDir(d, b); err != nil {
		t.Fatal(err)
	}
	x, _ := os.ReadFile(a)
	y, _ := os.ReadFile(b)
	if string(x) != string(y) {
		t.Fatal("pack is not deterministic")
	}
	z, err := zip.OpenReader(a)
	if err != nil {
		t.Fatal(err)
	}
	// Close the archive before t.TempDir removes it: Windows refuses to delete a file that is still open.
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatalf("files=%d, want 2", len(z.File))
	}
}

func TestPackDirRejectsSymlink(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "mod.yaml"), []byte("manifestVersion: 2\nid: test-pack\nname: Test\nversion: 1.0.0\nentry: entry.ts\n"), 0644)
	os.WriteFile(filepath.Join(d, "entry.ts"), []byte("export const x = 1"), 0644)
	target := filepath.Join(t.TempDir(), "outside.ts")
	os.WriteFile(target, []byte("secret"), 0644)
	if err := os.Symlink(target, filepath.Join(d, "secret.ts")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := modding.PackDir(d, filepath.Join(t.TempDir(), "mod.zip")); !errors.Is(err, modding.ErrUnsafePath) {
		t.Fatalf("PackDir error = %v, want ErrUnsafePath", err)
	}
}
