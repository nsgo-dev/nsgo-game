package launcher

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/module"
)

var (
	reModNSGo = regexp.MustCompile(`(?m)^\s*(?:require\s+)?github\.com/nsgo-dev/nsgo\s+(v\S+)`)
	// The game module moved from github.com/nsgo-dev/game in 0.7.0; projects made earlier still require the old path.
	reModGame = regexp.MustCompile(`(?m)^\s*(?:require\s+)?github\.com/nsgo-dev/(?:nsgo-)?game\s+(v\S+)`)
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
	if !hasManifestFile(expanded) {
		if resolved := resolveWorkspaceProjectDir(expanded); resolved != "" {
			expanded = resolved
		}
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
			for _, pk := range cfg.Packs {
				res.Packs = append(res.Packs, ProjectPackSummary{
					Name:    pk.Name,
					Kind:    pk.Kind,
					Version: pk.PackVersion,
					Dir:     pk.Dir,
					SHA256:  pk.SHA256,
				})
			}
			res.Libraries = append(res.Libraries, cfg.Libraries...)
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
			Name    string    `yaml:"name"`
			ID      string    `yaml:"id"`
			Version string    `yaml:"version"`
			Icon    yaml.Node `yaml:"icon"`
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
			if p := resolveManifestIconPath(expanded, &nsgoDoc.Icon); p != "" {
				res.IconPath = p
			}
		}
	}
	if res.IconPath == "" {
		res.IconPath = discoverConventionalProjectIcon(expanded)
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

func supportedIconFile(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".svg":
		info, err := os.Stat(p)
		return err == nil && !info.IsDir() && info.Size() > 0
	default:
		return false
	}
}

func resolveIconCandidate(projectDir, rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	cand := rel
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(projectDir, cand)
	}
	cand = filepath.Clean(cand)
	if supportedIconFile(cand) {
		return cand
	}
	return ""
}

// resolveManifestIconPath extracts a raster/SVG icon path from an nsgo.yaml `icon` node (supporting both scalar string and structured {png, android.foreground, apple} forms).
func resolveManifestIconPath(projectDir string, node *yaml.Node) string {
	if node == nil || node.Kind == 0 {
		return ""
	}
	if node.Kind == yaml.ScalarNode {
		return resolveIconCandidate(projectDir, node.Value)
	}
	if node.Kind == yaml.MappingNode {
		var spec struct {
			PNG     string `yaml:"png"`
			Apple   string `yaml:"apple"`
			Windows string `yaml:"windows"`
			Android struct {
				Foreground string `yaml:"foreground"`
			} `yaml:"android"`
		}
		if node.Decode(&spec) == nil {
			for _, rel := range []string{spec.PNG, spec.Android.Foreground, spec.Apple, spec.Windows} {
				if resolved := resolveIconCandidate(projectDir, rel); resolved != "" {
					return resolved
				}
			}
		}
	}
	return ""
}

func discoverConventionalProjectIcon(projectDir string) string {
	for _, rel := range []string{
		"assets/Icon.png",
		"assets/icon.png",
		"assets/app-icon.png",
		"assets/AppIcon.png",
		"icon.png",
		"Icon.png",
		"assets/icon.svg",
	} {
		if resolved := resolveIconCandidate(projectDir, rel); resolved != "" {
			return resolved
		}
	}
	return ""
}

func hasManifestFile(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, project.FileName)); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, project.NSGoFileName)); err == nil {
		return true
	}
	return false
}

