package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/credits"
)

// releaseCommand builds a game's release packages for every platform in one run of nsgo build.
var releaseCommand = &command{
	name:    "release",
	args:    "[dir]",
	summary: "Build the game's release packages for macOS, Windows, Linux, web, iOS and Android, or game.yaml's export presets, in one run of nsgo build, with a credits file of its assets' licenses",
	define:  defineRelease,
	complete: map[string]completion{
		"output":        filePaths,
		"keystore":      filePaths,
		"release-notes": filePaths,
		"channel":       oneOf(releaseplan.Channels...),
		"":              filePaths,
	},
}

// releasePlatforms are what game release builds when neither -target nor game.yaml's export presets say otherwise, as nsgo build -target names them: macos, windows, linux and android expand to their architectures, and ios and web are one target each.
var releasePlatforms = releaseplan.DefaultPlatforms

// steamPlatforms are what game release builds by default for the steam channel, whose depots nsgo build makes only of desktop targets.
var steamPlatforms = releaseplan.SteamPlatforms

// gameFileName is the project file at a game's root whose export section game release reads.
const gameFileName = "game.yaml"

// gameFileVersion is the game.yaml schema version game release reads.
const gameFileVersion = project.CurrentVersion

// exportPlatforms are the platforms a game.yaml export preset may name, each a name nsgo build -target accepts.
var exportPlatforms = []string{"macos", "windows", "linux", "ios", "tvos", "watchos", "android", "harmonyos", "web", "miniprogram", "minigame"}

// exportTargets are the NSGo v0.3.0 build targets a preset may list, from the unexported targets list in its cmd/nsgo/build.go, since NSGo exports none; each belongs to the platform before its first underscore (nsgo-dev/nsgo#2259).
var exportTargets = []string{
	"macos_arm64", "macos_x64", "macos_universal",
	"windows_arm64", "windows_x64",
	"linux_arm64", "linux_x64",
	"ios", "ios_simulator",
	"tvos", "tvos_simulator",
	"watchos", "watchos_simulator",
	"android_arm64", "android_x64",
	"harmonyos",
	"web",
	"miniprogram_wechat", "miniprogram_qq", "miniprogram_alipay", "miniprogram_douyin",
	"minigame_wechat", "minigame_douyin",
}

// runNSGo runs the go command with args and env overrides, writing its output to stdout and stderr; tests replace it.
var runNSGo = func(args, env []string, stdout, stderr io.Writer) error {
	cmd := gotoolchain.Command(args...)
	cmd.Env = releaseplan.ApplyEnv(cmd.Env, env)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

// verifyRelease checks built desktop release binaries for the release build tag and absence of debug symbols; tests replace it when runNSGo is mocked.
var verifyRelease = releaseplan.VerifyDesktopRelease

// releaseHost probes the running machine's ability to build host-restricted Apple targets; tests replace it to simulate other hosts.
var releaseHost = releaseplan.CurrentHost

// releaseSettings are the parts of game.yaml that game release reads: the build output directory, the build targets of the export presets and the assets section, whose assets the credits file lists.
type releaseSettings = releaseplan.Settings

// gameFileKeys are game.yaml's top-level fields, taken from the yaml tags of package project's File (#488) so that the two cannot drift apart, and so that a misspelt section such as exprot is refused rather than ignored.
var gameFileKeys = projectFileKeys()

// gameFileKeysVersion1 are a version 1 game.yaml's top-level fields: version 2's with editor, which version 2 replaced with plugins, in its place.
var gameFileKeysVersion1 = func() []string {
	keys := slices.Clone(gameFileKeys)
	if i := slices.Index(keys, "plugins"); i >= 0 {
		keys[i] = "editor"
	}
	return keys
}()

// projectFileKeys returns the yaml field names of project.File in declaration order.
func projectFileKeys() []string {
	t := reflect.TypeFor[project.File]()
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		keys = append(keys, name)
	}
	return keys
}

