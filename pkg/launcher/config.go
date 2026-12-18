package launcher

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// ConfigVersion is the schema version of launcher.yaml.
const ConfigVersion = 1

// ConfigFileName is the filename of the per-user launcher configuration YAML file.
const ConfigFileName = "launcher.yaml"

// Config is the strictly validated, versioned YAML configuration and workspace
// manifest persisted by the NSGo Game Launcher.
type Config struct {
	// Version is the schema version; it must equal ConfigVersion (1).
	Version int `yaml:"version"`
	// Language is the active UI language ("zh-CN", "zh-TW", "en", "ja").
	Language Language `yaml:"language,omitempty"`
	// Theme is the active color appearance ("system", "dark", "light"; defaults to "dark").
	Theme ThemeMode `yaml:"theme,omitempty"`
	// Mode isolates the launcher between standalone NSGo App ("app") and NSGo Game ("game") workflows.
	Mode WorkspaceMode `yaml:"mode,omitempty"`
	// StartPage controls which view opens on startup ("home", "last", "library").
	StartPage string `yaml:"startPage,omitempty"`
	// AutoStart launches the launcher in the background on login.
	AutoStart bool `yaml:"autoStart,omitempty"`
	// MinimizeToTray minimizes the window to the system tray on close.
	MinimizeToTray bool `yaml:"minimizeToTray,omitempty"`
	// DefaultEngine is the installed engine ID used for new projects.
	DefaultEngine string `yaml:"defaultEngine,omitempty"`
	// DefaultEditor is the installed NSGo Game Editor ID ("builtin", "system:...", or "managed:...") used to open game projects.
	DefaultEditor string `yaml:"defaultEditor,omitempty"`
	// UpdateChannel is the minimum release channel for update notifications.
	UpdateChannel ReleaseChannel `yaml:"updateChannel,omitempty"`
	// AutoUpdateEngine installs engine updates when no build is running.
	AutoUpdateEngine bool `yaml:"autoUpdateEngine,omitempty"`
	// EngineDir is the filesystem directory holding installed NSGo engines.
	EngineDir string `yaml:"engineDir,omitempty"`
	// LocalEngines lists local NSGo source checkout directories registered by the user.
	LocalEngines []string `yaml:"localEngines,omitempty"`
	// DefaultTargets lists the build target IDs preselected when creating a project.
	DefaultTargets []TargetPlatform `yaml:"defaultTargets,omitempty"`
	// ParallelJobs configures parallel build concurrency ("auto", "8", "4", "2").
	ParallelJobs string `yaml:"parallelJobs,omitempty"`
	// VetBeforeBuild runs `go vet` / `nsgo check` before building.
	VetBeforeBuild bool `yaml:"vetBeforeBuild,omitempty"`
	// NotifyOnBuild shows a notification when a build completes.
	NotifyOnBuild bool `yaml:"notifyOnBuild,omitempty"`
	// KilnPreviewSize is the preview output resolution ("960x540", "1280x720", "1920x1080").
	KilnPreviewSize string `yaml:"kilnPreviewSize,omitempty"`
	// KilnAntialias is the viewport antialiasing mode ("MSAA 4", "MSAA 2", "FXAA", "off").
	KilnAntialias string `yaml:"kilnAntialias,omitempty"`
	// KilnAutoCheck runs `kiln check` automatically when opening a scene.
	KilnAutoCheck bool `yaml:"kilnAutoCheck,omitempty"`
	// BandwidthLimit caps download speed ("unlimited", "10 MB/s", "5 MB/s", "1 MB/s").
	BandwidthLimit string `yaml:"bandwidthLimit,omitempty"`
	// GamesDir is the installation directory for games from the Library.
	GamesDir string `yaml:"gamesDir,omitempty"`
	// ProfileName is the developer's display name.
	ProfileName string `yaml:"profileName,omitempty"`
	// ProfileEmail is the developer's account email address.
	ProfileEmail string `yaml:"profileEmail,omitempty"`
	// WizConnected records whether the Wiz Games publishing account is linked.
	WizConnected bool `yaml:"wizConnected,omitempty"`
	// PinnedProjects lists project IDs pinned to the left sidebar.
	PinnedProjects []string `yaml:"pinnedProjects,omitempty"`
	// FavoriteGames lists game titles marked as favorites in the Library.
	FavoriteGames []string `yaml:"favoriteGames,omitempty"`
	// Projects lists user-registered projects in workspace order.
	Projects []SavedProject `yaml:"projects,omitempty"`
	// PluginsDir is the local directory scanned for launcher plugins.
	PluginsDir string `yaml:"pluginsDir,omitempty"`
	// LibrarySources lists user-configured custom library index URLs (https or loopback http) or local paths.
	LibrarySources []string `yaml:"librarySources,omitempty"`
	// Plugins lists persisted enablement, permission consent, and settings for registered plugins.
	Plugins []SavedPlugin `yaml:"plugins,omitempty"`
}

