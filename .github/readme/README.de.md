<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: Spiele in Go schreiben, eine Codebasis für sechs Build-Ziele ausliefern" width="100%">
</h1>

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
  <strong>Eine 2D- und 3D-Game-Engine und Echtzeit-3D-Toolkit in reinem Go für <a href="https://nsgo.dev">NSGo</a> – eine Codebasis für macOS, iOS, Windows, Linux, Android und Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Website</a> ·
  <a href="https://nsgo.games/docs/">Dokumentation</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Showcase</a> ·
  <a href="https://nsgo.games/docs/api/">API-Referenz</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) bringt alles mit, was du brauchst, um vollständige 2D- und 3D-Spiele in [NSGo](https://github.com/nsgo-dev/nsgo)-Apps zu entwickeln und auszuliefern – in reinem Go, ohne eine Zeile handgeschriebenes C.

Dein Spiel zeichnet in eine einzige NSGo-View (`Canvas`, Pixelpuffer, Shader oder GPU-View), während HUD, Pausenbildschirme, Dialoge und Einstellungen ganz normale native NSGo-Views bleiben, mit nativer Typografie, Eingabemethoden und Barrierefreiheit. Jedes Paket lässt sich unabhängig importieren und nutzt ausschließlich die öffentliche API von NSGo; eine App, die ein Paket nicht importiert, linkt auch nichts davon.

## Highlights

- **Reines Go, sechs Build-Ziele**: Eine Go-Codebasis für **macOS, iOS, Windows, Linux, Android und Web** – ohne handgeschriebenes C oder `cgo` ([Plattformunterstützung](../../docs/en/platforms.md)).
- **Gezeichnetes Spiel, native UI**: Rendere deine Spielwelt mit 60 fps oder der Bildwiederholrate des Displays in einer einzigen View, während Punktestand, Menüs und Dialoge native NSGo-Views bleiben.
- **2D und 3D auf einer gemeinsamen Grundlage**: Der Fixed-Step-`gameloop.Loop`, Eingabeaktionen, Sound-Mixer, Assets, Spielstände und Szenenübergänge sind für 2D und 3D dieselben – beides lässt sich in einem Spiel frei kombinieren.
- **3D über Spiele hinaus**: 3D-Szenen in Textdateien mit Grundkörpern, glTF-Modellen und CSG-Körpern beschreiben, auf spulbaren Cutscene-Zeitleisten abspielen und auf der GPU oder headless ohne Fenster rendern – dieselben Pakete treiben Werkzeuge wie [Kiln](https://github.com/nsgo-dev/kiln-app) an ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Visueller 2D- und 3D-Szeneneditor**: `go tool game editor` startet einen Editor mit Live-Viewport, Szenenhierarchie, Inspektor, Transform-Gizmos, Asset-Browser und Go-Plugin-API ([Editor-Leitfaden](../../docs/en/editor.md)).
- **Alles in YAML als Klartext**: Szenen, Prefabs, Materialien, Animationen, Datentabellen, Bullet-Patterns, Quests, Input-Maps und Projekteinstellungen sind versioniertes, per Schema validiertes YAML – übersichtlich im Git-Review und leicht zu bearbeiten, für Menschen wie für KI-Agenten ([Dateiformate](../../docs/en/formats.md)).
- **Für KI-Coding-Agenten gebaut**: Enthält `llms.txt` / `llms-full.txt`, JSON-Schemas, Szeneninspektion zur Laufzeit über [`game/mcp`](../../docs/en/mcp.md), deterministische [`statedump`](../../docs/en/statedump.md)-Diffs und einen installierbaren [Agent Skill](../../docs/en/agent-skill.md).
- **141 modulare Pakete und 23 Starter-Templates**: Von Sprites, Tilemaps und Starrkörperphysik bis zu glTF-PBR-Rendering, dedizierten Servern und selbst gehosteten Bestenlisten – jedes Paket ist dokumentiert und als `stable` oder `experimental` gekennzeichnet ([API-Stabilität](../../docs/en/stability.md)).

## Schnellstart

Benötigt **Go 1.27+** und **NSGo `v0.4.0+`** (iOS-Builds benötigen macOS und Xcode).

```sh
# 1. Neues Spielprojekt anlegen (mit -template <name> eines von 17 Genres wählen)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Nativ starten, mit Hot Reload beim Speichern
cd mygame
go tool nsgo dev

# 3. Im Browser starten (WebAssembly)
go tool nsgo dev -target web
```

Alternativ kannst du den eigenständigen Desktop-**NSGo Game Editor** von den [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) herunterladen (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; zum Anlegen von Projekten, Spielen und Erstellen von Exporten wird **Go 1.27+** von [go.dev/dl](https://go.dev/dl/) benötigt), ihn über Go starten oder den Skill für Coding-Agenten installieren:

```sh
# Eigenständigen NSGo Game Editor installieren (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Oder den Szeneneditor direkt über Go starten
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Agent Skill für Coding-Agenten installieren
bunx skills add nsgo-dev/game
```

Die vollständige Anleitung findest du unter [Erste Schritte](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)); das 9-teilige [Tutorial: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) führt von einem leeren Projekt bis zum veröffentlichten Spiel.

## Paketübersicht

Importiere aus `github.com/nsgo-dev/game` nur, was du brauchst. Den vollständigen interaktiven Katalog aller 141 Pakete findest du unter [nsgo.games/packages](https://nsgo.games/packages/), siehe außerdem [API-Stabilität](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Bereich | Wichtige Pakete |
| --- | --- |
| **2D-Kern** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Fehler](../../docs/en/errors.md)) |
| **Physik und Navigation** | `physics` ([2D-Starrkörper](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D und Rendering** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Blender-Leitfaden](../../docs/en/3d-models-blender.md)) |
| **Animation und visuelle Effekte** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay und Genre-Kits** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, Lokalisierung und Barrierefreiheit** | `gameui`, `l10n`, `a11y` |
| **Multiplayer und Online** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, Tooling und Tests** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Starter-Templates

Mit `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (oder `nsgo init -template github.com/nsgo-dev/game/template/<name>`) legst du ein lauffähiges, getestetes Spiel in einem von 17 Genres an. Details liefert `go run github.com/nsgo-dev/game/cmd/game@latest new -list` oder die Seite [Templates](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)).

| 2D-Templates | Beschreibung | 3D- und Spezial-Templates | Beschreibung |
| --- | --- | --- | --- |
| `starter` | Minimaler 2D-Starter: Tippen, um Punkte zu sammeln (Standard) | `action3d` | Third-Person-3D-Action-Adventure mit Orbit-Kamera und überblendeten Animationen |
| `platformer2d` | Side-Scrolling-Platformer mit Coyote Time, Sprungpuffer und Räumen | `fps3d` | First-Person-3D-Shooter-Arena mit Hitscan-/Projektilwaffen und KI-Wellen |
| `rpg2d` | Top-down-RPG mit verzweigten Dialogen, Inventar, Quests und Spielständen | `racing3d` | 3D-Rundkursrennen mit Raycast-Autos, Gegnern, Checkpoints und Geist der besten Runde |
| `roguelike2d` | Rundenbasiertes Roguelike mit Seed, 5 Ebenen, BSP-Höhlen und Loot-Tabellen | `fighting2d` | 1-gegen-1-2D-Fighter mit Motion-Inputs, Combos, Frame-Daten und CPU-Gegner |
| `towerdefense2d` | Aufrüstbare Türme, Gegnerwellen in YAML, Wirtschaft und Leben | `cards2d` | Kartenspiel für einen Spieler mit Drag-and-drop, YAML-Deck und Kartenausgabe |
| `rts2d` | Echtzeitstrategie-Gefecht mit Nebel des Krieges, Flow Fields und Kontrollgruppen | `puzzle2d` | Raster-Schiebepuzzle mit YAML-Levels, Rückgängig/Wiederholen und Sternebewertung |
| `shmup2d` | Vertikaler Shooter mit Bullet-Patterns in YAML, Wellen und dreiphasigem Boss | `rhythm` | Rhythmusspiel mit 4 Spuren, Beatmaps, Audio-Uhr und Latenzkalibrierung |
| `idle` | Generatoren, Upgrades, große Zahlen, Offline-Fortschritt und Prestige | `visualnovel` | Verzweigte Visual Novel mit Yarn Spinner, Verlauf, Spielständen und EN/中文 |
| `coop2d` | Autoritative Regeln für Koop-Räume: Raumcodes, Einladungslinks, Wiederbeitritt, Wiederbelebung und Respawn (noch ohne Transport) | | |
| `versus2d` | Online-1-gegen-1-Duell mit Rollback-Netcode, Raumcodes und Einladungslinks über ein Relay, das das Spiel selbst bereitstellt, Revanchen und lokales Versus | | |

## Spielbare Beispiele

Probiere die Beispiele direkt im Browser im [Playground](https://nsgo.games/playground/) aus oder starte sie lokal mit `go tool nsgo dev ./examples/<name>`.

| Beispiel | Genre / Schwerpunkt | Quellcode |
| --- | --- | --- |
| **Cave Run** | Side-Scrolling-2D-Platformer mit nativem HUD und Menüs | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Top-down-Dungeon-Abenteuer auf Tile-Basis für alle sechs Ziele | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Twin-Stick-Arena-Shooter mit Partikeln, Physik und Eingabe | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Partikel-Stresstest mit dauerhaft 5.000 aktiven Partikeln | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Auf Touch ausgelegtes 6×6-Schiebe-Match-3 ohne externe Assets | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Wechsel zwischen 2D- und 3D-Szenen mit glTF-Diorama, PBR-Beleuchtung und gemeinsamer Eingabe/Audio | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Kleines Spiel, das seinen eigenen Szeneneditor samt Editor-Plugin mitbringt | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Vollständiges Tutorial-Spiel in 9 Schritt-für-Schritt-Kapiteln | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Visual-Novel-Szene mit zwei Figuren, Entscheidungen, Verlauf, Auto- und Skip-Modus | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Fixed-Step-Match in einem einfachen Go-Prozess, ohne NSGo-App oder cgo (`go build`, nicht `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Dokumentation

| Thema | English | 简体中文 |
| --- | --- | --- |
| Überblick und Architektur | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Installation und erstes Spiel | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Anleitung in 9 Kapiteln | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Visueller Szeneneditor | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| YAML-Klartextformate und Schemas | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Starter-Templates und CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D- und Blender-Pipeline | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| KI-Agenten und MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Umstieg von einer anderen Engine | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API-Stabilität, Plattformen und Veröffentlichung | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Repository-Struktur

```text
game/
├─ go.mod / go.work     Go-Modul github.com/nsgo-dev/game (keine Go-Dateien im Wurzelverzeichnis; Bibliotheken unter pkg/)
├─ cmd/                 an Nutzer ausgelieferte Binaries (game, nsgo-game, editor und die Dienst-Daemons)
├─ internal/            von mehreren Teilbäumen genutzte Hilfen, die CLI-Implementierung, repo-interne Bibliotheken, repo-weite Prüfungen und die sizeprobe-CI-Fixture
├─ pkg/                 Bibliothekspakete (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           Online-Dienste und Netplay
│  ├─ tooling/          Build- und Entwicklungswerkzeuge, die ein Release-Build nicht linkt
│  └─ editor/           der Szeneneditor (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 Starter-Templates als Go-Module für game new / nsgo init
├─ examples/            spielbare Beispielspiele, der Dedicated Server, Visual-Novel-Beispiele und das 9-teilige Tutorial
├─ library/             gemeinsamer Bibliotheksindex für Assets, Plugins und Templates
├─ skills/              Agent-Skills-Paket (bunx skills add nsgo-dev/game)
├─ docs/                zweisprachige Website-Dokumentation (en/ und zh/)
├─ docs/design/editor/       Editor-Design-Artboards, die pkg/editor umsetzt
├─ apps/website/             offizielle Website unter https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          Benchmark-Baseline und Größenbudgets der Pakete
├─ tools/               Werkzeugmodul für Mitwirkende (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         Changelog-Fragmente für Releases
```

## Ziele und Kompatibilität

| `game` | Go | NSGo | Build-Ziele |
| --- | --- | --- | --- |
| `v0.4.3` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([Funktionsmatrix](../../docs/en/platforms.md)) |

Funktionsumfang und CI-Testabdeckung unterscheiden sich je nach Ziel – die Matrix pro Funktion, experimentelle Ziele (HarmonyOS, tvOS, watchOS und Mini-Programme) und Links zu Lücken im Upstream findest du unter [Plattformunterstützung](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)). Konsolen (Nintendo Switch, PlayStation und Xbox) gehören nicht zum Umfang: Ihre SDKs unterliegen einer NDA und erfordern C-Toolchains, während NSGo und dieses Repository reines Go ohne handgeschriebenes C sind. Zu Signierung, Notarisierung, Store-Paketierung und zielübergreifendem `nsgo check` siehe [Build und Veröffentlichung](../../docs/en/shipping.md).

## Mitwirken und Lizenz

Beiträge sind willkommen – lokale Testbefehle, zielübergreifende Prüfungen, Code-Konventionen und Richtlinien für Pull Requests findest du in [CONTRIBUTING.md](../CONTRIBUTING.md).

Lizenziert unter der [Apache-2.0-Lizenz](../../LICENSE).
