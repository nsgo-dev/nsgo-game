package launcher

import (
	"encoding/json"
	"fmt"
	"path/filepath"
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

// CommunityState summarizes the current community showcase filters, loading status, and items.
type CommunityState struct {
	Projects       []CommunityProject
	AllCount       int
	GroupCounts    map[string]int
	PlatformCounts map[string]int
	Group          string // "all" or awesome-nsgo group (App mode)
	Platform       string // "all" or platform code (Game mode)
	Kind           string // "all", "go", "tsx"
	Sort           string // "stars", "newest", "name"
	Query          string
	SelectedSlug   string
	Selected       CommunityProject
	HasSelected    bool
	Loading        bool
	Loaded         bool
	Error          string
	AsOf           string
	Source         string
	CloningSlug    string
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

// Community returns the current mode-isolated, filtered/sorted snapshot of the awesome-nsgo showcase.
// App mode includes non-game applications (`group != "game"`); Game mode includes games (`group == "game"`).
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
		groupCounts[p.Group]++
		for _, pl := range p.Platforms {
			platCounts[pl]++
		}
		if isGameMode {
			if plat != "all" && !slices.Contains(p.Platforms, plat) {
				continue
			}
		} else {
			if grp != "all" && p.Group != grp {
				continue
			}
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
		Projects:       filtered,
		AllCount:       modeTotal,
		GroupCounts:    groupCounts,
		PlatformCounts: platCounts,
		Group:          grp,
		Platform:       plat,
		Kind:           kind,
		Sort:           sortMode,
		Query:          l.communityQuery,
		SelectedSlug:   l.communitySel,
		Selected:       sel,
		HasSelected:    hasSel,
		Loading:        l.communityLoading,
		Loaded:         l.communityLoaded,
		Error:          l.communityErr,
		AsOf:           l.communityAsOf,
		Source:         l.communitySource,
		CloningSlug:    l.communityCloning,
	}
}

// RefreshCommunityProjects loads community NSGo projects from the awesome-nsgo data source.
// When force is false and fresh cached data is already in memory, it is a no-op; if a disk cache
// exists it hydrates immediately and refreshes stale data in the background.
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
		l.mu.Unlock()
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
				subs := l.bumpLocked()
				l.mu.Unlock()
				l.notify(subs)
				// If cache is still fresh and caller didn't force refresh, we're done!
				if !force && !cached.FetchedAt.IsZero() && time.Since(cached.FetchedAt) < 15*time.Minute {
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
			if force {
				l.toast = fmt.Sprintf(l.trLocked("已从 awesome-nsgo 同步 %d 个社区项目", "Synced %d community projects from awesome-nsgo"), len(cat.Projects))
			}
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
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
}

// CloseCommunityDetail returns from community project detail to the showcase grid.
func (l *Launcher) CloseCommunityDetail() {
	l.mu.Lock()
	l.communitySel = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloneCommunityProject clones an open-source community project from GitHub into the default
// projects directory and imports it into the launcher workspace.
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
	if !found || strings.TrimSpace(target.Repo) == "" {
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
