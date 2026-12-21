package thumbcache

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	// DefaultSize is the default thumbnail edge length in pixels.
	DefaultSize = 128

	// DefaultMaxDiskBytes is the default LRU byte budget for cached PNGs on disk (64 MiB).
	DefaultMaxDiskBytes int64 = 64 << 20

	maxImageFileBytes    int64 = 16 << 20
	maxModelFileBytes    int64 = 32 << 20
	maxYAMLFileBytes     int64 = 4 << 20
	maxDiskPNGBytes      int64 = 4 << 20
	maxDiskManifestBytes int64 = 16 << 20
	maxDiskPNGDim              = 1024
	maxImagePixels       int64 = 16_777_216 // e.g. 4096x4096
	maxAsepriteRawBytes  int64 = 64 << 20
	maxAsepriteCels            = 256
	maxDependencyFiles         = 64
	maxDependencyDepth         = 4
)

// NormalizePath validates and cleans a slash-separated project-relative asset path.
// It rejects empty paths, NUL bytes, ".", parent traversals (".."), absolute paths, and Windows drive prefixes.
func NormalizePath(rel string) (string, error) {
	if strings.IndexByte(rel, 0) >= 0 {
		return "", errors.New("thumbcache: asset path contains NUL byte")
	}
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", errors.New("thumbcache: empty asset path")
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return "", fmt.Errorf("thumbcache: asset path %q must be relative", rel)
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if len(slashed) >= 2 && slashed[1] == ':' {
		return "", fmt.Errorf("thumbcache: asset path %q must not contain a drive prefix", rel)
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("thumbcache: asset path %q escapes project root", rel)
		}
	}
	clean := path.Clean(slashed)
	if clean == "." || !fs.ValidPath(clean) {
		return "", fmt.Errorf("thumbcache: invalid asset path %q", rel)
	}
	return clean, nil
}

// VerifyWithinRoot checks that rel resolves strictly inside rootDir after evaluating symlinks,
// returning the cleaned absolute path. It rejects traversal, NUL bytes, and symlink escapes.
func VerifyWithinRoot(rootDir, rel string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", errors.New("thumbcache: empty project root")
	}
	cleanRel, err := NormalizePath(rel)
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		realRoot = rootAbs
	}
	abs := filepath.Join(rootAbs, filepath.FromSlash(cleanRel))
	realTarget, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	checkRel, err := filepath.Rel(realRoot, realTarget)
	if err != nil || checkRel == "." || checkRel == ".." ||
		strings.HasPrefix(checkRel, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(checkRel) {
		return "", fmt.Errorf("thumbcache: path %q resolves outside project root", rel)
	}
	return abs, nil
}

// confinedDirFS serves files strictly inside root using os.OpenRoot to enforce
// kernel-level symlink and traversal confinement without TOCTOU races.
type confinedDirFS struct {
	root string
}

func newConfinedDirFS(root string) fs.FS {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		rootAbs = filepath.Clean(root)
	}
	return confinedDirFS{root: rootAbs}
}

func (c confinedDirFS) Open(name string) (fs.File, error) {
	clean, err := NormalizePath(name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	r, err := os.OpenRoot(c.root)
	if err != nil {
		return nil, err
	}
	f, err := r.Open(filepath.FromSlash(clean))
	_ = r.Close()
	if err != nil {
		return nil, err
	}
	return f, nil
}

func readConfinedFileLimited(rootDir, rel string, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, errors.New("thumbcache: empty project root")
	}
	cleanRel, err := NormalizePath(rel)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.FromSlash(cleanRel))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readFileHandleLimited(f, cleanRel, maxBytes)
}

func readFileBounded(absPath string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(absPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readFileHandleLimited(f, absPath, maxBytes)
}

func readFileHandleLimited(f *os.File, label string, maxBytes int64) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("thumbcache: %q is a directory", label)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("thumbcache: %q exceeds size limit (%d bytes)", label, maxBytes)
	}
	if maxBytes <= 0 {
		return io.ReadAll(f)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("thumbcache: %q exceeds size limit (%d bytes)", label, maxBytes)
	}
	return data, nil
}
