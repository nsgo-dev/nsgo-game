# NSGo Game Launcher

`apps/launcher` and `pkg/launcher` provide the desktop hub for managing NSGo Game projects, locked engine toolchains, Kiln 3D modeling scenes, playable examples, starter templates, offline documentation, and your local game library.

## Launching

Run the standalone desktop application directly from the repository or through the `game` CLI:

```sh
# Standalone NSGo desktop application
go tool nsgo dev ./apps/launcher

# Via the game CLI
go run github.com/nsgo-dev/game/cmd/game@latest launcher
```

Optional CLI flags:

- `-view`: initial view (`home`, `engine`, `kiln`, `demos`, `templates`, `docs`, `library`, `profile`, `plugins`, or `settings`).
- `-config`: path to the versioned `launcher.yaml` configuration file (defaults to `launcher.yaml` under `os.UserConfigDir()/nsgo-game`).
- `-docs`: directory holding offline Markdown documentation (such as `docs/zh` or `docs/en`).
- `-plugins-dir`: optional directory scanned for local `launcher-plugin.yaml` or `plugin.yaml` plugins.

## Views and workflows

- **Workspace (`home`) and Project / App Detail (`project`)**: Manage both **NSGo Game projects** (`game.yaml` + `nsgo.yaml`) and standalone **NSGo Apps** (`nsgo.yaml` without `game.yaml`). Filter the workspace by `All`, `Games`, or `NSGo App`, inspect `game.yaml`, `nsgo.yaml`, `go.mod`, and `go.work`, create games from 27 game templates or apps from 7 official `nsgo init` templates (`go`, `desktop`, `notes`, `tabs`, `fetch`, `server-todolist`, `tsx`), run `nsgo dev` / `nsgo check` and switch `dev.target` (`native`, `web`, `ios_simulator`, `android`) on NSGo Apps, run target builds, switch locked engine versions, publish releases, and open games in the Scene Editor.
- **Engines (`engine`)**: Check project compatibility across installed engine versions, set the default engine for new projects, add local engine builds, uninstall unused versions with two-step confirmation, manage target build modules, and browse Stable, RC, Beta, and Nightly channels.
- **Modeling (`kiln`)**: Inspect a Kiln `.scene.yaml` hierarchy in the 21-node Outliner, isolate objects, toggle lit/clay/normal/wireframe shading, scene/orbit cameras, skeleton and grid overlays, scrub the 24-frame animation timeline, fix `kiln check` diagnostics, inspect PBR materials, and run output pipelines (`gif`, `views`, `turntable`, `sheet`, `bake`, `gltf`).
- **Examples (`demos`)**: Filter curated examples (`Cave Run`, `CryptQuest`, `Starburst`, `SlideGem`, `Lantern 3D`, `Fountain`), run interactive previews, and step through numbered source walkthroughs linked to offline docs.
- **Templates (`templates`)**: Filter all 27 starter templates from `template/` by category (`2D`, `3D`, `Online`, `Mobile / Portrait`) and scaffold directly into a local directory.
- **Docs (`docs`)**: Browse versioned offline documentation with copyable terminal snippets, on-page outlines, and live Markdown excerpts when `-docs` points to a local docs folder.
- **Game Library (`library`)**: Browse installed, published, and favorited games with download queue controls, update states, and per-game detail pages.
- **Plugins (`plugins`)**: Manage built-in, compiled Go, catalog, and local directory plugins (`launcher-plugin.yaml` and `plugin.yaml`), approve requested permissions, edit typed per-plugin settings persisted in `launcher.yaml`, install extensions from the catalog, and inspect project-level `game.yaml` plugins. Active plugins can contribute custom sidebar views (`Views`), command palette actions (`Commands`), Project Detail buttons (`ProjectActions`), bottom status bar indicators (`StatusItems`), extra starter templates (`Templates`), and lifecycle/event hooks (`OnEnable`, `OnDisable`, `OnEvent`).
- **Profile (`profile`) and Settings (`settings`)**: Edit developer profile details, switch languages (`zh-CN`, `zh-TW`, `en`, `ja`), configure default build targets, parallel jobs, Kiln viewport defaults, local plugins directory, storage directories, and account connections.

## Keyboard shortcuts

| Shortcut | Action |
| --- | --- |
| `Cmd+K` / `Ctrl+K` | Open or close the Command Palette |
| `Cmd+N` / `Ctrl+N` | Open the New Project dialog |
| `Esc` | Close the active modal, popover, or menu |

## Embedding and configuration

`pkg/launcher` is an experimental Go package (`github.com/nsgo-dev/game/pkg/launcher`). Its per-user state is persisted in a strictly validated, deterministic YAML file (`launcher.yaml`, `version: 1`; see [File Formats](formats.md)):

```go
package main

import (
	"fmt"

	"github.com/nsgo-dev/game/pkg/launcher"
)

func main() {
	raw := []byte("version: 1\nlanguage: en\nstartPage: home\ndefaultEngine: v0.5.0\n")
	cfg, err := launcher.ParseConfig(raw)
	if err != nil {
		panic(err)
	}
	l := launcher.New(launcher.Options{StartView: launcher.ViewHome})
	if err := l.RegisterPlugin(launcher.Plugin{
		ID:             "hello-ext",
		Name:           "Hello Extension",
		API:            launcher.PluginAPIVersion,
		DefaultEnabled: true,
		Commands: []launcher.PluginCommand{
			{ID: "hello.ping", Title: "Say Hello", Run: func(l *launcher.Launcher) { l.Flash("hello") }},
		},
	}); err != nil {
		panic(err)
	}
	fmt.Println(cfg.Version, l.View(), l.DefaultEngineID(), len(l.Plugins()))
}
```
