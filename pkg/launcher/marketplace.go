package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
)

// MarketplaceItemKind identifies the category of an entry served by a library index.
type MarketplaceItemKind string

const (
	// MarketKindPlugin is a Go plugin listed under plugins: in a library.v2 index.
	MarketKindPlugin MarketplaceItemKind = "go-plugin"
	// MarketKindAsset is an asset pack listed under packs: (kind: asset).
	MarketKindAsset MarketplaceItemKind = "asset"
	// MarketKindEditor is an editor plugin pack listed under packs: (kind: plugin).
	MarketKindEditor MarketplaceItemKind = "plugin"
	// MarketKindTemplate is a template pack listed under packs: (kind: template).
	MarketKindTemplate MarketplaceItemKind = "template"
)

// MarketplaceSourceInput describes one index location to query when loading the marketplace.
type MarketplaceSourceInput struct {
	Location string
	Label    string
	Official bool
	Custom   bool
}

// MarketplaceSourceStatus summarizes the load result of one configured library index source.
type MarketplaceSourceStatus struct {
	Location    string
	ConfigKey   string // exact string stored in Config.LibrarySources for removal
	Label       string
	Official    bool
	Custom      bool
	PackCount   int
	PluginCount int
	Error       string
}

// MarketplaceItem describes one pack or Go plugin discovered from a real library.v1/v2 index.
type MarketplaceItem struct {
	ID             string
	Kind           MarketplaceItemKind
	Name           string
	Version        string
	Description    string
	Tags           []string
	License        string
	Authors        []string
	Homepage       string
	SHA256         string
	Module         string
	Engine         string
	Review         string // "official", "reviewed", "community"
	Signed         bool
	Publisher      string
	SourceLocation string
	SourceLabel    string
}

// MarketplaceSnapshot is an immutable UI snapshot of the Marketplace state.
type MarketplaceSnapshot struct {
	Sources          []MarketplaceSourceStatus
	Items            []MarketplaceItem
	Loading          bool
	Loaded           bool
	TargetProjectID  string
	KindFilter       string // "all", "go-plugin", "asset", "plugin", "template"
	BusyItemID       string
	SourceDraft      string
	SourcesOpen      bool
	InstalledPacks   map[string]string // packName -> packVersion
	InstalledPlugins map[string]string // pluginName -> module
}

// ProjectPackEntry describes one installed library pack declared in a workspace project's game.yaml.
type ProjectPackEntry struct {
	ProjectID   string
	ProjectName string
	Name        string
	Kind        string
	Version     string
	Dir         string
	SHA256      string
}

// NewPluginModalState holds the live form state of the New Plugin scaffold dialog.
type NewPluginModalState struct {
	Open   bool
	Kind   string // "launcher", "both", "runtime", "editor", "mod"
	Name   string
	Module string
	Dir    string
	Busy   bool
	Error  string
}

// Marketplace returns a snapshot of all discovered library index sources, entries, and installation statuses relative to the selected target game project.
func (l *Launcher) Marketplace() MarketplaceSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()

	targetID := l.marketTargetProjID
	var targetProj *Project
	if targetID != "" {
		if p := l.findProjectLocked(targetID); p != nil && p.Kind.Effective() == ProjectKindGame {
			targetProj = p
		}
	}
	if targetProj == nil {
		for i := range l.projects {
			if l.projects[i].Kind.Effective() == ProjectKindGame {
				targetProj = &l.projects[i]
				targetID = targetProj.ID
				break
			}
		}
	}

	instPacks := map[string]string{}
	instPlugins := map[string]string{}
	if targetProj != nil && strings.TrimSpace(targetProj.Path) != "" {
		if insp, err := InspectProjectDir(targetProj.Path); err == nil {
			for _, pk := range insp.Packs {
				instPacks[pk.Name] = pk.Version
			}
			for _, pl := range insp.Plugins {
				instPlugins[pl.Name] = pl.Module
			}
		}
	}

	sources := make([]MarketplaceSourceStatus, len(l.marketSources))
	copy(sources, l.marketSources)
	items := make([]MarketplaceItem, len(l.marketItems))
	copy(items, l.marketItems)
	kind := l.marketKindFilter
	if kind == "" {
		kind = "all"
	}

	return MarketplaceSnapshot{
		Sources:          sources,
		Items:            items,
		Loading:          l.marketLoading,
		Loaded:           l.marketLoaded,
		TargetProjectID:  targetID,
		KindFilter:       kind,
		BusyItemID:       l.marketBusyItemID,
		SourceDraft:      l.marketSourceDraft,
		SourcesOpen:      l.marketSourcesOpen,
		InstalledPacks:   instPacks,
		InstalledPlugins: instPlugins,
	}
}

