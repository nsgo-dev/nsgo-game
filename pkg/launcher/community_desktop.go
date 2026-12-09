//go:build !js && !wasm

package launcher

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

func communityCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "nsgo-launcher", "awesome-nsgo-cache.json")
}

func readCommunityCache(cacheFile string) (CommunityCatalog, error) {
	raw, err := os.ReadFile(cacheFile)
	if err != nil {
		return CommunityCatalog{}, err
	}
	var cat CommunityCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return CommunityCatalog{}, err
	}
	if len(cat.Projects) == 0 {
		return CommunityCatalog{}, fmt.Errorf("empty cache")
	}
	return cat, nil
}

func writeCommunityCache(cacheFile string, cat CommunityCatalog) {
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return
	}
	tmp := cacheFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, cacheFile)
}

func fetchCommunityProjectsDesktop(cachedOnly bool) (CommunityCatalog, error) {
	cacheFile := communityCachePath()
	if cachedOnly {
		return readCommunityCache(cacheFile)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cat, err := fetchAwesomeNSGoCatalog(ctx, awesomeNSGoRawBase, awesomeNSGoAPIBase, awesomeNSGoSiteURL)
	if err != nil {
		// Fall back to stale disk cache if offline.
		if cached, cerr := readCommunityCache(cacheFile); cerr == nil && len(cached.Projects) > 0 {
			return cached, nil
		}
		return CommunityCatalog{}, err
	}
	writeCommunityCache(cacheFile, cat)
	return cat, nil
}

// fetchAwesomeNSGoCatalog fetches scores.json and every app entry from the yldm-tech/awesome-nsgo
// repository concurrently over HTTP/2 keep-alive without depending on rate-limited GitHub API calls.
func fetchAwesomeNSGoCatalog(ctx context.Context, rawBase, apiBase, siteBase string) (CommunityCatalog, error) {
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        24,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     30 * time.Second,
		},
	}
	getBytes := func(reqCtx context.Context, url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	}

	rawBase = strings.TrimRight(rawBase, "/")
	scoresRaw, err := getBytes(ctx, rawBase+"/scores.json")
	if err != nil {
		return CommunityCatalog{}, fmt.Errorf("fetch awesome-nsgo scores: %w", err)
	}
	var scores awesomeScoresFile
	if err := json.Unmarshal(scoresRaw, &scores); err != nil {
		return CommunityCatalog{}, fmt.Errorf("parse awesome-nsgo scores: %w", err)
	}

	slugSet := map[string]bool{}
	for key := range scores.Entries {
		if strings.HasPrefix(key, "app:") {
			slug := strings.TrimPrefix(key, "app:")
			if slug != "" {
				slugSet[slug] = true
			}
		}
	}

	// Best-effort listing from GitHub Contents API to pick up newly submitted apps not yet scored;
	// gracefully ignored if rate-limited or unreachable.
	if apiBase != "" {
		apiCtx, apiCancel := context.WithTimeout(ctx, 3*time.Second)
		if apiRaw, aerr := getBytes(apiCtx, apiBase); aerr == nil {
			var entries []struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(apiRaw, &entries) == nil {
				for _, e := range entries {
					if strings.HasSuffix(e.Name, ".json") {
						slug := strings.TrimSuffix(e.Name, ".json")
						if slug != "" {
							slugSet[slug] = true
						}
					}
				}
			}
		}
		apiCancel()
	}

	slugs := make([]string, 0, len(slugSet))
	for s := range slugSet {
		slugs = append(slugs, s)
	}
	slices.Sort(slugs)

	const workers = 12
	jobs := make(chan string, len(slugs))
	for _, s := range slugs {
		jobs <- s
	}
	close(jobs)

	var (
		mu       sync.Mutex
		projects = make([]CommunityProject, 0, len(slugs))
		wg       sync.WaitGroup
	)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for slug := range jobs {
				raw, ferr := getBytes(ctx, rawBase+"/apps/"+slug+".json")
				if ferr != nil {
					continue
				}
				var sc *awesomeScoreEntry
				if entry, ok := scores.Entries["app:"+slug]; ok {
					cp := entry
					sc = &cp
				}
				proj, perr := parseAwesomeAppJSON(raw, sc, siteBase)
				if perr != nil {
					continue
				}
				mu.Lock()
				projects = append(projects, proj)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(projects) == 0 {
		return CommunityCatalog{}, fmt.Errorf("no community projects parsed from awesome-nsgo")
	}

	return CommunityCatalog{
		Source:    "yldm-tech/awesome-nsgo",
		AsOf:      scores.AsOf,
		FetchedAt: time.Now().UTC(),
		Projects:  projects,
	}, nil
}

func normalizeAppLookupKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// discoverInstalledCommunityAppsDesktop scans standard macOS application directories
// (/Applications and ~/Applications) to recognize community apps already installed on disk.
func discoverInstalledCommunityAppsDesktop(projects []CommunityProject) map[string]string {
	if runtime.GOOS != "darwin" || len(projects) == 0 {
		return nil
	}
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return discoverInstalledAppsInDirs(projects, dirs)
}

func discoverInstalledAppsInDirs(projects []CommunityProject, dirs []string) map[string]string {
	byNorm := make(map[string]string, 64)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(strings.ToLower(name), ".app") {
				continue
			}
			base := name[:len(name)-4]
			if norm := normalizeAppLookupKey(base); norm != "" {
				if _, exists := byNorm[norm]; !exists {
					byNorm[norm] = filepath.Join(dir, name)
				}
			}
		}
	}
	if len(byNorm) == 0 {
		return nil
	}
	found := make(map[string]string)
	for _, p := range projects {
		if !slices.Contains(p.Platforms, "mac") {
			continue
		}
		for _, cand := range []string{p.Name, p.Slug} {
			if norm := normalizeAppLookupKey(cand); norm != "" {
				if appPath, ok := byNorm[norm]; ok {
					found[p.Slug] = appPath
					break
				}
			}
		}
	}
	return found
}

type githubReleaseJSON struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Assets      []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
		ContentType        string `json:"content_type"`
	} `json:"assets"`
}

func fetchCommunityReleaseDesktop(repo string) (CommunityRelease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return fetchGitHubRelease(ctx, "https://api.github.com", repo, runtime.GOOS, runtime.GOARCH)
}

var (
	ghTokenOnce   sync.Once
	ghTokenCached string
)

func githubAuthToken() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	ghTokenOnce.Do(func() {
		ghBin := findGoToolBinary("gh")
		if ghBin == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, ghBin, "auth", "token").Output(); err == nil {
			ghTokenCached = strings.TrimSpace(string(out))
		}
	})
	return ghTokenCached
}

