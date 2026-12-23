<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: scrivi giochi in Go e distribuisci un unico codice su sei piattaforme" width="100%">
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
  <a href="README.ru.md">Русский</a> |
  <strong>Italiano</strong> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Versione" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Riferimento Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Licenza" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Motore di gioco 2D/3D e toolkit 3D in tempo reale in Go puro per <a href="https://nsgo.dev">NSGo</a> — un solo codice per macOS, iOS, Windows, Linux, Android e Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) disegna il gioco in una vista NSGo mantenendo HUD, menu e dialoghi come viste native NSGo. Ogni pacchetto si importa in modo indipendente usando solo l'API pubblica di NSGo, senza codice C manuale.

[Sito web](https://nsgo.games) · [Documentazione](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Vetrina](https://nsgo.games/showcase/) · [Riferimento API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Funzionalità

- **Go puro, sei destinazioni**: Distribuisci una base di codice su macOS, iOS, Windows, Linux, Android e Web senza `cgo` ([Piattaforme](../../docs/public/en/platforms.md)).
- **Base condivisa 2D e 3D**: Mescola 2D e 3D sullo stesso loop a passo fisso, input, mixer audio, asset e gestione scene.
- **3D oltre i giochi**: Crea scene glTF, PBR e CSG su timeline e renderizza su GPU o headless ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Editor visuale e launcher**: Avvia `go tool game editor` o l'app desktop per modificare scene 2D/3D ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Tutto in YAML testo semplice**: Scene, prefab, materiali, animazioni, tabelle e impostazioni con versione e schema ([Formati](../../docs/public/en/formats.md)).
- **Pronto per agenti IA**: Include `llms.txt`, JSON Schema, ispezione live tramite [`mcp`](../../docs/public/en/mcp.md), diff [`statedump`](../../docs/public/en/statedump.md) e [Agent Skill](../../docs/public/en/agent-skill.md).

## Avvio rapido

Richiede **Go 1.27.5+** e **NSGo `v0.7.0+`** (le build iOS richiedono macOS e Xcode).

```sh
# 1. Crea un nuovo progetto (-template <name> sceglie tra 27 modelli)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Esegui nativamente con hot reload
cd mygame
go tool nsgo dev

# 3. Esegui nel browser (WebAssembly)
go tool nsgo dev -target web
```

Scarica **NSGo Game Editor** autonomo da [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), avvialo da Go o installa la skill:

```sh
# Installa NSGo Game Editor autonomo (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Oppure avvia l'editor direttamente con Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Installa Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Segui [Getting Started](../../docs/public/en/getting-started.md) o il tutorial in 9 capitoli [Star Catcher](../../docs/public/en/tutorial.md).

## Panoramica pacchetti

Importa solo ciò che serve da `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Esplora [nsgo.games/packages](https://nsgo.games/packages/) o [API Stability](../../docs/public/en/stability.md).

| Area | Pacchetti principali |
| --- | --- |
| **Core 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Fisica e IA** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D e rendering** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animazione e FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI e L10n** | `gameui`, `l10n`, `a11y` |
| **Online** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor e strumenti** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Modelli ed esempi

Crea un progetto da 27 modelli (platform 2D, RPG, roguelike, tower defense, RTS, survivors, picchiaduro rollback, co-op in rete, azione 3D, FPS, corse, carte, ritmo, visual novel e altri) con `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Avvia gli esempi con `go tool nsgo dev ./examples/<name>` o nel [Playground](https://nsgo.games/playground/):

| Esempio | Focus | Sorgente |
| --- | --- | --- |
| **Cave Run** | Platform 2D con HUD e menu nativi | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Dungeon top-down su tutte e sei le piattaforme | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter twin-stick con particelle e fisica | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Cambio scena 2D ↔ 3D con glTF e PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Personaggi skinnati, cielo fisico, ombre e particelle GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Gioco con proprio editor di scene e plugin | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Partita headless a passo fisso (`go build`, senza app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentazione

| Argomento | English | 简体中文 |
| --- | --- | --- |
| Panoramica e avvio | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutorial e modelli | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, formati e 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Agenti IA e MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Guide migrazione | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Stabilità e rilascio | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Piattaforme e compatibilità

| `game` | Go | NSGo | Piattaforme di build |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matrice](../../docs/public/en/platforms.md)) |

Le console (Nintendo Switch, PlayStation, Xbox) sono fuori ambito per via di NDA e toolchain C. Vedi [Platform Support](../../docs/public/en/platforms.md) e [Building & Shipping](../../docs/public/en/shipping.md).

## Sviluppo

Leggi [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) e [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) prima di modificare il codice. Esegui i controlli dalla radice:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Segnala bug, proposte e attività pianificate in [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues); la cronologia delle versioni è in [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Sponsor

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Licenza

Distribuito con [licenza Apache-2.0](../../LICENSE). I contributi sono accettati con la stessa licenza.
