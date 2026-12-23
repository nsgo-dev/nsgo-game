<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset=".github/banner/en-light.webp">
    <img src=".github/banner/en-light.webp" alt="NSGo Game: write games in Go, ship one codebase to six build targets" width="100%">
  </picture>
</p>

<p align="center">
  <strong>English</strong> |
  <a href="docs/readme/README.zh-CN.md">简体中文</a> |
  <a href="docs/readme/README.zh-TW.md">繁體中文</a> |
  <a href="docs/readme/README.ja.md">日本語</a> |
  <a href="docs/readme/README.ko.md">한국어</a> |
  <a href="docs/readme/README.es.md">Español</a> |
  <a href="docs/readme/README.fr.md">Français</a> |
  <a href="docs/readme/README.de.md">Deutsch</a> |
  <a href="docs/readme/README.pt.md">Português</a> |
  <a href="docs/readme/README.ru.md">Русский</a> |
  <a href="docs/readme/README.it.md">Italiano</a> |
  <a href="docs/readme/README.vi.md">Tiếng Việt</a> |
  <a href="docs/readme/README.id.md">Bahasa Indonesia</a> |
  <a href="docs/readme/README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  A pure-Go 2D &amp; 3D game engine and real-time 3D toolkit for <a href="https://nsgo.dev">NSGo</a> — ship one codebase across macOS, iOS, Windows, Linux, Android and Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) lets you draw your game in one NSGo view while keeping HUDs, menus, and dialogs as native NSGo views. Every package imports independently using only NSGo's public API with zero hand-written C.

