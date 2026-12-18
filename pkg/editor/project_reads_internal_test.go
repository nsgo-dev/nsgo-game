package editor

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestMoveFileWaitsForTheProblemCheckToLetGoOfTheProject moves a directory, and undoes the move, while the background problem check holds a file inside it open: the move cancels the check and waits for it to close the file before renaming the directory, which Windows refuses while any file below it is open, and the check runs again afterwards.
func TestMoveFileWaitsForTheProblemCheckToLetGoOfTheProject(t *testing.T) {
	dir := t.TempDir()
	gameYAML := "version: 2\nname: Hold\nid: dev.example.hold\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\n"
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "levels"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "levels", "notes.txt"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ed.Close() })

	// An armed check opens the file it is told to and keeps it open until its context is cancelled, noting whether the file was moved away meanwhile; every other check finds nothing. Nothing in a move cancels the check before it renames the files unless the move holds the check off first.
	var armed atomic.Pointer[string]
	opened := make(chan struct{}, 1)
	closed := make(chan bool, 1)
	var checks atomic.Int32
	ed.problems.checkFn = func(ctx context.Context, dir string, _ *sceneformat.ComponentRegistry) ([]assetcheck.Problem, error) {
		checks.Add(1)
		rel := armed.Swap(nil)
		if rel == nil {
			return nil, nil
		}
		name := filepath.Join(dir, filepath.FromSlash(*rel))
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		opened <- struct{}{}
		<-ctx.Done()
		_, statErr := os.Stat(name)
		_ = f.Close()
		closed <- statErr == nil
		return nil, ctx.Err()
	}
	waitClosed := func(what string) {
		t.Helper()
		select {
		case stillThere := <-closed:
			if !stillThere {
				t.Fatal(what + " moved the file while the problem check still had it open")
			}
		case <-time.After(30 * time.Second):
			t.Fatal(what + " never cancelled the problem check")
		}
	}
	holdOpen := func(rel string) {
		t.Helper()
		armed.Store(&rel)
		ed.CheckProblems()
		select {
		case <-opened:
		case <-time.After(30 * time.Second):
			t.Fatal("the problem check never opened " + rel)
		}
	}

	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	holdOpen("levels/notes.txt")
	held := checks.Load()
	if err := ed.MoveFile("levels", "stages"); err != nil {
		t.Fatalf("MoveFile while the check had levels/notes.txt open: %v", err)
	}
	waitClosed("MoveFile")
	ed.WaitForProblems()
	if checks.Load() == held {
		t.Fatal("the problem check the move cancelled did not run again")
	}

	holdOpen("stages/notes.txt")
	if !ed.Undo() {
		t.Fatalf("undo while the check had stages/notes.txt open: %s", ed.Status)
	}
	waitClosed("undo")
	if _, err := os.Stat(filepath.Join(dir, "levels", "notes.txt")); err != nil {
		t.Fatalf("after undo: %v", err)
	}
	ed.WaitForProblems()
}

// TestSharedDirFSReadsAsDirFSDoes checks that the file system the problem check and the disk watcher read the project through opens, lists and reads files as os.DirFS does.
func TestSharedDirFSReadsAsDirFSDoes(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"game.yaml":                  "name: Shared\n",
		"scenes/level.scene.yaml":    "version: 2\n",
		"scenes/deep/tiles.png":      "png",
		"scenes/deep/empty.material": "",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fsys := sharedDirFS(dir)
	var walked []string
	if err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		walked = append(walked, fmt.Sprintf("%s dir=%v", p, d.IsDir()))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		". dir=true",
		"game.yaml dir=false",
		"scenes dir=true",
		"scenes/deep dir=true",
		"scenes/deep/empty.material dir=false",
		"scenes/deep/tiles.png dir=false",
		"scenes/level.scene.yaml dir=false",
	}
	if !slices.Equal(walked, want) {
		t.Fatalf("WalkDir = %q, want %q", walked, want)
	}
	if data, err := fs.ReadFile(fsys, "scenes/deep/tiles.png"); err != nil || string(data) != "png" {
		t.Fatalf("ReadFile = %q, %v", data, err)
	}
	if info, err := fs.Stat(fsys, "scenes/level.scene.yaml"); err != nil || info.IsDir() || info.Size() != int64(len("version: 2\n")) || info.Name() != "level.scene.yaml" {
		t.Fatalf("Stat = %v, %v", info, err)
	}
	if data, err := readFileShared(filepath.Join(dir, "game.yaml")); err != nil || string(data) != "name: Shared\n" {
		t.Fatalf("readFileShared = %q, %v", data, err)
	}
	if _, err := sharedDirFS(dir).Open("missing.yaml"); !os.IsNotExist(err) {
		t.Fatalf("opening a missing file: %v", err)
	}
	if _, err := sharedDirFS(dir).Open("../game.yaml"); err == nil {
		t.Fatal("opened a path outside the directory")
	}
}