// SetMarketplaceTargetProject selects which workspace game project marketplace items install into.
func (l *Launcher) SetMarketplaceTargetProject(projectID string) {
	l.mu.Lock()
	l.marketTargetProjID = projectID
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetMarketplaceKindFilter switches the Marketplace entry filter ("all", "go-plugin", "asset", "plugin", "template").
func (l *Launcher) SetMarketplaceKindFilter(kind string) {
	l.mu.Lock()
	switch kind {
	case "all", string(MarketKindPlugin), string(MarketKindAsset), string(MarketKindEditor), string(MarketKindTemplate):
		l.marketKindFilter = kind
	default:
		l.marketKindFilter = "all"
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleMarketplaceSources expands or collapses the Marketplace index sources manager drawer.
func (l *Launcher) ToggleMarketplaceSources() {
	l.mu.Lock()
	l.marketSourcesOpen = !l.marketSourcesOpen
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetMarketplaceSourceDraft updates the draft URL or local path for adding a custom library source.
func (l *Launcher) SetMarketplaceSourceDraft(raw string) {
	l.mu.Lock()
	l.marketSourceDraft = raw
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// PickMarketplaceSourceFolder opens the native OS folder picker to select a local library index directory.
func (l *Launcher) PickMarketplaceSourceFolder() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.marketSourceDraft
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入 URL 或路径", "Native folder picker unavailable; enter a URL or path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择本地插件库目录（包含 index.yaml）", "Select Local Library Index Folder"), cur)
		if err != nil {
			return
		}
		l.SetMarketplaceSourceDraft(shortenHome(chosen))
	})
}

// AddMarketplaceSource validates and persists a custom library index source (HTTPS, loopback HTTP, or local path) in launcher.yaml and immediately refreshes the marketplace catalog.
func (l *Launcher) AddMarketplaceSource(raw string) error {
	src := strings.TrimSpace(raw)
	if src == "" {
		l.Flash(l.tr("请输入索引 URL（https://...）或本地目录路径", "Enter an index URL (https://...) or local folder path"))
		return fmt.Errorf("launcher: empty marketplace source")
	}
	if err := validatePlainText("librarySources", src); err != nil {
		l.Flash(err.Error())
		return err
	}
	l.mu.Lock()
	if slices.Contains(l.cfg.LibrarySources, src) {
		l.marketSourceDraft = ""
		l.toast = l.trLocked("该索引源已存在：", "Index source already added: ") + src
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return nil
	}
	l.cfg.LibrarySources = append(l.cfg.LibrarySources, src)
	l.marketSourceDraft = ""
	l.persistLocked()
	l.toast = l.trLocked("已添加索引源：", "Added library source: ") + src
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.RefreshMarketplace()
	return nil
}

// RemoveMarketplaceSource removes a user-configured custom library index source and refreshes the marketplace.
func (l *Launcher) RemoveMarketplaceSource(loc string) {
	l.mu.Lock()
	before := len(l.cfg.LibrarySources)
	l.cfg.LibrarySources = slices.DeleteFunc(l.cfg.LibrarySources, func(s string) bool { return s == loc })
	if len(l.cfg.LibrarySources) == before {
		l.mu.Unlock()
		return
	}
	l.persistLocked()
	l.toast = l.trLocked("已移除索引源：", "Removed library source: ") + loc
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.RefreshMarketplace()
}

// RefreshMarketplace loads every configured library index source (official, custom, and target project libraries) via Hooks.LoadMarketplace without blocking the UI thread.
func (l *Launcher) RefreshMarketplace() {
	l.mu.Lock()
	loadFn := l.hooks.LoadMarketplace
	if loadFn == nil {
		l.marketLoading = false
		l.marketLoaded = true
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	sources := l.collectMarketplaceSourceInputsLocked()
	l.marketLoading = true
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		statuses, items := loadFn(sources)
		l.mu.Lock()
		l.marketSources = statuses
		l.marketItems = items
		l.marketLoading = false
		l.marketLoaded = true
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

func (l *Launcher) collectMarketplaceSourceInputsLocked() []MarketplaceSourceInput {
	var out []MarketplaceSourceInput
	seen := map[string]bool{}
	add := func(in MarketplaceSourceInput) {
		key := strings.TrimSpace(in.Location)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, in)
	}

	// 1. Official shared library: prefer local repo checkout library/index.yaml when available, otherwise let the desktop loader query the official upstream index URL.
	officialLoc := ""
	if l.repoDir != "" {
		cand := filepath.Join(expandHome(l.repoDir), "library", "index.yaml")
		if _, err := os.Stat(cand); err == nil {
			officialLoc = cand
		}
	}
	if officialLoc != "" {
		add(MarketplaceSourceInput{
			Location: officialLoc,
			Label:    l.trLocked("官方共享库（本地）", "Official Library (Local)"),
			Official: true,
		})
	} else {
		add(MarketplaceSourceInput{
			Location: "official",
			Label:    l.trLocked("官方共享库", "Official Library"),
			Official: true,
		})
	}

	// 2. User-configured custom library sources from launcher.yaml.
	for _, src := range l.cfg.LibrarySources {
		add(MarketplaceSourceInput{
			Location: src,
			Label:    l.trLocked("自定义源", "Custom Source"),
			Custom:   true,
		})
	}

	// 3. Project-scoped libraries declared in workspace game.yaml files.
	for _, p := range l.projects {
		if p.Kind.Effective() != ProjectKindGame || strings.TrimSpace(p.Path) == "" {
			continue
		}
		if insp, err := InspectProjectDir(p.Path); err == nil {
			for _, libLoc := range insp.Libraries {
				resolved := libLoc
				if !strings.HasPrefix(resolved, "http://") && !strings.HasPrefix(resolved, "https://") && !filepath.IsAbs(resolved) {
					resolved = filepath.Join(insp.Dir, filepath.FromSlash(resolved))
				}
				add(MarketplaceSourceInput{
					Location: resolved,
					Label:    p.Name + " (game.yaml)",
				})
			}
		}
	}
	return out
}

// InstallMarketplaceItem installs or updates a library pack (via verified atomic library.PlanInstall) or a Go plugin (via `game plugin add`) into projectID (or the active target game project).
func (l *Launcher) InstallMarketplaceItem(item MarketplaceItem, projectID string) error {
	l.mu.Lock()
	proj := l.resolveMarketplaceGameProjectLocked(projectID)
	if proj == nil {
		l.toast = l.trLocked("请先在工作台创建或导入一个 NSGo Game 项目", "Create or import an NSGo Game project in Workspace first")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("launcher: no target game project selected")
	}
	projCopy := *proj
	installPackFn := l.hooks.InstallMarketplacePack
	gameToolFn := l.hooks.RunGameTool
	l.marketBusyItemID = item.ID
	l.showLog = true
	if item.Kind == MarketKindPlugin {
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  [market] $ game plugin add %s -index %s   (%s)", l.nowHM(), item.Name, item.SourceLocation, projCopy.Name),
			Level: LogAccent,
		})
	} else {
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  [market] installing %s pack %s v%s into %s", l.nowHM(), item.Kind, item.Name, item.Version, projCopy.Name),
			Level: LogAccent,
		})
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	var runErr error
	async := l.runAsync(func() {
		if item.Kind == MarketKindPlugin {
			if gameToolFn == nil {
				runErr = fmt.Errorf("game plugin CLI unavailable on this platform")
			} else {
				args := []string{"plugin", "add", item.Name}
				if strings.TrimSpace(item.SourceLocation) != "" {
					args = append(args, "-index", item.SourceLocation)
				}
				runErr = gameToolFn(projCopy.Path, args, l.AppendLog)
			}
		} else {
			if installPackFn == nil {
				runErr = fmt.Errorf("marketplace pack installer unavailable on this platform")
			} else {
				runErr = installPackFn(projCopy.Path, item, l.AppendLog)
			}
		}

		l.mu.Lock()
		if l.marketBusyItemID == item.ID {
			l.marketBusyItemID = ""
		}
		if runErr != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [market] 安装 %s 失败：%v", l.nowHM(), item.Name, runErr),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("安装 %s 失败：%v", "Failed to install %s: %v"), item.Name, runErr)
		} else {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [market] 已安装 %s 到 %s", l.nowHM(), item.Name, projCopy.Name),
				Level: LogSuccess,
			})
			l.recordActivityLocked(projCopy.ID, fmt.Sprintf("安装了 %s (%s)", item.Name, item.Version), projCopy.Name)
			l.toast = fmt.Sprintf(l.trLocked("已安装 %s 到 %s", "Installed %s into %s"), item.Name, projCopy.Name)
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
	if async {
		// The work is still running; its outcome reaches the user through the toast and the log, and runErr belongs to that goroutine.
		return nil
	}
	return runErr
}

