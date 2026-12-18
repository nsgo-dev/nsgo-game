// Package launcher is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package launcher implements the NSGo Game Launcher desktop application:
// project workspace and per-project detail views, NSGo engine version management
// and compatibility matrix, the Kiln 3D modeling workspace, interactive examples
// with source walkthroughs, the 27-template catalog, offline documentation reader,
// local game library, user profile, settings, command palette, and live build log.
package launcher

import (
	"time"
)

// View identifies one top-level page in the launcher.
type View string

const (
	// ViewHome shows the project workspace table and quick notices.
	ViewHome View = "home"
	// ViewProject shows the selected project's build targets, history, locked engine, and metadata.
	ViewProject View = "project"
	// ViewEngine shows the compatibility matrix, installed/available engine versions, target modules, and channels.
	ViewEngine View = "engine"
	// ViewKiln shows the Kiln 3D asset modeling, inspection, check, material, and output workspace.
	ViewKiln View = "kiln"
	// ViewDemos shows the interactive examples gallery and source walkthrough detail.
	ViewDemos View = "demos"
	// ViewTemplates shows the filterable project template catalog.
	ViewTemplates View = "templates"
	// ViewComponents shows official NSGo copyable components (`nsgo add`), UI/icon kits, and ecosystem modules.
	ViewComponents View = "components"
	// ViewDocs shows the offline documentation reader.
	ViewDocs View = "docs"
	// ViewLibrary shows the playable game library and game detail view.
	ViewLibrary View = "library"
	// ViewProfile shows the developer profile, stats, works, activity, and favorites.
	ViewProfile View = "profile"
	// ViewPlugins shows the launcher plugin manager, marketplace catalog, and project plugins.
	ViewPlugins View = "plugins"
	// ViewCommunity shows community NSGo apps and games fetched live from awesome-nsgo.
	ViewCommunity View = "community"
	// ViewPluginHost renders a custom view contributed by an enabled plugin.
	ViewPluginHost View = "plugin-view"
	// ViewSettings shows the sectioned launcher settings page.
	ViewSettings View = "settings"
)

// Valid reports whether v is a known launcher view.
func (v View) Valid() bool {
	switch v {
	case ViewHome, ViewProject, ViewEngine, ViewKiln, ViewDemos,
		ViewTemplates, ViewComponents, ViewDocs, ViewLibrary, ViewProfile, ViewPlugins, ViewCommunity, ViewPluginHost, ViewSettings:
		return true
	default:
		return false
	}
}

// Language identifies a supported UI locale.
type Language string

const (
	// LanguageZH is Simplified Chinese (the launcher's default).
	LanguageZH Language = "zh-CN"
	// LanguageZHTW is Traditional Chinese.
	LanguageZHTW Language = "zh-TW"
	// LanguageEN is English.
	LanguageEN Language = "en"
	// LanguageJA is Japanese.
	LanguageJA Language = "ja"
)

// Valid reports whether l is a supported language tag.
func (l Language) Valid() bool {
	switch l {
	case LanguageZH, LanguageZHTW, LanguageEN, LanguageJA:
		return true
	default:
		return false
	}
}

// ThemeMode identifies the launcher's color appearance preference.
type ThemeMode string

const (
	// ThemeSystem follows the operating system's light or dark appearance.
	ThemeSystem ThemeMode = "system"
	// ThemeDark forces the dark studio palette.
	ThemeDark ThemeMode = "dark"
	// ThemeLight forces the light studio palette.
	ThemeLight ThemeMode = "light"
)

// Valid reports whether m is a supported theme mode.
func (m ThemeMode) Valid() bool {
	switch m {
	case ThemeSystem, ThemeDark, ThemeLight:
		return true
	default:
		return false
	}
}

// Effective returns m when valid, or ThemeDark when unset.
func (m ThemeMode) Effective() ThemeMode {
	if m.Valid() {
		return m
	}
	return ThemeDark
}

// WorkspaceMode isolates the unified NSGo Launcher between standalone NSGo App development and NSGo Game studio workflows.
type WorkspaceMode string

