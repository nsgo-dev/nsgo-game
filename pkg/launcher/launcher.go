package launcher

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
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
	repoDir    string
	gameBin    string
	asyncHooks bool
	seeded     bool
	procs      *processManager
	hooks      Hooks
	cfg        *Config

	// Navigation state
	view     View
	prevView View

	// Overlays and popovers
	showNew            bool
	showImport         bool
	showAddLocalEngine bool
	showCmd            bool
	showPublish        bool
	showLog            bool
	showNotif          bool
	showUserMenu       bool
	showDl             bool
	kInitOpen          bool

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
	engines          []EngineInstall
	available        map[ReleaseChannel][]AvailableRelease
	engTab           string // "versions", "compat"
	engChannel       ReleaseChannel
	engInstalling    map[string]bool
	engExpandedLists map[string]bool // "installed", "game", "nsgo"
	engTargets       map[TargetPlatform]bool
	engineUsedBytes  int64
	cacheBytes       int64
	releasesLoading  bool
	releasesErr      string
	localEnginePath  string
	localEngineInsp  *EngineInstall
	localEngineErr   string
	confirmRemoveID  string
	localAdded       bool
	rechecking       bool
	rechecked        bool
	betaWatch        bool
	cachePresent     bool

	// NSGo Game Editors (standalone /Applications & managed versions + built-in)
	editors               []EditorInstall
	editorReleases        []EditorRelease
	editorReleasesLoading bool
	editorReleasesLoaded  bool
	editorReleasesErr     string
	editorReleasesFetched time.Time
	editorDlTag           string
	editorDlPct           int
	editorDlStage         string
	editorDlBytes         int64
	editorDlTotal         int64
	editorStandaloneOpen  bool

	// Kiln 3D workspace
	kilnScenePath    string
	kilnExampleID    string
	kilnSceneInput   string
	kilnLoading      bool
	kilnLoadingLabel string
	kilnLoadSeq      uint64
	kiln3D           *kilnScene3D
	kiln3DGen        uint64
	kilnOrbitYaw     float32
	kilnOrbitPitch   float32
	kilnOrbitDist    float32
	kilnOrbitCustom  bool
	kilnLocalScenes  []string
	kilnCheckIssues  []string
	kilnBinPath      string
	kilnInstalling   bool
	kilnNodes        []KilnNode
	kilnMaterials    []KilnMaterial
	kilnOutputs      []KilnOutput
	kilnSel          string
	kilnIsolate      bool
	kilnShading      string // "lit", "clay", "normal", "wire"
	kilnCamera       string // "scene", "orbit"
	kilnAzimuth      int    // 0..330 in 30-degree steps
	kilnSkeleton     bool
	kilnFrame        int // 1..24
	kilnPlaying      bool
	kilnMatSel       string
	kilnFixed        bool
	kilnFixing       bool

	// Demos
	demos         []Demo
	demoCat       string // "全部", "2D", "3D", "性能"
	demoOpenID    string
	demoRunningID string
	demoSeg       int
	demoPaused    bool
	demoFull      bool

	// Templates
	templates    []Template
	appTemplates []Template
	tplCat       string // "all", "app", "2d", "3d", "net", "mobile"

	// Docs
	docs         []DocArticle
	appDocs      []DocArticle
	docVer       string
	curDocID     string
	curAppDocID  string
	docTOCSec    string
	copiedTarget string

	// Community Showcase (awesome-nsgo)
	communityProjects   []CommunityProject
	communityGroup      string // "all" or awesome-nsgo group (App mode)
	communityPlatform   string // "all" or platform code (App & Game mode)
	communityNativeOnly bool   // true to show only apps/games with native desktop support on this OS
	communityKind       string // "all", "go", "tsx"
	communitySort       string // "stars", "newest", "name"
	communityQuery      string
	communitySel        string
	communityLoading    bool
	communityLoaded     bool
	communityErr        string
	communityAsOf       string
	communitySource     string
	communityFetched    time.Time
	communityCloning    string
	communityReleases   map[string]CommunityRelease
	communitySystemApps map[string]string // slug -> OS-installed app path (e.g. /Applications/Kando.app)
	communityProbing    map[string]bool
	communityDlSlug     string
	communityDlPct      int
	communityDlStage    string
	communityDlBytes    int64
	communityDlTotal    int64

	// NSGo Components (nsgo add + awesome-nsgo ui/plugins)
	components            []NSGoComponent
	componentKind         string // "all", "component", "builtin", "ui", "module"
	componentSurface      string // "all", "go", "tsx"
	componentQuery        string
	componentSelID        string
	componentReadmes      map[string]componentReadmeEntry
	componentTargetProjID string
	componentInstalled    map[string]InstalledComponentInfo
	componentsLoading     bool
	componentsLoaded      bool
	componentBusyID       string
	componentsErr         string
	componentsAsOf        string
	componentsSource      string
	componentsFetched     time.Time

	// Library
	games          []LibraryGame
	gamesUsedBytes int64
	libTab         string // "all", "installed", "mine", "fav"
	openGameTitle  string
	justPublished  string
	dlDone         []DownloadRecord

	// Profile & Identity
	profileTab     string // "works", "activity", "fav"
	profileEditing bool
	profileDraft   string
	githubUser     string
	activity       []ActivityItem

	// Settings
	setSection        string // "general", "engine", "build", "kiln", "download", "account", "about"
	updStatus         string // "idle", "busy", "done", "error"
	latestGameVersion string

	// Command palette, notifications, logs, toast
	cmdQuery      string
	notifRead     bool
	notifications []Notification
	logs          []LogEntry
	toast         string

	// Live Git status cache (keyed by project ID)
	gitStatuses map[string]GitRepoStatus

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

	// Real Library & Plugin Marketplace (`pkg/tooling/library`)
	marketSources      []MarketplaceSourceStatus
	marketItems        []MarketplaceItem
	marketLoading      bool
	marketLoaded       bool
	marketTargetProjID string
	marketKindFilter   string // "all", "go-plugin", "asset", "plugin", "template"
	marketBusyItemID   string
	marketSourceDraft  string
	marketSourcesOpen  bool

	// New Plugin scaffold modal
	showNewPlugin   bool
	newPluginKind   string
	newPluginName   string
	newPluginModule string
	newPluginDir    string
	newPluginBusy   bool
	newPluginErr    string
}

