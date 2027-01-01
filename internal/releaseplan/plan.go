// Package releaseplan plans and formats `nsgo build` release invocations and credits checks shared by `cmd/game release` and the scene editor's Export panel.
package releaseplan

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	toolingassets "github.com/nsgo-dev/nsgo-game/pkg/tooling/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/sizecheck"
)

// ReleaseTag is the Go build tag passed to nsgo build so development-only code (pkg/mcp, pkg/tooling/gamedebug, pkg/tooling/hotreload, pkg/tooling/devstate, and physics/AI debug drawing) compiles its release stubs.
// Templates also set build.release_tags: [release] in nsgo.yaml so `nsgo build -release` (which game release runs, and store/steam builds) apply it automatically.
const ReleaseTag = "release"

// DefaultPlatforms are what game release builds when neither -target nor game.yaml's export presets say otherwise, as nsgo build -target names them: macos, windows, linux and android expand to their architectures, and ios and web are one target each.
var DefaultPlatforms = []string{"macos", "windows", "linux", "web", "ios", "android"}

// PlatformSupportURL is the English documentation anchor describing experimental targets and per-feature platform support.
const PlatformSupportURL = "https://nsgo.games/docs/platforms/#experimental-targets"

// PlatformSupportURLZH is the Simplified Chinese documentation anchor describing experimental targets and per-feature platform support.
const PlatformSupportURLZH = "https://nsgo.games/zh/docs/platforms/#实验性目标平台"

// ExperimentalInfo describes why an NSGo platform is marked experimental and where its support status and upstream tracking issue are documented.
type ExperimentalInfo struct {
	// Platform is the canonical NSGo platform name (such as "tvos", "watchos", "harmonyos", or "miniprogram").
	Platform string
	// Missing summarizes the core game capabilities unavailable on this platform in the current NSGo release.
	Missing string
	// IssueURL is the upstream nsgo-dev/nsgo tracking issue for this platform.
	IssueURL string
}

// Experimental is the single source of truth for NSGo platforms accepted as experimental by game.yaml export presets, game release, and the scene editor. None of these platforms are built or vetted in CI, and NSGo has no GPU view on any of them (and no audio on any but minigame). When NSGo enables audio and a GPU view on one of them, remove it from this set and add it to .github/workflows/check.yml in the same pull request.
var Experimental = map[string]ExperimentalInfo{
	"tvos": {
		Platform: "tvos",
		Missing:  "no audio, no GPU view, and not tested in CI",
		IssueURL: "https://github.com/nsgo-dev/nsgo/issues/1317",
	},
	"watchos": {
		Platform: "watchos",
		Missing:  "no audio, no GPU view, no gamepad, and not tested in CI",
		IssueURL: "https://github.com/nsgo-dev/nsgo/issues/1318",
	},
	"harmonyos": {
		Platform: "harmonyos",
		Missing:  "no audio, no GPU view, no gamepad, and not tested in CI",
		IssueURL: "https://github.com/nsgo-dev/nsgo/issues/1521",
	},
	"miniprogram": {
		Platform: "miniprogram",
		Missing:  "no audio, no GPU view, no gamepad, and not tested in CI",
		IssueURL: "https://github.com/nsgo-dev/nsgo/issues/1505",
	},
	"minigame": {
		Platform: "minigame",
		Missing:  "no GPU view, no gamepad, a 4 MB main package, and not tested in CI",
		IssueURL: "https://github.com/nsgo-dev/nsgo/issues/2671",
	},
}

// PlatformOf returns the NSGo platform name that target belongs to (the segment before the first underscore, or target itself when there is none).
func PlatformOf(target string) string {
	platform, _, _ := strings.Cut(target, "_")
	return platform
}

// IsExperimental reports whether targetOrPlatform belongs to an experimental platform.
func IsExperimental(targetOrPlatform string) bool {
	_, ok := Experimental[PlatformOf(targetOrPlatform)]
	return ok
}

// ExperimentalInfoFor returns the experimental metadata for targetOrPlatform, or false when it is not experimental.
func ExperimentalInfoFor(targetOrPlatform string) (ExperimentalInfo, bool) {
	info, ok := Experimental[PlatformOf(targetOrPlatform)]
	return info, ok
}

// ExperimentalPlatforms returns the unique experimental platforms referenced by targets, preserving first-seen order.
func ExperimentalPlatforms(targets []string) []ExperimentalInfo {
	var out []ExperimentalInfo
	seen := make(map[string]bool)
	for _, t := range targets {
		plat := PlatformOf(t)
		if seen[plat] {
			continue
		}
		if info, ok := Experimental[plat]; ok {
			seen[plat] = true
			out = append(out, info)
		}
	}
	return out
}

// ExperimentalDocsURL returns the platform support documentation URL for lang ("zh" for Simplified Chinese, English otherwise).
func ExperimentalDocsURL(lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		return PlatformSupportURLZH
	}
	return PlatformSupportURL
}

// FormatExperimentalWarning formats the single-line warning printed by game release and the editor's export log for an experimental platform.
func FormatExperimentalWarning(info ExperimentalInfo) string {
	return fmt.Sprintf("game release: warning: target platform %q is experimental (%s); see %s and %s", info.Platform, info.Missing, PlatformSupportURL, info.IssueURL)
}

// SteamPlatforms are what game release builds by default for the steam channel, whose depots nsgo build makes only of desktop targets.
var SteamPlatforms = []string{"macos", "windows", "linux"}

// Channels are the distribution channels nsgo build accepts for -channel.
var Channels = []string{"direct", "store", "steam", "none"}

// DefaultOutput is the directory nsgo build writes to when nsgo.yaml's build.output is empty, from NSGo v0.3.0's cmd/nsgo/project.go.
const DefaultOutput = "dist"

// NoCreditsNote is what game release prints when game.yaml has no assets section, and so no credits file is written.
const NoCreditsNote = "game release: note: game.yaml has no assets section, so no " + credits.FileName + " is written; credit the assets the game ships yourself"

// ErrInvalidTarget is wrapped when Options.Targets contains an empty target entry.
var ErrInvalidTarget = errors.New("invalid target")

// ErrExperimentalTarget is wrapped when Options.Strict refuses one or more experimental target platforms.
var ErrExperimentalTarget = errors.New("experimental target platform")

// ErrHostUnavailableTarget is wrapped when an explicitly requested -target cannot be built on Options.Host.
var ErrHostUnavailableTarget = errors.New("target cannot be built on this host")

// ErrNoBuildableTargets is wrapped when every resolved preset or default target is skipped on Options.Host.
var ErrNoBuildableTargets = errors.New("no buildable targets on this host")

// ErrInvalidKeepPattern is wrapped when Options.Keep contains an invalid asset glob pattern.
var ErrInvalidKeepPattern = errors.New("invalid keep pattern")

// Host describes a machine's ability to build host-restricted NSGo targets (macOS and Apple mobile SDKs).
type Host struct {
	// GOOS is the host operating system (such as "darwin", "linux", or "windows").
	GOOS string
	// HasAppleSDK reports whether Xcode provides the Apple SDK named sdk (such as "iphoneos", "iphonesimulator", "appletvos", "appletvsimulator", "watchos", or "watchsimulator").
	HasAppleSDK func(sdk string) bool
}

// CurrentHost returns a Host describing the running machine. On darwin, Apple mobile SDK availability is probed lazily via `xcrun --sdk <sdk> --show-sdk-path` and cached per SDK name.
func CurrentHost() *Host {
	cache := make(map[string]bool)
	return &Host{
		GOOS: runtime.GOOS,
		HasAppleSDK: func(sdk string) bool {
			if ok, cached := cache[sdk]; cached {
				return ok
			}
			ok := exec.Command("xcrun", "--sdk", sdk, "--show-sdk-path").Run() == nil
			cache[sdk] = ok
			return ok
		},
	}
}

