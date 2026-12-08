<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game : écrivez vos jeux en Go et livrez une seule base de code sur six cibles de build" width="100%">
</h1>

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
  <strong>Un moteur de jeu 2D et 3D et une boîte à outils 3D temps réel entièrement en Go pour <a href="https://nsgo.dev">NSGo</a> : une seule base de code pour macOS, iOS, Windows, Linux, Android et le Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Site web</a> ·
  <a href="https://nsgo.games/docs/">Documentation</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Vitrine</a> ·
  <a href="https://nsgo.games/docs/api/">Référence de l'API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) apporte tout ce qu'il faut pour développer et publier des jeux 2D et 3D complets dans des applications [NSGo](https://github.com/nsgo-dev/nsgo), en Go pur et sans aucune ligne de C écrite à la main.

Le jeu dessine dans une seule vue NSGo (`Canvas`, tampon de pixels, shader ou vue GPU), tandis que le HUD, les écrans de pause, les dialogues et les réglages restent des vues NSGo natives ordinaires, avec la typographie, les méthodes de saisie et l'accessibilité natives. Chaque paquet s'importe indépendamment et n'utilise que l'API publique de NSGo : une application qui n'importe pas un paquet n'en lie rien.

## Points forts

- **Go pur, six cibles de build** : livrez une seule base de code Go sur **macOS, iOS, Windows, Linux, Android et le Web**, sans C écrit à la main ni `cgo` ([Plateformes prises en charge](../../docs/en/platforms.md)).
- **Jeu dessiné, interface native** : affichez votre monde à 60 fps ou à la fréquence de rafraîchissement de l'écran dans une seule vue, tandis que scores, menus et dialogues restent des vues NSGo natives.
- **2D et 3D sur un socle commun** : la `gameloop.Loop` à pas fixe, les actions d'entrée, le mixeur audio, les ressources, les sauvegardes et les transitions de scène sont partagés entre 2D et 3D ; mélangez librement les deux dans un même jeu.
- **La 3D au-delà du jeu** : décrivez des scènes 3D dans des fichiers texte avec des primitives, des modèles glTF et des solides CSG, jouez-les sur des timelines de cinématiques navigables et rendez-les sur le GPU ou sans fenêtre (headless) ; les mêmes paquets font tourner des outils comme [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Éditeur visuel de scènes 2D et 3D** : lancez `go tool game editor` pour disposer d'un viewport en direct, de la hiérarchie de scène, d'un inspecteur, de gizmos de transformation, d'un navigateur de ressources et d'une API de plugins en Go ([Guide de l'éditeur](../../docs/en/editor.md)).
- **Tout en YAML texte brut** : scènes, prefabs, matériaux, animations, tables de données, motifs de projectiles, quêtes, mappages d'entrée et paramètres du projet sont du YAML versionné et validé par schéma, facile à relire dans Git et à modifier, aussi bien par des humains que par des agents IA ([Formats de fichiers](../../docs/en/formats.md)).
- **Conçu pour les agents de code IA** : fournit `llms.txt` / `llms-full.txt`, des JSON Schemas, l'inspection des scènes à l'exécution via [`game/mcp`](../../docs/en/mcp.md), des diffs déterministes avec [`statedump`](../../docs/en/statedump.md) et une [Agent Skill](../../docs/en/agent-skill.md) installable.
- **141 paquets modulaires et 23 templates de départ** : des sprites, tilemaps et de la physique des corps rigides jusqu'au rendu PBR glTF, aux serveurs dédiés et aux classements auto-hébergés ; chaque paquet est documenté et marqué `stable` ou `experimental` ([Stabilité de l'API](../../docs/en/stability.md)).

## Démarrage rapide

Nécessite **Go 1.27+** et **NSGo `v0.4.0+`** (les builds iOS nécessitent macOS et Xcode).

```sh
# 1. Créer un nouveau projet de jeu (ajoutez -template <name> pour choisir parmi 17 genres)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Lancer en natif avec rechargement à chaud à l'enregistrement
cd mygame
go tool nsgo dev

# 3. Lancer dans le navigateur (WebAssembly)
go tool nsgo dev -target web
```

Vous pouvez aussi télécharger le **NSGo Game Editor** de bureau autonome depuis [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz` ; nécessite **Go 1.27+** depuis [go.dev/dl](https://go.dev/dl/) pour créer des projets, jouer et produire des exports), le lancer depuis Go, ou installer la skill pour agents de code :

```sh
# Installer le NSGo Game Editor autonome (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Ou lancer l'éditeur de scènes directement via Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Installer l'Agent Skill pour les agents de code
bunx skills add nsgo-dev/game
```

Consultez [Prise en main](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) pour le guide complet, ou suivez le [Tutoriel : Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) en 9 chapitres, d'un projet vide jusqu'à un jeu publié.

## Aperçu des paquets

N'importez de `github.com/nsgo-dev/game` que ce dont vous avez besoin. Parcourez le catalogue interactif complet des 141 paquets sur [nsgo.games/packages](https://nsgo.games/packages/) ou consultez [Stabilité de l'API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Domaine | Paquets principaux |
| --- | --- |
| **Cœur 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Erreurs](../../docs/en/errors.md)) |
| **Physique et navigation** | `physics` ([Corps rigides 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D et rendu** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Guide Blender](../../docs/en/3d-models-blender.md)) |
| **Animation et effets visuels** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay et kits par genre** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **Interface, localisation et accessibilité** | `gameui`, `l10n`, `a11y` |
| **Multijoueur et services en ligne** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Éditeur, outillage et tests** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Templates de départ

Générez un jeu fonctionnel et testé dans l'un des 17 genres avec `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (ou `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Lancez `go run github.com/nsgo-dev/game/cmd/game@latest new -list` ou lisez [Templates](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) pour plus de détails.

| Templates 2D | Description | Templates 3D et spécialisés | Description |
| --- | --- | --- | --- |
| `starter` | Base 2D minimale : touchez pour marquer des points (par défaut) | `action3d` | Aventure d'action 3D à la troisième personne avec caméra orbitale et animations fondues |
| `platformer2d` | Jeu de plateforme à défilement horizontal avec coyote time, tampon de saut et salles | `fps3d` | FPS 3D en arène avec armes hitscan/à projectiles et vagues d'IA |
| `rpg2d` | RPG en vue de dessus avec dialogues à embranchements, inventaire, quêtes et sauvegardes | `racing3d` | Course sur circuit 3D avec voitures à raycast, rivaux, points de passage et fantôme du meilleur tour |
| `roguelike2d` | Roguelike au tour par tour sur 5 étages, à graine, avec grottes BSP et tables de butin | `fighting2d` | Jeu de combat 2D en 1 contre 1 avec manipulations, combos, frame data et adversaire contrôlé par l'ordinateur |
| `towerdefense2d` | Tours améliorables, vagues d'ennemis en YAML, économie et vies | `cards2d` | Jeu de cartes solo en glisser-déposer avec deck en YAML et distributions |
| `rts2d` | Escarmouche de stratégie en temps réel avec brouillard de guerre, flow fields et groupes de contrôle | `puzzle2d` | Puzzle à glissement sur grille avec niveaux en YAML, annuler/rétablir et notes en étoiles |
| `shmup2d` | Shoot'em up vertical avec motifs de projectiles en YAML, vagues et boss en 3 phases | `rhythm` | Jeu de rythme à 4 pistes avec beatmaps, horloge audio et calibrage de la latence |
| `idle` | Générateurs, améliorations, grands nombres, progression hors ligne et prestige | `visualnovel` | Visual novel à embranchements avec Yarn Spinner, historique, sauvegardes et EN/中文 |
| `coop2d` | Règles de salle coopérative faisant autorité : codes de salle, liens d'invitation, reconnexion, réanimation et réapparition (pas encore de couche transport) | | |
| `versus2d` | Duel en ligne en 1 contre 1 avec netcode à rollback, codes de salle et liens d'invitation via un relais que le jeu sert lui-même, revanches et versus local | | |

## Exemples jouables

Essayez les exemples directement dans votre navigateur dans le [Playground](https://nsgo.games/playground/) ou lancez-les en local avec `go tool nsgo dev ./examples/<name>`.

| Exemple | Genre / sujet | Source |
| --- | --- | --- |
| **Cave Run** | Jeu de plateforme 2D à défilement horizontal avec HUD et menus natifs | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Aventure de donjon à tuiles en vue de dessus sur les six cibles | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter d'arène twin-stick avec particules, physique et entrées | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Test de charge de particules maintenant 5 000 particules actives | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 à glissement 6×6 pensé pour le tactile, sans aucune ressource externe | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Passage d'une scène 2D à 3D et retour avec un diorama glTF, un éclairage PBR et des entrées/audio partagés | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Petit jeu livré avec son propre éditeur de scènes et un plugin d'éditeur | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Jeu complet du tutoriel pas à pas en 9 chapitres | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Scène de visual novel à deux personnages avec choix, historique, lecture auto et saut | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Partie à pas fixe dans un simple processus Go, sans application NSGo ni cgo (`go build`, pas `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentation

| Sujet | English | 简体中文 |
| --- | --- | --- |
| Vue d'ensemble et architecture | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Installation et premier jeu | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Parcours en 9 chapitres | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Éditeur visuel de scènes | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Formats YAML texte brut et schémas | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Templates de départ et CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D et pipeline Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| Agents IA et MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Migrer depuis un autre moteur | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Stabilité de l'API, plateformes et publication | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Organisation du dépôt

```text
game/
├─ go.mod / go.work     module Go github.com/nsgo-dev/game (aucun fichier Go à la racine ; bibliothèques sous pkg/)
├─ cmd/                 binaires livrés aux utilisateurs (game, nsgo-game, editor et les démons de service)
├─ internal/            utilitaires partagés entre sous-arbres, implémentation de la CLI, bibliothèques internes au dépôt, vérifications globales du dépôt et fixture CI sizeprobe
├─ pkg/                 paquets de bibliothèque (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           services en ligne et netplay
│  ├─ tooling/          outillage de build et de développement qu'un build de release ne lie pas
│  └─ editor/           l'éditeur de scènes (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 templates de départ sous forme de modules Go pour game new / nsgo init
├─ examples/            jeux d'exemple jouables, le serveur dédié, les exemples de visual novel et le tutoriel en 9 chapitres
├─ library/             index de la bibliothèque partagée de ressources, plugins et templates
├─ skills/              paquet Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                documentation bilingue du site (en/ et zh/)
├─ docs/design/editor/       maquettes de conception de l'éditeur qu'implémente pkg/editor
├─ apps/website/             site officiel sur https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          référence des benchmarks et budgets de taille des paquets
├─ tools/               module d'outils pour les contributeurs (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         fragments du changelog de version
```

## Cibles et compatibilité

| `game` | Go | NSGo | Cibles de build |
| --- | --- | --- | --- |
| `v0.4.3` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([matrice des fonctionnalités](../../docs/en/platforms.md)) |

La prise en charge des fonctionnalités et la couverture des tests en CI varient selon la cible ; consultez [Plateformes prises en charge](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) pour la matrice par fonctionnalité, les cibles expérimentales (HarmonyOS, tvOS, watchOS et mini-programmes) et les liens vers les lacunes en amont. Les consoles (Nintendo Switch, PlayStation et Xbox) sont hors périmètre : leurs SDK sont sous NDA et exigent des toolchains C, alors que NSGo et ce dépôt sont en Go pur, sans C écrit à la main. Consultez [Build et publication](../../docs/en/shipping.md) pour la signature, la notarisation, l'empaquetage pour les stores et `nsgo check` multi-cibles.

## Contribuer et licence

Les contributions sont les bienvenues ; consultez [CONTRIBUTING.md](../CONTRIBUTING.md) pour les commandes de test en local, les vérifications multi-cibles, les conventions de code et les règles pour les pull requests.

Distribué sous [licence Apache-2.0](../../LICENSE).
