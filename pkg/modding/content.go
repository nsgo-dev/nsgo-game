package modding

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"
)

// contentCategories are the canonical top-level directories exposed by [Manager.ContentFS], in sorted byte order.
var contentCategories = []string{"assets", "datatables", "l10n", "scenes"}

// maxSymlinkHops bounds symlink traversal during confinement checks to refuse symlink loops.
const maxSymlinkHops = 40

type indexedEntry struct {
	modRel string
	isDir  bool
}

type contentLayer struct {
	modID      string
	modFS      fs.FS
	rlfs       fs.ReadLinkFS // non-nil when modFS implements fs.ReadLinkFS
	contribDir string        // cleaned relative directory inside modFS
	indexed    bool
	entries    map[string]indexedEntry // relative path under contribDir -> precomputed modRel & isDir
	dirs       map[string]struct{}     // relative dir paths under contribDir ("" for contribDir itself)
}

type categorySnapshot struct {
	layers       []contentLayer      // layers in load order (later mods win)
	winner       map[string]int      // relative path under category -> highest-priority indexed layer index
	readLinkDirs map[string]struct{} // union of indexed dirs across ReadLinkFS layers
	hasUnindexed bool
}

type contentSnapshot struct {
	byCategory map[string]*categorySnapshot
}

func joinModRel(contribDir, rest string) string {
	if rest == "" {
		return contribDir
	}
	if contribDir == "." {
		return rest
	}
	return contribDir + "/" + rest
}

func parentRelPath(rest string) string {
	if idx := strings.LastIndexByte(rest, '/'); idx >= 0 {
		return rest[:idx]
	}
	return ""
}

func indexContentLayer(layer *contentLayer) {
	if err := checkConfinedPath(layer.modFS, layer.contribDir); err != nil {
		return
	}
	fi, err := fs.Stat(layer.modFS, layer.contribDir)
	if err != nil || !fi.IsDir() {
		return
	}
	entries := make(map[string]indexedEntry)
	dirs := map[string]struct{}{"": {}}
	if !walkIndexLayer(layer.modFS, layer.rlfs, layer.contribDir, "", layer.contribDir, entries, dirs) {
		return
	}
	layer.entries = entries
	layer.dirs = dirs
	layer.indexed = true
}

func walkIndexLayer(modFS fs.FS, rlfs fs.ReadLinkFS, contribDir, dirRel, dirDisk string, entries map[string]indexedEntry, dirs map[string]struct{}) bool {
	dirEntries, err := fs.ReadDir(modFS, dirDisk)
	if err != nil {
		return false
	}
	for _, entry := range dirEntries {
		name := entry.Name()
		childRel := name
		if dirRel != "" {
			childRel = dirRel + "/" + name
		}
		childDisk := joinModRel(contribDir, childRel)
		if rlfs != nil {
			linfo, err := rlfs.Lstat(childDisk)
			if err != nil {
				return false
			}
			if linfo.Mode()&fs.ModeSymlink != 0 {
				if err := checkConfinedPath(modFS, childDisk); err != nil {
					entries[childRel] = indexedEntry{modRel: childDisk}
					continue
				}
				fi, err := fs.Stat(modFS, childDisk)
				if err != nil {
					entries[childRel] = indexedEntry{modRel: childDisk}
					continue
				}
				if fi.IsDir() {
					// Fall back to live checks for layers containing symlinked directories.
					return false
				}
				entries[childRel] = indexedEntry{modRel: childDisk}
				continue
			}
			if linfo.IsDir() {
				entries[childRel] = indexedEntry{modRel: childDisk, isDir: true}
				dirs[childRel] = struct{}{}
				if !walkIndexLayer(modFS, rlfs, contribDir, childRel, childDisk, entries, dirs) {
					return false
				}
				continue
			}
			entries[childRel] = indexedEntry{modRel: childDisk}
			continue
		}
		if entry.IsDir() {
			entries[childRel] = indexedEntry{modRel: childDisk, isDir: true}
			dirs[childRel] = struct{}{}
			if !walkIndexLayer(modFS, rlfs, contribDir, childRel, childDisk, entries, dirs) {
				return false
			}
			continue
		}
		entries[childRel] = indexedEntry{modRel: childDisk}
	}
	return true
}