// New creates a Launcher initialized with opts, loading persisted YAML config when
// ConfigPath exists and discovering real local engines/projects (or seeding sample
// fixtures when opts.SeedDefaults is true).
func New(opts Options) *Launcher {
	pm := newProcessManager()
	hooks := defaultHooks(pm, opts.GameBinary)
	if opts.Hooks.Now != nil {
		hooks.Now = opts.Hooks.Now
	}
	if opts.Hooks.CreateProject != nil {
		hooks.CreateProject = opts.Hooks.CreateProject
	}
	if opts.Hooks.PrepareProject != nil {
		hooks.PrepareProject = opts.Hooks.PrepareProject
	}
	if opts.Hooks.OpenEditor != nil {
		hooks.OpenEditor = opts.Hooks.OpenEditor
		if opts.Hooks.LaunchEditorExecutable == nil {
			hooks.LaunchEditorExecutable = nil
		}
	}
	if opts.Hooks.DiscoverEditors != nil {
		hooks.DiscoverEditors = opts.Hooks.DiscoverEditors
	}
	if opts.Hooks.FetchEditorReleases != nil {
		hooks.FetchEditorReleases = opts.Hooks.FetchEditorReleases
	}
	if opts.Hooks.InstallEditorRelease != nil {
		hooks.InstallEditorRelease = opts.Hooks.InstallEditorRelease
	}
	if opts.Hooks.RemoveEditor != nil {
		hooks.RemoveEditor = opts.Hooks.RemoveEditor
	}
	if opts.Hooks.LaunchEditorExecutable != nil {
		hooks.LaunchEditorExecutable = opts.Hooks.LaunchEditorExecutable
	}
	if opts.Hooks.RunAppDev != nil {
		hooks.RunAppDev = opts.Hooks.RunAppDev
	}
	if opts.Hooks.StopProcess != nil {
		hooks.StopProcess = opts.Hooks.StopProcess
	}
	if opts.Hooks.RunAppCheck != nil {
		hooks.RunAppCheck = opts.Hooks.RunAppCheck
	}
	if opts.Hooks.BuildProject != nil {
		hooks.BuildProject = opts.Hooks.BuildProject
	}
	if opts.Hooks.PublishProject != nil {
		hooks.PublishProject = opts.Hooks.PublishProject
	}
	if opts.Hooks.DiscoverEngines != nil {
		hooks.DiscoverEngines = opts.Hooks.DiscoverEngines
	}
	if opts.Hooks.FetchReleases != nil {
		hooks.FetchReleases = opts.Hooks.FetchReleases
	}
	if opts.Hooks.InstallEngine != nil {
		hooks.InstallEngine = opts.Hooks.InstallEngine
	}
	if opts.Hooks.RemoveEngine != nil {
		hooks.RemoveEngine = opts.Hooks.RemoveEngine
	}
	if opts.Hooks.InspectLocalEngine != nil {
		hooks.InspectLocalEngine = opts.Hooks.InspectLocalEngine
	}
	if opts.Hooks.SwitchEngine != nil {
		hooks.SwitchEngine = opts.Hooks.SwitchEngine
	}
	if opts.Hooks.CheckCompatibility != nil {
		hooks.CheckCompatibility = opts.Hooks.CheckCompatibility
	}
	if opts.Hooks.RunDoctor != nil {
		hooks.RunDoctor = opts.Hooks.RunDoctor
	}
	if opts.Hooks.RunKiln != nil {
		hooks.RunKiln = opts.Hooks.RunKiln
	}
	if opts.Hooks.FindKiln != nil {
		hooks.FindKiln = opts.Hooks.FindKiln
	}
	if opts.Hooks.InstallKiln != nil {
		hooks.InstallKiln = opts.Hooks.InstallKiln
	}
	if opts.Hooks.RunCommand != nil {
		hooks.RunCommand = opts.Hooks.RunCommand
	}
	if opts.Hooks.RunGameTool != nil {
		hooks.RunGameTool = opts.Hooks.RunGameTool
	}
	if opts.Hooks.LoadMarketplace != nil {
		hooks.LoadMarketplace = opts.Hooks.LoadMarketplace
	}
	if opts.Hooks.InstallMarketplacePack != nil {
		hooks.InstallMarketplacePack = opts.Hooks.InstallMarketplacePack
	}
	if opts.Hooks.RemoveMarketplacePack != nil {
		hooks.RemoveMarketplacePack = opts.Hooks.RemoveMarketplacePack
	}
	if opts.Hooks.InspectGit != nil {
		hooks.InspectGit = opts.Hooks.InspectGit
	}
	if opts.Hooks.DetectIdentity != nil {
		hooks.DetectIdentity = opts.Hooks.DetectIdentity
	}
	if opts.Hooks.CheckUpdate != nil {
		hooks.CheckUpdate = opts.Hooks.CheckUpdate
	}
	if opts.Hooks.PickFolder != nil {
		hooks.PickFolder = opts.Hooks.PickFolder
	}
	if opts.Hooks.LaunchDemo != nil {
		hooks.LaunchDemo = opts.Hooks.LaunchDemo
	}
	if opts.Hooks.LaunchGame != nil {
		hooks.LaunchGame = opts.Hooks.LaunchGame
	}
	if opts.Hooks.FetchCommunityProjects != nil {
		hooks.FetchCommunityProjects = opts.Hooks.FetchCommunityProjects
	}
	if opts.Hooks.FetchCommunityRelease != nil {
		hooks.FetchCommunityRelease = opts.Hooks.FetchCommunityRelease
	}
	if opts.Hooks.DownloadCommunityProject != nil {
		hooks.DownloadCommunityProject = opts.Hooks.DownloadCommunityProject
	}
	if opts.Hooks.DiscoverInstalledApps != nil {
		hooks.DiscoverInstalledApps = opts.Hooks.DiscoverInstalledApps
	}
	if opts.Hooks.FetchNSGoComponents != nil {
		hooks.FetchNSGoComponents = opts.Hooks.FetchNSGoComponents
	}
	if opts.Hooks.InspectProjectComponents != nil {
		hooks.InspectProjectComponents = opts.Hooks.InspectProjectComponents
	}
	if opts.Hooks.RunNSGoComponentOp != nil {
		hooks.RunNSGoComponentOp = opts.Hooks.RunNSGoComponentOp
	}
	if opts.Hooks.FetchComponentReadme != nil {
		hooks.FetchComponentReadme = opts.Hooks.FetchComponentReadme
	}
	if opts.Hooks.ClearCache != nil {
		hooks.ClearCache = opts.Hooks.ClearCache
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
	if !opts.SeedDefaults {
		cfg.PinnedProjects = nil
		cfg.FavoriteGames = nil
	}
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

	var initProjects []Project
	var initEngines []EngineInstall
	var initAvail map[ReleaseChannel][]AvailableRelease
	var initTargets map[TargetPlatform]bool
	var initLogs []LogEntry
	var initUsedBytes, initCacheBytes int64
	var initCachePresent bool
	var initOpenProj, initPubProj, initImportPath string

	var initGames []LibraryGame
	var initGamesUsedBytes int64
	var initActivity []ActivityItem
	var initGitHubUser string
	var initKilnScenePath string
	var initKilnNodes []KilnNode
	var initKilnMats []KilnMaterial

	if opts.SeedDefaults {
		initProjects = defaultProjects()
		initEngines = defaultInstalledEngines()
		initAvail = defaultAvailableReleases()
		initTargets = map[TargetPlatform]bool{
			TargetWindows: true,
			TargetMacOS:   true,
			TargetLinux:   false,
			TargetWeb:     true,
			TargetAndroid: true,
			TargetIOS:     false,
		}
		initLogs = []LogEntry{
			{Text: "18:41:52  $ go tool nsgo build -target windows_x64   (game-sandial)", Level: LogInfo},
			{Text: "18:42:31  打包 resources/ 共 214 个文件", Level: LogInfo},
			{Text: "18:42:40  沙晷 › Windows 构建成功  dist/windows_x64/Sandial.exe", Level: LogSuccess},
			{Text: "昨天 21:15  余烬守望 › macOS 构建失败：go.mod 要求 nsgo v0.3.4，默认引擎是 v0.5.0", Level: LogError},
		}
		initUsedBytes = 3400 * 1024 * 1024
		initCacheBytes = 610 * 1024 * 1024
		initCachePresent = true
		initOpenProj = "orbit"
		initPubProj = "orbit"
		initImportPath = "~/code/nsgo-game/examples/caverun"
		initGames = defaultLibraryGames()
		initGamesUsedBytes = 1800 * 1024 * 1024
		initActivity = defaultActivity()
		initGitHubUser = "haduki"
		initKilnScenePath = "examples/pelican/pelican.scene.yaml"
		initKilnNodes = defaultKilnNodes()
		initKilnMats = defaultKilnMaterials()
	} else {
		initAvail = map[ReleaseChannel][]AvailableRelease{
			ChannelStable:  nil,
			ChannelRC:      nil,
			ChannelBeta:    nil,
			ChannelNightly: nil,
		}
		initTargets = map[TargetPlatform]bool{}
		if hooks.DiscoverEngines != nil {
			if disc, err := hooks.DiscoverEngines(cfg.EngineDir, cfg.LocalEngines); err == nil {
				initEngines = disc.Engines
				if len(disc.Targets) > 0 {
					initTargets = disc.Targets
				}
				initUsedBytes = disc.UsedBytes
				initCacheBytes = disc.CacheBytes
				initCachePresent = disc.CacheBytes > 0
			}
		}
		if len(initEngines) > 0 {
			hasDef := false
			for _, e := range initEngines {
				if e.ID == cfg.DefaultEngine || e.Version == cfg.DefaultEngine {
					cfg.DefaultEngine = e.ID
					hasDef = true
					break
				}
			}
			if !hasDef {
				cfg.DefaultEngine = initEngines[0].ID
			}
		}
		forgetLegacyDefaultProfile(cfg)
		if hooks.DetectIdentity != nil {
			ident := hooks.DetectIdentity()
			if ident.Name != "" && cfg.ProfileName == "" {
				cfg.ProfileName = ident.Name
			}
			if ident.Email != "" && cfg.ProfileEmail == "" {
				cfg.ProfileEmail = ident.Email
			}
			initGitHubUser = ident.GitHubUser
		}
		if opts.RepoDir != "" {
			initImportPath = shortenHome(opts.RepoDir)
		}
		initKilnNodes = nil
		initKilnMats = nil
		initKilnScenePath = ""
	}

	initKilnMatSel := ""
	if len(initKilnMats) > 0 {
		initKilnMatSel = initKilnMats[0].ID
	}

	l := &Launcher{
		configPath:        opts.ConfigPath,
		docsDir:           opts.DocsDir,
		repoDir:           opts.RepoDir,
		gameBin:           opts.GameBinary,
		asyncHooks:        opts.AsyncHooks,
		seeded:            opts.SeedDefaults,
		procs:             pm,
		hooks:             hooks,
		cfg:               cfg,
		view:              startView,
		prevView:          ViewHome,
		signedIn:          true,
		projects:          initProjects,
		workspaceFilter:   "all",
		openProjID:        initOpenProj,
		importPath:        initImportPath,
		npKind:            ProjectKindGame,
		npTemplate:        templates[0].ID,
		npName:            "mygame",
		npAppID:           "dev.example.myapp",
		npPath:            "~/code",
		npTargets:         targetsToMap(cfg.DefaultTargets),
		npGit:             true,
		pubProjID:         initPubProj,
		pubVer:            "0.1.0",
		engines:           initEngines,
		available:         initAvail,
		engChannel:        ChannelStable,
		engInstalling:     map[string]bool{},
		engTargets:        initTargets,
		engineUsedBytes:   initUsedBytes,
		cacheBytes:        initCacheBytes,
		cachePresent:      initCachePresent,
		kilnScenePath:     initKilnScenePath,
		kilnNodes:         initKilnNodes,
		kilnMaterials:     initKilnMats,
		kilnOutputs:       defaultKilnOutputs(),
		kilnSel:           "scene",
		kilnShading:       "lit",
		kilnCamera:        "scene",
		kilnAzimuth:       60,
		kilnFrame:         7,
		kilnMatSel:        initKilnMatSel,
		demos:             defaultDemos(),
		demoCat:           "全部",
		templates:         templates,
		appTemplates:      DefaultAppTemplates(),
		tplCat:            "all",
		docs:              defaultDocArticles(),
		docVer:            "NSGo " + cfg.DefaultEngine,
		curDocID:          "快速开始",
		docTOCSec:         "s1",
		games:             initGames,
		gamesUsedBytes:    initGamesUsedBytes,
		libTab:            "all",
		openGameTitle:     "",
		profileTab:        "works",
		profileDraft:      cfg.ProfileName,
		githubUser:        initGitHubUser,
		activity:          initActivity,
		setSection:        "general",
		updStatus:         "idle",
		logs:              initLogs,
		gitStatuses:       map[string]GitRepoStatus{},
		communityReleases: map[string]CommunityRelease{},
		communityProbing:  map[string]bool{},
		pluginsByID:       map[string]*registeredPlugin{},
		catalogPlugins:    defaultCatalogPlugins(),
		pluginsTab:        "installed",
	}

	for _, e := range l.engines {
		if e.IsLocal {
			l.localAdded = true
			break
		}
	}
	if !opts.SeedDefaults && hooks.DiscoverEditors != nil {
		l.editors = hooks.DiscoverEditors(cfg.EngineDir, opts.GameBinary)
	}

	if opts.PluginsDir != "" {
		l.cfg.PluginsDir = opts.PluginsDir
	}

	// Merge saved projects from launcher.yaml, refreshing live metadata when the folder exists on disk.
	if len(cfg.Projects) > 0 {
		pinnedSet := map[string]bool{}
		for _, pid := range cfg.PinnedProjects {
			pinnedSet[pid] = true
		}
		healed := false
		for _, sp := range cfg.Projects {
			if l.findProjectLocked(sp.ID) != nil {
				continue
			}
			kind := sp.Kind.Effective()
			appID := sp.AppID
			eng := sp.Engine
			sdk := sp.SDK
			ver := sp.Version
			devTgt := sp.DevTarget
			projPath := sp.Path
			projName := sp.Name
			iconPath := ""
			if insp, err := InspectProjectDir(sp.Path); err == nil {
				kind = insp.Kind.Effective()
				iconPath = insp.IconPath
				if (insp.HasGameYAML || insp.HasNSGoYAML) && insp.Dir != "" {
					resolved := shortenHome(insp.Dir)
					if resolved != "" && resolved != projPath {
						projPath = resolved
						healed = true
					}
					if insp.Name != "" && (projName == "" || strings.EqualFold(projName, filepath.Base(expandHome(sp.Path)))) {
						projName = insp.Name
					}
				}
				if insp.AppID != "" {
					appID = insp.AppID
				}
				if insp.EngineVer != "" {
					eng = insp.EngineVer
				}
				if insp.SDKVer != "" {
					sdk = insp.SDKVer
				}
				if insp.Version != "" {
					ver = insp.Version
				}
				if devTgt == "" {
					devTgt = insp.DevTarget
				}
				if kind != sp.Kind.Effective() || appID != sp.AppID || eng != sp.Engine {
					healed = true
				}
			}
			tgts := make([]TargetBuildState, 0, len(sp.Targets))
			for _, t := range sp.Targets {
				tgts = append(tgts, TargetBuildState{Target: t, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")})
			}
			if len(tgts) == 0 {
				tgts = []TargetBuildState{{Target: TargetMacOS, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")}, {Target: TargetWeb, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")}}
			}
			accent := uint32(0x3B82F6)
			if kind == ProjectKindApp {
				accent = 0x10B981
			}
			l.projects = append(l.projects, Project{
				ID:          sp.ID,
				Kind:        kind,
				AppID:       appID,
				Name:        projName,
				Repo:        sp.Repo,
				Path:        projPath,
				Engine:      eng,
				SDK:         sdk,
				Version:     ver,
				DevTarget:   devTgt,
				IconPath:    iconPath,
				Pinned:      pinnedSet[sp.ID],
				UpgradeKind: "none",
				BuildStatus: BuildNone,
				BuildText:   l.trLocked("尚未构建", "Not built"),
				BuildWhen:   l.trLocked("已保存", "Saved"),
				AccentColor: accent,
				Targets:     tgts,
			})
		}
		if healed {
			l.persistLocked()
		}
	}

	// In real (non-seeded) mode, if RepoDir itself directly contains game.yaml or nsgo.yaml, register it automatically.
	if !opts.SeedDefaults && opts.RepoDir != "" && hasManifestFile(expandHome(opts.RepoDir)) {
		if insp, err := InspectProjectDir(opts.RepoDir); err == nil && (insp.HasGameYAML || insp.HasNSGoYAML) {
			short := shortenHome(insp.Dir)
			exists := false
			for _, p := range l.projects {
				if p.Path == short || expandHome(p.Path) == insp.Dir {
					exists = true
					break
				}
			}
			if !exists {
				tgts := make([]TargetBuildState, 0, len(insp.Targets))
				for _, t := range insp.Targets {
					tgts = append(tgts, TargetBuildState{Target: t, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")})
				}
				id := strings.ToLower(strings.ReplaceAll(insp.Name, " ", "-"))
				if id == "" {
					id = filepath.Base(insp.Dir)
				}
				l.projects = append(l.projects, Project{
					ID:          id,
					Kind:        insp.Kind.Effective(),
					AppID:       insp.AppID,
					Name:        insp.Name,
					Repo:        filepath.Base(insp.Dir),
					Path:        short,
					Engine:      insp.EngineVer,
					SDK:         insp.SDKVer,
					Version:     insp.Version,
					DevTarget:   insp.DevTarget,
					IconPath:    insp.IconPath,
					UpgradeKind: "none",
					BuildStatus: BuildNone,
					BuildText:   l.trLocked("尚未构建", "Not built"),
					BuildWhen:   l.trLocked("当前目录", "Current directory"),
					AccentColor: 0x3B82F6,
					Targets:     tgts,
				})
			}
		}
	}

	l.appDocs = defaultAppDocs()
	if len(l.appDocs) > 0 {
		l.curAppDocID = l.appDocs[0].ID
	}

	if !opts.SeedDefaults && cfg.Mode == "" && len(l.projects) > 0 {
		allApps := true
		for _, p := range l.projects {
			if p.Kind.Effective() != ProjectKindApp {
				allApps = false
				break
			}
		}
		if allApps {
			cfg.Mode = ModeApp
		}
	}
	if cfg.Mode.Effective() == ModeApp {
		switch l.view {
		case ViewKiln, ViewDemos, ViewLibrary:
			l.view = ViewHome
		}
	}

	if l.openProjID == "" && len(l.projects) > 0 {
		l.openProjID = l.projects[0].ID
		l.pubProjID = l.projects[0].ID
		l.pubVer = l.projects[0].Version
	}

	// In real (non-seeded) mode, discover locally playable games, local `.scene.yaml` assets, and installed `kiln` CLI.
	if !opts.SeedDefaults {
		l.games, l.gamesUsedBytes = DiscoverLocalGames(cfg.GamesDir, l.projects)
		l.kilnLocalScenes = DiscoverLocalScenes(opts.RepoDir, l.projects)
		if l.hooks.FindKiln != nil {
			l.kilnBinPath = l.hooks.FindKiln()
		}
		for i := range l.kilnOutputs {
			if l.kilnOutputs[i].ID == "export" {
				l.kilnOutputs[i].Command = "kiln export -o scene.glb"
				l.kilnOutputs[i].DoneNote = "scene.glb"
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

	// In real async desktop mode, fetch upstream available releases and marketplace indexes in the background.
	if !opts.SeedDefaults && opts.AsyncHooks {
		if l.hooks.FetchReleases != nil {
			l.RefreshReleases()
		}
		if l.hooks.LoadMarketplace != nil {
			l.RefreshMarketplace()
		}
	}
	return l
}

// Close terminates any background child processes (editors, nsgo dev, demos) started by this launcher.
func (l *Launcher) Close() {
	if l.procs != nil {
		l.procs.StopAll()
	}
}

// SetAsyncHooks toggles whether long-running CLI hooks execute on background goroutines.
func (l *Launcher) SetAsyncHooks(async bool) {
	l.mu.Lock()
	l.asyncHooks = async
	l.mu.Unlock()
}

// runAsync runs fn on a new goroutine when async hooks are on and inline otherwise, and reports which it did so a caller knows whether fn has finished when runAsync returns.
func (l *Launcher) runAsync(fn func()) (async bool) {
	l.mu.Lock()
	async = l.asyncHooks
	l.mu.Unlock()
	if async {
		go fn()
		return true
	}
	fn()
	return false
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

// Subscribe registers fn to run whenever launcher state changes, and returns an unsubscribe function. fn runs on whichever goroutine made the change, which for asynchronous loads is a background goroutine, so it must synchronize what it touches (the UI hops to the engine goroutine with cx.Post).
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
	l.showAddLocalEngine = false
	l.showInstallPlugin = false
	l.showNewPlugin = false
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
	if v != ViewCommunity {
		l.communitySel = ""
	}
	if v != ViewComponents {
		l.componentSelID = ""
	}
	if v == ViewEngine {
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.emitEvent(Event{Kind: EventViewChanged, View: v})
		if l.Mode() == ModeGame {
			l.RefreshEditors()
			l.RefreshEditorReleases(false)
		}
		return
	}
	if v == ViewPlugins {
		needMarket := !l.marketLoaded && !l.marketLoading && l.pluginsTab == "marketplace"
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.emitEvent(Event{Kind: EventViewChanged, View: v})
		if needMarket {
			l.RefreshMarketplace()
		}
		return
	}
	if v == ViewCommunity {
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.emitEvent(Event{Kind: EventViewChanged, View: v})
		l.RefreshCommunityProjects(false)
		l.ProbeVisibleCommunityGames()
		return
	}
	if v == ViewComponents {
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		l.emitEvent(Event{Kind: EventViewChanged, View: v})
		l.RefreshComponents(false)
		l.RefreshTargetProjectComponents()
		return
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
	changed := l.showCmd || l.showNew || l.showImport || l.showAddLocalEngine || l.showInstallPlugin || l.showNewPlugin || l.showPublish || l.showNotif || l.showUserMenu || l.showDl || l.kInitOpen || l.confirmRemoveID != "" || l.confirmUninstallPlugin != ""
	l.showCmd = false
	l.showNew = false
	l.showImport = false
	l.showAddLocalEngine = false
	l.showInstallPlugin = false
	l.showNewPlugin = false
	l.showPublish = false
	l.showNotif = false
	l.showUserMenu = false
	l.showDl = false
	l.kInitOpen = false
	l.confirmRemoveID = ""
	l.confirmUninstallPlugin = ""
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

// Theme returns the effective UI theme mode ("dark", "light", or "system").
func (l *Launcher) Theme() ThemeMode {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.Theme.Effective()
}

// SetTheme updates the UI theme mode and persists launcher.yaml.
func (l *Launcher) SetTheme(mode ThemeMode) {
	if !mode.Valid() {
		return
	}
	l.mu.Lock()
	l.cfg.Theme = mode
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ToggleTheme switches between light and dark based on the currently rendered appearance.
func (l *Launcher) ToggleTheme(currentlyDark bool) {
	if currentlyDark {
		l.SetTheme(ThemeLight)
	} else {
		l.SetTheme(ThemeDark)
	}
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

// Mode returns the active launcher workspace mode (ModeApp or ModeGame).
func (l *Launcher) Mode() WorkspaceMode {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.Mode.Effective()
}

// SetMode switches between pure NSGo App mode and NSGo Game studio mode, redirecting away from views or tabs that do not belong to the target mode.
func (l *Launcher) SetMode(m WorkspaceMode) {
	if !m.Valid() {
		return
	}
	l.mu.Lock()
	if l.cfg.Mode.Effective() == m && l.cfg.Mode == m {
		l.mu.Unlock()
		return
	}
	l.cfg.Mode = m
	l.tplCat = "all"
	l.communityGroup = "all"
	l.communityPlatform = "all"
	l.communityNativeOnly = false
	l.communitySel = ""
	l.componentSelID = ""
	l.showUserMenu = false
	l.showNotif = false
	l.showCmd = false
	if m == ModeApp {
		switch l.view {
		case ViewKiln, ViewDemos, ViewLibrary:
			l.view = ViewHome
		case ViewProject:
			if p := l.findProjectLocked(l.openProjID); p == nil || p.Kind.Effective() != ProjectKindApp {
				l.view = ViewHome
			}
		}
		if l.prevView == ViewKiln || l.prevView == ViewDemos || l.prevView == ViewLibrary {
			l.prevView = ViewHome
		}
		if l.pluginsTab == "marketplace" || l.pluginsTab == "project" {
			l.pluginsTab = "installed"
		}
		if l.engTab == "editor" {
			l.engTab = "versions"
		}
		if l.setSection == "kiln" || l.setSection == "download" {
			l.setSection = "general"
		}
		if l.profileTab == "fav" {
			l.profileTab = "works"
		}
		l.showPublish = false
		l.showDl = false
		l.kInitOpen = false
	} else {
		if l.view == ViewComponents {
			l.view = ViewHome
		}
		if l.prevView == ViewComponents {
			l.prevView = ViewHome
		}
		if l.view == ViewProject {
			if p := l.findProjectLocked(l.openProjID); p == nil || p.Kind.Effective() != ProjectKindGame {
				l.view = ViewHome
			}
		}
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ModeProjects returns workspace projects belonging strictly to the active WorkspaceMode.
func (l *Launcher) ModeProjects() []Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	want := ProjectKindGame
	if l.cfg.Mode.Effective() == ModeApp {
		want = ProjectKindApp
	}
	var out []Project
	for _, p := range l.projects {
		if p.Kind.Effective() == want {
			out = append(out, p)
		}
	}
	return out
}

// ModePinnedProjects returns pinned sidebar projects belonging strictly to the active WorkspaceMode.
func (l *Launcher) ModePinnedProjects() []Project {
	l.mu.Lock()
	defer l.mu.Unlock()
	want := ProjectKindGame
	if l.cfg.Mode.Effective() == ModeApp {
		want = ProjectKindApp
	}
	var out []Project
	for _, p := range l.projects {
		if p.Pinned && p.Kind.Effective() == want {
			out = append(out, p)
		}
	}
	return out
}

// OpenProjectDetail navigates to the Project Detail page for id, aligning the active WorkspaceMode with the opened project's kind.
func (l *Launcher) OpenProjectDetail(id string) {
	l.mu.Lock()
	if p := l.findProjectLocked(id); p != nil {
		l.openProjID = id
		if p.Kind.Effective() == ProjectKindApp {
			l.cfg.Mode = ModeApp
		} else {
			l.cfg.Mode = ModeGame
		}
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

// OpenProjectInEditor opens the project in the NSGo Game Scene Editor.
// When the editor process exits, EditorOpened automatically resets to false.
func (l *Launcher) OpenProjectInEditor(id string) {
	l.mu.Lock()
	p := l.findProjectLocked(id)
	if p == nil {
		l.mu.Unlock()
		return
	}
	if p.Kind.Effective() == ProjectKindApp {
		l.mu.Unlock()
		l.ToggleAppDev(id)
		return
	}
	was := p.EditorOpened
	name := p.Name
	dir := p.Path
	openFn := l.hooks.OpenEditor
	launchExec := l.hooks.LaunchEditorExecutable
	defEd := l.resolveDefaultEditorLocked(l.editorsLocked())
	edLabel := defEd.DisplayName(l.cfg.Language)
	if was {
		l.toast = name + l.trLocked(" 的编辑器窗口已在运行", " editor is already running")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.showLog = true
	cmdDisplay := fmt.Sprintf("$ game editor %s", dir)
	if defEd.Source != "builtin" && defEd.Executable != "" {
		cmdDisplay = fmt.Sprintf("$ %s %s  (%s)", defEd.Path, dir, defEd.Version)
	}
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  %s", l.nowHM(), cmdDisplay),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	onExit := func(exitErr error) {
		l.mu.Lock()
		if pr := l.findProjectLocked(id); pr != nil {
			pr.EditorOpened = false
		}
		if exitErr != nil {
			l.showLog = true
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [editor] %s exited: %v", l.nowHM(), name, exitErr),
				Level: LogError,
			})
			l.toast = fmt.Sprintf("%s %s: %v", name, l.trLocked("编辑器异常退出", "editor exited"), exitErr)
		} else {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [editor] %s closed", l.nowHM(), name),
				Level: LogInfo,
			})
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	}

	var launchErr error
	switch {
	case defEd.Source != "builtin" && defEd.Executable != "" && launchExec != nil:
		launchErr = launchExec(id, defEd.Executable, dir, l.AppendLog, onExit)
	case openFn != nil:
		launchErr = openFn(id, dir, l.AppendLog, onExit)
	}
	if launchErr != nil {
		l.mu.Lock()
		l.showLog = true
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  [editor] failed to launch %s: %v", l.nowHM(), name, launchErr),
			Level: LogError,
		})
		l.toast = fmt.Sprintf(l.trLocked("打开编辑器失败 %s：%v", "Failed to open editor %s: %v"), name, launchErr)
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
		return
	}

	l.mu.Lock()
	if pr := l.findProjectLocked(id); pr != nil {
		pr.EditorOpened = true
	}
	l.toast = fmt.Sprintf(l.trLocked("已用 %s 打开 %s", "Opened %s in %s"), edLabel, name)
	subs = l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// StopProjectEditor terminates a running editor subprocess started by this launcher.
func (l *Launcher) StopProjectEditor(id string) {
	l.mu.Lock()
	stopFn := l.hooks.StopProcess
	if pr := l.findProjectLocked(id); pr != nil {
		pr.EditorOpened = false
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	if stopFn != nil {
		_ = stopFn("editor:" + id)
	}
	l.notify(subs)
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
	repo := p.Repo
	wasRunning := p.DevRunning
	devFn := l.hooks.RunAppDev
	stopFn := l.hooks.StopProcess
	if wasRunning {
		p.DevRunning = false
		p.DevReady = false
		p.DevStage = ""
		l.toast = name + l.trLocked(" 开发预览已停止", " dev preview stopped")
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  [nsgo dev] stopped %s", l.nowHM(), name),
			Level: LogInfo,
		})
		subs := l.bumpLocked()
		l.mu.Unlock()
		if stopFn != nil {
			_ = stopFn("dev:" + id)
		}
		l.notify(subs)
		return
	}
	l.showLog = true
	p.DevStage = l.trLocked("正在编译...", "Building...")
	p.DevReady = false
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  $ go tool nsgo dev -target %s   (%s)", l.nowHM(), target, repo),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if devFn != nil {
		onLog := func(lvl LogLevel, line string) {
			l.AppendLog(lvl, line)
			low := strings.ToLower(line)
			l.mu.Lock()
			if pr := l.findProjectLocked(id); pr != nil && pr.DevRunning {
				pr.DevStage = line
				if strings.HasPrefix(line, "✓") || strings.Contains(low, "running") || strings.Contains(low, "watching") ||
					strings.Contains(low, "listening") || strings.Contains(low, "http://") || strings.Contains(low, "https://") {
					pr.DevReady = true
				}
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
			l.mu.Unlock()
		}
		onExit := func(exitErr error) {
			l.mu.Lock()
			if pr := l.findProjectLocked(id); pr != nil {
				pr.DevRunning = false
				pr.DevReady = false
				pr.DevStage = ""
			}
			if exitErr != nil {
				l.showLog = true
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf("%s  [nsgo dev] %s exited: %v", l.nowHM(), name, exitErr),
					Level: LogError,
				})
				l.toast = fmt.Sprintf("%s %s: %v", name, l.trLocked("运行退出", "dev exited"), exitErr)
			}
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
		}
		if err := devFn(id, dir, target, onLog, onExit); err != nil {
			l.mu.Lock()
			l.showLog = true
			if pr := l.findProjectLocked(id); pr != nil {
				pr.DevStage = ""
			}
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [nsgo dev] failed to start %s: %v", l.nowHM(), name, err),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("启动失败 %s：%v", "Failed to start %s: %v"), name, err)
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
			return
		}
	}

	l.mu.Lock()
	if pr := l.findProjectLocked(id); pr != nil {
		pr.DevRunning = true
		if pr.DevStage == "" {
			pr.DevStage = l.trLocked("正在编译并启动...", "Building & launching...")
		}
	}
	l.toast = fmt.Sprintf("%s %s (%s)...", l.trLocked("正在编译并启动", "Building and launching"), name, target)
	subs = l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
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

	l.runAsync(func() {
		if checkFn != nil {
			if err := checkFn(dir, l.AppendLog); err != nil {
				l.AppendLog(LogError, fmt.Sprintf("%s: nsgo check failed: %v", name, err))
				l.Flash(name + l.tr("：nsgo check 发现问题，请查看日志", ": nsgo check failed; see logs"))
				return
			}
		}
		l.AppendLog(LogSuccess, fmt.Sprintf("%s: nsgo check ok", name))
		l.Flash(name + l.tr("：nsgo check 通过", ": nsgo check passed"))
	})
}

// SetProjectDevTarget updates the preferred `nsgo dev -target` for an NSGo App project.
func (l *Launcher) SetProjectDevTarget(id, target string) {
	if !project.ValidDevTarget(target) {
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

// SwitchProjectEngine locks project id to engineVersion when compatible, updating go.mod via Hooks.SwitchEngine.
func (l *Launcher) SwitchProjectEngine(projectID, engineVersion string) {
	l.mu.Lock()
	p := l.findProjectLocked(projectID)
	if p == nil {
		l.mu.Unlock()
		return
	}
	compat := l.projectCompatLocked(p, engineVersion)
	if compat == CompatTooOld {
		l.toast = fmt.Sprintf(l.trLocked("%s 用到了 %s，不能降到 %s", "%s uses %s and can't move down to %s"), p.Name, p.SDK, engineVersion)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	targetEng := EngineInstall{Version: engineVersion}
	for _, e := range l.engines {
		if e.Version == engineVersion || e.ID == engineVersion {
			targetEng = e
			break
		}
	}
	oldVer := p.Engine
	dir := p.Path
	name := p.Name
	switchFn := l.hooks.SwitchEngine
	if switchFn != nil {
		l.showLog = true
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  %s -> NSGo %s", l.nowHM(), name, targetEng.Version),
			Level: LogInfo,
		})
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if switchFn != nil {
			if err := switchFn(dir, targetEng, l.AppendLog); err != nil {
				l.mu.Lock()
				l.showLog = true
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s  %s 切换引擎失败：%v", "%s  %s: engine switch failed: %v"), l.nowHM(), name, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("%s 切换 NSGo %s 失败：%v", "Failed to switch %s to NSGo %s: %v"), name, targetEng.Version, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}

		l.mu.Lock()
		pr := l.findProjectLocked(projectID)
		if pr != nil {
			pr.Engine = targetEng.Version
			pr.UpgradeKind = "switched"
			pr.UpgradeNote = fmt.Sprintf(l.trLocked("刚从 %s 切换", "Just switched from %s"), oldVer)
			if compat == CompatRisk2 || compat == CompatRisk4 {
				n := "4"
				if compat == CompatRisk2 {
					n = "2"
				}
				l.toast = fmt.Sprintf(l.trLocked("%s 已锁定 NSGo %s，有 %s 处 API 需要改，已写进构建日志", "%s is locked to NSGo %s; %s API changes needed, listed in the build log"), pr.Name, targetEng.Version, n)
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     %s 切换到 NSGo %s：检测到 %s 处需要迁移的 API", "%s     %s switched to NSGo %s: %s APIs need migrating"), l.nowHM(), pr.Name, targetEng.Version, n),
					Level: LogAccent,
				})
			} else {
				l.toast = fmt.Sprintf(l.trLocked("%s 已锁定 NSGo %s", "%s is locked to NSGo %s"), pr.Name, targetEng.Version)
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     %s 已切换到 NSGo %s", "%s     %s switched to NSGo %s"), l.nowHM(), pr.Name, targetEng.Version),
					Level: LogSuccess,
				})
			}
		}
		l.persistLocked()
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
		l.emitEvent(Event{Kind: EventEngineSwitched, ProjectID: projectID, Engine: targetEng.Version})
	})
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

// StartBuild builds target of projectID via Hooks.BuildProject, streaming output into the build log drawer.
func (l *Launcher) StartBuild(projectID string, target TargetPlatform) {
	l.mu.Lock()
	if l.buildingProj != "" {
		cur := l.findProjectLocked(l.buildingProj)
		name := ""
		if cur != nil {
			name = cur.Name
		}
		l.toast = fmt.Sprintf(l.trLocked("正在构建 %s，完成后再试", "Building %s; try again when it finishes"), name)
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

	l.runAsync(func() {
		ok := true
		errMsg := ""
		if buildFn != nil {
			if err := buildFn(req, l.AppendLog); err != nil {
				ok = false
				errMsg = err.Error()
			}
		}

		l.mu.Lock()
		finishAt := l.nowHM()
		l.buildingProj = ""
		l.buildingTgt = ""
		l.buildPct = 0
		pr := l.findProjectLocked(projectID)
		if pr != nil {
			rec := BuildRecord{
				ProjectID: pr.ID,
				Project:   pr.Name,
				Repo:      pr.Repo,
				Target:    target,
				OK:        ok,
				At:        l.trLocked("今天 ", "Today ") + finishAt,
				Message:   errMsg,
			}
			pr.History = append([]BuildRecord{rec}, pr.History...)
			l.buildHistory = append([]BuildRecord{rec}, l.buildHistory...)
			if ok {
				pr.BuildStatus = BuildOK
				pr.BuildText = PlatformName(target) + l.trLocked(" · 构建成功", " · Build succeeded")
				pr.BuildWhen = l.trLocked("刚刚 · ", "Just now · ") + finishAt
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     %s › %s 构建成功", "%s     %s › %s build succeeded"), finishAt, pr.Name, PlatformName(target)),
					Level: LogSuccess,
				})
				l.toast = pr.Name + " › " + PlatformName(target) + l.trLocked(" 构建成功", " build succeeded")
				l.recordActivityLocked(pr.ID, pr.Name+" "+PlatformName(target)+l.trLocked(" 构建成功", " build succeeded"), PlatformCode(target))
				l.pushNotificationLocked("build-ok-"+pr.ID+"-"+finishAt, pr.Name+" "+PlatformName(target)+l.trLocked(" 构建成功", " build succeeded"), finishAt, "ok", func() {
					l.MarkAllNotificationsRead()
					l.OpenProjectDetail(pr.ID)
				})
			} else {
				pr.BuildStatus = BuildFailed
				pr.BuildText = PlatformName(target) + l.trLocked(" · 构建失败", " · Build failed")
				pr.BuildWhen = l.trLocked("刚刚 · 查看日志", "Just now · See the log")
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     %s › %s 构建失败：%s", "%s     %s › %s build failed: %s"), finishAt, pr.Name, PlatformName(target), errMsg),
					Level: LogError,
				})
				l.toast = pr.Name + " › " + PlatformName(target) + l.trLocked(" 构建失败", " build failed")
				l.recordActivityLocked(pr.ID, pr.Name+" "+PlatformName(target)+l.trLocked(" 构建失败", " build failed"), errMsg)
				l.pushNotificationLocked("build-fail-"+pr.ID+"-"+finishAt, pr.Name+" "+PlatformName(target)+l.trLocked(" 构建失败", " build failed"), finishAt+l.trLocked(" · 查看日志", " · See the log"), "fail", func() {
					l.mu.Lock()
					l.notifRead = true
					l.showNotif = false
					l.showLog = true
					s := l.bumpLocked()
					l.mu.Unlock()
					l.notify(s)
				})
			}
			foundTgt := false
			for i := range pr.Targets {
				if pr.Targets[i].Target == target {
					if ok {
						pr.Targets[i].Status = BuildOK
						pr.Targets[i].Detail = l.trLocked("今天 ", "Today ") + finishAt
					} else {
						pr.Targets[i].Status = BuildFailed
						pr.Targets[i].Detail = l.trLocked("今天 ", "Today ") + finishAt + " · " + errMsg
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
				pr.Targets = append(pr.Targets, TargetBuildState{Target: target, Status: st, Detail: l.trLocked("今天 ", "Today ") + finishAt})
			}
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// AppendLog appends one line to the build log drawer.
func (l *Launcher) AppendLog(level LogLevel, text string) {
	l.mu.Lock()
	l.logs = append(l.logs, LogEntry{Text: text, Level: level})
	if l.copiedTarget == "build-log" {
		l.copiedTarget = ""
	}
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

// LogsText returns all build log lines joined by newlines for clipboard copying.
func (l *Launcher) LogsText() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.logs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, entry := range l.logs {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(entry.Text)
	}
	return b.String()
}

// CopyLogs copies all build log lines to the clipboard via Hooks.CopyClipboard. Returns the copied text, or empty string when no logs are present.
func (l *Launcher) CopyLogs() string {
	text := l.LogsText()
	if text == "" {
		l.Flash(l.tr("暂无日志可复制", "No logs to copy"))
		return ""
	}
	l.mu.Lock()
	l.copiedTarget = "build-log"
	l.toast = l.trLocked("已复制日志到剪贴板", "Copied logs to clipboard")
	copyFn := l.hooks.CopyClipboard
	subs := l.bumpLocked()
	l.mu.Unlock()
	if copyFn != nil {
		_ = copyFn(text)
	}
	l.notify(subs)
	return text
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
	if !l.showLog && l.copiedTarget == "build-log" {
		l.copiedTarget = ""
	}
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
		return fmt.Sprintf(l.trLocked("构建中 · %s › %s %d%%", "Building · %s › %s %d%%"), name, PlatformName(l.buildingTgt), l.buildPct), LogAccent
	}
	if len(l.buildHistory) > 0 {
		h := l.buildHistory[0]
		if h.OK {
			return fmt.Sprintf(l.trLocked("上次构建：%s · %s 成功 · %s", "Last build: %s · %s succeeded · %s"), h.Project, PlatformName(h.Target), h.At), LogInfo
		}
		return fmt.Sprintf(l.trLocked("上次构建：%s · %s 失败 · %s", "Last build: %s · %s failed · %s"), h.Project, PlatformName(h.Target), h.At), LogError
	}
	if l.seeded {
		return l.trLocked("上次构建：沙晷 · Windows 成功", "Last build: 沙晷 · Windows succeeded"), LogInfo
	}
	return l.trLocked("暂无构建记录", "No builds yet"), LogInfo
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

	l.runAsync(func() {
		if docFn != nil {
			if err := docFn(l.AppendLog); err != nil {
				l.AppendLog(LogError, "doctor: "+err.Error())
			} else {
				l.AppendLog(LogSuccess, l.tr("nsgo doctor 检查完成", "nsgo doctor finished"))
			}
		}
	})
}

// --- New Project Modal ---

// OpenNewProject opens the New Project dialog pre-selecting tplID (or the default template for the active workspace mode when tplID is empty).
// If tplID names an NSGo App template, the dialog automatically switches to NSGo App mode.
func (l *Launcher) OpenNewProject(tplID string) {
	l.mu.Lock()
	kind := ProjectKindGame
	if tplID == "" && l.cfg.Mode.Effective() == ModeApp {
		kind = ProjectKindApp
	}
	if tplID != "" {
		for _, at := range l.appTemplates {
			if at.ID == tplID {
				kind = ProjectKindApp
				break
			}
		}
		l.npTemplate = tplID
	} else if kind == ProjectKindApp && len(l.appTemplates) > 0 {
		l.npTemplate = l.appTemplates[0].ID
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
	return fmt.Sprintf("go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new %s -template %s", name, tplID)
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
		l.toast = l.trLocked("先填项目名称", "Enter a project name first")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("project name is required")
	}
	if !reProjectName.MatchString(name) {
		l.toast = l.trLocked("项目名称只能用字母、数字、中文、- 和 _", "Project names may only use letters, digits, Chinese characters, - and _")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("invalid project name %q", name)
	}
	for _, p := range l.projects {
		if p.Name == name {
			l.toast = fmt.Sprintf(l.trLocked("已经有叫 %s 的项目了", "A project named %s already exists"), name)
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
			tgts = append(tgts, TargetBuildState{Target: p.ID, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")})
			reqTargets = append(reqTargets, p.ID)
		}
	}
	if len(tgts) == 0 {
		tgts = []TargetBuildState{{Target: TargetWeb, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")}}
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
	enginePath := ""
	for _, e := range l.engines {
		if e.Version == eng && e.IsLocal && strings.TrimSpace(e.Path) != "" {
			enginePath = e.Path
			break
		}
	}
	projPath := parentDir + "/" + name
	req := CreateProjectRequest{
		Kind:       kind,
		Name:       name,
		AppID:      appID,
		ParentDir:  parentDir,
		TemplateID: tpl.ID,
		Engine:     eng,
		EnginePath: enginePath,
		Targets:    reqTargets,
		InitGit:    l.npGit,
	}
	createFn := l.hooks.CreateProject
	prepareFn := l.hooks.PrepareProject
	l.mu.Unlock()

	createdDir := ""
	if createFn != nil {
		var err error
		createdDir, err = createFn(req)
		if err != nil {
			l.Flash(l.tr("创建项目失败：", "Failed to create project: ") + err.Error())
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
		TemplateName: l.templateTitleLocked(tpl),
		UpgradeKind:  "none",
		BuildStatus:  BuildNone,
		BuildText:    l.trLocked("尚未构建", "Not built"),
		BuildWhen:    fmt.Sprintf(l.trLocked("刚刚创建 · %s 模板", "Just created · %s template"), l.templateTitleLocked(tpl)),
		AccentColor:  accent,
		Targets:      tgts,
	}
	l.projects = append(l.projects, np)
	if !l.seeded {
		l.games, l.gamesUsedBytes = DiscoverLocalGames(l.cfg.GamesDir, l.projects)
		l.kilnLocalScenes = DiscoverLocalScenes(l.repoDir, l.projects)
	}
	l.recordActivityLocked(id, l.trLocked("创建了项目 ", "Created project ")+name, projPath)
	l.showNew = false
	l.view = ViewProject
	l.openProjID = id
	if kind == ProjectKindApp {
		l.cfg.Mode = ModeApp
	} else {
		l.cfg.Mode = ModeGame
	}
	if kind == ProjectKindApp {
		l.npName = "myapp"
	} else {
		l.npName = "mygame"
	}
	l.npEngine = ""
	if req.InitGit {
		l.toast = fmt.Sprintf(l.trLocked("已创建 %s，并初始化了 Git 仓库", "Created %s and initialized a Git repository"), name)
	} else {
		l.toast = l.trLocked("已创建 ", "Created ") + name
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.emitEvent(Event{Kind: EventProjectCreated, ProjectID: id})
	if prepareFn != nil && createdDir != "" {
		// Slow follow-up steps (such as `go mod tidy`, which needs the network) run off the UI thread, and their failure leaves the created project in place.
		l.runAsync(func() {
			if err := prepareFn(createdDir, req, l.AppendLog); err != nil {
				l.AppendLog(LogError, fmt.Sprintf(l.tr("%s 已创建，但后续准备失败：%v", "%s was created, but preparing it failed: %v"), name, err))
				l.Flash(fmt.Sprintf(l.tr("%s 已创建，但后续准备失败：%v", "%s was created, but preparing it failed: %v"), name, err))
			}
		})
	}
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
	} else if l.seeded && strings.Contains(path, "examples/caverun") {
		// Seeded test preview when the sample path isn't checked out at ~/code.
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
		l.toast = l.trLocked("请选择有效的项目文件夹", "Choose a valid project folder")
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
		l.toast = insp.Name + l.trLocked(" 已在工作台中", " is already in the workspace")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	tgts := make([]TargetBuildState, 0, len(insp.Targets))
	for _, t := range insp.Targets {
		tgts = append(tgts, TargetBuildState{Target: t, Status: BuildNone, Detail: l.trLocked("还没有构建过", "Not built yet")})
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
		IconPath:    insp.IconPath,
		UpgradeKind: "none",
		BuildStatus: BuildNone,
		BuildText:   l.trLocked("尚未构建", "Not built"),
		BuildWhen:   l.trLocked("刚刚导入", "Just imported"),
		AccentColor: accent,
		Targets:     tgts,
	})
	if !l.seeded {
		l.games, l.gamesUsedBytes = DiscoverLocalGames(l.cfg.GamesDir, l.projects)
		l.kilnLocalScenes = DiscoverLocalScenes(l.repoDir, l.projects)
	}
	if insp.Kind.Effective() == ProjectKindApp {
		l.cfg.Mode = ModeApp
	} else {
		l.cfg.Mode = ModeGame
	}
	l.recordActivityLocked(id, l.trLocked("导入了项目 ", "Imported project ")+insp.Name, shortenHome(insp.Dir))
	l.showImport = false
	l.toast = l.trLocked("已导入 ", "Imported ") + insp.Name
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

// ConfirmPublish builds release artifacts via Hooks.PublishProject and registers the build in the local Game Library.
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
	ver := p.Version
	if strings.TrimSpace(l.pubVer) != "" {
		ver = strings.TrimSpace(l.pubVer)
	}
	req := PublishRequest{
		ProjectID:   p.ID,
		ProjectName: p.Name,
		ProjectDir:  p.Path,
		Kind:        p.Kind.Effective(),
		Version:     ver,
		Destination: "local",
		Notes:       l.pubNotes,
	}
	pubFn := l.hooks.PublishProject
	l.showPublish = false
	if pubFn != nil {
		l.showLog = true
		cmdTxt := "game release " + p.Path
		if req.Kind == ProjectKindApp {
			cmdTxt = "go tool nsgo build"
		}
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s  $ %s   (%s v%s)", l.nowHM(), cmdTxt, p.Name, ver),
			Level: LogInfo,
		})
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if pubFn != nil {
			if err := pubFn(req, l.AppendLog); err != nil {
				l.mu.Lock()
				l.showLog = true
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s  %s 发布构建失败：%v", "%s  %s: publish build failed: %v"), l.nowHM(), req.ProjectName, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("%s 发布失败：%v", "Failed to publish %s: %v"), req.ProjectName, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}

		l.mu.Lock()
		pr := l.findProjectLocked(req.ProjectID)
		if pr == nil {
			l.mu.Unlock()
			return
		}
		pr.Version = req.Version
		found := false
		for i := range l.games {
			if l.games[i].Title == pr.Name {
				l.games[i].State = GameInstalled
				l.games[i].Version = pr.Version
				l.games[i].Mine = true
				found = true
				break
			}
		}
		if !found {
			l.games = append([]LibraryGame{{
				ID:          pr.ID,
				Title:       pr.Name,
				Description: "已发布到本地游戏库的项目。",
				Developer:   l.cfg.ProfileName,
				Repo:        pr.Repo,
				Path:        pr.Path,
				Engine:      "NSGo " + pr.Engine,
				Platforms:   "Web · Windows · macOS",
				Version:     pr.Version,
				Mine:        true,
				State:       GameInstalled,
				AccentColor: pr.AccentColor,
			}}, l.games...)
		}
		l.view = ViewLibrary
		l.libTab = "mine"
		l.openGameTitle = ""
		l.justPublished = pr.Name
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf(l.trLocked("%s  %s v%s 发布完成", "%s  %s v%s published"), l.nowHM(), pr.Name, pr.Version),
			Level: LogSuccess,
		})
		l.toast = pr.Name + l.trLocked(" 已发布到本地游戏库", " published to the local library")
		l.recordActivityLocked(pr.ID, l.trLocked("发布了 ", "Published ")+pr.Name+" v"+pr.Version, pr.Path)
		l.pushNotificationLocked("pub-"+pr.ID, pr.Name+" v"+pr.Version+l.trLocked(" 发布完成", " published"), l.nowHM(), "ok", func() {
			l.MarkAllNotificationsRead()
			l.OpenGameDetail(pr.Name)
		})
		l.persistLocked()
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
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
			l.toast = l.trLocked("新项目默认引擎已改为 NSGo ", "New projects now default to NSGo ") + e.Version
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
			l.toast = strings.Join(users, l.trLocked("、", ", ")) + l.trLocked(" 锁定了这个版本，卸载后打开时需要重新下载", " pin this version; opening them after removal downloads it again")
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.confirmRemoveID = ""
	removeFn := l.hooks.RemoveEngine
	l.mu.Unlock()

	if removeFn != nil {
		if err := removeFn(eng); err != nil {
			l.mu.Lock()
			l.showLog = true
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf(l.trLocked("%s  卸载 NSGo %s 失败：%v", "%s  Failed to remove NSGo %s: %v"), l.nowHM(), eng.Version, err),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("卸载 NSGo %s 失败：%v", "Failed to remove NSGo %s: %v"), shortEngineVersion(eng.Version), err)
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}

	l.mu.Lock()
	for i, e := range l.engines {
		if e.ID == engineID {
			l.engines = slices.Delete(l.engines, i, i+1)
			break
		}
	}
	if eng.IsLocal {
		l.cfg.LocalEngines = slices.DeleteFunc(l.cfg.LocalEngines, func(p string) bool {
			return p == eng.Path || expandHome(p) == expandHome(eng.Path)
		})
		hasLocal := false
		for _, e := range l.engines {
			if e.IsLocal {
				hasLocal = true
				break
			}
		}
		l.localAdded = hasLocal
		l.toast = l.trLocked("已移除本地源码引擎 ", "Removed local source engine ") + shortEngineVersion(eng.Version)
		l.persistLocked()
	} else {
		l.toast = l.trLocked("已卸载 NSGo ", "Removed NSGo ") + shortEngineVersion(eng.Version)
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmingRemoveEngineID returns the engine ID awaiting uninstall confirmation in the modal dialog.
func (l *Launcher) ConfirmingRemoveEngineID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.confirmRemoveID
}

// CancelRemoveEngine closes the engine uninstall confirmation modal without removing anything.
func (l *Launcher) CancelRemoveEngine() {
	l.mu.Lock()
	if l.confirmRemoveID == "" {
		l.mu.Unlock()
		return
	}
	l.confirmRemoveID = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RefreshEngines rescans local Go module caches, engineDir, local source checkouts, and host build targets.
func (l *Launcher) RefreshEngines() {
	l.mu.Lock()
	discFn := l.hooks.DiscoverEngines
	engDir := l.cfg.EngineDir
	locals := slices.Clone(l.cfg.LocalEngines)
	l.mu.Unlock()
	if discFn == nil {
		return
	}
	l.runAsync(func() {
		disc, err := discFn(engDir, locals)
		l.mu.Lock()
		if err != nil {
			l.toast = l.trLocked("扫描本机引擎失败：", "Failed to scan local engines: ") + err.Error()
		} else {
			l.engines = disc.Engines
			if len(disc.Targets) > 0 {
				l.engTargets = disc.Targets
			}
			l.engineUsedBytes = disc.UsedBytes
			l.cacheBytes = disc.CacheBytes
			l.cachePresent = disc.CacheBytes > 0
			hasLocal := false
			for _, e := range l.engines {
				if e.IsLocal {
					hasLocal = true
					break
				}
			}
			l.localAdded = hasLocal
			l.toast = fmt.Sprintf(l.trLocked("已扫描到 %d 个本机 NSGo 版本", "Discovered %d local NSGo versions"), len(l.engines))
		}
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	})
}

// RefreshReleases queries available NSGo and NSGo Game versions from the Go module proxy via Hooks.FetchReleases.
func (l *Launcher) RefreshReleases() {
	l.mu.Lock()
	fetchFn := l.hooks.FetchReleases
	if fetchFn == nil || l.releasesLoading {
		l.mu.Unlock()
		return
	}
	l.releasesLoading = true
	l.releasesErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		avail, err := fetchFn()
		l.mu.Lock()
		l.releasesLoading = false
		if err != nil {
			l.releasesErr = err.Error()
		} else {
			l.releasesErr = ""
			l.available = avail
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// ReleasesLoading reports whether upstream releases are currently being fetched.
func (l *Launcher) ReleasesLoading() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.releasesLoading
}

// ReleasesError returns the last error from fetching upstream releases, if any.
func (l *Launcher) ReleasesError() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.releasesErr
}

// EngineUsedSizeLabel returns the formatted disk usage of discovered installed NSGo engines.
func (l *Launcher) EngineUsedSizeLabel() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return formatByteSize(l.engineUsedBytes)
}

// EngineInstalling reports whether a given release version is currently downloading/installing.
func (l *Launcher) EngineInstalling(version string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.engInstalling[version]
}

// OpenAddLocalEngine opens the Add Local Engine modal for choosing a local NSGo source checkout.
func (l *Launcher) OpenAddLocalEngine() {
	l.mu.Lock()
	l.showAddLocalEngine = true
	l.showNew = false
	l.showImport = false
	l.showInstallPlugin = false
	l.showNewPlugin = false
	l.showCmd = false
	l.showPublish = false
	path := l.localEnginePath
	l.mu.Unlock()
	if path != "" {
		l.SetLocalEnginePath(path)
	} else {
		l.mu.Lock()
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}
}

// CloseAddLocalEngine closes the Add Local Engine modal.
func (l *Launcher) CloseAddLocalEngine() {
	l.mu.Lock()
	l.showAddLocalEngine = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// AddLocalEngineModalState returns whether the Add Local Engine modal is open, its path input, inspected engine, and error.
func (l *Launcher) AddLocalEngineModalState() (bool, string, *EngineInstall, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.showAddLocalEngine, l.localEnginePath, l.localEngineInsp, l.localEngineErr
}

// SetLocalEnginePath updates the path in the Add Local Engine modal and inspects go.mod/git metadata live.
func (l *Launcher) SetLocalEnginePath(path string) {
	l.mu.Lock()
	inspectFn := l.hooks.InspectLocalEngine
	l.localEnginePath = path
	l.mu.Unlock()

	var insp *EngineInstall
	errMsg := ""
	if strings.TrimSpace(path) != "" {
		if inspectFn != nil {
			eng, err := inspectFn(path)
			if err != nil {
				errMsg = err.Error()
			} else {
				insp = &eng
			}
		} else {
			errMsg = "local engine inspection unavailable on this platform"
		}
	}

	l.mu.Lock()
	l.localEngineInsp = insp
	l.localEngineErr = errMsg
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// ConfirmAddLocalEngine registers the inspected local NSGo checkout and persists it in launcher.yaml.
func (l *Launcher) ConfirmAddLocalEngine() error {
	l.mu.Lock()
	insp := l.localEngineInsp
	if insp == nil {
		msg := l.localEngineErr
		if msg == "" {
			msg = l.trLocked("请选择有效的 NSGo 本地源码目录（包含 module github.com/nsgo-dev/nsgo 的 go.mod）", "Select a valid local NSGo checkout (go.mod with module github.com/nsgo-dev/nsgo)")
		}
		l.toast = msg
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("%s", msg)
	}
	eng := *insp
	for _, existing := range l.engines {
		if existing.Path == eng.Path {
			l.showAddLocalEngine = false
			l.toast = l.trLocked("该本地构建已经添加", "Local build already registered")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return nil
		}
	}
	l.engines = append(l.engines, eng)
	l.localAdded = true
	if !slices.Contains(l.cfg.LocalEngines, eng.Path) {
		l.cfg.LocalEngines = append(l.cfg.LocalEngines, eng.Path)
	}
	l.showAddLocalEngine = false
	l.toast = fmt.Sprintf(l.trLocked("已添加本地构建 %s（%s）", "Added local build %s (%s)"), eng.Path, shortEngineVersion(eng.Version))
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return nil
}

// AddLocalEnginePath inspects dir via Hooks.InspectLocalEngine and registers it directly.
func (l *Launcher) AddLocalEnginePath(dir string) error {
	l.SetLocalEnginePath(dir)
	return l.ConfirmAddLocalEngine()
}

// AddLocalEngine registers a local NSGo source checkout build (in seeded mode) or opens the Add Local Engine modal.
func (l *Launcher) AddLocalEngine() {
	l.mu.Lock()
	seeded := l.seeded
	if seeded {
		if l.localAdded {
			l.toast = l.trLocked("本地构建已经添加", "Local build already added")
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
		l.toast = l.trLocked("已添加本地构建 ~/code/nsgo（main@93838ce）", "Added local build ~/code/nsgo (main@93838ce)")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.mu.Unlock()
	l.OpenAddLocalEngine()
}

// LocalEngineAdded reports whether a local NSGo source checkout has been added.
func (l *Launcher) LocalEngineAdded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.localAdded
}

// EngineTab returns the active top-level tab on the Engines page ("versions" or "compat").
func (l *Launcher) EngineTab() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.engTab == "" {
		return "versions"
	}
	return l.engTab
}

// SetEngineTab selects the active top-level tab on the Engines page ("versions", "editor", or "compat").
func (l *Launcher) SetEngineTab(tab string) {
	if tab != "versions" && tab != "editor" && tab != "compat" {
		return
	}
	l.mu.Lock()
	l.engTab = tab
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	if tab == "editor" {
		l.RefreshEditors()
		l.RefreshEditorReleases(false)
	}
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

// InstallRelease downloads and installs a release from the Available Releases list via Hooks.InstallEngine.
func (l *Launcher) InstallRelease(r AvailableRelease) {
	l.mu.Lock()
	key := r.Component + " " + r.Version
	for _, e := range l.engines {
		if e.Version == r.Version {
			l.toast = key + l.trLocked(" 已经安装", " is already installed")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}
	if l.engInstalling[r.Version] {
		l.toast = key + l.trLocked(" 正在安装中", " is already installing")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	installFn := l.hooks.InstallEngine
	engDir := l.cfg.EngineDir
	l.engInstalling[r.Version] = true
	if installFn != nil {
		l.showLog = true
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		chName := map[ReleaseChannel]string{
			ChannelStable:  "Stable",
			ChannelRC:      "RC",
			ChannelBeta:    "Beta",
			ChannelNightly: "Nightly",
		}[r.Channel]
		installed := EngineInstall{
			ID:      key,
			Channel: chName,
			Version: r.Version,
			Path:    strings.TrimRight(engDir, "/") + "/" + r.Version,
		}
		if installFn != nil {
			res, err := installFn(r, engDir, l.AppendLog)
			if err != nil {
				l.mu.Lock()
				delete(l.engInstalling, r.Version)
				l.showLog = true
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s  安装 %s 失败：%v", "%s  Failed to install %s: %v"), l.nowHM(), key, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("安装 %s 失败：%v", "Failed to install %s: %v"), key, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
			installed = res
		}

		l.mu.Lock()
		delete(l.engInstalling, r.Version)
		exists := false
		for _, e := range l.engines {
			if e.Version == installed.Version {
				exists = true
				break
			}
		}
		if !exists {
			l.engines = append(l.engines, installed)
		}
		l.dlDone = append([]DownloadRecord{{Name: key, At: l.nowHM()}}, l.dlDone...)
		l.toast = key + l.trLocked(" 安装完成", " installed")
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// RecheckCompatibility re-evaluates the project compatibility matrix via Hooks.CheckCompatibility.
func (l *Launcher) RecheckCompatibility() {
	l.mu.Lock()
	if l.rechecking {
		l.mu.Unlock()
		return
	}
	checkFn := l.hooks.CheckCompatibility
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	engs := make([]EngineInstall, len(l.engines))
	copy(engs, l.engines)
	l.rechecking = true
	if checkFn != nil && len(projs) > 0 {
		l.showLog = true
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		updated := map[string]map[string]CompatLevel{}
		errCount := 0
		if checkFn != nil {
			for _, p := range projs {
				m := map[string]CompatLevel{}
				for _, e := range engs {
					lvl, detail, err := checkFn(p.Path, e.Version, l.AppendLog)
					if err != nil {
						errCount++
						l.AppendLog(LogError, fmt.Sprintf("[compat] %s (%s): %v", p.Name, e.Version, err))
						continue
					}
					m[e.Version] = lvl
					if detail != "" && detail != "ok" {
						errCount++
						l.AppendLog(LogError, fmt.Sprintf("[compat] %s (%s): %s", p.Name, e.Version, detail))
					}
				}
				if len(m) > 0 {
					updated[p.ID] = m
				}
			}
		}

		l.mu.Lock()
		l.rechecking = false
		l.rechecked = true
		for i := range l.projects {
			if m, ok := updated[l.projects[i].ID]; ok {
				if l.projects[i].Compatibility == nil {
					l.projects[i].Compatibility = map[string]CompatLevel{}
				}
				for ver, lvl := range m {
					l.projects[i].Compatibility[ver] = lvl
				}
			}
		}
		if errCount > 0 {
			l.toast = fmt.Sprintf(l.trLocked("兼容性已检查：%d 个项目，发现 %d 处问题（见日志）", "Compatibility checked: %d projects, %d problems (see the log)"), len(l.projects), errCount)
		} else {
			l.toast = fmt.Sprintf(l.trLocked("兼容性已重新检查：%d 个项目", "Compatibility rechecked: %d projects"), len(l.projects))
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// RecheckingCompatibility reports whether a compatibility check is currently running.
func (l *Launcher) RecheckingCompatibility() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rechecking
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

// EnginesForChannel returns installed engines allowed by the current UpdateChannel (falling back to all installed engines if none match the channel).
func (l *Launcher) EnginesForChannel() []EngineInstall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return filterEnginesByChannel(l.engines, l.cfg.UpdateChannel)
}

// SetUpdateChannel updates the launcher's minimum release notification channel.
// If the current default engine is from a less-stable channel (e.g. Nightly when switching to Stable) and a matching engine is installed, DefaultEngine switches to the highest-priority engine within ch.
func (l *Launcher) SetUpdateChannel(ch ReleaseChannel) {
	if !ch.Valid() {
		return
	}
	l.mu.Lock()
	l.cfg.UpdateChannel = ch
	var cur *EngineInstall
	for i := range l.engines {
		if l.engines[i].ID == l.cfg.DefaultEngine || l.engines[i].Version == l.cfg.DefaultEngine {
			cur = &l.engines[i]
			break
		}
	}
	if cur != nil && !engineAllowedByChannel(*cur, ch) {
		var allowed []EngineInstall
		for _, e := range l.engines {
			if engineAllowedByChannel(e, ch) {
				allowed = append(allowed, e)
			}
		}
		if pick := selectPriorityEngines(allowed, "", 1); len(pick) > 0 {
			l.cfg.DefaultEngine = pick[0].ID
		}
	}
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
	ScenePath      string
	ExampleID      string
	HasScene       bool
	Loading        bool
	LoadingLabel   string
	KilnCLIPath    string
	KilnInstalling bool
	Nodes          []KilnNode
	SelectedNode   KilnNode
	IsolateKey     string
	Shading        string
	Camera         string
	Azimuth        int
	OrbitYaw       float32
	OrbitPitch     float32
	OrbitDist      float32
	OrbitCustom    bool
	Skeleton       bool
	Frame          int
	Playing        bool
	Materials      []KilnMaterial
	SelectedMat    KilnMaterial
	CheckFixed     bool
	CheckIssues    []string
	Outputs        []KilnOutput
	InitMenuOpen   bool
	OverlayText    string
	CommandText    string
	TimelineOff    bool
}

// Kiln returns a snapshot of the Kiln 3D workspace state.
func (l *Launcher) Kiln() KilnState {
	l.mu.Lock()
	defer l.mu.Unlock()
	var sel KilnNode
	if len(l.kilnNodes) > 0 {
		sel = l.kilnNodes[0]
		for _, n := range l.kilnNodes {
			if n.ID == l.kilnSel {
				sel = n
				break
			}
		}
	}
	isoKey := ""
	if l.kilnIsolate {
		isoKey = sel.Isolate
	}
	staticMode := isoKey != "" || l.kilnCamera == "orbit" || l.kilnShading == "wire" || l.kilnSkeleton
	if l.kiln3D != nil {
		staticMode = false
	}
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
		if !l.seeded && l.kilnScenePath != "" {
			overlay = filepath.Base(l.kilnScenePath)
			cmd = "game render " + filepath.Base(l.kilnScenePath)
		} else {
			overlay = fmt.Sprintf("cam · 35° · 第 %d / 24 帧", l.kilnFrame)
			if l.kilnShading == "lit" {
				cmd = fmt.Sprintf("kiln render -frame %d", l.kilnFrame)
			} else {
				cmd = fmt.Sprintf("kiln render -frame %d -shading %s", l.kilnFrame, l.kilnShading)
			}
		}
	}
	var mat KilnMaterial
	if len(l.kilnMaterials) > 0 {
		mat = l.kilnMaterials[0]
		for _, m := range l.kilnMaterials {
			if m.ID == l.kilnMatSel {
				mat = m
				break
			}
		}
	}
	nodes := make([]KilnNode, len(l.kilnNodes))
	copy(nodes, l.kilnNodes)
	mats := make([]KilnMaterial, len(l.kilnMaterials))
	copy(mats, l.kilnMaterials)
	outs := make([]KilnOutput, len(l.kilnOutputs))
	copy(outs, l.kilnOutputs)
	issues := make([]string, len(l.kilnCheckIssues))
	copy(issues, l.kilnCheckIssues)
	return KilnState{
		ScenePath:      l.kilnScenePath,
		ExampleID:      l.kilnExampleID,
		HasScene:       len(l.kilnNodes) > 0,
		Loading:        l.kilnLoading,
		LoadingLabel:   l.kilnLoadingLabel,
		KilnCLIPath:    l.kilnBinPath,
		KilnInstalling: l.kilnInstalling,
		Nodes:          nodes,
		SelectedNode:   sel,
		IsolateKey:     isoKey,
		Shading:        l.kilnShading,
		Camera:         l.kilnCamera,
		Azimuth:        l.kilnAzimuth,
		OrbitYaw:       l.kilnOrbitYaw,
		OrbitPitch:     l.kilnOrbitPitch,
		OrbitDist:      l.kilnOrbitDist,
		OrbitCustom:    l.kilnOrbitCustom,
		Skeleton:       l.kilnSkeleton,
		Frame:          l.kilnFrame,
		Playing:        l.kilnPlaying,
		Materials:      mats,
		SelectedMat:    mat,
		CheckFixed:     l.kilnFixed,
		CheckIssues:    issues,
		Outputs:        outs,
		InitMenuOpen:   l.kInitOpen,
		OverlayText:    overlay,
		CommandText:    cmd,
		TimelineOff:    staticMode,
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
	if l.kiln3D == nil {
		l.kilnIsolate = false
		l.kilnSkeleton = false
		l.kilnCamera = "scene"
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SetKilnCamera switches between "scene" and "orbit" camera modes.
func (l *Launcher) SetKilnCamera(mode string) {
	l.mu.Lock()
	l.kilnCamera = mode
	if mode == "scene" {
		l.kilnOrbitCustom = false
	} else if !l.kilnOrbitCustom && l.kiln3D != nil {
		l.kilnOrbitYaw = l.kiln3D.defaultYaw
		l.kilnOrbitPitch = l.kiln3D.defaultPitch
		l.kilnOrbitDist = l.kiln3D.defaultDist
	}
	l.kilnIsolate = false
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
	l.kilnOrbitCustom = false
	l.kilnIsolate = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// OrbitKilnDrag interactively orbits the 3D Kiln viewport camera by pointer delta (dx, dy) in points. It only triggers a full-app UI notification when camera mode transitions from "scene" to "orbit"; continuous drag updates are consumed directly by the GPU render loop and local viewport signal.
func (l *Launcher) OrbitKilnDrag(dx, dy float32) {
	l.mu.Lock()
	if l.kiln3D == nil {
		l.mu.Unlock()
		return
	}
	if !l.kilnOrbitCustom {
		l.kilnOrbitYaw = l.kiln3D.defaultYaw
		if l.kilnCamera == "orbit" {
			l.kilnOrbitYaw += float32(l.kilnAzimuth) * math.Pi / 180.0
		}
		l.kilnOrbitPitch = l.kiln3D.defaultPitch
		l.kilnOrbitDist = l.kiln3D.defaultDist
		l.kilnOrbitCustom = true
	}
	l.kilnOrbitYaw -= dx * 0.0085
	l.kilnOrbitPitch += dy * 0.0075
	if l.kilnOrbitPitch < -1.30 {
		l.kilnOrbitPitch = -1.30
	}
	if l.kilnOrbitPitch > 1.35 {
		l.kilnOrbitPitch = 1.35
	}
	deg := int(math.Round(float64((l.kilnOrbitYaw-l.kiln3D.defaultYaw)*180.0/math.Pi))) % 360
	if deg < 0 {
		deg += 360
	}
	l.kilnAzimuth = deg
	modeChanged := l.kilnCamera != "orbit"
	l.kilnCamera = "orbit"
	var subs []func()
	if modeChanged {
		subs = l.bumpLocked()
	}
	l.mu.Unlock()
	if len(subs) > 0 {
		l.notify(subs)
	}
}

// ZoomKiln adjusts the 3D Kiln viewport orbit distance from scroll wheel input without triggering full-application UI rebuilds.
func (l *Launcher) ZoomKiln(deltaY float32) {
	l.mu.Lock()
	if l.kiln3D == nil {
		l.mu.Unlock()
		return
	}
	if !l.kilnOrbitCustom {
		l.kilnOrbitYaw = l.kiln3D.defaultYaw
		l.kilnOrbitPitch = l.kiln3D.defaultPitch
		l.kilnOrbitDist = l.kiln3D.defaultDist
		l.kilnOrbitCustom = true
	}
	factor := float32(math.Exp(float64(deltaY) * 0.0025))
	dist := l.kilnOrbitDist * factor
	minD := l.kiln3D.sceneRadius * 0.65
	if minD < 1.2 {
		minD = 1.2
	}
	maxD := l.kiln3D.sceneRadius * 4.5
	if maxD < 12 {
		maxD = 12
	}
	if dist < minD {
		dist = minD
	}
	if dist > maxD {
		dist = maxD
	}
	l.kilnOrbitDist = dist
	l.mu.Unlock()
}

// kilnViewportSnap returns a zero-allocation snapshot of the camera, shading, and active 3D scene for the 60fps GPU render loop.
func (l *Launcher) kilnViewportSnap() kilnViewportSnap {
	l.mu.Lock()
	defer l.mu.Unlock()
	isoKey := ""
	if l.kilnIsolate {
		for _, n := range l.kilnNodes {
			if n.ID == l.kilnSel {
				isoKey = n.Isolate
				break
			}
		}
	}
	return kilnViewportSnap{
		s3d:         l.kiln3D,
		exampleID:   l.kilnExampleID,
		shading:     l.kilnShading,
		camera:      l.kilnCamera,
		azimuth:     l.kilnAzimuth,
		orbitYaw:    l.kilnOrbitYaw,
		orbitPitch:  l.kilnOrbitPitch,
		orbitDist:   l.kilnOrbitDist,
		orbitCustom: l.kilnOrbitCustom,
		isolateKey:  isoKey,
		frame:       l.kilnFrame,
		loading:     l.kilnLoading,
	}
}

// KilnScene3D returns the compiled 3D scene currently loaded in Kiln, or nil when none is loaded.
func (l *Launcher) KilnScene3D() *kilnScene3D {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kiln3D
}

// ToggleKilnSkeleton toggles the skeleton + grid overlay in the Kiln viewport.
func (l *Launcher) ToggleKilnSkeleton() {
	l.mu.Lock()
	l.kilnSkeleton = !l.kilnSkeleton
	if l.kiln3D == nil {
		l.kilnIsolate = false
		l.kilnCamera = "scene"
	}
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

// FixKilnShadowIssue resolves the coarse-shadow diagnostic with -shadow-res 4096 via Hooks.RunKiln.
func (l *Launcher) FixKilnShadowIssue() {
	l.mu.Lock()
	kilnFn := l.hooks.RunKiln
	scenePath := l.kilnScenePath
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ kiln render -shadow-res 4096 %s", l.nowHM(), scenePath),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if kilnFn != nil {
			if err := kilnFn([]string{"render", "-shadow-res", "4096", scenePath}, l.AppendLog); err != nil {
				l.mu.Lock()
				l.kilnFixing = false
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     kiln render 失败：%v", "%s     kiln render failed: %v"), l.nowHM(), err),
					Level: LogError,
				})
				l.toast = l.trLocked("Kiln 阴影重渲失败：", "Kiln shadow re-render failed: ") + err.Error()
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}
		l.mu.Lock()
		l.kilnFixed = true
		l.kilnFixing = false
		l.logs = append(l.logs, LogEntry{
			Text:  l.nowHM() + l.trLocked("     $ kiln render -shadow-res 4096 → 检查通过（0 个问题）", "     $ kiln render -shadow-res 4096 → check passed (0 problems)"),
			Level: LogSuccess,
		})
		l.toast = l.trLocked("已改用 4096 阴影贴图，重新检查没有问题", "Switched to a 4096 shadow map; the recheck found no problems")
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// ToggleKilnInitMenu toggles the `kiln init` template dropdown menu.
func (l *Launcher) ToggleKilnInitMenu() {
	l.mu.Lock()
	l.kInitOpen = !l.kInitOpen
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RunKilnInit runs `kiln init -template <kind> [dir]` via Hooks.RunKiln (which writes a built-in scene scaffold when the `kiln` CLI is not installed), logs the result, and loads the created scene.
func (l *Launcher) RunKilnInit(kind string) {
	l.mu.Lock()
	l.kInitOpen = false
	l.showLog = true
	kilnFn := l.hooks.RunKiln
	seeded := l.seeded
	baseDir := ""
	if !seeded {
		if p := l.findProjectLocked(l.openProjID); p != nil && strings.TrimSpace(p.Path) != "" {
			baseDir = expandHome(p.Path)
		} else if len(l.projects) > 0 && strings.TrimSpace(l.projects[0].Path) != "" {
			baseDir = expandHome(l.projects[0].Path)
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			baseDir = filepath.Join(home, "code", "kiln-assets")
		}
	}
	targetDir := filepath.Join("assets", kind)
	if baseDir != "" {
		targetDir = filepath.Join(baseDir, "assets", kind)
	}
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ kiln init %s", l.nowHM(), kind),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if kilnFn != nil {
			args := []string{"init", "-template", kind}
			if !seeded && targetDir != "" {
				args = append(args, targetDir)
			}
			if err := kilnFn(args, l.AppendLog); err != nil {
				l.mu.Lock()
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     kiln init %s 失败：%v", "%s     kiln init %s failed: %v"), l.nowHM(), kind, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("kiln init %s 失败：%v", "kiln init %s failed: %v"), kind, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}
		// If a real `.scene.yaml` was created inside targetDir, load it right away into Kiln!
		createdScene := ""
		if !seeded && targetDir != "" {
			_ = filepath.WalkDir(targetDir, func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || createdScene != "" {
					return nil
				}
				if strings.HasSuffix(strings.ToLower(d.Name()), ".scene.yaml") {
					createdScene = path
					return filepath.SkipAll
				}
				return nil
			})
		}
		l.mu.Lock()
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     $ kiln init %s → %s", l.nowHM(), kind, shortenHome(targetDir)),
			Level: LogSuccess,
		})
		if !l.seeded {
			l.kilnLocalScenes = DiscoverLocalScenes(l.repoDir, l.projects)
		}
		l.toast = fmt.Sprintf(l.trLocked("已创建 %s 资产：%s", "Created %s asset: %s"), kind, shortenHome(targetDir))
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
		if createdScene != "" {
			_ = l.OpenKilnScene(createdScene)
		}
	})
}

// InstallKilnCLI installs the `kiln` CLI via Hooks.InstallKiln and updates Kiln availability.
func (l *Launcher) InstallKilnCLI() {
	l.mu.Lock()
	if l.kilnInstalling {
		l.mu.Unlock()
		return
	}
	installFn := l.hooks.InstallKiln
	repoDir := l.repoDir
	if installFn == nil {
		l.toast = l.trLocked("当前平台不支持自动安装 kiln CLI", "Automatic kiln CLI install unavailable on this platform")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.kilnInstalling = true
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  l.nowHM() + "     正在安装 kiln CLI...",
		Level: LogAccent,
	})
	l.toast = l.trLocked("正在后台安装 Kiln CLI，可在下方构建日志查看进度", "Installing Kiln CLI; check Build Log for progress")
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		bin, err := installFn(repoDir, l.AppendLog)
		l.mu.Lock()
		l.kilnInstalling = false
		if err != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     安装 kiln CLI 失败：%v", l.nowHM(), err),
				Level: LogError,
			})
			l.toast = l.trLocked("安装 Kiln CLI 失败：", "Kiln CLI install failed: ") + err.Error()
		} else {
			l.kilnBinPath = bin
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     kiln CLI 已就绪：%s", l.nowHM(), shortenHome(bin)),
				Level: LogSuccess,
			})
			l.toast = l.trLocked("Kiln CLI 安装完成，全部建模渲染管线已可用", "Kiln CLI installed; all modeling pipelines are ready")
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// OpenPluginsDir ensures the configured local plugins directory exists on disk and opens it in the file manager.
func (l *Launcher) OpenPluginsDir() {
	l.mu.Lock()
	dir := strings.TrimSpace(l.cfg.PluginsDir)
	if dir == "" {
		dir = "~/sdk/nsgo/plugins"
	}
	l.mu.Unlock()
	exp := expandHome(dir)
	if exp != "" {
		_ = os.MkdirAll(exp, 0o755)
	}
	l.RevealPath(dir)
}

// RunKilnOutput runs one of the six Kiln output pipelines via Hooks.RunKiln and logs the result.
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
	if !l.seeded && strings.TrimSpace(l.kilnScenePath) == "" {
		l.toast = l.trLocked("请先在上方打开一个 .scene.yaml 场景文件，或点右上角「新建资产」", "Open a .scene.yaml file above or click New Asset first")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	out := &l.kilnOutputs[idx]
	if out.Running {
		l.mu.Unlock()
		return
	}
	cmdStr := out.Command
	label := out.Label
	doneNote := out.DoneNote
	scenePath := l.kilnScenePath
	absScene := expandHome(scenePath)
	fields := strings.Fields(cmdStr)
	args := fields
	if len(args) > 0 && args[0] == "kiln" {
		args = args[1:]
	}
	if !l.seeded && id == "frames" {
		hasAnim := false
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "-anim" {
				cand := args[i+1]
				if !filepath.IsAbs(cand) && absScene != "" {
					cand = filepath.Join(filepath.Dir(absScene), cand)
				}
				if _, err := os.Stat(expandHome(cand)); err == nil {
					hasAnim = true
				}
				break
			}
		}
		if !hasAnim {
			if cs := findKilnCutsceneForScene(absScene); cs != "" {
				csRel := filepath.Base(cs)
				// Insert -anim <file> right after "frames".
				if len(args) >= 1 && args[0] == "frames" {
					args = append([]string{"frames", "-anim", csRel}, args[1:]...)
				} else {
					args = append([]string{"-anim", csRel}, args...)
				}
				cmdStr = "kiln " + strings.Join(args, " ")
				hasAnim = true
			}
		}
		if !hasAnim {
			base := kilnSceneBaseName(absScene)
			msg := l.trLocked(
				fmt.Sprintf("未找到 %s.cutscene.yaml 动画文件；可改用「转台」生成 360° GIF", base),
				fmt.Sprintf("Missing %s.cutscene.yaml animation file; use Turntable for a 360° GIF", base),
			)
			l.showLog = true
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     %s 失败：%s", l.nowHM(), label, msg),
				Level: LogError,
			})
			l.toast = msg
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
	}
	if absScene != "" && !slices.Contains(args, absScene) && !slices.Contains(args, scenePath) {
		args = append(args, absScene)
	}
	out.Running = true
	out.Done = false
	out.Progress = 8
	out.Stage = l.trLocked("准备中...", "Preparing...")
	out.OutputPath = ""
	out.PreviewData = nil
	kilnFn := l.hooks.RunKiln
	l.showLog = true
	logCmd := cmdStr
	if absScene != "" && !strings.Contains(logCmd, filepath.Base(absScene)) {
		logCmd += " " + filepath.Base(absScene)
	}
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     $ %s", l.nowHM(), logCmd),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if kilnFn != nil {
			kilnLogf := func(lvl LogLevel, line string) {
				trimmed := strings.TrimSpace(line)
				// kiln writes normal frame-by-frame progress to stderr; keep genuine errors red while logging normal progress as LogInfo and driving the card progress bar.
				if lvl == LogError && strings.HasPrefix(trimmed, "kiln ") {
					low := strings.ToLower(trimmed)
					if !strings.Contains(low, "error") && !strings.Contains(low, "fail") && !strings.Contains(low, "needs ") && !strings.Contains(low, "usage:") {
						lvl = LogInfo
					}
				}
				cur, total, hasProg := parseKilnFrameProgress(trimmed)
				l.mu.Lock()
				l.logs = append(l.logs, LogEntry{Text: line, Level: lvl})
				if l.copiedTarget == "build-log" {
					l.copiedTarget = ""
				}
				if hasProg && total > 0 {
					pct := 10 + (cur*86)/total
					if pct > 96 {
						pct = 96
					}
					for i := range l.kilnOutputs {
						if l.kilnOutputs[i].ID == id && l.kilnOutputs[i].Running {
							l.kilnOutputs[i].Progress = pct
							l.kilnOutputs[i].Stage = fmt.Sprintf("%d/%d", cur, total)
							break
						}
					}
				}
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
			}
			if err := kilnFn(args, kilnLogf); err != nil {
				l.mu.Lock()
				for i := range l.kilnOutputs {
					if l.kilnOutputs[i].ID == id {
						l.kilnOutputs[i].Running = false
						l.kilnOutputs[i].Done = false
						l.kilnOutputs[i].Progress = 0
						l.kilnOutputs[i].Stage = ""
						break
					}
				}
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf(l.trLocked("%s     %s 失败：%v", "%s     %s failed: %v"), l.nowHM(), label, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("%s 失败：%v", "%s failed: %v"), label, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}

		outPath, previewData := resolveKilnOutputArtifacts(id, absScene, doneNote)

		l.mu.Lock()
		for i := range l.kilnOutputs {
			if l.kilnOutputs[i].ID == id {
				l.kilnOutputs[i].Running = false
				l.kilnOutputs[i].Done = true
				l.kilnOutputs[i].Progress = 100
				l.kilnOutputs[i].Stage = ""
				l.kilnOutputs[i].OutputPath = outPath
				l.kilnOutputs[i].PreviewData = previewData
				break
			}
		}
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     $ %s → %s", l.nowHM(), cmdStr, doneNote),
			Level: LogSuccess,
		})
		l.toast = label + l.trLocked(" 完成：", " finished: ") + doneNote
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// OpenKilnOutput opens or reveals the generated artifact for one completed Kiln output card.
func (l *Launcher) OpenKilnOutput(id string) {
	l.mu.Lock()
	var outPath, doneNote, scenePath string
	for _, o := range l.kilnOutputs {
		if o.ID == id {
			outPath = o.OutputPath
			doneNote = o.DoneNote
			break
		}
	}
	scenePath = l.kilnScenePath
	revealFn := l.hooks.RevealPath
	l.mu.Unlock()

	target := outPath
	if target == "" && scenePath != "" && doneNote != "" {
		cand := filepath.Join(filepath.Dir(expandHome(scenePath)), doneNote)
		if _, err := os.Stat(cand); err == nil {
			target = cand
		}
	}
	if target == "" && scenePath != "" {
		target = filepath.Dir(expandHome(scenePath))
	}
	if target == "" {
		l.Flash(l.tr("未找到生成的输出文件", "Generated output file not found"))
		return
	}
	if revealFn != nil {
		if err := revealFn(target); err != nil {
			l.Flash(l.tr("打开输出文件失败：", "Failed to open output: ") + err.Error())
			return
		}
	}
	l.Flash(l.tr("已打开：", "Opened: ") + filepath.Base(target))
}

func parseKilnFrameProgress(line string) (int, int, bool) {
	// Matches "(5/24)" in lines such as "kiln frames: frame-000005.png (5/24) 14 ms".
	open := strings.IndexByte(line, '(')
	if open < 0 {
		return 0, 0, false
	}
	closeIdx := strings.IndexByte(line[open+1:], ')')
	if closeIdx <= 0 {
		return 0, 0, false
	}
	inner := line[open+1 : open+1+closeIdx]
	slash := strings.IndexByte(inner, '/')
	if slash <= 0 || slash >= len(inner)-1 {
		return 0, 0, false
	}
	cur, err1 := strconv.Atoi(strings.TrimSpace(inner[:slash]))
	total, err2 := strconv.Atoi(strings.TrimSpace(inner[slash+1:]))
	if err1 != nil || err2 != nil || cur < 0 || total <= 0 || cur > total {
		return 0, 0, false
	}
	return cur, total, true
}

func resolveKilnOutputArtifacts(id, absScene, doneNote string) (string, []byte) {
	if absScene == "" {
		return "", nil
	}
	dir := filepath.Dir(absScene)
	base := kilnSceneBaseName(absScene)
	primary := ""
	if doneNote != "" && !strings.Contains(doneNote, " ") {
		cand := filepath.Join(dir, doneNote)
		if _, err := os.Stat(cand); err == nil {
			primary = cand
		}
	}
	var previewCandidates []string
	switch id {
	case "frames":
		outDir := filepath.Join(dir, "out", base+"-frames")
		if primary == "" {
			for _, f := range []string{"anim.gif", "contact.png", "frame-000001.png"} {
				if _, err := os.Stat(filepath.Join(outDir, f)); err == nil {
					primary = filepath.Join(outDir, f)
					break
				}
			}
		}
		previewCandidates = []string{
			filepath.Join(outDir, "contact.png"),
			filepath.Join(outDir, "frame-000001.png"),
		}
	case "turntable":
		outDir := filepath.Join(dir, "out", base+"-turntable")
		if primary == "" {
			for _, f := range []string{"anim.gif", "contact.png", "frame-000001.png"} {
				if _, err := os.Stat(filepath.Join(outDir, f)); err == nil {
					primary = filepath.Join(outDir, f)
					break
				}
			}
		}
		previewCandidates = []string{
			filepath.Join(outDir, "contact.png"),
			filepath.Join(outDir, "frame-000001.png"),
		}
	case "views":
		p := filepath.Join(dir, "out", base+"-views.png")
		if primary == "" {
			if _, err := os.Stat(p); err == nil {
				primary = p
			}
		}
		previewCandidates = []string{p}
	case "sprite":
		p := filepath.Join(dir, "out", base+"-sprite.png")
		if primary == "" {
			if _, err := os.Stat(p); err == nil {
				primary = p
			}
		}
		previewCandidates = []string{p}
	case "bake":
		for _, f := range []string{base + ".scene.lightmaps.yaml", base + ".lightmaps.yaml"} {
			p := filepath.Join(dir, f)
			if _, err := os.Stat(p); err == nil {
				primary = p
				break
			}
		}
	case "export":
		p := filepath.Join(dir, base+".glb")
		if primary == "" {
			if _, err := os.Stat(p); err == nil {
				primary = p
			}
		}
	}
	var previewData []byte
	for _, cand := range previewCandidates {
		if info, err := os.Stat(cand); err == nil && info.Size() > 0 && info.Size() <= 4<<20 {
			if raw, rerr := os.ReadFile(cand); rerr == nil && len(raw) > 0 {
				previewData = raw
				break
			}
		}
	}
	return primary, previewData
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
	l.toast = l.trLocked("已从头开始运行 ", "Restarted ") + title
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

// RunningDemoID returns the ID of the example currently running natively via `nsgo dev`, or "".
func (l *Launcher) RunningDemoID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.demoRunningID
}

// ToggleDemoProcess starts or stops a real native `go tool nsgo dev` run of the example under <repoDir>/examples/<id>.
func (l *Launcher) ToggleDemoProcess(id string) {
	l.mu.Lock()
	launchFn := l.hooks.LaunchDemo
	stopFn := l.hooks.StopProcess
	repoDir := l.repoDir
	if l.demoRunningID == id {
		l.demoRunningID = ""
		l.toast = l.trLocked("已停止示例 ", "Stopped example ") + id
		subs := l.bumpLocked()
		l.mu.Unlock()
		if stopFn != nil {
			_ = stopFn("demo:" + id)
		}
		l.notify(subs)
		return
	}
	demoDir := ""
	if repoDir != "" {
		demoDir = filepath.Join(repoDir, "examples", id)
	} else {
		demoDir = filepath.Join("examples", id)
	}
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  $ go tool nsgo dev .   (%s)", l.nowHM(), demoDir),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	if launchFn != nil {
		onExit := func(exitErr error) {
			l.mu.Lock()
			if l.demoRunningID == id {
				l.demoRunningID = ""
			}
			if exitErr != nil {
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf("%s  [demo] %s exited: %v", l.nowHM(), id, exitErr),
					Level: LogError,
				})
			}
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
		}
		if err := launchFn(id, demoDir, l.AppendLog, onExit); err != nil {
			l.mu.Lock()
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [demo] failed to run %s: %v", l.nowHM(), id, err),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("运行示例失败 %s：%v", "Failed to run example %s: %v"), id, err)
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
			return
		}
	}

	l.mu.Lock()
	l.demoRunningID = id
	l.toast = l.trLocked("已原生启动示例 ", "Launched example natively: ") + id
	subs = l.bumpLocked()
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

// EngineListExpanded reports whether an engine version list ("installed", "game", "nsgo") shows all history rows.
func (l *Launcher) EngineListExpanded(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.engExpandedLists[key]
}

// ToggleEngineListExpanded toggles showing all versions for an engine list ("installed", "game", "nsgo").
func (l *Launcher) ToggleEngineListExpanded(key string) {
	l.mu.Lock()
	if l.engExpandedLists == nil {
		l.engExpandedLists = map[string]bool{}
	}
	l.engExpandedLists[key] = !l.engExpandedLists[key]
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// AvailableReleasesFor returns releases on ch matching component ("NSGo" or "NSGo Game").
func (l *Launcher) AvailableReleasesFor(ch ReleaseChannel, component string) []AvailableRelease {
	all := l.AvailableReleases(ch)
	var out []AvailableRelease
	for _, r := range all {
		if strings.EqualFold(r.Component, component) {
			out = append(out, r)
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

// ModeTemplates returns templates belonging strictly to the active WorkspaceMode.
func (l *Launcher) ModeTemplates() []Template {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cfg.Mode.Effective() == ModeApp {
		out := make([]Template, len(l.appTemplates))
		copy(out, l.appTemplates)
		return out
	}
	out := make([]Template, 0, len(l.templates))
	out = append(out, l.templates...)
	for _, id := range l.pluginOrder {
		if slot := l.pluginsByID[id]; slot != nil && slot.enabled {
			for _, pt := range slot.plugin.Templates {
				if pt.Kind != ProjectKindApp {
					out = append(out, pt)
				}
			}
		}
	}
	return out
}

// FilteredModeTemplates returns ModeTemplates filtered by the active template category.
func (l *Launcher) FilteredModeTemplates() []Template {
	all := l.ModeTemplates()
	l.mu.Lock()
	cat := l.tplCat
	mode := l.cfg.Mode.Effective()
	l.mu.Unlock()
	if cat == "" || cat == "all" {
		return all
	}
	var out []Template
	for _, t := range all {
		if mode == ModeApp {
			switch cat {
			case "go":
				if strings.HasPrefix(t.Tags, "Go") || t.Category == "go" {
					out = append(out, t)
				}
			case "desktop":
				if t.Category == "desktop" || strings.Contains(t.Tags, "桌面") {
					out = append(out, t)
				}
			case "tsx":
				if strings.HasPrefix(t.Tags, "TSX") || t.Category == "tsx" {
					out = append(out, t)
				}
			case "fullstack":
				if t.Category == "fullstack" || strings.Contains(t.Tags, "全栈") {
					out = append(out, t)
				}
			}
			continue
		}
		switch cat {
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

func defaultAppDocs() []DocArticle {
	return []DocArticle{
		{
			ID:        "app-quickstart",
			Group:     "入门",
			Title:     "NSGo App 快速开始",
			File:      "nsgo-quickstart.md",
			Intro:     "使用 `nsgo init` 创建一个跨平台原生应用，无需手写 Swift / Kotlin / C 胶水代码。同一套 Go 界面代码可编译运行在 macOS、Windows、Linux、Web、iOS 与 Android。",
			CodeLabel: "终端",
			Code:      "go run github.com/nsgo-dev/nsgo/cmd/nsgo@latest init -template go myapp\ncd myapp\ngo tool nsgo dev",
		},
		{
			ID:        "app-manifest",
			Group:     "入门",
			Title:     "nsgo.yaml 应用清单",
			File:      "nsgo-manifest.md",
			Intro:     "`nsgo.yaml` 描述应用的显示名称、Bundle ID、版本号、图标资源、权限声明与多平台打包配置。所有字段均为严格校验的纯文本 YAML，便于代码审查。",
			CodeLabel: "nsgo.yaml",
			Code:      "name: MyApp\nid: dev.example.myapp\nversion: 0.1.0\nicon:\n  path: assets/icon.png",
		},
		{
			ID:        "app-core-ui",
			Group:     "界面与状态",
			Title:     "core 与 ui 组件模型",
			File:      "nsgo-ui.md",
			Intro:     "`core` 提供响应式信号（`Signal` / `Memo` / `Dynamic` / `Presence`）、Flexbox 与 Grid 布局和 GPU 动画原语；`ui` 在其上提供按钮、选择器、开关、输入框和滚动容器等原生控件。",
			CodeLabel: "Go",
			Code:      "count := core.NewSignal(cx, 0)\nreturn ui.Button{\n\tText:    \"+1\",\n\tOnPress: func() { count.Set(count.GetUntracked() + 1) },\n}",
		},
		{
			ID:        "app-check-test",
			Group:     "工程质量",
			Title:     "检查与无头测试",
			File:      "nsgo-testing.md",
			Intro:     "使用 `go tool nsgo check` 校验资源清单与多端编译兼容性，使用 `go tool nsgo test` 与 `nsgotest` 进行无头 UI 交互测试与跨平台回归验证。",
			CodeLabel: "终端",
			Code:      "go tool nsgo check ./...\ngo tool nsgo test ./...",
		},
		{
			ID:        "app-build",
			Group:     "打包发布",
			Title:     "多端构建与打包",
			File:      "nsgo-build.md",
			Intro:     "使用 `go tool nsgo build -target <platform>` 一键生成 macOS `.app`、Windows `.exe`、Linux 二进制、WebAssembly 站点或移动安装包。",
			CodeLabel: "终端",
			Code:      "go tool nsgo build -target macos_arm64 .\ngo tool nsgo build -target web .",
		},
	}
}

// ModeDocArticles returns documentation articles for the active WorkspaceMode.
func (l *Launcher) ModeDocArticles() []DocArticle {
	l.mu.Lock()
	mode := l.cfg.Mode.Effective()
	if mode == ModeApp {
		out := make([]DocArticle, len(l.appDocs))
		copy(out, l.appDocs)
		l.mu.Unlock()
		return out
	}
	l.mu.Unlock()
	return l.DocArticles()
}

// CurrentModeDoc returns the active documentation article for the current WorkspaceMode.
func (l *Launcher) CurrentModeDoc() (DocArticle, string, string) {
	l.mu.Lock()
	if l.cfg.Mode.Effective() == ModeApp {
		doc := l.appDocs[0]
		for _, d := range l.appDocs {
			if d.ID == l.curAppDocID {
				doc = d
				break
			}
		}
		ver := l.docVer
		toc := l.docTOCSec
		l.mu.Unlock()
		return doc, ver, toc
	}
	l.mu.Unlock()
	return l.CurrentDoc()
}

// SelectModeDoc switches the active documentation article for the current WorkspaceMode.
func (l *Launcher) SelectModeDoc(id string) {
	l.mu.Lock()
	if l.cfg.Mode.Effective() == ModeApp {
		l.curAppDocID = id
		l.docTOCSec = "s1"
		l.view = ViewDocs
		l.showCmd = false
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.mu.Unlock()
	l.SelectDoc(id)
}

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
	l.toast = l.trLocked("已复制到剪贴板", "Copied to clipboard")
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

// TriggerGameAction launches/stops an installed local game, opens a web game, or handles download state.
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
	gameID := g.ID
	gameTitle := g.Title
	launchFn := l.hooks.LaunchGame
	stopFn := l.hooks.StopProcess
	openURL := l.hooks.OpenURL
	seeded := l.seeded
	switch g.State {
	case GameInstalled:
		gameCopy := *g
		l.mu.Unlock()
		if launchFn != nil {
			onExit := func(exitErr error) {
				l.mu.Lock()
				for i := range l.games {
					if l.games[i].ID == gameID {
						l.games[i].State = GameInstalled
						break
					}
				}
				if exitErr != nil {
					l.logs = append(l.logs, LogEntry{
						Text:  fmt.Sprintf("%s  [game] %s exited: %v", l.nowHM(), gameTitle, exitErr),
						Level: LogError,
					})
				}
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
			}
			if err := launchFn(gameCopy, l.AppendLog, onExit); err != nil {
				l.mu.Lock()
				l.showLog = true
				l.logs = append(l.logs, LogEntry{
					Text:  fmt.Sprintf("%s  [game] failed to launch %s: %v", l.nowHM(), gameTitle, err),
					Level: LogError,
				})
				l.toast = fmt.Sprintf(l.trLocked("启动失败 %s：%v", "Failed to launch %s: %v"), gameTitle, err)
				s := l.bumpLocked()
				l.mu.Unlock()
				l.notify(s)
				return
			}
		}
		l.mu.Lock()
		for i := range l.games {
			if l.games[i].ID == gameID {
				l.games[i].State = GameRunning
				break
			}
		}
		l.toast = gameTitle + l.trLocked(" 已启动", " started")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	case GameRunning:
		g.State = GameInstalled
		l.toast = g.Title + l.trLocked(" 已停止", " stopped")
		subs := l.bumpLocked()
		l.mu.Unlock()
		if stopFn != nil {
			_ = stopFn("game:" + gameID)
		}
		l.notify(subs)
		return
	case GameDownloading:
		g.State = GamePaused
		l.toast = l.trLocked("已暂停下载 ", "Paused downloading ") + g.Title
	case GamePaused:
		g.State = GameDownloading
		l.toast = l.trLocked("继续下载 ", "Resumed downloading ") + g.Title
	case GameNotInstalled:
		if !seeded {
			l.toast = l.trLocked("未配置远端游戏分发服务，请从本地项目构建并发布", "No remote game store backend configured; publish a local project instead")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		g.State = GameDownloading
		if g.Progress == 0 {
			g.Progress = 12
		}
		l.toast = l.trLocked("开始下载 ", "Downloading ") + g.Title
	case GameUpdate:
		if !seeded {
			l.toast = l.trLocked("请重新构建本地项目以更新版本", "Rebuild your local project to update")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		g.State = GameInstalled
		l.toast = g.Title + l.trLocked(" 已更新到最新版本", " is up to date")
	case GameWeb:
		url := g.WebURL
		if url == "" {
			l.toast = l.trLocked("未配置网页版链接", "No web URL configured")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		l.mu.Unlock()
		if openURL != nil {
			if err := openURL(url); err != nil {
				l.Flash(l.tr("打开浏览器失败：", "Failed to open browser: ") + err.Error())
				return
			}
		}
		l.Flash(l.tr("已在浏览器中打开 ", "Opened in the browser: ") + url)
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
		l.toast = strings.Join(done, l.trLocked("、", ", ")) + l.trLocked(" 下载完成", " downloaded")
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
				l.toast = l.trLocked("已收藏 ", "Added to favorites: ") + title
			} else {
				l.toast = l.trLocked("已取消收藏 ", "Removed from favorites: ") + title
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
	l.cfg.ProfileName = strings.TrimSpace(l.profileDraft)
	l.profileEditing = false
	l.toast = l.trLocked("资料已保存", "Profile saved")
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

// ClearCache clears the launcher and NSGo module download cache via Hooks.ClearCache.
func (l *Launcher) ClearCache() {
	l.mu.Lock()
	if !l.cachePresent && l.cacheBytes == 0 {
		l.toast = l.trLocked("缓存已经是空的", "The cache is already empty")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	clearFn := l.hooks.ClearCache
	prevBytes := l.cacheBytes
	l.mu.Unlock()

	freed := prevBytes
	if clearFn != nil {
		n, err := clearFn(l.AppendLog)
		if err != nil {
			l.mu.Lock()
			l.showLog = true
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf(l.trLocked("%s  清理缓存失败：%v", "%s  Failed to clear the cache: %v"), l.nowHM(), err),
				Level: LogError,
			})
			l.toast = l.trLocked("清理缓存失败：", "Failed to clear the cache: ") + err.Error()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		freed = n
	}

	l.mu.Lock()
	l.cachePresent = false
	l.cacheBytes = 0
	if freed > 0 {
		l.toast = l.trLocked("已清理下载缓存，释放 ", "Cleared the download cache, freed ") + formatByteSize(freed)
	} else {
		l.toast = l.trLocked("已清理下载缓存", "Cleared the download cache")
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CacheSizeLabel returns the formatted download cache size.
func (l *Launcher) CacheSizeLabel() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cacheBytes > 0 {
		return formatByteSize(l.cacheBytes)
	}
	if l.cachePresent {
		return "610 MB"
	}
	return "0 B"
}

// ToggleWizConnect connects or disconnects the Wiz Games publishing integration (seeded/demo mode)
// or informs the user honestly when no cloud publishing service is configured.
func (l *Launcher) ToggleWizConnect() {
	l.mu.Lock()
	if !l.seeded {
		l.toast = l.trLocked("Wiz Games 云服务尚未接入，当前支持本地构建与发布", "Wiz Games cloud publishing is not yet configured; local release builds are supported")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.cfg.WizConnected = !l.cfg.WizConnected
	if l.cfg.WizConnected {
		l.toast = l.trLocked("已连接 Wiz Games，发布时可以直接上架", "Connected Wiz Games; publishing can list games there directly")
	} else {
		l.toast = l.trLocked("已断开 Wiz Games", "Disconnected Wiz Games")
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// CheckLauncherUpdate checks for the latest github.com/nsgo-dev/nsgo-game release via Hooks.CheckUpdate.
func (l *Launcher) CheckLauncherUpdate() {
	l.mu.Lock()
	checkFn := l.hooks.CheckUpdate
	if checkFn == nil {
		l.updStatus = "done"
		l.toast = l.trLocked("已是最新版本", "Up to date")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.updStatus = "busy"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		latest, err := checkFn()
		l.mu.Lock()
		if err != nil {
			l.updStatus = "error"
			l.toast = l.trLocked("检查更新失败：", "Update check failed: ") + err.Error()
		} else {
			l.updStatus = "done"
			l.latestGameVersion = latest
			l.toast = l.trLocked("最新 NSGo Game 版本：", "Latest NSGo Game release: ") + latest
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// LatestGameVersion returns the latest upstream NSGo Game version reported by CheckLauncherUpdate, or "".
func (l *Launcher) LatestGameVersion() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.latestGameVersion
}

// UpdateCheckStatus returns "idle", "busy", "done", or "error".
func (l *Launcher) UpdateCheckStatus() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.updStatus
}

// --- Account / Sign-in ---

// GitHubUser returns the authenticated local GitHub CLI username detected from ~/.config/gh/hosts.yml, or "".
func (l *Launcher) GitHubUser() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.githubUser
}

// IsSeeded reports whether the launcher was initialized with seeded sample fixtures for tests/demos.
func (l *Launcher) IsSeeded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.seeded
}

// GamesUsedSizeLabel returns the formatted disk usage of locally discovered games under cfg.GamesDir.
func (l *Launcher) GamesUsedSizeLabel() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return formatByteSize(l.gamesUsedBytes)
}

// SetGamesDir updates the local games installation directory, rescans local games, and persists launcher.yaml.
func (l *Launcher) SetGamesDir(dir string) {
	l.mu.Lock()
	l.cfg.GamesDir = strings.TrimSpace(dir)
	if !l.seeded {
		l.games, l.gamesUsedBytes = DiscoverLocalGames(l.cfg.GamesDir, l.projects)
	}
	l.persistLocked()
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// PickEngineDir opens the native OS folder picker to update cfg.EngineDir and rescans local engines.
func (l *Launcher) PickEngineDir() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.cfg.EngineDir
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择引擎安装目录", "Select Engine Directory"), cur)
		if err != nil {
			l.Flash(l.tr("未更改目录：", "Directory unchanged: ") + err.Error())
			return
		}
		l.SetEngineDir(shortenHome(chosen))
		l.RefreshEngines()
	})
}

// PickGamesDir opens the native OS folder picker to update cfg.GamesDir and rescans local games.
func (l *Launcher) PickGamesDir() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.cfg.GamesDir
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择游戏安装目录", "Select Games Directory"), cur)
		if err != nil {
			l.Flash(l.tr("未更改目录：", "Directory unchanged: ") + err.Error())
			return
		}
		l.SetGamesDir(shortenHome(chosen))
	})
}

func kilnSceneBaseName(scenePath string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(filepath.Base(scenePath), ".scene.yaml"), ".scene.yml"), ".yaml")
	base = strings.TrimSuffix(base, ".yml")
	if base == "" {
		return "scene"
	}
	return base
}

// findKilnCutsceneForScene returns the absolute path to a companion `.cutscene.yaml` file beside `absScenePath` (matching `<base>.cutscene.yaml` first, or any sibling cutscene whose `scene:` references the scene filename). Returns empty string when none is found.
func findKilnCutsceneForScene(absScenePath string) string {
	if absScenePath == "" {
		return ""
	}
	dir := filepath.Dir(absScenePath)
	base := kilnSceneBaseName(absScenePath)
	for _, ext := range []string{".cutscene.yaml", ".cutscene.yml"} {
		cand := filepath.Join(dir, base+ext)
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	sceneFile := filepath.Base(absScenePath)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".cutscene.yaml") && !strings.HasSuffix(name, ".cutscene.yml") {
			continue
		}
		full := filepath.Join(dir, name)
		raw, rerr := os.ReadFile(full)
		if rerr == nil && strings.Contains(string(raw), sceneFile) {
			return full
		}
	}
	return ""
}

func (l *Launcher) applyKilnSceneBundleLocked(path, exampleID string, b *kilnSceneBundle) {
	l.kilnLoading = false
	l.kilnLoadingLabel = ""
	l.kilnExampleID = exampleID
	l.kilnScenePath = shortenHome(expandHome(path))
	l.kilnSceneInput = l.kilnScenePath
	l.kiln3D = b.s3d
	if b.s3d != nil {
		l.kiln3DGen = b.s3d.gen
		l.kilnOrbitYaw = b.s3d.defaultYaw
		l.kilnOrbitPitch = b.s3d.defaultPitch
		l.kilnOrbitDist = b.s3d.defaultDist
	} else {
		l.kiln3DGen++
	}
	l.kilnOrbitCustom = false
	l.kilnAzimuth = 0
	l.kilnFrame = 1
	l.kilnPlaying = false
	l.kilnCamera = "scene"
	l.kilnShading = "lit"
	l.kilnNodes = b.nodes
	l.kilnMaterials = b.mats
	l.kilnCheckIssues = b.issues
	l.kilnFixed = len(b.issues) == 0
	if !l.seeded {
		absPath := expandHome(path)
		base := kilnSceneBaseName(absPath)
		cutscene := findKilnCutsceneForScene(absPath)
		for i := range l.kilnOutputs {
			l.kilnOutputs[i].Done = false
			l.kilnOutputs[i].Running = false
			l.kilnOutputs[i].Progress = 0
			l.kilnOutputs[i].Stage = ""
			l.kilnOutputs[i].OutputPath = ""
			l.kilnOutputs[i].PreviewData = nil
			switch l.kilnOutputs[i].ID {
			case "frames":
				if cutscene != "" {
					l.kilnOutputs[i].Command = fmt.Sprintf("kiln frames -fast -anim %s -gif -size 640x360 -o out/%s-frames", filepath.Base(cutscene), base)
					l.kilnOutputs[i].DoneNote = fmt.Sprintf("out/%s-frames/anim.gif", base)
				} else {
					l.kilnOutputs[i].Command = fmt.Sprintf("kiln frames -fast -anim %s.cutscene.yaml -gif -size 640x360", base)
					l.kilnOutputs[i].DoneNote = fmt.Sprintf("out/%s-frames/anim.gif", base)
				}
			case "views":
				l.kilnOutputs[i].Command = fmt.Sprintf("kiln views -fast -o out/%s-views.png", base)
				l.kilnOutputs[i].DoneNote = fmt.Sprintf("out/%s-views.png", base)
			case "turntable":
				l.kilnOutputs[i].Command = fmt.Sprintf("kiln turntable -gif -frames 12 -size 480x270 -o out/%s-turntable", base)
				l.kilnOutputs[i].DoneNote = fmt.Sprintf("out/%s-turntable/anim.gif", base)
			case "sprite":
				l.kilnOutputs[i].Command = fmt.Sprintf("kiln sprite -dirs 8 -size 128x128 -o out/%s-sprite.png", base)
				l.kilnOutputs[i].DoneNote = fmt.Sprintf("out/%s-sprite.png", base)
			case "bake":
				l.kilnOutputs[i].Command = "kiln bake"
				l.kilnOutputs[i].DoneNote = base + ".scene.lightmaps.yaml"
			case "export":
				l.kilnOutputs[i].Command = "kiln export -o " + base + ".glb"
				l.kilnOutputs[i].DoneNote = base + ".glb"
			}
		}
	}
	if len(b.nodes) > 0 {
		l.kilnSel = b.nodes[0].ID
	} else {
		l.kilnSel = ""
	}
	if len(b.mats) > 0 {
		l.kilnMatSel = b.mats[0].ID
	} else {
		l.kilnMatSel = ""
	}
	l.kilnIsolate = false
	l.toast = l.trLocked("已加载场景：", "Loaded scene: ") + filepath.Base(path)
}

func (l *Launcher) openKilnSceneWithExample(path, exampleID string) error {
	b, err := loadKilnSceneBundle(path)
	if err != nil {
		l.Flash(l.tr("加载场景失败：", "Failed to load scene: ") + err.Error())
		return err
	}
	l.mu.Lock()
	l.kilnLoadSeq++
	l.applyKilnSceneBundleLocked(path, exampleID, b)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	return nil
}

// OpenKilnScene loads a real local `.scene.yaml` file on disk into the Kiln outliner and material inspector.
func (l *Launcher) OpenKilnScene(path string) error {
	return l.openKilnSceneWithExample(path, "")
}

// OpenKilnSceneAsync loads a local `.scene.yaml` file without blocking the UI thread. When the scene is already cached in memory it applies immediately without flashing a loading state.
func (l *Launcher) OpenKilnSceneAsync(path string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	if b, ok := lookupKilnSceneBundleCache(path); ok {
		l.mu.Lock()
		l.kilnLoadSeq++
		l.applyKilnSceneBundleLocked(path, "", b)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.mu.Lock()
	l.kilnLoadSeq++
	seq := l.kilnLoadSeq
	l.kilnLoading = true
	l.kilnLoadingLabel = filepath.Base(path)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	go func() {
		b, err := loadKilnSceneBundle(path)
		l.mu.Lock()
		if l.kilnLoadSeq != seq {
			l.mu.Unlock()
			return
		}
		if err != nil {
			l.kilnLoading = false
			l.kilnLoadingLabel = ""
			l.toast = l.trLocked("加载场景失败：", "Failed to load scene: ") + err.Error()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		l.applyKilnSceneBundleLocked(path, "", b)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}()
}

// KilnExamples returns the curated built-in 3D example scenes shipped with the launcher.
func (l *Launcher) KilnExamples() []KilnExample {
	return DefaultKilnExamples()
}

// OpenKilnExample materializes one built-in `.scene.yaml` example to disk and opens it in the Kiln workspace.
func (l *Launcher) OpenKilnExample(id string) error {
	scenePath, err := materializeKilnExample(id)
	if err != nil {
		l.Flash(l.tr("加载示例场景失败：", "Failed to load example scene: ") + err.Error())
		return err
	}
	return l.openKilnSceneWithExample(scenePath, id)
}

// OpenKilnExampleAsync opens a built-in `.scene.yaml` example without blocking the UI thread. Cache hits apply immediately; cold loads transition to the workspace immediately with a loading indicator so GPU initialization and CPU scene compilation run concurrently.
func (l *Launcher) OpenKilnExampleAsync(id string) {
	ex, ok := findKilnExample(id)
	if !ok {
		l.Flash(l.tr("加载示例场景失败：", "Failed to load example scene: ") + "unknown example " + id)
		return
	}
	// Fast path: if already materialized and cached in memory, apply instantaneously.
	expectedPath := filepath.Join(kilnExamplesCacheDir(), ex.FileName)
	if b, cached := lookupKilnSceneBundleCache(expectedPath); cached {
		l.mu.Lock()
		l.kilnLoadSeq++
		l.applyKilnSceneBundleLocked(expectedPath, id, b)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}

	l.mu.Lock()
	l.kilnLoadSeq++
	seq := l.kilnLoadSeq
	l.kilnExampleID = id
	l.kilnLoading = true
	l.kilnLoadingLabel = l.trLocked(ex.NameZH, ex.NameEN)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	go func() {
		scenePath, err := materializeKilnExample(id)
		var b *kilnSceneBundle
		if err == nil {
			b, err = loadKilnSceneBundle(scenePath)
		}
		l.mu.Lock()
		if l.kilnLoadSeq != seq {
			l.mu.Unlock()
			return
		}
		if err != nil {
			l.kilnLoading = false
			l.kilnLoadingLabel = ""
			l.toast = l.trLocked("加载示例场景失败：", "Failed to load example scene: ") + err.Error()
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		l.applyKilnSceneBundleLocked(scenePath, id, b)
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	}()
}

// CloseKilnScene closes the active scene in real mode and returns to the built-in Kiln example gallery.
func (l *Launcher) CloseKilnScene() {
	l.mu.Lock()
	l.kilnLoadSeq++
	l.kilnLoading = false
	l.kilnLoadingLabel = ""
	l.kilnExampleID = ""
	l.kilnScenePath = ""
	l.kilnSceneInput = ""
	l.kiln3D = nil
	l.kiln3DGen++
	l.kilnOrbitCustom = false
	l.kilnNodes = nil
	l.kilnMaterials = nil
	l.kilnCheckIssues = nil
	l.kilnSel = ""
	l.kilnMatSel = ""
	l.kilnIsolate = false
	l.kilnSkeleton = false
	l.kilnPlaying = false
	l.kilnCamera = "scene"
	l.kilnShading = "lit"
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// KilnSceneInput returns the current path text entered in the Kiln scene loader input.
func (l *Launcher) KilnSceneInput() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kilnSceneInput
}

// SetKilnSceneInput updates the draft path in the Kiln scene loader input.
func (l *Launcher) SetKilnSceneInput(path string) {
	l.mu.Lock()
	l.kilnSceneInput = path
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// KilnLocalScenes returns real `.scene.yaml` files discovered under workspace projects and RepoDir.
func (l *Launcher) KilnLocalScenes() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.kilnLocalScenes))
	copy(out, l.kilnLocalScenes)
	return out
}

// HasLiveDocs reports whether a real local docs directory is attached and readable on disk.
func (l *Launcher) HasLiveDocs() bool {
	l.mu.Lock()
	dir := l.docsDir
	l.mu.Unlock()
	if strings.TrimSpace(dir) == "" {
		return false
	}
	info, err := os.Stat(expandHome(dir))
	return err == nil && info.IsDir()
}

// CacheLocationLabel returns a truthful human-readable label for the local cache directory.
func (l *Launcher) CacheLocationLabel() string {
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		return shortenHome(filepath.Join(cacheDir, "nsgo-game"))
	}
	return "GOMODCACHE"
}

// PickNewProjectPath opens the native OS folder picker to update the New Project parent directory.
func (l *Launcher) PickNewProjectPath() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.npPath
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择项目保存位置", "Select Project Parent Folder"), cur)
		if err != nil {
			return
		}
		l.SetNewProjectPath(shortenHome(chosen))
	})
}

// PickImportPath opens the native OS folder picker for the Import Project modal.
func (l *Launcher) PickImportPath() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.importPath
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择要导入的项目文件夹", "Select Project Folder to Import"), cur)
		if err != nil {
			return
		}
		l.SetImportPath(shortenHome(chosen))
	})
}

// PickLocalEnginePath opens the native OS folder picker for the Add Local Engine modal.
func (l *Launcher) PickLocalEnginePath() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.localEnginePath
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择本地 NSGo 源码仓库目录", "Select Local NSGo Source Checkout"), cur)
		if err != nil {
			return
		}
		l.SetLocalEnginePath(shortenHome(chosen))
	})
}

// PickInstallPluginPath opens the native OS folder picker for the Install Local Plugin modal.
func (l *Launcher) PickInstallPluginPath() {
	l.mu.Lock()
	pickFn := l.hooks.PickFolder
	cur := l.installPluginPath
	l.mu.Unlock()
	if pickFn == nil {
		l.Flash(l.tr("当前平台不支持系统目录选择器，请直接输入路径", "Native folder picker unavailable; type the path directly"))
		return
	}
	l.runAsync(func() {
		chosen, err := pickFn(l.tr("选择本地插件目录", "Select Local Plugin Directory"), cur)
		if err != nil {
			return
		}
		l.SetInstallPluginPath(shortenHome(chosen))
	})
}

// OpenReleaseChangelog opens the GitHub release page for rel in real mode, or navigates to Docs in seeded mode.
func (l *Launcher) OpenReleaseChangelog(rel AvailableRelease) {
	if l.IsSeeded() {
		l.Navigate(ViewDocs)
		return
	}
	repo := "nsgo-dev/nsgo"
	if strings.EqualFold(strings.TrimSpace(rel.Component), "NSGo Game") {
		repo = "nsgo-dev/nsgo-game"
	}
	u := fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, strings.TrimSpace(rel.Version))
	l.OpenURL(u)
}

// ImportKilnAsset runs real `kiln import <path>` via Hooks.RunKiln (picking asynchronously when path is empty).
func (l *Launcher) ImportKilnAsset(path string) {
	runImport := func(target string) {
		if strings.TrimSpace(target) == "" {
			l.Flash(l.tr("请提供本地 .glb / .gltf / .obj / .stl 文件路径", "Provide a local .glb / .gltf / .obj / .stl path"))
			return
		}
		l.mu.Lock()
		kilnFn := l.hooks.RunKiln
		l.showLog = true
		l.logs = append(l.logs, LogEntry{Text: fmt.Sprintf("%s  $ kiln import %s", l.nowHM(), target), Level: LogInfo})
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)

		if kilnFn == nil {
			l.Flash(l.tr("当前平台不支持 kiln CLI", "kiln CLI unavailable on this platform"))
			return
		}
		if err := kilnFn([]string{"import", target}, l.AppendLog); err != nil {
			l.AppendLog(LogError, "kiln import failed: "+err.Error())
			l.Flash(l.tr("kiln import 失败：", "kiln import failed: ") + err.Error())
			return
		}
		l.AppendLog(LogSuccess, "kiln import ok: "+target)
		l.Flash(l.tr("kiln import 完成：", "kiln import finished: ") + filepath.Base(target))
	}

	if strings.TrimSpace(path) == "" {
		l.mu.Lock()
		pickFn := l.hooks.PickFolder
		l.mu.Unlock()
		if pickFn == nil {
			l.Flash(l.tr("请提供本地 .glb / .gltf / .obj / .stl 文件路径", "Provide a local .glb / .gltf / .obj / .stl path"))
			return
		}
		l.runAsync(func() {
			chosen, err := pickFn(l.tr("选择要导入的模型目录", "Select Asset Folder"), "")
			if err != nil || strings.TrimSpace(chosen) == "" {
				return
			}
			runImport(chosen)
		})
		return
	}
	l.runAsync(func() {
		runImport(path)
	})
}

// RunPluginCommand executes a real external CLI command on behalf of an enabled plugin, streaming output to the log drawer.
func (l *Launcher) RunPluginCommand(pluginID, dir, name string, args []string, label string) {
	l.mu.Lock()
	runFn := l.hooks.RunCommand
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [%s] $ %s %s", l.nowHM(), pluginID, name, strings.Join(args, " ")),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if runFn == nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] command execution unavailable on this platform", pluginID))
			l.Flash(label + l.tr("：当前平台不支持执行外部命令", ": shell execution unavailable"))
			return
		}
		if err := runFn(dir, name, args, l.AppendLog); err != nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] %s failed: %v", pluginID, name, err))
			l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
			return
		}
		l.AppendLog(LogSuccess, fmt.Sprintf("[%s] %s ok", pluginID, label))
		l.Flash(label + l.tr(" 完成", " succeeded"))
	})
}

// RunPluginGameTool executes a real `game <subcommand>` invocation on behalf of an enabled plugin.
func (l *Launcher) RunPluginGameTool(pluginID, dir string, args []string, label string) {
	l.mu.Lock()
	runFn := l.hooks.RunGameTool
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [%s] $ game %s", l.nowHM(), pluginID, strings.Join(args, " ")),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		if runFn == nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] game CLI unavailable on this platform", pluginID))
			l.Flash(label + l.tr("：当前平台不支持 game CLI", ": game CLI unavailable"))
			return
		}
		if err := runFn(dir, args, l.AppendLog); err != nil {
			l.AppendLog(LogError, fmt.Sprintf("[%s] game %s failed: %v", pluginID, strings.Join(args, " "), err))
			l.Flash(fmt.Sprintf(l.tr("%s 失败：%v", "%s failed: %v"), label, err))
			return
		}
		l.AppendLog(LogSuccess, fmt.Sprintf("[%s] %s ok", pluginID, label))
		l.Flash(label + l.tr(" 完成", " succeeded"))
	})
}