const (
	// ModeApp focuses the launcher exclusively on standalone NSGo Apps and the NSGo SDK.
	ModeApp WorkspaceMode = "app"
	// ModeGame enables the full NSGo Game studio (game projects, Kiln, demos, templates, library, marketplace).
	ModeGame WorkspaceMode = "game"
)

// Valid reports whether m is a supported workspace mode.
func (m WorkspaceMode) Valid() bool {
	return m == ModeApp || m == ModeGame
}

// Effective returns m when valid, or ModeGame when unset.
func (m WorkspaceMode) Effective() WorkspaceMode {
	if m.Valid() {
		return m
	}
	return ModeGame
}

// ReleaseChannel identifies an NSGo release channel.
type ReleaseChannel string

const (
	// ChannelStable is official stable releases.
	ChannelStable ReleaseChannel = "stable"
	// ChannelRC is release candidates.
	ChannelRC ReleaseChannel = "rc"
	// ChannelBeta is beta builds.
	ChannelBeta ReleaseChannel = "beta"
	// ChannelNightly is daily builds from main.
	ChannelNightly ReleaseChannel = "nightly"
)

// Valid reports whether c is a supported release channel.
func (c ReleaseChannel) Valid() bool {
	switch c {
	case ChannelStable, ChannelRC, ChannelBeta, ChannelNightly:
		return true
	default:
		return false
	}
}

// BuildStatus summarizes the outcome of a project or target build.
type BuildStatus string

const (
	// BuildNone means the project or target has not been built yet.
	BuildNone BuildStatus = "none"
	// BuildRunning means a build is currently in progress.
	BuildRunning BuildStatus = "running"
	// BuildOK means the latest build succeeded.
	BuildOK BuildStatus = "ok"
	// BuildFailed means the latest build failed.
	BuildFailed BuildStatus = "fail"
)

// CompatLevel classifies whether a project can switch to an engine version.
type CompatLevel string

const (
	// CompatCurrent means the project is currently locked to this engine version.
	CompatCurrent CompatLevel = "cur"
	// CompatOK means the project can switch directly without code changes.
	CompatOK CompatLevel = "ok"
	// CompatRisk2 means switching requires 2 breaking API updates.
	CompatRisk2 CompatLevel = "r2"
	// CompatRisk4 means switching requires 4 breaking API updates.
	CompatRisk4 CompatLevel = "r4"
	// CompatTooOld means the engine version is too old for the project's SDK.
	CompatTooOld CompatLevel = "no"
)

// TargetPlatform identifies one of NSGo's six primary build targets.
type TargetPlatform string

const (
	// TargetMacOS targets macOS (macos_arm64).
	TargetMacOS TargetPlatform = "mac"
	// TargetWindows targets Windows (windows_x64).
	TargetWindows TargetPlatform = "win"
	// TargetLinux targets Linux (linux_x64).
	TargetLinux TargetPlatform = "linux"
	// TargetWeb targets WebAssembly (web).
	TargetWeb TargetPlatform = "web"
	// TargetAndroid targets Android (android_arm64).
	TargetAndroid TargetPlatform = "android"
	// TargetIOS targets iOS (ios).
	TargetIOS TargetPlatform = "ios"
)

// PlatformInfo describes a build target's display label and nsgo target code.
type PlatformInfo struct {
	ID   TargetPlatform
	Name string
	Code string
}

// AllPlatforms lists the six primary NSGo build targets in display order.
var AllPlatforms = []PlatformInfo{
	{ID: TargetMacOS, Name: "macOS", Code: "macos_arm64"},
	{ID: TargetWindows, Name: "Windows", Code: "windows_x64"},
	{ID: TargetLinux, Name: "Linux", Code: "linux_x64"},
	{ID: TargetWeb, Name: "Web", Code: "web"},
	{ID: TargetAndroid, Name: "Android", Code: "android_arm64"},
	{ID: TargetIOS, Name: "iOS", Code: "ios"},
}

// PlatformName returns the human-readable name for a target ID.
func PlatformName(id TargetPlatform) string {
	for _, p := range AllPlatforms {
		if p.ID == id {
			return p.Name
		}
	}
	return string(id)
}

// PlatformCode returns the `nsgo build -target` code for a target ID.
func PlatformCode(id TargetPlatform) string {
	for _, p := range AllPlatforms {
		if p.ID == id {
			return p.Code
		}
	}
	return string(id)
}

