---
title: NSGo Launcher
description: Manage projects, engine versions, templates and games from one desktop app.
group: Tools & Workflow
order: 109
---

`apps/launcher` and `pkg/launcher` provide the unified desktop launcher with cleanly isolated **NSGo App** (`mode: app`) and **NSGo Game** (`mode: game`) workspaces, sharing the underlying NSGo SDK/toolchain manager, build log, plugins host, and appearance themes without mixing game-only features into pure App development.

## Launching

Run the standalone desktop application directly from the repository or through the `game` CLI:

```sh
# Standalone NSGo desktop application
go tool nsgo dev ./apps/launcher

# Via the game CLI
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest launcher
```

Optional CLI flags:

- `-view`: initial view (`home`, `engine`, `kiln`, `demos`, `templates`, `docs`, `library`, `profile`, `plugins`, or `settings`).
- `-config`: path to the versioned `launcher.yaml` configuration file (defaults to `launcher.yaml` under `os.UserConfigDir()/nsgo-game`).
- `-docs`: directory holding offline Markdown documentation (such as `docs/public/zh` or `docs/public/en`).
- `-plugins-dir`: optional directory scanned for local `launcher-plugin.yaml` or `plugin.yaml` plugins.

## Views and workflows

- **Workspace Modes (`mode: app` / `mode: game`)**: Switch cleanly between **NSGo App** and **NSGo Game** from the sidebar switcher (persisted in `launcher.yaml`). Pure **App mode** hides game-only navigation (`Kiln`, `Examples`, `Game Library`, `Marketplace`, and game downloads), scopes templates to the 7 official `nsgo init` app templates, scopes SDK releases to `NSGo`, and presents dedicated NSGo App reference docs. **Game mode** unlocks the full game studio workflow (`Kiln`, `Examples`, 27 game templates, `Game Library`, `Marketplace`, and grouped `NSGo Game` + `NSGo SDK` releases).
- **Workspace (`home`) and Project / App Detail (`project`)**: Manage **NSGo Apps** (`nsgo.yaml`) in App mode and **NSGo Game projects** (`game.yaml` + `nsgo.yaml`) in Game mode. Inspect `game.yaml`, `nsgo.yaml`, `go.mod`, and `go.work`, create apps or games from schematic-preview templates in a folder chosen with the native picker (a new app requires the selected released engine, or the newest release plus a `replace` directive pointing at a selected local checkout, and its `go mod tidy` runs in the background after the app is added, so an offline machine still creates it and only logs the tidy failure), launch tracked `nsgo dev` processes with real process-group Stop, run `nsgo check`, switch `dev.target` (`native`, `web`, `ios_simulator`, `android`), run real `nsgo build -target` builds (`macos_arm64`, `windows_x64`, `linux_x64`, `web`, `android_arm64`, `ios`), switch locked engine versions in `go.mod` (`go get` / `go mod edit -replace` + `go mod tidy`), run real `game release` / `nsgo build` publishing, and launch the native Scene Editor (`game editor <dir>`, automatically forwarding to the project's own `cmd/editor` or `-tags gameeditor` when present).
- **SDK / Engines (`engine`)**: Discover real installed NSGo toolchains from `GOMODCACHE`, `engineDir`, and persisted local source checkouts (`localEngines` in `launcher.yaml`), probe real host build target toolchains (`go`, `clang`/`xcode-select`, `xcrun --sdk iphoneos`, `ANDROID_HOME`/`adb`), fetch upstream Stable / RC / Beta / Nightly releases via `go list -m -versions` (showing `NSGo` SDK only in App mode, and separating `NSGo Game` and `NSGo SDK` sections in Game mode), list Stable, RC and Beta releases and local checkouts ahead of Nightly pseudo-versions (shown compactly, such as `v0.5.1-nightly.20261208 (f98798a)`), install versions via `go mod download`, register and inspect local NSGo git checkouts, uninstall cached versions safely with confirmation modal, and recheck project compatibility with `go tool nsgo check`.
- **Modeling (`kiln`)**: Inspect a Kiln `.scene.yaml` hierarchy in the 21-node Outliner, isolate objects, toggle lit/clay/normal/wireframe shading, scene/orbit cameras, skeleton and grid overlays, scrub the 24-frame animation timeline, and run real `kiln` CLI commands with live build-log output. The view lists the `.scene.yaml` files found in workspace projects and the repository's examples, and installs the `kiln` CLI in one click (from a sibling `kiln-app` checkout when one exists, otherwise `go install github.com/nsgo-dev/kiln-app/apps/kiln/cmd/kiln@latest`). Without the CLI, Render, Bake and Export glTF fall back to `game render`, `game bake lightmaps` and `game export glb`, run in the scene's project root (the nearest directory holding `game.yaml`, `nsgo.yaml` or `go.mod`), and New Asset writes `<project>/assets/<kind>/<kind>.scene.yaml` with a camera, a key light and a box mesh, refusing to replace an existing file. The built-in example scenes ship in the `github.com/nsgo-dev/nsgo-game/pkg/launcher/launcherassets` module, whose `CREDITS.md` gives the author and license of each third-party model.
- **Examples (`demos`)**: Filter curated examples (`Cave Run`, `CryptQuest`, `Starburst`, `SlideGem`, `Lantern 3D`, `Fountain`), launch local examples natively via `go tool nsgo dev`, and step through numbered source walkthroughs linked to offline docs.
- **Templates (`templates`)**: Filter all 27 starter templates from `template/` by category (`2D`, `3D`, `Online`, `Mobile / Portrait`) and scaffold directly into a local directory.
- **Docs (`docs`)**: Browse versioned offline documentation with copyable terminal snippets, on-page outlines, and live Markdown excerpts when `-docs` points to a local docs folder.
- **Game Library (`library`)**: Browse installed, published, and favorited games with download queue controls, update states, and per-game detail pages. Games installed from the Community view are listed from their records under `<gamesDir>/.nsgo-library/` (see `launcher#library-install` in the formats reference) and launch from the library like any other local game.
- **Community (`community`)**: Browse the [awesome-nsgo](https://awesomensgo.dev) showcase of community NSGo apps (App mode) and games (Game mode), filter by platform and native builds, and open a project's detail page. **Clone & Import** runs `git clone --depth 1` and imports the checkout into the workspace. **Download** resolves the project's latest GitHub Release (falling back to recent releases when the latest one has no desktop asset), picks the asset for the host OS and architecture, refuses a body whose length differs from the release or whose digest differs from a published `<asset>.sha256`, and installs `.dmg`, `.zip`, `.tar.gz` / `.tgz`, `.AppImage`, or a bare executable into `gamesDir`. Installer packages (`.msi`, setup `.exe`, `.pkg`, `.deb`, `.rpm`) are not installed. These are third-party binaries that the launcher neither signs nor reviews. On macOS, apps already present in `/Applications` or `~/Applications` open from the showcase.
- **Components (`components`)**: Browse the NSGo component registry (copyable components from `nsgo add -list`), awesome-nsgo UI kits, and modules, filtered by kind (`component`, `ui`, `module`) and surface (`go`, `tsx`), with README detail pages. For a chosen workspace project it scans `nsgo-copy.yaml` records and `go.mod` requires to mark what is installed, and runs `go tool nsgo add`, `remove`, and `diff` against that project.
- **Plugins & Marketplace (`plugins`)**: Browse the decentralized **Marketplace** backed directly by `pkg/tooling/library` (`library.v1`/`library.v2` YAML indexes over HTTPS, loopback HTTP, or local folders), manage official and custom `librarySources` (persisted in `launcher.yaml`), show official, reviewed, and community trust badges, verify Ed25519 publisher signatures and SHA-256 digests (`VerifyInProject` + `Fetch`), atomically install/update/remove asset, editor, and template packs into any workspace Game project (`PlanInstall`/`PlanRemove`, rolling back on failure), install/remove/sync Go plugins via `game plugin add`/`remove`/`sync`, scaffold new declarative `launcher-plugin.yaml` extensions or Go/script plugin modules (`game plugin new`), and manage built-in, official optional, and local plugins with permission consent and typed settings. Active plugins can contribute custom sidebar views (`Views`), command palette actions (`Commands`), Project Detail buttons (`ProjectActions`), bottom status bar indicators (`StatusItems`), extra starter templates (`Templates`), and lifecycle/event hooks (`OnEnable`, `OnDisable`, `OnEvent`). Every text a plugin shows has an optional English variant, used when the launcher is in English and falling back to the default text when empty: `NameEN` and `DescriptionEN` on `Plugin`, `TitleEN` on `PluginView`, `TitleEN` and `SubtitleEN` on `PluginCommand`, `LabelEN` on `PluginProjectAction`, and `LabelEN` and `DescriptionEN` on `PluginSettingField`; a `launcher-plugin.yaml` manifest sets the same variants as `nameEN`, `descriptionEN`, `titleEN`, `subtitleEN` and `labelEN` (see [File Formats](formats.md)). The built-in and catalog plugins carry English text for all of them.
- **Profile (`profile`) and Settings (`settings`)**: Edit developer profile details, switch appearance themes (`light`, `dark`, `system`, also toggleable from the top header bar), switch languages (`zh-CN`, `zh-TW`, `en`, `ja`), configure default build targets, parallel jobs, Kiln viewport defaults, local plugins directory, storage directories, and account connections.

## Keyboard shortcuts

| Shortcut | Action |
| --- | --- |
| `Cmd+K` / `Ctrl+K` | Open or close the Command Palette |
| `Cmd+N` / `Ctrl+N` | Open the New Project dialog |
| `Esc` | Close the active modal, popover, or menu |

## Embedding and configuration

`pkg/launcher` is an experimental Go package (`github.com/nsgo-dev/nsgo-game/pkg/launcher`). Its per-user state is persisted in a strictly validated, deterministic YAML file (`launcher.yaml`, `version: 1`; see [File Formats](formats.md)):

```go
package main

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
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