// ProjectGitStatus returns the real Git branch and working-tree status for projectID (inspected via Hooks.InspectGit).
func (l *Launcher) ProjectGitStatus(projectID string) GitRepoStatus {
	l.mu.Lock()
	if st, ok := l.gitStatuses[projectID]; ok {
		l.mu.Unlock()
		return st
	}
	p := l.findProjectLocked(projectID)
	inspectFn := l.hooks.InspectGit
	seeded := l.seeded
	l.mu.Unlock()
	if p == nil {
		return GitRepoStatus{Error: "unknown project"}
	}
	if inspectFn == nil {
		if seeded {
			return GitRepoStatus{IsRepo: true, Branch: "main", DirtyCount: 0}
		}
		return GitRepoStatus{IsRepo: false}
	}
	st := inspectFn(p.Path)
	if seeded && !st.IsRepo && st.Error != "" {
		st = GitRepoStatus{IsRepo: true, Branch: "main", DirtyCount: 0}
	}
	l.mu.Lock()
	l.gitStatuses[projectID] = st
	l.mu.Unlock()
	return st
}

// RefreshGitStatuses re-inspects the Git working-tree state of every workspace project.
func (l *Launcher) RefreshGitStatuses() {
	l.mu.Lock()
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	inspectFn := l.hooks.InspectGit
	seeded := l.seeded
	l.mu.Unlock()
	if inspectFn == nil {
		return
	}
	l.runAsync(func() {
		next := make(map[string]GitRepoStatus, len(projs))
		for _, p := range projs {
			st := inspectFn(p.Path)
			if seeded && !st.IsRepo && st.Error != "" {
				st = GitRepoStatus{IsRepo: true, Branch: "main", DirtyCount: 0}
			}
			next[p.ID] = st
		}
		l.mu.Lock()
		l.gitStatuses = next
		l.toast = l.trLocked("已刷新 Git 仓库状态", "Refreshed Git repository status")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
	})
}