// resolveWorkspaceProjectDir locates the runnable NSGo Game or NSGo App subdirectory when a user points the launcher at a monorepo / go.work root (for example ~/src/mygame whose nsgo.yaml lives in ./apps/mygame).
func resolveWorkspaceProjectDir(root string) string {
	parentBase := strings.ToLower(filepath.Base(root))
	var candidates []string
	seen := map[string]bool{}
	addCandidate := func(p string) {
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		seen[clean] = true
		if info, err := os.Stat(clean); err == nil && info.IsDir() && hasManifestFile(clean) {
			candidates = append(candidates, clean)
		}
	}

	// 1. Prefer modules listed in root/go.work use directives.
	if workData, err := os.ReadFile(filepath.Join(root, "go.work")); err == nil {
		for _, rel := range parseGoWorkUseDirs(string(workData)) {
			addCandidate(filepath.Join(root, rel))
		}
	}

	// 2. Scan apps/* and direct subdirectories when go.work didn't yield a match.
	if len(candidates) == 0 {
		for _, base := range []string{filepath.Join(root, "apps"), root} {
			entries, err := os.ReadDir(base)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				name := ent.Name()
				if strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == "dist" || name == "build" {
					continue
				}
				addCandidate(filepath.Join(base, name))
			}
		}
	}

	if len(candidates) == 0 {
		return ""
	}
	// Prefer a candidate whose directory name matches the repo root name (e.g. apps/mygame in mygame).
	for _, c := range candidates {
		if strings.ToLower(filepath.Base(c)) == parentBase {
			return c
		}
	}
	return candidates[0]
}

// parseGoWorkUseDirs extracts directory paths from `use ./dir` and `use ( ... )` blocks in go.work.
func parseGoWorkUseDirs(content string) []string {
	var out []string
	inBlock := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := rawLine
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if inBlock {
			if strings.HasPrefix(line, ")") {
				inBlock = false
				continue
			}
			dir := strings.Trim(strings.Fields(line)[0], `"`)
			if dir != "" {
				out = append(out, dir)
			}
			continue
		}
		if strings.HasPrefix(line, "use") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "use"))
			if strings.HasPrefix(rest, "(") {
				inBlock = true
				rest = strings.TrimSpace(strings.TrimPrefix(rest, "("))
				if rest != "" && !strings.HasPrefix(rest, ")") {
					out = append(out, strings.Trim(strings.Fields(rest)[0], `"`))
				}
				if strings.Contains(rest, ")") {
					inBlock = false
				}
				continue
			}
			if rest != "" {
				out = append(out, strings.Trim(strings.Fields(rest)[0], `"`))
			}
		}
	}
	return out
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
	nodes, mats, _, err := loadKilnSceneWithChecks(path)
	return nodes, mats, err
}