// TargetBuildState records the last build status for one target of a project.
type TargetBuildState struct {
	Target TargetPlatform
	Status BuildStatus
	Detail string
}

// BuildRecord records a single completed build in a project's history.
type BuildRecord struct {
	ProjectID string
	Project   string
	Repo      string
	Target    TargetPlatform
	OK        bool
	At        string
	Message   string
}

// ProjectKind distinguishes an NSGo Game project (game.yaml + nsgo.yaml)
// from a standalone NSGo App project (nsgo.yaml without game.yaml).
type ProjectKind string

const (
	// ProjectKindGame is an NSGo Game project with game.yaml and the Scene Editor workflow.
	ProjectKindGame ProjectKind = "game"
	// ProjectKindApp is a standalone NSGo application configured by nsgo.yaml.
	ProjectKindApp ProjectKind = "app"
)

// Valid reports whether k is a known ProjectKind.
func (k ProjectKind) Valid() bool {
	return k == ProjectKindGame || k == ProjectKindApp
}

// Effective returns k when valid, or ProjectKindGame when empty.
func (k ProjectKind) Effective() ProjectKind {
	if k == ProjectKindApp {
		return ProjectKindApp
	}
	return ProjectKindGame
}

// Project describes a game project or standalone NSGo application managed by the launcher.
type Project struct {
	ID            string
	Kind          ProjectKind
	AppID         string // reverse-DNS bundle ID from nsgo.yaml (for example "dev.nsgo.notes")
	Name          string
	Repo          string
	Path          string
	Engine        string
	SDK           string
	Version       string
	DevTarget     string // nsgo dev target: "native", "web", "ios_simulator", "android"
	DevRunning    bool
	DevReady      bool
	DevStage      string
	IconPath      string // resolved absolute path to project icon on disk (nsgo.yaml / game.yaml / assets)
	TemplateName  string
	UpgradeKind   string // "ok", "risk", "nightly", "none"
	UpgradeNote   string
	BuildStatus   BuildStatus
	BuildText     string
	BuildWhen     string
	AccentColor   uint32
	Pinned        bool
	EditorOpened  bool
	Targets       []TargetBuildState
	History       []BuildRecord
	Compatibility map[string]CompatLevel
}

// EngineInstall represents one installed NSGo engine toolchain.
type EngineInstall struct {
	ID      string
	Channel string // "Stable", "RC", "Beta", "Nightly", "Local"
	Version string
	Path    string
	IsLocal bool
}

// AvailableRelease represents one downloadable engine or SDK release.
type AvailableRelease struct {
	Component string // "NSGo" or "NSGo Game"
	Version   string
	Channel   ReleaseChannel
	Note      string
}

// Demo describes an interactive example from nsgo-game/examples.
type Demo struct {
	ID          string
	Title       string
	Category    string // "2D", "3D", "性能"
	Description string
	Packages    string
	TemplateID  string
	Segments    []string
	SourceFile  string
	SourceCode  string
	AccentColor uint32
}

// Template describes one project template (either an NSGo Game template or an NSGo App template).
type Template struct {
	ID           string
	Kind         ProjectKind // ProjectKindGame (default) or ProjectKindApp
	InitTemplate string      // optional `nsgo init -template` argument for NSGo App templates
	Name         string
	TitleEN      string
	Tags         string
	TagsEN       string
	Category     string // "starter", "2d", "3d", "net", "mobile", "app"
	Description  string
	SummaryEN    string
	Reference    string
	DemoID       string
	Default      bool
}

// DocArticle represents one documentation page in the offline docs reader.
type DocArticle struct {
	ID        string
	Group     string
	Title     string
	File      string
	Intro     string
	CodeLabel string
	Code      string
}

// GameState represents the install/run status of a library game.
type GameState string

const (
	// GameInstalled means the game is installed locally and ready to launch.
	GameInstalled GameState = "play"
	// GameRunning means the game process is currently running.
	GameRunning GameState = "running"
	// GameWeb means the game launches in a web browser.
	GameWeb GameState = "web"
	// GameUpdate means a newer build is available.
	GameUpdate GameState = "update"
	// GameDownloading means the game is actively downloading.
	GameDownloading GameState = "dl"
	// GamePaused means a game download is paused.
	GamePaused GameState = "paused"
	// GameNotInstalled means the game is available to install.
	GameNotInstalled GameState = "get"
)