// ContentFS returns a read-only [io/fs.FS] overlaying the contributes directories of every
// currently loaded mod in load order (later mods win per path).
//
// Files appear under the canonical category directories declared by [ModContributes]:
// "assets/...", "scenes/...", "l10n/...", and "datatables/...". A host can pass the
// returned FS directly to [assets.WithFS] or take a category subtree with [io/fs.Sub]
// (for example, fs.Sub(mgr.ContentFS(), "assets") or fs.Sub(mgr.ContentFS(), "l10n")).
//
// The returned FS reflects load, unload, reload, and discovery updates safely across
// goroutines. Paths are strictly confined to each mod's directory; path traversal and
// symlinks escaping a mod's directory are refused.
func (m *Manager) ContentFS() fs.FS {
	return &contentOverlayFS{mgr: m}
}

func (m *Manager) refreshContentOverlay() {
	byCat := make(map[string]*categorySnapshot)
	for _, id := range m.order {
		mod := m.mods[id]
		if mod == nil || mod.state != StateLoaded || mod.fsys == nil {
			continue
		}
		rlfs, _ := mod.fsys.(fs.ReadLinkFS)
		c := mod.manifest.Contributes
		for _, item := range []struct {
			cat string
			dir string
		}{
			{"assets", c.Assets},
			{"datatables", c.DataTables},
			{"l10n", c.L10n},
			{"scenes", c.Scenes},
		} {
			if item.dir == "" {
				continue
			}
			catSnap := byCat[item.cat]
			if catSnap == nil {
				catSnap = &categorySnapshot{
					winner:       make(map[string]int),
					readLinkDirs: make(map[string]struct{}),
				}
				byCat[item.cat] = catSnap
			}
			layer := contentLayer{
				modID:      id,
				modFS:      mod.fsys,
				rlfs:       rlfs,
				contribDir: path.Clean(item.dir),
			}
			indexContentLayer(&layer)
			layerIdx := len(catSnap.layers)
			if layer.indexed {
				for rel := range layer.entries {
					catSnap.winner[rel] = layerIdx
				}
				if layer.rlfs != nil {
					for d := range layer.dirs {
						catSnap.readLinkDirs[d] = struct{}{}
					}
				}
			} else {
				catSnap.hasUnindexed = true
			}
			catSnap.layers = append(catSnap.layers, layer)
		}
	}
	m.contentSnap.Store(&contentSnapshot{byCategory: byCat})
}

type contentOverlayFS struct {
	mgr *Manager
}

var (
	_ fs.FS        = (*contentOverlayFS)(nil)
	_ fs.StatFS    = (*contentOverlayFS)(nil)
	_ fs.ReadDirFS = (*contentOverlayFS)(nil)
)

func (o *contentOverlayFS) snapshot() *contentSnapshot {
	if snap := o.mgr.contentSnap.Load(); snap != nil {
		return snap
	}
	return &contentSnapshot{}
}

func validOverlayPath(name string) bool {
	return fs.ValidPath(name) && !strings.Contains(name, "\\")
}

