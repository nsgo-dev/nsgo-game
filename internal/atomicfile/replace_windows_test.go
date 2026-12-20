package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestWriteWaitsForWindowsReader(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "room.yaml")
	if err := os.WriteFile(path, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	probe := filepath.Join(dir, "probe.yaml")
	if err := os.WriteFile(probe, []byte("probe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(probe, path); !errors.Is(err, errorSharingViolation) && !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("rename while the reader is open: %v", err)
	}

	synctest.Test(t, func(t *testing.T) {
		// Release the real Windows handle only after the save begins waiting.
		release := time.AfterFunc(100*time.Millisecond, func() { _ = reader.Close() })
		defer release.Stop()
		if err := Write(path, []byte("after"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "after" {
		t.Fatalf("saved data = %q, err = %v", data, err)
	}
}

func TestWriteKeepsWindowsDestinationWhenBlocked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "room.yaml")
	if err := os.WriteFile(path, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := Write(path, []byte("after"), 0o644); !errors.Is(err, errorSharingViolation) && !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("save with a persistent reader: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "before" {
		t.Fatalf("saved data after failure = %q, err = %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "room.yaml" {
		t.Fatalf("unexpected files after failure: %v", entries)
	}
}
