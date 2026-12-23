<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: Spiele in Go schreiben, eine Codebasis für sechs Ziele ausliefern" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <a href="README.es.md">Español</a> |
  <a href="README.fr.md">Français</a> |
  <strong>Deutsch</strong> |
  <a href="README.pt.md">Português</a> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go-Referenz" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Lizenz" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Eine reine Go-2D/3D-Game-Engine und Echtzeit-3D-Toolkit für <a href="https://nsgo.dev">NSGo</a> — eine Codebasis für macOS, iOS, Windows, Linux, Android und Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) rendert dein Spiel in einer NSGo-Ansicht, während HUD, Menüs und Dialoge native NSGo-Ansichten bleiben. Jedes Paket lässt sich unabhängig importieren und nutzt ohne handgeschriebenes C nur die öffentliche NSGo-API.

[Website](https://nsgo.games) · [Dokumentation](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Showcase](https://nsgo.games/showcase/) · [API-Referenz](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Funktionen

- **Reines Go, sechs Ziele**: Eine Codebasis für macOS, iOS, Windows, Linux, Android und Web ohne `cgo` ([Plattformen](../../docs/public/en/platforms.md)).
- **Gemeinsame 2D- & 3D-Basis**: Kombiniere 2D und 3D auf einer Fixed-Step-Schleife mit Eingabe, Audiomixer, Assets und Szenen.
- **3D über Spiele hinaus**: Beschreibe glTF-, PBR- und CSG-Szenen auf Timelines und rendere auf GPU oder headless ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Visueller Editor & Launcher**: Starte `go tool game editor` oder die Desktop-App für Live-2D/3D-Bearbeitung ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Alles als Klartext-YAML**: Versioniertes, Schema-validiertes YAML für Szenen, Prefabs, Materialien, Animationen und Einstellungen ([Formate](../../docs/public/en/formats.md)).
- **Für KI-Coding-Agenten**: Enthält `llms.txt`, JSON Schemas, Live-Inspektion über [`mcp`](../../docs/public/en/mcp.md), [`statedump`](../../docs/public/en/statedump.md)-Diffs und [Agent Skill](../../docs/public/en/agent-skill.md).

## Schnellstart

Erfordert **Go 1.27.5+** und **NSGo `v0.7.0+`** (iOS-Builds erfordern macOS und Xcode).

```sh
# 1. Neues Projekt erstellen (-template <name> wählt aus 27 Vorlagen)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Nativ mit Hot-Reload starten
cd mygame
go tool nsgo dev

# 3. Im Browser starten (WebAssembly)
go tool nsgo dev -target web
```

Lade den eigenständigen **NSGo Game Editor** von [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), starte ihn per Go oder installiere den Agent Skill:

```sh
# Eigenständigen NSGo Game Editor installieren (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Oder Editor direkt über Go starten
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Agent Skill installieren
bunx skills add nsgo-dev/nsgo-game
```

Siehe [Getting Started](../../docs/public/en/getting-started.md) oder das 9-Kapitel-Tutorial [Star Catcher](../../docs/public/en/tutorial.md).

## Paketübersicht

Importiere nur benötigte Pakete aus `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Siehe [nsgo.games/packages](https://nsgo.games/packages/) oder [API Stability](../../docs/public/en/stability.md).

| Bereich | Wichtige Pakete |
| --- | --- |
| **Kern 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Physik & KI** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Rendering** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animation & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **Online** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor & Tools** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Vorlagen und Beispiele

Erstelle Starter aus 27 Vorlagen (2D-Platformer, RPG, Roguelike, Tower Defense, RTS, Survivors, Rollback-Versus, Netzwerk-Co-op, 3D-Action, FPS, Racing, Karten, Rhythmus, Visual Novel u. a.) mit `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Starte Beispiele lokal mit `go tool nsgo dev ./examples/<name>` oder im [Playground](https://nsgo.games/playground/):

| Beispiel | Fokus | Quelle |
| --- | --- | --- |
| **Cave Run** | 2D-Platformer mit nativem HUD & Menüs | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Top-Down-Dungeon für alle sechs Ziele | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Twin-Stick-Shooter mit Partikeln & Physik | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | 2D ↔ 3D-Szenenwechsel mit glTF & PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Skinned-Charaktere, physischer Himmel, Schatten & GPU-Partikel | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Spiel mit eigenem Szeneneditor & Plugin | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Headless-Fixed-Step-Server (`go build`, ohne NSGo-App) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Dokumentation

| Thema | English | 简体中文 |
| --- | --- | --- |
| Übersicht & Einstieg | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutorial & Vorlagen | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, Formate & 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| KI-Agenten & MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Migrationsleitfäden | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Stabilität & Auslieferung | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Ziele und Kompatibilität

| `game` | Go | NSGo | Build-Ziele |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([Matrix](../../docs/public/en/platforms.md)) |

Konsolen (Nintendo Switch, PlayStation, Xbox) liegen aufgrund von NDA-SDKs und C-Toolchains außerhalb des Umfangs. Siehe [Platform Support](../../docs/public/en/platforms.md) und [Building & Shipping](../../docs/public/en/shipping.md).

## Entwicklung

Lies [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) und [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) vor Codeänderungen. Führe Prüfungen und Tests im Projektstamm aus:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Fehler, Vorschläge und geplante Arbeit werden in [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues) verfolgt, die Release-Historie in [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Sponsoren

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Lizenz

Lizenziert unter der [Apache-2.0-Lizenz](../../LICENSE). Beiträge werden unter derselben Lizenz angenommen.