// gameFileHead is game.yaml's version and export section, decoded on their own so the rest of the file, whose schema is package project's (#488), is left to it.
type gameFileHead struct {
	Version yaml.Node `yaml:"version"`
	Export  yaml.Node `yaml:"export"`
	Assets  yaml.Node `yaml:"assets"`
}

// exportSection is game.yaml's export section, decoded once knownFields has refused unknown fields.
type exportSection struct {
	Output         string           `yaml:"output"`
	Budgets        *project.Budgets `yaml:"budgets"`
	AllowResources []string         `yaml:"allowResources"`
	Credits        string           `yaml:"credits"`
	Presets        []exportPreset   `yaml:"presets"`
}

// exportPreset is one export preset: a platform, the NSGo targets of it to build, and optional asset delivery settings.
type exportPreset struct {
	Name     string                 `yaml:"name"`
	Platform string                 `yaml:"platform"`
	Targets  []string               `yaml:"targets"`
	Features []string               `yaml:"features"`
	Tags     []string               `yaml:"tags"`
	Include  []string               `yaml:"include"`
	Exclude  []string               `yaml:"exclude"`
	Delivery *project.AssetDelivery `yaml:"delivery"`
}

// noCreditsNote is what game release prints when game.yaml has no assets section, and so no credits file is written.
const noCreditsNote = releaseplan.NoCreditsNote

// parseReleaseSettings reads the version and export section of a game.yaml, refusing unknown top-level fields, a version other than the integer 1, unknown fields in export, an empty preset list, platforms and targets nsgo build does not know, a target of another platform, duplicates and an output outside the project. When the file has an assets section, which game release reads for the credits file, the whole file is parsed and validated by package project, as game assets parses it.
func parseReleaseSettings(data []byte) (releaseSettings, error) {
	settings, hasAssets, err := parseExportSettings(data)
	if err != nil {
		return releaseSettings{}, err
	}
	if hasAssets {
		f, err := project.Parse(data)
		if err != nil {
			return releaseSettings{}, err
		}
		settings.Assets = f.Assets
	}
	return settings, nil
}