// LibraryGame represents one game in the launcher's Game Library.
type LibraryGame struct {
	ID          string
	Title       string
	Description string
	Developer   string
	Repo        string
	Path        string // local directory or executable path for launching installed games
	Engine      string
	Platforms   string
	Version     string
	Packages    string
	DemoID      string
	WebURL      string
	CoverURL    string
	Mine        bool
	Favorite    bool
	State       GameState
	Progress    int // 0..100 when downloading or paused
	AccentColor uint32
}

// LogLevel classifies a line in the build/tool log drawer.
type LogLevel string

const (
	// LogInfo is standard informational log output.
	LogInfo LogLevel = "info"
	// LogSuccess is green completion output.
	LogSuccess LogLevel = "ok"
	// LogAccent is active progress output.
	LogAccent LogLevel = "accent"
	// LogError is red error output.
	LogError LogLevel = "error"
)

// LogEntry is one line in the launcher's bottom build log drawer.
type LogEntry struct {
	Text  string
	Level LogLevel
}

// Notification represents one entry in the top-bar notification popover.
type Notification struct {
	ID     string
	Title  string
	Meta   string
	Tone   string // "accent", "warn", "fail", "ok"
	Read   bool
	Action func()
}

// DownloadRecord records a recently completed game or engine download.
type DownloadRecord struct {
	Name string
	At   string
}

// ActivityItem records a recent event on the Profile activity feed.
type ActivityItem struct {
	ProjectID string
	Text      string
	Detail    string
	When      string
}

// KilnNode represents one node in the Kiln scene outliner.
type KilnNode struct {
	ID      string
	Label   string
	Depth   int
	Kind    string
	Group   string // "cam", "sun", "ground", "bike", "pelican", ""
	Isolate string
	Props   [][2]string
}

// KilnMaterial represents one PBR material swatch in the Kiln inspector.
type KilnMaterial struct {
	ID        string
	Name      string
	BaseColor string
	ColorHex  uint32
	Roughness string
	Metallic  string
}

// KilnOutput represents one render/export pipeline card in the Kiln workspace.
type KilnOutput struct {
	ID          string
	Label       string
	Command     string
	DoneNote    string
	Stage       string
	OutputPath  string
	PreviewData []byte
	Progress    int // 0..100
	Running     bool
	Done        bool
}

// CommandItem represents one entry in the Ctrl+K command palette.
type CommandItem struct {
	Group string
	Label string
	Hint  string
	Run   func()
}

// ProjectInspection summarizes metadata discovered by reading a project folder on disk.
// ProjectPluginSummary summarizes one plugin declared in a project's game.yaml.
type ProjectPluginSummary struct {
	// Name is the plugin name declared in game.yaml.
	Name string
	// Module is the plugin's Go module path, when set.
	Module string
	// Enabled reports whether the plugin is enabled in game.yaml.
	Enabled bool
}

// ProjectPackSummary summarizes one installed asset/editor/template pack declared in game.yaml.
type ProjectPackSummary struct {
	// Name is the pack name declared in game.yaml.
	Name string
	// Kind is the pack kind ("asset", "plugin", or "template").
	Kind string
	// Version is the installed packVersion string.
	Version string
	// Dir is the project-relative directory where the pack's files live.
	Dir string
	// SHA256 is the verified SHA-256 digest of the installed pack.
	SHA256 string
}

// ProjectInspection describes a local directory checked during project import.
type ProjectInspection struct {
	Dir         string
	Kind        ProjectKind
	AppID       string
	Name        string
	Version     string
	DevTarget   string
	HasGameYAML bool
	HasNSGoYAML bool
	EngineVer   string
	SDKVer      string
	EngineFrom  string // "go.mod", "go.work", or ""
	IconPath    string
	Targets     []TargetPlatform
	Plugins     []ProjectPluginSummary
	Packs       []ProjectPackSummary
	Libraries   []string
}

