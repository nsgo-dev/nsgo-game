//go:build !js && !wasm

package launcher

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	// The cache is a copy of third-party catalog data, so it gets the same slug check as a fresh fetch.
	cat.Projects = slices.DeleteFunc(cat.Projects, func(p CommunityProject) bool { return !validCommunitySlug(p.Slug) })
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

// fetchAwesomeNSGoCatalog fetches scores.json and every app entry from the yldm-tech/awesome-nsgo repository concurrently over HTTP/2 keep-alive without depending on rate-limited GitHub API calls.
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

	// Best-effort listing from GitHub Contents API to pick up newly submitted apps not yet scored; gracefully ignored if rate-limited or unreachable.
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

// discoverInstalledCommunityAppsDesktop scans standard macOS application directories (/Applications and ~/Applications) to recognize community apps already installed on disk.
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
			for _, a := range parsed.Assets {
				if strings.EqualFold(a.Name, host.Name+".sha256") && strings.TrimSpace(a.BrowserDownloadURL) != "" {
					host.SHA256URL = a.BrowserDownloadURL
					break
				}
			}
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

	// Fall back to recent releases when /releases/latest is 404 (prerelease-only) or has no desktop asset for this OS/arch (e.g. a tag-only or mobile-only release like Kando's v0.78.x).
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

// maxCommunityDownloadBytes caps one community release download; a larger asset is refused rather than truncated.
const maxCommunityDownloadBytes int64 = 2 << 30

// fetchReleaseSHA256 downloads a release's "<name>.sha256" sidecar and returns the lowercase hex digest it lists. The sidecar is either the bare digest or sha256sum output ("<digest>  <name>").
func fetchReleaseSHA256(ctx context.Context, client *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "NSGo-Launcher/0.1")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return "", fmt.Errorf("empty checksum file")
	}
	digest := strings.ToLower(fields[0])
	if b, err := hex.DecodeString(digest); err != nil || len(b) != sha256.Size {
		return "", fmt.Errorf("malformed sha256 %q", fields[0])
	}
	return digest, nil
}

