package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidPipelineCache is returned when PipelineCacheOptions fail validation.
var ErrInvalidPipelineCache = errors.New("render3d: invalid pipeline cache options")

// pipelineCacheVersionMarker is written inside each version-prefixed cache subdirectory
// so PruneObsoleteVersions only removes cache-managed sibling directories.
const pipelineCacheVersionMarker = ".nsgo-pipeline-cache-version"

// PipelineCacheOptions configures persistent GPU pipeline cache attachment,
// version namespacing, and LRU on-disk size pruning.
type PipelineCacheOptions struct {
	// MaxDiskBytes bounds the total bytes of cache files kept in the active cache
	// directory. Zero disables size-based eviction; negative values are rejected.
	MaxDiskBytes int64
	// VersionPrefix optionally namespaces cache entries in a subdirectory under the
	// cache root (for example "v1.2.0" or "1.2.0+abc123") so upgrading engine or
	// application shaders isolates new entries cleanly. Path separators, "..",
	// leading/trailing dots, and Windows reserved device names are rejected.
	VersionPrefix string
	// PruneObsoleteVersions removes sibling version-prefixed cache subdirectories
	// managed by render3d (marked with .nsgo-pipeline-cache-version) when
	// VersionPrefix is set, reclaiming disk space after shader or application upgrades.
	PruneObsoleteVersions bool
}

// PipelineCachePruneStats summarizes one PrunePipelineCache pass.
type PipelineCachePruneStats struct {
	TotalBytesBefore int64
	TotalBytesAfter  int64
	EvictedFiles     int
	EvictedBytes     int64
	KeptFiles        int
	RemovedVersions  int
}

// AttachPipelineCache opens the app's persistent pipeline cache and attaches it
// to dev. Web targets have no CacheDir and use an in-memory cache. The cache is
// stored below <CacheDir>/pipelines and is safe to share across renderer users.
func AttachPipelineCache(cx *core.Scope, dev *gpu.Device) (*gpu.PipelineCache, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.ErrDeviceLost
	}
	dir := ""
	if cx != nil && cx.CacheDir() != "" {
		dir = filepath.Join(cx.CacheDir(), "pipelines")
	}
	cache, err := gpu.NewPipelineCache(dir)
	if err != nil {
		return nil, err
	}
	dev.SetPipelineCache(cache)
	return cache, nil
}

// AttachPipelineCacheWithOptions opens a persistent pipeline cache under dir
// (or <cx.CacheDir()>/pipelines when dir is empty), applies version-prefix
// namespacing and optional disk-budget / obsolete-version pruning from opts,
// and attaches the cache to dev. When both dir and cx.CacheDir() are empty,
// an in-memory cache is attached.
func AttachPipelineCacheWithOptions(cx *core.Scope, dev *gpu.Device, dir string, opts PipelineCacheOptions) (*gpu.PipelineCache, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.ErrDeviceLost
	}
	prefix, err := validatePipelineCacheOptions(opts)
	if err != nil {
		return nil, err
	}
	baseDir := strings.TrimSpace(dir)
	if baseDir == "" && cx != nil && cx.CacheDir() != "" {
		baseDir = filepath.Join(cx.CacheDir(), "pipelines")
	}
	cacheDir := baseDir
	if cacheDir != "" {
		if prefix != "" {
			cacheDir = filepath.Join(baseDir, prefix)
		}
		if opts.PruneObsoleteVersions && prefix != "" {
			if _, err := pruneObsoleteVersionDirs(baseDir, prefix); err != nil {
				return nil, err
			}
		}
		if opts.MaxDiskBytes > 0 {
			if _, err := prunePipelineCacheDir(cacheDir, opts.MaxDiskBytes); err != nil {
				return nil, err
			}
		}
		if prefix != "" {
			if err := os.MkdirAll(cacheDir, 0o755); err != nil {
				return nil, fmt.Errorf("render3d: create pipeline cache dir: %w", err)
			}
			if err := writePipelineCacheMarker(cacheDir, prefix); err != nil {
				return nil, fmt.Errorf("render3d: write pipeline cache version marker: %w", err)
			}
		}
	}
	cache, err := gpu.NewPipelineCache(cacheDir)
	if err != nil {
		return nil, err
	}
	dev.SetPipelineCache(cache)
	return cache, nil
}