// CreateProjectRequest carries the parameters for creating a new game project or NSGo App.
type CreateProjectRequest struct {
	Kind       ProjectKind
	Name       string
	AppID      string
	ParentDir  string
	TemplateID string
	Engine     string
	// EnginePath is the local NSGo checkout directory when Engine names a local engine, or "".
	EnginePath string
	Targets    []TargetPlatform
	InitGit    bool
}

// BuildRequest carries the parameters for building a project target.
type BuildRequest struct {
	ProjectID   string
	ProjectName string
	ProjectDir  string
	Target      TargetPlatform
	RunVet      bool
	Jobs        string
}

// PublishRequest carries the parameters for publishing a project.
type PublishRequest struct {
	ProjectID   string
	ProjectName string
	ProjectDir  string
	Kind        ProjectKind
	Version     string
	Destination string // "local" or "wiz"
	Notes       string
}

// EngineDiscovery summarizes locally discovered NSGo engine installs, target toolchains, and disk usage.
type EngineDiscovery struct {
	// Engines lists discovered installed NSGo versions (GOMODCACHE, engineDir, and local checkouts).
	Engines []EngineInstall
	// Targets reports which host build target toolchains are available on this machine.
	Targets map[TargetPlatform]bool
	// UsedBytes is the total disk size of discovered installed NSGo versions.
	UsedBytes int64
	// CacheBytes is the size of downloadable Go/NSGo module caches on disk.
	CacheBytes int64
}

// GitRepoStatus summarizes the real Git working tree state of a local project directory.
type GitRepoStatus struct {
	// IsRepo reports whether the directory is inside a Git repository.
	IsRepo bool
	// Branch is the checked-out Git branch or short commit hash.
	Branch string
	// DirtyCount is the number of modified/untracked files reported by `git status --porcelain`.
	DirtyCount int
	// Error holds any inspection error when the path does not exist or git failed.
	Error string
}

// LocalIdentity summarizes the developer identity detected from local git / gh CLI configuration.
type LocalIdentity struct {
	// Name is the local `git config user.name` value, if configured.
	Name string
	// Email is the local `git config user.email` value, if configured.
	Email string
	// GitHubUser is the authenticated `gh` CLI login, if signed in.
	GitHubUser string
}

