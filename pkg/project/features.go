package project

import (
	"io/fs"
	"path"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// buildFeatures is an optional comma-separated list of preset feature tags injected at link time by game release via -ldflags "-X github.com/nsgo-dev/nsgo-game/pkg/project.buildFeatures=...".
var buildFeatures string

var (
	featuresMu         sync.RWMutex
	registeredFeatures []string
)

// SetFeatures replaces the runtime-registered custom preset feature tags reported by Features and HasFeature.
// Generated build-feature packages (such as internal/buildfeatures written by game release) and tests call SetFeatures to register preset features without altering built-in platform or build-mode features.
func SetFeatures(features []string) {
	cleaned := make([]string, 0, len(features))
	for _, feat := range features {
		feat = strings.TrimSpace(feat)
		if feat != "" && !slices.Contains(cleaned, feat) {
			cleaned = append(cleaned, feat)
		}
	}
	featuresMu.Lock()
	registeredFeatures = cleaned
	featuresMu.Unlock()
}

// Features returns the active feature tags for the running build in deterministic order:
// built-in platform category ("desktop", "mobile", or "web"), platform name, concrete build target name, build mode ("debug" or "release"), followed by any preset features injected by game release or registered via SetFeatures, without duplicates.
func Features() []string {
	out := runtimePlatformFeatures(goruntime.GOOS, goruntime.GOARCH, buildModeFeature)
	if buildFeatures != "" {
		for _, raw := range strings.Split(buildFeatures, ",") {
			if feat := strings.TrimSpace(raw); feat != "" && !slices.Contains(out, feat) {
				out = append(out, feat)
			}
		}
	}
	featuresMu.RLock()
	for _, feat := range registeredFeatures {
		if !slices.Contains(out, feat) {
			out = append(out, feat)
		}
	}
	featuresMu.RUnlock()
	return out
}

// HasFeature reports whether feature is active in the running build (either a built-in platform/build-mode feature or a preset feature).
func HasFeature(feature string) bool {
	if feature == "" {
		return false
	}
	return slices.Contains(Features(), feature)
}

// PlatformFeatures returns the built-in feature tags for a given export platform, optional concrete NSGo build target, and build mode ("release" when release is true, "debug" otherwise).
func PlatformFeatures(platform, target string, release bool) []string {
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	switch platform {
	case "macos", "windows", "linux":
		add("desktop")
	case "ios", "android", "harmonyos":
		add("mobile")
	case "web":
		add("web")
	}
	add(platform)
	if target != "" {
		add(target)
	}
	if release {
		add("release")
	} else {
		add("debug")
	}
	return out
}

func runtimePlatformFeatures(goos, goarch, mode string) []string {
	platform := runtimePlatform(goos)
	target := runtimeTarget(platform, goarch)
	return PlatformFeatures(platform, target, mode == "release")
}

func runtimeTarget(platform, goarch string) string {
	arch := goarch
	if arch == "amd64" {
		arch = "x64"
	}
	switch platform {
	case "macos", "windows", "linux", "android":
		if arch == "arm64" || arch == "x64" {
			return platform + "_" + arch
		}
	case "web", "ios", "tvos", "watchos", "harmonyos":
		return platform
	}
	return platform
}

// BuiltinFeatures returns every built-in platform, target, category, and build-mode feature name accepted in game.yaml overrides without being declared on a preset.
func BuiltinFeatures() []string {
	out := []string{"desktop", "mobile", "web", "debug", "release", "macos_universal"}
	for _, p := range Platforms {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, t := range nsgoTargets {
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// IsKnownFeature reports whether feature is either a built-in feature or declared in at least one export preset of f.
func IsKnownFeature(f *File, feature string) bool {
	if feature == "" {
		return false
	}
	if slices.Contains(BuiltinFeatures(), feature) {
		return true
	}
	if f != nil && f.Export != nil {
		for _, p := range f.Export.Presets {
			if slices.Contains(p.Features, feature) {
				return true
			}
		}
	}
	return false
}

// EffectiveName returns p.Name when set, or p.Platform for an unnamed single-platform preset.
func (p Preset) EffectiveName() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Platform
}

// EffectiveFeatures returns the full ordered feature list active when building p for target (optional concrete target; empty uses p.Platform) and build mode: built-in platform features followed by p.Features, without duplicates.
func (p Preset) EffectiveFeatures(target string, release bool) []string {
	if target == "" {
		target = p.Platform
	}
	out := PlatformFeatures(p.Platform, target, release)
	for _, feat := range p.Features {
		if feat != "" && !slices.Contains(out, feat) {
			out = append(out, feat)
		}
	}
	return out
}

// PresetByName returns the export preset whose Name equals name, or an unnamed preset whose Platform equals name.
func (f *File) PresetByName(name string) (Preset, bool) {
	if f == nil || f.Export == nil || name == "" {
		return Preset{}, false
	}
	for _, p := range f.Export.Presets {
		if p.Name == name {
			return p, true
		}
	}
	for _, p := range f.Export.Presets {
		if p.Name == "" && p.Platform == name {
			return p, true
		}
	}
	return Preset{}, false
}

// MatchAsset reports whether relPath (a slash-separated path relative to the project root) is included by p's Include and Exclude glob filters.
func (p Preset) MatchAsset(relPath string) bool {
	return MatchAssetFilter(p.Include, p.Exclude, relPath)
}

// MatchAssetFilter reports whether relPath passes the include and exclude glob filters:
// when include is non-empty, relPath must match at least one include pattern; any match in exclude removes relPath.
func MatchAssetFilter(include, exclude []string, relPath string) bool {
	cleaned := path.Clean(strings.TrimPrefix(relPath, "./"))
	if cleaned == "." || cleaned == "" {
		return false
	}
	if len(include) > 0 {
		matched := false
		for _, pat := range include {
			if MatchAssetPattern(pat, cleaned) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, pat := range exclude {
		if MatchAssetPattern(pat, cleaned) {
			return false
		}
	}
	return true
}

// MatchAssetPattern matches a slash-separated project-relative path against pattern, supporting path.Match wildcards (*, ?, [...]) within segments and "**" to match zero or more path segments.
func MatchAssetPattern(pattern, relPath string) bool {
	if pattern == "" || relPath == "" {
		return false
	}
	patSegs := strings.Split(pattern, "/")
	pathSegs := strings.Split(path.Clean(relPath), "/")
	return matchSegments(patSegs, pathSegs)
}

func matchSegments(pat, segs []string) bool {
	// Dynamic programming over (pi, si) avoids exponential blowup on multiple "**" segments.
	m, n := len(pat), len(segs)
	dp := make([]bool, n+1)
	dp[0] = true
	for pi := 0; pi < m; pi++ {
		next := make([]bool, n+1)
		if pat[pi] == "**" {
			// "**" matches 0 or more path segments.
			seen := false
			for si := 0; si <= n; si++ {
				if dp[si] {
					seen = true
				}
				next[si] = seen
			}
		} else {
			for si := 0; si < n; si++ {
				if !dp[si] {
					continue
				}
				if ok, err := path.Match(pat[pi], segs[si]); err == nil && ok {
					next[si+1] = true
				}
			}
		}
		dp = next
	}
	return dp[n]
}

// ValidateAssetPattern reports whether pat is a valid slash-separated project-relative asset filter pattern.
func ValidateAssetPattern(pat string) bool {
	if pat == "" || pat == "." || !fs.ValidPath(pat) || strings.ContainsAny(pat, `\:`) {
		return false
	}
	for _, seg := range strings.Split(pat, "/") {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false
		}
	}
	return true
}

func isBadPresetNameRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' || r == ':'
}

func isBadFeatureRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == ',' || r == '\'' || r == '"' || r == '/' || r == '\\' || r == ':'
}

func isBadBuildTagRune(r rune) bool {
	return r > 0x7f || !isASCIILetter(byte(r)) && (r < '0' || r > '9') && r != '_' && r != '.'
}
