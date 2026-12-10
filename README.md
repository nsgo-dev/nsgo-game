<h1 align="center">
  <img src=".github/banner.webp" alt="NSGo Game: write games in Go, ship one codebase to six build targets" width="100%">
</h1>

<p align="center">
  <strong>English</strong> |
  <a href=".github/readme/README.zh-CN.md">简体中文</a> |
  <a href=".github/readme/README.zh-TW.md">繁體中文</a> |
  <a href=".github/readme/README.ja.md">日本語</a> |
  <a href=".github/readme/README.ko.md">한국어</a> |
  <a href=".github/readme/README.es.md">Español</a> |
  <a href=".github/readme/README.fr.md">Français</a> |
  <a href=".github/readme/README.de.md">Deutsch</a> |
  <a href=".github/readme/README.pt.md">Português</a> |
  <a href=".github/readme/README.ru.md">Русский</a> |
  <a href=".github/readme/README.it.md">Italiano</a> |
  <a href=".github/readme/README.vi.md">Tiếng Việt</a> |
  <a href=".github/readme/README.id.md">Bahasa Indonesia</a> |
  <a href=".github/readme/README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>A pure-Go 2D &amp; 3D game engine and real-time 3D toolkit for <a href="https://nsgo.dev">NSGo</a> — one codebase across macOS, iOS, Windows, Linux, Android and Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Website</a> ·
  <a href="https://nsgo.games/docs/">Docs</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Showcase</a> ·
  <a href="https://nsgo.games/docs/api/">API Reference</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) adds everything you need to build and ship complete 2D and 3D games in [NSGo](https://github.com/nsgo-dev/nsgo) apps—using pure Go with zero hand-written C.

Your game draws into one NSGo view (`Canvas`, pixel buffer, shader, or GPU view) while its HUD, pause screens, dialogues and settings remain ordinary native NSGo views with native typography, input methods and accessibility. Every package imports independently and uses only NSGo's public API, so an app that does not import a package links none of it.

## Highlights

- **Pure Go, six build targets**: Ship one Go codebase to **macOS, iOS, Windows, Linux, Android and Web**—zero hand-written C or `cgo` ([Platform Support](docs/en/platforms.md)).
- **Drawn game, native UI**: Render your world at 60 fps or display refresh rate in a single view while keeping scores, menus and dialogs native NSGo views.
- **2D & 3D on one shared foundation**: Fixed-step `gameloop.Loop`, input actions, sound mixer, assets, saves and scene transitions are shared between 2D and 3D—mix both freely in one game.
- **3D beyond games**: Describe 3D scenes in text files with primitives, glTF models and CSG solids, play them on seekable cutscene timelines, and render them on the GPU or headless without a window—the same packages drive tools such as [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](docs/en/scenemodel.md), [render3d](docs/en/render3d.md), [cutscene](docs/en/cutscene.md)).
- **Visual 2D & 3D scene editor**: Run `go tool game editor` for a live viewport, scene hierarchy, inspector, transform gizmos, asset browser and Go plugin API ([Editor Guide](docs/en/editor.md)).
- **Plain-text YAML everything**: Scenes, prefabs, materials, animations, data tables, bullet patterns, quests, input maps and project settings are versioned, schema-validated YAML—clean to review in Git and easy for both humans and AI agents to edit ([File Formats](docs/en/formats.md)).
- **Built for AI coding agents**: Ships `llms.txt` / `llms-full.txt`, JSON Schemas, runtime scene inspection via [`game/mcp`](docs/en/mcp.md), deterministic [`statedump`](docs/en/statedump.md) diffs and an installable [Agent Skill](docs/en/agent-skill.md).
- **141 modular packages & 27 starter templates**: From sprites, tilemaps and rigid-body physics to glTF PBR rendering, dedicated servers and self-hosted leaderboards—every package documented and marked `stable` or `experimental` ([API Stability](docs/en/stability.md)).

## Quick Start

Requires **Go 1.27+** and **NSGo `v0.4.0+`** (iOS builds require macOS and Xcode).

```sh
# 1. Create a new game project (add -template <name> to pick from 27 templates)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Run natively with hot reload on save
cd mygame
go tool nsgo dev

# 3. Run in the browser (WebAssembly)
go tool nsgo dev -target web
```