// RemoveProjectPack atomically removes an installed library pack from projectID.
func (l *Launcher) RemoveProjectPack(projectID, packName string) error {
	l.mu.Lock()
	proj := l.resolveMarketplaceGameProjectLocked(projectID)
	if proj == nil {
		l.mu.Unlock()
		return fmt.Errorf("launcher: project %q not found", projectID)
	}
	projCopy := *proj
	rmFn := l.hooks.RemoveMarketplacePack
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [market] removing pack %s from %s", l.nowHM(), packName, projCopy.Name),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	var runErr error
	async := l.runAsync(func() {
		if rmFn == nil {
			runErr = fmt.Errorf("marketplace pack removal unavailable on this platform")
		} else {
			runErr = rmFn(projCopy.Path, packName, l.AppendLog)
		}
		l.mu.Lock()
		if runErr != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [market] 移除 %s 失败：%v", l.nowHM(), packName, runErr),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("移除 %s 失败：%v", "Failed to remove %s: %v"), packName, runErr)
		} else {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [market] 已从 %s 移除 %s", l.nowHM(), projCopy.Name, packName),
				Level: LogSuccess,
			})
			l.toast = fmt.Sprintf(l.trLocked("已从 %s 移除 %s", "Removed %s from %s"), projCopy.Name, packName)
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
	if async {
		// The work is still running; its outcome reaches the user through the toast and the log, and runErr belongs to that goroutine.
		return nil
	}
	return runErr
}

