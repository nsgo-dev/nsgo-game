<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: пишите игры на Go и выпускайте одну кодовую базу на шести платформах" width="100%">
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
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <strong>Русский</strong> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Релиз" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Справочник Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Лицензия" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  2D/3D-движок и 3D-инструментарий реального времени на чистом Go для <a href="https://nsgo.dev">NSGo</a> — единая кодовая база для macOS, iOS, Windows, Linux, Android и Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) рисует игру в одном NSGo-представлении, оставляя HUD, меню и диалоги нативными элементами NSGo. Каждый пакет импортируется независимо через публичный API NSGo без рукописного C.

[Сайт](https://nsgo.games) · [Документация](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Витрина](https://nsgo.games/showcase/) · [Справочник API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Возможности

- **Чистый Go, шесть платформ**: Сборка для macOS, iOS, Windows, Linux, Android и Web без `cgo` ([Платформы](../../docs/public/en/platforms.md)).
- **Единая база 2D и 3D**: Общий цикл с фиксированным шагом, ввод, микшер звука, ассеты и сцены для свободного сочетания 2D и 3D.
- **3D вне игр**: Сцены glTF, PBR и CSG на таймлайнах с рендерингом на GPU или в headless-режиме ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Визуальный редактор и лаунчер**: `go tool game editor` или настольное приложение для 2D/3D-редактирования ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Текстовый YAML для всего**: Версионируемый YAML со схемами для сцен, префабов, материалов, анимаций и настроек ([Форматы](../../docs/public/en/formats.md)).
- **Готов к ИИ-агентам**: `llms.txt`, JSON Schema, инспекция через [`mcp`](../../docs/public/en/mcp.md), диффы [`statedump`](../../docs/public/en/statedump.md) и [Agent Skill](../../docs/public/en/agent-skill.md).

## Быстрый старт

Требуются **Go 1.27.5+** и **NSGo `v0.7.0+`** (для iOS нужны macOS и Xcode).

```sh
# 1. Создать проект (-template <name> для выбора из 27 шаблонов)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Запустить нативно с hot reload
cd mygame
go tool nsgo dev

# 3. Запустить в браузере (WebAssembly)
go tool nsgo dev -target web
```

Скачайте автономный **NSGo Game Editor** с [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), запустите через Go или установите skill:

```sh
# Установить автономный NSGo Game Editor (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Или запустить редактор напрямую через Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Установить Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

См. [Getting Started](../../docs/public/en/getting-started.md) или учебник из 9 глав [Star Catcher](../../docs/public/en/tutorial.md).

## Обзор пакетов

Импортируйте нужное из `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Полный каталог — [nsgo.games/packages](https://nsgo.games/packages/), статус — [API Stability](../../docs/public/en/stability.md).

| Область | Основные пакеты |
| --- | --- |
| **Ядро 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Физика и ИИ** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D и рендер** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Анимация и FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Геймплей** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI и L10n** | `gameui`, `l10n`, `a11y` |
| **Онлайн** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Редактор** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Шаблоны и примеры

Создавайте проекты из 27 шаблонов (2D-платформер, RPG, roguelike, tower defense, RTS, survivors, файтинг с rollback, сетевой кооп, 3D-экшен, FPS, гонки, карты, ритм, визуальная новелла) командой `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Запускайте примеры через `go tool nsgo dev ./examples/<name>` или в [Playground](https://nsgo.games/playground/):

| Пример | Фокус | Исходники |
| --- | --- | --- |
| **Cave Run** | 2D-платформер с нативным HUD и меню | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Подземелье сверху для всех шести платформ | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Twin-stick шутер с частицами и физикой | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Переключение 2D ↔ 3D с glTF и PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Скиннинг, физическое небо, тени и GPU-частицы | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Игра со своим редактором сцен и плагином | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Headless-сервер (`go build`, без NSGo-приложения) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Документация

| Тема | English | 简体中文 |
| --- | --- | --- |
| Обзор и старт | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Учебник и CLI | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Редактор, YAML и 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| ИИ-агенты и MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Миграция | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Стабильность и релиз | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Платформы и совместимость

| `game` | Go | NSGo | Целевые платформы |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([матрица](../../docs/public/en/platforms.md)) |

Консоли (Nintendo Switch, PlayStation, Xbox) не поддерживаются из-за NDA и требований C-тулчейнов. См. [Platform Support](../../docs/public/en/platforms.md) и [Building & Shipping](../../docs/public/en/shipping.md).

## Разработка

Прочтите [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) и [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) перед правками. Проверки из корня репозитория:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Ошибки, предложения и планы ведутся в [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), история версий — в [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Спонсоры

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Лицензия

Распространяется по лицензии [Apache-2.0](../../LICENSE). Вклады принимаются на тех же условиях.