func writeInstalledLibraryManifest(gamesDir string, m installedLibraryManifest) error {
	if !validCommunitySlug(m.Slug) {
		return fmt.Errorf("invalid library slug %q", m.Slug)
	}
	m.Version = libraryManifestVersion
	metaDir := filepath.Join(gamesDir, ".nsgo-library")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		return err
	}
	raw, err := marshalInstalledLibraryManifest(m)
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
	lang Language,
	onProgress func(CommunityDownloadProgress),
	logf func(LogLevel, string),
) (CommunityInstallResult, error) {
	if release.HostAsset == nil || strings.TrimSpace(release.HostAsset.DownloadURL) == "" {
		return CommunityInstallResult{}, fmt.Errorf("no downloadable %s asset found for %s", hostPlatformDisplayName(), project.Name)
	}
	if !validCommunitySlug(project.Slug) {
		return CommunityInstallResult{}, fmt.Errorf("invalid community project slug %q", project.Slug)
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
	failPart := func(err error) (CommunityInstallResult, error) {
		_ = outFile.Close()
		_ = os.Remove(partPath)
		return CommunityInstallResult{}, err
	}
	buf := make([]byte, 64*1024)
	var written int64
	lastPct := -1
	lastReport := time.Now()
	hasher := sha256.New()
	// Read one byte past the cap so an oversized body fails instead of ending in a silent EOF at the limit.
	limited := io.LimitReader(resp.Body, maxCommunityDownloadBytes+1)
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if written+int64(n) > maxCommunityDownloadBytes {
				return failPart(fmt.Errorf("%s is larger than the %s download limit", safeName, formatByteSize(maxCommunityDownloadBytes)))
			}
			if _, werr := outFile.Write(buf[:n]); werr != nil {
				return failPart(werr)
			}
			_, _ = hasher.Write(buf[:n])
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
			return failPart(rerr)
		}
	}
	// A body whose length differs from what the server or the release announced is truncated or substituted; never install it.
	if want := resp.ContentLength; want > 0 && written != want {
		return failPart(fmt.Errorf("incomplete download of %s: got %d of %d bytes", safeName, written, want))
	}
	if resp.ContentLength <= 0 && asset.Size > 0 && written != asset.Size {
		return failPart(fmt.Errorf("incomplete download of %s: got %d of %d bytes", safeName, written, asset.Size))
	}
	if asset.SHA256URL != "" {
		want, err := fetchReleaseSHA256(ctx, client, asset.SHA256URL)
		if err != nil {
			return failPart(fmt.Errorf("fetch checksum for %s: %w", safeName, err))
		}
		if got := hex.EncodeToString(hasher.Sum(nil)); got != want {
			return failPart(fmt.Errorf("checksum mismatch for %s: got sha256 %s, release lists %s", safeName, got, want))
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
		Version:     libraryManifestVersion,
		Slug:        project.Slug,
		Title:       project.Name,
		Description: project.localizedSummary(lang),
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
	// slug becomes a directory under gamesDir that is removed before extraction, so it must be one plain path component.
	if !validCommunitySlug(slug) {
		_ = os.Remove(artifactPath)
		return "", fmt.Errorf("invalid community project slug %q", slug)
	}
	low := strings.ToLower(artifactPath)
	if isInstallerReleaseAsset(filepath.Base(artifactPath)) {
		_ = os.Remove(artifactPath)
		return "", fmt.Errorf("%s is an installer, not a game the launcher can run directly", filepath.Base(artifactPath))
	}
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

// archiveEntryName turns an archive entry name into a cleaned path relative to the extraction root, or reports that the entry must be refused because it is absolute or climbs out of the root.
func archiveEntryName(raw string) (name string, skip bool, err error) {
	name = filepath.Clean(filepath.FromSlash(raw))
	if name == "." {
		return "", true, nil
	}
	if !filepath.IsLocal(name) {
		return "", false, fmt.Errorf("unsafe archive entry path %q", raw)
	}
	return name, false, nil
}

// extractArchiveSymlink creates a relative symlink from an archive inside root. Links that are absolute or whose target lexically leaves the root are skipped, as before; the root itself refuses any later write that would follow a link out of the tree, which the lexical check alone cannot see when earlier links change where a path really lands.
func extractArchiveSymlink(root *os.Root, name, linkTarget string) error {
	if linkTarget == "" || filepath.IsAbs(linkTarget) {
		return nil
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(name), filepath.FromSlash(linkTarget)))
	if resolved != "." && !filepath.IsLocal(resolved) {
		return nil
	}
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	_ = root.Remove(name)
	return root.Symlink(linkTarget, name)
}

// extractArchiveFile writes one regular archive entry through root, which refuses to follow a symlink that points outside the extraction directory.
func extractArchiveFile(root *os.Root, name string, mode os.FileMode, src io.Reader) error {
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	out, err := root.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, io.LimitReader(src, 1<<30))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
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
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar %s: %w", filepath.Base(tarGzPath), err)
		}
		name, skip, err := archiveEntryName(hdr.Name)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			if err := extractArchiveFile(root, name, mode, tr); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// Relative symlinks that stay inside destDir are kept: macOS .app frameworks need them.
			if err := extractArchiveSymlink(root, name, hdr.Linkname); err != nil {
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
	root, err := os.OpenRoot(destDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range zr.File {
		name, skip, err := archiveEntryName(f.Name)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		switch {
		case f.FileInfo().IsDir():
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case f.Mode()&os.ModeSymlink != 0:
			// A zip stores a symlink's target as the entry's content; zipped macOS .app bundles rely on these links (Versions/Current, the framework binary links).
			rc, err := f.Open()
			if err != nil {
				return err
			}
			target, rerr := io.ReadAll(io.LimitReader(rc, 4096))
			_ = rc.Close()
			if rerr != nil {
				return rerr
			}
			if err := extractArchiveSymlink(root, name, string(target)); err != nil {
				return err
			}
		default:
			rc, err := f.Open()
			if err != nil {
				return err
			}
			mode := f.Mode().Perm()
			if mode == 0 {
				mode = 0o644
			}
			err = extractArchiveFile(root, name, mode, rc)
			_ = rc.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}