// PrunePipelineCache enforces opts.MaxDiskBytes (LRU oldest-first eviction by
// file mtime) and opts.PruneObsoleteVersions (removing cache-managed sibling
// version subdirectories when opts.VersionPrefix is set) on the persistent
// pipeline cache directory rooted at dir. In-flight temporary files (".tmp" or
// dot-prefixed temp files) are never deleted or corrupted.
func PrunePipelineCache(dir string, opts PipelineCacheOptions) (PipelineCachePruneStats, error) {
	prefix, err := validatePipelineCacheOptions(opts)
	if err != nil {
		return PipelineCachePruneStats{}, err
	}
	baseDir := strings.TrimSpace(dir)
	if baseDir == "" {
		return PipelineCachePruneStats{}, nil
	}
	var stats PipelineCachePruneStats
	targetDir := baseDir
	if prefix != "" {
		targetDir = filepath.Join(baseDir, prefix)
		if opts.PruneObsoleteVersions {
			removed, err := pruneObsoleteVersionDirs(baseDir, prefix)
			if err != nil {
				return PipelineCachePruneStats{}, err
			}
			stats.RemovedVersions = removed
		}
	}
	dirStats, err := prunePipelineCacheDir(targetDir, opts.MaxDiskBytes)
	if err != nil {
		return dirStats, err
	}
	dirStats.RemovedVersions = stats.RemovedVersions
	return dirStats, nil
}

func validatePipelineCacheOptions(opts PipelineCacheOptions) (string, error) {
	if opts.MaxDiskBytes < 0 {
		return "", fmt.Errorf("%w: MaxDiskBytes %d must be non-negative", ErrInvalidPipelineCache, opts.MaxDiskBytes)
	}
	if opts.VersionPrefix == "" {
		return "", nil
	}
	if err := validatePipelineVersionToken(opts.VersionPrefix); err != nil {
		return "", fmt.Errorf("%w: VersionPrefix %q %s", ErrInvalidPipelineCache, opts.VersionPrefix, err)
	}
	return opts.VersionPrefix, nil
}