// AllTargetsHost returns a Host that reports every target as buildable, useful in tests that mock nsgo build across platforms.
func AllTargetsHost() *Host {
	return &Host{
		GOOS:        "darwin",
		HasAppleSDK: func(string) bool { return true },
	}
}

// SkippedTarget describes a target that cannot be built on the current host and why.
type SkippedTarget struct {
	Target string
	Reason string
}

// FormatSkippedTarget formats the single-line message printed when game release skips an unavailable preset or default target.
func FormatSkippedTarget(s SkippedTarget) string {
	return fmt.Sprintf("game release: skipped %s: %s", s.Target, s.Reason)
}

// UnsignedTarget describes a target built without the signing configuration it needs to be installed or distributed.
type UnsignedTarget struct {
	Target string
	Detail string
}

// FormatUnsignedNote formats the single-line note printed when a release target such as ios or macos_arm64 builds unsigned for lack of signing configuration.
func FormatUnsignedNote(u UnsignedTarget) string {
	return fmt.Sprintf("game release: note: %s is unsigned (%s)", u.Target, u.Detail)
}

// UnavailableTargetsError is returned when explicit -target arguments cannot be built on Options.Host.
type UnavailableTargetsError struct {
	Targets []SkippedTarget
}

func (e *UnavailableTargetsError) Error() string {
	if len(e.Targets) == 1 {
		t := e.Targets[0]
		return fmt.Sprintf("cannot build requested target %q on this host: %s", t.Target, t.Reason)
	}
	var b strings.Builder
	b.WriteString("cannot build requested targets on this host:")
	for _, t := range e.Targets {
		fmt.Fprintf(&b, "\n  - %s: %s", t.Target, t.Reason)
	}
	return b.String()
}

func (e *UnavailableTargetsError) Unwrap() error {
	return ErrHostUnavailableTarget
}

func appleSDKFor(target string) (string, bool) {
	switch target {
	case "ios":
		return "iphoneos", true
	case "ios_simulator":
		return "iphonesimulator", true
	case "tvos":
		return "appletvos", true
	case "tvos_simulator":
		return "appletvsimulator", true
	case "watchos":
		return "watchos", true
	case "watchos_simulator":
		return "watchsimulator", true
	}
	return "", false
}

func hostUnavailableReason(h *Host, target string) string {
	if h == nil {
		return ""
	}
	if PlatformOf(target) == "macos" {
		if h.GOOS != "darwin" {
			return "needs macOS"
		}
		return ""
	}
	if sdk, ok := appleSDKFor(target); ok {
		if h.GOOS != "darwin" {
			return "needs macOS with Xcode"
		}
		if h.HasAppleSDK == nil || !h.HasAppleSDK(sdk) {
			return fmt.Sprintf("needs Xcode (%s SDK unavailable)", sdk)
		}
	}
	return ""
}

// ExperimentalTargetsError is returned by Build when Options.Strict is true and the resolved build targets include one or more experimental platforms.
type ExperimentalTargetsError struct {
	Platforms []ExperimentalInfo
}

func (e *ExperimentalTargetsError) Error() string {
	if len(e.Platforms) == 1 {
		p := e.Platforms[0]
		return fmt.Sprintf("experimental target platform %q refused by -strict (%s); see %s and %s", p.Platform, p.Missing, PlatformSupportURL, p.IssueURL)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "experimental target platforms refused by -strict (see %s):", PlatformSupportURL)
	for _, p := range e.Platforms {
		fmt.Fprintf(&b, "\n  - %s (%s; %s)", p.Platform, p.Missing, p.IssueURL)
	}
	return b.String()
}

func (e *ExperimentalTargetsError) Unwrap() error {
	return ErrExperimentalTarget
}

// NSGoIconConfig holds the icon settings in nsgo.yaml read by release readiness checks.
type NSGoIconConfig struct {
	// Apple is icon.apple, an Icon Composer .icon (macOS/iOS) or .icns (macOS only).
	Apple string `yaml:"apple"`
	// PNG is icon.png, the square PNG icon fallback used across targets including iOS.
	PNG string `yaml:"png"`
	// SVG is icon.svg, which takes icon.png's place; NSGo refuses a file that sets both.
	SVG string `yaml:"svg"`
}

// NSGoSignConfig holds the signing settings in nsgo.yaml read by release readiness checks.
type NSGoSignConfig struct {
	Identity     string `yaml:"identity"`
	Profile      string `yaml:"profile"`
	MacOSProfile string `yaml:"macos_profile"`
	Keystore     string `yaml:"keystore"`
	KeyAlias     string `yaml:"key_alias"`
	Certificate  string `yaml:"certificate"`
	SignCommand  string `yaml:"sign_command"`
	Notarize     string `yaml:"notarize"`
}

// NSGoPrivacyConfig holds apple.privacy in nsgo.yaml, which nsgo build merges into PrivacyInfo.xcprivacy.
type NSGoPrivacyConfig struct {
	AccessedAPIs    map[string][]string `yaml:"accessed_apis"`
	CollectedData   []map[string]any    `yaml:"collected_data"`
	Tracking        *bool               `yaml:"tracking"`
	TrackingDomains []string            `yaml:"tracking_domains"`
}

// NSGoAppleConfig holds the Apple-specific settings in nsgo.yaml read by release readiness checks.
type NSGoAppleConfig struct {
	Privacy NSGoPrivacyConfig `yaml:"privacy"`
}

// NSGoSettings are the parts of nsgo.yaml that game release, readiness checks, and the editor's publish flow read.
type NSGoSettings struct {
	// Name is nsgo.yaml's name, used by nsgo build to name package directories and desktop executables.
	Name string
	// ID is nsgo.yaml's id, the reverse-DNS bundle identifier / application ID.
	ID string
	// Version is nsgo.yaml's version, used by nsgo build to name package directories.
	Version string
	// BuildNumber is nsgo.yaml's build_number (CFBundleVersion, versionCode) as written; empty when the file leaves it to derive from version.
	BuildNumber string
	// Channel is updates.channel, the channel nsgo build hands the packages out through when -channel does not say.
	Channel string
	// Output is build.output, the directory nsgo build writes to when neither -output nor game.yaml's export.output says, relative to the project unless absolute; empty is nsgo's default, dist.
	Output string
	// ItchProject is itch.project, the itch.io owner/game slug when configured.
	ItchProject string
	// ItchChannels is itch.channels, mapping NSGo build target names to custom itch.io channel names.
	ItchChannels map[string]string
	// Icon is nsgo.yaml's icon section.
	Icon NSGoIconConfig
	// Sign is nsgo.yaml's sign section.
	Sign NSGoSignConfig
	// SignProfile is sign.profile (trimmed), the iOS provisioning profile path; empty means ios device builds are unsigned.
	SignProfile string
	// Apple is nsgo.yaml's apple section.
	Apple NSGoAppleConfig
	// MiniGameAppID is minigame.appid, each mini game platform's AppID keyed by the name after minigame_ in its target (wechat, douyin), trimmed; nil when none is set. NSGo builds the mini game with it, else with miniprogram.appid's for the platform.
	MiniGameAppID map[string]string
	// MiniProgramAppID is miniprogram.appid, each mini program platform's AppID keyed by the name after miniprogram_ in its target (wechat, douyin, qq, alipay), trimmed; nil when none is set. NSGo writes it into the developer tool's project file when it builds the target.
	MiniProgramAppID map[string]string
}

// ReadNSGoSettings reads dir's nsgo.yaml. The file is nsgo's, which validates it when it builds, so fields game release does not read are left alone rather than refused.
func ReadNSGoSettings(dir string) (NSGoSettings, error) {
	path := filepath.Join(dir, project.NSGoFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return NSGoSettings{}, fmt.Errorf("%s has no %s; run game release in the game's root or name it", dir, project.NSGoFileName)
	}
	if err != nil {
		return NSGoSettings{}, err
	}
	return parseNSGoSettings(path, data)
}