// parseExportSettings reads the version and export section of a game.yaml for parseReleaseSettings, and reports whether the file has an assets section.
func parseExportSettings(data []byte) (releaseSettings, bool, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return releaseSettings{}, false, errors.New("empty file")
		}
		return releaseSettings{}, false, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return releaseSettings{}, false, errors.New("unexpected trailing YAML document")
		}
		return releaseSettings{}, false, err
	}
	root := resolveAlias(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return releaseSettings{}, false, fmt.Errorf("line %d: the file must be a mapping of fields", root.Line)
	}
	keys := gameFileKeys
	if v := field(root, "version"); v != nil && v.Kind == yaml.ScalarNode && v.Tag == "!!int" && v.Value == "1" {
		keys = gameFileKeysVersion1
	}
	if err := knownFields(root, "game.yaml", keys...); err != nil {
		return releaseSettings{}, false, err
	}
	var head gameFileHead
	if err := root.Decode(&head); err != nil {
		return releaseSettings{}, false, err
	}
	assets := resolveAlias(&head.Assets)
	hasAssets := assets.Kind != 0 && assets.Tag != "!!null"
	version := resolveAlias(&head.Version)
	if version.Kind == 0 {
		return releaseSettings{}, false, errors.New("version is required")
	}
	// The tag is checked before decoding, since yaml.v3 would truncate a float such as 1.9 to the int 1.
	var v int
	if version.Kind != yaml.ScalarNode || version.Tag != "!!int" || version.Decode(&v) != nil {
		return releaseSettings{}, false, fmt.Errorf("line %d: version %q must be the integer %d", version.Line, version.Value, gameFileVersion)
	}
	// Version 1 is still read, as package project upgrades it in memory; game migrate rewrites it as version 2.
	if v != 1 && v != gameFileVersion {
		return releaseSettings{}, false, fmt.Errorf("unsupported version %d (want %d)", v, gameFileVersion)
	}
	if head.Export.Kind == 0 || head.Export.Tag == "!!null" {
		return releaseSettings{}, hasAssets, nil
	}
	// Node.Decode cannot refuse unknown fields, so the section's keys are checked first, keeping the file's line numbers in the errors.
	if err := knownFields(&head.Export, "export", "output", "budgets", "allowResources", "credits", "presets"); err != nil {
		return releaseSettings{}, false, err
	}
	if budgets := field(&head.Export, "budgets"); budgets != nil && budgets.Tag != "!!null" {
		budgets = resolveAlias(budgets)
		if budgets.Kind != yaml.MappingNode {
			return releaseSettings{}, false, fmt.Errorf("line %d: export budgets must be a mapping of fields", budgets.Line)
		}
		if err := knownFields(budgets, "export budgets", "qualityProfile", "downloadSizeMB", "frameTimeP95Ms"); err != nil {
			return releaseSettings{}, false, err
		}
	}
	if presets := field(&head.Export, "presets"); presets != nil && presets.Kind == yaml.SequenceNode {
		if len(presets.Content) == 0 {
			return releaseSettings{}, false, fmt.Errorf("line %d: export presets must name at least one platform; leave presets out to build the default platforms", presets.Line)
		}
		for _, p := range presets.Content {
			if err := knownFields(p, "export preset", "name", "platform", "targets", "features", "tags", "include", "exclude", "delivery"); err != nil {
				return releaseSettings{}, false, err
			}
			if delivery := field(p, "delivery"); delivery != nil && delivery.Tag != "!!null" {
				delivery = resolveAlias(delivery)
				if delivery.Kind != yaml.MappingNode {
					return releaseSettings{}, false, fmt.Errorf("line %d: export preset delivery must be a mapping of fields", delivery.Line)
				}
				if err := knownFields(delivery, "export preset delivery", "main", "subpackages", "remote", "caps"); err != nil {
					return releaseSettings{}, false, err
				}
			}
		}
	}
	var export exportSection
	if err := head.Export.Decode(&export); err != nil {
		return releaseSettings{}, false, fmt.Errorf("export: %w", err)
	}
	// A colon is refused as well as fs.ValidPath's rejects, since C:/builds is a valid slash path that Windows reads as a drive outside the project.
	if o := export.Output; o != "" && (o == "." || !fs.ValidPath(o) || strings.ContainsAny(o, `\:`)) {
		return releaseSettings{}, false, fmt.Errorf("export output %q must be a slash-separated directory inside the project", o)
	}
	if b := export.Budgets; b != nil {
		if b.QualityProfile != "" && strings.IndexFunc(b.QualityProfile, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			return releaseSettings{}, false, fmt.Errorf("export budgets qualityProfile %q must have no spaces or control characters", b.QualityProfile)
		}
		if math.IsNaN(b.DownloadSizeMB) || math.IsInf(b.DownloadSizeMB, 0) || b.DownloadSizeMB < 0 {
			return releaseSettings{}, false, fmt.Errorf("export budgets downloadSizeMB %v must be finite and >= 0", b.DownloadSizeMB)
		}
		if math.IsNaN(b.FrameTimeP95Ms) || math.IsInf(b.FrameTimeP95Ms, 0) || b.FrameTimeP95Ms < 0 {
			return releaseSettings{}, false, fmt.Errorf("export budgets frameTimeP95Ms %v must be finite and >= 0", b.FrameTimeP95Ms)
		}
	}
	for i, p := range export.AllowResources {
		if p == "" || filepath.IsAbs(p) || filepath.ToSlash(filepath.Clean(p)) != filepath.ToSlash(p) || p == "resources" || !strings.HasPrefix(filepath.ToSlash(p), "resources/") {
			return releaseSettings{}, false, fmt.Errorf("export allowResources[%d] path %q must be a clean path under resources/", i, p)
		}
	}
	switch export.Credits {
	case "", project.ExportCreditsResources, project.ExportCreditsBeside:
	default:
		return releaseSettings{}, false, fmt.Errorf("export credits %q must be %q or %q", export.Credits, project.ExportCreditsResources, project.ExportCreditsBeside)
	}
	settings := releaseSettings{Output: export.Output, AllowResources: slices.Clone(export.AllowResources), CreditsMode: export.Credits}
	platformCount := make(map[string]int, len(export.Presets))
	for _, p := range export.Presets {
		platformCount[p.Platform]++
	}
	seenNames := make(map[string]int, len(export.Presets))
	seenEffective := make(map[string]int, len(export.Presets))
	for i, p := range export.Presets {
		if !slices.Contains(exportPlatforms, p.Platform) {
			return releaseSettings{}, false, fmt.Errorf("export platform %q must be one of %s", p.Platform, strings.Join(exportPlatforms, ", "))
		}
		if platformCount[p.Platform] > 1 && p.Name == "" {
			return releaseSettings{}, false, fmt.Errorf("duplicate export preset for platform %q without a name", p.Platform)
		}
		if p.Name != "" {
			if p.Name == "." || p.Name == ".." || strings.IndexFunc(p.Name, func(r rune) bool {
				return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' || r == ':'
			}) >= 0 {
				return releaseSettings{}, false, fmt.Errorf("export preset name %q must not contain spaces, path separators, or control characters", p.Name)
			}
			if prior, dup := seenNames[p.Name]; dup {
				return releaseSettings{}, false, fmt.Errorf("export preset name %q is also used by export.presets[%d]", p.Name, prior)
			}
			seenNames[p.Name] = i
		}
		eff := p.Name
		if eff == "" {
			eff = p.Platform
		}
		if prior, dup := seenEffective[eff]; dup {
			return releaseSettings{}, false, fmt.Errorf("export preset %q collides with export.presets[%d]", eff, prior)
		}
		seenEffective[eff] = i
		if err := validateReleaseWords("feature", p.Features, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || r == ',' || r == '\'' || r == '"' || r == '/' || r == '\\' || r == ':'
		}); err != nil {
			return releaseSettings{}, false, err
		}
		if err := validateReleaseWords("build tag", p.Tags, func(r rune) bool {
			return r > 0x7f || !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.')
		}); err != nil {
			return releaseSettings{}, false, err
		}
		for _, list := range []struct {
			kind     string
			patterns []string
		}{{"include", p.Include}, {"exclude", p.Exclude}} {
			for _, pat := range list.patterns {
				if !project.ValidateAssetPattern(pat) {
					return releaseSettings{}, false, fmt.Errorf("export preset %s pattern %q must be a valid slash-separated pattern inside the project", list.kind, pat)
				}
			}
		}
		if err := p.Delivery.Validate(); err != nil {
			return releaseSettings{}, false, err
		}
		settings.Presets = append(settings.Presets, project.Preset{
			Name:     p.Name,
			Platform: p.Platform,
			Targets:  slices.Clone(p.Targets),
			Features: slices.Clone(p.Features),
			Tags:     slices.Clone(p.Tags),
			Include:  slices.Clone(p.Include),
			Exclude:  slices.Clone(p.Exclude),
			Delivery: p.Delivery.Clone(),
		})
		if len(p.Targets) == 0 {
			if !slices.Contains(settings.Targets, p.Platform) {
				settings.Targets = append(settings.Targets, p.Platform)
			}
			continue
		}
		seenTargets := make(map[string]bool, len(p.Targets))
		for _, t := range p.Targets {
			if !slices.Contains(exportTargets, t) || platformOf(t) != p.Platform {
				return releaseSettings{}, false, fmt.Errorf("export platform %q target %q must be one of %s", p.Platform, t, strings.Join(targetsOf(p.Platform), ", "))
			}
			if seenTargets[t] {
				return releaseSettings{}, false, fmt.Errorf("export platform %q lists target %q twice", p.Platform, t)
			}
			seenTargets[t] = true
			if !slices.Contains(settings.Targets, t) {
				settings.Targets = append(settings.Targets, t)
			}
		}
	}
	return settings, hasAssets, nil
}