func (o *contentOverlayFS) Open(name string) (fs.File, error) {
	if !validOverlayPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	snap := o.snapshot()
	if name == "." {
		entries := o.rootEntries(snap)
		return &virtualDirFile{
			info:    virtualDirInfo{name: "."},
			entries: entries,
		}, nil
	}
	cat, rest, hasSlash := strings.Cut(name, "/")
	catSnap := snap.byCategory[cat]
	if catSnap == nil || len(catSnap.layers) == 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	layers := catSnap.layers
	if !hasSlash {
		entries, err := mergeDirEntries(layers, "", name)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return &virtualDirFile{
			info:    virtualDirInfo{name: cat},
			entries: entries,
		}, nil
	}

	layerIdx, modRel, fi, err := resolveLayerEntry(catSnap, rest)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if !fi.IsDir() {
		f, err := layers[layerIdx].modFS.Open(modRel)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return f, nil
	}
	// Highest-priority matching entry is a directory: merge all directory layers at rest.
	entries, err := mergeDirEntries(layers[:layerIdx+1], rest, name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &virtualDirFile{
		info:    virtualDirInfo{name: path.Base(name), modTime: fi.ModTime()},
		entries: entries,
	}, nil
}

func (o *contentOverlayFS) Stat(name string) (fs.FileInfo, error) {
	if !validOverlayPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	snap := o.snapshot()
	if name == "." {
		return virtualDirInfo{name: "."}, nil
	}
	cat, rest, hasSlash := strings.Cut(name, "/")
	catSnap := snap.byCategory[cat]
	if catSnap == nil || len(catSnap.layers) == 0 {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	if !hasSlash {
		return virtualDirInfo{name: cat}, nil
	}
	_, _, fi, err := resolveLayerEntry(catSnap, rest)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	return fi, nil
}

func (o *contentOverlayFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !validOverlayPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	snap := o.snapshot()
	if name == "." {
		return o.rootEntries(snap), nil
	}
	cat, rest, hasSlash := strings.Cut(name, "/")
	catSnap := snap.byCategory[cat]
	if catSnap == nil || len(catSnap.layers) == 0 {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	layers := catSnap.layers
	if !hasSlash {
		entries, err := mergeDirEntries(layers, "", name)
		if err != nil {
			return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
		}
		return entries, nil
	}
	// Verify the highest-priority layer that owns rest is a directory.
	topDirIdx, _, fi, err := resolveLayerEntry(catSnap, rest)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	if !fi.IsDir() {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	entries, err := mergeDirEntries(layers[:topDirIdx+1], rest, name)
	if err != nil {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: err}
	}
	return entries, nil
}

// resolveLayerEntry locates the highest-priority layer owning rest, using the pre-built
// category index to short-circuit misses in O(1) while preserving live symlink confinement checks.
func resolveLayerEntry(catSnap *categorySnapshot, rest string) (int, string, fs.FileInfo, error) {
	layers := catSnap.layers
	if !catSnap.hasUnindexed {
		parent := parentRelPath(rest)
		winIdx, hasWinner := catSnap.winner[rest]
		if !hasWinner {
			if _, hasParent := catSnap.readLinkDirs[parent]; !hasParent {
				return -1, "", nil, fs.ErrNotExist
			}
			// Check only ReadLinkFS layers whose indexed parent directory exists, catching late-dropped symlinks.
			for i := len(layers) - 1; i >= 0; i-- {
				layer := &layers[i]
				if layer.rlfs == nil {
					continue
				}
				if _, ok := layer.dirs[parent]; !ok {
					continue
				}
				modRel := joinModRel(layer.contribDir, rest)
				if _, err := layer.rlfs.Lstat(modRel); err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					return -1, "", nil, err
				}
				fi, err := statConfined(layer.modFS, layer.rlfs, modRel)
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					return -1, "", nil, err
				}
				return i, modRel, fi, nil
			}
			return -1, "", nil, fs.ErrNotExist
		}

		// If any higher-priority ReadLinkFS layer has the parent dir, verify no late entry overrides winIdx.
		if winIdx < len(layers)-1 {
			if _, hasParent := catSnap.readLinkDirs[parent]; hasParent {
				for i := len(layers) - 1; i > winIdx; i-- {
					layer := &layers[i]
					if layer.rlfs == nil {
						continue
					}
					if _, ok := layer.dirs[parent]; !ok {
						continue
					}
					modRel := joinModRel(layer.contribDir, rest)
					if _, err := layer.rlfs.Lstat(modRel); err != nil {
						if errors.Is(err, fs.ErrNotExist) {
							continue
						}
						return -1, "", nil, err
					}
					fi, err := statConfined(layer.modFS, layer.rlfs, modRel)
					if err != nil {
						if errors.Is(err, fs.ErrNotExist) {
							continue
						}
						return -1, "", nil, err
					}
					return i, modRel, fi, nil
				}
			}
		}

		// Direct lookup on the indexed winning layer, falling back to lower indexed layers if deleted on disk.
		for i := winIdx; i >= 0; i-- {
			layer := &layers[i]
			entry, ok := layer.entries[rest]
			if !ok {
				if layer.rlfs == nil {
					continue
				}
				if _, hasParent := layer.dirs[parent]; !hasParent {
					continue
				}
				modRel := joinModRel(layer.contribDir, rest)
				if _, err := layer.rlfs.Lstat(modRel); err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					return -1, "", nil, err
				}
				fi, err := statConfined(layer.modFS, layer.rlfs, modRel)
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						continue
					}
					return -1, "", nil, err
				}
				return i, modRel, fi, nil
			}
			fi, err := statConfined(layer.modFS, layer.rlfs, entry.modRel)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return -1, "", nil, err
			}
			return i, entry.modRel, fi, nil
		}
		return -1, "", nil, fs.ErrNotExist
	}

	// Fallback when one or more layers could not be pre-indexed.
	parent := parentRelPath(rest)
	for i := len(layers) - 1; i >= 0; i-- {
		layer := &layers[i]
		var modRel string
		if layer.indexed {
			if entry, ok := layer.entries[rest]; ok {
				modRel = entry.modRel
			} else if layer.rlfs == nil {
				continue
			} else if _, hasParent := layer.dirs[parent]; !hasParent {
				continue
			} else {
				modRel = joinModRel(layer.contribDir, rest)
			}
		} else {
			modRel = joinModRel(layer.contribDir, rest)
		}
		fi, err := statConfined(layer.modFS, layer.rlfs, modRel)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return -1, "", nil, err
		}
		return i, modRel, fi, nil
	}
	return -1, "", nil, fs.ErrNotExist
}