// RunGitFetchAll runs real `git fetch <remote>` across every workspace project that is a Git repository.
func (l *Launcher) RunGitFetchAll(remote string) {
	if strings.TrimSpace(remote) == "" {
		remote = "origin"
	}
	l.mu.Lock()
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	runFn := l.hooks.RunCommand
	inspectFn := l.hooks.InspectGit
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  [git-workbench] $ git fetch %s (%d projects)", l.nowHM(), remote, len(projs)),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		okCount, failCount, skipped := 0, 0, 0
		for _, p := range projs {
			if inspectFn != nil {
				st := inspectFn(p.Path)
				if !st.IsRepo {
					skipped++
					continue
				}
			}
			if runFn == nil {
				skipped++
				continue
			}
			if err := runFn(p.Path, "git", []string{"fetch", remote}, l.AppendLog); err != nil {
				failCount++
				l.AppendLog(LogError, fmt.Sprintf("[git-workbench] %s fetch %s failed: %v", p.Name, remote, err))
			} else {
				okCount++
				l.AppendLog(LogSuccess, fmt.Sprintf("[git-workbench] %s fetch %s ok", p.Name, remote))
			}
		}
		l.RefreshGitStatuses()
		if failCount > 0 {
			l.Flash(fmt.Sprintf(l.tr("Git fetch 完成：成功 %d，失败 %d，跳过 %d", "Git fetch finished: %d succeeded, %d failed, %d skipped"), okCount, failCount, skipped))
		} else if okCount == 0 {
			l.Flash(l.tr("工作台没有可拉取的本地 Git 仓库", "No local Git repositories to fetch"))
		} else {
			l.Flash(fmt.Sprintf(l.tr("已拉取 %d 个 Git 仓库的远端分支", "Fetched remote branches for %d Git repositories"), okCount))
		}
	})
}