// Hooks lets callers (such as gamecli or tests) plug in real CLI/OS integrations.
type Hooks struct {
	// Now overrides time.Now for deterministic timestamps in tests.
	Now func() time.Time
	// CreateProject scaffolds a new project on disk (for example via gamecli's `game new`).
	CreateProject func(req CreateProjectRequest) (string, error)
	// PrepareProject runs slow follow-up steps (such as `go mod tidy` for an NSGo App) on a project CreateProject created in dir, off the UI thread and after the project is registered. Its failure is logged and leaves the project in place.
	PrepareProject func(dir string, req CreateProjectRequest, logf func(LogLevel, string)) error
	// OpenEditor launches the scene editor for a project directory and invokes onExit when it closes.
	OpenEditor func(id, projectDir string, logf func(LogLevel, string), onExit func(error)) error
	// DiscoverEditors scans managed editor directories and OS app directories for installed NSGo Game Editors.
	DiscoverEditors func(engineDir, gameBin string) []EditorInstall
	// FetchEditorReleases queries GitHub Releases of nsgo-dev/nsgo-game for downloadable standalone Editor installers.
	FetchEditorReleases func() ([]EditorRelease, error)
	// InstallEditorRelease downloads and installs a standalone NSGo Game Editor release into engineDir/editors/<tag>.
	InstallEditorRelease func(rel EditorRelease, engineDir string, onProgress func(EditorDownloadProgress), logf func(LogLevel, string)) (EditorInstall, error)
	// RemoveEditor removes a Launcher-managed standalone Editor installation from disk.
	RemoveEditor func(ed EditorInstall, engineDir string) error
	// LaunchEditorExecutable starts a specific NSGo Game Editor binary (either standalone or on projectDir).
	LaunchEditorExecutable func(id, execPath, projectDir string, logf func(LogLevel, string), onExit func(error)) error
	// RunAppDev launches `go tool nsgo dev` for a standalone NSGo App project and invokes onExit when it terminates.
	RunAppDev func(id, projectDir, target string, logf func(LogLevel, string), onExit func(error)) error
	// StopProcess stops a managed background process (editor, nsgo dev, demo, or game) by key.
	StopProcess func(id string) error
	// RunAppCheck runs `go tool nsgo check` for an NSGo App project.
	RunAppCheck func(projectDir string, logf func(LogLevel, string)) error
	// BuildProject runs a build for a project target and writes progress lines to logf.
	BuildProject func(req BuildRequest, logf func(LogLevel, string)) error
	// PublishProject builds release packages for a project (`game release` or `nsgo build`).
	PublishProject func(req PublishRequest, logf func(LogLevel, string)) error
	// DiscoverEngines scans local Go module caches, engineDir, and localPaths for installed NSGo versions and host targets.
	DiscoverEngines func(engineDir string, localPaths []string) (EngineDiscovery, error)
	// FetchReleases queries available NSGo and NSGo Game versions from the Go module proxy.
	FetchReleases func() (map[ReleaseChannel][]AvailableRelease, error)
	// InstallEngine downloads and installs a specific engine or SDK release version.
	InstallEngine func(rel AvailableRelease, engineDir string, logf func(LogLevel, string)) (EngineInstall, error)
	// RemoveEngine uninstalls a cached engine directory from disk (local checkouts are only unregistered).
	RemoveEngine func(eng EngineInstall) error
	// InspectLocalEngine validates a local NSGo source repository directory and reads its git revision.
	InspectLocalEngine func(dir string) (EngineInstall, error)
	// SwitchEngine updates a project's go.mod to lock it to target (version or local replace) and tidies modules.
	SwitchEngine func(projectDir string, target EngineInstall, logf func(LogLevel, string)) error
	// CheckCompatibility inspects a project directory and verifies compatibility against installed engines.
	CheckCompatibility func(projectDir, engineVersion string, logf func(LogLevel, string)) (CompatLevel, string, error)
	// RunDoctor runs `go tool nsgo doctor` and writes output lines to logf.
	RunDoctor func(logf func(LogLevel, string)) error
	// RunKiln runs a `kiln` command (or built-in `game` fallback) and writes output lines to logf.
	RunKiln func(args []string, logf func(LogLevel, string)) error
	// FindKiln resolves an installed `kiln` CLI binary path on this host, or returns "".
	FindKiln func() string
	// InstallKiln installs the `kiln` CLI (via local sibling checkout or `go install`) and returns its binary path.
	InstallKiln func(repoDir string, logf func(LogLevel, string)) (string, error)
	// RunCommand runs an external CLI command in dir and streams output to logf (used by plugins such as git, butler, blender).
	RunCommand func(dir, name string, args []string, logf func(LogLevel, string)) error
	// RunGameTool runs a `game` subcommand (such as `steam`, `size`, `check`, `plugin`, `library`) in dir and streams output to logf.
	RunGameTool func(dir string, args []string, logf func(LogLevel, string)) error
	// LoadMarketplace opens library.v1/v2 index sources (HTTPS or local) and returns per-source statuses and discovered entries.
	LoadMarketplace func(sources []MarketplaceSourceInput) ([]MarketplaceSourceStatus, []MarketplaceItem)
	// InstallMarketplacePack verifies, fetches, and atomically installs a library pack into projectDir.
	InstallMarketplacePack func(projectDir string, item MarketplaceItem, logf func(LogLevel, string)) error
	// RemoveMarketplacePack atomically removes an installed library pack from projectDir.
	RemoveMarketplacePack func(projectDir, packName string, logf func(LogLevel, string)) error
	// InspectGit reads the real Git branch and dirty count of a project directory.
	InspectGit func(dir string) GitRepoStatus
	// DetectIdentity reads local developer identity from git config and gh CLI auth status.
	DetectIdentity func() LocalIdentity
	// CheckUpdate queries the latest released version of github.com/nsgo-dev/nsgo-game.
	CheckUpdate func() (string, error)
	// PickFolder opens a native OS directory picker dialog and returns the selected path.
	PickFolder func(title, initial string) (string, error)
	// LaunchDemo launches an example project directory via `go tool nsgo dev`.
	LaunchDemo func(id, demoDir string, logf func(LogLevel, string), onExit func(error)) error
	// LaunchGame runs a library game (local executable, `nsgo dev`, or web URL) and invokes onExit when a local process exits.
	LaunchGame func(game LibraryGame, logf func(LogLevel, string), onExit func(error)) error
	// FetchCommunityProjects fetches community NSGo projects from the awesome-nsgo catalog. When cachedOnly is true, returns cached entries on disk if present without network I/O.
	FetchCommunityProjects func(cachedOnly bool) (CommunityCatalog, error)
	// FetchCommunityRelease resolves the latest GitHub Release and matching PC binary for repo ("owner/name").
	FetchCommunityRelease func(repo string) (CommunityRelease, error)
	// DownloadCommunityProject downloads and installs the matched PC release of a community project into gamesDir. lang is the UI language the library description is recorded in.
	DownloadCommunityProject func(project CommunityProject, release CommunityRelease, gamesDir string, lang Language, onProgress func(CommunityDownloadProgress), logf func(LogLevel, string)) (CommunityInstallResult, error)
	// DiscoverInstalledApps scans standard OS application directories (e.g. /Applications on macOS) and returns a map of community project slug -> installed app bundle path.
	DiscoverInstalledApps func(projects []CommunityProject) map[string]string
	// FetchNSGoComponents fetches official `nsgo add` components, UI/icon kits, and ecosystem modules. When cachedOnly is true, returns cached entries on disk if present without network I/O.
	FetchNSGoComponents func(cachedOnly bool) (ComponentsCatalog, error)
	// InspectProjectComponents scans a local project directory for `nsgo-copy.yaml` copied components and `go.mod` module requires.
	InspectProjectComponents func(projectDir string) map[string]InstalledComponentInfo
	// RunNSGoComponentOp executes `nsgo add`, `nsgo remove`, or `nsgo diff` in projectDir and streams output to logf.
	RunNSGoComponentOp func(projectDir, op, spec string, logf func(LogLevel, string)) error
	// FetchComponentReadme loads the real README.md (from GitHub or local NSGo SDK docs) for a component.
	FetchComponentReadme func(comp NSGoComponent, lang Language) (markdown string, source string, err error)
	// ClearCache cleans downloaded build/module caches and returns freed bytes.
	ClearCache func(logf func(LogLevel, string)) (int64, error)
	// RevealPath opens a directory in the OS file manager (Finder / Explorer / xdg-open).
	RevealPath func(path string) error
	// OpenURL opens a URL in the system browser.
	OpenURL func(url string) error
	// CopyClipboard copies text to the OS clipboard.
	CopyClipboard func(text string) error
}

