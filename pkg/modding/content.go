package modding

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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

// ContentConflict describes a content-override conflict between two or more mods
// contributing the same path (or the same YAML key or row inside an additively merged
// l10n or datatables file) in [Manager.ContentFS].
type ContentConflict struct {
	// Path is the ContentFS-relative path, such as "assets/sprites/hero.png",
	// "l10n/en.yaml", or "datatables/items.yaml".
	Path string
	// Category is the top-level content category ("assets", "datatables", "l10n", or "scenes").
	Category string
	// Key, when non-empty, names the colliding key or row inside an additively merged YAML
	// file (for example "strings.title", "plurals.coins", or "rows.sword"). Empty for whole-file overrides.
	Key string
	// Mods lists the IDs of the mods contributing the conflicting file or key/row, in load order.
	Mods []string
	// Winner is the ID of the highest-priority mod whose content wins in [Manager.ContentFS].
	Winner string
}

type contentOverlayInput struct {
	modID       string
	fsys        fs.FS
	contributes ModContributes
}

type mergedContentFile struct {
	name    string
	data    []byte
	modTime time.Time
}

func (f *mergedContentFile) info() virtualFileInfo {
	return virtualFileInfo{
		name:    f.name,
		size:    int64(len(f.data)),
		modTime: f.modTime,
	}
}

func (f *mergedContentFile) open() fs.File {
	return &mergedBytesFile{
		info:   f.info(),
		reader: bytes.NewReader(f.data),
	}
}

type contentLayer struct {
	modID      string
	modFS      fs.FS
	rlfs       fs.ReadLinkFS // non-nil when modFS implements fs.ReadLinkFS
	contribDir string        // cleaned relative directory inside modFS
	mergeMode  ContentMergeMode
	indexed    bool
	entries    map[string]indexedEntry // relative path under contribDir -> precomputed modRel & isDir
	dirs       map[string]struct{}     // relative dir paths under contribDir ("" for contribDir itself)
}

type categorySnapshot struct {
	layers       []contentLayer                // layers in load order (later mods win)
	winner       map[string]int                // relative path under category -> highest-priority indexed layer index
	providers    map[string][]int              // relative path under category -> indexed layer indices in load order
	merged       map[string]*mergedContentFile // relative path under category -> additively merged YAML content
	readLinkDirs map[string]struct{}           // union of indexed dirs across ReadLinkFS layers
	hasUnindexed bool
}

type contentSnapshot struct {
	byCategory map[string]*categorySnapshot
	conflicts  []ContentConflict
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
	activeDirs := map[string]struct{}{}
	if layer.rlfs != nil {
		resolved, err := resolveConfinedPath(layer.rlfs, layer.contribDir)
		if err != nil {
			return
		}
		activeDirs[resolved] = struct{}{}
	}
	if !walkIndexLayer(layer.modFS, layer.rlfs, layer.contribDir, "", layer.contribDir, 0, activeDirs, entries, dirs) {
		return
	}
	layer.entries = entries
	layer.dirs = dirs
	layer.indexed = true
}