func (o *contentOverlayFS) rootEntries(snap *contentSnapshot) []fs.DirEntry {
	var out []fs.DirEntry
	for _, cat := range contentCategories {
		if cs := snap.byCategory[cat]; cs != nil && len(cs.layers) > 0 {
			out = append(out, fs.FileInfoToDirEntry(virtualDirInfo{name: cat}))
		}
	}
	return out
}

// mergeDirEntries merges directory entries across layers in load order (later layers win on name collisions).
func mergeDirEntries(layers []contentLayer, rest, displayPath string) ([]fs.DirEntry, error) {
	byName := make(map[string]fs.DirEntry)
	for _, layer := range layers {
		modRel := layer.contribDir
		if rest != "" {
			modRel = path.Join(layer.contribDir, rest)
		}
		if err := checkConfinedPath(layer.modFS, modRel); err != nil {
			return nil, err
		}
		fi, err := fs.Stat(layer.modFS, modRel)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if !fi.IsDir() {
			continue
		}
		entries, err := fs.ReadDir(layer.modFS, modRel)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			childRel := path.Join(modRel, entry.Name())
			if err := checkConfinedPath(layer.modFS, childRel); err != nil {
				return nil, fmt.Errorf("%s/%s: %w", displayPath, entry.Name(), err)
			}
			byName[entry.Name()] = entry
		}
	}
	out := make([]fs.DirEntry, 0, len(byName))
	for _, entry := range byName {
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b fs.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
	return out, nil
}

type virtualDirInfo struct {
	name    string
	modTime time.Time
}

func (d virtualDirInfo) Name() string       { return d.name }
func (d virtualDirInfo) Size() int64        { return 0 }
func (d virtualDirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (d virtualDirInfo) ModTime() time.Time { return d.modTime }
func (d virtualDirInfo) IsDir() bool        { return true }
func (d virtualDirInfo) Sys() any           { return nil }

type virtualDirFile struct {
	info    virtualDirInfo
	entries []fs.DirEntry
	offset  int
}

func (f *virtualDirFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *virtualDirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: f.info.name, Err: errors.New("is a directory")}
}
func (f *virtualDirFile) Close() error { return nil }

func (f *virtualDirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		if f.offset >= len(f.entries) {
			return nil, nil
		}
		out := slices.Clone(f.entries[f.offset:])
		f.offset = len(f.entries)
		return out, nil
	}
	if f.offset >= len(f.entries) {
		return nil, io.EOF
	}
	end := min(f.offset+n, len(f.entries))
	out := slices.Clone(f.entries[f.offset:end])
	f.offset = end
	return out, nil
}

// isAbsoluteLinkTarget reports whether target is an absolute POSIX or Windows path.
func isAbsoluteLinkTarget(target string) bool {
	if target == "" {
		return false
	}
	if strings.HasPrefix(target, "/") || strings.HasPrefix(target, "\\") {
		return true
	}
	if len(target) >= 2 && target[1] == ':' && ((target[0] >= 'a' && target[0] <= 'z') || (target[0] >= 'A' && target[0] <= 'Z')) {
		return true
	}
	return false
}

