//go:build !js && !wasm

package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"
)

func defaultHooks(pm *processManager, gameBin string) Hooks {
	return Hooks{
		RevealPath:    revealPathDesktop,
		OpenURL:       openURLDesktop,
		CopyClipboard: copyClipboardDesktop,
		RunDoctor:     runDoctorDesktop,
		BuildProject:  buildProjectDesktop,
		PublishProject: func(req PublishRequest, logf func(LogLevel, string)) error {
			return publishProjectDesktop(gameBin, req, logf)
		},
		OpenEditor: func(id, projectDir string, logf func(LogLevel, string), onExit func(error)) error {
			return openEditorDesktop(pm, gameBin, id, projectDir, logf, onExit)
		},
		DiscoverEditors:      discoverEditorsDesktop,
		FetchEditorReleases:  fetchEditorReleasesDesktop,
		InstallEditorRelease: installEditorReleaseDesktop,
		RemoveEditor:         removeEditorDesktop,
		LaunchEditorExecutable: func(id, execPath, projectDir string, logf func(LogLevel, string), onExit func(error)) error {
			return launchEditorExecutableDesktop(pm, id, execPath, projectDir, logf, onExit)
		},
		RunAppDev: func(id, projectDir, target string, logf func(LogLevel, string), onExit func(error)) error {
			return runAppDevDesktop(pm, id, projectDir, target, logf, onExit)
		},
		StopProcess:        func(id string) error { return pm.Stop(id) },
		RunAppCheck:        runAppCheckDesktop,
		DiscoverEngines:    discoverEnginesDesktop,
		FetchReleases:      fetchReleasesDesktop,
		InstallEngine:      installEngineDesktop,
		RemoveEngine:       removeEngineDesktop,
		InspectLocalEngine: inspectLocalEngineDesktop,
		SwitchEngine:       switchEngineDesktop,
		CheckCompatibility: checkCompatibilityDesktop,
		RunKiln:            func(args []string, logf func(LogLevel, string)) error { return runKilnDesktop(gameBin, args, logf) },
		FindKiln:           findKilnBinary,
		InstallKiln:        installKilnDesktop,
		RunCommand:         runCommandDesktop,
		RunGameTool: func(dir string, args []string, logf func(LogLevel, string)) error {
			return runGameToolDesktop(gameBin, dir, args, logf)
		},
		LoadMarketplace:        loadMarketplaceDesktop,
		InstallMarketplacePack: installMarketplacePackDesktop,
		RemoveMarketplacePack:  removeMarketplacePackDesktop,
		InspectGit:             inspectGitDesktop,
		DetectIdentity:         detectIdentityDesktop,
		CheckUpdate:            checkUpdateDesktop,
		PickFolder:             pickFolderDesktop,
		LaunchDemo: func(id, demoDir string, logf func(LogLevel, string), onExit func(error)) error {
			return launchDemoDesktop(pm, id, demoDir, logf, onExit)
		},
		LaunchGame: func(game LibraryGame, logf func(LogLevel, string), onExit func(error)) error {
			return launchGameDesktop(pm, game, logf, onExit)
		},
		FetchCommunityProjects:   fetchCommunityProjectsDesktop,
		FetchCommunityRelease:    fetchCommunityReleaseDesktop,
		DownloadCommunityProject: downloadCommunityProjectDesktop,
		DiscoverInstalledApps:    discoverInstalledCommunityAppsDesktop,
		FetchNSGoComponents:      fetchNSGoComponentsDesktop,
		InspectProjectComponents: inspectProjectComponentsDesktop,
		RunNSGoComponentOp:       runNSGoComponentOpDesktop,
		FetchComponentReadme:     fetchComponentReadmeDesktop,
		ClearCache:               clearCacheDesktop,
	}
}

func revealPathDesktop(path string) error {
	p := expandHome(path)
	if _, err := os.Stat(p); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", p)
	case "windows":
		cmd = exec.Command("explorer", filepath.FromSlash(p))
	default:
		cmd = exec.Command("xdg-open", p)
	}
	return cmd.Start()
}

func openURLDesktop(u string) error {
	if !strings.Contains(u, "://") {
		u = "https://" + u
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}

func copyClipboardDesktop(text string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("pbcopy")
	case "windows":
		cmd = exec.Command("cmd", "/c", "clip")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.Command("wl-copy")
		} else if _, err := exec.LookPath("xclip"); err == nil {
			cmd = exec.Command("xclip", "-selection", "clipboard")
		} else {
			return nil
		}
	}
	cmd.Stdin = strings.NewReader(text)
	return cmd.Run()
}

func runDoctorDesktop(logf func(LogLevel, string)) error {
	if hasNSGoToolInGoMod(".") {
		cmd := exec.Command("go", "tool", "nsgo", "doctor")
		return streamCommand(cmd, logf)
	}
	if bin := findGoToolBinary("nsgo"); bin != "" {
		cmd := exec.Command(bin, "doctor")
		return streamCommand(cmd, logf)
	}
	cmd := exec.Command("go", "run", "github.com/nsgo-dev/nsgo/cmd/nsgo@v0.5.0", "doctor")
	return streamCommand(cmd, logf)
}

