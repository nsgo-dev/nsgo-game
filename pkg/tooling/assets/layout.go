package assets

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/assets/remote"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// SubpackagesDir is the directory inside a built mini-program or mini-game
// package where delivery subpackages are staged so they never collide with
// platform files or NSGo's own nsgo-app module subpackage.
const SubpackagesDir = "subpackages"

// MeasureDir scans resourcesDir and groups regular files into named asset
// groups by top-level subdirectory (for example resources/level1/map.tmx
// belongs to group "level1" with path "level1/map.tmx"). Regular files
// directly inside resourcesDir are returned in looseMain so they stay in the
// main package. Dotfiles, dot-directories, and symlinks are ignored. If
// resourcesDir does not exist, MeasureDir returns nil, nil, nil.
func MeasureDir(resourcesDir string) (groups []Group, looseMain []File, err error) {
	st, err := os.Stat(resourcesDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() {
		return nil, nil, fmt.Errorf("assets: %s is not a directory", resourcesDir)
	}

	byGroup := map[string][]File{}
	err = filepath.WalkDir(resourcesDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == resourcesDir {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		relOS, err := filepath.Rel(resourcesDir, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relOS)
		first, rest, hasSlash := strings.Cut(rel, "/")
		f := File{Path: rel, Bytes: info.Size()}
		if !hasSlash || rest == "" {
			looseMain = append(looseMain, f)
			return nil
		}
		byGroup[first] = append(byGroup[first], f)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	sortFiles(looseMain)
	groupNames := make([]string, 0, len(byGroup))
	for name := range byGroup {
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	groups = make([]Group, 0, len(groupNames))
	for _, name := range groupNames {
		files := byGroup[name]
		sortFiles(files)
		groups = append(groups, Group{Name: name, Files: files})
	}
	return groups, looseMain, nil
}

// FilterResources keeps the MeasureDir groups and loose files that preset ships, with the same rules game release applies before it lays out the preset's delivery packages and checks their caps: a file stays when its project-relative path (resources/ followed by File.Path) passes project.MatchAssetFilter with preset.Include and preset.Exclude and is not listed in pruned. pruned holds project-relative paths left out of the release, such as the unreferenced assets game release -prune-unused removes; pass nil when nothing is pruned. Groups left without files are dropped and group order is kept. The inputs are never modified; when the preset has no filter and nothing is pruned they are returned as they are.
func FilterResources(groups []Group, loose []File, preset project.Preset, pruned []string) ([]Group, []File) {
	if len(preset.Include) == 0 && len(preset.Exclude) == 0 && len(pruned) == 0 {
		return groups, loose
	}
	prunedSet := make(map[string]bool, len(pruned))
	for _, p := range pruned {
		prunedSet[p] = true
	}
	allow := func(f File) bool {
		rel := "resources/" + f.Path
		return !prunedSet[rel] && project.MatchAssetFilter(preset.Include, preset.Exclude, rel)
	}
	var keptLoose []File
	for _, f := range loose {
		if allow(f) {
			keptLoose = append(keptLoose, f)
		}
	}
	var keptGroups []Group
	for _, g := range groups {
		var keptFiles []File
		for _, f := range g.Files {
			if allow(f) {
				keptFiles = append(keptFiles, f)
			}
		}
		if len(keptFiles) > 0 {
			keptGroups = append(keptGroups, Group{Name: g.Name, Files: keptFiles})
		}
	}
	return keptGroups, keptLoose
}

// ApplyLayout rearranges the built package directory pkgDir for target
// according to planned:
//
//   - On the mini game targets (NSGoLaysOutSubpackages(target)), nsgo build
//     has already laid the subpackages out from nsgo.yaml's
//     minigame.subpackages, so they are left where NSGo put them.
//   - On other targets that support subpackages (SupportsSubpackages(target)), each
//     subpackage's files are moved from <pkgDir>/resources/<path> to
//     <pkgDir>/subpackages/<name>/resources/<path>, minimal entry files are
//     ensured when absent, and <pkgDir>/game.json or <pkgDir>/app.json is
//     updated with deterministic subPackages declarations.
//   - On every target, files in planned.Remote are removed from
//     <pkgDir>/resources/<path>; when remoteOutDir is non-empty and remote
//     files exist, they are written under remoteOutDir with content-hashed
//     names and a canonical remote.yaml manifest.
//   - Finally, ApplyLayout measures the resulting on-disk package sizes (main
//     package plus every subpackage directory, excluding remote files) and
//     evaluates delivery.Caps, returning *CapExceededError with the largest
//     files per package when a cap is exceeded.
func ApplyLayout(pkgDir, target string, delivery *project.AssetDelivery, planned Report, remoteOutDir, remoteBase string) (Report, error) {
	resourcesDir := filepath.Join(pkgDir, "resources")
	supportsSub := SupportsSubpackages(target)

	// 1. Stage remote files out of the built package.
	var remoteEntries []remote.Entry
	var remoteFiles []File
	var remoteBytes int64
	if len(planned.Remote) > 0 {
		seenHashed := map[string]string{}
		for _, rf := range planned.Remote {
			src := filepath.Join(resourcesDir, filepath.FromSlash(rf.Path))
			data, err := os.ReadFile(src)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return Report{}, fmt.Errorf("assets: read remote file %s: %w", rf.Path, err)
			}
			sum := sha256.Sum256(data)
			digest := hex.EncodeToString(sum[:])
			if remoteOutDir != "" {
				hashed := remote.HashedPath(rf.Path, digest)
				if prev, dup := seenHashed[hashed]; dup {
					return Report{}, fmt.Errorf("assets: remote files %q and %q collide at %q", prev, rf.Path, hashed)
				}
				seenHashed[hashed] = rf.Path
				dest := filepath.Join(remoteOutDir, filepath.FromSlash(hashed))
				if err := writeFileAtomic(dest, data); err != nil {
					return Report{}, fmt.Errorf("assets: write remote file %s: %w", hashed, err)
				}
				remoteEntries = append(remoteEntries, remote.Entry{
					URI:    "asset:" + rf.Path,
					Path:   hashed,
					Size:   int64(len(data)),
					SHA256: digest,
				})
			}
			if err := os.Remove(src); err != nil {
				return Report{}, fmt.Errorf("assets: remove remote asset %s from package: %w", rf.Path, err)
			}
			pruneEmptyDirs(filepath.Dir(src), resourcesDir)
			remoteFiles = append(remoteFiles, File{Path: rf.Path, Bytes: int64(len(data))})
			remoteBytes += int64(len(data))
		}
		if remoteOutDir != "" && len(remoteEntries) > 0 {
			manifestBytes, err := remote.EncodeManifest(&remote.Manifest{
				Version: remote.ManifestVersion,
				Base:    remoteBase,
				Files:   remoteEntries,
			})
			if err != nil {
				return Report{}, fmt.Errorf("assets: encode remote manifest: %w", err)
			}
			if err := writeFileAtomic(filepath.Join(remoteOutDir, remote.ManifestFile), manifestBytes); err != nil {
				return Report{}, fmt.Errorf("assets: write remote manifest: %w", err)
			}
		}
	}
	sortFiles(remoteFiles)

	// 2. Move subpackage files and write platform subpackage declarations.
	var declaredSubpackages []string
	if supportsSub && !NSGoLaysOutSubpackages(target) && len(planned.Subpackages) > 0 {
		for _, sub := range planned.Subpackages {
			subRoot := filepath.Join(pkgDir, SubpackagesDir, sub.Name)
			moved := false
			for _, f := range sub.Files {
				src := filepath.Join(resourcesDir, filepath.FromSlash(f.Path))
				data, err := os.ReadFile(src)
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				if err != nil {
					return Report{}, fmt.Errorf("assets: read subpackage asset %s: %w", f.Path, err)
				}
				dest := filepath.Join(subRoot, "resources", filepath.FromSlash(f.Path))
				if err := writeFileAtomic(dest, data); err != nil {
					return Report{}, fmt.Errorf("assets: write subpackage asset %s: %w", f.Path, err)
				}
				if err := os.Remove(src); err != nil {
					return Report{}, fmt.Errorf("assets: remove moved asset %s: %w", f.Path, err)
				}
				pruneEmptyDirs(filepath.Dir(src), resourcesDir)
				moved = true
			}
			if moved {
				declaredSubpackages = append(declaredSubpackages, sub.Name)
			}
		}
		sort.Strings(declaredSubpackages)
		if len(declaredSubpackages) > 0 {
			if err := writePlatformSubpackageDeclarations(pkgDir, target, declaredSubpackages); err != nil {
				return Report{}, err
			}
		}
	}

	// 3. Measure actual laid-out package bytes on disk and check caps.
	measured, err := measureBuiltPackage(pkgDir, target, supportsSub)
	if err != nil {
		return Report{}, err
	}
	measured.Platform = target
	measured.Collapsed = !supportsSub
	measured.Remote = remoteFiles
	measured.RemoteBytes = remoteBytes
	return evaluateCaps(measured, delivery)
}

func writePlatformSubpackageDeclarations(pkgDir, target string, names []string) error {
	gameJSONPath := filepath.Join(pkgDir, "game.json")
	if data, err := os.ReadFile(gameJSONPath); err == nil {
		for _, name := range names {
			entry := filepath.Join(pkgDir, SubpackagesDir, name, "game.js")
			if _, statErr := os.Stat(entry); errors.Is(statErr, fs.ErrNotExist) {
				if err := writeFileAtomic(entry, []byte("module.exports = {}\n")); err != nil {
					return err
				}
			}
		}
		return updateManifestSubpackages(gameJSONPath, data, names, false)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	appJSONPath := filepath.Join(pkgDir, "app.json")
	if data, err := os.ReadFile(appJSONPath); err == nil {
		markup, style := miniProgramPageExts(target)
		for _, name := range names {
			subDir := filepath.Join(pkgDir, SubpackagesDir, name)
			stubs := map[string]string{
				"index.js":        "Page({})\n",
				"index.json":      "{}\n",
				"index." + markup: "<view />\n",
				"index." + style:  "",
			}
			for fname, body := range stubs {
				p := filepath.Join(subDir, fname)
				if _, statErr := os.Stat(p); errors.Is(statErr, fs.ErrNotExist) {
					if err := writeFileAtomic(p, []byte(body)); err != nil {
						return err
					}
				}
			}
		}
		return updateManifestSubpackages(appJSONPath, data, names, true)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func miniProgramPageExts(target string) (markup, style string) {
	switch target {
	case "miniprogram_qq":
		return "qml", "qss"
	case "miniprogram_alipay":
		return "axml", "acss"
	case "miniprogram_douyin":
		return "ttml", "ttss"
	default:
		return "wxml", "wxss"
	}
}

func updateManifestSubpackages(manifestPath string, raw []byte, names []string, includePages bool) error {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("assets: parse %s: %w", filepath.Base(manifestPath), err)
	}
	if doc == nil {
		doc = map[string]any{}
	}

	key := "subPackages"
	if _, ok := doc["subpackages"]; ok {
		if _, hasCamel := doc["subPackages"]; !hasCamel {
			key = "subpackages"
		}
	}

	var existing []any
	if cur, ok := doc[key]; ok {
		if list, ok := cur.([]any); ok {
			existing = list
		}
	}

	byName := map[string]map[string]any{}
	var order []string
	for _, item := range existing {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["name"].(string)
		if id == "" {
			id, _ = m["root"].(string)
		}
		if id == "" {
			continue
		}
		if _, dup := byName[id]; !dup {
			order = append(order, id)
		}
		byName[id] = m
	}

	for _, name := range names {
		root := path.Join(SubpackagesDir, name)
		wantRoot := root
		if !includePages {
			wantRoot = root + "/"
		}
		if prev, dup := byName[name]; dup {
			if prevRoot, _ := prev["root"].(string); prevRoot != "" && strings.TrimSuffix(prevRoot, "/") != root {
				return fmt.Errorf("assets: subpackage %q conflicts with existing %s entry at root %q", name, filepath.Base(manifestPath), prevRoot)
			}
		} else {
			order = append(order, name)
		}
		entry := map[string]any{
			"name": name,
			"root": wantRoot,
		}
		if includePages {
			entry["pages"] = []string{"index"}
		}
		byName[name] = entry
	}

	// Preserve non-delivery entries first (such as nsgo-app), then delivery subpackages in sorted order.
	var nonDelivery []string
	for _, id := range order {
		if !slices.Contains(names, id) {
			nonDelivery = append(nonDelivery, id)
		}
	}
	merged := make([]any, 0, len(nonDelivery)+len(names))
	for _, id := range nonDelivery {
		merged = append(merged, byName[id])
	}
	for _, name := range names {
		merged = append(merged, byName[name])
	}
	doc[key] = merged

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("assets: encode %s: %w", filepath.Base(manifestPath), err)
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(manifestPath, encoded)
}

func measureBuiltPackage(pkgDir, target string, supportsSub bool) (Report, error) {
	var out Report
	out.Main.Name = "main"

	subRoots := map[string]string{} // relDirPrefix (e.g. "nsgo-app/" or "subpackages/chapter1/") -> package name
	if supportsSub {
		if st, err := os.Stat(filepath.Join(pkgDir, "nsgo-app")); err == nil && st.IsDir() {
			subRoots["nsgo-app/"] = "nsgo-app"
		}
		if entries, err := os.ReadDir(filepath.Join(pkgDir, SubpackagesDir)); err == nil {
			for _, ent := range entries {
				if ent.IsDir() && !strings.HasPrefix(ent.Name(), ".") {
					subRoots[SubpackagesDir+"/"+ent.Name()+"/"] = ent.Name()
				}
			}
		}
	}

	pkgs := map[string]*Package{"main": {Name: "main"}}
	ensurePkg := func(name string) *Package {
		p := pkgs[name]
		if p == nil {
			p = &Package{Name: name}
			pkgs[name] = p
		}
		return p
	}

	err := filepath.WalkDir(pkgDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == pkgDir || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		relOS, err := filepath.Rel(pkgDir, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relOS)
		pkgName := "main"
		filePath := rel
		for prefix, name := range subRoots {
			if strings.HasPrefix(rel, prefix) {
				pkgName = name
				filePath = strings.TrimPrefix(rel, prefix)
				break
			}
		}
		pkg := ensurePkg(pkgName)
		pkg.Files = append(pkg.Files, File{Path: filePath, Bytes: info.Size()})
		return nil
	})
	if err != nil {
		return Report{}, err
	}

	for _, pkg := range pkgs {
		sortFiles(pkg.Files)
		for _, f := range pkg.Files {
			pkg.Bytes += max(f.Bytes, 0)
		}
	}
	out.Main = *pkgs["main"]
	for _, name := range sortedPackageNames(pkgs) {
		if name == "main" {
			continue
		}
		out.Subpackages = append(out.Subpackages, *pkgs[name])
	}
	out.TotalBytes = out.Main.Bytes
	for _, p := range out.Subpackages {
		out.TotalBytes += p.Bytes
	}
	return out, nil
}

func writeFileAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".nsgo-delivery-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func pruneEmptyDirs(dir, stopAt string) {
	cleanStop := filepath.Clean(stopAt)
	for {
		cleanDir := filepath.Clean(dir)
		parent := filepath.Dir(cleanDir)
		if cleanDir == cleanStop || cleanDir == "." || cleanDir == string(filepath.Separator) || parent == cleanDir {
			return
		}
		entries, err := os.ReadDir(cleanDir)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cleanDir); err != nil {
			return
		}
		dir = parent
	}
}
