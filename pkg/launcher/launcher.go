package launcher

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	reProjectName = regexp.MustCompile(`^[A-Za-z0-9_\-\p{Han} ]+$`)
	reEmail       = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

// Launcher holds all mutable state, persisted configuration, catalogs, and actions
// for the NSGo Game Launcher desktop application.
type Launcher struct {
	mu   sync.Mutex
	rev  uint64
	subs []func()

	configPath string
	docsDir    string
	hooks      Hooks
	cfg        *Config

	// Navigation state
	view     View
	prevView View

	// Overlays and popovers
	showNew      bool
	showImport   bool
	showCmd      bool
	showPublish  bool
	showLog      bool
	showNotif    bool
	showUserMenu bool
	showDl       bool
	kInitOpen    bool

	// Auth state
	signedIn  bool
	signStep  string // "", "wait"
	signEmail string

	// Projects
	projects        []Project
	workspaceFilter string // "all", "game", "app"
	openProjID      string
	buildingProj    string
	buildingTgt     TargetPlatform
	buildPct        int
	buildHistory    []BuildRecord

	// Import project dialog
	importPath       string
	importInspection *ProjectInspection
	importErr        string

	// New project dialog
	npKind     ProjectKind
	npTemplate string
	npName     string
	npAppID    string
	npPath     string
	npEngine   string
	npTargets  map[TargetPlatform]bool
	npGit      bool

	// Publish dialog
	pubProjID string
	pubVer    string
	pubNotes  string

	// Engines
	engines         []EngineInstall
	available       map[ReleaseChannel][]AvailableRelease
	engChannel      ReleaseChannel
	engInstalling   map[string]bool
	engTargets      map[TargetPlatform]bool
	confirmRemoveID string
	localAdded      bool
	rechecking      bool
	rechecked       bool
	betaWatch       bool
	cachePresent    bool

	// Kiln 3D workspace
	kilnScenePath string
	kilnNodes     []KilnNode
	kilnMaterials []KilnMaterial
	kilnOutputs   []KilnOutput
	kilnSel       string
	kilnIsolate   bool
	kilnShading   string // "lit", "clay", "normal", "wire"
	kilnCamera    string // "scene", "orbit"
	kilnAzimuth   int    // 0..330 in 30-degree steps
	kilnSkeleton  bool
	kilnFrame     int // 1..24
	kilnPlaying   bool
	kilnMatSel    string
	kilnFixed     bool
	kilnFixing    bool

	// Demos
	demos      []Demo
	demoCat    string // "全部", "2D", "3D", "性能"
	demoOpenID string
	demoSeg    int
	demoPaused bool
	demoFull   bool

	// Templates
	templates    []Template
	appTemplates []Template
	tplCat       string // "all", "app", "2d", "3d", "net", "mobile"

	// Docs
	docs         []DocArticle
	docVer       string
	curDocID     string
	docTOCSec    string
	copiedTarget string

	// Library
	games         []LibraryGame
	libTab        string // "all", "installed", "mine", "fav"
	openGameTitle string
	justPublished string
	dlDone        []DownloadRecord

	// Profile
	profileTab     string // "works", "activity", "fav"
	profileEditing bool
	profileDraft   string
	activity       []ActivityItem

	// Settings
	setSection string // "general", "engine", "build", "kiln", "download", "account", "about"
	updStatus  string // "idle", "busy", "done"

	// Command palette, notifications, logs, toast
	cmdQuery  string
	notifRead bool
	logs      []LogEntry
	toast     string

	// Plugin system
	pluginsByID            map[string]*registeredPlugin
	pluginOrder            []string
	catalogPlugins         []CatalogPlugin
	pluginLoadProblems     []PluginProblem
	activePluginViewID     string
	pluginsTab             string // "installed", "catalog", "project"
	pluginsQuery           string
	expandedPluginID       string
	confirmUninstallPlugin string
	showInstallPlugin      bool
	installPluginPath      string
	installPluginInsp      *PluginInspection
	installPluginErr       string
}

// New creates a Launcher initialized with opts, loading persisted YAML config when
// ConfigPath exists and seeding default catalogs.
func New(opts Options) *Launcher {
	hooks := defaultHooks()
	if opts.Hooks.Now != nil {
		hooks.Now = opts.Hooks.Now
	}
	if opts.Hooks.CreateProject != nil {
		hooks.CreateProject = opts.Hooks.CreateProject
	}
	if opts.Hooks.OpenEditor != nil {
		hooks.OpenEditor = opts.Hooks.OpenEditor
	}
	if opts.Hooks.RunAppDev != nil {
		hooks.RunAppDev = opts.Hooks.RunAppDev
	}
	if opts.Hooks.RunAppCheck != nil {
		hooks.RunAppCheck = opts.Hooks.RunAppCheck
	}
	if opts.Hooks.BuildProject != nil {
		hooks.BuildProject = opts.Hooks.BuildProject
	}
	if opts.Hooks.RunDoctor != nil {
		hooks.RunDoctor = opts.Hooks.RunDoctor
	}
	if opts.Hooks.RunKiln != nil {
		hooks.RunKiln = opts.Hooks.RunKiln
	}
	if opts.Hooks.LaunchGame != nil {
		hooks.LaunchGame = opts.Hooks.LaunchGame
	}
	if opts.Hooks.RevealPath != nil {
		hooks.RevealPath = opts.Hooks.RevealPath
	}
	if opts.Hooks.OpenURL != nil {
		hooks.OpenURL = opts.Hooks.OpenURL
	}
	if opts.Hooks.CopyClipboard != nil {
		hooks.CopyClipboard = opts.Hooks.CopyClipboard
	}

	cfg := DefaultConfig()
	if opts.ConfigPath != "" {
		if loaded, err := LoadConfig(opts.ConfigPath); err == nil {
			cfg = mergeDefaultConfig(loaded)
		}
	}

	startView := opts.StartView
	if !startView.Valid() {
		switch cfg.StartPage {
		case "library":
			startView = ViewLibrary
		default:
			startView = ViewHome
		}
	}

	templates := opts.Templates
	if len(templates) == 0 {
		templates = DefaultTemplates()
	}

	l := &Launcher{
		configPath:      opts.ConfigPath,
		docsDir:         opts.DocsDir,
		hooks:           hooks,
		cfg:             cfg,
		view:            startView,
		prevView:        ViewHome,
		signedIn:        true,
		projects:        defaultProjects(),
		workspaceFilter: "all",
		openProjID:      "orbit",
		importPath:      "~/code/nsgo-game/examples/caverun",
		npKind:          ProjectKindGame,
		npTemplate:      templates[0].ID,
		npName:          "mygame",
		npAppID:         "dev.example.myapp",
		npPath:          "~/code",
		npTargets:       targetsToMap(cfg.DefaultTargets),
		npGit:           true,
		pubProjID:       "orbit",
		pubVer:          "0.6.0",
		engines:         defaultInstalledEngines(),
		available:       defaultAvailableReleases(),
		engChannel:      ChannelStable,
		engInstalling:   map[string]bool{},
		engTargets: map[TargetPlatform]bool{
			TargetWindows: true,
			TargetMacOS:   true,
			TargetLinux:   false,
			TargetWeb:     true,
			TargetAndroid: true,
			TargetIOS:     false,
		},
		cachePresent:  true,
		kilnScenePath: "examples/pelican/pelican.scene.yaml",
		kilnNodes:     defaultKilnNodes(),
		kilnMaterials: defaultKilnMaterials(),
		kilnOutputs:   defaultKilnOutputs(),
		kilnSel:       "scene",
		kilnShading:   "lit",
		kilnCamera:    "scene",
		kilnAzimuth:   60,
		kilnFrame:     7,
		kilnMatSel:    "feather",
		demos:         defaultDemos(),
		demoCat:       "全部",
		templates:     templates,
		appTemplates:  DefaultAppTemplates(),
		tplCat:        "all",
		docs:          defaultDocArticles(),
		docVer:        "NSGo v0.5.0（默认引擎）",
		curDocID:      "快速开始",
		docTOCSec:     "s1",
		games:         defaultLibraryGames(),
		libTab:        "all",
		openGameTitle: "Starburst",
		profileTab:    "works",
		profileDraft:  cfg.ProfileName,
		activity:      defaultActivity(),
		setSection:    "general",
		updStatus:     "idle",
		logs: []LogEntry{
			{Text: "18:41:52  $ go tool nsgo build -target windows_x64   (game-sandial)", Level: LogInfo},
			{Text: "18:42:31  打包 resources/ 共 214 个文件", Level: LogInfo},
			{Text: "18:42:40  沙晷 › Windows 构建成功  dist/windows_x64/Sandial.exe", Level: LogSuccess},
			{Text: "昨天 21:15  余烬守望 › macOS 构建失败：go.mod 要求 nsgo v0.3.4，默认引擎是 v0.5.0", Level: LogError},
		},
		pluginsByID:    map[string]*registeredPlugin{},
		catalogPlugins: defaultCatalogPlugins(),
		pluginsTab:     "installed",
	}

	if opts.PluginsDir != "" {
		l.cfg.PluginsDir = opts.PluginsDir
	}

	// Merge any saved projects from launcher.yaml that are not already in the seeded list.
	if len(cfg.Projects) > 0 {
		for _, sp := range cfg.Projects {
			if l.findProjectLocked(sp.ID) == nil {
				tgts := make([]TargetBuildState, 0, len(sp.Targets))
				for _, t := range sp.Targets {
					tgts = append(tgts, TargetBuildState{Target: t, Status: BuildNone, Detail: "还没有构建过"})
				}
				if len(tgts) == 0 {
					tgts = []TargetBuildState{{Target: TargetWeb, Status: BuildNone, Detail: "还没有构建过"}}
				}
				l.projects = append(l.projects, Project{
					ID:          sp.ID,
					Kind:        sp.Kind.Effective(),
					AppID:       sp.AppID,
					Name:        sp.Name,
					Repo:        sp.Repo,
					Path:        sp.Path,
					Engine:      sp.Engine,
					SDK:         sp.SDK,
					Version:     sp.Version,
					DevTarget:   sp.DevTarget,
					UpgradeKind: "none",
					BuildStatus: BuildNone,
					BuildText:   "尚未构建",
					BuildWhen:   "已保存",
					AccentColor: 0x3B82F6,
					Targets:     tgts,
				})
			}
		}
	}
	// Apply persisted favorites.
	if len(cfg.FavoriteGames) > 0 {
		favSet := map[string]bool{}
		for _, f := range cfg.FavoriteGames {
			favSet[f] = true
		}
		for i := range l.games {
			l.games[i].Favorite = favSet[l.games[i].Title]
		}
	}

	// Register bundled first-party plugins, caller-supplied Go plugins, persisted catalog/local plugins, and scan pluginsDir.
	if !opts.DisableBuiltinPlugins {
		for _, bp := range DefaultBuiltinPlugins() {
			_ = l.RegisterPlugin(bp)
		}
	}
	for _, gp := range opts.Plugins {
		_ = l.RegisterPlugin(gp)
	}
	// Restore saved catalog and local plugins from launcher.yaml.
	savedPlugins := slices.Clone(cfg.Plugins)
	for _, sp := range savedPlugins {
		if _, exists := l.pluginsByID[sp.ID]; exists {
			continue
		}
		switch sp.Source {
		case PluginSourceCatalog:
			for _, cp := range l.catalogPlugins {
				if cp.ID == sp.ID && cp.build != nil {
					p := cp.build()
					p.Source = PluginSourceCatalog
					p.DefaultEnabled = sp.Enabled
					_ = l.RegisterPlugin(p)
					break
				}
			}
		case PluginSourceLocal:
			if sp.Path != "" {
				if insp, err := InspectPluginDir(sp.Path); err == nil {
					p := pluginFromInspection(insp)
					p.DefaultEnabled = sp.Enabled
					_ = l.RegisterPlugin(p)
				}
			}
		}
	}
	if opts.PluginsDir != "" {
		_ = l.DiscoverPlugins(opts.PluginsDir)
	} else if cfg.PluginsDir != "" {
		_ = l.DiscoverPlugins(cfg.PluginsDir)
	}
	return l
}