func hasNSGoToolInGoMod(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for cur := abs; ; cur = filepath.Dir(cur) {
		if data, err := os.ReadFile(filepath.Join(cur, "go.mod")); err == nil {
			return strings.Contains(string(data), "github.com/nsgo-dev/nsgo/cmd/nsgo")
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
	}
}

func findGoToolBinary(name string) string {
	exeName := name
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	if bin, err := exec.LookPath(exeName); err == nil {
		return bin
	}
	var dirs []string
	if gobin := strings.TrimSpace(os.Getenv("GOBIN")); gobin != "" {
		dirs = append(dirs, gobin)
	}
	if gopath := strings.TrimSpace(os.Getenv("GOPATH")); gopath != "" {
		for _, gp := range filepath.SplitList(gopath) {
			if gp != "" {
				dirs = append(dirs, filepath.Join(gp, "bin"))
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs,
			filepath.Join(home, "go", "bin"),
			filepath.Join(home, ".local", "bin"),
		)
	}
	if runtime.GOOS == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	for _, d := range dirs {
		cand := filepath.Join(d, exeName)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

func buildProjectDesktop(req BuildRequest, logf func(LogLevel, string)) error {
	dir := expandHome(req.ProjectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project directory not found (%s): %w", req.ProjectDir, err)
	}
	if req.RunVet {
		vet := exec.Command("go", "tool", "nsgo", "check")
		vet.Dir = dir
		if err := streamCommand(vet, logf); err != nil {
			return fmt.Errorf("nsgo check failed: %w", err)
		}
	}
	cmd := exec.Command("go", "tool", "nsgo", "build", "-target", PlatformCode(req.Target))
	cmd.Dir = dir
	return streamCommand(cmd, logf)
}

func publishProjectDesktop(gameBin string, req PublishRequest, logf func(LogLevel, string)) error {
	dir := expandHome(req.ProjectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project directory not found (%s): %w", req.ProjectDir, err)
	}
	var cmd *exec.Cmd
	if req.Kind.Effective() == ProjectKindApp {
		cmd = exec.Command("go", "tool", "nsgo", "build")
		cmd.Dir = dir
	} else {
		cmd = resolveGameSubcommand(gameBin, dir, "release", dir)
		cmd.Dir = dir
	}
	return streamCommand(cmd, logf)
}

func openEditorDesktop(pm *processManager, gameBin, id, projectDir string, logf func(LogLevel, string), onExit func(error)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project directory not found (%s): %w", projectDir, err)
	}
	cmd := resolveGameSubcommand(gameBin, dir, "editor", dir)
	cmd.Dir = dir
	return pm.Start("editor:"+id, cmd, logf, onExit)
}

// resolveGameSubcommand picks the most reliable real `game` CLI invocation:
// 1. the running `game`/`launcher` executable itself (when gameBin is provided),
// 2. `go tool game` when the project's go.mod declares the game tool,
// 3. `game` or `nsgo game` from PATH,
// 4. fallback `go run github.com/nsgo-dev/game/cmd/game@latest`.
func resolveGameSubcommand(gameBin, projectDir string, subArgs ...string) *exec.Cmd {
	if gameBin != "" {
		if info, err := os.Stat(gameBin); err == nil && !info.IsDir() {
			return exec.Command(gameBin, subArgs...)
		}
	}
	if hasGameToolInGoMod(projectDir) {
		args := append([]string{"tool", "game"}, subArgs...)
		return exec.Command("go", args...)
	}
	if bin, err := exec.LookPath("game"); err == nil {
		return exec.Command(bin, subArgs...)
	}
	if bin, err := exec.LookPath("nsgo"); err == nil {
		args := append([]string{"game"}, subArgs...)
		return exec.Command(bin, args...)
	}
	args := append([]string{"run", "github.com/nsgo-dev/game/cmd/game@latest"}, subArgs...)
	return exec.Command("go", args...)
}

func hasGameToolInGoMod(dir string) bool {
	for cur := dir; ; cur = filepath.Dir(cur) {
		if data, err := os.ReadFile(filepath.Join(cur, "go.mod")); err == nil {
			if strings.Contains(string(data), "github.com/nsgo-dev/game/cmd/game") {
				return true
			}
			return false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
	}
}

func runAppDevDesktop(pm *processManager, id, projectDir, target string, logf func(LogLevel, string), onExit func(error)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("app directory not found (%s): %w", projectDir, err)
	}
	args := []string{"tool", "nsgo", "dev"}
	if target != "" && target != "native" {
		args = append(args, "-target", target)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	return pm.Start("dev:"+id, cmd, logf, onExit)
}

func runAppCheckDesktop(projectDir string, logf func(LogLevel, string)) error {
	dir := expandHome(projectDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project directory not found (%s): %w", projectDir, err)
	}
	cmd := exec.Command("go", "tool", "nsgo", "check")
	cmd.Dir = dir
	return streamCommand(cmd, logf)
}

func launchDemoDesktop(pm *processManager, id, demoDir string, logf func(LogLevel, string), onExit func(error)) error {
	dir := expandHome(demoDir)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("example directory not found (%s): %w", demoDir, err)
	}
	cmd := exec.Command("go", "tool", "nsgo", "dev", ".")
	cmd.Dir = dir
	return pm.Start("demo:"+id, cmd, logf, onExit)
}

func findKilnBinary() string {
	return findGoToolBinary("kiln")
}

func installKilnDesktop(repoDir string, logf func(LogLevel, string)) (string, error) {
	// Prefer a local sibling kiln-app checkout when present (for example in an nsgo-dev workspace).
	var localKilnDir string
	if exp := expandHome(strings.TrimSpace(repoDir)); exp != "" {
		cur := exp
		for i := 0; i < 4; i++ {
			cand := filepath.Join(filepath.Dir(cur), "kiln-app", "apps", "kiln")
			if _, err := os.Stat(filepath.Join(cand, "cmd", "kiln")); err == nil {
				localKilnDir = cand
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if localKilnDir != "" {
		if logf != nil {
			logf(LogInfo, fmt.Sprintf("$ (cd %s && go install ./cmd/kiln)", shortenHome(localKilnDir)))
		}
		cmd = exec.CommandContext(ctx, "go", "install", "./cmd/kiln")
		cmd.Dir = localKilnDir
	} else {
		const modTarget = "github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest"
		if logf != nil {
			logf(LogInfo, "$ go install "+modTarget)
		}
		cmd = exec.CommandContext(ctx, "go", "install", modTarget)
	}
	if err := streamCommand(cmd, logf); err != nil {
		return "", fmt.Errorf("install kiln: %w", err)
	}
	bin := findKilnBinary()
	if bin == "" {
		return "", fmt.Errorf("kiln installed, but binary not found in PATH or GOPATH/bin")
	}
	if logf != nil {
		logf(LogSuccess, "kiln installed at "+shortenHome(bin))
	}
	return bin, nil
}

func runKilnDesktop(gameBin string, args []string, logf func(LogLevel, string)) error {
	expandedArgs := make([]string, len(args))
	for i, a := range args {
		if strings.HasPrefix(a, "~/") {
			expandedArgs[i] = expandHome(a)
		} else {
			expandedArgs[i] = a
		}
	}
	scenePath := ""
	for _, a := range expandedArgs {
		if strings.HasSuffix(a, ".scene.yaml") || strings.HasSuffix(a, ".scene.yml") {
			if _, err := os.Stat(a); err == nil {
				scenePath = a
				break
			}
		}
		exp := expandHome(a)
		if _, err := os.Stat(exp); err != nil {
			continue
		}
		if abs, err := filepath.Abs(exp); err == nil {
			exp = abs
		}
		scenePath = exp
		args[i] = exp
		break
	}
	if scenePath == "" {
		for _, a := range expandedArgs {
			if (strings.HasSuffix(a, ".yaml") || strings.HasSuffix(a, ".yml")) &&
				!strings.HasSuffix(a, ".cutscene.yaml") && !strings.HasSuffix(a, ".cutscene.yml") {
				if _, err := os.Stat(a); err == nil {
					scenePath = a
					break
				}
			}
		}
	}
	if bin := findKilnBinary(); bin != "" {
		cmd := exec.Command(bin, expandedArgs...)
		if scenePath != "" {
			cmd.Dir = filepath.Dir(scenePath)
		}
		return streamCommand(cmd, logf)
	}
	args = expandedArgs
	if len(args) == 0 {
		return fmt.Errorf("未安装 kiln CLI，请点击上方「安装 Kiln CLI」")
	}
	// Built-in `game` CLI fallbacks that work without the external `kiln`: render, bake (lightmaps), export (glb), and init (a scene scaffold). The game commands run in the scene's project root, because a scene's model and material paths are relative to it.
	switch args[0] {
	case "render":
		if scenePath != "" {
			outPNG := strings.TrimSuffix(scenePath, filepath.Ext(scenePath)) + ".png"
			if logf != nil {
				logf(LogInfo, "使用内置 game render 渲染 "+filepath.Base(scenePath))
			}
			root, _ := sceneProjectRoot(scenePath)
			cmd := resolveGameSubcommand(gameBin, root, "render", "-out", outPNG, scenePath)
			cmd.Dir = root
			return streamCommand(cmd, logf)
		}
	case "bake":
		if scenePath != "" {
			if logf != nil {
				logf(LogInfo, "使用内置 game bake lightmaps 烘焙 "+filepath.Base(scenePath))
			}
			root, _ := sceneProjectRoot(scenePath)
			cmd := resolveGameSubcommand(gameBin, root, "bake", "lightmaps", scenePath)
			cmd.Dir = root
			return streamCommand(cmd, logf)
		}
	case "export":
		if scenePath != "" {
			outGLB := strings.TrimSuffix(strings.TrimSuffix(scenePath, ".scene.yaml"), ".yaml") + ".glb"
			for i := 0; i < len(args)-1; i++ {
				if args[i] == "-o" || args[i] == "-out" {
					outGLB = args[i+1]
					if !filepath.IsAbs(outGLB) {
						outGLB = filepath.Join(filepath.Dir(scenePath), outGLB)
					}
					break
				}
			}
			if logf != nil {
				logf(LogInfo, "使用内置 game export glb 导出 "+filepath.Base(outGLB))
			}
			root, _ := sceneProjectRoot(scenePath)
			cmd := resolveGameSubcommand(gameBin, root, "export", "glb", "-o", outGLB, scenePath)
			cmd.Dir = root
			return streamCommand(cmd, logf)
		}
	case "init":
		kind := "scene"
		targetDir := ""
		for i := 1; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			if (a == "-template" || a == "--template") && i+1 < len(args) {
				kind = strings.TrimSpace(args[i+1])
				i++
				continue
			}
			if strings.HasPrefix(a, "-") {
				continue
			}
			if kind == "scene" && i == 1 && len(args) >= 3 && !strings.HasPrefix(args[1], "-") {
				kind = a
				continue
			}
			targetDir = expandHome(a)
		}
		if targetDir == "" {
			targetDir = filepath.Join("assets", kind)
		}
		created, err := scaffoldKilnSceneAsset(targetDir, kind)
		if err != nil {
			return err
		}
		if logf != nil {
			logf(LogSuccess, "已生成真实场景文件 "+shortenHome(created))
		}
		return nil
	}
	return fmt.Errorf("未安装 kiln CLI，请先点击页面上方「安装 Kiln CLI」后再执行 %s", args[0])
}

// parseKilnInitArgs reads the arguments after `init` in kiln's own form, `[-template <kind>] [dir]`, and returns the template (kiln's default "character" when absent) and the target directory (assets/<kind> when absent).
func parseKilnInitArgs(args []string) (kind, dir string) {
	kind = "character"
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		switch {
		case a == "-template" || a == "--template":
			if i+1 < len(args) {
				i++
				if v := strings.TrimSpace(args[i]); v != "" {
					kind = v
				}
			}
		case strings.HasPrefix(a, "-template=") || strings.HasPrefix(a, "--template="):
			if v := strings.TrimSpace(a[strings.Index(a, "=")+1:]); v != "" {
				kind = v
			}
		case strings.HasPrefix(a, "-"):
			// Other kiln flags (-force, -json) have no meaning for the built-in scaffold.
		case a != "" && dir == "":
			dir = a
		}
	}
	if dir == "" {
		dir = filepath.Join("assets", kind)
	}
	return kind, dir
}

// scaffoldKilnSceneAsset writes <dir>/<kind>.scene.yaml, a scene the engine's sceneformat loader accepts: a current camera, a directional key light and a box root mesh. It refuses to replace an existing file.
func scaffoldKilnSceneAsset(dir, kind string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create asset dir: %w", err)
	}
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(kind), " ", "-"))
	if slug == "" {
		slug = "scene"
	}
	scenePath := filepath.Join(dir, slug+".scene.yaml")
	title := strings.ToUpper(slug[:1]) + slug[1:]
	content := fmt.Sprintf(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: %s Asset
layers:
  - name: studio
    objects:
      - id: main_camera
        name: Main Camera
        "y": 2
        posZ: 6
        rotX: -0.3
        camera:
          projection: perspective
          fov: 45
          near: 0.1
          far: 200
          current: true
      - id: key_light
        name: Key Light
        rotX: -0.8
        rotY: -0.6
        light:
          kind: directional
          intensity: 3
      - id: %s_root
        name: %s Root
        mesh: box
`, title, slug, title)
	f, err := os.OpenFile(scenePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("%s already exists; open it instead of creating a new %s asset", shortenHome(scenePath), slug)
		}
		return "", err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return scenePath, nil
}

// --- Real Engine Discovery, Releases, Install, Remove, Switch & Compatibility ---

func goModCacheDir() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", "GOMODCACHE").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func discoverEnginesDesktop(engineDir string, localPaths []string) (EngineDiscovery, error) {
	disc := EngineDiscovery{
		Targets: probeHostTargets(),
	}
	seen := map[string]bool{}
	var engines []EngineInstall

	// 1. Scan GOMODCACHE/github.com/nsgo-dev/nsgo@*
	if modCache, err := goModCacheDir(); err == nil && modCache != "" {
		nsgoParent := filepath.Join(modCache, "github.com", "nsgo-dev")
		if entries, err := os.ReadDir(nsgoParent); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "nsgo@") {
					continue
				}
				ver := strings.TrimPrefix(ent.Name(), "nsgo@")
				fullPath := filepath.Join(nsgoParent, ent.Name())
				key := ver + "|" + fullPath
				if seen[key] {
					continue
				}
				seen[key] = true
				engines = append(engines, EngineInstall{
					ID:      ver,
					Channel: channelDisplayName(classifyVersionChannel(ver)),
					Version: ver,
					Path:    shortenHome(fullPath),
				})
				disc.UsedBytes += dirSizeBytes(fullPath)
			}
		}
		dlCache := filepath.Join(modCache, "cache", "download", "github.com", "nsgo-dev")
		disc.CacheBytes += dirSizeBytes(dlCache)
	}

	// 2. Scan custom engineDir for local NSGo directories
	if exp := expandHome(strings.TrimSpace(engineDir)); exp != "" {
		if entries, err := os.ReadDir(exp); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				sub := filepath.Join(exp, ent.Name())
				if eng, err := inspectLocalEngineDesktop(sub); err == nil {
					key := eng.Version + "|" + sub
					if !seen[key] {
						seen[key] = true
						engines = append(engines, eng)
						disc.UsedBytes += dirSizeBytes(sub)
					}
				}
			}
		}
	}

	// 3. Inspect persisted user local source checkouts
	for _, lp := range localPaths {
		exp := expandHome(strings.TrimSpace(lp))
		if exp == "" {
			continue
		}
		if eng, err := inspectLocalEngineDesktop(exp); err == nil {
			key := eng.Version + "|" + exp
			if !seen[key] {
				seen[key] = true
				engines = append(engines, eng)
			}
		}
	}

	sortEnginesByChannel(engines)
	disc.Engines = engines
	return disc, nil
}

// sortEnginesByChannel orders engines Stable first, then RC and Beta, then local checkouts, then Nightly pseudo-versions, with the newest semver first inside each tier.
func sortEnginesByChannel(engines []EngineInstall) {
	channelRank := func(e EngineInstall) int {
		if e.IsLocal {
			return 2
		}
		switch e.Channel {
		case "Stable":
			return 0
		case "RC", "Beta":
			return 1
		default:
			return 3
		}
	}
	sort.SliceStable(engines, func(i, j int) bool {
		ri, rj := channelRank(engines[i]), channelRank(engines[j])
		if ri != rj {
			return ri < rj
		}
		vi := canonicalSemver(engines[i].Version)
		vj := canonicalSemver(engines[j].Version)
		if vi != "" && vj != "" {
			if cmp := semver.Compare(vi, vj); cmp != 0 {
				return cmp > 0
			}
		}
		return engines[i].Version > engines[j].Version
	})
}

func probeHostTargets() map[TargetPlatform]bool {
	_, goErr := exec.LookPath("go")
	hasGo := goErr == nil
	targets := map[TargetPlatform]bool{
		TargetMacOS:   false,
		TargetWindows: hasGo,
		TargetLinux:   hasGo,
		TargetWeb:     hasGo,
		TargetAndroid: false,
		TargetIOS:     false,
	}
	if !hasGo {
		return targets
	}
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("clang"); err == nil {
			targets[TargetMacOS] = true
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := exec.CommandContext(ctx, "xcode-select", "-p").Run(); err == nil {
				targets[TargetMacOS] = true
			}
			cancel()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := exec.CommandContext(ctx, "xcrun", "--sdk", "iphoneos", "--show-sdk-path").Run(); err == nil {
			targets[TargetIOS] = true
		}
		cancel()
	}
	if os.Getenv("ANDROID_HOME") != "" || os.Getenv("ANDROID_SDK_ROOT") != "" {
		targets[TargetAndroid] = true
	} else if _, err := exec.LookPath("adb"); err == nil {
		targets[TargetAndroid] = true
	}
	return targets
}

func fetchReleasesDesktop() (map[ReleaseChannel][]AvailableRelease, error) {
	out := map[ReleaseChannel][]AvailableRelease{
		ChannelStable:  nil,
		ChannelRC:      nil,
		ChannelBeta:    nil,
		ChannelNightly: nil,
	}
	specs := []struct {
		component string
		modPath   string
	}{
		{"NSGo", "github.com/nsgo-dev/nsgo"},
		{"NSGo Game", "github.com/nsgo-dev/game"},
	}
	var firstErr error
	gotAny := false
	for _, sp := range specs {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cmd := exec.CommandContext(ctx, "go", "list", "-m", "-versions", sp.modPath)
		raw, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("go list -m -versions %s: %w (%s)", sp.modPath, err, strings.TrimSpace(string(raw)))
			}
			continue
		}
		fields := strings.Fields(string(raw))
		if len(fields) <= 1 {
			continue
		}
		gotAny = true
		vers := fields[1:]
		sort.Slice(vers, func(i, j int) bool {
			vi, vj := canonicalSemver(vers[i]), canonicalSemver(vers[j])
			if vi != "" && vj != "" {
				return semver.Compare(vi, vj) > 0
			}
			return vers[i] > vers[j]
		})
		perCh := map[ReleaseChannel]int{}
		for _, v := range vers {
			ch := classifyVersionChannel(v)
			if perCh[ch] >= 6 {
				continue
			}
			perCh[ch]++
			note := ""
			if ch == ChannelStable && perCh[ch] == 1 {
				note = "最新稳定版"
			} else if ch == ChannelRC && perCh[ch] == 1 {
				note = "最新候选版"
			} else if ch == ChannelNightly && perCh[ch] == 1 {
				note = "最新夜间构建"
			}
			out[ch] = append(out[ch], AvailableRelease{
				Component: sp.component,
				Version:   v,
				Channel:   ch,
				Note:      note,
			})
		}
	}
	if !gotAny && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func installEngineDesktop(rel AvailableRelease, _ string, logf func(LogLevel, string)) (EngineInstall, error) {
	modPath := "github.com/nsgo-dev/nsgo"
	if strings.EqualFold(strings.TrimSpace(rel.Component), "NSGo Game") {
		modPath = "github.com/nsgo-dev/game"
	}
	target := modPath + "@" + strings.TrimSpace(rel.Version)
	if logf != nil {
		logf(LogInfo, "$ go mod download -json "+target)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "mod", "download", "-json", target)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		if logf != nil && len(bytes.TrimSpace(raw)) > 0 {
			logf(LogError, strings.TrimSpace(string(raw)))
		}
		return EngineInstall{}, fmt.Errorf("go mod download %s: %w", target, err)
	}
	var dl struct {
		Path    string `json:"Path"`
		Version string `json:"Version"`
		Dir     string `json:"Dir"`
		Error   string `json:"Error"`
	}
	if jerr := json.Unmarshal(raw, &dl); jerr != nil {
		return EngineInstall{}, fmt.Errorf("parse go mod download output: %w", jerr)
	}
	if dl.Error != "" {
		return EngineInstall{}, fmt.Errorf("go mod download %s: %s", target, dl.Error)
	}
	ver := dl.Version
	if ver == "" {
		ver = rel.Version
	}
	if logf != nil {
		logf(LogSuccess, fmt.Sprintf("downloaded %s@%s -> %s", modPath, ver, shortenHome(dl.Dir)))
	}
	return EngineInstall{
		ID:      ver,
		Channel: channelDisplayName(rel.Channel),
		Version: ver,
		Path:    shortenHome(dl.Dir),
	}, nil
}

func removeEngineDesktop(eng EngineInstall) error {
	// Never delete a user's local source checkout on disk; only unregister it.
	if eng.IsLocal {
		return nil
	}
	target := filepath.Clean(expandHome(eng.Path))
	if target == "" || target == "." || target == "/" {
		return fmt.Errorf("refusing to remove invalid engine path %q", eng.Path)
	}
	modCache, err := goModCacheDir()
	if err != nil || modCache == "" {
		return fmt.Errorf("cannot verify GOMODCACHE before removing %s: %w", target, err)
	}
	allowedRoot := filepath.Clean(filepath.Join(modCache, "github.com", "nsgo-dev"))
	if !strings.HasPrefix(target, allowedRoot+string(filepath.Separator)) {
		return fmt.Errorf("refusing to delete directory outside NSGo module cache: %s", target)
	}
	if _, err := os.Stat(target); os.IsNotExist(err) {
		return nil
	}
	// Go module cache files are read-only (0444/0555); make writable before removal.
	_ = filepath.WalkDir(target, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o755)
		} else {
			_ = os.Chmod(p, 0o644)
		}
		return nil
	})
	return os.RemoveAll(target)
}

func inspectLocalEngineDesktop(dir string) (EngineInstall, error) {
	exp := expandHome(strings.TrimSpace(dir))
	if exp == "" {
		return EngineInstall{}, fmt.Errorf("local engine directory is empty")
	}
	abs, err := filepath.Abs(exp)
	if err != nil {
		return EngineInstall{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return EngineInstall{}, err
	}
	if !info.IsDir() {
		return EngineInstall{}, fmt.Errorf("%s is not a directory", abs)
	}
	goModPath := filepath.Join(abs, "go.mod")
	data, err := os.ReadFile(goModPath)
	if err != nil {
		return EngineInstall{}, fmt.Errorf("go.mod not found in %s", abs)
	}
	mf, err := modfile.ParseLax(goModPath, data, nil)
	if err != nil {
		return EngineInstall{}, fmt.Errorf("parse %s: %w", goModPath, err)
	}
	if mf.Module == nil || mf.Module.Mod.Path != "github.com/nsgo-dev/nsgo" {
		got := ""
		if mf.Module != nil {
			got = mf.Module.Mod.Path
		}
		return EngineInstall{}, fmt.Errorf("expected module github.com/nsgo-dev/nsgo in go.mod, got %q", got)
	}
	ver := "local"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	branchOut, bErr := exec.CommandContext(ctx, "git", "-C", abs, "rev-parse", "--abbrev-ref", "HEAD").Output()
	shaOut, sErr := exec.CommandContext(ctx, "git", "-C", abs, "rev-parse", "--short", "HEAD").Output()
	cancel()
	if bErr == nil && sErr == nil {
		br := strings.TrimSpace(string(branchOut))
		sha := strings.TrimSpace(string(shaOut))
		if br != "" && sha != "" {
			ver = br + "@" + sha
		}
	}
	id := "local-" + strings.ToLower(strings.ReplaceAll(filepath.Base(abs), " ", "-"))
	return EngineInstall{
		ID:      id,
		Channel: "Local",
		Version: ver,
		Path:    shortenHome(abs),
		IsLocal: true,
	}, nil
}

func switchEngineDesktop(projectDir string, target EngineInstall, logf func(LogLevel, string)) error {
	dir := expandHome(projectDir)
	goModPath := filepath.Join(dir, "go.mod")
	if _, err := os.Stat(goModPath); err != nil {
		return fmt.Errorf("project go.mod not found in %s: %w", projectDir, err)
	}
	if target.IsLocal {
		localAbs, err := filepath.Abs(expandHome(target.Path))
		if err != nil {
			return err
		}
		if logf != nil {
			logf(LogInfo, fmt.Sprintf("$ go mod edit -replace github.com/nsgo-dev/nsgo=%s", localAbs))
		}
		cmd := exec.Command("go", "mod", "edit", "-replace", "github.com/nsgo-dev/nsgo="+localAbs)
		cmd.Dir = dir
		if err := streamCommand(cmd, logf); err != nil {
			return fmt.Errorf("go mod edit -replace: %w", err)
		}
	} else {
		// Remove any previous local replace directive before switching to a tagged version.
		drop := exec.Command("go", "mod", "edit", "-dropreplace", "github.com/nsgo-dev/nsgo")
		drop.Dir = dir
		_ = drop.Run()

		if logf != nil {
			logf(LogInfo, "$ go get github.com/nsgo-dev/nsgo@"+target.Version)
		}
		getCmd := exec.Command("go", "get", "github.com/nsgo-dev/nsgo@"+target.Version)
		getCmd.Dir = dir
		if err := streamCommand(getCmd, logf); err != nil {
			return fmt.Errorf("go get nsgo@%s: %w", target.Version, err)
		}
	}
	if logf != nil {
		logf(LogInfo, "$ go mod tidy")
	}
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = dir
	if err := streamCommand(tidy, logf); err != nil {
		return fmt.Errorf("go mod tidy: %w", err)
	}
	return nil
}

func checkCompatibilityDesktop(projectDir, engineVersion string, logf func(LogLevel, string)) (CompatLevel, string, error) {
	insp, err := InspectProjectDir(projectDir)
	if err != nil {
		return CompatOK, "", err
	}
	if insp.EngineVer == engineVersion {
		if err := runAppCheckDesktop(projectDir, logf); err != nil {
			return CompatCurrent, err.Error(), nil
		}
		return CompatCurrent, "ok", nil
	}
	return estimateVersionCompat(insp.EngineVer, engineVersion), "", nil
}

func clearCacheDesktop(logf func(LogLevel, string)) (int64, error) {
	var freed int64
	if modCache, err := goModCacheDir(); err == nil && modCache != "" {
		dlCache := filepath.Join(modCache, "cache", "download", "github.com", "nsgo-dev")
		if _, err := os.Stat(dlCache); err == nil {
			freed += dirSizeBytes(dlCache)
			if err := os.RemoveAll(dlCache); err != nil {
				return 0, err
			}
			if logf != nil {
				logf(LogInfo, "removed "+shortenHome(dlCache))
			}
		}
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		appCache := filepath.Join(cacheDir, "nsgo-game")
		if _, err := os.Stat(appCache); err == nil {
			freed += dirSizeBytes(appCache)
			if err := os.RemoveAll(appCache); err != nil {
				return freed, err
			}
			if logf != nil {
				logf(LogInfo, "removed "+shortenHome(appCache))
			}
		}
	}
	return freed, nil
}


func canonicalSemver(ver string) string {
	v := strings.TrimSpace(ver)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if semver.IsValid(v) {
		return v
	}
	return ""
}

func estimateVersionCompat(currentVer, targetVer string) CompatLevel {
	if currentVer == targetVer {
		return CompatCurrent
	}
	cur := canonicalSemver(currentVer)
	tgt := canonicalSemver(targetVer)
	if cur == "" || tgt == "" {
		return CompatOK
	}
	curMM := semver.MajorMinor(cur)
	tgtMM := semver.MajorMinor(tgt)
	cmp := semver.Compare(curMM, tgtMM)
	if cmp == 0 {
		return CompatOK
	}
	if cmp > 0 {
		// Downgrading across a minor version is usually incompatible in 0.x.
		return CompatTooOld
	}
	// Upgrading across a minor version in 0.x may require API migrations.
	if strings.Contains(strings.ToLower(targetVer), "nightly") {
		return CompatRisk2
	}
	return CompatOK
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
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

func streamCommand(cmd *exec.Cmd, logf func(LogLevel, string)) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		streamProcessOutput(stderr, LogError, logf)
		close(done)
	}()
	streamProcessOutput(stdout, LogInfo, logf)
	<-done
	return cmd.Wait()
}

func runCommandDesktop(dir, name string, args []string, logf func(LogLevel, string)) error {
	bin, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s CLI not found in PATH", name)
	}
	cmd := exec.Command(bin, args...)
	if strings.TrimSpace(dir) != "" {
		exp := expandHome(dir)
		if _, err := os.Stat(exp); err != nil {
			return fmt.Errorf("directory not found (%s): %w", dir, err)
		}
		cmd.Dir = exp
	}
	return streamCommand(cmd, logf)
}

func runGameToolDesktop(gameBin, dir string, args []string, logf func(LogLevel, string)) error {
	exp := ""
	if strings.TrimSpace(dir) != "" {
		exp = expandHome(dir)
		if _, err := os.Stat(exp); err != nil {
			return fmt.Errorf("project directory not found (%s): %w", dir, err)
		}
	}
	cmd := resolveGameSubcommand(gameBin, exp, args...)
	if exp != "" {
		cmd.Dir = exp
	}
	return streamCommand(cmd, logf)
}

func inspectGitDesktop(dir string) GitRepoStatus {
	exp := expandHome(strings.TrimSpace(dir))
	if exp == "" {
		return GitRepoStatus{Error: "empty path"}
	}
	if _, err := os.Stat(exp); err != nil {
		return GitRepoStatus{Error: "missing directory"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	brOut, err := exec.CommandContext(ctx, "git", "-C", exp, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return GitRepoStatus{IsRepo: false}
	}
	branch := strings.TrimSpace(string(brOut))
	if branch == "HEAD" {
		if shaOut, serr := exec.CommandContext(ctx, "git", "-C", exp, "rev-parse", "--short", "HEAD").Output(); serr == nil {
			branch = strings.TrimSpace(string(shaOut))
		}
	}
	stOut, _ := exec.CommandContext(ctx, "git", "-C", exp, "status", "--porcelain").Output()
	dirty := 0
	for _, line := range strings.Split(string(stOut), "\n") {
		if strings.TrimSpace(line) != "" {
			dirty++
		}
	}
	return GitRepoStatus{IsRepo: true, Branch: branch, DirtyCount: dirty}
}

func detectIdentityDesktop() LocalIdentity {
	var id LocalIdentity
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "git", "config", "--get", "user.name").Output(); err == nil {
		id.Name = strings.TrimSpace(string(out))
	}
	if out, err := exec.CommandContext(ctx, "git", "config", "--get", "user.email").Output(); err == nil {
		id.Email = strings.TrimSpace(string(out))
	}
	// Read authenticated GitHub CLI user from local ~/.config/gh/hosts.yml (instant, no network latency).
	var ghPaths []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		ghPaths = append(ghPaths, filepath.Join(home, ".config", "gh", "hosts.yml"))
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		ghPaths = append(ghPaths, filepath.Join(cfgDir, "gh", "hosts.yml"))
	}
	for _, p := range ghPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var hosts map[string]struct {
			User string `yaml:"user"`
		}
		if yaml.Unmarshal(data, &hosts) == nil {
			if gh, ok := hosts["github.com"]; ok && strings.TrimSpace(gh.User) != "" {
				id.GitHubUser = strings.TrimSpace(gh.User)
				break
			}
		}
	}
	return id
}

func checkUpdateDesktop() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "go", "list", "-m", "-versions", "github.com/nsgo-dev/game").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("check update failed: %w (%s)", err, strings.TrimSpace(string(raw)))
	}
	fields := strings.Fields(string(raw))
	if len(fields) <= 1 {
		return "", fmt.Errorf("no released versions found")
	}
	vers := fields[1:]
	sort.Slice(vers, func(i, j int) bool {
		vi, vj := canonicalSemver(vers[i]), canonicalSemver(vers[j])
		if vi != "" && vj != "" {
			return semver.Compare(vi, vj) > 0
		}
		return vers[i] > vers[j]
	})
	return vers[0], nil
}

func pickFolderDesktop(title, initial string) (string, error) {
	if title == "" {
		title = "Select Folder"
	}
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf(`POSIX path of (choose folder with prompt %q)`, title)
		out, err := exec.Command("osascript", "-e", script).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimRight(strings.TrimSpace(string(out)), "/"), nil
	case "windows":
		ps := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.FolderBrowserDialog; if ($f.ShowDialog() -eq 'OK') { $f.SelectedPath }`
		out, err := exec.Command("powershell", "-NoProfile", "-Command", ps).Output()
		if err != nil {
			return "", err
		}
		res := strings.TrimSpace(string(out))
		if res == "" {
			return "", fmt.Errorf("cancelled")
		}
		return res, nil
	default:
		if bin, err := exec.LookPath("zenity"); err == nil {
			out, err := exec.Command(bin, "--file-selection", "--directory", "--title="+title).Output()
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(out)), nil
		}
		if bin, err := exec.LookPath("kdialog"); err == nil {
			start := expandHome(initial)
			if start == "" {
				start = "."
			}
			out, err := exec.Command(bin, "--getexistingdirectory", start).Output()
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(out)), nil
		}
		return "", fmt.Errorf("no native folder picker found (install zenity or kdialog, or type the path directly)")
	}
}

func launchGameDesktop(pm *processManager, game LibraryGame, logf func(LogLevel, string), onExit func(error)) error {
	if strings.TrimSpace(game.Path) == "" {
		if game.WebURL != "" {
			if err := openURLDesktop(game.WebURL); err != nil {
				return err
			}
			if onExit != nil {
				onExit(nil)
			}
			return nil
		}
		return fmt.Errorf("game %q has no local directory or executable configured", game.Title)
	}
	p := expandHome(game.Path)
	info, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("game path not found (%s): %w", game.Path, err)
	}
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin" && strings.HasSuffix(strings.ToLower(p), ".app"):
		cmd = exec.Command("open", "-W", p)
	case !info.IsDir():
		cmd = exec.Command(p)
		cmd.Dir = filepath.Dir(p)
	default:
		if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
			cmd = exec.Command("go", "tool", "nsgo", "dev", ".")
			cmd.Dir = p
		} else {
			return fmt.Errorf("no go.mod or executable found in %s", game.Path)
		}
	}
	return pm.Start("game:"+game.ID, cmd, logf, onExit)
}