func fetchGitHubRelease(ctx context.Context, apiBase, repo, goos, goarch string) (CommunityRelease, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" || !strings.Contains(repo, "/") {
		return CommunityRelease{Repo: repo, NotFound: true, CheckedAt: time.Now().UTC()}, nil
	}
	base := strings.TrimRight(apiBase, "/")
	client := &http.Client{Timeout: 12 * time.Second}
	doGet := func(u string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
		req.Header.Set("Accept", "application/vnd.github+json")
		if tok := githubAuthToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return body, resp.StatusCode, rerr
	}

	buildRelease := func(parsed githubReleaseJSON) CommunityRelease {
		assets := make([]CommunityReleaseAsset, 0, len(parsed.Assets))
		for _, a := range parsed.Assets {
			if isIgnorableReleaseAsset(a.Name) || strings.TrimSpace(a.BrowserDownloadURL) == "" {
				continue
			}
			plat, arch := classifyReleaseAsset(a.Name)
			assets = append(assets, CommunityReleaseAsset{
				Name:        a.Name,
				Size:        a.Size,
				DownloadURL: a.BrowserDownloadURL,
				ContentType: a.ContentType,
				Platform:    plat,
				Arch:        arch,
			})
		}
		rel := CommunityRelease{
			Repo:        repo,
			Tag:         parsed.TagName,
			HTMLURL:     parsed.HTMLURL,
			PublishedAt: parsed.PublishedAt,
			Assets:      assets,
			CheckedAt:   time.Now().UTC(),
		}
		if host, ok := selectPCReleaseAsset(assets, goos, goarch); ok {
			rel.HostAsset = &host
		}
		return rel
	}

	var latestRel CommunityRelease
	hasLatest := false
	raw, code, err := doGet(base + "/repos/" + repo + "/releases/latest")
	if err != nil {
		return CommunityRelease{}, err
	}
	if code == http.StatusOK {
		var parsed githubReleaseJSON
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return CommunityRelease{}, err
		}
		latestRel = buildRelease(parsed)
		hasLatest = true
		if latestRel.HostAsset != nil {
			return latestRel, nil
		}
	} else if code != http.StatusNotFound {
		return CommunityRelease{}, fmt.Errorf("GitHub releases HTTP %d for %s", code, repo)
	}

	// Fall back to recent releases when /releases/latest is 404 (prerelease-only) or has no
	// desktop asset for this OS/arch (e.g. a tag-only or mobile-only release like Kando's v0.78.x).
	listRaw, listCode, listErr := doGet(base + "/repos/" + repo + "/releases?per_page=15")
	if listErr != nil {
		if hasLatest {
			return latestRel, nil
		}
		return CommunityRelease{}, listErr
	}
	if listCode == http.StatusNotFound {
		return CommunityRelease{Repo: repo, NotFound: true, CheckedAt: time.Now().UTC()}, nil
	}
	if listCode != http.StatusOK {
		if hasLatest {
			return latestRel, nil
		}
		return CommunityRelease{}, fmt.Errorf("GitHub releases HTTP %d for %s", listCode, repo)
	}
	var list []githubReleaseJSON
	if err := json.Unmarshal(listRaw, &list); err != nil {
		if hasLatest {
			return latestRel, nil
		}
		return CommunityRelease{}, err
	}
	if len(list) == 0 {
		if hasLatest {
			return latestRel, nil
		}
		return CommunityRelease{Repo: repo, NotFound: true, CheckedAt: time.Now().UTC()}, nil
	}
	for _, cand := range list {
		rel := buildRelease(cand)
		if rel.HostAsset != nil {
			return rel, nil
		}
	}
	if hasLatest {
		return latestRel, nil
	}
	return buildRelease(list[0]), nil
}