// SavedPlugin persists one plugin's state and settings inside launcher.yaml.
type SavedPlugin struct {
	// ID uniquely identifies the plugin.
	ID string `yaml:"id"`
	// Enabled records whether the plugin is currently active.
	Enabled bool `yaml:"enabled"`
	// Source identifies where the plugin came from ("builtin", "go", "local", "catalog").
	Source PluginSource `yaml:"source,omitempty"`
	// Path records the local filesystem directory for local plugins.
	Path string `yaml:"path,omitempty"`
	// ConsentApproved records whether the user approved the plugin's requested permissions.
	ConsentApproved bool `yaml:"consentApproved,omitempty"`
	// Settings holds user-configured setting key/value overrides.
	Settings map[string]string `yaml:"settings,omitempty"`
}

// SavedProject is one persisted project entry inside launcher.yaml.
type SavedProject struct {
	// ID is the stable project identifier.
	ID string `yaml:"id"`
	// Kind distinguishes a game project ("game") from a standalone NSGo app ("app").
	Kind ProjectKind `yaml:"kind,omitempty"`
	// AppID is the reverse-DNS bundle identifier from nsgo.yaml (for example "dev.nsgo.notes").
	AppID string `yaml:"appId,omitempty"`
	// Name is the human-readable project name.
	Name string `yaml:"name"`
	// Path is the project directory path.
	Path string `yaml:"path"`
	// Engine is the locked NSGo engine version string.
	Engine string `yaml:"engine"`
	// SDK is the NSGo Game SDK version label (empty for pure NSGo apps).
	SDK string `yaml:"sdk,omitempty"`
	// Version is the project or app semantic version.
	Version string `yaml:"version,omitempty"`
	// DevTarget is the preferred `nsgo dev -target` value for NSGo apps.
	DevTarget string `yaml:"devTarget,omitempty"`
	// Repo is the repository slug or template origin.
	Repo string `yaml:"repo,omitempty"`
	// Targets lists the configured build targets for the project.
	Targets []TargetPlatform `yaml:"targets,omitempty"`
}

// DefaultConfig returns a valid Config populated with default launcher settings.
func DefaultConfig() *Config {
	return &Config{
		Version:          ConfigVersion,
		Language:         LanguageZH,
		StartPage:        "home",
		AutoStart:        false,
		MinimizeToTray:   true,
		DefaultEngine:    "v0.5.0",
		UpdateChannel:    ChannelStable,
		AutoUpdateEngine: false,
		EngineDir:        "~/sdk/nsgo",
		DefaultTargets:   []TargetPlatform{TargetMacOS, TargetWindows, TargetWeb},
		ParallelJobs:     "auto",
		VetBeforeBuild:   true,
		NotifyOnBuild:    true,
		KilnPreviewSize:  "960x540",
		KilnAntialias:    "MSAA 4",
		KilnAutoCheck:    true,
		BandwidthLimit:   "unlimited",
		GamesDir:         "~/Games/NSGo",
		PinnedProjects:   []string{"orbit", "sandial"},
		FavoriteGames:    []string{"星环学院", "余烬守望", "CryptQuest"},
	}
}

