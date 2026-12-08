package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nsgo-dev/game/pkg/project"
	"go.yaml.in/yaml/v3"
)

var (
	reModNSGo = regexp.MustCompile(`(?m)^\s*github\.com/nsgo-dev/nsgo\s+(v\S+)`)
	reModGame = regexp.MustCompile(`(?m)^\s*github\.com/nsgo-dev/game\s+(v\S+)`)
)

// InspectProjectDir inspects a local directory for game.yaml, nsgo.yaml, go.mod,
// and go.work to extract project metadata for the Import Project dialog and workspace.
func InspectProjectDir(dir string) (*ProjectInspection, error) {
	expanded := expandHome(strings.TrimSpace(dir))
	if expanded == "" {
		return nil, fmt.Errorf("launcher: project directory is empty")
	}
	info, err := os.Stat(expanded)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("launcher: %s is not a directory", expanded)
	}
	res := &ProjectInspection{
		Dir:     expanded,
		Name:    filepath.Base(expanded),
		Version: "0.1.0",
	}

	if data, err := os.ReadFile(filepath.Join(expanded, project.FileName)); err == nil {
		res.HasGameYAML = true
		if cfg, perr := project.Parse(data); perr == nil {
			if strings.TrimSpace(cfg.Name) != "" {
				res.Name = cfg.Name
			}
			if strings.TrimSpace(cfg.AppVersion) != "" {
				res.Version = cfg.AppVersion
			}
			for _, pl := range cfg.Plugins {
				res.Plugins = append(res.Plugins, ProjectPluginSummary{
					Name:    pl.Name,
					Module:  pl.Module,
					Enabled: true,
				})
			}
		} else {
			// Fall back to reading top-level name/appVersion/plugins for partial game.yaml files.
			var partial struct {
				Name       string `yaml:"name"`
				AppVersion string `yaml:"appVersion"`
				Plugins    []struct {
					Name   string `yaml:"name"`
					Module string `yaml:"module"`
				} `yaml:"plugins"`
			}
			if yaml.Unmarshal(data, &partial) == nil {
				if strings.TrimSpace(partial.Name) != "" {
					res.Name = partial.Name
				}
				if strings.TrimSpace(partial.AppVersion) != "" {
					res.Version = partial.AppVersion
				}
				for _, pl := range partial.Plugins {
					if strings.TrimSpace(pl.Name) != "" {
						res.Plugins = append(res.Plugins, ProjectPluginSummary{
							Name:    pl.Name,
							Module:  pl.Module,
							Enabled: true,
						})
					}
				}
			}
		}
	}

	var nsgoTargets []TargetPlatform
	if data, err := os.ReadFile(filepath.Join(expanded, project.NSGoFileName)); err == nil {
		res.HasNSGoYAML = true
		var nsgoDoc struct {
			Name    string `yaml:"name"`
			ID      string `yaml:"id"`
			Version string `yaml:"version"`
			Dev     struct {
				Target string `yaml:"target"`
			} `yaml:"dev"`
			Build struct {
				Targets []string `yaml:"targets"`
			} `yaml:"build"`
		}
		if yaml.Unmarshal(data, &nsgoDoc) == nil {
			if !res.HasGameYAML && strings.TrimSpace(nsgoDoc.Name) != "" {
				res.Name = nsgoDoc.Name
			}
			if strings.TrimSpace(nsgoDoc.ID) != "" {
				res.AppID = nsgoDoc.ID
			}
			if !res.HasGameYAML && strings.TrimSpace(nsgoDoc.Version) != "" {
				res.Version = nsgoDoc.Version
			}
			if validDevTarget(nsgoDoc.Dev.Target) {
				res.DevTarget = nsgoDoc.Dev.Target
			}
			nsgoTargets = mapNSGoBuildTargets(nsgoDoc.Build.Targets)
		}
	}

	if res.HasGameYAML {
		res.Kind = ProjectKindGame
	} else if res.HasNSGoYAML {
		res.Kind = ProjectKindApp
	} else {
		res.Kind = ProjectKindGame
	}
	if res.DevTarget == "" {
		res.DevTarget = "native"
	}

	// Read locked NSGo and Game versions from go.mod, walking up to a workspace go.mod if needed.
	for cur := expanded; ; cur = filepath.Dir(cur) {
		if data, err := os.ReadFile(filepath.Join(cur, "go.mod")); err == nil {
			if m := reModNSGo.FindSubmatch(data); m != nil && res.EngineVer == "" {
				res.EngineVer = string(m[1])
				if cur == expanded {
					res.EngineFrom = "go.mod"
				} else {
					res.EngineFrom = "go.work"
				}
			}
			if m := reModGame.FindSubmatch(data); m != nil && res.SDKVer == "" {
				res.SDKVer = "Game " + string(m[1])
			}
			if res.EngineVer != "" {
				break
			}
		}
		if _, err := os.Stat(filepath.Join(cur, "go.work")); err == nil && res.SDKVer == "" && res.Kind == ProjectKindGame {
			res.SDKVer = "Game (workspace)"
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
	}
	if res.EngineVer == "" {
		res.EngineVer = "v0.5.0"
	}
	if res.Kind == ProjectKindApp {
		res.SDKVer = "NSGo App"
	} else if res.SDKVer == "" {
		res.SDKVer = "Game v0.3.0"
	}
	if len(nsgoTargets) > 0 {
		res.Targets = nsgoTargets
	} else {
		res.Targets = []TargetPlatform{TargetMacOS, TargetWindows, TargetLinux, TargetWeb, TargetAndroid, TargetIOS}
	}
	return res, nil
}

func mapNSGoBuildTargets(raw []string) []TargetPlatform {
	seen := map[TargetPlatform]bool{}
	var out []TargetPlatform
	add := func(t TargetPlatform) {
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, r := range raw {
		s := strings.ToLower(strings.TrimSpace(r))
		switch {
		case strings.HasPrefix(s, "macos") || strings.HasPrefix(s, "darwin"):
			add(TargetMacOS)
		case strings.HasPrefix(s, "windows"):
			add(TargetWindows)
		case strings.HasPrefix(s, "linux"):
			add(TargetLinux)
		case s == "web":
			add(TargetWeb)
		case strings.HasPrefix(s, "android"):
			add(TargetAndroid)
		case strings.HasPrefix(s, "ios"):
			add(TargetIOS)
		}
	}
	return out
}

func expandHome(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func shortenHome(p string) string {
	if p == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	clean := filepath.Clean(p)
	cleanHome := filepath.Clean(home)
	if clean == cleanHome {
		return "~"
	}
	if strings.HasPrefix(clean, cleanHome+string(filepath.Separator)) {
		return "~" + filepath.ToSlash(clean[len(cleanHome):])
	}
	return p
}

func formatByteSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.0f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