[Website](https://nsgo.games) · [Docs](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Showcase](https://nsgo.games/showcase/) · [API Reference](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Features

- **Pure Go, six build targets**: Ship one codebase to macOS, iOS, Windows, Linux, Android, and Web without `cgo` ([Platform Support](docs/public/en/platforms.md)).
- **Shared 2D & 3D foundation**: Mix 2D and 3D freely on one fixed-step loop, input system, sound mixer, asset pipeline, and scene manager.
- **3D beyond games**: Author glTF, PBR, and CSG scenes on seekable timelines and render on GPU or headless ([scenemodel](docs/public/en/scenemodel.md), [render3d](docs/public/en/render3d.md), [cutscene](docs/public/en/cutscene.md)).
- **Visual scene editor & launcher**: Run `go tool game editor` or install the standalone desktop app for live 2D/3D editing ([Editor](docs/public/en/editor.md), [Launcher](docs/public/en/launcher.md)).
- **Plain-text YAML everything**: Versioned, schema-validated YAML for scenes, prefabs, materials, animations, tables, and settings ([File Formats](docs/public/en/formats.md)).
- **Built for AI coding agents**: Ships `llms.txt`, JSON Schemas, runtime inspection via [`mcp`](docs/public/en/mcp.md), [`statedump`](docs/public/en/statedump.md) diffs, and an [Agent Skill](docs/public/en/agent-skill.md).

## Quick Start

Requires **Go 1.27.5+** and **NSGo `v0.7.0+`** (iOS builds require macOS and Xcode).

```sh
# 1. Create a new project (add -template <name> to pick from 27 templates)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Run natively with hot reload
cd mygame
go tool nsgo dev

# 3. Run in the browser (WebAssembly)
go tool nsgo dev -target web
```

Download the standalone **NSGo Game Editor** from [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), launch it via Go, or install the coding-agent skill:

```sh
# Install the standalone NSGo Game Editor (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Or run the editor directly via Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Install the Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Follow [Getting Started](docs/public/en/getting-started.md) ([中文](docs/public/zh/getting-started.md)) or the 9-chapter [Star Catcher Tutorial](docs/public/en/tutorial.md) ([中文](docs/public/zh/tutorial.md)) to build a complete game.

## Package Overview

Import only what you need from `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Browse the interactive catalog at [nsgo.games/packages](https://nsgo.games/packages/) or check [API Stability](docs/public/en/stability.md).

| Area | Key Packages |
| --- | --- |
| **Core 2D** | `gameloop` ([Loop](docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](docs/public/en/errors.md)), `lfs` ([Git LFS](docs/public/en/assets.md)), `expr` ([Expressions](docs/public/en/expr.md)) |
| **Physics & AI** | `physics` ([2D Rigid](docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Rendering** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](docs/public/en/3d-models-blender.md)) |
| **Animation & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay Kits** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **Online** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor & Tools** | `editor`, `launcher` ([Launcher](docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Templates & Examples

Scaffold a tested starter from 27 templates (2D platformers, RPGs, roguelikes, tower defense, RTS, survivors, rollback versus, networked co-op, 3D action, FPS, racing, cards, rhythm, visual novel, and more) with `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list`. See [Templates](docs/public/en/templates.md).

Run playable samples locally with `go tool nsgo dev ./examples/<name>` or try them in the [Playground](https://nsgo.games/playground/):

| Example | Focus | Source |
| --- | --- | --- |
| **Cave Run** | 2D platformer with native HUD & menus | [`examples/caverun`](examples/caverun/) |
| **Crypt Quest** | Top-down tile dungeon across all six targets | [`examples/cryptquest`](examples/cryptquest/) |
| **Starburst** | Twin-stick arena shooter with particles & physics | [`examples/starburst`](examples/starburst/) |
| **Lantern 3D** | 2D ↔ 3D scene switching with glTF & PBR | [`examples/lantern3d`](examples/lantern3d/) |
| **Showcase 3D** | Skinned characters, physical sky, shadows & GPU particles | [`examples/showcase3d`](examples/showcase3d/) |
| **Field Medic** | Game shipping its own scene editor & plugin | [`examples/fieldmedic`](examples/fieldmedic/) |
| **Dedicated Server** | Headless fixed-step match (`go build`, no NSGo app) | [`examples/dedicatedserver`](examples/dedicatedserver/) |

## Documentation

| Topic | English | 简体中文 |
| --- | --- | --- |
| Overview & Getting Started | [Overview](docs/public/en/index.md) · [Getting Started](docs/public/en/getting-started.md) | [概览](docs/public/zh/index.md) · [快速开始](docs/public/zh/getting-started.md) |
| Tutorial & Templates | [Star Catcher](docs/public/en/tutorial.md) · [Templates](docs/public/en/templates.md) · [CLI](docs/public/en/cli.md) | [教程](docs/public/zh/tutorial.md) · [模板](docs/public/zh/templates.md) · [命令行](docs/public/zh/cli.md) |
| Editor, Formats & 3D | [Editor](docs/public/en/editor.md) · [Formats](docs/public/en/formats.md) · [Schemas](docs/public/en/schemas.md) · [Blender](docs/public/en/3d-models-blender.md) | [编辑器](docs/public/zh/editor.md) · [文件格式](docs/public/zh/formats.md) · [Schema](docs/public/zh/schemas.md) · [Blender](docs/public/zh/3d-models-blender.md) |
| AI Agents & MCP | [MCP](docs/public/en/mcp.md) · [Agent Skill](docs/public/en/agent-skill.md) | [MCP](docs/public/zh/mcp.md) · [智能体技能](docs/public/zh/agent-skill.md) |
| Migration Guides | [Godot](docs/public/en/from-godot.md) · [Unity](docs/public/en/from-unity.md) · [Unreal](docs/public/en/from-unreal.md) · [Ebitengine](docs/public/en/from-ebitengine.md) · [GameMaker](docs/public/en/from-gamemaker.md) · [Construct](docs/public/en/from-construct.md) · [RPG Maker](docs/public/en/from-rpgmaker.md) | [Godot](docs/public/zh/from-godot.md) · [Unity](docs/public/zh/from-unity.md) · [Unreal](docs/public/zh/from-unreal.md) · [Ebitengine](docs/public/zh/from-ebitengine.md) · [GameMaker](docs/public/zh/from-gamemaker.md) · [Construct](docs/public/zh/from-construct.md) · [RPG Maker](docs/public/zh/from-rpgmaker.md) |
| Stability & Shipping | [API Stability](docs/public/en/stability.md) · [Platforms](docs/public/en/platforms.md) · [Shipping](docs/public/en/shipping.md) · [Steam](docs/public/en/steam.md) | [稳定性](docs/public/zh/stability.md) · [平台支持](docs/public/zh/platforms.md) · [构建与发布](docs/public/zh/shipping.md) · [Steam](docs/public/zh/steam.md) |

## Targets & Compatibility

| `game` | Go | NSGo | Build targets |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matrix](docs/public/en/platforms.md)) |

Consoles (Nintendo Switch, PlayStation, Xbox) are out of scope because their SDKs are under NDA and require C toolchains. See [Platform Support](docs/public/en/platforms.md) for experimental targets and [Building & Shipping](docs/public/en/shipping.md) for signing and store packaging.

## Development

Read [ARCHITECTURE.md](ARCHITECTURE.md), [AGENTS.md](AGENTS.md), and [CONTRIBUTING.md](.github/CONTRIBUTING.md) before changing code. Run checks and tests from the repository root:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Track bugs, proposals, and planned work in [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), and release history in [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Sponsors

<a href="https://blacksmith.sh"><img src=".github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## License

Licensed under the [Apache-2.0 License](LICENSE). Contributions are accepted under the same license.