// DefaultConfigPath returns the per-user default path to launcher.yaml under os.UserConfigDir.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("launcher: user config dir: %w", err)
	}
	return filepath.Join(dir, "nsgo-game", ConfigFileName), nil
}

// ParseConfig strictly decodes and validates a versioned launcher.yaml document,
// refusing unknown fields, duplicate keys, trailing YAML documents, and unsupported versions.
func ParseConfig(data []byte) (*Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{
			Line:    1,
			Column:  1,
			Problem: "launcher: config: empty document (missing version)",
			Fix:     fmt.Sprintf("add a launcher YAML document starting with version: %d", ConfigVersion),
		}
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("launcher: config: parse: %w", err), "", data, "check the YAML syntax in launcher.yaml")
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return nil, loaderr.Locate(
			loaderr.Errorf("", fmt.Sprintf("write launcher.yaml as a YAML mapping starting with version: %d", ConfigVersion), "launcher: config: document must be a YAML mapping with version"),
			"", data, "",
		)
	}
	if err := checkDuplicateKeys(root.Content[0]); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	hasVersion := false
	for i := 0; i+1 < len(root.Content[0].Content); i += 2 {
		if root.Content[0].Content[i].Value == "version" {
			hasVersion = true
			break
		}
	}
	if !hasVersion {
		return nil, loaderr.Locate(
			loaderr.Errorf("version", fmt.Sprintf("add version: %d at the top of launcher.yaml", ConfigVersion), "launcher: config: missing required field version"),
			"", data, "",
		)
	}

	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("launcher: config: decode: %w", err), "", data, "check the YAML syntax and field names in launcher.yaml")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(
				loaderr.Errorf("", "keep a single YAML document in launcher.yaml and remove any --- separator", "launcher: config: unexpected trailing YAML document"),
				"", data, "",
			)
		}
		return nil, loaderr.Locate(fmt.Errorf("launcher: config: decode: %w", err), "", data, "remove trailing YAML content after launcher.yaml")
	}
	if err := ValidateConfig(&cfg); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &cfg, nil
}

