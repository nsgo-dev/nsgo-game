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

- **Workspace (`home`) and Project / App Detail (`project`)**: Manage both **NSGo Game projects** (`game.yaml` + `nsgo.yaml`) and standalone **NSGo Apps** (`nsgo.yaml` without `game.yaml`). Filter the workspace by `All`, `Games`, or `NSGo App`, inspect `game.yaml`, `nsgo.yaml`, `go.mod`, and `go.work`, create games from 27 game templates or apps from 7 official `nsgo init` templates (`go`, `desktop`, `notes`, `tabs`, `fetch`, `server-todolist`, `tsx`) in a folder chosen with the native picker (a new app requires the selected released engine, or the newest release plus a `replace` directive pointing at a selected local checkout, and its `go mod tidy` runs in the background after the app is added, so an offline machine still creates it and only logs the tidy failure), launch tracked `nsgo dev` processes with real process-group Stop, run `nsgo check`, switch `dev.target` (`native`, `web`, `ios_simulator`, `android`), run real `nsgo build -target` builds (`macos_arm64`, `windows_x64`, `linux_x64`, `web`, `android_arm64`, `ios`), switch locked engine versions in `go.mod` (`go get` / `go mod edit -replace` + `go mod tidy`), run real `game release` / `nsgo build` publishing, and launch the native Scene Editor (`game editor <dir>`, automatically forwarding to the project's own `cmd/editor` or `-tags gameeditor` when present).
- **Engines (`engine`)**: Discover real installed NSGo toolchains from `GOMODCACHE`, `engineDir`, and persisted local source checkouts (`localEngines` in `launcher.yaml`), probe real host build target toolchains (`go`, `clang`/`xcode-select`, `xcrun --sdk iphoneos`, `ANDROID_HOME`/`adb`), fetch upstream Stable / RC / Beta / Nightly releases via `go list -m -versions`, install versions via `go mod download`, list Stable, RC and Beta releases and local checkouts ahead of Nightly pseudo-versions (shown compactly, such as `v0.5.1-nightly.20261208 (f98798a)`), register and inspect local NSGo git checkouts, uninstall cached versions safely with two-step confirmation, and recheck project compatibility with `go tool nsgo check`.
- **Modeling (`kiln`)**: Inspect a Kiln `.scene.yaml` hierarchy in the 21-node Outliner, isolate objects, toggle lit/clay/normal/wireframe shading, scene/orbit cameras, skeleton and grid overlays, scrub the 24-frame animation timeline, and run real `kiln` CLI commands with live build-log output. The view lists the `.scene.yaml` files found in workspace projects and the repository's examples, and installs the `kiln` CLI in one click (from a sibling `kiln-app` checkout when one exists, otherwise `go install github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest`). Without the CLI, Render, Bake and Export glTF fall back to `game render`, `game bake lightmaps` and `game export glb`, run in the scene's project root (the nearest directory holding `game.yaml`, `nsgo.yaml` or `go.mod`), and New Asset writes `<project>/assets/<kind>/<kind>.scene.yaml` with a camera, a key light and a box mesh, refusing to replace an existing file.
- **Examples (`demos`)**: Filter curated examples (`Cave Run`, `CryptQuest`, `Starburst`, `SlideGem`, `Lantern 3D`, `Fountain`), launch local examples natively via `go tool nsgo dev`, and step through numbered source walkthroughs linked to offline docs.
- **Templates (`templates`)**: Filter all 27 starter templates from `template/` by category (`2D`, `3D`, `Online`, `Mobile / Portrait`) and scaffold directly into a local directory.
- **Docs (`docs`)**: Browse versioned offline documentation with copyable terminal snippets, on-page outlines, and live Markdown excerpts when `-docs` points to a local docs folder.
- **Game Library (`library`)**: Browse installed, published, and favorited games with download queue controls, update states, and per-game detail pages.
- **Plugins (`plugins`)**: Manage built-in, compiled Go, catalog, and local directory plugins (`launcher-plugin.yaml` and `plugin.yaml`), approve requested permissions, edit typed per-plugin settings persisted in `launcher.yaml`, install extensions from the catalog, and inspect project-level `game.yaml` plugins. Active plugins can contribute custom sidebar views (`Views`), command palette actions (`Commands`), Project Detail buttons (`ProjectActions`), bottom status bar indicators (`StatusItems`), extra starter templates (`Templates`), and lifecycle/event hooks (`OnEnable`, `OnDisable`, `OnEvent`). Every text a plugin shows has an optional English variant, used when the launcher is in English and falling back to the default text when empty: `NameEN` and `DescriptionEN` on `Plugin`, `TitleEN` on `PluginView`, `TitleEN` and `SubtitleEN` on `PluginCommand`, `LabelEN` on `PluginProjectAction`, and `LabelEN` and `DescriptionEN` on `PluginSettingField`; a `launcher-plugin.yaml` manifest sets the same variants as `nameEN`, `descriptionEN`, `titleEN`, `subtitleEN` and `labelEN` (see [File Formats](formats.md)). The built-in and catalog plugins carry English text for all of them.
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
