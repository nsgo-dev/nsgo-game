//go:build windows

package editor

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenSharedLetsTheFileBeRenamedReplacedAndDeleted checks that a project file the editor's background readers have open, through openShared, can still be renamed, replaced by an atomic save and deleted on Windows, and that its handle keeps reading what it opened.
func TestOpenSharedLetsTheFileBeRenamedReplacedAndDeleted(t *testing.T) {
	dir := t.TempDir()
	stone := filepath.Join(dir, "stone.material.yaml")
	rock := filepath.Join(dir, "rock.material.yaml")
	if err := os.WriteFile(stone, []byte("type: material\nversion: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(stone)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	if err := os.Rename(stone, rock); err != nil {
		t.Fatalf("renaming the open file: %v", err)
	}
	if err := writeFileAtomic(rock, []byte("type: material\nversion: 1\nuid: mat0000000001\n")); err != nil {
		t.Fatalf("saving over the open file: %v", err)
	}
	if data, err := io.ReadAll(f); err != nil || string(data) != "type: material\nversion: 1\n" {
		t.Fatalf("reading the open handle = %q, %v", data, err)
	}

	g, err := openShared(rock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = g.Close() }()
	if err := os.Remove(rock); err != nil {
		t.Fatalf("deleting the open file: %v", err)
	}
}

// TestOpenSharedLetsTheDirectoryBeRenamed checks that a directory the editor's background readers are listing, through openShared, can still be renamed and removed on Windows.
func TestOpenSharedLetsTheDirectoryBeRenamed(t *testing.T) {
	dir := t.TempDir()
	levels := filepath.Join(dir, "levels")
	if err := os.Mkdir(levels, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := openShared(levels)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.ReadDir(-1); err != nil {
		t.Fatalf("listing the directory: %v", err)
	}
	stages := filepath.Join(dir, "stages")
	if err := os.Rename(levels, stages); err != nil {
		t.Fatalf("renaming the open directory: %v", err)
	}
	if err := os.Remove(stages); err != nil {
		t.Fatalf("removing the open directory: %v", err)
	}
}

// TestReviewWritesReplaceAFileABackgroundReaderHasOpen checks that a review's Keep, Revert and their Undo, which write through writeReviewFileAtomic, can replace a project file the editor's background readers have open through openShared. A plain os.Rename is refused with "Access is denied" then, so one Undo after a Keep left the kept files on disk.
func TestReviewWritesReplaceAFileABackgroundReaderHasOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "level_01.scene.yaml")
	if err := os.WriteFile(path, []byte("name: kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	if err := writeReviewFileAtomic(path, []byte("name: before\n")); err != nil {
		t.Fatalf("replacing the open file: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "name: before\n" {
		t.Fatalf("file after the review write = %q, %v", data, err)
	}
}
