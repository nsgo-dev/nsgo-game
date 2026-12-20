package atomicfile_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
)

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestWriteReplacesTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "room.yaml")
	if err := os.WriteFile(path, []byte("before, and longer than after"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Write(path, []byte("after"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "after" {
		t.Fatalf("contents = %q, err = %v", data, err)
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"room.yaml"}) {
		t.Fatalf("files after write = %v", got)
	}
}

func TestWriteCreatesTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.yaml")
	if err := atomicfile.Write(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data" {
		t.Fatalf("contents = %q, err = %v", data, err)
	}
}

func TestWriteAppliesPerm(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	dir := t.TempDir()
	for _, perm := range []os.FileMode{0o600, 0o644, 0o640} {
		path := filepath.Join(dir, "file")
		if err := atomicfile.Write(path, []byte("x"), perm); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != perm {
			t.Errorf("mode = %v, want %v", got, perm)
		}
	}
}

func TestWriteMissingDirectoryFails(t *testing.T) {
	dir := t.TempDir()
	if err := atomicfile.Write(filepath.Join(dir, "missing", "file"), []byte("x"), 0o644); err == nil {
		t.Fatal("write into a missing directory succeeded")
	}
	if got := dirNames(t, dir); len(got) != 0 {
		t.Fatalf("files after failure = %v", got)
	}
}

func TestWriteRemovesTempWhenRenameFails(t *testing.T) {
	dir := t.TempDir()
	// A non-empty directory cannot be replaced by a file on any platform.
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Write(target, []byte("x"), 0o644); err == nil {
		t.Fatal("replacing a non-empty directory succeeded")
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"target"}) {
		t.Fatalf("files after failure = %v", got)
	}
}

func TestWriteInStaysInsideRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "project"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(filepath.Join(dir, "project"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.WriteIn(root, "sub/file.yaml", []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "project", "sub", "file.yaml")); err != nil || string(data) != "inside" {
		t.Fatalf("contents = %q, err = %v", data, err)
	}
	if got := dirNames(t, filepath.Join(dir, "project", "sub")); !slices.Equal(got, []string{"file.yaml"}) {
		t.Fatalf("files after write = %v", got)
	}
	if err := atomicfile.WriteIn(root, "../escape", []byte("x"), 0o644); err == nil {
		t.Fatal("write outside the root succeeded")
	}
	if got := dirNames(t, dir); !slices.Equal(got, []string{"project"}) {
		t.Fatalf("files outside the root = %v", got)
	}
}

func TestReplaceRenamesWithinDirectory(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "staged"), filepath.Join(dir, "target")
	if err := os.WriteFile(from, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Replace(from, to); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(to); err != nil || string(data) != "new" {
		t.Fatalf("contents = %q, err = %v", data, err)
	}
	other := t.TempDir()
	if err := os.WriteFile(from, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := atomicfile.Replace(from, filepath.Join(other, "target")); err == nil {
		t.Fatal("replace across directories succeeded")
	}
}

func TestIsTemp(t *testing.T) {
	for name, want := range map[string]bool{
		".atomicfile-abc.tmp": true,
		".atomicfile-.tmp":    true,
		"atomicfile-abc.tmp":  false,
		".atomicfile-abc":     false,
		".scene-abc.tmp":      false,
		"room.yaml":           false,
	} {
		if got := atomicfile.IsTemp(name); got != want {
			t.Errorf("IsTemp(%q) = %v, want %v", name, got, want)
		}
	}
}