// ValidateConfig validates cfg against version 1 of the launcher.yaml schema.
func ValidateConfig(cfg *Config) error {
	if cfg == nil {
		return loaderr.Errorf("", "pass a non-nil *launcher.Config to ValidateConfig", "launcher: config: nil document")
	}
	if cfg.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of launcher.yaml", ConfigVersion), "launcher: config: unsupported version %d (want %d)", cfg.Version, ConfigVersion)
	}
	if cfg.Language != "" && !cfg.Language.Valid() {
		return loaderr.Errorf("language", "set language to one of zh-CN, zh-TW, en, or ja", "launcher: config: unsupported language %q", cfg.Language)
	}
	if cfg.Theme != "" && !cfg.Theme.Valid() {
		return loaderr.Errorf("theme", "set theme to system, dark, or light", "launcher: config: unsupported theme %q", cfg.Theme)
	}
	if cfg.Mode != "" && !cfg.Mode.Valid() {
		return loaderr.Errorf("mode", "set mode to app or game", "launcher: config: unsupported mode %q", cfg.Mode)
	}
	if cfg.StartPage != "" {
		switch cfg.StartPage {
		case "home", "last", "library":
		default:
			return loaderr.Errorf("startPage", "set startPage to home, last, or library", "launcher: config: unsupported startPage %q", cfg.StartPage)
		}
	}
	if cfg.UpdateChannel != "" && !cfg.UpdateChannel.Valid() {
		return loaderr.Errorf("updateChannel", "set updateChannel to stable, rc, beta, or nightly", "launcher: config: unsupported updateChannel %q", cfg.UpdateChannel)
	}
	for i, tgt := range cfg.DefaultTargets {
		if !validTarget(tgt) {
			return loaderr.Errorf(fmt.Sprintf("defaultTargets[%d]", i), "use one of mac, win, linux, web, android, or ios", "launcher: config: unknown build target %q", tgt)
		}
	}
	if cfg.ParallelJobs != "" {
		switch cfg.ParallelJobs {
		case "auto", "8", "4", "2":
		default:
			return loaderr.Errorf("parallelJobs", "set parallelJobs to auto, 8, 4, or 2", "launcher: config: unsupported parallelJobs %q", cfg.ParallelJobs)
		}
	}
	if cfg.KilnPreviewSize != "" {
		switch cfg.KilnPreviewSize {
		case "960x540", "1280x720", "1920x1080":
		default:
			return loaderr.Errorf("kilnPreviewSize", "set kilnPreviewSize to 960x540, 1280x720, or 1920x1080", "launcher: config: unsupported kilnPreviewSize %q", cfg.KilnPreviewSize)
		}
	}
	if cfg.KilnAntialias != "" {
		switch cfg.KilnAntialias {
		case "MSAA 4", "MSAA 2", "FXAA", "off":
		default:
			return loaderr.Errorf("kilnAntialias", "set kilnAntialias to MSAA 4, MSAA 2, FXAA, or off", "launcher: config: unsupported kilnAntialias %q", cfg.KilnAntialias)
		}
	}
	if cfg.BandwidthLimit != "" {
		switch cfg.BandwidthLimit {
		case "unlimited", "10 MB/s", "5 MB/s", "1 MB/s":
		default:
			return loaderr.Errorf("bandwidthLimit", "set bandwidthLimit to unlimited, 10 MB/s, 5 MB/s, or 1 MB/s", "launcher: config: unsupported bandwidthLimit %q", cfg.BandwidthLimit)
		}
	}
	for i, le := range cfg.LocalEngines {
		if err := validatePlainText("localEngines", le); err != nil {
			return loaderr.Errorf(fmt.Sprintf("localEngines[%d]", i), "set a non-empty local NSGo engine path", "launcher: config: localEngines[%d]: %w", i, err)
		}
	}
	seenLibSrc := map[string]bool{}
	for i, src := range cfg.LibrarySources {
		if err := validatePlainText("librarySources", src); err != nil {
			return loaderr.Errorf(fmt.Sprintf("librarySources[%d]", i), "set a non-empty library index URL or local path", "launcher: config: librarySources[%d]: %w", i, err)
		}
		if seenLibSrc[src] {
			return loaderr.Errorf(fmt.Sprintf("librarySources[%d]", i), "remove the duplicate library source entry", "launcher: config: duplicate librarySources entry %q", src)
		}
		seenLibSrc[src] = true
	}
	seenID := make(map[string]bool, len(cfg.Projects))
	for i, p := range cfg.Projects {
		prefix := fmt.Sprintf("projects[%d]", i)
		if err := validatePlainText("id", p.ID); err != nil {
			return loaderr.Errorf(prefix+".id", "set a non-empty project id without surrounding spaces or control characters", "launcher: config: %s: %w", prefix, err)
		}
		if seenID[p.ID] {
			return loaderr.Errorf(prefix+".id", "remove the duplicate project id entry", "launcher: config: duplicate project id %q", p.ID)
		}
		seenID[p.ID] = true
		if err := validatePlainText("name", p.Name); err != nil {
			return loaderr.Errorf(prefix+".name", "set a non-empty project name without surrounding spaces or control characters", "launcher: config: %s: %w", prefix, err)
		}
		if err := validatePlainText("path", p.Path); err != nil {
			return loaderr.Errorf(prefix+".path", "set a non-empty project path without surrounding spaces or control characters", "launcher: config: %s: %w", prefix, err)
		}
		if err := validatePlainText("engine", p.Engine); err != nil {
			return loaderr.Errorf(prefix+".engine", "set the project's locked NSGo engine version", "launcher: config: %s: %w", prefix, err)
		}
		if p.Kind != "" && !p.Kind.Valid() {
			return loaderr.Errorf(prefix+".kind", "set kind to game or app", "launcher: config: %s: unsupported kind %q", prefix, p.Kind)
		}
		if p.DevTarget != "" && !validDevTarget(p.DevTarget) {
			return loaderr.Errorf(prefix+".devTarget", "set devTarget to native, web, ios, ios_simulator, or android", "launcher: config: %s: unsupported devTarget %q", prefix, p.DevTarget)
		}
		for j, tgt := range p.Targets {
			if !validTarget(tgt) {
				return loaderr.Errorf(fmt.Sprintf("%s.targets[%d]", prefix, j), "use one of mac, win, linux, web, android, or ios", "launcher: config: %s: unknown target %q", prefix, tgt)
			}
		}
	}
	seenPlugin := map[string]bool{}
	for i, pl := range cfg.Plugins {
		prefix := fmt.Sprintf("plugins[%d]", i)
		if err := manifest.ValidateName(pl.ID); err != nil {
			return loaderr.Errorf(prefix+".id", "use 1 to 64 lowercase ASCII letters, digits, and '-'", "launcher: config: %s: invalid plugin id %q", prefix, pl.ID)
		}
		if seenPlugin[pl.ID] {
			return loaderr.Errorf(prefix+".id", "give each plugin entry a unique id", "launcher: config: duplicate plugin id %q", pl.ID)
		}
		seenPlugin[pl.ID] = true
		if pl.Source != "" && !pl.Source.Valid() {
			return loaderr.Errorf(prefix+".source", "set source to builtin, go, local, or catalog", "launcher: config: %s: unknown plugin source %q", prefix, pl.Source)
		}
	}
	return nil
}

