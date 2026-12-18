//go:build !js && !wasm

package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

func editorsInstallRoot(engineDir string) string {
	root := expandHome(strings.TrimSpace(engineDir))
	if root == "" {
		root = expandHome("~/NSGo/engines")
	}
	return filepath.Join(root, "editors")
}

func editorReleasesCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nsgo-launcher", "editor-releases-cache.json")
}

// readMacOSBundleInfo parses CFBundleShortVersionString and CFBundleExecutable from Info.plist.
func readMacOSBundleInfo(appPath string) (version, executable string) {
	raw, err := os.ReadFile(filepath.Join(appPath, "Contents", "Info.plist"))
	if err != nil {
		return "", ""
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var currentKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "key":
			var k string
			if dec.DecodeElement(&k, &se) == nil {
				currentKey = k
			}
		case "string":
			var val string
			if dec.DecodeElement(&val, &se) == nil {
				switch currentKey {
				case "CFBundleShortVersionString":
					version = strings.TrimSpace(val)
				case "CFBundleExecutable":
					executable = strings.TrimSpace(val)
				}
			}
			currentKey = ""
		default:
			currentKey = ""
		}
	}
	return version, executable
}

func inspectMacOSEditorBundle(appPath, id, source, fallbackVersion string) (EditorInstall, bool) {
	info, err := os.Stat(appPath)
	if err != nil || !info.IsDir() {
		return EditorInstall{}, false
	}
	ver, execName := readMacOSBundleInfo(appPath)
	if execName == "" {
		execName = "NSGo Game Editor"
	}
	execPath := filepath.Join(appPath, "Contents", "MacOS", execName)
	if _, err := os.Stat(execPath); err != nil {
		// Try any regular executable inside Contents/MacOS.
		execPath = findFirstExecutable(filepath.Join(appPath, "Contents", "MacOS"), "darwin")
		if execPath == "" {
			return EditorInstall{}, false
		}
	}
	if ver == "" {
		ver = fallbackVersion
	}
	if ver != "" && !strings.HasPrefix(ver, "v") {
		ver = "v" + ver
	}
	return EditorInstall{
		ID:         id,
		Version:    ver,
		Source:     source,
		Path:       shortenHome(appPath),
		Executable: execPath,
		SizeBytes:  dirSizeBytes(appPath),
	}, true
}

func discoverEditorsDesktop(engineDir, gameBin string) []EditorInstall {
	var found []EditorInstall
	seenPath := map[string]bool{}

	// 1. Scan launcher-managed versioned editors: <engineDir>/editors/<tag>/
	managedRoot := editorsInstallRoot(engineDir)
	if entries, err := os.ReadDir(managedRoot); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			tag := ent.Name()
			verDir := filepath.Join(managedRoot, tag)
			if runtime.GOOS == "darwin" {
				if appPath := findFirstAppBundle(verDir); appPath != "" {
					clean := filepath.Clean(appPath)
					if !seenPath[clean] {
						if ed, ok := inspectMacOSEditorBundle(clean, "managed:"+tag, "managed", tag); ok {
							seenPath[clean] = true
							found = append(found, ed)
						}
					}
					continue
				}
			}
			if exe := findFirstExecutable(verDir, runtime.GOOS); exe != "" {
				clean := filepath.Clean(exe)
				if !seenPath[clean] {
					seenPath[clean] = true
					ver := tag
					if !strings.HasPrefix(ver, "v") {
						ver = "v" + ver
					}
					found = append(found, EditorInstall{
						ID:         "managed:" + tag,
						Version:    ver,
						Source:     "managed",
						Path:       shortenHome(verDir),
						Executable: clean,
						SizeBytes:  dirSizeBytes(verDir),
					})
				}
			}
		}
	}

	// 2. Scan standard OS application directories on macOS (/Applications and ~/Applications).
	if runtime.GOOS == "darwin" {
		sysCandidates := []string{"/Applications/NSGo Game Editor.app"}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			sysCandidates = append(sysCandidates, filepath.Join(home, "Applications", "NSGo Game Editor.app"))
		}
		for _, cand := range sysCandidates {
			clean := filepath.Clean(cand)
			if seenPath[clean] {
				continue
			}
			if ed, ok := inspectMacOSEditorBundle(clean, "system:"+clean, "system", ""); ok {
				seenPath[clean] = true
				found = append(found, ed)
			}
		}
	}

	// Sort managed & system editors newest semver first.
	sort.SliceStable(found, func(i, j int) bool {
		vi, vj := canonicalSemver(found[i].Version), canonicalSemver(found[j].Version)
		if vi != "" && vj != "" {
			if cmp := semver.Compare(vi, vj); cmp != 0 {
				return cmp > 0
			}
		}
		if found[i].Source != found[j].Source {
			return found[i].Source == "managed"
		}
		return found[i].Version > found[j].Version
	})

	// 3. Always include the launcher's built-in embedded editor.
	builtinPath := "NSGo Launcher"
	if gameBin != "" {
		builtinPath = shortenHome(gameBin)
	}
	found = append(found, EditorInstall{
		ID:         "builtin",
		Version:    "builtin",
		Source:     "builtin",
		Path:       builtinPath,
		Executable: gameBin,
	})
	return found
}