func walkIndexLayer(modFS fs.FS, rlfs fs.ReadLinkFS, contribDir, dirRel, dirDisk string, depth int, activeDirs map[string]struct{}, entries map[string]indexedEntry, dirs map[string]struct{}) bool {
	if depth > maxSymlinkHops {
		return false
	}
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
				resolved, err := resolveConfinedPath(rlfs, childDisk)
				if err != nil {
					entries[childRel] = indexedEntry{modRel: childDisk}
					continue
				}
				fi, err := fs.Stat(modFS, childDisk)
				if err != nil {
					entries[childRel] = indexedEntry{modRel: childDisk}
					continue
				}
				if fi.IsDir() {
					if _, cyclic := activeDirs[resolved]; cyclic {
						// Fall back to live checks if a confined symlinked directory cycles back to an ancestor.
						return false
					}
					entries[childRel] = indexedEntry{modRel: childDisk, isDir: true}
					dirs[childRel] = struct{}{}
					activeDirs[resolved] = struct{}{}
					ok := walkIndexLayer(modFS, rlfs, contribDir, childRel, childDisk, depth+1, activeDirs, entries, dirs)
					delete(activeDirs, resolved)
					if !ok {
						return false
					}
					continue
				}
				entries[childRel] = indexedEntry{modRel: childDisk}
				continue
			}
			if linfo.IsDir() {
				resolved, err := resolveConfinedPath(rlfs, childDisk)
				if err != nil {
					return false
				}
				if _, cyclic := activeDirs[resolved]; cyclic {
					return false
				}
				entries[childRel] = indexedEntry{modRel: childDisk, isDir: true}
				dirs[childRel] = struct{}{}
				activeDirs[resolved] = struct{}{}
				ok := walkIndexLayer(modFS, rlfs, contribDir, childRel, childDisk, depth+1, activeDirs, entries, dirs)
				delete(activeDirs, resolved)
				if !ok {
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
			if !walkIndexLayer(modFS, rlfs, contribDir, childRel, childDisk, depth+1, activeDirs, entries, dirs) {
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
// When additive YAML merging is enabled (via [ManagerOptions.MergeYAML] or a mod's
// [ModContributes.L10nMerge] / [ModContributes.DataTablesMerge] set to [MergeAdditive]),
// overlapping YAML files under "l10n/" and "datatables/" merge their keys and rows in load
// order instead of clobbering the whole file.
//
// The returned FS reflects load, unload, reload, load-order, and discovery updates safely across
// goroutines. Paths are strictly confined to each mod's directory; path traversal and
// symlinks escaping a mod's directory are refused.
func (m *Manager) ContentFS() fs.FS {
	return &contentOverlayFS{mgr: m}
}

// ContentConflicts returns all content-override conflicts across currently loaded mods
// in [Manager.ContentFS], sorted by Path then Key. Disjoint additive merges under "l10n/"
// and "datatables/" are not reported; colliding keys/rows inside merged YAML files and
// whole-file overrides are reported with all contributing mods in load order and the winner.
func (m *Manager) ContentConflicts() []ContentConflict {
	snap := m.contentSnap.Load()
	if snap == nil || len(snap.conflicts) == 0 {
		return nil
	}
	out := make([]ContentConflict, len(snap.conflicts))
	for i, c := range snap.conflicts {
		c.Mods = slices.Clone(c.Mods)
		out[i] = c
	}
	return out
}

// ContentOwner reports the ID of the highest-priority currently loaded mod owning relPath
// in [Manager.ContentFS] (such as "assets/sprites/hero.png" or "l10n/en.yaml"). It returns
// ("", false) when relPath is invalid, missing, or a directory.
func (m *Manager) ContentOwner(relPath string) (string, bool) {
	if !validOverlayPath(relPath) || relPath == "." {
		return "", false
	}
	cat, rest, hasSlash := strings.Cut(relPath, "/")
	if !hasSlash {
		return "", false
	}
	snap := m.contentSnap.Load()
	if snap == nil {
		return "", false
	}
	catSnap := snap.byCategory[cat]
	if catSnap == nil || len(catSnap.layers) == 0 {
		return "", false
	}
	layerIdx, _, fi, err := resolveLayerEntry(catSnap, rest)
	if err != nil || fi.IsDir() {
		return "", false
	}
	return catSnap.layers[layerIdx].modID, true
}

func (m *Manager) refreshContentOverlay() {
	inputs := make([]contentOverlayInput, 0, len(m.order))
	for _, id := range m.order {
		mod := m.mods[id]
		if mod == nil || mod.state != StateLoaded || mod.fsys == nil {
			continue
		}
		inputs = append(inputs, contentOverlayInput{
			modID:       id,
			fsys:        mod.fsys,
			contributes: mod.manifest.Contributes,
		})
	}
	m.contentSnap.Store(buildContentSnapshot(inputs, m.opts.MergeYAML, m.opts.DataTableKeys))
}

func buildContentSnapshot(inputs []contentOverlayInput, defaultMergeYAML bool, dataTableKeys map[string]string) *contentSnapshot {
	byCat := make(map[string]*categorySnapshot)
	for _, in := range inputs {
		rlfs, _ := in.fsys.(fs.ReadLinkFS)
		c := in.contributes
		for _, item := range []struct {
			cat       string
			dir       string
			mergeMode ContentMergeMode
		}{
			{"assets", c.Assets, MergeReplace},
			{"datatables", c.DataTables, c.DataTablesMerge},
			{"l10n", c.L10n, c.L10nMerge},
			{"scenes", c.Scenes, MergeReplace},
		} {
			if item.dir == "" {
				continue
			}
			catSnap := byCat[item.cat]
			if catSnap == nil {
				catSnap = &categorySnapshot{
					winner:       make(map[string]int),
					providers:    make(map[string][]int),
					readLinkDirs: make(map[string]struct{}),
				}
				byCat[item.cat] = catSnap
			}
			layer := contentLayer{
				modID:      in.modID,
				modFS:      in.fsys,
				rlfs:       rlfs,
				contribDir: path.Clean(item.dir),
				mergeMode:  item.mergeMode,
			}
			indexContentLayer(&layer)
			layerIdx := len(catSnap.layers)
			if layer.indexed {
				for rel := range layer.entries {
					catSnap.winner[rel] = layerIdx
					catSnap.providers[rel] = append(catSnap.providers[rel], layerIdx)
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

	var conflicts []ContentConflict
	for _, cat := range contentCategories {
		catSnap := byCat[cat]
		if catSnap == nil {
			continue
		}
		for _, rel := range slices.Sorted(maps.Keys(catSnap.providers)) {
			provs := catSnap.providers[rel]
			if len(provs) <= 1 {
				continue
			}
			allDirs := true
			anyDir := false
			for _, idx := range provs {
				if catSnap.layers[idx].entries[rel].isDir {
					anyDir = true
				} else {
					allDirs = false
				}
			}
			if allDirs {
				// Directories merge automatically across layers.
				continue
			}
			fullPath := cat + "/" + rel
			if anyDir {
				mods := providerModIDs(catSnap.layers, provs)
				conflicts = append(conflicts, ContentConflict{
					Path:     fullPath,
					Category: cat,
					Mods:     mods,
					Winner:   mods[len(mods)-1],
				})
				continue
			}

			if (cat == "l10n" || cat == "datatables") && isYAMLPath(rel) {
				start := additiveMergeStart(catSnap.layers, provs, defaultMergeYAML)
				if start < len(provs)-1 {
					mergedFile, yamlConflicts, ok := tryMergeCategoryYAML(cat, rel, catSnap.layers, provs[start:], dataTableKeys)
					if ok {
						if catSnap.merged == nil {
							catSnap.merged = make(map[string]*mergedContentFile)
						}
						catSnap.merged[rel] = mergedFile
						// If an intermediate replace-mode layer clobbered earlier layers, record that whole-file override.
						if start > 0 {
							replacedMods := providerModIDs(catSnap.layers, provs[:start+1])
							conflicts = append(conflicts, ContentConflict{
								Path:     fullPath,
								Category: cat,
								Mods:     replacedMods,
								Winner:   replacedMods[len(replacedMods)-1],
							})
						}
						for _, yc := range yamlConflicts {
							conflicts = append(conflicts, ContentConflict{
								Path:     fullPath,
								Category: cat,
								Key:      yc.key,
								Mods:     yc.mods,
								Winner:   yc.winner,
							})
						}
						continue
					}
				}
			}

			mods := providerModIDs(catSnap.layers, provs)
			conflicts = append(conflicts, ContentConflict{
				Path:     fullPath,
				Category: cat,
				Mods:     mods,
				Winner:   mods[len(mods)-1],
			})
		}
	}

	slices.SortFunc(conflicts, func(a, b ContentConflict) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return &contentSnapshot{
		byCategory: byCat,
		conflicts:  conflicts,
	}
}

func providerModIDs(layers []contentLayer, provs []int) []string {
	mods := make([]string, len(provs))
	for i, idx := range provs {
		mods[i] = layers[idx].modID
	}
	return mods
}

func effectiveLayerMergeMode(mode ContentMergeMode, defaultMergeYAML bool) ContentMergeMode {
	if mode != "" {
		return mode
	}
	if defaultMergeYAML {
		return MergeAdditive
	}
	return MergeReplace
}

// additiveMergeStart returns the index inside provs of the base layer for an additive merge
// ending at provs[len(provs)-1]. When the top layer is replace mode, it returns len(provs)-1.
func additiveMergeStart(layers []contentLayer, provs []int, defaultMergeYAML bool) int {
	start := len(provs) - 1
	for start > 0 {
		if effectiveLayerMergeMode(layers[provs[start]].mergeMode, defaultMergeYAML) != MergeAdditive {
			break
		}
		start--
	}
	return start
}

func tryMergeCategoryYAML(cat, rel string, layers []contentLayer, provs []int, dataTableKeys map[string]string) (*mergedContentFile, []yamlConflict, bool) {
	named := make([]namedYAML, 0, len(provs))
	var latest time.Time
	for _, idx := range provs {
		layer := &layers[idx]
		entry := layer.entries[rel]
		fi, err := statConfined(layer.modFS, layer.rlfs, entry.modRel)
		if err != nil || fi.IsDir() {
			return nil, nil, false
		}
		data, err := fs.ReadFile(layer.modFS, entry.modRel)
		if err != nil {
			return nil, nil, false
		}
		if fi.ModTime().After(latest) {
			latest = fi.ModTime()
		}
		named = append(named, namedYAML{
			modID:   layer.modID,
			data:    data,
			modTime: fi.ModTime(),
		})
	}

	var (
		mergedData []byte
		conflicts  []yamlConflict
		err        error
	)
	switch cat {
	case "l10n":
		mergedData, conflicts, err = mergeL10nYAML(named)
	case "datatables":
		keyCol := ""
		if len(dataTableKeys) > 0 {
			keyCol = dataTableKeys[rel]
		}
		mergedData, conflicts, err = mergeDataTableYAML(named, keyCol)
	default:
		return nil, nil, false
	}
	if err != nil {
		return nil, nil, false
	}
	return &mergedContentFile{
		name:    path.Base(rel),
		data:    mergedData,
		modTime: latest,
	}, conflicts, true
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
		entries, err := mergeDirEntries(catSnap, layers, "", name)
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
		if merged := catSnap.merged[rest]; merged != nil {
			if winIdx, ok := catSnap.winner[rest]; ok && layerIdx == winIdx {
				return merged.open(), nil
			}
		}
		f, err := layers[layerIdx].modFS.Open(modRel)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return f, nil
	}
	// Highest-priority matching entry is a directory: merge all directory layers at rest.
	entries, err := mergeDirEntries(catSnap, layers[:layerIdx+1], rest, name)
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
	layerIdx, _, fi, err := resolveLayerEntry(catSnap, rest)
	if err != nil {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: err}
	}
	if !fi.IsDir() {
		if merged := catSnap.merged[rest]; merged != nil {
			if winIdx, ok := catSnap.winner[rest]; ok && layerIdx == winIdx {
				return merged.info(), nil
			}
		}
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
		entries, err := mergeDirEntries(catSnap, layers, "", name)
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
	entries, err := mergeDirEntries(catSnap, layers[:topDirIdx+1], rest, name)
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
func mergeDirEntries(catSnap *categorySnapshot, layers []contentLayer, rest, displayPath string) ([]fs.DirEntry, error) {
	byName := make(map[string]fs.DirEntry)
	ownerLayer := make(map[string]int)
	for layerIdx, layer := range layers {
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
			ownerLayer[entry.Name()] = layerIdx
		}
	}
	if len(catSnap.merged) > 0 {
		for name, entry := range byName {
			if entry.IsDir() {
				continue
			}
			childRel := name
			if rest != "" {
				childRel = rest + "/" + name
			}
			if merged := catSnap.merged[childRel]; merged != nil {
				if winIdx, ok := catSnap.winner[childRel]; ok && ownerLayer[name] == winIdx {
					byName[name] = fs.FileInfoToDirEntry(merged.info())
				}
			}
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

type virtualFileInfo struct {
	name    string
	size    int64
	modTime time.Time
}

func (f virtualFileInfo) Name() string       { return f.name }
func (f virtualFileInfo) Size() int64        { return f.size }
func (f virtualFileInfo) Mode() fs.FileMode  { return 0o444 }
func (f virtualFileInfo) ModTime() time.Time { return f.modTime }
func (f virtualFileInfo) IsDir() bool        { return false }
func (f virtualFileInfo) Sys() any           { return nil }

type mergedBytesFile struct {
	info   virtualFileInfo
	reader *bytes.Reader
}

func (f *mergedBytesFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *mergedBytesFile) Read(p []byte) (int, error) { return f.reader.Read(p) }
func (f *mergedBytesFile) ReadAt(p []byte, off int64) (int, error) {
	return f.reader.ReadAt(p, off)
}
func (f *mergedBytesFile) Seek(offset int64, whence int) (int64, error) {
	return f.reader.Seek(offset, whence)
}
func (f *mergedBytesFile) Close() error { return nil }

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
	_, err := resolveConfinedPath(rlfs, rel)
	return err
}

func resolveConfinedPath(rlfs fs.ReadLinkFS, rel string) (string, error) {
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
				return "", fmt.Errorf("%w: path %q escapes mod directory", ErrUnsafePath, rel)
			}
			resolved = resolved[:len(resolved)-1]
			continue
		}
		candidate := strings.Join(append(resolved, seg), "/")
		fi, err := rlfs.Lstat(candidate)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return strings.Join(append(resolved, append([]string{seg}, remaining...)...), "/"), nil
			}
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			hops++
			if hops > maxSymlinkHops {
				return "", fmt.Errorf("%w: symlink loop at %q", ErrUnsafePath, candidate)
			}
			target, err := rlfs.ReadLink(candidate)
			if err != nil {
				return "", err
			}
			if isAbsoluteLinkTarget(target) {
				return "", fmt.Errorf("%w: symlink %q points outside mod directory (%q)", ErrUnsafePath, candidate, target)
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
	if len(resolved) == 0 {
		return ".", nil
	}
	return strings.Join(resolved, "/"), nil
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
