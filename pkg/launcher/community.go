package launcher

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

const (
	awesomeNSGoSiteURL   = "https://awesomensgo.dev"
	awesomeNSGoSubmitURL = "https://awesomensgo.dev/submit"
	awesomeNSGoRepoURL   = "https://github.com/yldm-tech/awesome-nsgo"
	awesomeNSGoRawBase   = "https://raw.githubusercontent.com/yldm-tech/awesome-nsgo/main/packages/catalog/data"
	awesomeNSGoAPIBase   = "https://api.github.com/repos/yldm-tech/awesome-nsgo/contents/packages/catalog/data/apps"
)

// CommunityProject represents one community NSGo application or game curated by awesome-nsgo.
type CommunityProject struct {
	Slug          string            `json:"slug"`
	Name          string            `json:"name"`
	Author        string            `json:"author"`
	Kind          string            `json:"kind"`      // "go" or "tsx"
	Group         string            `json:"group"`     // "game", "dev", "agents", "ai", "system", "notes", "media", "network", "devices", "chat", "other"
	Platforms     []string          `json:"platforms"` // "mac", "win", "linux", "ios", "android", "web", "miniprogram"
	URL           string            `json:"url"`
	Repo          string            `json:"repo,omitempty"`
	Summary       map[string]string `json:"summary"`
	Description   map[string]string `json:"description"`
	IconURL       string            `json:"iconURL,omitempty"`
	ScreenshotURL string            `json:"screenshotURL,omitempty"`
	Added         string            `json:"added,omitempty"`
	Stars         int               `json:"stars,omitempty"`
	Likes         int               `json:"likes,omitempty"`
	License       string            `json:"license,omitempty"`
	Released      string            `json:"released,omitempty"`
	ActiveWeeks   int               `json:"activeWeeks,omitempty"`
}

// CommunityCatalog is a snapshot of community projects loaded from awesome-nsgo.
type CommunityCatalog struct {
	Source    string             `json:"source"`
	AsOf      string             `json:"asOf,omitempty"`
	FetchedAt time.Time          `json:"fetchedAt,omitempty"`
	Projects  []CommunityProject `json:"projects"`
}

