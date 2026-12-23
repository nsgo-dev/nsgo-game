<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: escreva jogos em Go e publique uma única base de código em seis destinos" width="100%">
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
  <strong>Português</strong> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Versão" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Referência Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Licença" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Motor de jogos 2D/3D e toolkit 3D em tempo real em Go puro para <a href="https://nsgo.dev">NSGo</a> — uma base de código para macOS, iOS, Windows, Linux, Android e Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) desenha o jogo em uma view NSGo enquanto mantém HUD, menus e diálogos como views nativas NSGo. Cada pacote é importado de forma independente usando apenas a API pública do NSGo, sem C manual.

[Site](https://nsgo.games) · [Documentação](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Vitrine](https://nsgo.games/showcase/) · [Referência API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Recursos

- **Go puro, seis destinos**: Publique uma base de código para macOS, iOS, Windows, Linux, Android e Web sem `cgo` ([Plataformas](../../docs/public/en/platforms.md)).
- **Base compartilhada 2D e 3D**: Misture 2D e 3D sobre um mesmo loop de passo fixo, entrada, mixer de áudio, assets e cenas.
- **3D além de jogos**: Crie cenas glTF, PBR e CSG em linhas do tempo e renderize em GPU ou headless ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Editor visual e launcher**: Execute `go tool game editor` ou instale o app desktop para editar cenas 2D/3D ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Tudo em YAML texto puro**: Cenas, prefabs, materiais, animações, tabelas e configurações com versão e schema ([Formatos](../../docs/public/en/formats.md)).
- **Feito para agentes de IA**: Inclui `llms.txt`, JSON Schemas, inspeção via [`mcp`](../../docs/public/en/mcp.md), diffs [`statedump`](../../docs/public/en/statedump.md) e [Agent Skill](../../docs/public/en/agent-skill.md).

## Início rápido

Requer **Go 1.27.5+** e **NSGo `v0.7.0+`** (builds iOS exigem macOS e Xcode).

```sh
# 1. Criar novo projeto (-template <name> escolhe entre 27 modelos)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Executar nativamente com hot reload
cd mygame
go tool nsgo dev

# 3. Executar no navegador (WebAssembly)
go tool nsgo dev -target web
```

Baixe o **NSGo Game Editor** independente em [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), inicie via Go ou instale a skill:

```sh
# Instalar NSGo Game Editor independente (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Ou executar o editor diretamente via Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Instalar Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Veja [Getting Started](../../docs/public/en/getting-started.md) ou o tutorial em 9 capítulos [Star Catcher](../../docs/public/en/tutorial.md).

## Pacotes

Importe apenas o que precisar de `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Explore [nsgo.games/packages](https://nsgo.games/packages/) ou [API Stability](../../docs/public/en/stability.md).

| Área | Pacotes principais |
| --- | --- |
| **Núcleo 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Física e IA** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D e render** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animação e FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI e L10n** | `gameui`, `l10n`, `a11y` |
| **Online** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor e ferramentas** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Modelos e exemplos

Crie um projeto a partir de 27 modelos (plataforma 2D, RPG, roguelike, tower defense, RTS, survivors, luta com rollback, co-op em rede, ação 3D, FPS, corrida, cartas, ritmo, visual novel e mais) com `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Execute exemplos com `go tool nsgo dev ./examples/<name>` ou no [Playground](https://nsgo.games/playground/):

| Exemplo | Foco | Código |
| --- | --- | --- |
| **Cave Run** | Plataforma 2D com HUD e menus nativos | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Masmorra top-down nos seis destinos | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter twin-stick com partículas e física | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Troca de cena 2D ↔ 3D com glTF e PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Personagens com skinning, céu físico, sombras e partículas GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Jogo com seu próprio editor de cenas e plugin | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Partida headless de passo fixo (`go build`, sem app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentação

| Tópico | English | 简体中文 |
| --- | --- | --- |
| Visão geral e início | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutorial e modelos | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, formatos e 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Agentes de IA e MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Guias de migração | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Estabilidade e publicação | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Destinos e compatibilidade

| `game` | Go | NSGo | Destinos de build |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriz](../../docs/public/en/platforms.md)) |

Consoles (Nintendo Switch, PlayStation, Xbox) estão fora de escopo por SDKs sob NDA e toolchains C. Veja [Platform Support](../../docs/public/en/platforms.md) e [Building & Shipping](../../docs/public/en/shipping.md).

## Desenvolvimento

Leia [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) e [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) antes de alterar código. Execute verificações na raiz:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Acompanhe bugs, propostas e planos em [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), e o histórico de versões em [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Patrocinadores

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Licença

Licenciado sob a [Licença Apache-2.0](../../LICENSE). Contribuições são aceitas sob a mesma licença.