func mergeDefaultConfig(in *Config) *Config {
	def := DefaultConfig()
	if in == nil {
		return def
	}
	out := *in
	if out.Version == 0 {
		out.Version = ConfigVersion
	}
	if out.Language == "" {
		out.Language = def.Language
	}
	if out.StartPage == "" {
		out.StartPage = def.StartPage
	}
	if out.DefaultEngine == "" {
		out.DefaultEngine = def.DefaultEngine
	}
	if out.UpdateChannel == "" {
		out.UpdateChannel = def.UpdateChannel
	}
	if out.EngineDir == "" {
		out.EngineDir = def.EngineDir
	}
	if len(out.DefaultTargets) == 0 {
		out.DefaultTargets = def.DefaultTargets
	}
	if out.ParallelJobs == "" {
		out.ParallelJobs = def.ParallelJobs
	}
	if out.KilnPreviewSize == "" {
		out.KilnPreviewSize = def.KilnPreviewSize
	}
	if out.KilnAntialias == "" {
		out.KilnAntialias = def.KilnAntialias
	}
	if out.BandwidthLimit == "" {
		out.BandwidthLimit = def.BandwidthLimit
	}
	if out.GamesDir == "" {
		out.GamesDir = def.GamesDir
	}
	if out.ProfileName == "" {
		out.ProfileName = def.ProfileName
	}
	if out.ProfileEmail == "" {
		out.ProfileEmail = def.ProfileEmail
	}
	return &out
}

func targetsToMap(targets []TargetPlatform) map[TargetPlatform]bool {
	m := make(map[TargetPlatform]bool, len(AllPlatforms))
	for _, p := range AllPlatforms {
		m[p.ID] = false
	}
	for _, t := range targets {
		m[t] = true
	}
	return m
}

// Subscribe registers fn to run whenever launcher state changes, and returns an unsubscribe function.
func (l *Launcher) Subscribe(fn func()) func() {
	l.mu.Lock()
	l.subs = append(l.subs, fn)
	idx := len(l.subs) - 1
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		if idx < len(l.subs) {
			l.subs[idx] = nil
		}
		l.mu.Unlock()
	}
}

func (l *Launcher) bumpLocked() []func() {
	l.rev++
	out := make([]func(), 0, len(l.subs))
	for _, fn := range l.subs {
		if fn != nil {
			out = append(out, fn)
		}
	}
	return out
}

func (l *Launcher) notify(subs []func()) {
	for _, fn := range subs {
		fn()
	}
}

func (l *Launcher) persistLocked() {
	if l.configPath == "" {
		return
	}
	cfg := *l.cfg
	var favs []string
	for _, g := range l.games {
		if g.Favorite {
			favs = append(favs, g.Title)
		}
	}
	cfg.FavoriteGames = favs
	var saved []SavedProject
	for _, p := range l.projects {
		var tgts []TargetPlatform
		for _, t := range p.Targets {
			tgts = append(tgts, t.Target)
		}
		saved = append(saved, SavedProject{
			ID:        p.ID,
			Kind:      p.Kind,
			AppID:     p.AppID,
			Name:      p.Name,
			Path:      p.Path,
			Engine:    p.Engine,
			SDK:       p.SDK,
			Version:   p.Version,
			DevTarget: p.DevTarget,
			Repo:      p.Repo,
			Targets:   tgts,
		})
	}
	cfg.Projects = saved
	_ = SaveConfig(l.configPath, &cfg)
}

func (l *Launcher) now() time.Time {
	if l.hooks.Now != nil {
		return l.hooks.Now()
	}
	return time.Now()
}

func (l *Launcher) nowHM() string {
	return l.now().Format("15:04")
}

// Revision returns the monotonically increasing state revision counter.
func (l *Launcher) Revision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rev
}

// Config returns a copy of the launcher's current configuration.
func (l *Launcher) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return *l.cfg
}

// View returns the active top-level view.
func (l *Launcher) View() View {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.view
}

// PrevView returns the view visited before opening Settings.
func (l *Launcher) PrevView() View {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.prevView
}

func (l *Launcher) closePopoversLocked() {
	l.showUserMenu = false
	l.showNotif = false
	l.showDl = false
	l.kInitOpen = false
}

// Navigate switches the active top-level view and dismisses open popovers/modals.
func (l *Launcher) Navigate(v View) {
	if !v.Valid() {
		return
	}
	l.mu.Lock()
	if l.view != ViewSettings {
		l.prevView = l.view
	}
	l.view = v
	l.showUserMenu = false
	l.showNew = false
	l.showImport = false
	l.showInstallPlugin = false
	l.showCmd = false
	l.showPublish = false
	l.showNotif = false
	l.showDl = false
	l.kInitOpen = false
	l.confirmRemoveID = ""
	l.confirmUninstallPlugin = ""
	if v != ViewDemos {
		l.demoOpenID = ""
	}
	if v != ViewLibrary {
		l.openGameTitle = ""
	}
	if v != ViewPluginHost {
		l.activePluginViewID = ""
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventViewChanged, View: v})
}

// LeaveSettings returns from Settings to the previous view.
func (l *Launcher) LeaveSettings() {
	l.mu.Lock()
	target := l.prevView
	if !target.Valid() || target == ViewSettings {
		target = ViewHome
	}
	l.view = target
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseOverlays dismisses any open modal, popover, or command palette (e.g. on Escape).
func (l *Launcher) CloseOverlays() bool {
	l.mu.Lock()
	changed := l.showCmd || l.showNew || l.showImport || l.showInstallPlugin || l.showPublish || l.showNotif || l.showUserMenu || l.showDl || l.kInitOpen
	l.showCmd = false
	l.showNew = false
	l.showImport = false
	l.showInstallPlugin = false
	l.showPublish = false
	l.showNotif = false
	l.showUserMenu = false
	l.showDl = false
	l.kInitOpen = false
	if !changed {
		l.mu.Unlock()
		return false
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return true
}

// Flash displays a transient status toast message.
func (l *Launcher) Flash(msg string) {
	l.mu.Lock()
	l.toast = msg
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ClearToast clears the active toast message.
func (l *Launcher) ClearToast() {
	l.mu.Lock()
	l.toast = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// Toast returns the currently visible toast message, or "".
func (l *Launcher) Toast() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.toast
}

// Language returns the active UI language.
func (l *Launcher) Language() Language {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.Language
}

// SetLanguage updates the active UI language and persists launcher.yaml.
func (l *Launcher) SetLanguage(lang Language) {
	if !lang.Valid() {
		return
	}
	l.mu.Lock()
	l.cfg.Language = lang
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// Projects returns a snapshot of all workspace projects.
func (l *Launcher) Projects() []Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Project, len(l.projects))
	copy(out, l.projects)
	return out
}

// PinnedProjects returns projects pinned to the left sidebar.
func (l *Launcher) PinnedProjects() []Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Project
	for _, p := range l.projects {
		if p.Pinned {
			out = append(out, p)
		}
	}
	return out
}

func (l *Launcher) findProjectLocked(id string) *Project {
	for i := range l.projects {
		if l.projects[i].ID == id {
			return &l.projects[i]
		}
	}
	return nil
}

// OpenProjectDetail navigates to the Project Detail page for id.
func (l *Launcher) OpenProjectDetail(id string) {
	l.mu.Lock()
	if l.findProjectLocked(id) != nil {
		l.openProjID = id
	}
	l.view = ViewProject
	l.showUserMenu = false
	l.showNotif = false
	l.showDl = false
	l.showCmd = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventProjectOpened, ProjectID: id})
}

// SelectedProject returns the project currently shown on the Project Detail page.
func (l *Launcher) SelectedProject() Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p := l.findProjectLocked(l.openProjID); p != nil {
		return *p
	}
	if len(l.projects) > 0 {
		return l.projects[0]
	}
	return Project{}
}

// OpenProjectInEditor opens the project in the NSGo Game Editor.
func (l *Launcher) OpenProjectInEditor(id string) {
	l.mu.Lock()
	p := l.findProjectLocked(id)
	if p == nil {
		l.mu.Unlock()
		return
	}
	was := p.EditorOpened
	p.EditorOpened = true
	name := p.Name
	dir := p.Path
	openFn := l.hooks.OpenEditor
	if was {
		l.toast = name + " 的编辑器窗口已在前台"
	} else {
		l.toast = "已用 NSGo Game 编辑器打开 " + name
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	if !was && openFn != nil {
		_ = openFn(dir)
	}
}

// WorkspaceFilter returns the active Workspace filter ("all", "game", or "app").
func (l *Launcher) WorkspaceFilter() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.workspaceFilter == "" {
		return "all"
	}
	return l.workspaceFilter
}

// SetWorkspaceFilter filters the Workspace list by project kind ("all", "game", or "app").
func (l *Launcher) SetWorkspaceFilter(f string) {
	switch f {
	case "all", "game", "app":
	default:
		f = "all"
	}
	l.mu.Lock()
	l.workspaceFilter = f
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// FilteredProjects returns workspace projects matching the active WorkspaceFilter.
func (l *Launcher) FilteredProjects() []Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.workspaceFilter
	if f == "" || f == "all" {
		out := make([]Project, len(l.projects))
		copy(out, l.projects)
		return out
	}
	var out []Project
	for _, p := range l.projects {
		k := p.Kind.Effective()
		if (f == "game" && k == ProjectKindGame) || (f == "app" && k == ProjectKindApp) {
			out = append(out, p)
		}
	}
	return out
}

// ToggleAppDev starts or stops `go tool nsgo dev` for a standalone NSGo App project.
func (l *Launcher) ToggleAppDev(id string) {
	l.mu.Lock()
	p := l.findProjectLocked(id)
	if p == nil {
		l.mu.Unlock()
		return
	}
	target := p.DevTarget
	if target == "" {
		target = "native"
	}
	name := p.Name
	dir := p.Path
	wasRunning := p.DevRunning
	p.DevRunning = !wasRunning
	devFn := l.hooks.RunAppDev
	if wasRunning {
		l.toast = name + l.trLocked(" 开发预览已停止", " dev preview stopped")
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  [nsgo dev] stopped %s", l.nowHM(), name),
			Level: LogInfo,
		})
	} else {
		l.toast = fmt.Sprintf("%s %s (%s)", l.trLocked("正在运行", "Running"), name, target)
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  $ go tool nsgo dev -target %s   (%s)", l.nowHM(), target, p.Repo),
			Level: LogSuccess,
		})
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	if !wasRunning && devFn != nil {
		_ = devFn(dir, target, l.AppendLog)
	}
}