// statConfined checks symlink confinement for rel inside modFS and returns its FileInfo.
// When no path component is a symlink, it walks prefixes via zero-alloc slices of rel and
// returns the final Lstat result directly without a second Stat syscall.
func statConfined(modFS fs.FS, rlfs fs.ReadLinkFS, rel string) (fs.FileInfo, error) {
	if !fs.ValidPath(rel) {
		return nil, fmt.Errorf("%w: path %q escapes mod directory", ErrUnsafePath, rel)
	}
	if rlfs == nil || rel == "." {
		return fs.Stat(modFS, rel)
	}
	var fi fs.FileInfo
	var err error
	for i := 0; i < len(rel); {
		slash := strings.IndexByte(rel[i:], '/')
		var end int
		if slash < 0 {
			end = len(rel)
		} else {
			end = i + slash
		}
		fi, err = rlfs.Lstat(rel[:end])
		if err != nil {
			return nil, err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if err := checkConfinedPathSlow(rlfs, rel); err != nil {
				return nil, err
			}
			return fs.Stat(modFS, rel)
		}
		if slash < 0 {
			break
		}
		i = end + 1
	}
	return fi, nil
}

// checkConfinedPath verifies that rel inside modFS does not escape modFS through path syntax
// or symlinks (relative escaping symlinks, absolute symlinks, or symlink loops). If a path
// component does not exist, it returns nil so callers observe fs.ErrNotExist.
func checkConfinedPath(modFS fs.FS, rel string) error {
	if !fs.ValidPath(rel) {
		return fmt.Errorf("%w: path %q escapes mod directory", ErrUnsafePath, rel)
	}
	rlfs, ok := modFS.(fs.ReadLinkFS)
	if !ok || rel == "." {
		return nil
	}
	for i := 0; i < len(rel); {
		slash := strings.IndexByte(rel[i:], '/')
		var end int
		if slash < 0 {
			end = len(rel)
		} else {
			end = i + slash
		}
		fi, err := rlfs.Lstat(rel[:end])
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return checkConfinedPathSlow(rlfs, rel)
		}
		if slash < 0 {
			break
		}
		i = end + 1
	}
	return nil
}

func checkConfinedPathSlow(rlfs fs.ReadLinkFS, rel string) error {
	remaining := strings.Split(rel, "/")
	var resolved []string
	hops := 0
	for len(remaining) > 0 {
		seg := remaining[0]
		remaining = remaining[1:]
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(resolved) == 0 {
				return fmt.Errorf("%w: path %q escapes mod directory", ErrUnsafePath, rel)
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := strings.Join(append(resolved, seg), "/")
		fi, err := rlfs.Lstat(candidate)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return fmt.Errorf("%w: symlink loop at %q", ErrUnsafePath, candidate)
			}
			target, err := rlfs.ReadLink(candidate)
			if err != nil {
				return err
			}
			if isAbsoluteLinkTarget(target) {
				return fmt.Errorf("%w: symlink %q points outside mod directory (%q)", ErrUnsafePath, candidate, target)
			}
			targetSlash := strings.ReplaceAll(target, "\\", "/")
			targetParts := strings.Split(targetSlash, "/")
			next := make([]string, 0, len(targetParts)+len(remaining))
			next = append(next, targetParts...)
			next = append(next, remaining...)
			remaining = next
			continue
		}
		resolved = append(resolved, seg)
	}
	return nil
}

// checkNoEscapingSymlinksInDir verifies that dir inside modFS exists, is a directory, and
// contains no symlinks that escape modFS.
func checkNoEscapingSymlinksInDir(modFS fs.FS, dir string) error {
	cleaned := path.Clean(dir)
	if err := checkConfinedPath(modFS, cleaned); err != nil {
		return err
	}
	fi, err := fs.Stat(modFS, cleaned)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%q is not a directory", dir)
	}
	rlfs, ok := modFS.(fs.ReadLinkFS)
	if !ok {
		return nil
	}
	return walkSymlinks(modFS, rlfs, cleaned)
}

func walkSymlinks(modFS fs.FS, rlfs fs.ReadLinkFS, dir string) error {
	entries, err := fs.ReadDir(modFS, dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := path.Join(dir, entry.Name())
		linfo, err := rlfs.Lstat(child)
		if err != nil {
			return err
		}
		if linfo.Mode()&fs.ModeSymlink != 0 {
			if err := checkConfinedPath(modFS, child); err != nil {
				return err
			}
			continue
		}
		if linfo.IsDir() {
			if err := walkSymlinks(modFS, rlfs, child); err != nil {
				return err
			}
		}
	}
	return nil
}