func loadKilnSceneWithChecks(path string) ([]KilnNode, []KilnMaterial, []string, error) {
	exp := expandHome(strings.TrimSpace(path))
	if exp == "" {
		return nil, nil, nil, fmt.Errorf("launcher: scene path is empty")
	}
	data, err := os.ReadFile(exp)
	if err != nil {
		return nil, nil, nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, nil, fmt.Errorf("launcher: parse scene %s: %w", path, err)
	}
	projectRoot, inProject := sceneProjectRoot(exp)
	rootProps := [][2]string{{"file", filepath.Base(exp)}}
	if name := stringField(doc, "name"); name != "" {
		rootProps = append(rootProps, [2]string{"name", name})
	}
	if ver := stringField(doc, "version"); ver != "" {
		rootProps = append(rootProps, [2]string{"version", "v" + ver})
	}
	if vw, vh := stringField(doc, "virtualWidth"), stringField(doc, "virtualHeight"); vw != "" && vh != "" {
		rootProps = append(rootProps, [2]string{"viewport", vw + "×" + vh})
	}
	if bg := stringField(doc, "backgroundColor"); bg != "" {
		rootProps = append(rootProps, [2]string{"background", bg})
	}
	nodes := []KilnNode{{
		ID:    "scene",
		Label: filepath.Base(exp),
		Depth: 0,
		Kind:  "scene",
		Props: rootProps,
	}}
	var mats []KilnMaterial
	var issues []string

	if stringField(doc, "version") == "" {
		issues = append(issues, "missing-version: scene YAML does not declare a schema version field")
	}

	objectCount := 0
	layerCount := 0
	assetRoot := resolveKilnAssetRoot(exp)
	seenMatPaths := map[string]bool{}
	var refMatPaths []string
	collectMatRef := func(matPath string) {
		if matPath == "" || seenMatPaths[matPath] {
			return
		}
		seenMatPaths[matPath] = true
		refMatPaths = append(refMatPaths, matPath)
	}
	var walkChildren func(rawChildren []any)
	walkChildren = func(rawChildren []any) {
		for _, rc := range rawChildren {
			cm, ok := rc.(map[string]any)
			if !ok {
				continue
			}
			collectMatRef(stringField(cm, "material"))
			if sub, ok := cm["children"].([]any); ok {
				walkChildren(sub)
			}
		}
	}
	// Parse NSGo scene.v1 / scene.v2 / scene.v4 `layers[].objects[]` hierarchy.
	if rawLayers, ok := doc["layers"].([]any); ok {
		for li, rawLayer := range rawLayers {
			lm, ok := rawLayer.(map[string]any)
			if !ok {
				continue
			}
			layerCount++
			layerName := stringField(lm, "name")
			if layerName == "" {
				layerName = fmt.Sprintf("layer-%d", li+1)
			}
			layerID := fmt.Sprintf("layer-%d-%s", li+1, layerName)
			var lProps [][2]string
			if sp := stringField(lm, "space"); sp != "" {
				lProps = append(lProps, [2]string{"space", sp})
			}
			rawObjs, _ := lm["objects"].([]any)
			lProps = append(lProps, [2]string{"objects", fmt.Sprintf("%d", len(rawObjs))})
			nodes = append(nodes, KilnNode{
				ID:    layerID,
				Label: layerName,
				Depth: 1,
				Kind:  "layer",
				Group: "ground",
				Props: lProps,
			})
			for oi, rawObj := range rawObjs {
				om, ok := rawObj.(map[string]any)
				if !ok {
					continue
				}
				objectCount++
				id := stringField(om, "id")
				label := stringField(om, "name")
				if id == "" {
					id = label
				}
				if id == "" {
					id = fmt.Sprintf("%s-obj-%d", layerName, oi+1)
				}
				if label == "" {
					label = id
				}
				kind := stringField(om, "kind")
				if kind == "" {
					kind = stringField(om, "type")
				}
				model := stringField(om, "model")
				if kind == "" {
					switch {
					case om["camera"] != nil:
						kind = "camera"
					case om["light"] != nil:
						kind = "light"
					case model != "":
						kind = "mesh"
					case om["csg"] != nil:
						kind = "csg"
					case om["mesh"] != nil:
						kind = "mesh"
					default:
						kind = "object"
					}
				}
				props := [][2]string{{"layer", layerName}}
				if model != "" {
					props = append(props, [2]string{"model", model})
					// A model path is relative to the project root, as the engine's loader resolves it. A scene outside any project is checked against its own directory and that directory's parent.
					candidates := []string{filepath.Join(projectRoot, filepath.FromSlash(model))}
					if !inProject {
						candidates = append(candidates, filepath.Join(filepath.Dir(projectRoot), filepath.FromSlash(model)))
					}
					exists := false
					for _, c := range candidates {
						if _, err := os.Stat(c); err == nil {
							exists = true
							break
						}
					}
					if !exists {
						issues = append(issues, fmt.Sprintf("missing-model: %s references %s (not found on disk)", id, model))
					}
				}
				if x, y := stringField(om, "x"), stringField(om, "y"); x != "" || y != "" {
					if z := stringField(om, "posZ"); z != "" {
						props = append(props, [2]string{"pos", fmt.Sprintf("(%s, %s, %s)", x, y, z)})
					} else {
						props = append(props, [2]string{"pos", fmt.Sprintf("(%s, %s)", x, y)})
					}
				}
				if tag := stringField(om, "tag"); tag != "" {
					props = append(props, [2]string{"tag", tag})
				}
				if mat := stringField(om, "material"); mat != "" {
					props = append(props, [2]string{"material", mat})
					collectMatRef(mat)
				}
				if sub, ok := om["children"].([]any); ok && len(sub) > 0 {
					props = append(props, [2]string{"parts", fmt.Sprintf("%d", len(sub))})
					walkChildren(sub)
				}
				if comps, ok := om["components"].(map[string]any); ok && len(comps) > 0 {
					var keys []string
					for ck := range comps {
						keys = append(keys, ck)
					}
					sort.Strings(keys)
					props = append(props, [2]string{"components", strings.Join(keys, ", ")})
				}
				nodes = append(nodes, KilnNode{
					ID:      id,
					Label:   label,
					Depth:   2,
					Kind:    kind,
					Group:   "cam",
					Isolate: id,
					Props:   props,
				})
			}
		}
	}

	// Also support Kiln-style top-level `objects` / `nodes` / `entities` / `children`.
	for _, key := range []string{"objects", "nodes", "entities", "children"} {
		if rawList, ok := doc[key].([]any); ok {
			for i, item := range rawList {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				objectCount++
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
					Group:   "cam",
					Isolate: id,
					Props:   props,
				})
			}
		}
	}
	if rawMats, ok := doc["materials"].(map[string]any); ok {
		matNames := make([]string, 0, len(rawMats))
		for name := range rawMats {
			matNames = append(matNames, name)
		}
		sort.Strings(matNames)
		for _, name := range matNames {
			raw := rawMats[name]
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
	if len(mats) == 0 && len(refMatPaths) > 0 {
		sort.Strings(refMatPaths)
		for _, rel := range refMatPaths {
			full := filepath.Join(assetRoot, filepath.FromSlash(rel))
			mRaw, rerr := os.ReadFile(full)
			if rerr != nil {
				continue
			}
			var mDoc map[string]any
			if yerr := yaml.Unmarshal(mRaw, &mDoc); yerr != nil {
				continue
			}
			name := stringField(mDoc, "name")
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(rel), ".material.yaml")
			}
			bc := stringField(mDoc, "baseColor")
			if bc == "" {
				bc = "#8B95A5"
			}
			rough := stringField(mDoc, "roughness")
			if rough == "" {
				rough = "0.5"
			}
			metal := stringField(mDoc, "metallic")
			if metal == "" {
				metal = "0.0"
			}
			mats = append(mats, KilnMaterial{
				ID:        strings.TrimSuffix(filepath.Base(rel), ".material.yaml"),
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
	if layerCount > 0 {
		nodes[0].Props = append(nodes[0].Props, [2]string{"layers", fmt.Sprintf("%d", layerCount)})
	}
	nodes[0].Props = append(nodes[0].Props, [2]string{"objects", fmt.Sprintf("%d", objectCount)})
	if objectCount == 0 {
		issues = append(issues, "empty-scene: scene contains 0 objects")
	}
	return nodes, mats, issues, nil
}

// sceneProjectRoot returns the project root of the scene file at scenePath: the nearest directory at or above it that holds game.yaml, nsgo.yaml or go.mod, the directory scene paths such as `model` are relative to. found is false, and root the scene's own directory, when no ancestor holds one.
func sceneProjectRoot(scenePath string) (root string, found bool) {
	sceneDir := filepath.Dir(scenePath)
	for d := sceneDir; ; {
		for _, marker := range []string{project.FileName, project.NSGoFileName, "go.mod"} {
			if _, err := os.Stat(filepath.Join(d, marker)); err == nil {
				return d, true
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return sceneDir, false
		}
		d = parent
	}
}

// shortEngineVersion condenses a long Go pseudo-version into a compact display label (`v0.5.1-nightly.20261208 (f98798a)`, `v0.0.0-20261114 (abcdef1)`) and leaves semver tags and local `branch@sha` labels intact.
func shortEngineVersion(ver string) string {
	v := strings.TrimSpace(ver)
	if len(v) <= 28 || strings.Contains(v, "@") || !module.IsPseudoVersion(v) {
		return v
	}
	pv := v
	if i := strings.IndexByte(pv, '+'); i >= 0 {
		pv = pv[:i]
	}
	rev, err := module.PseudoVersionRev(pv)
	if err != nil || len(pv) < len(rev)+1+14 {
		return v
	}
	stamp := pv[len(pv)-len(rev)-1-14 : len(pv)-len(rev)-1]
	// The base is what precedes the timestamp: `v0.0.0-`, `v0.5.1-0.` or `v0.5.1-nightly.20261208.0.`.
	base := pv[:len(pv)-len(rev)-1-14]
	if strings.HasSuffix(base, ".0.") || strings.HasSuffix(base, "-0.") {
		base = base[:len(base)-3]
	}
	base = strings.TrimSuffix(base, "-")
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if !strings.Contains(base, "-") {
		base += "-" + stamp[:8]
	}
	return base + " (" + rev + ")"
}

// selectPriorityEngines picks up to limit engines for compact UI surfaces (compatibility matrix, new-project picker, project detail) ensuring the default engine, stable releases, and local checkouts are never pushed out by numerous nightly pseudo-versions.
func selectPriorityEngines(engines []EngineInstall, defID string, limit int) []EngineInstall {
	if len(engines) == 0 || limit <= 0 {
		return nil
	}
	var out []EngineInstall
	seen := map[string]bool{}
	add := func(e EngineInstall) {
		if len(out) >= limit || seen[e.ID] {
			return
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	// 1. Default engine always first.
	for _, e := range engines {
		if e.ID == defID || e.Version == defID {
			add(e)
			break
		}
	}
	// 2. Stable releases.
	for _, e := range engines {
		if !e.IsLocal && e.Channel == "Stable" {
			add(e)
		}
	}
	// 3. Local source checkouts.
	for _, e := range engines {
		if e.IsLocal {
			add(e)
		}
	}
	// 4. RC and Beta releases.
	for _, e := range engines {
		if e.Channel == "RC" || e.Channel == "Beta" {
			add(e)
		}
	}
	// 5. Latest Nightly (prefer at most 2 nightlies unless space remains).
	for _, e := range engines {
		if e.Channel == "Nightly" {
			add(e)
		}
	}
	// 6. Any remaining installs.
	for _, e := range engines {
		add(e)
	}
	return out
}

func classifyVersionChannel(ver string) ReleaseChannel {
	low := strings.ToLower(ver)
	switch {
	case strings.Contains(low, "nightly") || strings.Contains(low, "-0.20") || strings.HasPrefix(low, "v0.0.0-"):
		return ChannelNightly
	case strings.Contains(low, "-rc"):
		return ChannelRC
	case strings.Contains(low, "-beta") || strings.Contains(low, "-alpha"):
		return ChannelBeta
	default:
		return ChannelStable
	}
}

func channelDisplayName(ch ReleaseChannel) string {
	switch ch {
	case ChannelStable:
		return "Stable"
	case ChannelRC:
		return "RC"
	case ChannelBeta:
		return "Beta"
	case ChannelNightly:
		return "Nightly"
	default:
		return "Stable"
	}
}

func releaseChannelRank(ch ReleaseChannel) int {
	switch ch {
	case ChannelRC:
		return 2
	case ChannelBeta:
		return 3
	case ChannelNightly:
		return 4
	default:
		return 1
	}
}

func engineInstallChannelRank(e EngineInstall) int {
	if e.IsLocal || strings.EqualFold(e.Channel, "Local") {
		return 0
	}
	switch strings.ToLower(strings.TrimSpace(e.Channel)) {
	case "stable":
		return 1
	case "rc":
		return 2
	case "beta":
		return 3
	case "nightly":
		return 4
	default:
		return releaseChannelRank(classifyVersionChannel(e.Version))
	}
}

// engineAllowedByChannel reports whether e falls within maxCh (Local checkouts are always allowed).
func engineAllowedByChannel(e EngineInstall, maxCh ReleaseChannel) bool {
	return engineInstallChannelRank(e) <= releaseChannelRank(maxCh)
}

// filterEnginesByChannel filters installed engines to those allowed by maxCh. When no installed engine matches maxCh, it falls back to engines so selectors are never empty.
func filterEnginesByChannel(engines []EngineInstall, maxCh ReleaseChannel) []EngineInstall {
	if len(engines) == 0 {
		return nil
	}
	out := make([]EngineInstall, 0, len(engines))
	for _, e := range engines {
		if engineAllowedByChannel(e, maxCh) {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return engines
	}
	return out
}

// DiscoverLocalScenes scans workspace projects and an optional repository checkout for real
// `.scene.yaml` files so the Kiln modeling view offers instant real scene loading.
func DiscoverLocalScenes(repoDir string, projects []Project) []string {
	var roots []string
	for _, p := range projects {
		if exp := expandHome(strings.TrimSpace(p.Path)); exp != "" {
			roots = append(roots, exp)
		}
	}
	if exp := expandHome(strings.TrimSpace(repoDir)); exp != "" {
		ex := filepath.Join(exp, "examples")
		if info, err := os.Stat(ex); err == nil && info.IsDir() {
			roots = append(roots, ex)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "dist" || name == "build" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), ".scene.yaml") {
				clean := filepath.Clean(p)
				if !seen[clean] {
					seen[clean] = true
					out = append(out, shortenHome(clean))
					if len(out) >= 8 {
						return filepath.SkipAll
					}
				}
			}
			return nil
		})
		if len(out) >= 8 {
			break
		}
	}
	return out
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

// libraryManifestVersion is the schema version of <gamesDir>/.nsgo-library/<slug>.yaml.
const libraryManifestVersion = 1

// installedLibraryManifest is the plain-text YAML record written to <gamesDir>/.nsgo-library/<slug>.yaml when a community PC release is downloaded and installed; docs/public/en/formats.md documents it as launcher#library-install.
type installedLibraryManifest struct {
	Version     int    `yaml:"version"`
	Slug        string `yaml:"slug"`
	Title       string `yaml:"title"`
	Description string `yaml:"description,omitempty"`
	Developer   string `yaml:"developer,omitempty"`
	Repo        string `yaml:"repo,omitempty"`
	VersionTag  string `yaml:"versionTag,omitempty"`
	Path        string `yaml:"path"`
	Platforms   string `yaml:"platforms,omitempty"`
	CoverURL    string `yaml:"coverURL,omitempty"`
	WebURL      string `yaml:"webURL,omitempty"`
}

func parseInstalledLibraryManifest(raw []byte) (installedLibraryManifest, error) {
	fixVersion := fmt.Sprintf("add version: %d at the top of the library manifest", libraryManifestVersion)
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		return installedLibraryManifest{}, loaderr.Locate(fmt.Errorf("launcher: library manifest: parse: %w", err), "", raw, "check the YAML syntax of the library manifest")
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return installedLibraryManifest{}, loaderr.Locate(loaderr.Errorf("", fixVersion, "launcher: library manifest: document must be a YAML mapping with version"), "", raw, "")
	}
	hasVersion := false
	for i := 0; i+1 < len(root.Content[0].Content); i += 2 {
		if root.Content[0].Content[i].Value == "version" {
			hasVersion = true
			break
		}
	}
	if !hasVersion {
		return installedLibraryManifest{}, loaderr.Locate(loaderr.Errorf("version", fixVersion, "launcher: library manifest: missing required field version"), "", raw, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var m installedLibraryManifest
	if err := dec.Decode(&m); err != nil {
		return installedLibraryManifest{}, loaderr.Locate(fmt.Errorf("launcher: library manifest: decode: %w", err), "", raw, "check the YAML syntax and field names of the library manifest")
	}
	var err error
	switch {
	case m.Version != libraryManifestVersion:
		err = loaderr.Errorf("version", fmt.Sprintf("set version: %d", libraryManifestVersion), "launcher: library manifest: unsupported version %d (want %d)", m.Version, libraryManifestVersion)
	case !validCommunitySlug(m.Slug):
		err = loaderr.Errorf("slug", "set slug to the lowercase community project slug the file is named after", "launcher: library manifest: invalid slug %q", m.Slug)
	case strings.TrimSpace(m.Path) == "":
		err = loaderr.Errorf("path", "set path to the installed game's executable or .app bundle", "launcher: library manifest: missing required field path")
	}
	if err != nil {
		return installedLibraryManifest{}, loaderr.Locate(err, "", raw, "")
	}
	return m, nil
}

// marshalInstalledLibraryManifest writes m in its canonical form.
func marshalInstalledLibraryManifest(m installedLibraryManifest) ([]byte, error) {
	return yaml.Marshal(&m)
}

// DiscoverLocalGames scans gamesDir (and optional workspace projects) for locally playable games.
func DiscoverLocalGames(gamesDir string, projects []Project) ([]LibraryGame, int64) {
	var out []LibraryGame
	seen := map[string]bool{}
	seenPaths := map[string]bool{}
	var totalBytes int64

	// 1. Read installed community PC game manifests from <gamesDir>/.nsgo-library/*.yaml.
	if exp := expandHome(strings.TrimSpace(gamesDir)); exp != "" {
		metaDir := filepath.Join(exp, ".nsgo-library")
		if metaEntries, err := os.ReadDir(metaDir); err == nil {
			for _, ent := range metaEntries {
				if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".yaml") {
					continue
				}
				raw, rerr := os.ReadFile(filepath.Join(metaDir, ent.Name()))
				if rerr != nil {
					continue
				}
				m, perr := parseInstalledLibraryManifest(raw)
				if perr != nil {
					continue
				}
				resolvedPath := expandHome(m.Path)
				if _, serr := os.Stat(resolvedPath); serr != nil {
					continue
				}
				// Skip stale manifests pointing at unextracted archive/installer files.
				lowPath := strings.ToLower(resolvedPath)
				if strings.HasSuffix(lowPath, ".tar.gz") || strings.HasSuffix(lowPath, ".tgz") ||
					strings.HasSuffix(lowPath, ".zip") || strings.HasSuffix(lowPath, ".dmg") ||
					strings.HasSuffix(lowPath, ".pkg") {
					continue
				}
				cleanPath := filepath.Clean(resolvedPath)
				if seen[m.Slug] || seenPaths[cleanPath] {
					continue
				}
				seen[m.Slug] = true
				seenPaths[cleanPath] = true
				desc := m.Description
				if desc == "" {
					desc = "从社区下载安装的本地 PC 游戏。"
				}
				out = append(out, LibraryGame{
					ID:          m.Slug,
					Title:       m.Title,
					Description: desc,
					Developer:   m.Developer,
					Repo:        m.Repo,
					Path:        m.Path,
					Platforms:   m.Platforms,
					Version:     m.VersionTag,
					CoverURL:    m.CoverURL,
					WebURL:      m.WebURL,
					State:       GameInstalled,
					AccentColor: 0x2563EB,
				})
			}
		}

		// 2. Scan gamesDir for installed game folders / .app bundles.
		if entries, err := os.ReadDir(exp); err == nil {
			for _, ent := range entries {
				if strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				full := filepath.Join(exp, ent.Name())
				cleanFull := filepath.Clean(full)
				if ent.IsDir() {
					if !seenPaths[cleanFull] {
						if strings.HasSuffix(strings.ToLower(ent.Name()), ".app") {
							title := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
							id := strings.ToLower(strings.ReplaceAll(title, " ", "-"))
							if !seen[id] {
								seen[id] = true
								seenPaths[cleanFull] = true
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
								seenPaths[cleanFull] = true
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
					}
					totalBytes += dirSizeBytesPortable(full)
				}
			}
		}
	}

	// 3. Include local game projects from the workspace that exist on disk.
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