func validateReleaseWords(what string, words []string, bad func(rune) bool) error {
	seen := make(map[string]bool, len(words))
	for _, w := range words {
		if w == "" || strings.IndexFunc(w, bad) >= 0 {
			return fmt.Errorf("export preset %s %q is empty or has invalid characters", what, w)
		}
		if seen[w] {
			return fmt.Errorf("export preset lists %s %q twice", what, w)
		}
		seen[w] = true
	}
	return nil
}

// resolveAlias returns the node an alias node points to, or n itself.
func resolveAlias(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// knownFields refuses a key of the mapping n that is not one of names; a node of another kind is left for Decode to refuse.
func knownFields(n *yaml.Node, where string, names ...string) error {
	n = resolveAlias(n)
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := resolveAlias(n.Content[i]); !slices.Contains(names, k.Value) {
			return fmt.Errorf("line %d: unknown field %q in %s", k.Line, k.Value, where)
		}
	}
	return nil
}

// field returns the value of key in the mapping n, or nil.
func field(n *yaml.Node, key string) *yaml.Node {
	n = resolveAlias(n)
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if resolveAlias(n.Content[i]).Value == key {
			return resolveAlias(n.Content[i+1])
		}
	}
	return nil
}

// platformOf is the platform an NSGo build target belongs to.
func platformOf(target string) string {
	return releaseplan.PlatformOf(target)
}

