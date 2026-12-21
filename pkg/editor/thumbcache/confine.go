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
	maxImagePixels       int64 = 16_777_216 // e.g. 4096x4096
	maxAsepriteRawBytes  int64 = 64 << 20
	maxDependencyFiles         = 64
	maxDependencyDepth         = 4
)

// NormalizePath validates and cleans a slash-separated project-relative asset path.
// It rejects empty paths, ".", parent traversals (".."), absolute paths, and Windows drive prefixes.
func NormalizePath(rel string) (string, error) {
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
// returning the cleaned absolute path. It rejects traversal and symlink escapes.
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

// confinedDirFS wraps os.DirFS(root) and refuses opening any path whose resolved real path
// escapes root via symlinks or traversal.
type confinedDirFS struct {
	root     string
	realRoot string
	base     fs.FS
}

func newConfinedDirFS(root string) fs.FS {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		rootAbs = filepath.Clean(root)
	}
	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		realRoot = rootAbs
	}
	return confinedDirFS{
		root:     rootAbs,
		realRoot: realRoot,
		base:     os.DirFS(rootAbs),
	}
}

func (c confinedDirFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || name == "." {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	abs := filepath.Join(c.root, filepath.FromSlash(name))
	realTarget, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(c.realRoot, realTarget)
	if err != nil || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(rel) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return c.base.Open(name)
}

func readConfinedFileLimited(rootDir, rel string, maxBytes int64) ([]byte, error) {
	abs, err := VerifyWithinRoot(rootDir, rel)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("thumbcache: %q is a directory", rel)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, fmt.Errorf("thumbcache: %q exceeds size limit (%d bytes)", rel, maxBytes)
	}
	if maxBytes <= 0 {
		return io.ReadAll(f)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("thumbcache: %q exceeds size limit (%d bytes)", rel, maxBytes)
	}
	return data, nil
}