// MarshalConfig encodes cfg in canonical, deterministic YAML with two-space indentation.
func MarshalConfig(cfg *Config) ([]byte, error) {
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, fmt.Errorf("launcher: config: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("launcher: config: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// LoadConfig reads and parses a launcher.yaml file from path.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return cfg, nil
}

// SaveConfig atomically writes cfg as canonical YAML to path, creating parent directories if needed.
func SaveConfig(path string, cfg *Config) error {
	data, err := MarshalConfig(cfg)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("launcher: config: mkdir %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".launcher-*.yaml")
	if err != nil {
		return fmt.Errorf("launcher: config: temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("launcher: config: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("launcher: config: close: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("launcher: config: rename: %w", err)
	}
	cleanup = false
	return nil
}

func validTarget(t TargetPlatform) bool {
	return slices.Contains([]TargetPlatform{
		TargetMacOS, TargetWindows, TargetLinux, TargetWeb, TargetAndroid, TargetIOS,
	}, t)
}

func validDevTarget(t string) bool {
	return slices.Contains([]string{"native", "web", "ios", "ios_simulator", "android"}, t)
}

func validatePlainText(field, s string) error {
	if s == "" {
		return fmt.Errorf("%s is required", field)
	}
	if strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s %q must have no surrounding spaces or control characters", field, s)
	}
	return nil
}

func checkDuplicateKeys(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := make(map[string]bool, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i].Value
			if seen[k] {
				return &loaderr.Error{
					Line:    n.Content[i].Line,
					Column:  n.Content[i].Column,
					Field:   k,
					Problem: fmt.Sprintf("line %d: duplicate key %q", n.Content[i].Line, k),
					Fix:     fmt.Sprintf("remove the duplicate %q key", k),
				}
			}
			seen[k] = true
			if err := checkDuplicateKeys(n.Content[i+1]); err != nil {
				return err
			}
		}
	case yaml.SequenceNode, yaml.DocumentNode:
		for _, child := range n.Content {
			if err := checkDuplicateKeys(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// The profile name and email that earlier launcher versions wrote as defaults into every new launcher.yaml. They belong to one person, so a config that still carries them is treated as having no profile and is filled from the detected Git identity instead (nsgo-dev/nsgo-game#3748).
const (
	legacyDefaultProfileName  = "Haduki"
	legacyDefaultProfileEmail = "suzukaze.haduki@gmail.com"
)

// forgetLegacyDefaultProfile clears a profile name or email that is still the legacy built-in default.
func forgetLegacyDefaultProfile(cfg *Config) {
	if cfg.ProfileName == legacyDefaultProfileName {
		cfg.ProfileName = ""
	}
	if cfg.ProfileEmail == legacyDefaultProfileEmail {
		cfg.ProfileEmail = ""
	}
}
