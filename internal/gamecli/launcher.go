package gamecli

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"golang.org/x/mod/modfile"
)

var launcherCommand = &command{
	name:    "launcher",
	summary: "Open the NSGo Game Launcher desktop hub for projects, engines, Kiln modeling, examples, templates, offline docs, and game library",
	define:  defineLauncher,
	complete: map[string]completion{
		"view":        oneOf("home", "engine", "kiln", "demos", "templates", "docs", "library", "profile", "plugins", "settings"),
		"config":      filePaths,
		"docs":        filePaths,
		"plugins-dir": filePaths,
	},
}

func defineLauncher(a *app, fs *flag.FlagSet) func() error {
	viewFlag := fs.String("view", "", "initial launcher view: home, engine, kiln, demos, templates, docs, library, profile, plugins, or settings")
	configFlag := fs.String("config", "", "path to launcher.yaml configuration file (defaults to the OS user config directory)")
	docsFlag := fs.String("docs", "", "optional docs directory containing en/ and zh/ Markdown pages for live offline reading")
	pluginsDirFlag := fs.String("plugins-dir", "", "optional directory scanned for local launcher-plugin.yaml or plugin.yaml plugins")
	return func() error {
		if fs.NArg() > 0 {
			return usagef("launcher takes no positional arguments, got %d", fs.NArg())
		}
		startView := launcher.View(strings.TrimSpace(*viewFlag))
		if startView != "" && !startView.Valid() {
			return usagef("unknown -view %q (expected home, engine, kiln, demos, templates, docs, library, profile, plugins, or settings)", *viewFlag)
		}
		// Opened from Finder, the Dock or a desktop launcher, the launcher inherits a minimal PATH without the user's go, git or gh, and every engine, SDK and project action runs them by name.
		gotoolchain.EnsureProcessPATH()
		cfgPath := strings.TrimSpace(*configFlag)
		if cfgPath == "" {
			if p, err := launcher.DefaultConfigPath(); err == nil {
				cfgPath = p
			}
		}
		docsDir := strings.TrimSpace(*docsFlag)
		if docsDir == "" {
			dir := filepath.Join("docs", "public")
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				docsDir = dir
			}
		}
		repoDir, _ := os.Getwd()
		gameBin, _ := os.Executable()
		// Avoid forwarding `go test` test binaries as the `game` subprocess binary.
		if strings.HasSuffix(filepath.Base(gameBin), ".test") || strings.Contains(filepath.Base(gameBin), ".test.") {
			gameBin = ""
		}

		hooks := launcher.Hooks{
			CreateProject: func(req launcher.CreateProjectRequest) (string, error) {
				parent := strings.TrimSpace(req.ParentDir)
				if strings.HasPrefix(parent, "~/") {
					if home, err := os.UserHomeDir(); err == nil && home != "" {
						parent = filepath.Join(home, parent[2:])
					}
				}
				targetDir := filepath.Join(parent, req.Name)
				var outBuf, errBuf bytes.Buffer
				if req.Kind == launcher.ProjectKindApp {
					if err := scaffoldNSGoApp(targetDir, req); err != nil {
						return "", err
					}
					if req.InitGit && a.runTool != nil {
						_ = a.runTool(targetDir, "git", []string{"init"}, &outBuf, &errBuf)
					}
					return targetDir, nil
				}
				tplID := req.TemplateID
				knownTpl := false
				for _, pt := range projectTemplates {
					if pt.name == tplID {
						knownTpl = true
						break
					}
				}
				if !knownTpl {
					tplID = "starter"
				}
				if err := createProject(createProjectOptions{
					dir:      targetDir,
					name:     req.Name,
					template: tplID,
				}, &outBuf, &errBuf); err != nil {
					if msg := strings.TrimSpace(errBuf.String()); msg != "" {
						return "", fmt.Errorf("%w: %s", err, msg)
					}
					return "", err
				}
				if req.InitGit && a.runTool != nil {
					_ = a.runTool(targetDir, "git", []string{"init"}, &outBuf, &errBuf)
				}
				return targetDir, nil
			},
			// PrepareProject resolves a new NSGo App's modules after the launcher has registered it and off its UI thread, because `go mod tidy` needs the network and can take tens of seconds.
			PrepareProject: func(dir string, req launcher.CreateProjectRequest, logf func(launcher.LogLevel, string)) error {
				if req.Kind != launcher.ProjectKindApp || a.runTool == nil {
					return nil
				}
				logf(launcher.LogInfo, "$ go mod tidy")
				var outBuf, errBuf bytes.Buffer
				err := a.runTool(dir, "go", []string{"mod", "tidy"}, &outBuf, &errBuf)
				for _, line := range strings.Split(strings.TrimSpace(outBuf.String()+"\n"+errBuf.String()), "\n") {
					if line = strings.TrimSpace(line); line != "" {
						logf(launcher.LogInfo, line)
					}
				}
				if err != nil {
					return fmt.Errorf("go mod tidy: %w", err)
				}
				return nil
			},
		}

		l := launcher.New(launcher.Options{
			StartView:    startView,
			ConfigPath:   cfgPath,
			DocsDir:      docsDir,
			RepoDir:      repoDir,
			GameBinary:   gameBin,
			PluginsDir:   strings.TrimSpace(*pluginsDirFlag),
			Templates:    launcherTemplatesFromRegistry(),
			Hooks:        hooks,
			SeedDefaults: false,
		})
		if a.launchLauncher != nil {
			a.launchLauncher(l)
		}
		return nil
	}
}

