// Package atomicfile replaces files durably. It stages the new contents in a temporary file beside the target, syncs it, renames it over the target, and syncs the directory, so a crash or a failed write leaves either the previous contents or the new ones, never a truncated file. On Windows the rename waits briefly for a reader that holds the target open without delete sharing.
//
// It depends only on the standard library, so headless builds may link it.
package atomicfile

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Temporary files are named TempPrefix, a random token and TempSuffix, so watchers and sweepers can recognize a write in progress or one interrupted by a crash.
const (
	TempPrefix = ".atomicfile-"
	TempSuffix = ".tmp"
)

// IsTemp reports whether name, a base name, is a temporary file staged by Write or WriteIn.
func IsTemp(name string) bool {
	return strings.HasPrefix(name, TempPrefix) && strings.HasSuffix(name, TempSuffix)
}

// Write replaces the file at path with data and gives it mode perm. The parent directory must already exist.
func Write(path string, data []byte, perm fs.FileMode) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return WriteIn(root, filepath.Base(path), data, perm)
}

// WriteIn replaces the file at rel inside root with data and gives it mode perm. The parent directory must already exist inside root. Every step goes through root, so rel cannot escape it.
func WriteIn(root *os.Root, rel string, data []byte, perm fs.FileMode) (err error) {
	dir := filepath.Dir(rel)
	f, tmp, err := createTemp(root, dir)
	if err != nil {
		return err
	}
	closed, renamed := false, false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !renamed {
			_ = root.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	closed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := renameIn(root, tmp, rel); err != nil {
		return err
	}
	renamed = true
	return syncDirIn(root, dir)
}

// Replace renames from over to, retrying on Windows while a reader without delete sharing holds to open. Both paths must be in the same directory. Callers that stage their own temporary file, such as internal/savefile, use it to share the retry.
func Replace(from, to string) error {
	dir := filepath.Dir(to)
	if filepath.Dir(from) != dir {
		return &os.LinkError{Op: "replace", Old: from, New: to, Err: errors.New("source and target are in different directories")}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return renameIn(root, filepath.Base(from), filepath.Base(to))
}

func createTemp(root *os.Root, dir string) (*os.File, string, error) {
	for range 10000 {
		name := filepath.Join(dir, TempPrefix+strconv.FormatUint(rand.Uint64(), 36)+TempSuffix)
		f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, name, err
	}
	return nil, "", &fs.PathError{Op: "createtemp", Path: filepath.Join(dir, TempPrefix+"*"+TempSuffix), Err: fs.ErrExist}
}

// SyncDir flushes directory metadata after a rename or removal so the change survives a crash. Windows cannot sync a directory handle and needs no separate sync for renames, so it is skipped there; anywhere else a failure is returned, except that a file system that cannot sync a directory at all (EINVAL or ENOTSUP, as on some network and FUSE mounts) is treated as having nothing to sync.
func SyncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}
	return syncAndClose(d)
}

func syncDirIn(root *os.Root, dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := root.Open(dir)
	if err != nil {
		return fmt.Errorf("sync directory: %w", err)
	}
	return syncAndClose(d)
}

func syncAndClose(d *os.File) error {
	err := d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	if err != nil && !DirSyncUnsupported(err) {
		return fmt.Errorf("sync directory: %w", err)
	}
	return nil
}

// DirSyncUnsupported reports whether err from syncing a directory means the file system does not support it rather than that it failed.
func DirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) || errors.Is(err, errors.ErrUnsupported)
}
