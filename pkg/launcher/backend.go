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

	if _, err := os.Stat(filepath.Join(expanded, project.NSGoFileName)); err == nil {
		res.HasNSGoYAML = true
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
		if _, err := os.Stat(filepath.Join(cur, "go.work")); err == nil && res.SDKVer == "" {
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
	if res.SDKVer == "" {
		res.SDKVer = "Game v0.3.0"
	}
	res.Targets = []TargetPlatform{TargetMacOS, TargetWindows, TargetLinux, TargetWeb, TargetAndroid, TargetIOS}
	return res, nil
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