func launcherTemplatesFromRegistry() []launcher.Template {
	defaults := launcher.DefaultTemplates()
	byID := make(map[string]launcher.Template, len(defaults))
	for _, d := range defaults {
		byID[d.ID] = d
	}
	ok, _ := listedTemplates(projectTemplates)
	if len(ok) == 0 {
		return defaults
	}
	out := make([]launcher.Template, 0, len(ok))
	for i, t := range ok {
		m := t.manifest
		entry := launcher.Template{
			ID:          t.name,
			Name:        m.TitleFor("zh"),
			TitleEN:     m.TitleFor("en"),
			Description: m.SummaryFor("zh"),
			SummaryEN:   m.SummaryFor("en"),
			Default:     i == 0,
		}
		if def, exists := byID[t.name]; exists {
			if def.Name != "" {
				entry.Name = def.Name
			}
			if def.Description != "" {
				entry.Description = def.Description
			}
			entry.Tags = def.Tags
			entry.TagsEN = def.TagsEN
			entry.Category = def.Category
			entry.Reference = def.Reference
			entry.DemoID = def.DemoID
		} else {
			dim := strings.ToUpper(m.Dimension)
			if dim == "" {
				dim = "2D"
			}
			entry.Tags = dim
			entry.Category = strings.ToLower(dim)
		}
		out = append(out, entry)
	}
	return out
}

func scaffoldNSGoApp(dir string, req launcher.CreateProjectRequest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create app dir: %w", err)
	}
	slug := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.Name), " ", "-"))
	if slug == "" {
		slug = "myapp"
	}
	appID := strings.TrimSpace(req.AppID)
	if appID == "" {
		appID = "dev.example." + strings.ReplaceAll(slug, "-", "")
	}
	// A local engine's label (`main@abc1234`) is not a module version: require the newest released one and point it at the checkout with a replace directive.
	eng := strings.TrimSpace(req.Engine)
	if eng == "" || !strings.HasPrefix(eng, "v") {
		eng = "v0.5.0"
	}
	replace := ""
	if p := strings.TrimSpace(req.EnginePath); p != "" {
		if strings.HasPrefix(p, "~/") {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				p = filepath.Join(home, p[2:])
			}
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return fmt.Errorf("engine path %s: %w", req.EnginePath, err)
		}
		replace = fmt.Sprintf("\nreplace github.com/nsgo-dev/nsgo => %s\n", modfile.AutoQuote(filepath.ToSlash(abs)))
	}
	var targetCodes []string
	for _, t := range req.Targets {
		switch t {
		case launcher.TargetMacOS:
			targetCodes = append(targetCodes, "macos_arm64")
		case launcher.TargetWindows:
			targetCodes = append(targetCodes, "windows_x64")
		case launcher.TargetLinux:
			targetCodes = append(targetCodes, "linux_x64")
		case launcher.TargetWeb:
			targetCodes = append(targetCodes, "web")
		case launcher.TargetAndroid:
			targetCodes = append(targetCodes, "android_arm64")
		case launcher.TargetIOS:
			targetCodes = append(targetCodes, "ios_simulator")
		}
	}
	if len(targetCodes) == 0 {
		targetCodes = []string{"macos_arm64", "windows_x64", "web"}
	}
	nsgoYAML := fmt.Sprintf(`name: %s
id: %s
version: 0.1.0

dev:
  target: native
  hot_reload: true

build:
  output: dist
  open: false
  targets: [%s]
`, req.Name, appID, strings.Join(targetCodes, ", "))

	goMod := fmt.Sprintf(`module example.com/%s

go 1.27

require github.com/nsgo-dev/nsgo %s

tool github.com/nsgo-dev/nsgo/cmd/nsgo
%s`, slug, eng, replace)

	mainGo := fmt.Sprintf(`package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	nsgo.Run(func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.Text{Content: %q},
			},
		}
	})
}
`, req.Name)

	if err := os.WriteFile(filepath.Join(dir, "nsgo.yaml"), []byte(nsgoYAML), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainGo), 0o644)
}