func parseNSGoSettings(path string, data []byte) (NSGoSettings, error) {
	shared, err := project.ParseNSGoSettings(data)
	if err != nil {
		return NSGoSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	// The release-only sections; project.ParseNSGoSettings reads the rest.
	var file struct {
		BuildNumber string `yaml:"build_number"`
		Updates     struct {
			Channel string `yaml:"channel"`
		} `yaml:"updates"`
		Itch struct {
			Project  string            `yaml:"project"`
			Channels map[string]string `yaml:"channels"`
		} `yaml:"itch"`
		Icon        NSGoIconConfig  `yaml:"icon"`
		Sign        NSGoSignConfig  `yaml:"sign"`
		Apple       NSGoAppleConfig `yaml:"apple"`
		MiniProgram struct {
			AppID map[string]string `yaml:"appid"`
		} `yaml:"miniprogram"`
		MiniGame struct {
			AppID map[string]string `yaml:"appid"`
		} `yaml:"minigame"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return NSGoSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	var itchChannels map[string]string
	if len(file.Itch.Channels) > 0 {
		itchChannels = make(map[string]string, len(file.Itch.Channels))
		for k, v := range file.Itch.Channels {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				itchChannels[k] = v
			}
		}
		if len(itchChannels) == 0 {
			itchChannels = nil
		}
	}
	return NSGoSettings{
		Name:         shared.Name,
		ID:           shared.ID,
		Version:      shared.Version,
		BuildNumber:  strings.TrimSpace(file.BuildNumber),
		Channel:      strings.TrimSpace(file.Updates.Channel),
		Output:       shared.BuildOutput,
		ItchProject:  strings.TrimSpace(file.Itch.Project),
		ItchChannels: itchChannels,
		Icon:         file.Icon,
		Sign:         file.Sign,
		SignProfile:  strings.TrimSpace(file.Sign.Profile),
		Apple:        file.Apple,

		MiniProgramAppID: trimmedNonEmpty(file.MiniProgram.AppID),
		MiniGameAppID:    trimmedNonEmpty(file.MiniGame.AppID),
	}, nil
}

// trimmedNonEmpty returns m with keys and values trimmed and empty entries dropped, or nil when none remain.
func trimmedNonEmpty(m map[string]string) map[string]string {
	var out map[string]string
	for k, v := range m {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(m))
		}
		out[k] = v
	}
	return out
}

// Settings are the parts of game.yaml that game release reads: the build output directory, the build targets of the export presets and the assets section, whose assets the credits file lists.
type Settings struct {
	// Output is export.output, a slash-separated directory inside the project; empty leaves nsgo.yaml's build.output.
	Output string
	// Targets are the presets' targets in order, a preset without targets giving its platform name; nil without presets.
	Targets []string
	// Presets are the export presets declared in game.yaml, carrying optional per-preset asset delivery placement and caps.
	Presets []project.Preset
	// Assets is the assets section as package project parses it with the whole file; nil when game.yaml has none, and then no credits file is written.
	Assets *project.Assets
	// AllowResources lists intentionally shipped dotfiles under resources/.
	AllowResources []string
	// CreditsMode is export.credits ("resources" or "beside"); empty defaults to "resources".
	CreditsMode string
}

// SettingsFromProject extracts release Settings from an in-memory project.File.
func SettingsFromProject(f *project.File) Settings {
	if f == nil {
		return Settings{}
	}
	var s Settings
	if f.Export != nil {
		s.Output = f.Export.Output
		s.CreditsMode = f.Export.Credits
		if len(f.Export.Presets) > 0 {
			s.Targets = f.BuildTargets()
			s.Presets = make([]project.Preset, len(f.Export.Presets))
			for i, p := range f.Export.Presets {
				s.Presets[i] = project.Preset{
					Name:     p.Name,
					Platform: p.Platform,
					Targets:  slices.Clone(p.Targets),
					Features: slices.Clone(p.Features),
					Tags:     slices.Clone(p.Tags),
					Include:  slices.Clone(p.Include),
					Exclude:  slices.Clone(p.Exclude),
					Delivery: p.Delivery.Clone(),
				}
			}
		}
		s.AllowResources = slices.Clone(f.Export.AllowResources)
	}
	s.Assets = f.Assets
	return s
}

// Options are game release's build flags.
type Options struct {
	// Preset is -preset, naming one export preset in game.yaml (by Name, or by Platform when unnamed) to build on its own.
	Preset string
	// Targets is -target, comma-separated; empty takes game.yaml's presets, else SteamPlatforms for the steam channel, else DefaultPlatforms.
	Targets string
	// Output is -output; empty takes game.yaml's export.output, else nsgo.yaml's build.output.
	Output string
	// Channel is -channel, which nsgo build takes as the channel the packages are handed out through.
	Channel string
	// Version is -version, overriding nsgo.yaml's version for this build.
	Version string
	// BuildNumber is -build-number (CFBundleVersion and Android versionCode); 0 leaves nsgo.yaml's build_number.
	BuildNumber int
	// Sign is -sign, the macOS/iOS codesign identity overriding nsgo.yaml's sign.identity.
	Sign string
	// Keystore is -keystore, the Android keystore (PKCS#12 or JKS) overriding nsgo.yaml's sign.keystore.
	Keystore string
	// KeyAlias is -key-alias, the alias of the Android keystore key overriding nsgo.yaml's sign.key_alias.
	KeyAlias string
	// Notes is -release-notes, a Markdown file nsgo build puts in the update manifest and appcasts.
	Notes string
	// Jobs is -jobs, how many targets build at once; 0 leaves nsgo's default.
	Jobs int
	// Strict is -strict, refusing experimental target platforms with *ExperimentalTargetsError instead of printing warnings.
	Strict bool
	// Host, when non-nil, filters preset/default targets that this host cannot build into Plan.Skipped and fails with *UnavailableTargetsError if an explicit Targets entry cannot build.
	Host *Host
	// PruneUnused is -prune-unused, excluding unreferenced assets reported by refs.Project.UnreferencedAssets from release manifests, asset delivery layouts, and packaged resources/ directories.
	PruneUnused bool
	// Keep lists slash-separated glob patterns (supporting ** and path.Match wildcards) of asset paths preserved when PruneUnused is true.
	Keep []string
}

// ResolveTargets resolves the ordered list of nsgo build targets from opts, settings, and nsgo.
func ResolveTargets(opts Options, settings Settings, nsgo NSGoSettings) ([]string, error) {
	targets := DefaultPlatforms
	channel := opts.Channel
	if channel == "" {
		channel = nsgo.Channel
	}
	if channel == "steam" {
		targets = SteamPlatforms
	}
	if settings.Targets != nil {
		targets = settings.Targets
	}
	if opts.Targets != "" {
		targets = strings.Split(opts.Targets, ",")
		for _, t := range targets {
			if t == "" {
				return nil, fmt.Errorf("%w: -target %q names an empty target", ErrInvalidTarget, opts.Targets)
			}
		}
	}
	return append([]string(nil), targets...), nil
}

func resolvePlanTargets(opts Options, settings Settings, nsgo NSGoSettings) (targets []string, skipped []SkippedTarget, err error) {
	raw, err := ResolveTargets(opts, settings, nsgo)
	if err != nil {
		return nil, nil, err
	}
	if opts.Host == nil {
		return raw, nil, nil
	}
	if opts.Targets != "" {
		var unavailable []SkippedTarget
		for _, t := range raw {
			if why := hostUnavailableReason(opts.Host, t); why != "" {
				unavailable = append(unavailable, SkippedTarget{Target: t, Reason: why})
			}
		}
		if len(unavailable) > 0 {
			return nil, nil, &UnavailableTargetsError{Targets: unavailable}
		}
		return raw, nil, nil
	}
	kept := make([]string, 0, len(raw))
	for _, t := range raw {
		if why := hostUnavailableReason(opts.Host, t); why != "" {
			skipped = append(skipped, SkippedTarget{Target: t, Reason: why})
			continue
		}
		kept = append(kept, t)
	}
	if len(kept) == 0 {
		parts := make([]string, len(skipped))
		for i, s := range skipped {
			parts[i] = fmt.Sprintf("%s (%s)", s.Target, s.Reason)
		}
		return nil, skipped, fmt.Errorf("%w: skipped %s", ErrNoBuildableTargets, strings.Join(parts, ", "))
	}
	return kept, skipped, nil
}

// OutputDir returns the absolute directory nsgo build writes the release to, as Args passes it and nsgo resolves it: -output, relative to the working directory, else game.yaml's export.output, else nsgo.yaml's build.output, else dist, these relative to dir.
func OutputDir(dir string, opts Options, settings Settings, nsgo NSGoSettings) (string, error) {
	switch {
	case opts.Output != "":
		return filepath.Abs(opts.Output)
	case settings.Output != "":
		return filepath.Join(dir, filepath.FromSlash(settings.Output)), nil
	case nsgo.Output != "":
		if filepath.IsAbs(nsgo.Output) {
			return filepath.Clean(nsgo.Output), nil
		}
		return filepath.Join(dir, filepath.FromSlash(nsgo.Output)), nil
	}
	return filepath.Join(dir, DefaultOutput), nil
}

// Args returns the arguments of the go command that builds the project in dir: go -C dir tool nsgo build with the targets and output resolved from opts, then game.yaml's settings, then the defaults, the channel coming from opts, then nsgo.yaml. nsgo.yaml's build.targets is not a default: it holds the portable cross-host list for a plain nsgo build, while game.yaml's export presets hold the full release list (including macOS and iOS). Paths in opts are relative to the working directory, and game.yaml's output to dir.
func Args(dir string, opts Options, settings Settings, nsgo NSGoSettings) ([]string, error) {
	targets, _, err := resolvePlanTargets(opts, settings, nsgo)
	if err != nil {
		return nil, err
	}
	return buildArgs(dir, opts, settings, targets)
}

func buildArgs(dir string, opts Options, settings Settings, targets []string) ([]string, error) {
	return buildArgsWithExtra(dir, opts, settings, targets, "", nil)
}

func buildArgsWithExtra(dir string, opts Options, settings Settings, targets []string, presetOutput string, features []string) ([]string, error) {
	// -release adds nsgo.yaml's build.release_tags, which nsgo build adds by itself only for store and steam builds.
	args := []string{"-C", dir, "tool", "nsgo", "build", "-release", "-target", strings.Join(targets, ",")}
	switch {
	case presetOutput != "":
		args = append(args, "-output", presetOutput)
	case opts.Output != "":
		abs, err := filepath.Abs(opts.Output)
		if err != nil {
			return nil, err
		}
		args = append(args, "-output", abs)
	case settings.Output != "":
		args = append(args, "-output", filepath.FromSlash(settings.Output))
	}
	if opts.Channel != "" {
		args = append(args, "-channel", opts.Channel)
	}
	if opts.Version != "" {
		args = append(args, "-version", opts.Version)
	}
	if opts.BuildNumber > 0 {
		args = append(args, "-build-number", strconv.Itoa(opts.BuildNumber))
	}
	if opts.Sign != "" {
		args = append(args, "-sign", opts.Sign)
	}
	if opts.Keystore != "" {
		abs, err := filepath.Abs(opts.Keystore)
		if err != nil {
			return nil, err
		}
		args = append(args, "-keystore", abs)
	}
	if opts.KeyAlias != "" {
		args = append(args, "-key-alias", opts.KeyAlias)
	}
	if opts.Notes != "" {
		abs, err := filepath.Abs(opts.Notes)
		if err != nil {
			return nil, err
		}
		args = append(args, "-release-notes", abs)
	}
	if opts.Jobs != 0 {
		args = append(args, "-jobs", strconv.Itoa(opts.Jobs))
	}
	if ld := FeaturesLDFlag(features); ld != "" {
		args = append(args, "-ldflags", ld)
	}
	return args, nil
}

// ShellQuote writes args as one line a POSIX shell reads back as the same arguments.
func ShellQuote(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./,=:+@%", r))
		}) < 0 {
			quoted[i] = a
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

// ReleaseEnv returns the default environment overrides applied to release invocations of nsgo build.
func ReleaseEnv() []string {
	return []string{"GOFLAGS=-tags=" + ReleaseTag}
}

// GOFLAGSWithReleaseTag returns a GOFLAGS value equivalent to existing with ReleaseTag merged into its -tags setting. Non-tag flags and any existing tags are preserved without duplicating ReleaseTag.
func GOFLAGSWithReleaseTag(existing string) string {
	return MergeGOFLAGS(existing, "-tags="+ReleaseTag)
}

// MergeGOFLAGS combines base and extra GOFLAGS values, keeping all non-tag flags and merging the effective -tags lists of both without duplicates. Within each input, a later -tags= replaces an earlier one, matching Go's own GOFLAGS parsing.
func MergeGOFLAGS(base, extra string) string {
	baseOther, baseTags := splitGOFLAGS(base)
	extraOther, extraTags := splitGOFLAGS(extra)

	out := make([]string, 0, len(baseOther)+len(extraOther)+1)
	out = append(out, baseOther...)
	out = append(out, extraOther...)

	mergedTags := make([]string, 0, len(baseTags)+len(extraTags))
	for _, tag := range baseTags {
		if !slices.Contains(mergedTags, tag) {
			mergedTags = append(mergedTags, tag)
		}
	}
	for _, tag := range extraTags {
		if !slices.Contains(mergedTags, tag) {
			mergedTags = append(mergedTags, tag)
		}
	}
	if len(mergedTags) > 0 {
		out = append(out, "-tags="+strings.Join(mergedTags, ","))
	}
	return strings.Join(out, " ")
}

func splitGOFLAGS(flags string) (other, tags []string) {
	for _, field := range strings.Fields(flags) {
		norm := field
		if strings.HasPrefix(norm, "--") {
			norm = norm[1:]
		}
		if value, ok := strings.CutPrefix(norm, "-tags="); ok {
			tags = tags[:0]
			for _, raw := range strings.Split(value, ",") {
				if tag := strings.TrimSpace(raw); tag != "" && !slices.Contains(tags, tag) {
					tags = append(tags, tag)
				}
			}
			continue
		}
		other = append(other, field)
	}
	return other, tags
}

// WithReleaseEnv returns a copy of baseEnv with GOFLAGS updated so nsgo build compiles with ReleaseTag. When baseEnv is nil, os.Environ() is used.
func WithReleaseEnv(baseEnv []string) []string {
	return ApplyEnv(baseEnv, ReleaseEnv())
}

// ApplyEnv returns a copy of baseEnv with overrides ("KEY=VALUE") applied. When baseEnv is nil, os.Environ() is used. A GOFLAGS override is merged into any existing GOFLAGS entry via MergeGOFLAGS so caller flags such as -mod=mod or custom build tags are preserved.
func ApplyEnv(baseEnv, overrides []string) []string {
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	if len(overrides) == 0 {
		return slices.Clone(baseEnv)
	}
	overrideKeys := make(map[string]string, len(overrides))
	overrideOrder := make([]string, 0, len(overrides))
	for _, entry := range overrides {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || k == "" {
			continue
		}
		upper := strings.ToUpper(k)
		if _, seen := overrideKeys[upper]; !seen {
			overrideOrder = append(overrideOrder, upper)
		}
		if upper == "GOFLAGS" {
			overrideKeys[upper] = MergeGOFLAGS(overrideKeys[upper], v)
		} else {
			overrideKeys[upper] = v
		}
	}

	var existingGOFLAGS string
	out := make([]string, 0, len(baseEnv)+len(overrideOrder))
	for _, entry := range baseEnv {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		upper := strings.ToUpper(k)
		if _, overridden := overrideKeys[upper]; overridden {
			if upper == "GOFLAGS" {
				existingGOFLAGS = v
			}
			continue
		}
		out = append(out, entry)
	}

	for _, upper := range overrideOrder {
		v := overrideKeys[upper]
		if upper == "GOFLAGS" {
			out = append(out, "GOFLAGS="+MergeGOFLAGS(existingGOFLAGS, v))
			continue
		}
		// Preserve original casing from the last override with this key.
		key := upper
		for _, entry := range overrides {
			if k, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, upper) {
				key = k
			}
		}
		out = append(out, key+"="+v)
	}
	return out
}

// formatEnvCommand formats env assignments followed by cmdArgs as a POSIX shell line.
func formatEnvCommand(env, cmdArgs []string) string {
	parts := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k != "" {
			parts = append(parts, k+"="+ShellQuote([]string{v}))
		}
	}
	parts = append(parts, ShellQuote(cmdArgs))
	return strings.Join(parts, " ")
}

// DeliveryPlan records the planned asset package layout and caps for one built target whose export preset declared delivery.
type DeliveryPlan struct {
	// PresetName is the export preset's optional name.
	PresetName string
	// Platform is the export preset's platform.
	Platform string
	// Target is the concrete NSGo build target.
	Target string
	// Delivery is the preset's asset delivery mapping and caps.
	Delivery *project.AssetDelivery
	// RemoteBase is the remote origin URL prefix from assets.remote.base, if configured.
	RemoteBase string
	// Report is the deterministic pre-build (or post-layout) asset package report.
	Report toolingassets.Report
}

// Plan is a validated release build plan ready for dry-run printing or execution.
type Plan struct {
	// Dir is the absolute project directory.
	Dir string
	// AppName is nsgo.yaml's name, used to locate built desktop binaries under OutputDir.
	AppName string
	// AppVersion is nsgo.yaml's version, used to locate built desktop binaries under OutputDir.
	AppVersion string
	// Targets are the resolved nsgo build targets in build order.
	Targets []string
	// Skipped lists preset or default targets omitted because Options.Host cannot build them.
	Skipped []SkippedTarget
	// Unsigned lists build targets (ios without sign.profile, macOS without a signing identity) that will be produced unsigned rather than dropped.
	Unsigned []UnsignedTarget
	// Experimental lists the unique experimental platforms referenced by Targets, in first-seen order.
	Experimental []ExperimentalInfo
	// Env are the environment variable overrides (such as GOFLAGS=-tags=release) applied when executing Args.
	Env []string
	// Args are the arguments passed to the `go` command.
	Args []string
	// CommandLine is the POSIX-quoted command (with Env prefix) printed by -dry-run.
	CommandLine string
	// OutputDir is the resolved absolute directory where release packages are written.
	OutputDir string
	// AssetsConfigured reports whether game.yaml declared an assets section.
	AssetsConfigured bool
	// Credits are the collected asset credits when AssetsConfigured is true.
	Credits []credits.Entry
	// CreditsPath is the full path where CREDITS.md will be written, or empty when AssetsConfigured is false.
	CreditsPath string
	// ResourcesCreditsPath is the full path where resources/credits.yaml will be written before nsgo build, or empty when AssetsConfigured is false or export.credits is "beside".
	ResourcesCreditsPath string
	// GeneratedAssets are the generated asset provenance records scanned from *.source.yaml sidecars under Dir.
	GeneratedAssets []credits.GeneratedAssetLicense
	// GeneratedContentPath is the full path where GENERATED_CONTENT.md will be written beside CREDITS.md, or empty when the project has no generated assets.
	GeneratedContentPath string
	// Deliveries lists per-target asset delivery plans for presets that configure delivery.
	Deliveries []DeliveryPlan
	// Preset is the selected export preset name when Options.Preset was specified.
	Preset string
	// Features are the preset's custom feature tags when building a single preset.
	Features []string
	// Tags are the preset's custom Go build tags when building a single preset.
	Tags []string
	// Include are the preset's asset include globs when building a single preset.
	Include []string
	// Exclude are the preset's asset exclude globs when building a single preset.
	Exclude []string
	// ExcludedAssets are the sorted project-relative asset paths excluded by Include/Exclude or PruneUnused when building a single preset.
	ExcludedAssets []string
	// PrunedAssets are the sorted project-relative paths of unreferenced assets pruned when Options.PruneUnused is true (after applying Options.Keep).
	PrunedAssets []string
	// Builds lists the ordered nsgo build invocations that execute this Plan.
	Builds []PresetBuild
}

// Build resolves nsgo.yaml, command arguments, output directory, experimental target warnings, and asset credits for a release build in dir. It fails before building when nsgo.yaml is missing, options are invalid, Options.Strict refuses an experimental target (*ExperimentalTargetsError), or any declared asset has no credit (*credits.MissingError).
func Build(dir string, opts Options, settings Settings) (*Plan, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	nsgo, err := ReadNSGoSettings(absDir)
	if err != nil {
		return nil, err
	}
	appVersion := nsgo.Version
	if opts.Version != "" {
		appVersion = opts.Version
	}

	pruned, err := scanPrunedAssets(absDir, opts)
	if err != nil {
		return nil, err
	}

	// Select either one named preset, multiple split per-preset builds, or the legacy combined single build.
	if opts.Preset != "" {
		return buildNamedPresetPlan(absDir, appVersion, opts, settings, nsgo, pruned)
	}
	if opts.Targets == "" && (needsSplitPresetBuilds(settings.Presets) || (len(settings.Presets) > 1 && hasPlatformImageOverrides(absDir, settings.Assets))) {
		return buildSplitPresetsPlan(absDir, appVersion, opts, settings, nsgo, pruned)
	}

	targets, skipped, err := resolvePlanTargets(opts, settings, nsgo)
	if err != nil {
		return nil, err
	}
	exp := ExperimentalPlatforms(targets)
	if opts.Strict && len(exp) > 0 {
		return nil, &ExperimentalTargetsError{Platforms: exp}
	}
	unsigned := collectUnsignedTargets(targets, opts, nsgo)
	args, err := buildArgs(absDir, opts, settings, targets)
	if err != nil {
		return nil, err
	}
	outDir, err := OutputDir(absDir, opts, settings, nsgo)
	if err != nil {
		return nil, err
	}
	env := ReleaseEnv()
	cmdLine := formatEnvCommand(env, append([]string{"go"}, args...))
	excluded := mergeExcludedWithPruned(nil, pruned, settings.Assets)
	singlePlatform := commonPlatform(targets)
	p := &Plan{
		Dir:              absDir,
		AppName:          nsgo.Name,
		AppVersion:       appVersion,
		Targets:          targets,
		Skipped:          skipped,
		Unsigned:         unsigned,
		Experimental:     exp,
		Env:              env,
		Args:             args,
		CommandLine:      cmdLine,
		OutputDir:        outDir,
		AssetsConfigured: settings.Assets != nil,
		ExcludedAssets:   excluded,
		PrunedAssets:     slices.Clone(pruned),
	}
	if err := populatePlanCredits(p, absDir, outDir, settings); err != nil {
		return nil, err
	}
	deliveries, err := planDeliveries(absDir, targets, settings, pruned)
	if err != nil {
		return nil, err
	}
	p.Deliveries = deliveries
	p.Builds = []PresetBuild{{
		Platform:       singlePlatform,
		Targets:        slices.Clone(targets),
		ExcludedAssets: slices.Clone(excluded),
		PrunedAssets:   slices.Clone(pruned),
		Env:            slices.Clone(env),
		Args:           slices.Clone(args),
		CommandLine:    cmdLine,
		OutputDir:      outDir,
		CreditsPath:    p.CreditsPath,
		Deliveries:     deliveries,
	}}
	return p, nil
}

// commonPlatform returns the single NSGo platform shared by every entry in targets, or "" when targets is empty or spans multiple platforms.
func commonPlatform(targets []string) string {
	if len(targets) == 0 {
		return ""
	}
	plat := PlatformOf(targets[0])
	for _, t := range targets[1:] {
		if PlatformOf(t) != plat {
			return ""
		}
	}
	return plat
}

func scanPrunedAssets(absDir string, opts Options) ([]string, error) {
	if !opts.PruneUnused {
		return nil, nil
	}
	for _, pat := range opts.Keep {
		if !project.ValidateAssetPattern(pat) {
			return nil, fmt.Errorf("%w: %q must be a valid slash-separated pattern inside the project", ErrInvalidKeepPattern, pat)
		}
	}
	proj, err := refs.Scan(os.DirFS(absDir))
	if err != nil {
		return nil, fmt.Errorf("scan unused assets: %w", err)
	}
	unreferenced := proj.UnreferencedAssets()
	if len(unreferenced) == 0 {
		return nil, nil
	}
	var pruned []string
	for _, rel := range unreferenced {
		kept := false
		for _, pat := range opts.Keep {
			if project.MatchAssetPattern(pat, rel) {
				kept = true
				break
			}
		}
		if !kept {
			pruned = append(pruned, rel)
		}
	}
	slices.Sort(pruned)
	return pruned, nil
}

func mergeExcludedWithPruned(excluded, pruned []string, assets *project.Assets) []string {
	if len(pruned) == 0 {
		return excluded
	}
	roots := []string{"resources", "assets"}
	if assets != nil && assets.Manifest != nil {
		inDir := path.Clean(assets.Manifest.In)
		if inDir != "" && inDir != "." && !slices.Contains(roots, inDir) {
			roots = append(roots, inDir)
		}
	}
	seen := make(map[string]bool, len(excluded)+len(pruned))
	out := make([]string, 0, len(excluded)+len(pruned))
	for _, p := range excluded {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range pruned {
		if seen[p] {
			continue
		}
		underRoot := false
		for _, root := range roots {
			if strings.HasPrefix(p, root+"/") {
				underRoot = true
				break
			}
		}
		if underRoot {
			seen[p] = true
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

func collectUnsignedTargets(targets []string, opts Options, nsgo NSGoSettings) []UnsignedTarget {
	// The store channel signs macOS apps with sign.macos_profile's identity, or ad hoc without a profile, and never reads sign.identity.
	macUnsigned := cmp.Or(opts.Channel, nsgo.Channel) != "store" && opts.Sign == "" && strings.TrimSpace(nsgo.Sign.Identity) == ""
	var unsigned []UnsignedTarget
	for _, target := range targets {
		switch {
		case target == "ios" && strings.TrimSpace(nsgo.SignProfile) == "":
			unsigned = append(unsigned, UnsignedTarget{
				Target: target,
				Detail: "no sign.profile in nsgo.yaml; building an unsigned IPA — set sign.profile to install on devices or upload to App Store Connect",
			})
		case PlatformOf(target) == "macos" && macUnsigned:
			unsigned = append(unsigned, UnsignedTarget{
				Target: target,
				Detail: "no sign.identity in nsgo.yaml; building an unsigned app — set sign.identity or pass -sign to distribute it, or -sign - to sign it ad hoc for local testing",
			})
		}
	}
	return unsigned
}

func populatePlanCredits(p *Plan, absDir, outDir string, settings Settings) error {
	var generated []credits.GeneratedAssetLicense
	if settings.Assets != nil {
		entries, err := credits.Collect(absDir, settings.Assets)
		if err != nil {
			return err
		}
		p.Credits = entries
		p.CreditsPath = filepath.Join(outDir, credits.FileName)
		if settings.CreditsMode != project.ExportCreditsBeside {
			p.ResourcesCreditsPath = filepath.Join(absDir, "resources", credits.ResourcesFileName)
		}
		generated, err = credits.ScanGeneratedLicenses(absDir)
		if err != nil {
			return err
		}
	} else {
		var err error
		generated, err = credits.CheckGeneratedLicenses(absDir)
		if err != nil {
			return err
		}
	}
	if len(generated) > 0 {
		p.GeneratedAssets = generated
		p.GeneratedContentPath = filepath.Join(outDir, credits.GeneratedContentFileName)
	}
	return nil
}

func presetOutputArgAndDir(absDir string, opts Options, settings Settings, nsgo NSGoSettings, presetName string, explicitSingle bool) (argVal, absOut string, err error) {
	baseOut, err := OutputDir(absDir, opts, settings, nsgo)
	if err != nil {
		return "", "", err
	}
	// When the caller passed -output for a single -preset build, honor it verbatim.
	if explicitSingle && opts.Output != "" {
		return baseOut, baseOut, nil
	}
	if presetName == "" {
		return "", baseOut, nil
	}
	absOut = filepath.Join(baseOut, presetName)
	switch {
	case opts.Output != "":
		return absOut, absOut, nil
	case settings.Output != "":
		return filepath.Join(filepath.FromSlash(settings.Output), presetName), absOut, nil
	case nsgo.Output != "":
		if filepath.IsAbs(nsgo.Output) {
			return absOut, absOut, nil
		}
		return filepath.Join(filepath.FromSlash(nsgo.Output), presetName), absOut, nil
	default:
		return filepath.Join(DefaultOutput, presetName), absOut, nil
	}
}

func filterPresetTargetsForHost(raw []string, explicit bool, host *Host) (kept []string, skipped []SkippedTarget, err error) {
	if host == nil {
		return slices.Clone(raw), nil, nil
	}
	if explicit {
		var unavailable []SkippedTarget
		for _, t := range raw {
			if why := hostUnavailableReason(host, t); why != "" {
				unavailable = append(unavailable, SkippedTarget{Target: t, Reason: why})
			}
		}
		if len(unavailable) > 0 {
			return nil, nil, &UnavailableTargetsError{Targets: unavailable}
		}
		return slices.Clone(raw), nil, nil
	}
	kept = make([]string, 0, len(raw))
	for _, t := range raw {
		if why := hostUnavailableReason(host, t); why != "" {
			skipped = append(skipped, SkippedTarget{Target: t, Reason: why})
			continue
		}
		kept = append(kept, t)
	}
	return kept, skipped, nil
}

func buildSinglePresetStep(absDir string, opts Options, settings Settings, nsgo NSGoSettings, preset project.Preset, targets []string, explicitSingle bool, pruned []string) (PresetBuild, error) {
	outArg, outDir, err := presetOutputArgAndDir(absDir, opts, settings, nsgo, preset.Name, explicitSingle)
	if err != nil {
		return PresetBuild{}, err
	}
	args, err := buildArgsWithExtra(absDir, opts, settings, targets, outArg, preset.Features)
	if err != nil {
		return PresetBuild{}, err
	}
	env := ReleaseEnvWithTags(preset.Tags)
	cmdLine := formatEnvCommand(env, append([]string{"go"}, args...))
	excluded, err := scanExcludedAssets(absDir, settings.Assets, preset.Include, preset.Exclude)
	if err != nil {
		return PresetBuild{}, err
	}
	excluded = mergeExcludedWithPruned(excluded, pruned, settings.Assets)
	deliveries, err := planDeliveriesForPresets(absDir, targets, settings, []project.Preset{preset}, pruned)
	if err != nil {
		return PresetBuild{}, err
	}
	creditsPath := ""
	if settings.Assets != nil {
		creditsPath = filepath.Join(outDir, credits.FileName)
	}
	return PresetBuild{
		PresetName:     preset.Name,
		Platform:       preset.Platform,
		Targets:        slices.Clone(targets),
		Features:       slices.Clone(preset.Features),
		Tags:           slices.Clone(preset.Tags),
		Include:        slices.Clone(preset.Include),
		Exclude:        slices.Clone(preset.Exclude),
		ExcludedAssets: excluded,
		PrunedAssets:   slices.Clone(pruned),
		Env:            env,
		Args:           args,
		CommandLine:    cmdLine,
		OutputDir:      outDir,
		CreditsPath:    creditsPath,
		Deliveries:     deliveries,
	}, nil
}

func buildNamedPresetPlan(absDir, appVersion string, opts Options, settings Settings, nsgo NSGoSettings, pruned []string) (*Plan, error) {
	preset, ok := findPreset(settings.Presets, opts.Preset)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownPreset, opts.Preset)
	}
	var rawTargets []string
	explicitTargets := opts.Targets != ""
	if explicitTargets {
		rawTargets = strings.Split(opts.Targets, ",")
		for _, t := range rawTargets {
			if t == "" {
				return nil, fmt.Errorf("%w: -target %q names an empty target", ErrInvalidTarget, opts.Targets)
			}
		}
	} else if len(preset.Targets) > 0 {
		rawTargets = slices.Clone(preset.Targets)
	} else {
		rawTargets = []string{preset.Platform}
	}
	targets, skipped, err := filterPresetTargetsForHost(rawTargets, explicitTargets, opts.Host)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		parts := make([]string, len(skipped))
		for i, s := range skipped {
			parts[i] = fmt.Sprintf("%s (%s)", s.Target, s.Reason)
		}
		return nil, fmt.Errorf("%w: skipped %s", ErrNoBuildableTargets, strings.Join(parts, ", "))
	}
	exp := ExperimentalPlatforms(targets)
	if opts.Strict && len(exp) > 0 {
		return nil, &ExperimentalTargetsError{Platforms: exp}
	}
	pb, err := buildSinglePresetStep(absDir, opts, settings, nsgo, preset, targets, true, pruned)
	if err != nil {
		return nil, err
	}
	p := &Plan{
		Dir:              absDir,
		AppName:          nsgo.Name,
		AppVersion:       appVersion,
		Preset:           preset.EffectiveName(),
		Features:         slices.Clone(pb.Features),
		Tags:             slices.Clone(pb.Tags),
		Include:          slices.Clone(pb.Include),
		Exclude:          slices.Clone(pb.Exclude),
		ExcludedAssets:   slices.Clone(pb.ExcludedAssets),
		PrunedAssets:     slices.Clone(pb.PrunedAssets),
		Targets:          slices.Clone(pb.Targets),
		Skipped:          skipped,
		Unsigned:         collectUnsignedTargets(targets, opts, nsgo),
		Experimental:     exp,
		Env:              slices.Clone(pb.Env),
		Args:             slices.Clone(pb.Args),
		CommandLine:      pb.CommandLine,
		OutputDir:        pb.OutputDir,
		AssetsConfigured: settings.Assets != nil,
		Deliveries:       pb.Deliveries,
		Builds:           []PresetBuild{pb},
	}
	if err := populatePlanCredits(p, absDir, pb.OutputDir, settings); err != nil {
		return nil, err
	}
	return p, nil
}

func buildSplitPresetsPlan(absDir, appVersion string, opts Options, settings Settings, nsgo NSGoSettings, pruned []string) (*Plan, error) {
	var allTargets []string
	var allSkipped []SkippedTarget
	var builds []PresetBuild
	var allDeliveries []DeliveryPlan
	for _, preset := range settings.Presets {
		rawTargets := preset.Targets
		if len(rawTargets) == 0 {
			rawTargets = []string{preset.Platform}
		}
		targets, skipped, err := filterPresetTargetsForHost(rawTargets, false, opts.Host)
		if err != nil {
			return nil, err
		}
		allSkipped = append(allSkipped, skipped...)
		if len(targets) == 0 {
			continue
		}
		exp := ExperimentalPlatforms(targets)
		if opts.Strict && len(exp) > 0 {
			return nil, &ExperimentalTargetsError{Platforms: exp}
		}
		pb, err := buildSinglePresetStep(absDir, opts, settings, nsgo, preset, targets, false, pruned)
		if err != nil {
			return nil, err
		}
		builds = append(builds, pb)
		for _, t := range targets {
			if !slices.Contains(allTargets, t) {
				allTargets = append(allTargets, t)
			}
		}
		allDeliveries = append(allDeliveries, pb.Deliveries...)
	}
	if len(builds) == 0 {
		parts := make([]string, len(allSkipped))
		for i, s := range allSkipped {
			parts[i] = fmt.Sprintf("%s (%s)", s.Target, s.Reason)
		}
		return nil, fmt.Errorf("%w: skipped %s", ErrNoBuildableTargets, strings.Join(parts, ", "))
	}
	cmdLines := make([]string, len(builds))
	for i, b := range builds {
		cmdLines[i] = b.CommandLine
	}
	first := builds[0]
	p := &Plan{
		Dir:              absDir,
		AppName:          nsgo.Name,
		AppVersion:       appVersion,
		Targets:          allTargets,
		Skipped:          allSkipped,
		Unsigned:         collectUnsignedTargets(allTargets, opts, nsgo),
		Experimental:     ExperimentalPlatforms(allTargets),
		Env:              slices.Clone(first.Env),
		Args:             slices.Clone(first.Args),
		CommandLine:      strings.Join(cmdLines, "\n"),
		OutputDir:        first.OutputDir,
		AssetsConfigured: settings.Assets != nil,
		PrunedAssets:     slices.Clone(pruned),
		Deliveries:       allDeliveries,
		Builds:           builds,
	}
	if len(builds) == 1 {
		p.Preset = first.PresetName
		p.Features = slices.Clone(first.Features)
		p.Tags = slices.Clone(first.Tags)
		p.Include = slices.Clone(first.Include)
		p.Exclude = slices.Clone(first.Exclude)
		p.ExcludedAssets = slices.Clone(first.ExcludedAssets)
	}
	if err := populatePlanCredits(p, absDir, first.OutputDir, settings); err != nil {
		return nil, err
	}
	return p, nil
}

func planDeliveries(absDir string, targets []string, settings Settings, pruned []string) ([]DeliveryPlan, error) {
	return planDeliveriesForPresets(absDir, targets, settings, settings.Presets, pruned)
}

func planDeliveriesForPresets(absDir string, targets []string, settings Settings, presets []project.Preset, pruned []string) ([]DeliveryPlan, error) {
	if len(presets) == 0 {
		return nil, nil
	}
	var matched []struct {
		preset project.Preset
		target string
	}
	for _, t := range targets {
		plat := PlatformOf(t)
		for _, preset := range presets {
			if preset.Delivery == nil || preset.Platform != plat {
				continue
			}
			if len(preset.Targets) > 0 && !slices.Contains(preset.Targets, t) && t != preset.Platform {
				continue
			}
			matched = append(matched, struct {
				preset project.Preset
				target string
			}{preset: preset, target: t})
			break
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}

	groups, loose, err := toolingassets.MeasureDir(filepath.Join(absDir, "resources"))
	if err != nil {
		return nil, fmt.Errorf("asset delivery: %w", err)
	}
	remoteBase := ""
	if settings.Assets != nil && settings.Assets.Remote != nil {
		remoteBase = settings.Assets.Remote.Base
	}
	out := make([]DeliveryPlan, 0, len(matched))
	for _, m := range matched {
		fg, fl := toolingassets.FilterResources(groups, loose, m.preset, pruned)
		rep, err := toolingassets.LayoutWithOptions(toolingassets.LayoutOptions{
			Platform:   m.target,
			Delivery:   m.preset.Delivery,
			Groups:     fg,
			MainExtras: fl,
		})
		if err == nil && toolingassets.NSGoLaysOutSubpackages(m.target) {
			// Refuse at plan time what nsgo build would refuse once it reads the subpackages from nsgo.yaml.
			_, err = toolingassets.MiniGameSubpackages(rep)
		}
		if err != nil {
			label := m.target
			if m.preset.Name != "" {
				label = m.preset.Name + "/" + m.target
			}
			return nil, fmt.Errorf("asset delivery (%s): %w", label, err)
		}
		out = append(out, DeliveryPlan{
			PresetName: m.preset.Name,
			Platform:   m.preset.Platform,
			Target:     m.target,
			Delivery:   m.preset.Delivery.Clone(),
			RemoteBase: remoteBase,
			Report:     rep,
		})
	}
	return out, nil
}

// ApplyDeliveries lays out built target directories according to p.Deliveries,
// writes platform subpackage declarations and remote manifests, and enforces
// each preset's package caps against the resulting on-disk packages.
func ApplyDeliveries(p *Plan) ([]DeliveryPlan, error) {
	if p == nil || len(p.Deliveries) == 0 {
		return nil, nil
	}
	if len(p.Builds) > 1 {
		var all []DeliveryPlan
		for _, b := range p.Builds {
			if len(b.Deliveries) == 0 {
				continue
			}
			sub := &Plan{
				Dir:        p.Dir,
				AppName:    p.AppName,
				AppVersion: p.AppVersion,
				OutputDir:  b.OutputDir,
				Deliveries: b.Deliveries,
			}
			res, err := applyDeliveriesSingle(sub)
			if err != nil {
				return nil, err
			}
			all = append(all, res...)
		}
		return all, nil
	}
	return applyDeliveriesSingle(p)
}

func applyDeliveriesSingle(p *Plan) ([]DeliveryPlan, error) {
	out := make([]DeliveryPlan, 0, len(p.Deliveries))
	for _, planned := range p.Deliveries {
		// A preset that names only its platform, such as minigame, builds every target of it, each in a package of its own.
		concrete := []DeliveryPlan{planned}
		if _, _, hasArch := strings.Cut(planned.Target, "_"); !hasArch && toolingassets.SupportsSubpackages(planned.Target) {
			concrete = nil
			for _, t := range project.TargetsOf(planned.Target) {
				dp := planned
				dp.Target = t
				concrete = append(concrete, dp)
			}
		}
		for _, dp := range concrete {
			applied, err := applyDelivery(p, dp)
			if err != nil {
				return nil, err
			}
			out = append(out, applied)
		}
	}
	return out, nil
}

// applyDelivery lays out the package nsgo build wrote for dp.Target and its copy under releases/, returning dp with the measured report, or dp as planned when the target was not built.
func applyDelivery(p *Plan, dp DeliveryPlan) (DeliveryPlan, error) {
	label := dp.Target
	if dp.PresetName != "" {
		label = dp.PresetName + "/" + dp.Target
	}
	pkgDir := sizecheck.PackageDir(p.OutputDir, p.AppName, p.AppVersion, dp.Target)
	st, err := os.Stat(pkgDir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !st.IsDir()) {
		return dp, nil
	}
	if err != nil {
		return dp, err
	}
	remoteDir := ""
	if len(dp.Report.Remote) > 0 {
		remoteDir = filepath.Join(p.OutputDir, "remote", dp.Target)
	}
	measured, err := toolingassets.ApplyLayout(pkgDir, dp.Target, dp.Delivery, dp.Report, remoteDir, dp.RemoteBase)
	if err != nil {
		return dp, fmt.Errorf("asset delivery (%s): %w", label, err)
	}
	// nsgo build copies a mini program's or mini game's package to releases/ before this runs, and that copy is what nsgo publish miniprogram uploads, so it gets the same layout; the remote files were already written from the package above.
	if releaseDir := ReleaseTreeDir(p.OutputDir, dp.Target); releaseDir != "" {
		if st, err := os.Stat(releaseDir); err == nil && st.IsDir() {
			if _, err := toolingassets.ApplyLayout(releaseDir, dp.Target, dp.Delivery, dp.Report, "", dp.RemoteBase); err != nil {
				return dp, fmt.Errorf("asset delivery (%s, %s): %w", label, releaseDir, err)
			}
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return dp, err
		}
	}
	dp.Report = measured
	return dp, nil
}

// ReleaseTreeDir is the directory nsgo build copies a mini program's or mini game's package to under outDir, releases/miniprogram/<platform> or releases/minigame/<platform>, which nsgo publish miniprogram uploads; "" for every other target.
func ReleaseTreeDir(outDir, target string) string {
	kind, platform, ok := strings.Cut(target, "_")
	if !ok || platform == "" || (kind != "miniprogram" && kind != "minigame") {
		return ""
	}
	return filepath.Join(outDir, "releases", kind, platform)
}

// WriteDryRun writes the exact dry-run lines printed by `game release -dry-run` for p.
func WriteDryRun(w io.Writer, p *Plan) {
	if p.ResourcesCreditsPath != "" {
		fmt.Fprintf(w, "# writes the asset credits of %d assets to %s\n", len(p.Credits), p.ResourcesCreditsPath)
	}
	if len(p.Builds) > 1 {
		for _, b := range p.Builds {
			if b.PresetName != "" {
				fmt.Fprintf(w, "# preset %s (%s)\n", b.PresetName, b.Platform)
			}
			fmt.Fprintln(w, b.CommandLine)
			if len(b.PrunedAssets) > 0 {
				fmt.Fprintf(w, "# prunes %d unreferenced assets\n", len(b.PrunedAssets))
			}
			if len(b.ExcludedAssets) > 0 {
				fmt.Fprintf(w, "# excludes %d assets\n", len(b.ExcludedAssets))
			}
			for _, dp := range b.Deliveries {
				fmt.Fprintf(w, "# delivery %s: main %d B, %d subpackages, %d remote files (total packaged %d B)\n",
					dp.Target, dp.Report.Main.Bytes, len(dp.Report.Subpackages), len(dp.Report.Remote), dp.Report.TotalBytes)
			}
			if b.CreditsPath != "" {
				fmt.Fprintf(w, "# then writes the credits of %d assets to %s\n", len(p.Credits), b.CreditsPath)
			}
			if p.GeneratedContentPath != "" {
				fmt.Fprintf(w, "# then writes the generated-content summary of %d assets to %s\n", len(p.GeneratedAssets), filepath.Join(b.OutputDir, credits.GeneratedContentFileName))
			}
		}
		return
	}
	fmt.Fprintln(w, p.CommandLine)
	if len(p.PrunedAssets) > 0 {
		fmt.Fprintf(w, "# prunes %d unreferenced assets\n", len(p.PrunedAssets))
	}
	if len(p.ExcludedAssets) > 0 {
		fmt.Fprintf(w, "# excludes %d assets\n", len(p.ExcludedAssets))
	}
	for _, dp := range p.Deliveries {
		fmt.Fprintf(w, "# delivery %s: main %d B, %d subpackages, %d remote files (total packaged %d B)\n",
			dp.Target, dp.Report.Main.Bytes, len(dp.Report.Subpackages), len(dp.Report.Remote), dp.Report.TotalBytes)
	}
	if p.CreditsPath != "" {
		fmt.Fprintf(w, "# then writes the credits of %d assets to %s\n", len(p.Credits), p.CreditsPath)
	}
	if p.GeneratedContentPath != "" {
		fmt.Fprintf(w, "# then writes the generated-content summary of %d assets to %s\n", len(p.GeneratedAssets), p.GeneratedContentPath)
	}
}