// RunAppCheck runs `go tool nsgo check` for an NSGo App project and streams output to the log drawer.
func (l *Launcher) RunAppCheck(id string) {
	l.mu.Lock()
	p := l.findProjectLocked(id)
	if p == nil {
		l.mu.Unlock()
		return
	}
	name := p.Name
	dir := p.Path
	repo := p.Repo
	checkFn := l.hooks.RunAppCheck
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  $ go tool nsgo check   (%s)", l.nowHM(), repo),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	if checkFn != nil {
		if err := checkFn(dir, l.AppendLog); err != nil {
			l.AppendLog(LogError, fmt.Sprintf("%s: nsgo check failed: %v", name, err))
			l.Flash(name + l.tr("：nsgo check 发现问题，请查看日志", ": nsgo check failed; see logs"))
			return
		}
	}
	l.AppendLog(LogSuccess, fmt.Sprintf("%s: nsgo check ok", name))
	l.Flash(name + l.tr("：nsgo check 通过", ": nsgo check passed"))
}

// SetProjectDevTarget updates the preferred `nsgo dev -target` for an NSGo App project.
func (l *Launcher) SetProjectDevTarget(id, target string) {
	if !validDevTarget(target) {
		return
	}
	l.mu.Lock()
	p := l.findProjectLocked(id)
	if p == nil {
		l.mu.Unlock()
		return
	}
	p.DevTarget = target
	l.toast = fmt.Sprintf("%s %s %s", p.Name, l.trLocked("开发目标已设为", "dev target set to"), target)
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SwitchProjectEngine locks project id to engineVersion when compatible.
func (l *Launcher) SwitchProjectEngine(projectID, engineVersion string) {
	l.mu.Lock()
	p := l.findProjectLocked(projectID)
	if p == nil {
		l.mu.Unlock()
		return
	}
	compat := l.projectCompatLocked(p, engineVersion)
	if compat == CompatTooOld {
		l.toast = fmt.Sprintf("%s 用到了 %s，不能降到 %s", p.Name, p.SDK, engineVersion)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	oldVer := p.Engine
	p.Engine = engineVersion
	p.UpgradeKind = "switched"
	p.UpgradeNote = "刚从 " + oldVer + " 切换"
	if compat == CompatRisk2 || compat == CompatRisk4 {
		n := "4"
		if compat == CompatRisk2 {
			n = "2"
		}
		l.toast = fmt.Sprintf("%s 已锁定 NSGo %s，有 %s 处 API 需要改，已写进构建日志", p.Name, engineVersion, n)
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     %s 切换到 NSGo %s：检测到 %s 处需要迁移的 API", l.nowHM(), p.Name, engineVersion, n),
			Level: LogAccent,
		})
	} else {
		l.toast = fmt.Sprintf("%s 已锁定 NSGo %s", p.Name, engineVersion)
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventEngineSwitched, ProjectID: projectID, Engine: engineVersion})
}

func (l *Launcher) projectCompatLocked(p *Project, engineVersion string) CompatLevel {
	if p.Engine == engineVersion {
		return CompatCurrent
	}
	if p.Compatibility != nil {
		if c, ok := p.Compatibility[engineVersion]; ok {
			return c
		}
	}
	return CompatOK
}

// ProjectCompat reports compatibility of project p with engineVersion.
func (l *Launcher) ProjectCompat(projectID, engineVersion string) CompatLevel {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.findProjectLocked(projectID)
	if p == nil {
		return CompatOK
	}
	return l.projectCompatLocked(p, engineVersion)
}

// StartBuild builds target of projectID, streaming output into the build log drawer.
// When Hooks.BuildProject is configured and the project directory exists on disk,
// it runs the real command; otherwise it completes a deterministic simulated build.
func (l *Launcher) StartBuild(projectID string, target TargetPlatform) {
	l.mu.Lock()
	if l.buildingProj != "" {
		cur := l.findProjectLocked(l.buildingProj)
		name := ""
		if cur != nil {
			name = cur.Name
		}
		l.toast = "正在构建 " + name + "，完成后再试"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	p := l.findProjectLocked(projectID)
	if p == nil {
		l.mu.Unlock()
		return
	}
	if target == "" {
		if len(p.Targets) > 0 {
			target = p.Targets[0].Target
		} else {
			target = TargetWeb
		}
	}
	l.buildingProj = p.ID
	l.buildingTgt = target
	l.buildPct = 35
	l.showLog = true
	at := l.nowHM()
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ go tool nsgo build -target %s   (%s)", at, PlatformCode(target), p.Repo),
		Level: LogInfo,
	})
	req := BuildRequest{
		ProjectID:   p.ID,
		ProjectName: p.Name,
		ProjectDir:  p.Path,
		Target:      target,
		RunVet:      l.cfg.VetBeforeBuild,
		Jobs:        l.cfg.ParallelJobs,
	}
	buildFn := l.hooks.BuildProject
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	// Try real build if directory exists on disk; otherwise record immediate completion for seeded demo entries.
	ok := true
	errMsg := ""
	if buildFn != nil {
		if _, err := InspectProjectDir(req.ProjectDir); err == nil {
			if err := buildFn(req, l.AppendLog); err != nil {
				ok = false
				errMsg = err.Error()
			}
		}
	}

	l.mu.Lock()
	finishAt := l.nowHM()
	l.buildingProj = ""
	l.buildingTgt = ""
	l.buildPct = 0
	p = l.findProjectLocked(projectID)
	if p != nil {
		rec := BuildRecord{
			ProjectID: p.ID,
			Project:   p.Name,
			Repo:      p.Repo,
			Target:    target,
			OK:        ok,
			At:        "今天 " + finishAt,
			Message:   errMsg,
		}
		p.History = append([]BuildRecord{rec}, p.History...)
		l.buildHistory = append([]BuildRecord{rec}, l.buildHistory...)
		if ok {
			p.BuildStatus = BuildOK
			p.BuildText = PlatformName(target) + " · 构建成功"
			p.BuildWhen = "刚刚 · " + finishAt
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     %s › %s 构建成功", finishAt, p.Name, PlatformName(target)),
				Level: LogSuccess,
			})
			l.toast = p.Name + " › " + PlatformName(target) + " 构建成功"
		} else {
			p.BuildStatus = BuildFailed
			p.BuildText = PlatformName(target) + " · 构建失败"
			p.BuildWhen = "刚刚 · 查看日志"
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     %s › %s 构建失败：%s", finishAt, p.Name, PlatformName(target), errMsg),
				Level: LogError,
			})
			l.toast = p.Name + " › " + PlatformName(target) + " 构建失败"
		}
		foundTgt := false
		for i := range p.Targets {
			if p.Targets[i].Target == target {
				if ok {
					p.Targets[i].Status = BuildOK
					p.Targets[i].Detail = "今天 " + finishAt
				} else {
					p.Targets[i].Status = BuildFailed
					p.Targets[i].Detail = "今天 " + finishAt + " · " + errMsg
				}
				foundTgt = true
				break
			}
		}
		if !foundTgt {
			st := BuildOK
			if !ok {
				st = BuildFailed
			}
			p.Targets = append(p.Targets, TargetBuildState{Target: target, Status: st, Detail: "今天 " + finishAt})
		}
	}
	subs = l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// AppendLog appends one line to the build log drawer.
func (l *Launcher) AppendLog(level LogLevel, text string) {
	l.mu.Lock()
	l.logs = append(l.logs, LogEntry{Text: text, Level: level})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// Logs returns a copy of all build log lines.
func (l *Launcher) Logs() []LogEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LogEntry, len(l.logs))
	copy(out, l.logs)
	return out
}

// ShowLog reports whether the bottom build log drawer is expanded.
func (l *Launcher) ShowLog() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showLog
}