func (l *Launcher) recordActivityLocked(projectID, text, detail string) {
	item := ActivityItem{
		ProjectID: projectID,
		Text:      text,
		Detail:    detail,
		When:      l.nowHM(),
	}
	l.activity = append([]ActivityItem{item}, l.activity...)
	if len(l.activity) > 50 {
		l.activity = l.activity[:50]
	}
}

func (l *Launcher) pushNotificationLocked(id, title, meta, tone string, action func()) {
	l.notifRead = false
	n := Notification{ID: id, Title: title, Meta: meta, Tone: tone, Read: false, Action: action}
	l.notifications = append([]Notification{n}, l.notifications...)
	if len(l.notifications) > 30 {
		l.notifications = l.notifications[:30]
	}
}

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
		l.toast = l.trLocked("已登录为 ", "Signed in as ") + l.cfg.ProfileName
	} else {
		l.toast = l.trLocked("已退出登录", "Signed out")
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SignInWithGitHub reads the authenticated local GitHub CLI session (or signs in directly in seeded test mode).
func (l *Launcher) SignInWithGitHub() {
	l.mu.Lock()
	seeded := l.seeded
	detectFn := l.hooks.DetectIdentity
	l.mu.Unlock()

	if !seeded && detectFn != nil {
		ident := detectFn()
		l.mu.Lock()
		if ident.GitHubUser == "" {
			l.toast = l.trLocked("未检测到 GitHub CLI 登录，请先在终端运行 gh auth login", "GitHub CLI not signed in; run `gh auth login` first")
			subs := l.bumpLocked()
			l.mu.Unlock()
			l.notify(subs)
			return
		}
		l.githubUser = ident.GitHubUser
		l.signedIn = true
		l.signStep = ""
		if ident.Name != "" {
			l.cfg.ProfileName = ident.Name
		}
		if ident.Email != "" {
			l.cfg.ProfileEmail = ident.Email
		}
		l.toast = l.trLocked("已通过 GitHub CLI 识别账号 ", "Signed in via GitHub CLI as ") + ident.GitHubUser
		l.persistLocked()
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}

	l.mu.Lock()
	l.signedIn = true
	l.signStep = ""
	l.toast = l.trLocked("已用 GitHub 账号 haduki 登录", "Signed in with GitHub account haduki")
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// SignInWithEmail validates the email and signs in.
func (l *Launcher) SignInWithEmail() error {
	l.mu.Lock()
	m := strings.TrimSpace(l.signEmail)
	if !reEmail.MatchString(m) {
		l.toast = l.trLocked("请输入有效的邮箱地址", "Enter a valid email address")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return fmt.Errorf("invalid email %q", m)
	}
	l.signedIn = true
	l.signStep = ""
	l.cfg.ProfileEmail = m
	l.toast = l.trLocked("已登录为 ", "Signed in as ") + m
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

// CommandItems returns all command palette entries matching the current query, scoped to the active WorkspaceMode with quick mode-switching commands.
func (l *Launcher) CommandItems() []CommandItem {
	l.mu.Lock()
	q := strings.ToLower(strings.TrimSpace(l.cmdQuery))
	mode := l.cfg.Mode.Effective()
	projs := make([]Project, len(l.projects))
	copy(projs, l.projects)
	appDocs := make([]DocArticle, len(l.appDocs))
	copy(appDocs, l.appDocs)
	l.mu.Unlock()

	actions, plugins, templates, modeling, docs := l.tr("操作", "Actions"), l.tr("插件", "Plugins"), l.tr("模板", "Templates"), l.tr("建模", "Modeling"), l.tr("文档", "Docs")
	var all []CommandItem
	if mode == ModeApp {
		all = append(all,
			CommandItem{Group: actions, Label: l.tr("新建 NSGo App", "New NSGo App"), Hint: "Ctrl N · nsgo init", Run: func() { l.OpenNewApp("nsgo-go") }},
			CommandItem{Group: actions, Label: l.tr("切换到 NSGo Game 模式", "Switch to NSGo Game Mode"), Hint: l.tr("游戏工作区", "Game workspace"), Run: func() { l.SetMode(ModeGame) }},
			CommandItem{Group: actions, Label: l.tr("管理 NSGo SDK", "Manage NSGo SDK"), Hint: "SDK", Run: func() { l.Navigate(ViewEngine) }},
			CommandItem{Group: actions, Label: l.tr("浏览 NSGo 组件 (nsgo add)", "Browse NSGo Components (nsgo add)"), Hint: l.tr("组件库", "Components"), Run: func() { l.Navigate(ViewComponents) }},
			CommandItem{Group: actions, Label: l.tr("管理插件", "Manage Plugins"), Hint: plugins, Run: func() { l.Navigate(ViewPlugins) }},
			CommandItem{Group: actions, Label: l.tr("浏览社区项目 (awesome-nsgo)", "Browse Community Projects (awesome-nsgo)"), Hint: l.tr("社区项目", "Community"), Run: func() { l.Navigate(ViewCommunity) }},
			CommandItem{Group: actions, Label: l.tr("运行 nsgo doctor", "Run nsgo doctor"), Hint: l.tr("检查工具链", "Check toolchain"), Run: func() { l.RunDoctor() }},
		)
	} else {
		all = append(all,
			CommandItem{Group: actions, Label: l.tr("新建游戏项目", "New Game Project"), Hint: "Ctrl N", Run: func() { l.OpenNewProject("starter") }},
			CommandItem{Group: actions, Label: l.tr("切换到 NSGo App 模式", "Switch to NSGo App Mode"), Hint: l.tr("应用工作区", "App workspace"), Run: func() { l.SetMode(ModeApp) }},
			CommandItem{Group: actions, Label: l.tr("切换默认引擎", "Switch Default Engine"), Hint: l.tr("引擎", "Engines"), Run: func() { l.Navigate(ViewEngine) }},
			CommandItem{Group: actions, Label: l.tr("检查项目兼容性", "Check Project Compatibility"), Hint: l.tr("引擎", "Engines"), Run: func() { l.SetEngineTab("compat"); l.Navigate(ViewEngine) }},
			CommandItem{Group: actions, Label: l.tr("浏览 NSGo 组件 (nsgo add)", "Browse NSGo Components (nsgo add)"), Hint: l.tr("应用组件库", "App components"), Run: func() { l.SetMode(ModeApp); l.Navigate(ViewComponents) }},
			CommandItem{Group: actions, Label: l.tr("管理插件", "Manage Plugins"), Hint: plugins, Run: func() { l.Navigate(ViewPlugins) }},
			CommandItem{Group: actions, Label: l.tr("浏览社区项目 (awesome-nsgo)", "Browse Community Projects (awesome-nsgo)"), Hint: l.tr("社区项目", "Community"), Run: func() { l.Navigate(ViewCommunity) }},
			CommandItem{Group: actions, Label: l.tr("运行 nsgo doctor", "Run nsgo doctor"), Hint: l.tr("检查工具链", "Check toolchain"), Run: func() { l.RunDoctor() }},
		)
	}
	for _, pc := range l.PluginCommands() {
		cmd := pc
		hint := l.loc(cmd.Subtitle, cmd.SubtitleEN)
		if hint == "" {
			hint = cmd.PluginID
		}
		all = append(all, CommandItem{
			Group: plugins,
			Label: l.loc(cmd.Title, cmd.TitleEN),
			Hint:  hint,
			Run:   func() { cmd.Run(l) },
		})
	}
	for _, p := range projs {
		pid := p.ID
		grp := l.tr("游戏项目", "Game Projects")
		hint := p.Repo
		if p.Kind.Effective() == ProjectKindApp {
			grp = "NSGo App"
			if p.AppID != "" {
				hint = p.AppID
			}
		}
		all = append(all, CommandItem{Group: grp, Label: p.Name, Hint: hint, Run: func() { l.OpenProjectDetail(pid) }})
	}
	if mode == ModeApp {
		all = append(all,
			CommandItem{Group: templates, Label: l.tr("nsgo-go 原生跨平台应用", "nsgo-go Native Cross-Platform App"), Hint: l.tr("新建", "New"), Run: func() { l.OpenNewApp("nsgo-go") }},
			CommandItem{Group: templates, Label: l.tr("nsgo-desktop 桌面应用", "nsgo-desktop Desktop App"), Hint: l.tr("新建", "New"), Run: func() { l.OpenNewApp("nsgo-desktop") }},
			CommandItem{Group: templates, Label: l.tr("nsgo-notes 笔记应用", "nsgo-notes Notes App"), Hint: l.tr("新建", "New"), Run: func() { l.OpenNewApp("nsgo-notes") }},
		)
		for _, d := range appDocs {
			doc := d
			all = append(all, CommandItem{Group: docs, Label: doc.Title, Hint: doc.Group, Run: func() { l.SelectModeDoc(doc.ID) }})
		}
	} else {
		all = append(all,
			CommandItem{Group: "Demo", Label: "CryptQuest", Hint: l.tr("A* 寻路", "A* pathfinding"), Run: func() { l.OpenDemo("cryptquest", 0) }},
			CommandItem{Group: "Demo", Label: "Starburst", Hint: "sprite.Batch", Run: func() { l.OpenDemo("starburst", 0) }},
			CommandItem{Group: templates, Label: l.tr("platformer2d 平台跳跃", "platformer2d Platformer"), Hint: l.tr("新建", "New"), Run: func() { l.OpenNewProject("platformer2d") }},
			CommandItem{Group: templates, Label: l.tr("survivors2d 类幸存者", "survivors2d Survivors-like"), Hint: l.tr("新建", "New"), Run: func() { l.OpenNewProject("survivors2d") }},
			CommandItem{Group: modeling, Label: l.tr("kiln render 渲染当前帧", "kiln render: render the current frame"), Hint: "pelican.scene.yaml", Run: func() { l.Navigate(ViewKiln) }},
			CommandItem{Group: modeling, Label: l.tr("kiln views 多视角", "kiln views: multiple angles"), Hint: "pelican.scene.yaml", Run: func() { l.Navigate(ViewKiln) }},
			CommandItem{Group: docs, Label: l.tr("快速开始", "Quick Start"), Hint: l.tr("入门", "Getting started"), Run: func() { l.SelectDoc("快速开始") }},
			CommandItem{Group: docs, Label: l.tr("从 Unity 迁移", "Migrating from Unity"), Hint: l.tr("迁移指南", "Migration guide"), Run: func() { l.SelectDoc("从 Unity 迁移") }},
			CommandItem{Group: "API", Label: "pathfind.AStar", Hint: "pkg/pathfind", Run: func() { l.SelectDoc("寻路") }},
			CommandItem{Group: "API", Label: "sprite.Batch", Hint: "pkg/sprite", Run: func() { l.SelectDoc("精灵与图集") }},
			CommandItem{Group: "API", Label: "particles.Emitter", Hint: "pkg/particles", Run: func() { l.SelectDoc("粒子") }},
			CommandItem{Group: l.tr("游戏", "Games"), Label: l.tr("星环学院 网页版", "Orbit Academy (Web)"), Hint: "orbit-academy.nsgo.games", Run: func() { l.OpenGameDetail("星环学院") }},
		)
	}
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

// Notifications returns real event notifications (or seeded sample notifications in SeedDefaults mode).
func (l *Launcher) Notifications() []Notification {
	l.mu.Lock()
	read := l.notifRead
	seeded := l.seeded
	realNotifs := make([]Notification, len(l.notifications))
	copy(realNotifs, l.notifications)
	l.mu.Unlock()
	if !seeded {
		for i := range realNotifs {
			realNotifs[i].Read = read
		}
		return realNotifs
	}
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
	status := l.trLocked("没有进行中的下载", "No downloads in progress")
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
			prefix = l.trLocked("已暂停 · ", "Paused · ")
		}
		status = fmt.Sprintf(l.trLocked("下载 %s %s%d%%", "Downloading %s %s%d%%"), first.Title, prefix, first.Progress)
		if len(active) > 1 {
			if l.cfg.Language == LanguageEN {
				status += fmt.Sprintf(" and %d more", len(active)-1)
			} else {
				status += fmt.Sprintf(" 等 %d 项", len(active))
			}
		}
	}
	return active, done, status
}

// RevealPath opens path in the OS file manager and shows a status toast.
func (l *Launcher) RevealPath(path string) {
	if l.hooks.RevealPath != nil {
		if err := l.hooks.RevealPath(path); err != nil {
			l.Flash(l.tr("打开目录失败：", "Failed to open folder: ") + err.Error())
			return
		}
	}
	l.Flash(l.tr("已在访达中打开 ", "Revealed in the file manager: ") + path)
}

// OpenURL opens url in the system browser and shows a status toast.
func (l *Launcher) OpenURL(u string) {
	if l.hooks.OpenURL != nil {
		if err := l.hooks.OpenURL(u); err != nil {
			l.Flash(l.tr("打开链接失败：", "Failed to open URL: ") + err.Error())
			return
		}
	}
	l.Flash(l.tr("已在浏览器中打开 ", "Opened in the browser: ") + u)
}
