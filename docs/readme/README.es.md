<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: escribe juegos en Go y publica una sola base de código en seis destinos" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <strong>Español</strong> |
  <a href="README.fr.md">Français</a> |
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Versión" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Referencia Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Licencia" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Motor de juegos 2D/3D y toolkit 3D en tiempo real en Go puro para <a href="https://nsgo.dev">NSGo</a> — una sola base de código para macOS, iOS, Windows, Linux, Android y Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) dibuja tu juego en una vista de NSGo mientras mantiene HUD, menús y diálogos como vistas nativas de NSGo. Cada paquete se importa de forma independiente usando solo la API pública de NSGo y sin código C manual.

[Sitio web](https://nsgo.games) · [Documentación](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Galería](https://nsgo.games/showcase/) · [Referencia API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Características

- **Go puro, seis destinos**: Compila una base de código para macOS, iOS, Windows, Linux, Android y Web sin `cgo` ([Plataformas](../../docs/public/en/platforms.md)).
- **Base compartida 2D y 3D**: Mezcla 2D y 3D sobre un mismo bucle de paso fijo, entrada, mezclador de audio, recursos y escenas.
- **3D más allá de los juegos**: Define escenas glTF, PBR y CSG en líneas de tiempo y renderiza en GPU o sin pantalla ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Editor visual y lanzador**: Ejecuta `go tool game editor` o instala la app de escritorio para editar escenas 2D/3D ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Todo en YAML de texto plano**: Escenas, prefabs, materiales, animaciones, tablas y ajustes con versión y esquema ([Formatos](../../docs/public/en/formats.md)).
- **Diseñado para agentes de IA**: Incluye `llms.txt`, JSON Schemas, inspección en vivo vía [`mcp`](../../docs/public/en/mcp.md), diffs [`statedump`](../../docs/public/en/statedump.md) y [Agent Skill](../../docs/public/en/agent-skill.md).

## Inicio rápido

Requiere **Go 1.27.5+** y **NSGo `v0.7.0+`** (compilar para iOS requiere macOS y Xcode).

```sh
# 1. Crea un proyecto nuevo (usa -template <name> para elegir entre 27 plantillas)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Ejecuta de forma nativa con recarga en caliente
cd mygame
go tool nsgo dev

# 3. Ejecuta en el navegador (WebAssembly)
go tool nsgo dev -target web
```

Descarga el **NSGo Game Editor** independiente desde [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), ejecútalo con Go o instala la skill para agentes:

```sh
# Instalar NSGo Game Editor independiente (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# O ejecutar el editor directamente con Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Instalar Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Sigue [Getting Started](../../docs/public/en/getting-started.md) o el tutorial de 9 capítulos [Star Catcher](../../docs/public/en/tutorial.md) para crear un juego completo.

## Paquetes

Importa solo lo necesario desde `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Explora el catálogo en [nsgo.games/packages](https://nsgo.games/packages/) o revisa [API Stability](../../docs/public/en/stability.md).

| Área | Paquetes principales |
| --- | --- |
| **Núcleo 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Física e IA** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D y renderizado** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animación y FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Jugabilidad** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI y L10n** | `gameui`, `l10n`, `a11y` |
| **En línea** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor y herramientas** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Plantillas y ejemplos

Genera un proyecto desde 27 plantillas (plataformas 2D, RPG, roguelike, tower defense, RTS, survivors, combate con rollback, cooperativo en red, acción 3D, FPS, carreras, cartas, ritmo, novela visual y más) con `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Ejecuta ejemplos locales con `go tool nsgo dev ./examples/<name>` o pruébalos en el [Playground](https://nsgo.games/playground/):

| Ejemplo | Enfoque | Código |
| --- | --- | --- |
| **Cave Run** | Plataformas 2D con HUD y menús nativos | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Mazmorra cenital en los seis destinos | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter twin-stick con partículas y física | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Cambio de escena 2D ↔ 3D con glTF y PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Personajes con skinning, cielo físico, sombras y partículas GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Juego pequeño con su propio editor y plugin | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Partida headless de paso fijo (`go build`, sin app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentación

| Tema | English | 简体中文 |
| --- | --- | --- |
| Visión general e inicio | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutorial y plantillas | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, formatos y 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Agentes de IA y MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Guías de migración | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Estabilidad y publicación | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Destinos y compatibilidad

| `game` | Go | NSGo | Destinos de compilación |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriz](../../docs/public/en/platforms.md)) |

Las consolas (Nintendo Switch, PlayStation, Xbox) quedan fuera de alcance por acuerdos NDA y requisitos de toolchains en C. Consulta [Platform Support](../../docs/public/en/platforms.md) y [Building & Shipping](../../docs/public/en/shipping.md).

## Desarrollo

Lee [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) y [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) antes de editar código. Ejecuta las comprobaciones desde la raíz:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Los errores, propuestas y trabajo planificado se gestionan en [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues) y el historial de versiones en [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Patrocinadores

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Licencia

Distribuido bajo la [Licencia Apache-2.0](../../LICENSE). Las contribuciones se aceptan bajo la misma licencia.
