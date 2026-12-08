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

// LoadKilnScene parses a local `.scene.yaml` / `.yaml` scene file on disk into Kiln outliner
// nodes and PBR material swatches so the Modeling workspace reflects real project assets.
func LoadKilnScene(path string) ([]KilnNode, []KilnMaterial, error) {
	exp := expandHome(strings.TrimSpace(path))
	if exp == "" {
		return nil, nil, fmt.Errorf("launcher: scene path is empty")
	}
	data, err := os.ReadFile(exp)
	if err != nil {
		return nil, nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("launcher: parse scene %s: %w", path, err)
	}
	nodes := []KilnNode{{
		ID:    "scene",
		Label: filepath.Base(exp),
		Depth: 0,
		Kind:  "scene",
		Props: [][2]string{{"file", filepath.Base(exp)}},
	}}
	var mats []KilnMaterial
	// Support both Kiln-style `objects` / `nodes` / `entities` and NSGo `sceneformat` YAML trees.
	for _, key := range []string{"objects", "nodes", "entities", "children"} {
		if rawList, ok := doc[key].([]any); ok {
			for i, item := range rawList {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id := stringField(m, "id")
				if id == "" {
					id = stringField(m, "name")
				}
				if id == "" {
					id = fmt.Sprintf("node-%d", i+1)
				}
				kind := stringField(m, "kind")
				if kind == "" {
					kind = stringField(m, "type")
				}
				if kind == "" {
					kind = "object"
				}
				var props [][2]string
				if t := stringField(m, "tag"); t != "" {
					props = append(props, [2]string{"tag", t})
				}
				if mat := stringField(m, "material"); mat != "" {
					props = append(props, [2]string{"material", mat})
				}
				nodes = append(nodes, KilnNode{
					ID:      id,
					Label:   id,
					Depth:   1,
					Kind:    kind,
					Isolate: id,
					Props:   props,
				})
			}
		}
	}
	if rawMats, ok := doc["materials"].(map[string]any); ok {
		for name, raw := range rawMats {
			m, _ := raw.(map[string]any)
			bc := stringField(m, "baseColor")
			if bc == "" {
				bc = "#8B95A5"
			}
			rough := stringField(m, "roughness")
			if rough == "" {
				rough = "0.5"
			}
			metal := stringField(m, "metallic")
			if metal == "" {
				metal = "0.0"
			}
			mats = append(mats, KilnMaterial{
				ID:        strings.ToLower(name),
				Name:      name,
				BaseColor: bc,
				ColorHex:  parseHexColorOrDefault(bc, 0x8B95A5),
				Roughness: rough,
				Metallic:  metal,
			})
		}
	}
	if len(mats) == 0 {
		mats = []KilnMaterial{{ID: "default", Name: "Default", BaseColor: "#9BA3B0", ColorHex: 0x9BA3B0, Roughness: "0.5", Metallic: "0.0"}}
	}
	nodes[0].Props = append(nodes[0].Props, [2]string{"objects", fmt.Sprintf("%d", len(nodes)-1)})
	return nodes, mats, nil
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func parseHexColorOrDefault(s string, fallback uint32) uint32 {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return fallback
	}
	var out uint32
	if _, err := fmt.Sscanf(s, "%06x", &out); err != nil {
		return fallback
	}
	return out
}

// DiscoverLocalGames scans gamesDir (and optional workspace projects) for locally playable games.
func DiscoverLocalGames(gamesDir string, projects []Project) ([]LibraryGame, int64) {
	var out []LibraryGame
	seen := map[string]bool{}
	var totalBytes int64

	// 1. Scan gamesDir for installed game folders / .app bundles.
	if exp := expandHome(strings.TrimSpace(gamesDir)); exp != "" {
		if entries, err := os.ReadDir(exp); err == nil {
			for _, ent := range entries {
				full := filepath.Join(exp, ent.Name())
				if ent.IsDir() {
					if strings.HasSuffix(strings.ToLower(ent.Name()), ".app") {
						title := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
						id := strings.ToLower(strings.ReplaceAll(title, " ", "-"))
						if !seen[id] {
							seen[id] = true
							out = append(out, LibraryGame{
								ID:          id,
								Title:       title,
								Description: "本地已安装的应用程序包。",
								Path:        shortenHome(full),
								Platforms:   "macOS",
								State:       GameInstalled,
								AccentColor: 0x3B82F6,
							})
						}
					} else if insp, err := InspectProjectDir(full); err == nil && (insp.HasGameYAML || insp.HasNSGoYAML) {
						id := strings.ToLower(strings.ReplaceAll(insp.Name, " ", "-"))
						if !seen[id] {
							seen[id] = true
							out = append(out, LibraryGame{
								ID:          id,
								Title:       insp.Name,
								Description: "本地目录中的 NSGo 游戏项目。",
								Repo:        filepath.Base(full),
								Path:        shortenHome(full),
								Engine:      "NSGo " + insp.EngineVer,
								Version:     insp.Version,
								State:       GameInstalled,
								AccentColor: 0x10B981,
							})
						}
					}
					totalBytes += dirSizeBytesPortable(full)
				}
			}
		}
	}

	// 2. Include local game projects from the workspace that exist on disk.
	for _, p := range projects {
		if p.Kind.Effective() != ProjectKindGame {
			continue
		}
		if _, err := os.Stat(expandHome(p.Path)); err != nil {
			continue
		}
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, LibraryGame{
			ID:          p.ID,
			Title:       p.Name,
			Description: "工作台中的本地 NSGo 游戏项目，点击可直接通过 nsgo dev 启动。",
			Repo:        p.Repo,
			Path:        p.Path,
			Engine:      "NSGo " + p.Engine,
			Version:     p.Version,
			Mine:        true,
			State:       GameInstalled,
			AccentColor: p.AccentColor,
		})
	}
	return out, totalBytes
}

func dirSizeBytesPortable(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