// CommunityReleaseAsset describes one downloadable desktop binary attached to a GitHub Release.
type CommunityReleaseAsset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"downloadURL"`
	ContentType string `json:"contentType,omitempty"`
	Platform    string `json:"platform,omitempty"` // "mac", "win", "linux"
	Arch        string `json:"arch,omitempty"`     // "arm64", "amd64", "universal"
	// SHA256URL is the download URL of the release's "<name>.sha256" sidecar, when the release publishes one; the downloader then refuses a file whose digest does not match.
	SHA256URL string `json:"sha256URL,omitempty"`
}

// CommunityRelease summarizes the latest GitHub Release of a community project.
type CommunityRelease struct {
	Repo        string                  `json:"repo"`
	Tag         string                  `json:"tag,omitempty"`
	HTMLURL     string                  `json:"htmlURL,omitempty"`
	PublishedAt string                  `json:"publishedAt,omitempty"`
	Assets      []CommunityReleaseAsset `json:"assets,omitempty"`
	HostAsset   *CommunityReleaseAsset  `json:"hostAsset,omitempty"`
	NotFound    bool                    `json:"notFound,omitempty"`
	CheckedAt   time.Time               `json:"checkedAt,omitempty"`
	Error       string                  `json:"error,omitempty"`
}

// CommunityDownloadProgress reports byte-level download or install progress for a community binary.
type CommunityDownloadProgress struct {
	Slug       string
	AssetName  string
	Downloaded int64
	Total      int64
	Percent    int
	Stage      string // "resolving", "downloading", "installing"
}

// CommunityInstallResult describes a downloaded and locally installed community PC release.
type CommunityInstallResult struct {
	Slug          string
	Version       string
	InstalledPath string
	AssetName     string
	Size          int64
}

// CommunityState summarizes the current community showcase filters, loading status, and items.
type CommunityState struct {
	Projects        []CommunityProject
	AllCount        int
	GroupCounts     map[string]int
	PlatformCounts  map[string]int
	Group           string // "all" or awesome-nsgo group (App mode)
	Platform        string // "all" or platform code (App & Game mode)
	NativeOnly      bool   // true to show only native desktop apps/games for host OS
	Kind            string // "all", "go", "tsx"
	Sort            string // "stars", "newest", "name"
	Query           string
	SelectedSlug    string
	Selected        CommunityProject
	HasSelected     bool
	Loading         bool
	Loaded          bool
	Error           string
	AsOf            string
	Source          string
	CloningSlug     string
	HostPlatform    string
	Releases        map[string]CommunityRelease
	DownloadingSlug string
	DownloadPercent int
	DownloadStage   string
	DownloadBytes   int64
	DownloadTotal   int64
	InstalledBySlug map[string]LibraryGame
	SystemApps      map[string]string // slug -> OS-installed app path (e.g. /Applications/Kando.app)
}

type awesomeScoresFile struct {
	AsOf    string                       `json:"asOf"`
	Entries map[string]awesomeScoreEntry `json:"entries"`
}

type awesomeScoreEntry struct {
	Stars       int    `json:"stars"`
	Likes       int    `json:"likes"`
	License     string `json:"license"`
	Released    string `json:"released"`
	Repo        string `json:"repo"`
	ActiveWeeks int    `json:"activeWeeks"`
}

type awesomeAppFile struct {
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	Author      string            `json:"author"`
	Kind        string            `json:"kind"`
	Group       string            `json:"group"`
	Category    string            `json:"category"`
	Platforms   []string          `json:"platforms"`
	URL         string            `json:"url"`
	Repo        string            `json:"repo"`
	Summary     map[string]string `json:"summary"`
	Description map[string]string `json:"description"`
	Screenshot  string            `json:"screenshot"`
	Icon        *struct {
		File   string `json:"file"`
		AILogo string `json:"ailogo"`
	} `json:"icon"`
	Added string `json:"added"`
}

func parseAwesomeAppJSON(raw []byte, score *awesomeScoreEntry, siteBase string) (CommunityProject, error) {
	var doc awesomeAppFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return CommunityProject{}, err
	}
	if doc.Slug == "" || doc.Name == "" {
		return CommunityProject{}, fmt.Errorf("missing slug or name")
	}
	if !validCommunitySlug(doc.Slug) {
		return CommunityProject{}, fmt.Errorf("invalid slug %q", doc.Slug)
	}
	grp := strings.TrimSpace(doc.Group)
	if grp == "" {
		switch doc.Category {
		case "GameApplication":
			grp = "game"
		case "DeveloperApplication":
			grp = "dev"
		case "MultimediaApplication", "DesignApplication":
			grp = "media"
		case "CommunicationApplication":
			grp = "chat"
		case "UtilitiesApplication", "SecurityApplication":
			grp = "system"
		default:
			grp = "other"
		}
	}
	base := strings.TrimRight(siteBase, "/")
	if base == "" {
		base = awesomeNSGoSiteURL
	}
	p := CommunityProject{
		Slug:        doc.Slug,
		Name:        doc.Name,
		Author:      doc.Author,
		Kind:        doc.Kind,
		Group:       grp,
		Platforms:   doc.Platforms,
		URL:         doc.URL,
		Repo:        doc.Repo,
		Summary:     doc.Summary,
		Description: doc.Description,
		Added:       doc.Added,
	}
	if doc.Screenshot != "" {
		p.ScreenshotURL = base + "/shots/" + doc.Screenshot
	}
	if doc.Icon != nil && doc.Icon.File != "" {
		p.IconURL = base + "/icons/" + doc.Icon.File
	}
	if score != nil {
		p.Stars = score.Stars
		p.Likes = score.Likes
		p.License = score.License
		p.Released = score.Released
		p.ActiveWeeks = score.ActiveWeeks
		if p.Repo == "" && score.Repo != "" {
			p.Repo = score.Repo
		}
	}
	return p, nil
}

// validCommunitySlug reports whether slug is safe to use as a single path component: the launcher joins it onto gamesDir, the library metadata directory and the clone directory, and removes the joined directory before extracting a release. The catalog is third-party data, so a slug must start with a lowercase letter or digit and contain only lowercase letters, digits, '.', '_' and '-', which rules out "", ".", ".." and any separator.
func validCommunitySlug(slug string) bool {
	if slug == "" || len(slug) > 128 {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// localizedText picks the best localized copy from an awesome-nsgo multilingual text map.
func (p CommunityProject) localizedSummary(lang Language) string {
	return pickAwesomeText(p.Summary, lang)
}

func (p CommunityProject) localizedDescription(lang Language) string {
	if s := pickAwesomeText(p.Description, lang); s != "" {
		return s
	}
	return pickAwesomeText(p.Summary, lang)
}

func pickAwesomeText(m map[string]string, lang Language) string {
	if len(m) == 0 {
		return ""
	}
	order := []string{"zh-CN", "en", "zh-TW", "ja", "ko"}
	switch lang {
	case LanguageEN:
		order = []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	case LanguageZHTW:
		order = []string{"zh-TW", "zh-CN", "en", "ja", "ko"}
	case LanguageJA:
		order = []string{"ja", "en", "zh-CN", "zh-TW", "ko"}
	}
	for _, k := range order {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	for _, v := range m {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func communityGroupLabel(group string, zh bool) string {
	switch group {
	case "all":
		if zh {
			return "全部"
		}
		return "All"
	case "game":
		if zh {
			return "游戏"
		}
		return "Games"
	case "agents":
		if zh {
			return "AI 代理"
		}
		return "AI Agents"
	case "dev":
		if zh {
			return "开发工具"
		}
		return "Dev Tools"
	case "ai":
		if zh {
			return "AI 助手"
		}
		return "AI Apps"
	case "notes":
		if zh {
			return "笔记文档"
		}
		return "Notes & Docs"
	case "system":
		if zh {
			return "系统工具"
		}
		return "System"
	case "media":
		if zh {
			return "影音创作"
		}
		return "Media"
	case "network":
		if zh {
			return "网络工具"
		}
		return "Network"
	case "chat":
		if zh {
			return "通讯协作"
		}
		return "Chat"
	case "devices":
		if zh {
			return "硬件设备"
		}
		return "Devices"
	default:
		if zh {
			return "其他"
		}
		return "Other"
	}
}

func communityPlatformLabel(p string) string {
	switch p {
	case "mac":
		return "macOS"
	case "win":
		return "Windows"
	case "linux":
		return "Linux"
	case "ios":
		return "iOS"
	case "android":
		return "Android"
	case "web":
		return "Web"
	case "miniprogram":
		return "Mini Program"
	default:
		return p
	}
}

func hostCommunityPlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return "mac"
	case "windows":
		return "win"
	case "linux":
		return "linux"
	default:
		return ""
	}
}

func hostPlatformDisplayName() string {
	if p := hostCommunityPlatform(); p != "" {
		return communityPlatformLabel(p)
	}
	return "PC"
}

func (p CommunityProject) supportsHostPC() bool {
	hp := hostCommunityPlatform()
	repo := strings.TrimSpace(p.Repo)
	if hp == "" || repo == "" {
		return false
	}
	// The NSGo SDK monorepo releases ship the `nsgo` CLI binary tarball, not standalone GUI bundles for sub-apps like Gallery.
	if strings.EqualFold(repo, "nsgo-dev/nsgo") {
		return false
	}
	return slices.Contains(p.Platforms, hp)
}

func isIgnorableReleaseAsset(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	for _, suf := range []string{".sha256", ".sha512", ".md5", ".sig", ".asc", ".xml", ".zsync", ".blockmap", ".txt", ".json", ".sh", ".ps1", ".rb"} {
		if strings.HasSuffix(low, suf) {
			return true
		}
	}
	return false
}

// isInstallerReleaseAsset reports whether a Windows release asset is an installer (an .msi package or a setup/installer .exe) rather than the game itself. The launcher records the downloaded file as the game's executable, so an installer would either fail to start (.msi is not a PE image) or run the installer again on every Play; such assets are never picked for direct installation.
func isInstallerReleaseAsset(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if strings.HasSuffix(low, ".msi") {
		return true
	}
	if !strings.HasSuffix(low, ".exe") {
		return false
	}
	base := strings.TrimSuffix(low, ".exe")
	return strings.Contains(base, "setup") || strings.Contains(base, "installer")
}

// classifyReleaseAsset infers desktop platform ("mac", "win", "linux") and arch ("arm64", "amd64", "universal") from a GitHub Release filename.
func classifyReleaseAsset(name string) (platform, arch string) {
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "macos") || strings.Contains(low, "darwin") || strings.Contains(low, "osx") || strings.HasSuffix(low, ".dmg"):
		platform = "mac"
	case strings.Contains(low, "windows") || strings.Contains(low, "win64") || strings.Contains(low, "win32") || strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".msi"):
		platform = "win"
	case strings.Contains(low, "linux") || strings.HasSuffix(low, ".appimage") || strings.HasSuffix(low, ".deb") || strings.HasSuffix(low, ".rpm"):
		platform = "linux"
	}
	switch {
	case strings.Contains(low, "universal"):
		arch = "universal"
	case strings.Contains(low, "arm64") || strings.Contains(low, "aarch64"):
		arch = "arm64"
	case strings.Contains(low, "x86_64") || strings.Contains(low, "amd64") || strings.Contains(low, "x64") || strings.Contains(low, "win64"):
		arch = "amd64"
	}
	return platform, arch
}

// selectPCReleaseAsset chooses the best downloadable binary for the target OS and architecture.
func selectPCReleaseAsset(assets []CommunityReleaseAsset, goos, goarch string) (CommunityReleaseAsset, bool) {
	var wantPlat string
	switch goos {
	case "darwin":
		wantPlat = "mac"
	case "windows":
		wantPlat = "win"
	case "linux":
		wantPlat = "linux"
	default:
		return CommunityReleaseAsset{}, false
	}

	bestScore := -1
	var best CommunityReleaseAsset
	for _, a := range assets {
		if isIgnorableReleaseAsset(a.Name) || isInstallerReleaseAsset(a.Name) || strings.TrimSpace(a.DownloadURL) == "" {
			continue
		}
		plat, arch := a.Platform, a.Arch
		if plat == "" || arch == "" {
			cp, ca := classifyReleaseAsset(a.Name)
			if plat == "" {
				plat = cp
			}
			if arch == "" {
				arch = ca
			}
		}
		if plat != wantPlat {
			continue
		}
		if arch != "" && arch != "universal" && arch != goarch {
			// Allow x64 on macOS arm64 only as low-priority Rosetta fallback.
			if !(goos == "darwin" && goarch == "arm64" && arch == "amd64") {
				continue
			}
		}
		low := strings.ToLower(a.Name)
		score := 0
		switch {
		case arch == goarch:
			score += 100
		case arch == "universal":
			score += 80
		case arch == "":
			score += 40
		default:
			score += 10 // Rosetta fallback
		}
		switch wantPlat {
		case "mac":
			switch {
			case strings.HasSuffix(low, ".dmg"):
				score += 50
			case strings.HasSuffix(low, ".zip"):
				score += 40
			case strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz"):
				score += 30
			case strings.HasSuffix(low, ".pkg"):
				score += 15
			}
		case "win":
			switch {
			case strings.HasSuffix(low, ".zip"):
				score += 50
			case strings.HasSuffix(low, ".exe"):
				score += 45
			}
		case "linux":
			switch {
			case strings.HasSuffix(low, ".appimage"):
				score += 55
			case strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz"):
				score += 40
			case strings.HasSuffix(low, ".zip"):
				score += 35
			case strings.HasSuffix(low, ".deb"):
				score += 20
			case strings.HasSuffix(low, ".rpm"):
				score += 15
			}
		}
		if score > bestScore {
			bestScore = score
			best = a
			best.Platform = plat
			best.Arch = arch
		}
	}
	if bestScore < 0 {
		return CommunityReleaseAsset{}, false
	}
	return best, true
}

// Community returns the current mode-isolated, filtered/sorted snapshot of the awesome-nsgo showcase. App mode includes non-game applications (`group != "game"`); Game mode includes games (`group == "game"`).
func (l *Launcher) Community() CommunityState {
	l.mu.Lock()
	defer l.mu.Unlock()

	isGameMode := l.cfg.Mode.Effective() == ModeGame
	grp := l.communityGroup
	if grp == "" {
		grp = "all"
	}
	plat := l.communityPlatform
	if plat == "" {
		plat = "all"
	}
	kind := l.communityKind
	if kind == "" {
		kind = "all"
	}
	sortMode := l.communitySort
	if sortMode == "" {
		sortMode = "stars"
	}
	q := strings.ToLower(strings.TrimSpace(l.communityQuery))

	rels := make(map[string]CommunityRelease, len(l.communityReleases))
	for k, v := range l.communityReleases {
		rels[k] = v
	}
	installedBySlug := make(map[string]LibraryGame, len(l.games))
	for _, g := range l.games {
		if g.State == GameInstalled || g.State == GameRunning {
			if g.ID != "" {
				installedBySlug[g.ID] = g
			}
			for _, p := range l.communityProjects {
				if g.ID == p.Slug || (p.Repo != "" && strings.EqualFold(g.Repo, p.Repo)) || strings.EqualFold(g.Title, p.Name) {
					installedBySlug[p.Slug] = g
				}
			}
		}
	}
	sysApps := make(map[string]string, len(l.communitySystemApps))
	for k, v := range l.communitySystemApps {
		sysApps[k] = v
	}

	groupCounts := make(map[string]int, 12)
	platCounts := make(map[string]int, 8)
	var filtered []CommunityProject
	var sel CommunityProject
	hasSel := false
	modeTotal := 0

	for _, p := range l.communityProjects {
		if isGameMode && p.Group != "game" {
			continue
		}
		if !isGameMode && p.Group == "game" {
			continue
		}
		modeTotal++
		if p.Slug == l.communitySel && l.communitySel != "" {
			sel = p
			hasSel = true
		}
		if kind != "all" && !strings.EqualFold(p.Kind, kind) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(p.Name + " " + p.Author + " " + p.Slug + " " + p.Repo + " " +
				p.Summary["zh-CN"] + " " + p.Summary["en"] + " " + p.Description["zh-CN"] + " " + p.Description["en"])
			if !strings.Contains(hay, q) {
				continue
			}
		}
		if l.communityNativeOnly {
			_, isInst := installedBySlug[p.Slug]
			_, isSys := sysApps[p.Slug]
			if !isInst && !isSys {
				if !p.supportsHostPC() {
					continue
				}
				if rel, probed := rels[p.Repo]; probed && rel.Error == "" && rel.HostAsset == nil {
					continue
				}
			}
		}
		for _, pl := range p.Platforms {
			platCounts[pl]++
		}
		if plat != "all" && !slices.Contains(p.Platforms, plat) {
			continue
		}
		groupCounts[p.Group]++
		if !isGameMode && grp != "all" && p.Group != grp {
			continue
		}
		filtered = append(filtered, p)
	}

	slices.SortFunc(filtered, func(a, b CommunityProject) int {
		switch sortMode {
		case "newest":
			if a.Added != b.Added {
				if a.Added > b.Added {
					return -1
				}
				return 1
			}
		case "name":
			la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if la != lb {
				if la < lb {
					return -1
				}
				return 1
			}
		default: // "stars" (hot / popularity)
			scoreA := a.Stars*10 + a.Likes*25 + a.ActiveWeeks*3
			scoreB := b.Stars*10 + b.Likes*25 + b.ActiveWeeks*3
			if scoreA != scoreB {
				if scoreA > scoreB {
					return -1
				}
				return 1
			}
			if a.Stars != b.Stars {
				if a.Stars > b.Stars {
					return -1
				}
				return 1
			}
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return CommunityState{
		Projects:        filtered,
		AllCount:        modeTotal,
		GroupCounts:     groupCounts,
		PlatformCounts:  platCounts,
		Group:           grp,
		Platform:        plat,
		NativeOnly:      l.communityNativeOnly,
		Kind:            kind,
		Sort:            sortMode,
		Query:           l.communityQuery,
		SelectedSlug:    l.communitySel,
		Selected:        sel,
		HasSelected:     hasSel,
		Loading:         l.communityLoading,
		Loaded:          l.communityLoaded,
		Error:           l.communityErr,
		AsOf:            l.communityAsOf,
		Source:          l.communitySource,
		CloningSlug:     l.communityCloning,
		HostPlatform:    hostCommunityPlatform(),
		Releases:        rels,
		DownloadingSlug: l.communityDlSlug,
		DownloadPercent: l.communityDlPct,
		DownloadStage:   l.communityDlStage,
		DownloadBytes:   l.communityDlBytes,
		DownloadTotal:   l.communityDlTotal,
		InstalledBySlug: installedBySlug,
		SystemApps:      sysApps,
	}
}

// RefreshCommunityProjects loads community NSGo projects from the awesome-nsgo data source. When force is false and fresh cached data is already in memory, it is a no-op; if a disk cache exists it hydrates immediately and refreshes stale data in the background.
func (l *Launcher) RefreshCommunityProjects(force bool) {
	l.mu.Lock()
	fetchFn := l.hooks.FetchCommunityProjects
	if fetchFn == nil {
		l.mu.Unlock()
		return
	}
	if l.communityLoading {
		l.mu.Unlock()
		return
	}
	if !force && l.communityLoaded && len(l.communityProjects) > 0 && time.Since(l.communityFetched) < 15*time.Minute {
		l.refreshInstalledSystemAppsLocked()
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	// Try instant hydration from on-disk cache before hitting the network.
	if !l.communityLoaded {
		l.mu.Unlock()
		if cached, err := fetchFn(true); err == nil && len(cached.Projects) > 0 {
			l.mu.Lock()
			if len(l.communityProjects) == 0 {
				l.communityProjects = cached.Projects
				l.communityAsOf = cached.AsOf
				l.communitySource = cached.Source
				l.communityFetched = cached.FetchedAt
				l.communityLoaded = true
				l.communityErr = ""
				l.refreshInstalledSystemAppsLocked()
				subs := l.bumpLocked()
				l.mu.Unlock()
				l.notify(subs)
				// If cache is still fresh and caller didn't force refresh, we're done!
				if !force && !cached.FetchedAt.IsZero() && time.Since(cached.FetchedAt) < 15*time.Minute {
					l.ProbeVisibleCommunityGames()
					return
				}
				l.mu.Lock()
			}
		} else {
			l.mu.Lock()
		}
	}

	l.communityLoading = true
	l.communityErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		cat, err := fetchFn(false)
		l.mu.Lock()
		l.communityLoading = false
		if err != nil {
			if len(l.communityProjects) == 0 {
				l.communityErr = err.Error()
			}
			l.toast = l.trLocked("刷新社区项目失败：", "Failed to refresh community projects: ") + err.Error()
		} else {
			l.communityProjects = cat.Projects
			l.communityAsOf = cat.AsOf
			l.communitySource = cat.Source
			l.communityFetched = cat.FetchedAt
			l.communityLoaded = true
			l.communityErr = ""
			l.refreshInstalledSystemAppsLocked()
			if force {
				l.toast = fmt.Sprintf(l.trLocked("已从 awesome-nsgo 同步 %d 个社区项目", "Synced %d community projects from awesome-nsgo"), len(cat.Projects))
			}
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
		if err == nil {
			l.ProbeVisibleCommunityGames()
		}
	})
}

func (l *Launcher) refreshInstalledSystemAppsLocked() {
	if l.hooks.DiscoverInstalledApps == nil || len(l.communityProjects) == 0 {
		return
	}
	l.communitySystemApps = l.hooks.DiscoverInstalledApps(l.communityProjects)
}

// SetCommunityNativeOnly toggles filtering community projects to native desktop apps for this OS.
func (l *Launcher) SetCommunityNativeOnly(on bool) {
	l.mu.Lock()
	if l.communityNativeOnly == on {
		l.mu.Unlock()
		return
	}
	l.communityNativeOnly = on
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleCommunityNativeOnly flips the native desktop filter toggle in ViewCommunity.
func (l *Launcher) ToggleCommunityNativeOnly() {
	l.mu.Lock()
	l.communityNativeOnly = !l.communityNativeOnly
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenSystemCommunityApp launches an already-installed native desktop app (e.g. from /Applications).
func (l *Launcher) OpenSystemCommunityApp(slug string) {
	l.mu.Lock()
	appPath := l.communitySystemApps[slug]
	reveal := l.hooks.RevealPath
	l.mu.Unlock()
	if appPath == "" || reveal == nil {
		return
	}
	if err := reveal(appPath); err != nil {
		l.Flash(l.tr("打开应用失败：", "Failed to open app: ") + err.Error())
	}
}

// SetCommunityGroup selects the active category filter in ViewCommunity (App mode).
func (l *Launcher) SetCommunityGroup(group string) {
	l.mu.Lock()
	l.communityGroup = group
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetCommunityPlatform selects the active platform filter in ViewCommunity (Game mode).
func (l *Launcher) SetCommunityPlatform(plat string) {
	l.mu.Lock()
	l.communityPlatform = plat
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetCommunityKind selects the language filter ("all", "go", "tsx") in ViewCommunity.
func (l *Launcher) SetCommunityKind(kind string) {
	l.mu.Lock()
	l.communityKind = kind
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetCommunitySort selects the sort order ("stars", "newest", "name") in ViewCommunity.
func (l *Launcher) SetCommunitySort(sortMode string) {
	l.mu.Lock()
	l.communitySort = sortMode
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetCommunityQuery updates the search query in ViewCommunity.
func (l *Launcher) SetCommunityQuery(q string) {
	l.mu.Lock()
	l.communityQuery = q
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenCommunityDetail opens the detail panel for one community project by slug.
func (l *Launcher) OpenCommunityDetail(slug string) {
	l.mu.Lock()
	l.communitySel = slug
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.ProbeCommunityRelease(slug)
}

// ProbeVisibleCommunityGames probes GitHub Releases for PC-capable community games so direct PC download buttons display real release versions and sizes right on the cards.
func (l *Launcher) ProbeVisibleCommunityGames() {
	l.mu.Lock()
	if l.hooks.FetchCommunityRelease == nil {
		l.mu.Unlock()
		return
	}
	var slugs []string
	for _, p := range l.communityProjects {
		if p.Group != "game" || !p.supportsHostPC() {
			continue
		}
		if _, cached := l.communityReleases[p.Repo]; cached || l.communityProbing[p.Repo] {
			continue
		}
		slugs = append(slugs, p.Slug)
	}
	l.mu.Unlock()
	for _, slug := range slugs {
		l.ProbeCommunityRelease(slug)
	}
}

// ProbeCommunityRelease queries the latest GitHub Release for one community project in the background.
func (l *Launcher) ProbeCommunityRelease(slug string) {
	l.mu.Lock()
	fetchRel := l.hooks.FetchCommunityRelease
	if fetchRel == nil {
		l.mu.Unlock()
		return
	}
	var repo string
	for _, p := range l.communityProjects {
		if p.Slug == slug {
			if p.supportsHostPC() {
				repo = strings.TrimSpace(p.Repo)
			}
			break
		}
	}
	if repo == "" {
		l.mu.Unlock()
		return
	}
	if rel, ok := l.communityReleases[repo]; ok && time.Since(rel.CheckedAt) < 15*time.Minute {
		l.mu.Unlock()
		return
	}
	if l.communityProbing[repo] {
		l.mu.Unlock()
		return
	}
	l.communityProbing[repo] = true
	l.mu.Unlock()

	l.runAsync(func() {
		rel, err := fetchRel(repo)
		l.mu.Lock()
		delete(l.communityProbing, repo)
		if err != nil {
			rel.Repo = repo
			rel.Error = err.Error()
			rel.CheckedAt = time.Now().UTC()
		} else if rel.CheckedAt.IsZero() {
			rel.CheckedAt = time.Now().UTC()
		}
		l.communityReleases[repo] = rel
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	})
}

// DownloadCommunityProject downloads and installs the matching PC release for a community game or app into the configured gamesDir, updating both the Community UI and Local Game Library in real time.
func (l *Launcher) DownloadCommunityProject(slug string) {
	l.mu.Lock()
	if l.communityDlSlug != "" {
		l.toast = l.trLocked("已有社区游戏正在下载中", "Another community download is already in progress")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	var target CommunityProject
	found := false
	for _, p := range l.communityProjects {
		if p.Slug == slug {
			target = p
			found = true
			break
		}
	}
	if !found || !target.supportsHostPC() {
		l.toast = fmt.Sprintf(l.trLocked("该项目暂未提供 %s PC 客户端版本", "No %s PC version available for this project"), hostPlatformDisplayName())
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	fetchRel := l.hooks.FetchCommunityRelease
	dlFn := l.hooks.DownloadCommunityProject
	if fetchRel == nil || dlFn == nil {
		l.mu.Unlock()
		return
	}
	cachedRel, hasRel := l.communityReleases[target.Repo]
	gamesDir := l.cfg.GamesDir
	if strings.TrimSpace(gamesDir) == "" {
		gamesDir = "~/Games/NSGo"
	}
	lang := l.cfg.Language

	l.communityDlSlug = slug
	l.communityDlPct = 0
	l.communityDlStage = "resolving"
	l.communityDlBytes = 0
	l.communityDlTotal = 0
	l.upsertDownloadingGameLocked(target, 0)
	l.toast = fmt.Sprintf(l.trLocked("正在获取 %s 的 %s 发行版...", "Resolving %s release for %s..."), target.Name, hostPlatformDisplayName())
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     正在查询 %s (%s) 的 %s 发行版...", l.nowHM(), target.Name, target.Repo, hostPlatformDisplayName()),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		rel := cachedRel
		if !hasRel || (rel.HostAsset == nil && !rel.NotFound && rel.Error != "") {
			fetched, err := fetchRel(target.Repo)
			if err != nil {
				l.finishCommunityDownloadError(target, fmt.Sprintf(l.tr("查询发行版失败：%v", "Failed to query release: %v"), err))
				return
			}
			rel = fetched
			if rel.CheckedAt.IsZero() {
				rel.CheckedAt = time.Now().UTC()
			}
			l.mu.Lock()
			l.communityReleases[target.Repo] = rel
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
		}
		if rel.NotFound || rel.HostAsset == nil {
			l.finishCommunityDownloadError(target, fmt.Sprintf(l.tr("%s 暂无 %s 预编译 PC 发行版，可点击「克隆并导入工作台」本地运行", "%s has no prebuilt %s release yet; use Clone & Import instead"), target.Name, hostPlatformDisplayName()))
			return
		}

		res, err := dlFn(target, rel, gamesDir, lang, func(prog CommunityDownloadProgress) {
			l.mu.Lock()
			if l.communityDlSlug != slug {
				l.mu.Unlock()
				return
			}
			l.communityDlPct = prog.Percent
			l.communityDlStage = prog.Stage
			l.communityDlBytes = prog.Downloaded
			l.communityDlTotal = prog.Total
			l.upsertDownloadingGameLocked(target, prog.Percent)
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
		}, l.AppendLog)
		if err != nil {
			l.finishCommunityDownloadError(target, fmt.Sprintf(l.tr("下载安装 %s 失败：%v", "Download/install failed for %s: %v"), target.Name, err))
			return
		}

		l.mu.Lock()
		l.communityDlSlug = ""
		l.communityDlPct = 100
		l.communityDlStage = ""
		l.communityDlBytes = res.Size
		l.communityDlTotal = res.Size
		l.dlDone = append([]DownloadRecord{{Name: target.Name, At: l.nowHM()}}, l.dlDone...)
		if !l.seeded {
			// The rescan reports every game as installed; keep the runtime state of games whose process is still running so their Stop action stays reachable.
			running := map[string]bool{}
			for _, g := range l.games {
				if g.State == GameRunning {
					running[g.ID] = true
				}
			}
			l.games, l.gamesUsedBytes = DiscoverLocalGames(gamesDir, l.projects)
			favSet := map[string]bool{}
			for _, f := range l.cfg.FavoriteGames {
				favSet[f] = true
			}
			for i := range l.games {
				l.games[i].Favorite = favSet[l.games[i].Title]
				if running[l.games[i].ID] {
					l.games[i].State = GameRunning
				}
			}
		} else {
			l.upsertInstalledGameLocked(target, res)
		}
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     %s %s 已安装到游戏库：%s", l.nowHM(), target.Name, res.Version, shortenHome(res.InstalledPath)),
			Level: LogSuccess,
		})
		l.toast = fmt.Sprintf(l.trLocked("%s 已下载并安装到游戏库", "%s installed to Game Library"), target.Name)
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

func (l *Launcher) upsertDownloadingGameLocked(target CommunityProject, pct int) {
	for i := range l.games {
		if l.games[i].ID == target.Slug || strings.EqualFold(l.games[i].Title, target.Name) {
			l.games[i].State = GameDownloading
			l.games[i].Progress = pct
			if l.games[i].CoverURL == "" {
				l.games[i].CoverURL = target.ScreenshotURL
			}
			return
		}
	}
	l.games = append([]LibraryGame{{
		ID:          target.Slug,
		Title:       target.Name,
		Description: target.localizedSummary(l.cfg.Language),
		Developer:   "@" + target.Author,
		Repo:        target.Repo,
		Platforms:   hostPlatformDisplayName(),
		WebURL:      target.URL,
		CoverURL:    target.ScreenshotURL,
		State:       GameDownloading,
		Progress:    pct,
		AccentColor: 0x2563EB,
	}}, l.games...)
}

func (l *Launcher) upsertInstalledGameLocked(target CommunityProject, res CommunityInstallResult) {
	for i := range l.games {
		if l.games[i].ID == target.Slug || strings.EqualFold(l.games[i].Title, target.Name) {
			l.games[i].State = GameInstalled
			l.games[i].Progress = 0
			l.games[i].Path = shortenHome(res.InstalledPath)
			l.games[i].Version = res.Version
			return
		}
	}
	l.games = append([]LibraryGame{{
		ID:          target.Slug,
		Title:       target.Name,
		Description: target.localizedSummary(l.cfg.Language),
		Developer:   "@" + target.Author,
		Repo:        target.Repo,
		Path:        shortenHome(res.InstalledPath),
		Platforms:   hostPlatformDisplayName(),
		Version:     res.Version,
		WebURL:      target.URL,
		CoverURL:    target.ScreenshotURL,
		State:       GameInstalled,
		AccentColor: 0x2563EB,
	}}, l.games...)
}

func (l *Launcher) finishCommunityDownloadError(target CommunityProject, msg string) {
	l.mu.Lock()
	l.communityDlSlug = ""
	l.communityDlPct = 0
	l.communityDlStage = ""
	l.communityDlBytes = 0
	l.communityDlTotal = 0
	// Remove transient GameDownloading placeholder if not installed on disk.
	kept := l.games[:0]
	for _, g := range l.games {
		if g.ID == target.Slug && g.State == GameDownloading && g.Path == "" {
			continue
		}
		kept = append(kept, g)
	}
	l.games = kept
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     %s", l.nowHM(), msg),
		Level: LogError,
	})
	l.toast = msg
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseCommunityDetail returns from community project detail to the showcase grid.
func (l *Launcher) CloseCommunityDetail() {
	l.mu.Lock()
	l.communitySel = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloneCommunityProject clones an open-source community project from GitHub into the default projects directory and imports it into the launcher workspace.
func (l *Launcher) CloneCommunityProject(slug string) {
	l.mu.Lock()
	if l.communityCloning != "" {
		l.mu.Unlock()
		return
	}
	var target CommunityProject
	found := false
	for _, p := range l.communityProjects {
		if p.Slug == slug {
			target = p
			found = true
			break
		}
	}
	if !found || strings.TrimSpace(target.Repo) == "" || !validCommunitySlug(target.Slug) {
		l.toast = l.trLocked("该项目未公开 GitHub 仓库地址", "No public GitHub repository for this project")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	runCmd := l.hooks.RunCommand
	if runCmd == nil {
		l.mu.Unlock()
		return
	}
	baseDir := expandHome(l.cfg.GamesDir)
	if strings.TrimSpace(baseDir) == "" {
		baseDir = expandHome("~/NSGoProjects")
	}
	destDir := filepath.Join(baseDir, target.Slug)
	repoURL := "https://github.com/" + target.Repo + ".git"
	l.communityCloning = slug
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ git clone %s %s", l.nowHM(), repoURL, shortenHome(destDir)),
		Level: LogInfo,
	})
	l.toast = l.trLocked("正在克隆：", "Cloning: ") + target.Name
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		err := runCmd("", "git", []string{"clone", "--depth", "1", repoURL, destDir}, l.AppendLog)
		l.mu.Lock()
		l.communityCloning = ""
		if err != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     克隆 %s 失败：%v", l.nowHM(), target.Name, err),
				Level: LogError,
			})
			l.toast = l.trLocked("克隆失败：", "Clone failed: ") + err.Error()
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
			return
		}
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     已克隆到 %s，正在导入工作台...", l.nowHM(), shortenHome(destDir)),
			Level: LogSuccess,
		})
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)

		l.SetImportPath(destDir)
		_, insp, impErr := l.ImportState()
		if insp == nil || impErr != "" {
			l.Flash(l.tr("已克隆到 ", "Cloned to ") + shortenHome(destDir))
			return
		}
		l.ConfirmImport()
		l.Flash(l.tr("已克隆并导入工作台：", "Cloned and imported: ") + target.Name)
	})
}