// ToggleLog toggles the bottom build log drawer.
func (l *Launcher) ToggleLog() {
	l.mu.Lock()
	l.showLog = !l.showLog
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// LastBuildSummary returns the text and level for the bottom status bar build summary.
func (l *Launcher) LastBuildSummary() (string, LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buildingProj != "" {
		name := l.buildingProj
		if p := l.findProjectLocked(l.buildingProj); p != nil {
			name = p.Name
		}
		return fmt.Sprintf("构建中 · %s › %s %d%%", name, PlatformName(l.buildingTgt), l.buildPct), LogAccent
	}
	if len(l.buildHistory) > 0 {
		h := l.buildHistory[0]
		if h.OK {
			return fmt.Sprintf("上次构建：%s · %s 成功 · %s", h.Project, PlatformName(h.Target), h.At), LogInfo
		}
		return fmt.Sprintf("上次构建：%s · %s 失败 · %s", h.Project, PlatformName(h.Target), h.At), LogError
	}
	return "上次构建：沙晷 · Windows 成功", LogInfo
}

// RunDoctor executes `go tool nsgo doctor` and opens the build log drawer.
func (l *Launcher) RunDoctor() {
	l.mu.Lock()
	l.showCmd = false
	l.showLog = true
	l.logs = append(l.logs, LogEntry{Text: l.nowHM() + "     $ go tool nsgo doctor", Level: LogInfo})
	docFn := l.hooks.RunDoctor
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if docFn != nil {
		if err := docFn(l.AppendLog); err != nil {
			l.AppendLog(LogError, "doctor: "+err.Error())
		} else {
			l.AppendLog(LogSuccess, "nsgo doctor 检查完成")
		}
	}
}

// --- New Project Modal ---

// OpenNewProject opens the New Project dialog pre-selecting tplID (or the default template).
// If tplID names an NSGo App template, the dialog automatically switches to NSGo App mode.
func (l *Launcher) OpenNewProject(tplID string) {
	l.mu.Lock()
	kind := ProjectKindGame
	if tplID != "" {
		for _, at := range l.appTemplates {
			if at.ID == tplID {
				kind = ProjectKindApp
				break
			}
		}
		l.npTemplate = tplID
	} else if len(l.templates) > 0 {
		l.npTemplate = l.templates[0].ID
	}
	l.npKind = kind
	if kind == ProjectKindApp {
		if l.npName == "" || l.npName == "mygame" {
			l.npName = "myapp"
		}
	} else if l.npName == "" || l.npName == "myapp" {
		l.npName = "mygame"
	}
	l.showNew = true
	l.showCmd = false
	l.showImport = false
	l.showInstallPlugin = false
	l.showPublish = false
	l.showUserMenu = false
	l.showNotif = false
	l.showDl = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenNewApp opens the New Project dialog pre-selected for creating a standalone NSGo App.
func (l *Launcher) OpenNewApp(tplID string) {
	if tplID == "" {
		tplID = "nsgo-go"
	}
	l.OpenNewProject(tplID)
}

// NewProjectKind returns whether the New Project dialog is creating a game or an NSGo App.
func (l *Launcher) NewProjectKind() ProjectKind {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.npKind.Effective()
}

// SetNewProjectKind switches the New Project dialog between ProjectKindGame and ProjectKindApp.
func (l *Launcher) SetNewProjectKind(k ProjectKind) {
	if !k.Valid() {
		return
	}
	l.mu.Lock()
	l.npKind = k
	if k == ProjectKindApp {
		if len(l.appTemplates) > 0 {
			l.npTemplate = l.appTemplates[0].ID
		}
		if l.npName == "" || l.npName == "mygame" {
			l.npName = "myapp"
		}
	} else {
		if len(l.templates) > 0 {
			l.npTemplate = l.templates[0].ID
		}
		if l.npName == "" || l.npName == "myapp" {
			l.npName = "mygame"
		}
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// NewProjectAppID returns the bundle ID input in the New Project dialog (for NSGo Apps).
func (l *Launcher) NewProjectAppID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.npAppID
}

// SetNewProjectAppID updates the bundle ID input in the New Project dialog.
func (l *Launcher) SetNewProjectAppID(id string) {
	l.mu.Lock()
	l.npAppID = id
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// NewProjectCommand returns the preview CLI command shown at the bottom of the New Project modal.
func (l *Launcher) NewProjectCommand() string {
	l.mu.Lock()
	kind := l.npKind.Effective()
	name := strings.TrimSpace(l.npName)
	tplID := l.npTemplate
	initTpl := "go"
	for _, at := range l.appTemplates {
		if at.ID == tplID {
			if at.InitTemplate != "" {
				initTpl = at.InitTemplate
			}
			break
		}
	}
	l.mu.Unlock()
	if name == "" {
		if kind == ProjectKindApp {
			name = "myapp"
		} else {
			name = "mygame"
		}
	}
	if kind == ProjectKindApp {
		return fmt.Sprintf("go run github.com/nsgo-dev/nsgo/cmd/nsgo@latest init -template %s %s", initTpl, name)
	}
	return fmt.Sprintf("go run github.com/nsgo-dev/game/cmd/game@latest new %s -template %s", name, tplID)
}

// CloseNewProject closes the New Project modal.
func (l *Launcher) CloseNewProject() {
	l.mu.Lock()
	l.showNew = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowNewProject reports whether the New Project modal is open.
func (l *Launcher) ShowNewProject() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showNew
}

// NewProjectState returns a snapshot of the New Project modal form fields.
func (l *Launcher) NewProjectState() (tpl, name, path, engine string, targets map[TargetPlatform]bool, git bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tgts := make(map[TargetPlatform]bool, len(l.npTargets))
	for k, v := range l.npTargets {
		tgts[k] = v
	}
	eng := l.npEngine
	if eng == "" {
		eng = l.defaultEngineVersionLocked()
	}
	return l.npTemplate, l.npName, l.npPath, eng, tgts, l.npGit
}

// SetNewProjectTemplate sets the selected template in the New Project modal.
func (l *Launcher) SetNewProjectTemplate(id string) {
	l.mu.Lock()
	l.npTemplate = id
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewProjectName sets the project name in the New Project modal.
func (l *Launcher) SetNewProjectName(name string) {
	l.mu.Lock()
	l.npName = name
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewProjectPath sets the parent directory in the New Project modal.
func (l *Launcher) SetNewProjectPath(path string) {
	l.mu.Lock()
	l.npPath = path
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetNewProjectEngine sets the locked engine version in the New Project modal.
func (l *Launcher) SetNewProjectEngine(version string) {
	l.mu.Lock()
	l.npEngine = version
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleNewProjectTarget toggles a build target checkbox in the New Project modal.
func (l *Launcher) ToggleNewProjectTarget(t TargetPlatform) {
	l.mu.Lock()
	l.npTargets[t] = !l.npTargets[t]
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleNewProjectGit toggles Git initialization in the New Project modal.
func (l *Launcher) ToggleNewProjectGit() {
	l.mu.Lock()
	l.npGit = !l.npGit
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CreateProject validates the New Project modal form, optionally scaffolds on disk via Hooks.CreateProject,
// adds the new project to the workspace, and opens its Project Detail page.
func (l *Launcher) CreateProject() error {
	l.mu.Lock()
	name := strings.TrimSpace(l.npName)
	if name == "" {
		l.toast = "先填项目名称"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("project name is required")
	}
	if !reProjectName.MatchString(name) {
		l.toast = "项目名称只能用字母、数字、中文、- 和 _"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("invalid project name %q", name)
	}
	for _, p := range l.projects {
		if p.Name == name {
			l.toast = "已经有叫 " + name + " 的项目了"
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return fmt.Errorf("project %q already exists", name)
		}
	}
	kind := l.npKind.Effective()
	tpl := l.templates[0]
	allTpls := make([]Template, 0, len(l.templates)+len(l.appTemplates))
	allTpls = append(allTpls, l.templates...)
	allTpls = append(allTpls, l.appTemplates...)
	for _, id := range l.pluginOrder {
		if slot := l.pluginsByID[id]; slot != nil && slot.enabled {
			allTpls = append(allTpls, slot.plugin.Templates...)
		}
	}
	for _, t := range allTpls {
		if t.ID == l.npTemplate {
			tpl = t
			if t.Kind == ProjectKindApp {
				kind = ProjectKindApp
			}
			break
		}
	}
	var tgts []TargetBuildState
	var reqTargets []TargetPlatform
	for _, p := range AllPlatforms {
		if l.npTargets[p.ID] {
			tgts = append(tgts, TargetBuildState{Target: p.ID, Status: BuildNone, Detail: "还没有构建过"})
			reqTargets = append(reqTargets, p.ID)
		}
	}
	if len(tgts) == 0 {
		tgts = []TargetBuildState{{Target: TargetWeb, Status: BuildNone, Detail: "还没有构建过"}}
		reqTargets = []TargetPlatform{TargetWeb}
	}
	eng := l.npEngine
	if eng == "" {
		eng = l.defaultEngineVersionLocked()
	}
	parentDir := strings.TrimRight(strings.TrimSpace(l.npPath), `/\`)
	if parentDir == "" {
		parentDir = "~/code"
	}
	appID := strings.TrimSpace(l.npAppID)
	if kind == ProjectKindApp && appID == "" {
		slug := strings.ToLower(strings.ReplaceAll(name, " ", ""))
		appID = "dev.example." + slug
	}
	projPath := parentDir + "/" + name
	req := CreateProjectRequest{
		Kind:       kind,
		Name:       name,
		AppID:      appID,
		ParentDir:  parentDir,
		TemplateID: tpl.ID,
		Engine:     eng,
		Targets:    reqTargets,
		InitGit:    l.npGit,
	}
	createFn := l.hooks.CreateProject
	l.mu.Unlock()

	if createFn != nil {
		createdDir, err := createFn(req)
		if err != nil {
			l.Flash("创建项目失败：" + err.Error())
			return err
		}
		if createdDir != "" {
			projPath = shortenHome(createdDir)
		}
	}

	l.mu.Lock()
	id := fmt.Sprintf("np-%d", l.now().UnixNano())
	accent := uint32(0x2563EB)
	sdkLabel := "Game v0.3.0"
	devTarget := ""
	if kind == ProjectKindApp {
		accent = 0x10B981
		sdkLabel = "NSGo App"
		devTarget = "native"
	} else if tpl.Category == "3d" {
		accent = 0xF59E0B
	} else if tpl.Category == "net" {
		accent = 0x10B981
	}
	np := Project{
		ID:           id,
		Kind:         kind,
		AppID:        appID,
		Name:         name,
		Repo:         name,
		Path:         projPath,
		Engine:       eng,
		SDK:          sdkLabel,
		Version:      "0.1.0",
		DevTarget:    devTarget,
		TemplateName: tpl.Name,
		UpgradeKind:  "none",
		BuildStatus:  BuildNone,
		BuildText:    "尚未构建",
		BuildWhen:    "刚刚创建 · " + tpl.Name + " 模板",
		AccentColor:  accent,
		Targets:      tgts,
	}
	l.projects = append(l.projects, np)
	l.showNew = false
	l.view = ViewProject
	l.openProjID = id
	if kind == ProjectKindApp {
		l.npName = "myapp"
	} else {
		l.npName = "mygame"
	}
	l.npEngine = ""
	if req.InitGit {
		l.toast = "已创建 " + name + "，并初始化了 Git 仓库"
	} else {
		l.toast = "已创建 " + name
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventProjectCreated, ProjectID: id})
	return nil
}

// --- Import Project Modal ---

// OpenImport opens the Import Project modal and inspects the current import path.
func (l *Launcher) OpenImport() {
	l.mu.Lock()
	l.showImport = true
	l.showNew = false
	l.showCmd = false
	l.showPublish = false
	path := l.importPath
	l.mu.Unlock()
	l.SetImportPath(path)
}

// CloseImport closes the Import Project modal.
func (l *Launcher) CloseImport() {
	l.mu.Lock()
	l.showImport = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowImport reports whether the Import Project modal is open.
func (l *Launcher) ShowImport() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showImport
}

// ImportState returns the import path, discovered inspection metadata, and any error.
func (l *Launcher) ImportState() (string, *ProjectInspection, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.importPath, l.importInspection, l.importErr
}

// SetImportPath updates the folder path in the Import Project dialog and inspects it if it exists on disk.
func (l *Launcher) SetImportPath(path string) {
	insp, err := InspectProjectDir(path)
	l.mu.Lock()
	l.importPath = path
	if err == nil {
		l.importInspection = insp
		l.importErr = ""
	} else if strings.Contains(path, "examples/caverun") {
		// Prototype default preview when the sample path isn't checked out at ~/code.
		l.importInspection = &ProjectInspection{
			Dir:         path,
			Name:        "Cave Run",
			Version:     "0.1.0",
			HasGameYAML: true,
			EngineVer:   "v0.5.1-nightly.20261207",
			SDKVer:      "Game (workspace)",
			EngineFrom:  "go.work",
			Targets:     []TargetPlatform{TargetMacOS, TargetWindows, TargetLinux, TargetAndroid, TargetIOS, TargetWeb},
		}
		l.importErr = ""
	} else {
		l.importInspection = nil
		l.importErr = err.Error()
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmImport adds the inspected project to the launcher workspace.
func (l *Launcher) ConfirmImport() {
	l.mu.Lock()
	insp := l.importInspection
	if insp == nil {
		l.toast = "请选择有效的项目文件夹"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	id := strings.ToLower(strings.ReplaceAll(insp.Name, " ", ""))
	if id == "" {
		id = filepath.Base(insp.Dir)
	}
	if l.findProjectLocked(id) != nil {
		l.showImport = false
		l.toast = insp.Name + " 已在工作台中"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	tgts := make([]TargetBuildState, 0, len(insp.Targets))
	for _, t := range insp.Targets {
		tgts = append(tgts, TargetBuildState{Target: t, Status: BuildNone, Detail: "还没有构建过"})
	}
	accent := uint32(0xE67E22)
	if insp.Kind == ProjectKindApp {
		accent = 0x10B981
	}
	l.projects = append(l.projects, Project{
		ID:          id,
		Kind:        insp.Kind.Effective(),
		AppID:       insp.AppID,
		Name:        insp.Name,
		Repo:        filepath.Base(insp.Dir),
		Path:        shortenHome(insp.Dir),
		Engine:      insp.EngineVer,
		SDK:         insp.SDKVer,
		Version:     insp.Version,
		DevTarget:   insp.DevTarget,
		UpgradeKind: "none",
		BuildStatus: BuildNone,
		BuildText:   "尚未构建",
		BuildWhen:   "刚刚导入",
		AccentColor: accent,
		Targets:     tgts,
	})
	l.showImport = false
	l.toast = "已导入 " + insp.Name
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Publish Modal ---

// OpenPublish opens the Publish dialog for projectID.
func (l *Launcher) OpenPublish(projectID string) {
	l.mu.Lock()
	if p := l.findProjectLocked(projectID); p != nil {
		l.pubProjID = p.ID
		l.pubVer = p.Version
	}
	l.showPublish = true
	l.showNew = false
	l.showImport = false
	l.showCmd = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ClosePublish closes the Publish dialog.
func (l *Launcher) ClosePublish() {
	l.mu.Lock()
	l.showPublish = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowPublish reports whether the Publish dialog is open.
func (l *Launcher) ShowPublish() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showPublish
}

// PublishState returns the currently selected project, version, and notes for the Publish modal.
func (l *Launcher) PublishState() (Project, string, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.findProjectLocked(l.pubProjID)
	if p == nil && len(l.projects) > 0 {
		p = &l.projects[0]
	}
	if p == nil {
		return Project{}, l.pubVer, l.pubNotes
	}
	return *p, l.pubVer, l.pubNotes
}

// SetPublishVersion updates the version input in the Publish modal.
func (l *Launcher) SetPublishVersion(ver string) {
	l.mu.Lock()
	l.pubVer = ver
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetPublishNotes updates the release notes in the Publish modal.
func (l *Launcher) SetPublishNotes(notes string) {
	l.mu.Lock()
	l.pubNotes = notes
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmPublish publishes the project to the local Game Library and navigates there.
func (l *Launcher) ConfirmPublish() {
	l.mu.Lock()
	p := l.findProjectLocked(l.pubProjID)
	if p == nil && len(l.projects) > 0 {
		p = &l.projects[0]
	}
	if p == nil {
		l.mu.Unlock()
		return
	}
	if strings.TrimSpace(l.pubVer) != "" {
		p.Version = strings.TrimSpace(l.pubVer)
	}
	found := false
	for i := range l.games {
		if l.games[i].Title == p.Name {
			l.games[i].State = GameInstalled
			l.games[i].Version = p.Version
			l.games[i].Mine = true
			found = true
			break
		}
	}
	if !found {
		l.games = append([]LibraryGame{{
			ID:          p.ID,
			Title:       p.Name,
			Description: "已发布到本地游戏库的项目。",
			Developer:   l.cfg.ProfileName,
			Repo:        p.Repo,
			Engine:      "NSGo " + p.Engine,
			Platforms:   "Web · Windows · macOS",
			Version:     p.Version,
			Mine:        true,
			State:       GameInstalled,
			AccentColor: p.AccentColor,
		}}, l.games...)
	}
	l.showPublish = false
	l.view = ViewLibrary
	l.libTab = "mine"
	l.openGameTitle = ""
	l.justPublished = p.Name
	l.toast = p.Name + " 已发布到本地游戏库"
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Engines View ---

// Engines returns all installed NSGo engines.
func (l *Launcher) Engines() []EngineInstall {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]EngineInstall, len(l.engines))
	copy(out, l.engines)
	return out
}

// DefaultEngineID returns the ID of the default installed engine.
func (l *Launcher) DefaultEngineID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.DefaultEngine
}

func (l *Launcher) defaultEngineVersionLocked() string {
	for _, e := range l.engines {
		if e.ID == l.cfg.DefaultEngine {
			return e.Version
		}
	}
	if len(l.engines) > 0 {
		return l.engines[0].Version
	}
	return "v0.5.0"
}

// DefaultEngineVersion returns the version string of the default installed engine.
func (l *Launcher) DefaultEngineVersion() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.defaultEngineVersionLocked()
}

// SetDefaultEngine sets engineID as the default engine for new projects.
func (l *Launcher) SetDefaultEngine(engineID string) {
	l.mu.Lock()
	for _, e := range l.engines {
		if e.ID == engineID {
			l.cfg.DefaultEngine = e.ID
			l.toast = "新项目默认引擎已改为 NSGo " + e.Version
			l.persistLocked()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}
	l.mu.Unlock()
}

// EngineUsers returns the names of projects currently locked to engineVersion.
func (l *Launcher) EngineUsers(engineVersion string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var names []string
	for _, p := range l.projects {
		if p.Engine == engineVersion {
			names = append(names, p.Name)
		}
	}
	return names
}

// RemoveEngine implements the two-step uninstall/remove confirmation for a non-default engine.
func (l *Launcher) RemoveEngine(engineID string) {
	l.mu.Lock()
	if engineID == l.cfg.DefaultEngine {
		l.mu.Unlock()
		return
	}
	idx := -1
	for i, e := range l.engines {
		if e.ID == engineID {
			idx = i
			break
		}
	}
	if idx < 0 {
		l.mu.Unlock()
		return
	}
	eng := l.engines[idx]
	if l.confirmRemoveID != engineID {
		l.confirmRemoveID = engineID
		var users []string
		for _, p := range l.projects {
			if p.Engine == eng.Version {
				users = append(users, p.Name)
			}
		}
		if len(users) > 0 {
			l.toast = strings.Join(users, "、") + " 锁定了这个版本，卸载后打开时需要重新下载"
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.confirmRemoveID = ""
	l.engines = slices.Delete(l.engines, idx, idx+1)
	if eng.IsLocal {
		l.localAdded = false
		l.toast = "已移除本地源码引擎 " + eng.Version
	} else {
		l.toast = "已卸载 NSGo " + eng.Version
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmingRemoveEngineID returns the engine ID awaiting second-click uninstall confirmation.
func (l *Launcher) ConfirmingRemoveEngineID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.confirmRemoveID
}

// AddLocalEngine registers a local NSGo source checkout build.
func (l *Launcher) AddLocalEngine() {
	l.mu.Lock()
	if l.localAdded {
		l.toast = "本地构建已经添加"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.localAdded = true
	l.engines = append(l.engines, EngineInstall{
		ID:      "local",
		Channel: "Local",
		Version: "main@93838ce",
		Path:    "~/code/nsgo",
		IsLocal: true,
	})
	l.toast = "已添加本地构建 ~/code/nsgo（main@93838ce）"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// LocalEngineAdded reports whether a local NSGo source checkout has been added.
func (l *Launcher) LocalEngineAdded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.localAdded
}

// EngineChannel returns the active tab in the Available Releases list.
func (l *Launcher) EngineChannel() ReleaseChannel {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.engChannel
}

// SetEngineChannel selects the active channel tab in the Available Releases list.
func (l *Launcher) SetEngineChannel(ch ReleaseChannel) {
	if !ch.Valid() {
		return
	}
	l.mu.Lock()
	l.engChannel = ch
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// AvailableReleases returns the downloadable releases for ch.
func (l *Launcher) AvailableReleases(ch ReleaseChannel) []AvailableRelease {
	l.mu.Lock()
	defer l.mu.Unlock()
	list := l.available[ch]
	out := make([]AvailableRelease, len(list))
	copy(out, list)
	return out
}

// IsEngineInstalled reports whether an engine with version is currently installed.
func (l *Launcher) IsEngineInstalled(version string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.engines {
		if e.Version == version {
			return true
		}
	}
	return false
}

// InstallRelease installs a release from the Available Releases list.
func (l *Launcher) InstallRelease(r AvailableRelease) {
	l.mu.Lock()
	key := r.Component + " " + r.Version
	for _, e := range l.engines {
		if e.Version == r.Version {
			l.toast = key + " 已经安装"
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}
	chName := map[ReleaseChannel]string{
		ChannelStable:  "Stable",
		ChannelRC:      "RC",
		ChannelBeta:    "Beta",
		ChannelNightly: "Nightly",
	}[r.Channel]
	l.engines = append(l.engines, EngineInstall{
		ID:      key,
		Channel: chName,
		Version: r.Version,
		Path:    strings.TrimRight(l.cfg.EngineDir, "/") + "/" + r.Version,
	})
	l.dlDone = append([]DownloadRecord{{Name: key, At: l.nowHM()}}, l.dlDone...)
	l.toast = key + " 安装完成"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RecheckCompatibility re-evaluates the project compatibility matrix.
func (l *Launcher) RecheckCompatibility() {
	l.mu.Lock()
	l.rechecking = false
	l.rechecked = true
	l.toast = fmt.Sprintf("兼容性已重新检查：%d 个项目，结果没有变化", len(l.projects))
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RecheckedCompatibility reports whether compatibility was recently rechecked.
func (l *Launcher) RecheckedCompatibility() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rechecked
}

// ToggleEngineTarget toggles a build target module checkbox on the Engine page.
func (l *Launcher) ToggleEngineTarget(t TargetPlatform) {
	l.mu.Lock()
	l.engTargets[t] = !l.engTargets[t]
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// EngineTargetInstalled reports whether target t is installed in the Engine target modules list.
func (l *Launcher) EngineTargetInstalled(t TargetPlatform) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.engTargets[t]
}

// ToggleBetaWatch toggles the Beta channel release subscription.
func (l *Launcher) ToggleBetaWatch() {
	l.mu.Lock()
	l.betaWatch = !l.betaWatch
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// BetaWatched reports whether Beta notifications are subscribed.
func (l *Launcher) BetaWatched() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.betaWatch
}

// SetUpdateChannel updates the launcher's minimum release notification channel.
func (l *Launcher) SetUpdateChannel(ch ReleaseChannel) {
	if !ch.Valid() {
		return
	}
	l.mu.Lock()
	l.cfg.UpdateChannel = ch
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetEngineDir updates the installed engine directory path.
func (l *Launcher) SetEngineDir(dir string) {
	l.mu.Lock()
	l.cfg.EngineDir = dir
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Kiln 3D Modeling Workspace ---

// KilnState summarizes the active Kiln viewport and inspector state.
type KilnState struct {
	ScenePath    string
	Nodes        []KilnNode
	SelectedNode KilnNode
	IsolateKey   string
	Shading      string
	Camera       string
	Azimuth      int
	Skeleton     bool
	Frame        int
	Playing      bool
	Materials    []KilnMaterial
	SelectedMat  KilnMaterial
	CheckFixed   bool
	Outputs      []KilnOutput
	InitMenuOpen bool
	OverlayText  string
	CommandText  string
	TimelineOff  bool
}

// Kiln returns a snapshot of the Kiln 3D workspace state.
func (l *Launcher) Kiln() KilnState {
	l.mu.Lock()
	defer l.mu.Unlock()
	sel := l.kilnNodes[0]
	for _, n := range l.kilnNodes {
		if n.ID == l.kilnSel {
			sel = n
			break
		}
	}
	isoKey := ""
	if l.kilnIsolate {
		isoKey = sel.Isolate
	}
	staticMode := isoKey != "" || l.kilnCamera == "orbit" || l.kilnShading == "wire" || l.kilnSkeleton
	var overlay, cmd string
	switch {
	case isoKey != "":
		overlay = "隔离：" + isoKey + "（含子对象）· 第 7 帧"
		cmd = "kiln render -isolate " + isoKey + " -frame-object " + isoKey
	case l.kilnCamera == "orbit":
		overlay = fmt.Sprintf("环绕 · 方位角 %d° · 仰角 12°", l.kilnAzimuth)
		cmd = fmt.Sprintf("kiln render -orbit %d,12", l.kilnAzimuth)
	case l.kilnSkeleton:
		overlay = "cam · 骨骼 + 网格 · 第 7 帧"
		cmd = "kiln render -grid -skeleton"
	case l.kilnShading == "wire":
		overlay = "cam · 线框 · 第 7 帧"
		cmd = "kiln render -wireframe"
	default:
		overlay = fmt.Sprintf("cam · 35° · 第 %d / 24 帧", l.kilnFrame)
		if l.kilnShading == "lit" {
			cmd = fmt.Sprintf("kiln render -frame %d", l.kilnFrame)
		} else {
			cmd = fmt.Sprintf("kiln render -frame %d -shading %s", l.kilnFrame, l.kilnShading)
		}
	}
	mat := l.kilnMaterials[0]
	for _, m := range l.kilnMaterials {
		if m.ID == l.kilnMatSel {
			mat = m
			break
		}
	}
	nodes := make([]KilnNode, len(l.kilnNodes))
	copy(nodes, l.kilnNodes)
	mats := make([]KilnMaterial, len(l.kilnMaterials))
	copy(mats, l.kilnMaterials)
	outs := make([]KilnOutput, len(l.kilnOutputs))
	copy(outs, l.kilnOutputs)
	return KilnState{
		ScenePath:    l.kilnScenePath,
		Nodes:        nodes,
		SelectedNode: sel,
		IsolateKey:   isoKey,
		Shading:      l.kilnShading,
		Camera:       l.kilnCamera,
		Azimuth:      l.kilnAzimuth,
		Skeleton:     l.kilnSkeleton,
		Frame:        l.kilnFrame,
		Playing:      l.kilnPlaying,
		Materials:    mats,
		SelectedMat:  mat,
		CheckFixed:   l.kilnFixed,
		Outputs:      outs,
		InitMenuOpen: l.kInitOpen,
		OverlayText:  overlay,
		CommandText:  cmd,
		TimelineOff:  staticMode,
	}
}

// SelectKilnNode selects a node in the Kiln outliner and isolates it if it defines an isolate target.
func (l *Launcher) SelectKilnNode(id string) {
	l.mu.Lock()
	l.kilnSel = id
	l.kilnIsolate = false
	for _, n := range l.kilnNodes {
		if n.ID == id && n.Isolate != "" {
			l.kilnIsolate = true
			break
		}
	}
	l.kilnCamera = "scene"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ExitKilnIsolate exits object isolation in the Kiln viewport.
func (l *Launcher) ExitKilnIsolate() {
	l.mu.Lock()
	l.kilnIsolate = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetKilnShading switches the Kiln viewport shading mode ("lit", "clay", "normal", "wire").
func (l *Launcher) SetKilnShading(mode string) {
	l.mu.Lock()
	l.kilnShading = mode
	l.kilnIsolate = false
	l.kilnSkeleton = false
	l.kilnCamera = "scene"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetKilnCamera switches between "scene" and "orbit" camera modes.
func (l *Launcher) SetKilnCamera(mode string) {
	l.mu.Lock()
	l.kilnCamera = mode
	l.kilnIsolate = false
	l.kilnSkeleton = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// StepKilnOrbit rotates the Kiln orbit camera azimuth by deltaDeg (snapped to 30-degree increments).
func (l *Launcher) StepKilnOrbit(deltaDeg int) {
	l.mu.Lock()
	az := ((l.kilnAzimuth+deltaDeg)%360 + 360) % 360
	l.kilnAzimuth = (az / 30) * 30
	l.kilnCamera = "orbit"
	l.kilnIsolate = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleKilnSkeleton toggles the skeleton + grid overlay in the Kiln viewport.
func (l *Launcher) ToggleKilnSkeleton() {
	l.mu.Lock()
	l.kilnSkeleton = !l.kilnSkeleton
	l.kilnIsolate = false
	l.kilnCamera = "scene"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetKilnFrame seeks the Kiln timeline to frame (clamped to 1..24).
func (l *Launcher) SetKilnFrame(frame int) {
	if frame < 1 {
		frame = 1
	}
	if frame > 24 {
		frame = 24
	}
	l.mu.Lock()
	l.kilnFrame = frame
	l.kilnPlaying = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleKilnPlay toggles Kiln timeline playback state.
func (l *Launcher) ToggleKilnPlay() {
	l.mu.Lock()
	l.kilnPlaying = !l.kilnPlaying
	if l.kilnPlaying {
		l.kilnFrame = (l.kilnFrame % 24) + 1
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// AdvanceKilnFrame advances one frame while playing.
func (l *Launcher) AdvanceKilnFrame() {
	l.mu.Lock()
	if !l.kilnPlaying {
		l.mu.Unlock()
		return
	}
	l.kilnFrame = (l.kilnFrame % 24) + 1
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SelectKilnMaterial selects a PBR material in the Kiln inspector.
func (l *Launcher) SelectKilnMaterial(id string) {
	l.mu.Lock()
	l.kilnMatSel = id
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// FixKilnShadowIssue resolves the coarse-shadow diagnostic with -shadow-res 4096.
func (l *Launcher) FixKilnShadowIssue() {
	l.mu.Lock()
	l.kilnFixed = true
	l.kilnFixing = false
	l.logs = append(l.logs, LogEntry{
		Text:  l.nowHM() + "     $ kiln render -shadow-res 4096 → 检查通过（0 个问题）",
		Level: LogSuccess,
	})
	l.toast = "已改用 4096 阴影贴图，重新检查没有问题"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleKilnInitMenu toggles the `kiln init` template dropdown menu.
func (l *Launcher) ToggleKilnInitMenu() {
	l.mu.Lock()
	l.kInitOpen = !l.kInitOpen
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RunKilnInit runs `kiln init <kind>` and logs the created asset path.
func (l *Launcher) RunKilnInit(kind string) {
	l.mu.Lock()
	l.kInitOpen = false
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ kiln init %s → assets/%s/", l.nowHM(), kind, kind),
		Level: LogSuccess,
	})
	l.toast = fmt.Sprintf("kiln init %s：已创建 assets/%s/", kind, kind)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RunKilnOutput runs one of the six Kiln output pipelines and logs the result.
func (l *Launcher) RunKilnOutput(id string) {
	l.mu.Lock()
	idx := -1
	for i := range l.kilnOutputs {
		if l.kilnOutputs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		l.mu.Unlock()
		return
	}
	out := &l.kilnOutputs[idx]
	out.Running = false
	out.Done = true
	out.Progress = 100
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ %s → %s", l.nowHM(), out.Command, out.DoneNote),
		Level: LogSuccess,
	})
	l.toast = out.Label + " 完成：" + out.DoneNote
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Demos View ---

// DemoCategory returns the active filter tab on the Examples page.
func (l *Launcher) DemoCategory() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.demoCat
}

// SetDemoCategory sets the category filter ("全部", "2D", "3D", "性能").
func (l *Launcher) SetDemoCategory(cat string) {
	l.mu.Lock()
	l.demoCat = cat
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// FilteredDemos returns demos matching the active category filter.
func (l *Launcher) FilteredDemos() []Demo {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Demo
	for _, d := range l.demos {
		if l.demoCat == "全部" || d.Category == l.demoCat {
			out = append(out, d)
		}
	}
	return out
}

// OpenDemo opens a demo's interactive preview and source walkthrough at segment seg.
func (l *Launcher) OpenDemo(id string, seg int) {
	l.mu.Lock()
	l.view = ViewDemos
	l.demoOpenID = id
	l.demoSeg = max(0, seg)
	l.demoPaused = false
	l.demoFull = false
	l.showCmd = false
	l.showNotif = false
	l.showUserMenu = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseDemo returns from Demo detail to the Examples grid.
func (l *Launcher) CloseDemo() {
	l.mu.Lock()
	l.demoOpenID = ""
	l.demoFull = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenDemoDetail returns the active Demo detail, segment index, paused state, fullscreen state, and whether one is open.
func (l *Launcher) OpenDemoDetail() (Demo, int, bool, bool, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.demoOpenID == "" {
		return Demo{}, 0, false, false, false
	}
	for _, d := range l.demos {
		if d.ID == l.demoOpenID {
			seg := l.demoSeg
			if seg >= len(d.Segments) {
				seg = len(d.Segments) - 1
			}
			return d, seg, l.demoPaused, l.demoFull, true
		}
	}
	return l.demos[0], 0, l.demoPaused, l.demoFull, true
}

// SetDemoSegment selects a walkthrough segment on the open Demo detail page.
func (l *Launcher) SetDemoSegment(seg int) {
	l.mu.Lock()
	if seg < 0 {
		seg = 0
	}
	l.demoSeg = seg
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleDemoPause pauses or resumes the open Demo preview.
func (l *Launcher) ToggleDemoPause() {
	l.mu.Lock()
	l.demoPaused = !l.demoPaused
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RestartDemo restarts the open Demo preview.
func (l *Launcher) RestartDemo() {
	l.mu.Lock()
	l.demoPaused = false
	title := l.demoOpenID
	for _, d := range l.demos {
		if d.ID == l.demoOpenID {
			title = d.Title
			break
		}
	}
	l.toast = "已从头开始运行 " + title
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleDemoFullscreen toggles preview-only fullscreen mode on the open Demo detail.
func (l *Launcher) ToggleDemoFullscreen() {
	l.mu.Lock()
	l.demoFull = !l.demoFull
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Templates View ---

// TemplateCategory returns the active filter tab on the Templates page.
func (l *Launcher) TemplateCategory() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tplCat
}

// SetTemplateCategory sets the Templates category filter ("all", "2d", "3d", "net", "mobile").
func (l *Launcher) SetTemplateCategory(cat string) {
	l.mu.Lock()
	l.tplCat = cat
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// GameTemplates returns all game starter templates (including plugin-contributed game templates).
func (l *Launcher) GameTemplates() []Template {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Template, len(l.templates))
	copy(out, l.templates)
	for _, id := range l.pluginOrder {
		if slot := l.pluginsByID[id]; slot != nil && slot.enabled {
			for _, t := range slot.plugin.Templates {
				if t.Kind.Effective() == ProjectKindGame {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// AppTemplates returns all standalone NSGo App starter templates (including plugin-contributed app templates).
func (l *Launcher) AppTemplates() []Template {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Template, len(l.appTemplates))
	copy(out, l.appTemplates)
	for _, id := range l.pluginOrder {
		if slot := l.pluginsByID[id]; slot != nil && slot.enabled {
			for _, t := range slot.plugin.Templates {
				if t.Kind == ProjectKindApp {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// AllTemplates returns all registered templates (Game + NSGo App + enabled plugin templates).
func (l *Launcher) AllTemplates() []Template {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Template, 0, len(l.templates)+len(l.appTemplates))
	out = append(out, l.templates...)
	out = append(out, l.appTemplates...)
	for _, id := range l.pluginOrder {
		if slot := l.pluginsByID[id]; slot != nil && slot.enabled {
			out = append(out, slot.plugin.Templates...)
		}
	}
	return out
}

// FilteredTemplates returns templates matching the active Templates category filter.
func (l *Launcher) FilteredTemplates() []Template {
	all := l.AllTemplates()
	l.mu.Lock()
	cat := l.tplCat
	l.mu.Unlock()
	var out []Template
	for _, t := range all {
		switch cat {
		case "all":
			out = append(out, t)
		case "app":
			if t.Kind == ProjectKindApp || t.Category == "app" {
				out = append(out, t)
			}
		case "2d":
			if strings.HasPrefix(t.Tags, "2D") || t.Category == "2d" {
				out = append(out, t)
			}
		case "3d":
			if strings.HasPrefix(t.Tags, "3D") || t.Category == "3d" {
				out = append(out, t)
			}
		case "net":
			if strings.Contains(t.Tags, "联网") || t.Category == "net" {
				out = append(out, t)
			}
		case "mobile":
			if strings.Contains(t.Tags, "移动") || strings.Contains(t.Tags, "竖屏") || strings.Contains(t.Tags, "小游戏") || t.Category == "mobile" {
				out = append(out, t)
			}
		}
	}
	return out
}

// --- Docs View ---

// DocArticles returns all offline documentation articles.
func (l *Launcher) DocArticles() []DocArticle {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]DocArticle, len(l.docs))
	copy(out, l.docs)
	return out
}

// CurrentDoc returns the active documentation article, loading live Markdown excerpt from DocsDir when present.
func (l *Launcher) CurrentDoc() (DocArticle, string, string) {
	l.mu.Lock()
	doc := l.docs[0]
	for _, d := range l.docs {
		if d.ID == l.curDocID {
			doc = d
			break
		}
	}
	docsDir := l.docsDir
	lang := l.cfg.Language
	ver := l.docVer
	toc := l.docTOCSec
	l.mu.Unlock()
	if excerpt := readLiveDocExcerpt(docsDir, lang, doc.File); excerpt != "" && doc.ID != "快速开始" {
		doc.Intro = excerpt
	}
	return doc, ver, toc
}

// SelectDoc switches the active documentation article.
func (l *Launcher) SelectDoc(id string) {
	l.mu.Lock()
	l.curDocID = id
	l.docTOCSec = "s1"
	l.view = ViewDocs
	l.showCmd = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetDocVersion selects the documentation version selector value.
func (l *Launcher) SetDocVersion(ver string) {
	l.mu.Lock()
	l.docVer = ver
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetDocTOC selects the active on-page TOC section ("s1", "s2", "s3").
func (l *Launcher) SetDocTOC(sec string) {
	l.mu.Lock()
	l.docTOCSec = sec
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CopySnippet copies text via Hooks.CopyClipboard and marks key as recently copied.
func (l *Launcher) CopySnippet(key, text string) {
	l.mu.Lock()
	l.copiedTarget = key
	l.toast = "已复制到剪贴板"
	copyFn := l.hooks.CopyClipboard
	subs := l.bumpLocked()
	l.mu.Unlock()
	if copyFn != nil {
		_ = copyFn(text)
	}
	l.notify(subs)
}

// CopiedTarget returns the key of the last copied code block.
func (l *Launcher) CopiedTarget() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.copiedTarget
}

// --- Library View ---

// LibraryTab returns the active filter tab on the Game Library page.
func (l *Launcher) LibraryTab() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.libTab
}

// SetLibraryTab selects the Library filter tab ("all", "installed", "mine", "fav").
func (l *Launcher) SetLibraryTab(tab string) {
	l.mu.Lock()
	l.libTab = tab
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// FilteredGames returns Library games matching the active filter tab.
func (l *Launcher) FilteredGames() []LibraryGame {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []LibraryGame
	for _, g := range l.games {
		switch l.libTab {
		case "all":
			out = append(out, g)
		case "installed":
			if g.State != GameNotInstalled && g.State != GameDownloading && g.State != GamePaused {
				out = append(out, g)
			}
		case "mine":
			if g.Mine {
				out = append(out, g)
			}
		case "fav":
			if g.Favorite {
				out = append(out, g)
			}
		}
	}
	return out
}

// AllGames returns every game in the Library.
func (l *Launcher) AllGames() []LibraryGame {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LibraryGame, len(l.games))
	copy(out, l.games)
	return out
}

// JustPublished returns the title of the most recently published project banner on the Library page.
func (l *Launcher) JustPublished() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.justPublished
}

// OpenGameDetail navigates to the Game Detail page for title.
func (l *Launcher) OpenGameDetail(title string) {
	l.mu.Lock()
	l.view = ViewLibrary
	l.openGameTitle = title
	l.showDl = false
	l.showCmd = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseGameDetail returns from Game Detail to the Library grid.
func (l *Launcher) CloseGameDetail() {
	l.mu.Lock()
	l.openGameTitle = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SelectedGame returns the currently open Game Detail entry and true, or zero and false when viewing the grid.
func (l *Launcher) SelectedGame() (LibraryGame, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.openGameTitle == "" {
		return LibraryGame{}, false
	}
	for _, g := range l.games {
		if g.Title == l.openGameTitle {
			return g, true
		}
	}
	return LibraryGame{}, false
}

// TriggerGameAction advances a Library game's state (play/stop/install/pause/resume/update/web).
func (l *Launcher) TriggerGameAction(title string) {
	l.mu.Lock()
	idx := -1
	for i := range l.games {
		if l.games[i].Title == title {
			idx = i
			break
		}
	}
	if idx < 0 {
		l.mu.Unlock()
		return
	}
	g := &l.games[idx]
	launchFn := l.hooks.LaunchGame
	openURL := l.hooks.OpenURL
	switch g.State {
	case GameInstalled:
		g.State = GameRunning
		l.toast = g.Title + " 已启动"
		gameCopy := *g
		subs := l.bumpLocked()
		l.mu.Unlock()
		if launchFn != nil {
			_ = launchFn(gameCopy)
		}
		l.notify(subs)
		return
	case GameRunning:
		g.State = GameInstalled
		l.toast = g.Title + " 已停止"
	case GameDownloading:
		g.State = GamePaused
		l.toast = "已暂停下载 " + g.Title
	case GamePaused:
		g.State = GameDownloading
		l.toast = "继续下载 " + g.Title
	case GameNotInstalled:
		g.State = GameDownloading
		if g.Progress == 0 {
			g.Progress = 12
		}
		l.toast = "开始下载 " + g.Title
	case GameUpdate:
		g.State = GameInstalled
		l.toast = g.Title + " 已更新到最新版本"
	case GameWeb:
		url := g.WebURL
		if url == "" {
			url = "orbit-academy.nsgo.games"
		}
		l.toast = "已在浏览器中打开 " + url
		subs := l.bumpLocked()
		l.mu.Unlock()
		if openURL != nil {
			_ = openURL(url)
		}
		l.notify(subs)
		return
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// StepDownloads advances all active game downloads by delta percent.
func (l *Launcher) StepDownloads(delta int) {
	if delta <= 0 {
		return
	}
	l.mu.Lock()
	changed := false
	var done []string
	for i := range l.games {
		if l.games[i].State != GameDownloading {
			continue
		}
		changed = true
		l.games[i].Progress += delta
		if l.games[i].Progress >= 100 {
			l.games[i].Progress = 0
			l.games[i].State = GameInstalled
			done = append(done, l.games[i].Title)
			l.dlDone = append([]DownloadRecord{{Name: l.games[i].Title, At: l.nowHM()}}, l.dlDone...)
		}
	}
	if len(done) > 0 {
		l.toast = strings.Join(done, "、") + " 下载完成"
	}
	if !changed {
		l.mu.Unlock()
		return
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleFavorite toggles whether a game is favorited.
func (l *Launcher) ToggleFavorite(title string) {
	l.mu.Lock()
	for i := range l.games {
		if l.games[i].Title == title {
			l.games[i].Favorite = !l.games[i].Favorite
			if l.games[i].Favorite {
				l.toast = "已收藏 " + title
			} else {
				l.toast = "已取消收藏 " + title
			}
			l.persistLocked()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}
	l.mu.Unlock()
}

// --- Profile View ---

// ProfileTab returns the active tab on the Profile page ("works", "activity", "fav").
func (l *Launcher) ProfileTab() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.profileTab
}

// SetProfileTab switches the active Profile tab.
func (l *Launcher) SetProfileTab(tab string) {
	l.mu.Lock()
	l.profileTab = tab
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// StartEditProfile enters inline display-name edit mode on the Profile page.
func (l *Launcher) StartEditProfile() {
	l.mu.Lock()
	l.profileEditing = true
	l.profileDraft = l.cfg.ProfileName
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetProfileDraft updates the draft profile display name.
func (l *Launcher) SetProfileDraft(name string) {
	l.mu.Lock()
	l.profileDraft = name
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SaveProfile saves the edited profile display name and persists launcher.yaml.
func (l *Launcher) SaveProfile() {
	l.mu.Lock()
	name := strings.TrimSpace(l.profileDraft)
	if name == "" {
		name = "Haduki"
	}
	l.cfg.ProfileName = name
	l.profileEditing = false
	l.toast = "资料已保存"
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CancelEditProfile cancels inline profile editing.
func (l *Launcher) CancelEditProfile() {
	l.mu.Lock()
	l.profileEditing = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ProfileEditing reports whether inline profile editing is active and its draft text.
func (l *Launcher) ProfileEditing() (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.profileEditing, l.profileDraft
}

// Activity returns the profile activity feed items.
func (l *Launcher) Activity() []ActivityItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]ActivityItem, len(l.activity))
	copy(out, l.activity)
	return out
}

// --- Settings View ---

// SettingsSection returns the active Settings sidebar section ID.
func (l *Launcher) SettingsSection() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.setSection
}

// SetSettingsSection selects a section on the Settings page.
func (l *Launcher) SetSettingsSection(sec string) {
	l.mu.Lock()
	l.setSection = sec
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OpenAccountSettings navigates directly to Settings -> Account.
func (l *Launcher) OpenAccountSettings() {
	l.mu.Lock()
	if l.view != ViewSettings {
		l.prevView = l.view
	}
	l.view = ViewSettings
	l.setSection = "account"
	l.showUserMenu = false
	l.showNotif = false
	l.showDl = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleSettingSwitch toggles one boolean switch setting by key and persists launcher.yaml.
func (l *Launcher) ToggleSettingSwitch(key string) {
	l.mu.Lock()
	switch key {
	case "autostart":
		l.cfg.AutoStart = !l.cfg.AutoStart
	case "tray":
		l.cfg.MinimizeToTray = !l.cfg.MinimizeToTray
	case "autoupdate":
		l.cfg.AutoUpdateEngine = !l.cfg.AutoUpdateEngine
	case "vet":
		l.cfg.VetBeforeBuild = !l.cfg.VetBeforeBuild
	case "notify":
		l.cfg.NotifyOnBuild = !l.cfg.NotifyOnBuild
	case "kcheck":
		l.cfg.KilnAutoCheck = !l.cfg.KilnAutoCheck
	default:
		l.mu.Unlock()
		return
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleDefaultTarget toggles a target in Settings -> Build -> Default Build Targets.
func (l *Launcher) ToggleDefaultTarget(t TargetPlatform) {
	l.mu.Lock()
	if idx := slices.Index(l.cfg.DefaultTargets, t); idx >= 0 {
		l.cfg.DefaultTargets = slices.Delete(l.cfg.DefaultTargets, idx, idx+1)
	} else {
		l.cfg.DefaultTargets = append(l.cfg.DefaultTargets, t)
	}
	l.npTargets = targetsToMap(l.cfg.DefaultTargets)
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetSettingOption updates one string dropdown setting by key and persists launcher.yaml.
func (l *Launcher) SetSettingOption(key, value string) {
	l.mu.Lock()
	switch key {
	case "startPage":
		l.cfg.StartPage = value
	case "parallelJobs":
		l.cfg.ParallelJobs = value
	case "kilnPreviewSize":
		l.cfg.KilnPreviewSize = value
	case "kilnAntialias":
		l.cfg.KilnAntialias = value
	case "bandwidthLimit":
		l.cfg.BandwidthLimit = value
	default:
		l.mu.Unlock()
		return
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ClearCache clears the simulated download cache.
func (l *Launcher) ClearCache() {
	l.mu.Lock()
	if !l.cachePresent {
		l.toast = "缓存已经是空的"
	} else {
		l.cachePresent = false
		l.toast = "已清理下载缓存，释放 610 MB"
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CacheSizeLabel returns the formatted download cache size.
func (l *Launcher) CacheSizeLabel() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cachePresent {
		return "610 MB"
	}
	return "0 B"
}

// ToggleWizConnect connects or disconnects the Wiz Games publishing integration.
func (l *Launcher) ToggleWizConnect() {
	l.mu.Lock()
	l.cfg.WizConnected = !l.cfg.WizConnected
	if l.cfg.WizConnected {
		l.toast = "已连接 Wiz Games，发布时可以直接上架"
	} else {
		l.toast = "已断开 Wiz Games"
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CheckLauncherUpdate checks for launcher updates in Settings -> About.
func (l *Launcher) CheckLauncherUpdate() {
	l.mu.Lock()
	l.updStatus = "done"
	l.toast = "已是最新版本"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// UpdateCheckStatus returns "idle", "busy", or "done".
func (l *Launcher) UpdateCheckStatus() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.updStatus
}

// --- Account / Sign-in ---

// SignedIn reports whether the user is signed into their NSGo account.
func (l *Launcher) SignedIn() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.signedIn
}

// SignStep returns "" or "wait" while OAuth / email sign-in is pending.
func (l *Launcher) SignStep() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.signStep
}

// SignEmail returns the email typed into the sign-in screen.
func (l *Launcher) SignEmail() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.signEmail
}

// SetSignEmail updates the email input on the sign-in screen.
func (l *Launcher) SetSignEmail(email string) {
	l.mu.Lock()
	l.signEmail = email
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleSignIn signs out when signed in, or signs back in.
func (l *Launcher) ToggleSignIn() {
	l.mu.Lock()
	was := l.signedIn
	l.signedIn = !was
	l.showUserMenu = false
	l.signStep = ""
	if !was {
		l.toast = "已登录为 " + l.cfg.ProfileName
	} else {
		l.toast = "已退出登录"
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SignInWithGitHub completes the GitHub sign-in flow.
func (l *Launcher) SignInWithGitHub() {
	l.mu.Lock()
	l.signedIn = true
	l.signStep = ""
	l.toast = "已用 GitHub 账号 haduki 登录"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SignInWithEmail validates the email and signs in.
func (l *Launcher) SignInWithEmail() error {
	l.mu.Lock()
	m := strings.TrimSpace(l.signEmail)
	if !reEmail.MatchString(m) {
		l.toast = "请输入有效的邮箱地址"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("invalid email %q", m)
	}
	l.signedIn = true
	l.signStep = ""
	l.cfg.ProfileEmail = m
	l.toast = "已登录为 " + m
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return nil
}

// CancelSignIn cancels an in-progress sign-in callback wait.
func (l *Launcher) CancelSignIn() {
	l.mu.Lock()
	l.signStep = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// --- Header & Status Bar Popovers + Command Palette ---

// OpenCommandPalette opens the Ctrl+K command palette with an empty query.
func (l *Launcher) OpenCommandPalette() {
	l.mu.Lock()
	l.showCmd = true
	l.cmdQuery = ""
	l.showNotif = false
	l.showUserMenu = false
	l.showDl = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CloseCommandPalette closes the command palette.
func (l *Launcher) CloseCommandPalette() {
	l.mu.Lock()
	l.showCmd = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowCommandPalette reports whether the command palette is open.
func (l *Launcher) ShowCommandPalette() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showCmd
}

// CommandQuery returns the active search query in the command palette.
func (l *Launcher) CommandQuery() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cmdQuery
}

// SetCommandQuery updates the search query in the command palette.
func (l *Launcher) SetCommandQuery(q string) {
	l.mu.Lock()
	l.cmdQuery = q
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CommandItems returns all command palette entries matching the current query.
func (l *Launcher) CommandItems() []CommandItem {
	l.mu.Lock()
	q := strings.ToLower(strings.TrimSpace(l.cmdQuery))
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	l.mu.Unlock()

	all := []CommandItem{
		{Group: "操作", Label: "新建项目", Hint: "Ctrl N", Run: func() { l.OpenNewProject("starter") }},
		{Group: "操作", Label: "新建 NSGo App", Hint: "nsgo init", Run: func() { l.OpenNewApp("nsgo-go") }},
		{Group: "操作", Label: "切换默认引擎", Hint: "引擎", Run: func() { l.Navigate(ViewEngine) }},
		{Group: "操作", Label: "检查项目兼容性", Hint: "引擎", Run: func() { l.Navigate(ViewEngine) }},
		{Group: "操作", Label: "管理插件", Hint: "插件", Run: func() { l.Navigate(ViewPlugins) }},
		{Group: "操作", Label: "运行 nsgo doctor", Hint: "检查工具链", Run: func() { l.RunDoctor() }},
	}
	for _, pc := range l.PluginCommands() {
		cmd := pc
		hint := cmd.Subtitle
		if hint == "" {
			hint = cmd.PluginID
		}
		all = append(all, CommandItem{
			Group: "插件",
			Label: cmd.Title,
			Hint:  hint,
			Run:   func() { cmd.Run(l) },
		})
	}
	for _, p := range projs {
		pid := p.ID
		grp := "项目"
		hint := p.Repo
		if p.Kind == ProjectKindApp {
			grp = "NSGo App"
			if p.AppID != "" {
				hint = p.AppID
			}
		}
		all = append(all, CommandItem{Group: grp, Label: p.Name, Hint: hint, Run: func() { l.OpenProjectDetail(pid) }})
	}
	all = append(all,
		CommandItem{Group: "Demo", Label: "CryptQuest", Hint: "A* 寻路", Run: func() { l.OpenDemo("cryptquest", 0) }},
		CommandItem{Group: "Demo", Label: "Starburst", Hint: "sprite.Batch", Run: func() { l.OpenDemo("starburst", 0) }},
		CommandItem{Group: "模板", Label: "platformer2d 平台跳跃", Hint: "新建", Run: func() { l.OpenNewProject("platformer2d") }},
		CommandItem{Group: "模板", Label: "survivors2d 类幸存者", Hint: "新建", Run: func() { l.OpenNewProject("survivors2d") }},
		CommandItem{Group: "建模", Label: "kiln render 渲染当前帧", Hint: "pelican.scene.yaml", Run: func() { l.Navigate(ViewKiln) }},
		CommandItem{Group: "建模", Label: "kiln views 多视角", Hint: "pelican.scene.yaml", Run: func() { l.Navigate(ViewKiln) }},
		CommandItem{Group: "文档", Label: "快速开始", Hint: "入门", Run: func() { l.SelectDoc("快速开始") }},
		CommandItem{Group: "文档", Label: "从 Unity 迁移", Hint: "迁移指南", Run: func() { l.SelectDoc("从 Unity 迁移") }},
		CommandItem{Group: "API", Label: "pathfind.AStar", Hint: "pkg/pathfind", Run: func() { l.SelectDoc("寻路") }},
		CommandItem{Group: "API", Label: "sprite.Batch", Hint: "pkg/sprite", Run: func() { l.SelectDoc("精灵与图集") }},
		CommandItem{Group: "API", Label: "particles.Emitter", Hint: "pkg/particles", Run: func() { l.SelectDoc("粒子") }},
		CommandItem{Group: "游戏", Label: "星环学院 网页版", Hint: "orbit-academy.nsgo.games", Run: func() { l.OpenGameDetail("星环学院") }},
	)
	if q == "" {
		return all
	}
	var hits []CommandItem
	for _, item := range all {
		if strings.Contains(strings.ToLower(item.Label), q) ||
			strings.Contains(strings.ToLower(item.Group), q) ||
			strings.Contains(strings.ToLower(item.Hint), q) {
			hits = append(hits, item)
		}
	}
	return hits
}

// ToggleNotifications toggles the Notifications popover.
func (l *Launcher) ToggleNotifications() {
	l.mu.Lock()
	l.showNotif = !l.showNotif
	l.showUserMenu = false
	l.showDl = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowNotifications reports whether the Notifications popover is open.
func (l *Launcher) ShowNotifications() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showNotif
}

// MarkAllNotificationsRead marks every notification read.
func (l *Launcher) MarkAllNotificationsRead() {
	l.mu.Lock()
	l.notifRead = true
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// Notifications returns the current notification entries.
func (l *Launcher) Notifications() []Notification {
	l.mu.Lock()
	read := l.notifRead
	l.mu.Unlock()
	return []Notification{
		{
			ID: "rc3", Title: "NSGo Game v0.4.0-rc.3 发布（RC）", Meta: "12 月 4 日 · 星环学院正在使用", Tone: "accent", Read: read,
			Action: func() { l.MarkAllNotificationsRead(); l.SetEngineChannel(ChannelRC); l.Navigate(ViewEngine) },
		},
		{
			ID: "nightly", Title: "NSGo v0.5.1-nightly.20261207 可以安装", Meta: "12 月 7 日 · Nightly", Tone: "warn", Read: read,
			Action: func() { l.MarkAllNotificationsRead(); l.SetEngineChannel(ChannelNightly); l.Navigate(ViewEngine) },
		},
		{
			ID: "ember-fail", Title: "余烬守望 macOS 构建失败", Meta: "昨天 21:15 · 查看日志", Tone: "fail", Read: read,
			Action: func() {
				l.mu.Lock()
				l.notifRead = true
				l.showNotif = false
				l.showLog = true
				subs := l.bumpLocked()
				l.mu.Unlock()
				l.notify(subs)
			},
		},
		{
			ID: "sandial-ok", Title: "沙晷 Windows 构建成功", Meta: "18:42 · dist/windows_x64/Sandial.exe", Tone: "ok", Read: read,
			Action: func() { l.MarkAllNotificationsRead(); l.Navigate(ViewHome) },
		},
	}
}

// ToggleUserMenu toggles the top-right account menu popover.
func (l *Launcher) ToggleUserMenu() {
	l.mu.Lock()
	l.showUserMenu = !l.showUserMenu
	l.showNotif = false
	l.showDl = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowUserMenu reports whether the account menu popover is open.
func (l *Launcher) ShowUserMenu() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showUserMenu
}

// ToggleDownloads toggles the bottom status bar Downloads popover.
func (l *Launcher) ToggleDownloads() {
	l.mu.Lock()
	l.showDl = !l.showDl
	l.showUserMenu = false
	l.showNotif = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ShowDownloads reports whether the Downloads popover is open.
func (l *Launcher) ShowDownloads() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showDl
}

// ActiveDownloads returns actively downloading/paused games and recently completed downloads.
func (l *Launcher) ActiveDownloads() ([]LibraryGame, []DownloadRecord, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var active []LibraryGame
	for _, g := range l.games {
		if g.State == GameDownloading || g.State == GamePaused {
			active = append(active, g)
		}
	}
	done := make([]DownloadRecord, len(l.dlDone))
	copy(done, l.dlDone)
	if len(done) > 4 {
		done = done[:4]
	}
	status := "没有进行中的下载"
	if len(active) > 0 {
		first := active[0]
		for _, a := range active {
			if a.State == GameDownloading {
				first = a
				break
			}
		}
		prefix := ""
		if first.State == GamePaused {
			prefix = "已暂停 · "
		}
		status = fmt.Sprintf("下载 %s %s%d%%", first.Title, prefix, first.Progress)
		if len(active) > 1 {
			status += fmt.Sprintf(" 等 %d 项", len(active))
		}
	}
	return active, done, status
}

// RevealPath opens path in the OS file manager and shows a status toast.
func (l *Launcher) RevealPath(path string) {
	l.Flash("已在访达中打开 " + path)
	if l.hooks.RevealPath != nil {
		_ = l.hooks.RevealPath(path)
	}
}

// OpenURL opens url in the system browser and shows a status toast.
func (l *Launcher) OpenURL(u string) {
	l.Flash("已在浏览器中打开 " + u)
	if l.hooks.OpenURL != nil {
		_ = l.hooks.OpenURL(u)
	}
}
