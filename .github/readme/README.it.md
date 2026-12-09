<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: scrivi giochi in Go, distribuisci un'unica codebase su sei target di build" width="100%">
</h1>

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
  <strong>Un motore di gioco 2D e 3D e toolkit 3D in tempo reale in Go puro per <a href="https://nsgo.dev">NSGo</a>: un'unica codebase per macOS, iOS, Windows, Linux, Android e Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Sito web</a> ·
  <a href="https://nsgo.games/docs/">Documentazione</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Showcase</a> ·
  <a href="https://nsgo.games/docs/api/">Riferimento API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) aggiunge tutto ciò che serve per sviluppare e distribuire giochi 2D e 3D completi nelle app [NSGo](https://github.com/nsgo-dev/nsgo), in Go puro e senza una riga di C scritto a mano.

Il gioco disegna in una sola view NSGo (`Canvas`, pixel buffer, shader o view GPU), mentre HUD, schermate di pausa, dialoghi e impostazioni restano normali view NSGo native, con tipografia, metodi di input e accessibilità nativi. Ogni pacchetto si importa in modo indipendente e usa solo l'API pubblica di NSGo, quindi un'app che non importa un pacchetto non ne include nulla nel binario.

## Caratteristiche principali

- **Go puro, sei target di build**: un'unica codebase Go per **macOS, iOS, Windows, Linux, Android e Web**, senza C scritto a mano né `cgo` ([Supporto delle piattaforme](../../docs/en/platforms.md)).
- **Gioco disegnato, UI nativa**: renderizza il mondo di gioco a 60 fps o alla frequenza di aggiornamento del display in una sola view, mentre punteggi, menu e dialoghi restano view NSGo native.
- **2D e 3D su una base comune**: `gameloop.Loop` a passo fisso, azioni di input, mixer audio, asset, salvataggi e transizioni di scena sono condivisi tra 2D e 3D, che si possono combinare liberamente nello stesso gioco.
- **3D oltre i giochi**: descrivi scene 3D in file di testo con primitive, modelli glTF e solidi CSG, riproducile su timeline di cutscene navigabili e renderizzale sulla GPU o in modalità headless senza finestra; gli stessi pacchetti alimentano strumenti come [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Editor visuale di scene 2D e 3D**: `go tool game editor` avvia un editor con viewport dal vivo, gerarchia della scena, inspector, gizmo di trasformazione, browser degli asset e API per plugin in Go ([Guida all'editor](../../docs/en/editor.md)).
- **Tutto in YAML testuale**: scene, prefab, materiali, animazioni, tabelle dati, pattern di proiettili, quest, mappe di input e impostazioni di progetto sono YAML versionato e validato tramite schema, facile da revisionare in Git e da modificare sia per le persone sia per gli agenti AI ([Formati dei file](../../docs/en/formats.md)).
- **Pensato per gli agenti AI di programmazione**: include `llms.txt` / `llms-full.txt`, JSON Schema, ispezione della scena a runtime tramite [`game/mcp`](../../docs/en/mcp.md), diff deterministici con [`statedump`](../../docs/en/statedump.md) e un [Agent Skill](../../docs/en/agent-skill.md) installabile.
- **141 pacchetti modulari e 23 template iniziali**: da sprite, tilemap e fisica dei corpi rigidi al rendering PBR glTF, server dedicati e classifiche self-hosted; ogni pacchetto è documentato e contrassegnato come `stable` o `experimental` ([Stabilità dell'API](../../docs/en/stability.md)).

## Avvio rapido

Richiede **Go 1.27+** e **NSGo `v0.4.0+`** (le build per iOS richiedono macOS e Xcode).

```sh
# 1. Crea un nuovo progetto di gioco (aggiungi -template <name> per scegliere tra 17 generi)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Esegui in modo nativo con hot reload al salvataggio
cd mygame
go tool nsgo dev

# 3. Esegui nel browser (WebAssembly)
go tool nsgo dev -target web
```

In alternativa puoi scaricare l'app desktop autonoma **NSGo Game Editor** dalle [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; per creare progetti, avviare i giochi e generare gli export serve **Go 1.27+** da [go.dev/dl](https://go.dev/dl/)), avviarla tramite Go oppure installare la skill per gli agenti di programmazione:

```sh
# Installa NSGo Game Editor autonomo (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Oppure avvia l'editor di scene direttamente tramite Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Installa l'Agent Skill per gli agenti di programmazione
bunx skills add nsgo-dev/game
```

Consulta [Per iniziare](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) per la guida completa, oppure segui il [Tutorial: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) in 9 capitoli, da un progetto vuoto a un gioco pubblicato.

## Panoramica dei pacchetti

Importa da `github.com/nsgo-dev/game` solo ciò che ti serve. Il catalogo interattivo completo di tutti i 141 pacchetti è su [nsgo.games/packages](https://nsgo.games/packages/); vedi anche [Stabilità dell'API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Area | Pacchetti principali |
| --- | --- |
| **Nucleo 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errori](../../docs/en/errors.md)) |
| **Fisica e navigazione** | `physics` ([Corpi rigidi 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D e rendering** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Guida a Blender](../../docs/en/3d-models-blender.md)) |
| **Animazione ed effetti visivi** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay e kit per generi** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, localizzazione e accessibilità** | `gameui`, `l10n`, `a11y` |
| **Multiplayer e online** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, strumenti e test** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Template iniziali

Con `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (oppure `nsgo init -template github.com/nsgo-dev/game/template/<name>`) crei un gioco funzionante e testato in uno dei 17 generi. Per i dettagli esegui `go run github.com/nsgo-dev/game/cmd/game@latest new -list` o leggi [Template](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)).

| Template 2D | Descrizione | Template 3D e speciali | Descrizione |
| --- | --- | --- | --- |
| `starter` | Starter 2D minimale: tocca per fare punti (predefinito) | `action3d` | Avventura d'azione 3D in terza persona con telecamera orbitale e animazioni con blending |
| `platformer2d` | Platform a scorrimento laterale con coyote time, buffer del salto e stanze | `fps3d` | Arena sparatutto 3D in prima persona con armi hitscan/a proiettile e ondate di IA |
| `rpg2d` | RPG con visuale dall'alto, dialoghi ramificati, inventario, quest e salvataggi | `racing3d` | Gare su circuito 3D con auto raycast, avversari, checkpoint e ghost del giro migliore |
| `roguelike2d` | Roguelike a turni con seed, 5 piani, caverne BSP e tabelle di loot | `fighting2d` | Picchiaduro 2D 1 contro 1 con input di movimento, combo, frame data e avversario CPU |
| `towerdefense2d` | Torri potenziabili, ondate nemiche in YAML, economia e vite | `cards2d` | Gioco di carte in singolo con drag-and-drop, mazzo in YAML e distribuzione delle carte |
| `rts2d` | Schermaglia di strategia in tempo reale con nebbia di guerra, flow field e gruppi di controllo | `puzzle2d` | Puzzle scorrevole su griglia con livelli in YAML, annulla/ripeti e valutazione a stelle |
| `shmup2d` | Sparatutto verticale con pattern di proiettili in YAML, ondate e boss in 3 fasi | `rhythm` | Gioco ritmico a 4 corsie con beatmap, clock audio e calibrazione della latenza |
| `idle` | Generatori, potenziamenti, numeri enormi, progressi offline e prestigio | `visualnovel` | Visual novel ramificata con Yarn Spinner, cronologia, salvataggi ed EN/中文 |
| `coop2d` | Regole autoritative per stanze cooperative: codici stanza, link di invito, rientro, rianimazione e respawn (ancora senza trasporto) | | |
| `versus2d` | Duello online 1 contro 1 con netcode a rollback, codici stanza e link di invito tramite un relay servito dal gioco stesso, rivincite e versus locale | | |

## Esempi giocabili

Prova gli esempi direttamente nel browser nel [Playground](https://nsgo.games/playground/) oppure eseguili in locale con `go tool nsgo dev ./examples/<name>`.

| Esempio | Genere / focus | Sorgente |
| --- | --- | --- |
| **Cave Run** | Platform 2D a scorrimento laterale con HUD e menu nativi | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Avventura in un dungeon a tile con visuale dall'alto su tutti e sei i target | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Sparatutto twin-stick in arena con particelle, fisica e input | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Stress test delle particelle che mantiene 5.000 particelle attive | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 a scorrimento 6×6 pensato per il touch, senza asset esterni | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Passaggio tra scene 2D e 3D con diorama glTF, illuminazione PBR e input/audio condivisi | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Piccolo gioco che include un proprio editor di scene e un plugin per l'editor | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Gioco completo del tutorial passo passo in 9 capitoli | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Scena di visual novel con due personaggi, scelte, cronologia, modalità automatica e salto | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Partita a passo fisso in un semplice processo Go, senza app NSGo né cgo (`go build`, non `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentazione

| Argomento | English | 简体中文 |
| --- | --- | --- |
| Panoramica e architettura | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Installazione e primo gioco | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Percorso guidato in 9 capitoli | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Editor visuale di scene | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Formati YAML testuali e schemi | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Template iniziali e CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D e pipeline Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| Agenti AI e MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Migrare da un altro motore | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Stabilità dell'API, piattaforme e pubblicazione | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Struttura del repository

```text
game/
├─ go.mod / go.work     modulo Go github.com/nsgo-dev/game (nessun file Go nella radice; librerie sotto pkg/)
├─ cmd/                 binari distribuiti agli utenti (game, nsgo-game, editor e i daemon dei servizi)
├─ internal/            helper condivisi tra i sottoalberi, l'implementazione della CLI, librerie interne al repository, controlli sull'intero repository e la fixture CI sizeprobe
├─ pkg/                 pacchetti di libreria (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           servizi online e netplay
│  ├─ tooling/          strumenti di build e di sviluppo che una build di release non include
│  └─ editor/           l'editor di scene (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 template iniziali come moduli Go per game new / nsgo init
├─ examples/            giochi di esempio giocabili, il server dedicato, esempi di visual novel e il tutorial in 9 capitoli
├─ library/             indice condiviso della libreria di asset, plugin e template
├─ skills/              pacchetto Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                documentazione bilingue del sito (en/ e zh/)
├─ docs/design/editor/       artboard di design dell'editor implementate da pkg/editor
├─ apps/website/             sito ufficiale su https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          baseline dei benchmark e budget di dimensione dei pacchetti
├─ tools/               modulo di strumenti per i contributori (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         frammenti del changelog per i rilasci
```

## Target e compatibilità

| `game` | Go | NSGo | Target di build |
| --- | --- | --- | --- |
| `v0.5.0` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([matrice delle funzionalità](../../docs/en/platforms.md)) |

Il supporto delle funzionalità e la copertura dei test in CI variano a seconda del target: la matrice per funzionalità, i target sperimentali (HarmonyOS, tvOS, watchOS e mini programmi) e i link alle lacune upstream sono in [Supporto delle piattaforme](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)). Le console (Nintendo Switch, PlayStation e Xbox) sono fuori dall'ambito del progetto: i loro SDK sono soggetti a NDA e richiedono toolchain C, mentre NSGo e questo repository sono in Go puro senza C scritto a mano. Per firma, notarizzazione, pacchettizzazione per gli store e `nsgo check` multi-target vedi [Build e pubblicazione](../../docs/en/shipping.md).

## Contribuire e licenza

I contributi sono benvenuti: in [CONTRIBUTING.md](../CONTRIBUTING.md) trovi i comandi per i test locali, i controlli multi-target, le convenzioni di codice e le linee guida per le pull request.

Distribuito con [licenza Apache-2.0](../../LICENSE).