func fetchEditorReleasesDesktop() ([]EditorRelease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rels, err := fetchEditorReleasesFromAPI(ctx, "https://api.github.com", runtime.GOOS, runtime.GOARCH)
	cacheFile := editorReleasesCachePath()
	if err != nil {
		if raw, rerr := os.ReadFile(cacheFile); rerr == nil {
			var cached []EditorRelease
			if json.Unmarshal(raw, &cached) == nil && len(cached) > 0 {
				return cached, nil
			}
		}
		return nil, err
	}
	if len(rels) > 0 {
		if raw, merr := json.MarshalIndent(rels, "", "  "); merr == nil {
			_ = os.MkdirAll(filepath.Dir(cacheFile), 0o755)
			_ = os.WriteFile(cacheFile, raw, 0o644)
		}
	}
	return rels, nil
}

func fetchEditorReleasesFromAPI(ctx context.Context, apiBase, goos, goarch string) ([]EditorRelease, error) {
	base := strings.TrimRight(apiBase, "/")
	u := base + "/repos/nsgo-dev/nsgo-game/releases?per_page=15"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := githubAuthToken(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases HTTP %d for nsgo-dev/nsgo-game", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var list []githubReleaseJSON
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	out := make([]EditorRelease, 0, len(list))
	for _, item := range list {
		var editorAssets []CommunityReleaseAsset
		for _, a := range item.Assets {
			low := strings.ToLower(a.Name)
			if !strings.HasPrefix(low, "nsgo-game-editor-") || isIgnorableReleaseAsset(a.Name) || strings.TrimSpace(a.BrowserDownloadURL) == "" {
				continue
			}
			plat, arch := classifyReleaseAsset(a.Name)
			editorAssets = append(editorAssets, CommunityReleaseAsset{
				Name:        a.Name,
				Size:        a.Size,
				DownloadURL: a.BrowserDownloadURL,
				ContentType: a.ContentType,
				Platform:    plat,
				Arch:        arch,
			})
		}
		if len(editorAssets) == 0 {
			continue
		}
		er := EditorRelease{
			Tag:         item.TagName,
			Version:     strings.TrimPrefix(item.TagName, "v"),
			PublishedAt: item.PublishedAt,
			HTMLURL:     item.HTMLURL,
		}
		if host, ok := selectPCReleaseAsset(editorAssets, goos, goarch); ok {
			er.Asset = &host
		}
		out = append(out, er)
	}
	return out, nil
}

func installEditorReleaseDesktop(
	rel EditorRelease,
	engineDir string,
	onProgress func(EditorDownloadProgress),
	logf func(LogLevel, string),
) (EditorInstall, error) {
	if rel.Asset == nil || strings.TrimSpace(rel.Asset.DownloadURL) == "" {
		return EditorInstall{}, fmt.Errorf("no downloadable editor package for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	tag := strings.TrimSpace(rel.Tag)
	if tag == "" {
		tag = "v" + strings.TrimPrefix(rel.Version, "v")
	}
	asset := *rel.Asset
	verDir := filepath.Join(editorsInstallRoot(engineDir), tag)
	dlDir := filepath.Join(editorsInstallRoot(engineDir), ".downloads")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return EditorInstall{}, fmt.Errorf("create editor download dir: %w", err)
	}
	safeName := filepath.Base(asset.Name)
	partPath := filepath.Join(dlDir, safeName+".part")
	finalDownload := filepath.Join(dlDir, safeName)

	if onProgress != nil {
		onProgress(EditorDownloadProgress{
			Tag:       tag,
			AssetName: safeName,
			Total:     asset.Size,
			Percent:   0,
			Stage:     "downloading",
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.DownloadURL, nil)
	if err != nil {
		return EditorInstall{}, err
	}
	req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
	client := &http.Client{Timeout: 0}
	resp, err := client.Do(req)
	if err != nil {
		return EditorInstall{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return EditorInstall{}, fmt.Errorf("download HTTP %d for %s", resp.StatusCode, safeName)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = asset.Size
	}

	outFile, err := os.Create(partPath)
	if err != nil {
		return EditorInstall{}, err
	}
	const maxEditorBytes = 2 << 30
	buf := make([]byte, 64*1024)
	var written int64
	lastPct := -1
	lastReport := time.Now()
	limited := io.LimitReader(resp.Body, maxEditorBytes)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if _, werr := outFile.Write(buf[:n]); werr != nil {
				_ = outFile.Close()
				_ = os.Remove(partPath)
				return EditorInstall{}, werr
			}
			written += int64(n)
			pct := 0
			if total > 0 {
				pct = int(written * 100 / total)
				if pct > 99 {
					pct = 99
				}
			}
			now := time.Now()
			if onProgress != nil && (lastPct < 0 || (pct != lastPct && (now.Sub(lastReport) >= 150*time.Millisecond || pct >= 99)) || now.Sub(lastReport) >= 300*time.Millisecond) {
				lastPct = pct
				lastReport = now
				onProgress(EditorDownloadProgress{
					Tag:        tag,
					AssetName:  safeName,
					Downloaded: written,
					Total:      total,
					Percent:    pct,
					Stage:      "downloading",
				})
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = outFile.Close()
			_ = os.Remove(partPath)
			return EditorInstall{}, rerr
		}
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(partPath)
		return EditorInstall{}, err
	}
	if err := os.Rename(partPath, finalDownload); err != nil {
		_ = os.Remove(partPath)
		return EditorInstall{}, err
	}

	if onProgress != nil {
		onProgress(EditorDownloadProgress{
			Tag:        tag,
			AssetName:  safeName,
			Downloaded: written,
			Total:      written,
			Percent:    99,
			Stage:      "installing",
		})
	}
	if logf != nil {
		logf(LogInfo, fmt.Sprintf("正在安装 %s 到 %s...", safeName, shortenHome(verDir)))
	}

	if err := os.RemoveAll(verDir); err != nil {
		return EditorInstall{}, err
	}
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		return EditorInstall{}, err
	}
	installedPath, err := installDownloadedPCArtifact(finalDownload, verDir, "editor", runtime.GOOS)
	if err != nil {
		_ = os.RemoveAll(verDir)
		return EditorInstall{}, err
	}

	if runtime.GOOS == "darwin" && strings.HasSuffix(strings.ToLower(installedPath), ".app") {
		if ed, ok := inspectMacOSEditorBundle(installedPath, "managed:"+tag, "managed", tag); ok {
			return ed, nil
		}
	}
	return EditorInstall{
		ID:         "managed:" + tag,
		Version:    tag,
		Source:     "managed",
		Path:       shortenHome(verDir),
		Executable: installedPath,
		SizeBytes:  dirSizeBytes(verDir),
	}, nil
}

func removeEditorDesktop(ed EditorInstall, engineDir string) error {
	if ed.Source != "managed" {
		return fmt.Errorf("cannot remove non-managed editor %q", ed.ID)
	}
	tag := strings.TrimPrefix(ed.ID, "managed:")
	if tag == "" || strings.Contains(tag, "/") || strings.Contains(tag, "..") {
		return fmt.Errorf("invalid managed editor tag %q", tag)
	}
	root := filepath.Clean(editorsInstallRoot(engineDir))
	target := filepath.Clean(filepath.Join(root, tag))
	if !strings.HasPrefix(target, root+string(filepath.Separator)) {
		return fmt.Errorf("refusing to delete directory outside editors root: %s", target)
	}
	return os.RemoveAll(target)
}

func launchEditorExecutableDesktop(pm *processManager, id, execPath, projectDir string, logf func(LogLevel, string), onExit func(error)) error {
	bin := expandHome(strings.TrimSpace(execPath))
	if bin == "" {
		return fmt.Errorf("editor executable path is empty")
	}
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("editor binary not found (%s): %w", shortenHome(bin), err)
	}
	var args []string
	// If execPath is the Launcher itself (not a standalone NSGo Game Editor binary), pass the "editor" subcommand first.
	isStandaloneEditor := strings.Contains(strings.ToLower(filepath.Base(bin)), "editor")
	if !isStandaloneEditor {
		args = append(args, "editor")
	}
	var workDir string
	if strings.TrimSpace(projectDir) != "" {
		dir := expandHome(projectDir)
		if _, err := os.Stat(dir); err != nil {
			return fmt.Errorf("project directory not found (%s): %w", projectDir, err)
		}
		args = append(args, dir)
		workDir = dir
	}
	cmd := exec.Command(bin, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	return pm.Start("editor:"+id, cmd, logf, onExit)
}
