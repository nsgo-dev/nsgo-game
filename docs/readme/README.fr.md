<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game : écrivez des jeux en Go et déployez une seule base de code sur six cibles" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <a href="README.es.md">Español</a> |
  <strong>Français</strong> |
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Version" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Référence Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Licence" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Moteur de jeu 2D/3D et boîte à outils 3D temps réel en Go pur pour <a href="https://nsgo.dev">NSGo</a> — une seule base de code pour macOS, iOS, Windows, Linux, Android et le Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) dessine votre jeu dans une vue NSGo tout en gardant HUD, menus et dialogues comme vues natives NSGo. Chaque paquet s'importe indépendamment via l'API publique NSGo, sans code C manuel.

[Site web](https://nsgo.games) · [Documentation](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Vitrine](https://nsgo.games/showcase/) · [Référence API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Fonctionnalités

- **Go pur, six cibles** : Déployez une base de code sur macOS, iOS, Windows, Linux, Android et le Web sans `cgo` ([Plateformes](../../docs/public/en/platforms.md)).
- **Base commune 2D & 3D** : Combinez 2D et 3D sur la même boucle à pas fixe, les entrées, le mixeur audio, les ressources et les scènes.
- **3D au-delà des jeux** : Décrivez des scènes glTF, PBR et CSG sur timelines et rendez sur GPU ou sans écran ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Éditeur visuel & lanceur** : Lancez `go tool game editor` ou l'application autonome pour éditer vos scènes 2D/3D ([Éditeur](../../docs/public/en/editor.md), [Lanceur](../../docs/public/en/launcher.md)).
- **Tout en YAML texte brut** : Scènes, préfabs, matériaux, animations, tables et paramètres versionnés et validés ([Formats](../../docs/public/en/formats.md)).
- **Conçu pour les agents IA** : Inclut `llms.txt`, JSON Schemas, inspection via [`mcp`](../../docs/public/en/mcp.md), diffs [`statedump`](../../docs/public/en/statedump.md) et [Agent Skill](../../docs/public/en/agent-skill.md).

## Démarrage rapide

Nécessite **Go 1.27.5+** et **NSGo `v0.7.0+`** (les builds iOS requièrent macOS et Xcode).

```sh
# 1. Créer un projet (ajoutez -template <name> parmi 27 modèles)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Exécuter en natif avec rechargement à chaud
cd mygame
go tool nsgo dev

# 3. Exécuter dans le navigateur (WebAssembly)
go tool nsgo dev -target web
```

Téléchargez **NSGo Game Editor** autonome sur [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), lancez-le via Go ou installez la skill :

```sh
# Installer NSGo Game Editor autonome (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Ou lancer l'éditeur directement via Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Installer Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Suivez [Getting Started](../../docs/public/en/getting-started.md) ou le tutoriel en 9 chapitres [Star Catcher](../../docs/public/en/tutorial.md).

## Paquets

Importez uniquement le nécessaire depuis `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Consultez [nsgo.games/packages](https://nsgo.games/packages/) ou [API Stability](../../docs/public/en/stability.md).

| Domaine | Paquets clés |
| --- | --- |
| **Cœur 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Physique & IA** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & rendu** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animation & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **En ligne** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Éditeur & outils** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Modèles et exemples

Créez un projet depuis 27 modèles (plateforme 2D, RPG, roguelike, tower defense, RTS, survivors, combat rollback, coop réseau, action 3D, FPS, course, cartes, rythme, visual novel…) via `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Exécutez les exemples avec `go tool nsgo dev ./examples/<name>` ou dans le [Playground](https://nsgo.games/playground/) :

| Exemple | Objectif | Source |
| --- | --- | --- |
| **Cave Run** | Plateforme 2D avec HUD et menus natifs | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Donjon vu du dessus sur les six cibles | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter twin-stick avec particules et physique | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Transition 2D ↔ 3D avec glTF et PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Personnages skinnés, ciel physique, ombres et particules GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Jeu livré avec son propre éditeur et plugin | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Serveur headless à pas fixe (`go build`, sans app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentation

| Sujet | English | 简体中文 |
| --- | --- | --- |
| Vue d'ensemble et démarrage | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutoriel et modèles | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Éditeur, formats et 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Agents IA et MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Guides de migration | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Stabilité et distribution | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Cibles et compatibilité

| `game` | Go | NSGo | Cibles de build |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matrice](../../docs/public/en/platforms.md)) |

Les consoles (Nintendo Switch, PlayStation, Xbox) sont hors périmètre en raison des SDK sous NDA et des toolchains C. Voir [Platform Support](../../docs/public/en/platforms.md) et [Building & Shipping](../../docs/public/en/shipping.md).

## Développement

Lisez [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) et [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) avant de modifier le code. Exécutez les vérifications à la racine :

```sh
go tool nsgo check
go tool nsgo test ./...
```

Suivez bugs, propositions et travaux prévus dans [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), et l'historique des versions dans [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Sponsors

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Licence

Distribué sous [licence Apache-2.0](../../LICENSE). Les contributions sont acceptées sous la même licence.