Or download the standalone desktop **NSGo Game Editor** from [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; requires **Go 1.27+** from [go.dev/dl](https://go.dev/dl/) to create projects, play games, and build exports), launch it from Go, or install the coding-agent skill:

```sh
# Install the standalone NSGo Game Editor (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Or run the scene editor directly via Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Install the Agent Skill for coding agents
bunx skills add nsgo-dev/game
```

See [Getting Started](docs/en/getting-started.md) ([中文](docs/zh/getting-started.md)) for the full walkthrough, or follow the 9-chapter [Tutorial: Star Catcher](docs/en/tutorial.md) ([中文](docs/zh/tutorial.md)) from an empty project to a shipped game.

## Package Overview

Import only what you need from `github.com/nsgo-dev/game`. Browse the full interactive catalog of all 141 packages at [nsgo.games/packages](https://nsgo.games/packages/) or check [API Stability](docs/en/stability.md) ([中文](docs/zh/stability.md)).

| Area | Key Packages |
| --- | --- |
| **Core 2D** | `gameloop` ([Loop](docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](docs/en/errors.md)), `lfs` ([Git LFS pointers](docs/en/assets.md#git-lfs-pointers)), `expr` ([Expressions](docs/en/expr.md)) |
| **Physics & Navigation** | `physics` ([2D Rigid](docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Rendering** | `math3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender Guide](docs/en/3d-models-blender.md)) |
| **Animation & Visual FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay & Genre Kits** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, L10n & Accessibility** | `gameui`, `l10n`, `a11y` |
| **Multiplayer & Online** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, Tooling & Testing** | `editor`, `launcher` ([Launcher](docs/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Starter Templates

Scaffold a working, tested game from any of 27 templates with `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (or `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Run `go run github.com/nsgo-dev/game/cmd/game@latest new -list` or read [Templates](docs/en/templates.md) ([中文](docs/zh/templates.md)) for details.

| 2D Templates | Description | 3D & Specialty Templates | Description |
| --- | --- | --- | --- |
| `starter` | Minimal tap-to-score 2D starter (default) | `action3d` | Third-person 3D action adventure with orbit camera & blended animations |
| `platformer2d` | Side-scrolling platformer with coyote time, jump buffer & rooms | `fps3d` | First-person 3D shooter arena with hitscan/projectile weapons & AI waves |
| `rpg2d` | Top-down RPG with branching dialogue, inventory, quests & saves | `racing3d` | 3D raycast-car circuit racer with rivals, checkpoints & best-lap ghost |
| `roguelike2d` | Seeded 5-floor turn-based roguelike with BSP caves & loot tables | `fighting2d` | 1v1 2D fighter with motion inputs, combos, frame data & CPU opponent |
| `towerdefense2d` | Upgradeable towers, YAML enemy waves, economy & lives | `cards2d` | Drag-and-drop single-player card game with YAML deck & deals |
| `rts2d` | Real-time strategy skirmish with fog of war, flow fields & control groups | `puzzle2d` | Grid sliding puzzle with YAML levels, undo/redo & star ratings |
| `shmup2d` | Vertical shooter with YAML bullet patterns, waves & 3-phase boss | `rhythm` | 4-lane rhythm game with beat maps, audio clock & latency calibration |
| `idle` | Generators, upgrades, big numbers, offline progress & prestige | `visualnovel` | Branching Yarn Spinner visual novel with backlog, saves & EN/中文 |
| `coop2d` | Networked co-op rooms: room codes, invite links, an authoritative tick over WebSocket, an arena with a shared objective, rejoin after a reload, revive in reach & respawn, and a dedicated server mode | `league2d` | Arcade score-chaser with guest accounts, all-time & weekly self-hosted boards, offline best & a `-serve` mode |
| `survivors2d` | Survivors-like with a 10-minute horde, auto-firing weapons, evolutions & a 1500-enemy benchmark | | |
| `physics2d` | Slingshot physics puzzle: breakable wood, stone & glass stacks, snapping ropes & hinges, 12 YAML levels with stars | `metroidvania2d` | Twelve rooms in two areas with ability gates, double jump, dash, save points & a world map |
| `versus2d` | Online 1v1 duel with rollback netcode, room codes & invite links over a relay the game serves, rematches & local versus | | |

## Playable Examples

Try the examples directly in your browser in the [Playground](https://nsgo.games/playground/) or run them locally with `go tool nsgo dev ./examples/<name>`.

| Example | Genre / Focus | Source |
| --- | --- | --- |
| **Cave Run** | Side-scrolling 2D platformer with native HUD & menus | [`examples/caverun`](examples/caverun/) |
| **Crypt Quest** | Top-down tile dungeon adventure across all six targets | [`examples/cryptquest`](examples/cryptquest/) |
| **Starburst** | Twin-stick arena shooter with particles, physics & input | [`examples/starburst`](examples/starburst/) |
| **Fountain** | Particle stress test maintaining 5,000 live particles | [`examples/fountain`](examples/fountain/) |
| **Slide Gem** | Touch-first 6×6 sliding match-3 with zero external assets | [`examples/slidegem`](examples/slidegem/) |
| **Lantern 3D** | 2D ↔ 3D scene switching with glTF diorama, PBR lighting & shared input/audio | [`examples/lantern3d`](examples/lantern3d/) |
| **Showcase 3D** | Town square at sunset in Kenney CC0 art: skinned characters, physical sky with a time of day, shadows, fog, GPU particles and a recordable attract mode | [`examples/showcase3d`](examples/showcase3d/) |
| **Field Medic** | Small game shipping its own scene editor and editor plugin | [`examples/fieldmedic`](examples/fieldmedic/) |
| **Star Catcher** | Complete 9-chapter step-by-step tutorial game | [`examples/tutorial`](examples/tutorial/) |
| **Observatory** | Two-character visual novel scene with choices, backlog, auto and skip | [`examples/observatory`](examples/observatory/) |
| **Dedicated Server** | Fixed-step match in a plain Go process, no NSGo app or cgo (`go build`, not `nsgo dev`) | [`examples/dedicatedserver`](examples/dedicatedserver/) |

## Documentation

| Topic | English | 简体中文 |
| --- | --- | --- |
| Overview & Architecture | [Overview](docs/en/index.md) | [概览](docs/zh/index.md) |
| Installation & First Game | [Getting Started](docs/en/getting-started.md) | [快速开始](docs/zh/getting-started.md) |
| 9-Chapter Walkthrough | [Tutorial: Star Catcher](docs/en/tutorial.md) | [教程：Star Catcher](docs/zh/tutorial.md) |
| Visual Scene Editor & Launcher | [Scene Editor](docs/en/editor.md) · [Launcher](docs/en/launcher.md) | [场景编辑器](docs/zh/editor.md) · [启动器](docs/zh/launcher.md) |
| Plain-Text YAML Formats & Schemas | [File Formats](docs/en/formats.md) · [Schemas](docs/en/schemas.md) | [文件格式](docs/zh/formats.md) · [Schema](docs/zh/schemas.md) |
| Starter Templates & CLI | [Templates](docs/en/templates.md) · [CLI](docs/en/cli.md) | [模板](docs/zh/templates.md) · [命令行](docs/zh/cli.md) |
| 3D & Blender Pipeline | [3D Models from Blender](docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](docs/zh/3d-models-blender.md) |
| AI Agents & MCP | [MCP](docs/en/mcp.md) · [Agent Skill](docs/en/agent-skill.md) | [MCP](docs/zh/mcp.md) · [智能体技能](docs/zh/agent-skill.md) |
| Migrating from Another Engine | [Godot](docs/en/from-godot.md) · [Unity](docs/en/from-unity.md) · [Unreal Engine](docs/en/from-unreal.md) · [Ebitengine](docs/en/from-ebitengine.md) · [GameMaker](docs/en/from-gamemaker.md) · [Construct](docs/en/from-construct.md) · [RPG Maker](docs/en/from-rpgmaker.md) | [Godot](docs/zh/from-godot.md) · [Unity](docs/zh/from-unity.md) · [Unreal Engine](docs/zh/from-unreal.md) · [Ebitengine](docs/zh/from-ebitengine.md) · [GameMaker](docs/zh/from-gamemaker.md) · [Construct](docs/zh/from-construct.md) · [RPG Maker](docs/zh/from-rpgmaker.md) |
| API Stability, Platforms & Shipping | [API Stability](docs/en/stability.md) · [Platform Support](docs/en/platforms.md) · [Building & Shipping](docs/en/shipping.md) · [Shipping on Steam](docs/en/steam.md) | [API 稳定性](docs/zh/stability.md) · [平台支持](docs/zh/platforms.md) · [构建与发布](docs/zh/shipping.md) · [发布到 Steam](docs/zh/steam.md) |

## Repository Layout

```text
game/
├─ go.mod / go.work     Go module github.com/nsgo-dev/game (no Go files at root; library packages live under pkg/)
├─ apps/                standalone applications and service daemons (editor, launcher, website, accountsd, analyticsd, cloudsaved, economyd, leaderboardd)
├─ cmd/                 CLI binaries shipped to users (game, nsgo-game)
├─ internal/            helpers shared across subtrees, the CLI implementation, repo-only libraries, repo-wide checks and the sizeprobe CI fixture
├─ pkg/                 library packages (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           online services and netplay
│  ├─ tooling/          build and dev-time tooling that a release build does not link
│  └─ editor/           the scene editor (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            27 Go-module starter templates for game new / nsgo init
├─ examples/            playable sample games, the dedicated server and visual-novel samples, and the 9-chapter tutorial
├─ library/             shared asset, plugin and template library index
├─ skills/              Agent Skills package (bunx skills add nsgo-dev/game)
├─ docs/                bilingual site documentation (en/ and zh/) and editor design artboards (docs/design/editor/)
├─ tools/               contributor tooling module (changelog, agenteval, gameschema, gameapi, pixelfxref) and benchmarks/size budgets (tools/benchmarks/)
└─ .github/changelog.d/ release changelog fragments
```

## Targets & Compatibility

| `game` | Go | NSGo | Build targets |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([feature matrix](docs/en/platforms.md)) |

Feature support and CI test coverage differ by target—see [Platform Support](docs/en/platforms.md) ([中文](docs/zh/platforms.md)) for the per-feature matrix, experimental targets (HarmonyOS, tvOS, watchOS and mini programs) and upstream gap links. Consoles (Nintendo Switch, PlayStation and Xbox) are out of scope: their SDKs are under NDA and require C toolchains, whereas NSGo and this repository are pure Go with no hand-written C. See [Building and Shipping](docs/en/shipping.md) for signing, notarization, store packaging and cross-target `nsgo check`.

## Contributing & License

Contributions are welcome—see [CONTRIBUTING.md](.github/CONTRIBUTING.md) for local test commands, cross-target checks, coding conventions and pull request guidelines.

Licensed under the [Apache-2.0 License](LICENSE).