// RemoveProjectGoPlugin removes a Go plugin declared in projectID's game.yaml via `game plugin remove`.
func (l *Launcher) RemoveProjectGoPlugin(projectID, pluginName string) error {
	l.mu.Lock()
	proj := l.resolveMarketplaceGameProjectLocked(projectID)
	if proj == nil {
		l.mu.Unlock()
		return fmt.Errorf("launcher: project %q not found", projectID)
	}
	projCopy := *proj
	gameToolFn := l.hooks.RunGameTool
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [plugin] $ game plugin remove %s   (%s)", l.nowHM(), pluginName, projCopy.Name),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	var runErr error
	async := l.runAsync(func() {
		if gameToolFn == nil {
			runErr = fmt.Errorf("game plugin CLI unavailable on this platform")
		} else {
			runErr = gameToolFn(projCopy.Path, []string{"plugin", "remove", pluginName}, l.AppendLog)
		}
		l.mu.Lock()
		if runErr != nil {
			l.logs = append(l.logs, LogEntry{Text: fmt.Sprintf("%s  [plugin] 移除 %s 失败：%v", l.nowHM(), pluginName, runErr), Level: LogError})
			l.toast = fmt.Sprintf(l.trLocked("移除插件 %s 失败：%v", "Failed to remove plugin %s: %v"), pluginName, runErr)
		} else {
			l.logs = append(l.logs, LogEntry{Text: fmt.Sprintf("%s  [plugin] 已移除 %s", l.nowHM(), pluginName), Level: LogSuccess})
			l.toast = fmt.Sprintf(l.trLocked("已从 %s 移除插件 %s", "Removed plugin %s from %s"), projCopy.Name, pluginName)
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
	if async {
		// The work is still running; its outcome reaches the user through the toast and the log, and runErr belongs to that goroutine.
		return nil
	}
	return runErr
}

// SyncProjectPlugins runs `game plugin sync` for projectID to regenerate plugin wiring files.
func (l *Launcher) SyncProjectPlugins(projectID string) {
	l.mu.Lock()
	proj := l.resolveMarketplaceGameProjectLocked(projectID)
	if proj == nil {
		l.mu.Unlock()
		return
	}
	projCopy := *proj
	l.mu.Unlock()
	l.RunPluginGameTool("project-plugins", projCopy.Path, []string{"plugin", "sync"}, projCopy.Name+" · plugin sync")
}

// ProjectPacks inspects every workspace game project's game.yaml on disk and returns installed packs.
func (l *Launcher) ProjectPacks() []ProjectPackEntry {
	l.mu.Lock()
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	l.mu.Unlock()

	var out []ProjectPackEntry
	for _, p := range projs {
		if p.Kind.Effective() != ProjectKindGame || strings.TrimSpace(p.Path) == "" {
			continue
		}
		insp, err := InspectProjectDir(p.Path)
		if err != nil {
			continue
		}
		for _, pk := range insp.Packs {
			out = append(out, ProjectPackEntry{
				ProjectID:   p.ID,
				ProjectName: p.Name,
				Name:        pk.Name,
				Kind:        pk.Kind,
				Version:     pk.Version,
				Dir:         pk.Dir,
				SHA256:      pk.SHA256,
			})
		}
	}
	return out
}

func (l *Launcher) resolveMarketplaceGameProjectLocked(projectID string) *Project {
	if projectID != "" {
		if p := l.findProjectLocked(projectID); p != nil && p.Kind.Effective() == ProjectKindGame {
			return p
		}
	}
	if l.marketTargetProjID != "" {
		if p := l.findProjectLocked(l.marketTargetProjID); p != nil && p.Kind.Effective() == ProjectKindGame {
			return p
		}
	}
	for i := range l.projects {
		if l.projects[i].Kind.Effective() == ProjectKindGame {
			return &l.projects[i]
		}
	}
	return nil
}

// --- New Plugin Scaffold Modal ---

// OpenNewPluginModal opens the dialog for scaffolding a new Go/editor/mod plugin or declarative launcher plugin.
func (l *Launcher) OpenNewPluginModal() {
	l.mu.Lock()
	l.showNewPlugin = true
	if l.newPluginKind == "" {
		l.newPluginKind = "launcher"
	}
	if l.newPluginName == "" {
		l.newPluginName = "my-plugin"
	}
	if l.newPluginDir == "" {
		dir := strings.TrimSpace(l.cfg.PluginsDir)
		if dir == "" {
			dir = "~/sdk/nsgo/plugins"
		}
		l.newPluginDir = dir
	}
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseNewPluginModal closes the New Plugin scaffold dialog.
func (l *Launcher) CloseNewPluginModal() {
	l.mu.Lock()
	l.showNewPlugin = false
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// NewPluginModal returns the current form state of the New Plugin scaffold dialog.
func (l *Launcher) NewPluginModal() NewPluginModalState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return NewPluginModalState{
		Open:   l.showNewPlugin,
		Kind:   l.newPluginKind,
		Name:   l.newPluginName,
		Module: l.newPluginModule,
		Dir:    l.newPluginDir,
		Busy:   l.newPluginBusy,
		Error:  l.newPluginErr,
	}
}

// SetNewPluginKind switches the scaffolded plugin kind ("launcher", "both", "runtime", "editor", "mod").
func (l *Launcher) SetNewPluginKind(kind string) {
	l.mu.Lock()
	l.newPluginKind = kind
	if kind == "launcher" {
		dir := strings.TrimSpace(l.cfg.PluginsDir)
		if dir == "" {
			dir = "~/sdk/nsgo/plugins"
		}
		l.newPluginDir = dir
	} else if l.newPluginDir == "~/sdk/nsgo/plugins" || l.newPluginDir == "" {
		l.newPluginDir = "~/code"
	}
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewPluginName updates the plugin name in the New Plugin dialog.
func (l *Launcher) SetNewPluginName(name string) {
	l.mu.Lock()
	l.newPluginName = name
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewPluginModule updates the Go module path in the New Plugin dialog.
func (l *Launcher) SetNewPluginModule(mod string) {
	l.mu.Lock()
	l.newPluginModule = mod
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewPluginDir updates the parent output directory in the New Plugin dialog.
func (l *Launcher) SetNewPluginDir(dir string) {
	l.mu.Lock()
	l.newPluginDir = dir
	l.newPluginErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// PickNewPluginDir opens the native OS folder picker for the New Plugin dialog output folder.
func (l *Launcher) PickNewPluginDir() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.newPluginDir
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择新插件保存位置", "Select Plugin Parent Folder"), cur)
		if err != nil {
			return
		}
		l.SetNewPluginDir(shortenHome(chosen))
	})
}

// SubmitNewPlugin scaffolds either a real declarative `launcher-plugin.yaml` extension (immediately registered in the launcher) or a real NSGo Game Go/script plugin module via `game plugin new`.
func (l *Launcher) SubmitNewPlugin() error {
	l.mu.Lock()
	name := strings.TrimSpace(l.newPluginName)
	kind := strings.TrimSpace(l.newPluginKind)
	mod := strings.TrimSpace(l.newPluginModule)
	parentDir := strings.TrimSpace(l.newPluginDir)
	author := strings.TrimSpace(l.cfg.ProfileName)
	if author == "" {
		author = "NSGo Developer"
	}
	gameToolFn := l.hooks.RunGameTool
	if err := manifest.ValidateName(name); err != nil {
		l.newPluginErr = l.trLocked("插件 ID 仅支持小写字母、数字和连字符（例如 my-plugin）", "Plugin ID must use lowercase ASCII letters, digits, and '-'")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return err
	}
	if parentDir == "" {
		if kind == "launcher" {
			parentDir = "~/sdk/nsgo/plugins"
		} else {
			parentDir = "~/code"
		}
	}
	targetDir := filepath.Join(expandHome(parentDir), name)
	if kind == "launcher" {
		l.mu.Unlock()
		if err := scaffoldDeclarativeLauncherPlugin(targetDir, name, author); err != nil {
			l.mu.Lock()
			l.newPluginErr = err.Error()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return err
		}
		if _, err := l.InstallLocalPlugin(targetDir); err != nil {
			l.mu.Lock()
			l.newPluginErr = err.Error()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return err
		}
		l.mu.Lock()
		l.showNewPlugin = false
		l.newPluginErr = ""
		l.pluginsTab = "installed"
		l.toast = fmt.Sprintf(l.trLocked("已创建并加载本地启动器插件 %s（需授权后启用）", "Created and loaded launcher plugin %s (approve consent to enable)"), name)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return nil
	}

	// NSGo Game Go / script plugin via `game plugin new`.
	if gameToolFn == nil {
		err := fmt.Errorf("game plugin CLI unavailable on this platform")
		l.newPluginErr = err.Error()
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return err
	}
	l.newPluginBusy = true
	l.newPluginErr = ""
	l.showLog = true
	args := []string{"plugin", "new", name, "-kind", kind, "-dir", targetDir}
	if mod != "" {
		args = append(args, "-module", mod)
	}
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [plugin] $ game %s", l.nowHM(), strings.Join(args, " ")),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	var runErr error
	async := l.runAsync(func() {
		runErr = gameToolFn("", args, l.AppendLog)
		l.mu.Lock()
		l.newPluginBusy = false
		if runErr != nil {
			l.newPluginErr = runErr.Error()
			l.logs = append(l.logs, LogEntry{Text: fmt.Sprintf("%s  [plugin] 创建失败：%v", l.nowHM(), runErr), Level: LogError})
		} else {
			l.showNewPlugin = false
			l.newPluginErr = ""
			l.logs = append(l.logs, LogEntry{Text: fmt.Sprintf("%s  [plugin] 已创建插件脚手架：%s", l.nowHM(), shortenHome(targetDir)), Level: LogSuccess})
			l.toast = fmt.Sprintf(l.trLocked("已创建插件 %s：%s", "Created plugin %s at %s"), name, shortenHome(targetDir))
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
	if async {
		// The work is still running; its outcome reaches the user through the toast and the log, and runErr belongs to that goroutine.
		return nil
	}
	return runErr
}

func scaffoldDeclarativeLauncherPlugin(dir, id, author string) error {
	if _, err := os.Stat(filepath.Join(dir, PluginManifestFileName)); err == nil {
		return fmt.Errorf("plugin directory already contains %s", PluginManifestFileName)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create plugin dir: %w", err)
	}
	title := strings.ReplaceAll(id, "-", " ")
	if len(title) > 0 {
		title = strings.ToUpper(title[:1]) + title[1:]
	}
	m := &PluginManifest{
		ManifestVersion: PluginManifestVersion,
		ID:              id,
		Name:            title,
		Description:     "Local declarative launcher plugin generated by NSGo Launcher.",
		Version:         "0.1.0",
		Author:          author,
		API:             PluginAPIVersion,
		Permissions:     []PluginPermission{PermProjectsRead, PermUICommands},
		Commands: []ManifestCommand{
			{
				ID:       id + ".hello",
				Title:    title + ": Run check",
				Subtitle: "Local plugin · " + id,
				Action:   "go version",
			},
		},
		ProjectActions: []ManifestProjectAction{
			{
				ID:      id + ".inspect",
				Label:   title,
				Command: "go version",
			},
		},
	}
	raw, err := MarshalPluginManifest(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, PluginManifestFileName), raw, 0o644)
}