// validatePipelineVersionToken enforces a safe, cross-platform version identifier
// shared by PipelineManifest.AppKey and PipelineCacheOptions.VersionPrefix.
func validatePipelineVersionToken(raw string) error {
	if len(raw) > 128 {
		return errors.New("exceeds 128 characters")
	}
	if strings.Contains(raw, "..") || strings.ContainsAny(raw, `/\`) || strings.ContainsRune(raw, 0) {
		return errors.New("must not contain path separators or traversal")
	}
	if strings.HasPrefix(raw, ".") || strings.HasSuffix(raw, ".") {
		return errors.New("must not start or end with '.'")
	}
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' || r == '+' {
			continue
		}
		return fmt.Errorf("contains unsupported character %q (allowed: A-Z, a-z, 0-9, '.', '_', '-', '+')", r)
	}
	if isWindowsReservedName(raw) {
		return errors.New("uses a reserved Windows device name")
	}
	return nil
}

func isWindowsReservedName(name string) bool {
	base := name
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

type cacheEntryFile struct {
	name string
	size int64
	mod  time.Time
}

type cacheEntryGroup struct {
	key   string
	files []cacheEntryFile
	size  int64
	mod   time.Time
}

func isPipelineCacheTempName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".tmp")
}

func cacheEntryKey(name string) (string, bool) {
	if isPipelineCacheTempName(name) {
		return "", false
	}
	if key, ok := strings.CutSuffix(name, ".json"); ok && key != "" {
		return key, true
	}
	if rest, ok := strings.CutSuffix(name, ".bin"); ok && rest != "" {
		if dot := strings.LastIndexByte(rest, '.'); dot > 0 {
			return rest[:dot], true
		}
		return rest, true
	}
	return "", false
}

func prunePipelineCacheDir(dir string, maxDiskBytes int64) (PipelineCachePruneStats, error) {
	var stats PipelineCachePruneStats
	des, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return stats, nil
		}
		return stats, fmt.Errorf("render3d: read pipeline cache dir: %w", err)
	}

	byKey := make(map[string]*cacheEntryGroup)
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		key, ok := cacheEntryKey(name)
		if !ok {
			continue
		}
		info, err := de.Info()
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return stats, fmt.Errorf("render3d: stat pipeline cache entry %q: %w", name, err)
		}
		sz := info.Size()
		mod := info.ModTime()
		g := byKey[key]
		if g == nil {
			g = &cacheEntryGroup{key: key, mod: mod}
			byKey[key] = g
		}
		g.files = append(g.files, cacheEntryFile{name: name, size: sz, mod: mod})
		g.size += sz
		if mod.After(g.mod) {
			g.mod = mod
		}
		stats.TotalBytesBefore += sz
		stats.KeptFiles++
	}

	stats.TotalBytesAfter = stats.TotalBytesBefore
	if maxDiskBytes <= 0 || stats.TotalBytesBefore <= maxDiskBytes {
		return stats, nil
	}

	groups := make([]*cacheEntryGroup, 0, len(byKey))
	for _, g := range byKey {
		slices.SortFunc(g.files, func(a, b cacheEntryFile) int {
			return cmp.Compare(a.name, b.name)
		})
		groups = append(groups, g)
	}
	// Deterministic LRU order: oldest mtime first, then lexicographical key.
	slices.SortFunc(groups, func(a, b *cacheEntryGroup) int {
		if a.mod.Before(b.mod) {
			return -1
		}
		if a.mod.After(b.mod) {
			return 1
		}
		return cmp.Compare(a.key, b.key)
	})

	remaining := stats.TotalBytesBefore
	for _, g := range groups {
		if remaining <= maxDiskBytes {
			break
		}
		for _, f := range g.files {
			err := os.Remove(filepath.Join(dir, f.name))
			if err != nil {
				if os.IsNotExist(err) {
					remaining -= f.size
					stats.KeptFiles--
					continue
				}
				stats.TotalBytesAfter = max(remaining, 0)
				return stats, fmt.Errorf("render3d: evict pipeline cache entry %q: %w", f.name, err)
			}
			remaining -= f.size
			stats.EvictedFiles++
			stats.EvictedBytes += f.size
			stats.KeptFiles--
		}
	}
	stats.TotalBytesAfter = max(remaining, 0)
	return stats, nil
}

func pruneObsoleteVersionDirs(baseDir, activePrefix string) (int, error) {
	des, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("render3d: read pipeline cache root: %w", err)
	}
	removed := 0
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		name := de.Name()
		if name == activePrefix || strings.HasPrefix(name, ".") {
			continue
		}
		sub := filepath.Join(baseDir, name)
		if !isManagedPipelineVersionDir(sub) {
			continue
		}
		if err := os.RemoveAll(sub); err != nil {
			return removed, fmt.Errorf("render3d: prune obsolete pipeline cache version %q: %w", name, err)
		}
		removed++
	}
	return removed, nil
}

// isManagedPipelineVersionDir strictly requires the cache-version marker file
// written by AttachPipelineCacheWithOptions so unrelated directories holding
// JSON or binary files (for example saves/ or config/) are never removed.
func isManagedPipelineVersionDir(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, pipelineCacheVersionMarker))
	return err == nil && !info.IsDir()
}

func writePipelineCacheMarker(dir, prefix string) error {
	dst := filepath.Join(dir, pipelineCacheVersionMarker)
	tmp, err := os.CreateTemp(dir, ".nsgo-pipeline-marker-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.WriteString(prefix + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
