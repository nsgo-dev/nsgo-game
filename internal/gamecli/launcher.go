package gamecli

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/game/pkg/launcher"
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
		cfgPath := strings.TrimSpace(*configFlag)
		if cfgPath == "" {
			if p, err := launcher.DefaultConfigPath(); err == nil {
				cfgPath = p
			}
		}
		docsDir := strings.TrimSpace(*docsFlag)
		if docsDir == "" {
			if info, err := os.Stat("docs"); err == nil && info.IsDir() {
				docsDir = "docs"
			}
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
				if err := createProject(createProjectOptions{
					dir:      targetDir,
					name:     req.Name,
					template: req.TemplateID,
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
		}

		l := launcher.New(launcher.Options{
			StartView:    startView,
			ConfigPath:   cfgPath,
			DocsDir:      docsDir,
			PluginsDir:   strings.TrimSpace(*pluginsDirFlag),
			Templates:    launcherTemplatesFromRegistry(),
			Hooks:        hooks,
			SeedDefaults: true,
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