// targetsOf returns the build targets a preset for platform may list.
func targetsOf(platform string) []string {
	var out []string
	for _, t := range exportTargets {
		if platformOf(t) == platform {
			out = append(out, t)
		}
	}
	return out
}

// readReleaseSettings reads dir's game.yaml, or returns no settings when it has none.
func readReleaseSettings(dir string) (releaseSettings, error) {
	path := filepath.Join(dir, gameFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return releaseSettings{}, nil
	}
	if err != nil {
		return releaseSettings{}, err
	}
	settings, err := parseReleaseSettings(data)
	if err != nil {
		return releaseSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	return settings, nil
}

// nsgoSettings are the parts of nsgo.yaml that game release reads.
type nsgoSettings = releaseplan.NSGoSettings

// releaseOptions are game release's flags.
type releaseOptions = releaseplan.Options

// releaseArgs delegates to releaseplan.Args, translating ErrInvalidTarget into a usage error for CLI exit code 2.
func releaseArgs(dir string, opts releaseOptions, settings releaseSettings, nsgo nsgoSettings) ([]string, error) {
	args, err := releaseplan.Args(dir, opts, settings, nsgo)
	if errors.Is(err, releaseplan.ErrInvalidTarget) {
		return nil, usagef("-target %q names an empty target", opts.Targets)
	}
	return args, err
}

// shellQuote writes args as one line a POSIX shell reads back as the same arguments.
func shellQuote(args []string) string {
	return releaseplan.ShellQuote(args)
}

func defineRelease(a *app, fs *flag.FlagSet) func() error {
	var opts releaseOptions
	fs.StringVar(&opts.Preset, "preset", "", "build only the named export `preset` from game.yaml")
	fs.StringVar(&opts.Targets, "target", "", "comma-separated nsgo build `targets` (default: game.yaml's export presets, else "+strings.Join(releasePlatforms, ",")+", or "+strings.Join(steamPlatforms, ",")+" for the steam channel)")
	fs.StringVar(&opts.Output, "output", "", "the output `directory` (default: game.yaml's export.output, else nsgo.yaml's build.output)")
	fs.StringVar(&opts.Channel, "channel", "", "the `channel` the packages are handed out through: direct, store, steam or none (default: nsgo.yaml's updates.channel)")
	fs.StringVar(&opts.Version, "version", "", "the app `version` (default: nsgo.yaml's version)")
	fs.IntVar(&opts.BuildNumber, "build-number", 0, "the build `number`, CFBundleVersion and Android versionCode (default: nsgo.yaml's build_number)")
	fs.StringVar(&opts.Sign, "sign", "", "the macOS and iOS codesign `identity` (default: nsgo.yaml's sign.identity)")
	fs.StringVar(&opts.Keystore, "keystore", "", "the Android `keystore`, PKCS#12 or JKS; NSGO_KEYSTORE_PASSWORD and NSGO_KEY_PASSWORD give its passwords (default: nsgo.yaml's sign.keystore)")
	fs.StringVar(&opts.KeyAlias, "key-alias", "", "the `alias` of the Android keystore key (default: nsgo.yaml's sign.key_alias, else its only key)")
	fs.StringVar(&opts.Notes, "release-notes", "", "a Markdown `file` of the release's notes for the update prompts")
	fs.IntVar(&opts.Jobs, "jobs", 0, "how many targets build at once (default: nsgo's)")
	fs.BoolVar(&opts.Strict, "strict", false, "fail with an error instead of warning when building an experimental target platform")
	fs.BoolVar(&opts.PruneUnused, "prune-unused", false, "exclude unreferenced assets (as game check -unused reports) from release manifests, delivery layouts, and packaged resources/")
	var keep assetPatternsFlag
	fs.Var(&keep, "keep", "glob `pattern` (supporting ** and path.Match wildcards) of unreferenced asset paths to keep when -prune-unused is set; repeat or comma-separate for multiple")
	dryRun := fs.Bool("dry-run", false, "print the nsgo build command instead of running it, and run the plugin build hooks as a dry run")

	return func() error {
		if fs.NArg() > 1 {
			return usagef("takes one directory, not %q as well", fs.Args()[1:])
		}
		if opts.Jobs < 0 {
			return usagef("-jobs %d must not be negative", opts.Jobs)
		}
		if opts.BuildNumber < 0 {
			return usagef("-build-number %d must not be negative", opts.BuildNumber)
		}
		if len(keep) > 0 && !opts.PruneUnused {
			return usagef("-keep requires -prune-unused")
		}
		opts.Keep = slices.Clone(keep)
		dir := "."
		if fs.NArg() == 1 {
			dir = fs.Arg(0)
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		settings, err := readReleaseSettings(dir)
		if err != nil {
			return err
		}
		resourceProject := &project.File{Export: &project.Export{AllowResources: slices.Clone(settings.AllowResources)}}
		for _, item := range releaseplan.CheckResources(dir, resourceProject) {
			if item.Status == releaseplan.ReadinessWarn {
				fmt.Fprintf(a.stderr, "warning: %s: %s\n", item.Label, item.Detail)
			} else if item.Status == releaseplan.ReadinessFail {
				return fmt.Errorf("release resources: %s: %s", item.Label, item.Detail)
			}
		}
		opts.Host = releaseHost()
		plan, err := releaseplan.Build(dir, opts, settings)
		if errors.Is(err, releaseplan.ErrInvalidTarget) {
			return usagef("-target %q names an empty target", opts.Targets)
		}
		if errors.Is(err, releaseplan.ErrInvalidKeepPattern) {
			return usagef("%v", err)
		}
		if err != nil {
			return err
		}
		for _, item := range releaseplan.CheckStoreReadinessForPlan(dir, nil, plan) {
			if item.Status == releaseplan.ReadinessWarn {
				fmt.Fprintf(a.stderr, "warning: %s: %s\n", item.Label, item.Detail)
			}
		}
		for _, skip := range plan.Skipped {
			fmt.Fprintln(a.stderr, releaseplan.FormatSkippedTarget(skip))
		}
		for _, u := range plan.Unsigned {
			fmt.Fprintln(a.stderr, releaseplan.FormatUnsignedNote(u))
		}
		for _, exp := range plan.Experimental {
			fmt.Fprintln(a.stderr, releaseplan.FormatExperimentalWarning(exp))
		}
		if !plan.AssetsConfigured {
			// Without an assets section the command knows of no asset, so it says so rather than leave the credits out silently.
			fmt.Fprintln(a.stderr, noCreditsNote)
		}
		builds := plan.Builds
		if len(builds) == 0 {
			builds = []releaseplan.PresetBuild{{
				Targets:     plan.Targets,
				Env:         plan.Env,
				Args:        plan.Args,
				OutputDir:   plan.OutputDir,
				CreditsPath: plan.CreditsPath,
				Deliveries:  plan.Deliveries,
			}}
		}
		channel := strings.TrimSpace(opts.Channel)
		if channel == "" {
			if nsgo, err := releaseplan.ReadNSGoSettings(dir); err == nil {
				channel = strings.TrimSpace(nsgo.Channel)
			}
		}
		hooks, err := newReleaseHooks(a, dir, channel, *dryRun)
		if err != nil {
			return err
		}
		if *dryRun {
			// A dry run still runs the hooks, with BuildInfo.DryRun set, so they are listed and can check what they would do.
			for _, pb := range builds {
				if err := hooks.runPhase(editor.BuildHookBefore, pb); err != nil {
					return err
				}
			}
			releaseplan.WriteDryRun(a.stdout, plan)
			for _, pb := range builds {
				if err := hooks.runPhase(editor.BuildHookAfter, pb); err != nil {
					return err
				}
			}
			return nil
		}
		if err := partitionProjectScenes(dir, a.stdout); err != nil {
			return fmt.Errorf("partition scenes: %w", err)
		}
		if plan.ResourcesCreditsPath != "" {
			name, err := credits.WriteResourcesYAML(plan.Dir, plan.AppName, plan.AppVersion, plan.Credits)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "wrote the asset credits of %d assets to %s\n", len(plan.Credits), name)
		}
		for _, pb := range builds {
			if err := hooks.runPhase(editor.BuildHookBefore, pb); err != nil {
				return err
			}
			cleanup, err := releaseplan.PreparePresetBuild(dir, settings.Assets, pb)
			if err != nil {
				return err
			}
			runErr := runNSGo(pb.Args, pb.Env, a.stdout, a.stderr)
			cleanupErr := cleanup()
			if runErr != nil {
				return fmt.Errorf("nsgo build: %w", runErr)
			}
			if cleanupErr != nil {
				return fmt.Errorf("cleanup preset build: %w", cleanupErr)
			}
		}
		if err := verifyRelease(plan); err != nil {
			return fmt.Errorf("verify release: %w", err)
		}
		if _, err := releaseplan.ApplyDeliveries(plan); err != nil {
			return err
		}
		writtenCredits := make(map[string]bool)
		for _, pb := range builds {
			if pb.CreditsPath == "" || writtenCredits[pb.OutputDir] {
				continue
			}
			writtenCredits[pb.OutputDir] = true
			name, err := credits.Write(pb.OutputDir, plan.Credits)
			if err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "wrote the credits of %d assets to %s\n", len(plan.Credits), name)
		}
		if plan.GeneratedContentPath != "" {
			// Every preset's output ships its own disclosure, as it ships its own CREDITS.md.
			writtenSummary := make(map[string]bool)
			for _, pb := range builds {
				if writtenSummary[pb.OutputDir] {
					continue
				}
				writtenSummary[pb.OutputDir] = true
				name, err := credits.WriteGeneratedContent(pb.OutputDir, plan.GeneratedAssets)
				if err != nil {
					return err
				}
				fmt.Fprintf(a.stdout, "wrote the generated-content summary of %d assets to %s\n", len(plan.GeneratedAssets), name)
			}
		}
		for _, pb := range builds {
			if err := hooks.runPhase(editor.BuildHookAfter, pb); err != nil {
				return err
			}
		}
		return nil
	}
}