func writeInstalledLibraryManifest(gamesDir string, m installedLibraryManifest) error {
	m.Version = 1
	metaDir := filepath.Join(gamesDir, ".nsgo-library")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return err
	}
	raw, err := yaml.Marshal(&m)
	if err != nil {
		return err
	}
	dst := filepath.Join(metaDir, m.Slug+".yaml")
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func downloadCommunityProjectDesktop(
	project CommunityProject,
	release CommunityRelease,
	gamesDir string,
	onProgress func(CommunityDownloadProgress),
	logf func(LogLevel, string),
) (CommunityInstallResult, error) {
	if release.HostAsset == nil || strings.TrimSpace(release.HostAsset.DownloadURL) == "" {
		return CommunityInstallResult{}, fmt.Errorf("no downloadable %s asset found for %s", hostPlatformDisplayName(), project.Name)
	}
	asset := *release.HostAsset
	root := expandHome(strings.TrimSpace(gamesDir))
	if root == "" {
		root = expandHome("~/Games/NSGo")
	}
	dlDir := filepath.Join(root, ".downloads")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return CommunityInstallResult{}, fmt.Errorf("create downloads dir: %w", err)
	}
	safeName := filepath.Base(asset.Name)
	if safeName == "" || safeName == "." || safeName == ".." {
		safeName = project.Slug + "-release"
	}
	partPath := filepath.Join(dlDir, safeName+".part")
	finalDownload := filepath.Join(dlDir, safeName)

	if logf != nil {
		logf(LogInfo, fmt.Sprintf("下载 %s (%s)", safeName, formatByteSize(asset.Size)))
	}
	if onProgress != nil {
		onProgress(CommunityDownloadProgress{
			Slug:      project.Slug,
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
		return CommunityInstallResult{}, err
	}
	req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
	client := &http.Client{Timeout: 0} // context controls total timeout
	resp, err := client.Do(req)
	if err != nil {
		return CommunityInstallResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return CommunityInstallResult{}, fmt.Errorf("download HTTP %d for %s", resp.StatusCode, safeName)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = asset.Size
	}

	outFile, err := os.Create(partPath)
	if err != nil {
		return CommunityInstallResult{}, err
	}
	const maxDownloadBytes = 2 << 30 // 2 GiB safety cap
	buf := make([]byte, 64*1024)
	var written int64
	lastPct := -1
	lastReport := time.Now()
	limited := io.LimitReader(resp.Body, maxDownloadBytes)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if _, werr := outFile.Write(buf[:n]); werr != nil {
				_ = outFile.Close()
				_ = os.Remove(partPath)
				return CommunityInstallResult{}, werr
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
				onProgress(CommunityDownloadProgress{
					Slug:       project.Slug,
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
			return CommunityInstallResult{}, rerr
		}
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(partPath)
		return CommunityInstallResult{}, err
	}
	if err := os.Rename(partPath, finalDownload); err != nil {
		_ = os.Remove(partPath)
		return CommunityInstallResult{}, err
	}

	if onProgress != nil {
		onProgress(CommunityDownloadProgress{
			Slug:       project.Slug,
			AssetName:  safeName,
			Downloaded: written,
			Total:      written,
			Percent:    99,
			Stage:      "installing",
		})
	}
	if logf != nil {
		logf(LogInfo, fmt.Sprintf("正在安装 %s 到 %s...", safeName, shortenHome(root)))
	}

	installedPath, err := installDownloadedPCArtifact(finalDownload, root, project.Slug, runtime.GOOS)
	if err != nil {
		return CommunityInstallResult{}, err
	}

	manifest := installedLibraryManifest{
		Version:     1,
		Slug:        project.Slug,
		Title:       project.Name,
		Description: pickAwesomeText(project.Summary, LanguageZH),
		Developer:   "@" + project.Author,
		Repo:        project.Repo,
		VersionTag:  release.Tag,
		Path:        shortenHome(installedPath),
		Platforms:   hostPlatformDisplayName(),
		CoverURL:    project.ScreenshotURL,
		WebURL:      project.URL,
	}
	if err := writeInstalledLibraryManifest(root, manifest); err != nil {
		return CommunityInstallResult{}, fmt.Errorf("write library metadata: %w", err)
	}

	return CommunityInstallResult{
		Slug:          project.Slug,
		Version:       release.Tag,
		InstalledPath: installedPath,
		AssetName:     safeName,
		Size:          written,
	}, nil
}

func installDownloadedPCArtifact(artifactPath, gamesDir, slug, goos string) (string, error) {
	low := strings.ToLower(artifactPath)
	switch {
	case goos == "darwin" && strings.HasSuffix(low, ".dmg"):
		appPath, err := installMacOSDMG(artifactPath, gamesDir)
		if err != nil {
			return "", err
		}
		_ = os.Remove(artifactPath)
		return appPath, nil
	case strings.HasSuffix(low, ".zip"):
		return installExtractedArchive(artifactPath, gamesDir, slug, goos, extractZipSafe)
	case strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz"):
		return installExtractedArchive(artifactPath, gamesDir, slug, goos, extractTarGzSafe)
	case goos == "linux" && strings.HasSuffix(low, ".appimage"):
		destDir := filepath.Join(gamesDir, slug)
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return "", err
		}
		dst := filepath.Join(destDir, filepath.Base(artifactPath))
		_ = os.Remove(dst)
		if err := os.Rename(artifactPath, dst); err != nil {
			return "", err
		}
		_ = os.Chmod(dst, 0o755)
		return dst, nil
	default:
		for _, unsupported := range []string{".tar", ".tar.xz", ".tar.bz2", ".txz", ".tbz2", ".7z", ".rar", ".pkg", ".deb", ".rpm"} {
			if strings.HasSuffix(low, unsupported) {
				_ = os.Remove(artifactPath)
				return "", fmt.Errorf("unsupported package format %s for direct installation", filepath.Base(artifactPath))
			}
		}
		destDir := filepath.Join(gamesDir, slug)
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return "", err
		}
		dst := filepath.Join(destDir, filepath.Base(artifactPath))
		_ = os.Remove(dst)
		if err := os.Rename(artifactPath, dst); err != nil {
			return "", err
		}
		if goos != "windows" {
			_ = os.Chmod(dst, 0o755)
		}
		return dst, nil
	}
}

