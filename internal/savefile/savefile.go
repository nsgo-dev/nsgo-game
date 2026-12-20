// Package savefile provides core-free atomic file staging, backup rotation,
// directory syncing, stale temporary-file cleanup, and portable filename
// validation shared by pkg/save and pkg/online/gameserver.
package savefile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
)

// StaleTempAge is how old a .save-*.tmp file must be before SweepStaleTemps
// treats it as left behind by an interrupted write rather than one in progress.
const StaleTempAge = time.Hour

// WriteTemp writes data to a new temporary file in dir, syncs it to disk and
// closes it, returning its path.
func WriteTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".save-*.tmp")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	ok = true
	return name, nil
}

// WriteAtomic writes data to target inside dir by staging a synced temporary file, replacing target with it through atomicfile.Replace, and syncing dir.
func WriteAtomic(dir, target string, data []byte) error {
	tmpName, err := WriteTemp(dir, data)
	if err != nil {
		return err
	}
	if err := atomicfile.Replace(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return SyncDir(dir)
}

// WriteStaged stages data into a synced temporary file in dir, runs beforeRename (if non-nil) before touching primary, atomically replaces primary with the temporary file through atomicfile.Replace, and syncs dir. If staging, beforeRename, or rename fails, the staged temporary file is removed and primary is unchanged.
func WriteStaged(dir, primary string, data []byte, beforeRename func() error) error {
	tmpName, err := WriteTemp(dir, data)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	if beforeRename != nil {
		if err := beforeRename(); err != nil {
			return err
		}
	}
	if err := atomicfile.Replace(tmpName, primary); err != nil {
		return err
	}
	renamed = true
	return SyncDir(dir)
}

// WriteWithBackup stages data in dir, preserves any existing primary that
// passes valid (or any existing primary when valid is nil) in backup via
// WriteAtomic, renames the staged file over primary, and syncs dir.
func WriteWithBackup(dir, primary, backup string, data []byte, valid func([]byte) bool) error {
	return WriteStaged(dir, primary, data, func() error {
		prev, err := os.ReadFile(primary)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read previous copy: %w", err)
		}
		if valid == nil || valid(prev) {
			if err := WriteAtomic(dir, backup, prev); err != nil {
				return fmt.Errorf("write backup: %w", err)
			}
		}
		return nil
	})
}

// SweepStaleTemps removes .save-*.tmp staging files older than StaleTempAge.
// Errors are ignored: a file that cannot be removed now is tried again later.
func SweepStaleTemps(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-StaleTempAge)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, ".save-") || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// SyncDir forwards to atomicfile.SyncDir: it flushes directory metadata after a rename or removal so the change survives a crash.
func SyncDir(dir string) error { return atomicfile.SyncDir(dir) }

// DirSyncUnsupported forwards to atomicfile.DirSyncUnsupported: it reports whether err from syncing a directory means the file system does not support it rather than that it failed.
func DirSyncUnsupported(err error) bool { return atomicfile.DirSyncUnsupported(err) }

// ValidateName rejects empty names, overly long names, path separators,
// traversal sequences, leading or trailing dots or spaces, control characters,
// and Windows-reserved filenames.
func ValidateName(name string) error {
	if name == "" || len(name) > 200 {
		return fmt.Errorf("invalid name %q", name)
	}
	if name[0] == '.' || name[len(name)-1] == '.' || name[0] == ' ' || name[len(name)-1] == ' ' {
		return fmt.Errorf("invalid name %q", name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("invalid name %q", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("invalid name %q", name)
		}
		switch r {
		case '/', '\\', '<', '>', ':', '"', '|', '?', '*':
			return fmt.Errorf("invalid name %q", name)
		}
	}
	if isWindowsReserved(name) {
		return fmt.Errorf("invalid name %q", name)
	}
	return nil
}

func isWindowsReserved(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(base)
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		d := base[3]
		return d >= '1' && d <= '9'
	}
	return false
}
