package savefile_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/savefile"
)

func TestWriteWithBackupPreservesPreviousValidCopy(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "world.yaml")
	backup := primary + ".bak"
	valid := func(b []byte) bool { return strings.HasPrefix(string(b), "version:") }

	if err := savefile.WriteWithBackup(dir, primary, backup, []byte("version: 1\nstep: 1\n"), valid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("first write should not create backup, stat err = %v", err)
	}

	if err := savefile.WriteWithBackup(dir, primary, backup, []byte("version: 1\nstep: 2\n"), valid); err != nil {
		t.Fatal(err)
	}
	gotPrimary, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	gotBackup, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotPrimary) != "version: 1\nstep: 2\n" {
		t.Fatalf("primary = %q, want step 2", gotPrimary)
	}
	if string(gotBackup) != "version: 1\nstep: 1\n" {
		t.Fatalf("backup = %q, want step 1", gotBackup)
	}

	// Corrupt primary on disk, then write step 3: backup must keep valid step 1.
	if err := os.WriteFile(primary, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := savefile.WriteWithBackup(dir, primary, backup, []byte("version: 1\nstep: 3\n"), valid); err != nil {
		t.Fatal(err)
	}
	gotBackup, err = os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBackup) != "version: 1\nstep: 1\n" {
		t.Fatalf("backup after corrupt primary = %q, want step 1 preserved", gotBackup)
	}
}

func TestWriteStagedCleansTempOnBeforeRenameFailure(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "world.json")
	if err := savefile.WriteAtomic(dir, primary, []byte(`{"tick":1}`)); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("simulated backup crash")
	err := savefile.WriteStaged(dir, primary, []byte(`{"tick":2}`), func() error {
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("WriteStaged err = %v, want %v", err, boom)
	}
	got, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"tick":1}` {
		t.Fatalf("primary = %q, want original intact", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".save-") {
			t.Fatalf("leftover temp file after failure: %s", e.Name())
		}
	}
}

func TestSweepStaleTemps(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, ".save-old.tmp")
	fresh := filepath.Join(dir, ".save-new.tmp")
	other := filepath.Join(dir, "keep.tmp")
	for _, p := range []string{stale, fresh, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * savefile.StaleTempAge)
	for _, p := range []string{stale, other} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	savefile.SweepStaleTemps(dir)
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale temp file survived: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh temp file was removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
}

func TestDirSyncUnsupported(t *testing.T) {
	for _, err := range []error{
		&fs.PathError{Op: "sync", Path: "/saves", Err: syscall.EINVAL},
		&fs.PathError{Op: "sync", Path: "/saves", Err: syscall.ENOTSUP},
		fmt.Errorf("sync: %w", errors.ErrUnsupported),
	} {
		if !savefile.DirSyncUnsupported(err) {
			t.Errorf("DirSyncUnsupported(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		&fs.PathError{Op: "sync", Path: "/saves", Err: syscall.EIO},
		errors.New("disk full"),
	} {
		if savefile.DirSyncUnsupported(err) {
			t.Errorf("DirSyncUnsupported(%v) = true, want false", err)
		}
	}
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"world", "chunk_0_0", "town.yaml", "slot-1.json"} {
		if err := savefile.ValidateName(ok); err != nil {
			t.Errorf("ValidateName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		".hidden",
		"trailing.",
		" leading",
		"trailing ",
		"../escape",
		"a/b",
		`a\b`,
		"bad:name",
		"CON",
		"nul.yaml",
		"COM1",
		"LPT9.json",
		"a\x00b",
		strings.Repeat("a", 201),
	} {
		if err := savefile.ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", bad)
		}
	}
}