func installExtractedArchive(artifactPath, gamesDir, slug, goos string, extract func(src, dst string) error) (string, error) {
	destDir := filepath.Join(gamesDir, slug)
	if err := os.RemoveAll(destDir); err != nil {
		return "", err
	}
	if err := extract(artifactPath, destDir); err != nil {
		_ = os.RemoveAll(destDir)
		return "", err
	}
	_ = os.Remove(artifactPath)
	if goos == "darwin" {
		if appPath := findFirstAppBundle(destDir); appPath != "" {
			finalApp := filepath.Join(gamesDir, filepath.Base(appPath))
			_ = os.RemoveAll(finalApp)
			if err := os.Rename(appPath, finalApp); err == nil {
				_ = os.RemoveAll(destDir)
				return finalApp, nil
			}
			return appPath, nil
		}
	}
	if exe := findFirstExecutable(destDir, goos); exe != "" {
		if goos != "windows" {
			_ = os.Chmod(exe, 0o755)
		}
		return exe, nil
	}
	_ = os.RemoveAll(destDir)
	return "", fmt.Errorf("no runnable application or executable found inside %s", filepath.Base(artifactPath))
}

func installMacOSDMG(dmgPath, gamesDir string) (string, error) {
	cmd := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-plist", dmgPath)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("mount dmg %s: %w", filepath.Base(dmgPath), err)
	}
	mountPoint := parseHdiutilMountPoint(out)
	if mountPoint == "" {
		return "", fmt.Errorf("failed to locate mount point for %s", filepath.Base(dmgPath))
	}
	defer func() {
		_ = exec.Command("hdiutil", "detach", "-quiet", mountPoint).Run()
	}()

	srcApp := findFirstAppBundle(mountPoint)
	if srcApp == "" {
		return "", fmt.Errorf("no .app bundle found inside %s", filepath.Base(dmgPath))
	}
	appName := filepath.Base(srcApp)
	dstApp := filepath.Join(gamesDir, appName)
	stageApp := dstApp + ".installing"
	_ = os.RemoveAll(stageApp)
	if cpOut, cpErr := exec.Command("cp", "-R", srcApp, stageApp).CombinedOutput(); cpErr != nil {
		_ = os.RemoveAll(stageApp)
		return "", fmt.Errorf("copy %s: %v (%s)", appName, cpErr, strings.TrimSpace(string(cpOut)))
	}
	_ = os.RemoveAll(dstApp)
	if err := os.Rename(stageApp, dstApp); err != nil {
		_ = os.RemoveAll(stageApp)
		return "", err
	}
	return dstApp, nil
}