// Options configures a new Launcher instance.
type Options struct {
	// StartView sets the initial view; empty defaults to ViewHome (or config start view).
	StartView View
	// ConfigPath is the YAML file path for persisted launcher state; empty disables disk load/save.
	ConfigPath string
	// DocsDir optionally points to the repository's docs/public directory for reading live Markdown pages.
	DocsDir string
	// RepoDir optionally points to a local nsgo-game checkout for running examples and discovering workspace projects.
	RepoDir string
	// GameBinary optionally names the `game` (or `launcher`) executable used to spawn `editor`, `release`, and `render` subprocesses.
	GameBinary string
	// Templates overrides the template catalog when non-empty (for example from gamecli's registry).
	Templates []Template
	// PluginsDir optionally overrides the directory scanned for local plugins on startup.
	PluginsDir string
	// Plugins registers compiled Go plugins with the launcher on startup.
	Plugins []Plugin
	// DisableBuiltinPlugins skips registering the bundled first-party plugins (useful for minimal embeds or tests).
	DisableBuiltinPlugins bool
	// Hooks supplies external command/OS callbacks.
	Hooks Hooks
	// AsyncHooks runs long-running CLI hooks (builds, installs, checks, release fetches) on background goroutines.
	// Desktop entrypoints set this true; unit tests leave it false for deterministic synchronous execution.
	AsyncHooks bool
	// SeedDefaults populates sample showcase projects, engines, demos, and library fixtures for offline tests and demos.
	// Real desktop launches leave this false to discover actual local engines and persisted/local projects.
	SeedDefaults bool
}