// parseHdiutilMountPoint extracts the mounted volume directory from `hdiutil attach -plist` XML output.
func parseHdiutilMountPoint(plistXML []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(plistXML))
	expectString := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "key":
			var key string
			if err := dec.DecodeElement(&key, &se); err == nil && key == "mount-point" {
				expectString = true
			}
		case "string":
			if expectString {
				var val string
				if err := dec.DecodeElement(&val, &se); err == nil && strings.TrimSpace(val) != "" {
					return strings.TrimSpace(val)
				}
				expectString = false
			}
		default:
			if expectString {
				expectString = false
			}
		}
	}
}

func findFirstAppBundle(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".app") {
			return filepath.Join(dir, e.Name())
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			if sub := findFirstAppBundle(filepath.Join(dir, e.Name())); sub != "" {
				return sub
			}
		}
	}
	return ""
}

func findFirstExecutable(dir, goos string) string {
	var found, fallback string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		low := strings.ToLower(name)
		if goos == "windows" {
			if strings.HasSuffix(low, ".exe") {
				found = p
				return filepath.SkipAll
			}
			return nil
		}
		// Skip obvious docs/text files on Unix even if archive marked them +x.
		for _, skipExt := range []string{".md", ".txt", ".json", ".yaml", ".yml", ".license", ".html", ".css", ".js", ".png", ".jpg", ".svg", ".ico"} {
			if strings.HasSuffix(low, skipExt) {
				return nil
			}
		}
		if low == "license" || low == "readme" || low == "notice" || low == "copying" {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			return nil
		}
		if looksLikeNativeBinary(p, goos) {
			found = p
			return filepath.SkipAll
		}
		if fallback == "" {
			fallback = p
		}
		return nil
	})
	if found != "" {
		return found
	}
	return fallback
}

func looksLikeNativeBinary(path, goos string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	switch goos {
	case "darwin":
		// Mach-O 32/64 (big/little endian) or Universal fat binary.
		return hdr == [4]byte{0xcf, 0xfa, 0xed, 0xfe} ||
			hdr == [4]byte{0xfe, 0xed, 0xfa, 0xcf} ||
			hdr == [4]byte{0xce, 0xfa, 0xed, 0xfe} ||
			hdr == [4]byte{0xfe, 0xed, 0xfa, 0xce} ||
			hdr == [4]byte{0xca, 0xfe, 0xba, 0xbe}
	case "linux":
		return hdr == [4]byte{0x7f, 'E', 'L', 'F'}
	default:
		return false
	}
}

func extractTarGzSafe(tarGzPath, destDir string) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip %s: %w", filepath.Base(tarGzPath), err)
	}
	defer gz.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar %s: %w", filepath.Base(tarGzPath), err)
		}
		name := strings.TrimPrefix(filepath.Clean(hdr.Name), "./")
		if name == "" || name == "." {
			continue
		}
		target := filepath.Join(destDir, name)
		cleanTarget := filepath.Clean(target)
		if !strings.HasPrefix(cleanTarget+string(os.PathSeparator), cleanDest) && cleanTarget != filepath.Clean(destDir) {
			return fmt.Errorf("unsafe tar entry path %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(cleanTarget, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, io.LimitReader(tr, 1<<30))
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			// Allow relative symlinks only if they stay inside destDir (needed by macOS .app frameworks).
			linkTarget := hdr.Linkname
			if filepath.IsAbs(linkTarget) {
				continue
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(cleanTarget), linkTarget))
			if !strings.HasPrefix(resolved+string(os.PathSeparator), cleanDest) && resolved != filepath.Clean(destDir) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
				return err
			}
			_ = os.Remove(cleanTarget)
			if err := os.Symlink(linkTarget, cleanTarget); err != nil {
				return err
			}
		}
	}
	return nil
}

func extractZipSafe(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	for _, f := range zr.File {
		target := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			return fmt.Errorf("unsafe zip entry path %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode())
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 1<<30))
		closeErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
