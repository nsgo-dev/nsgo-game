<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: tulis game dengan Go, rilis satu codebase ke enam target build" width="100%">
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
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <strong>Bahasa Indonesia</strong> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>Game engine 2D &amp; 3D dan toolkit 3D real-time berbasis Go murni untuk <a href="https://nsgo.dev">NSGo</a> — satu codebase untuk macOS, iOS, Windows, Linux, Android, dan Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Situs Web</a> ·
  <a href="https://nsgo.games/docs/">Dokumentasi</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Etalase</a> ·
  <a href="https://nsgo.games/docs/api/">Referensi API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) menyediakan semua yang Anda butuhkan untuk membangun dan merilis game 2D dan 3D yang lengkap di aplikasi [NSGo](https://github.com/nsgo-dev/nsgo), dengan Go murni tanpa satu baris pun C yang ditulis tangan.

Game Anda digambar ke dalam satu view NSGo (`Canvas`, pixel buffer, shader, atau GPU view), sementara HUD, layar jeda, dialog, dan pengaturannya tetap berupa view NSGo native biasa dengan tipografi, metode input, dan aksesibilitas native. Setiap package dapat di-import secara terpisah dan hanya memakai API publik NSGo, sehingga aplikasi yang tidak meng-import sebuah package tidak me-link bagian apa pun dari package tersebut.

## Sorotan

- **Go murni, enam target build**: Rilis satu codebase Go ke **macOS, iOS, Windows, Linux, Android, dan Web**, tanpa C yang ditulis tangan maupun `cgo` ([Dukungan Platform](../../docs/en/platforms.md)).
- **Game digambar sendiri, UI native**: Render dunia game pada 60 fps atau sesuai refresh rate layar dalam satu view, sementara skor, menu, dan dialog tetap berupa view NSGo native.
- **2D & 3D di atas satu fondasi bersama**: `gameloop.Loop` dengan langkah tetap, input action, sound mixer, aset, penyimpanan, dan transisi scene dipakai bersama oleh 2D dan 3D, sehingga keduanya bisa dicampur bebas dalam satu game.
- **3D di luar game**: Tulis scene 3D dalam file teks dengan primitive, model glTF, dan solid CSG, putar di timeline cutscene yang bisa di-seek, lalu render di GPU atau secara headless tanpa jendela—paket yang sama menggerakkan alat seperti [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Editor scene 2D & 3D visual**: Jalankan `go tool game editor` untuk mendapatkan viewport langsung, hierarki scene, inspector, gizmo transformasi, browser aset, dan API plugin Go ([Panduan Editor](../../docs/en/editor.md)).
- **Semuanya YAML teks biasa**: Scene, prefab, material, animasi, tabel data, pola peluru, quest, input map, dan pengaturan proyek berupa YAML yang berversi dan divalidasi dengan schema, rapi untuk direview di Git dan mudah diedit oleh manusia maupun AI agent ([Format File](../../docs/en/formats.md)).
- **Dirancang untuk AI coding agent**: Menyertakan `llms.txt` / `llms-full.txt`, JSON Schema, inspeksi scene saat runtime melalui [`game/mcp`](../../docs/en/mcp.md), diff [`statedump`](../../docs/en/statedump.md) yang deterministik, dan [Agent Skill](../../docs/en/agent-skill.md) yang dapat dipasang.
- **141 package modular & 23 template awal**: Dari sprite, tilemap, dan fisika rigid body hingga rendering glTF PBR, dedicated server, dan leaderboard self-hosted, setiap package terdokumentasi dan ditandai `stable` atau `experimental` ([Stabilitas API](../../docs/en/stability.md)).

## Mulai Cepat

Membutuhkan **Go 1.27+** dan **NSGo `v0.4.0+`** (build iOS membutuhkan macOS dan Xcode).

```sh
# 1. Buat proyek game baru (tambahkan -template <name> untuk memilih dari 17 genre)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Jalankan secara native dengan hot reload saat menyimpan
cd mygame
go tool nsgo dev

# 3. Jalankan di browser (WebAssembly)
go tool nsgo dev -target web
```

Atau unduh **NSGo Game Editor** versi desktop mandiri dari [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; membutuhkan **Go 1.27+** dari [go.dev/dl](https://go.dev/dl/) untuk membuat proyek, memainkan game, dan membangun hasil ekspor), jalankan dari Go, atau pasang skill untuk coding agent:

```sh
# Pasang NSGo Game Editor versi mandiri (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Atau jalankan editor scene langsung melalui Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Pasang Agent Skill untuk coding agent
bunx skills add nsgo-dev/game
```

Lihat [Memulai](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) untuk panduan lengkapnya, atau ikuti [Tutorial: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) yang terdiri dari 9 bab, dari proyek kosong hingga game yang siap dirilis.

## Ikhtisar Package

Import hanya yang Anda butuhkan dari `github.com/nsgo-dev/game`. Jelajahi katalog interaktif lengkap untuk ke-141 package di [nsgo.games/packages](https://nsgo.games/packages/) atau lihat [Stabilitas API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Area | Package Utama |
| --- | --- |
| **Inti 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Error](../../docs/en/errors.md)) |
| **Fisika & Navigasi** | `physics` ([Rigid Body 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Rendering** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Panduan Blender](../../docs/en/3d-models-blender.md)) |
| **Animasi & Efek Visual** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay & Kit Genre** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, Lokalisasi & Aksesibilitas** | `gameui`, `l10n`, `a11y` |
| **Multipemain & Online** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, Tooling & Pengujian** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Template Awal

Buat kerangka game yang berjalan dan sudah teruji dalam salah satu dari 17 genre dengan `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (atau `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Jalankan `go run github.com/nsgo-dev/game/cmd/game@latest new -list` atau baca [Template](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) untuk detailnya.

| Template 2D | Deskripsi | Template 3D & Khusus | Deskripsi |
| --- | --- | --- | --- |
| `starter` | Starter 2D minimal, ketuk untuk mencetak skor (default) | `action3d` | Petualangan aksi 3D sudut pandang orang ketiga dengan kamera orbit & animasi yang di-blend |
| `platformer2d` | Platformer side-scrolling dengan coyote time, jump buffer & ruangan | `fps3d` | Arena shooter 3D sudut pandang orang pertama dengan senjata hitscan/proyektil & gelombang AI |
| `rpg2d` | RPG top-down dengan dialog bercabang, inventaris, quest & penyimpanan | `racing3d` | Balap sirkuit 3D dengan raycast car, lawan, checkpoint & ghost lap terbaik |
| `roguelike2d` | Roguelike berbasis giliran 5 lantai dengan seed, gua BSP & tabel loot | `fighting2d` | Game pertarungan 2D 1v1 dengan motion input, kombo, frame data & lawan CPU |
| `towerdefense2d` | Menara yang bisa ditingkatkan, gelombang musuh YAML, ekonomi & nyawa | `cards2d` | Game kartu pemain tunggal drag-and-drop dengan dek & pembagian kartu dari YAML |
| `rts2d` | Pertempuran strategi real-time dengan fog of war, flow field & grup kontrol | `puzzle2d` | Puzzle geser berbasis grid dengan level YAML, undo/redo & rating bintang |
| `shmup2d` | Shooter vertikal dengan pola peluru YAML, gelombang musuh & bos 3 fase | `rhythm` | Game ritme 4 jalur dengan beat map, jam audio & kalibrasi latensi |
| `idle` | Generator, upgrade, angka besar, progres offline & prestige | `visualnovel` | Visual novel bercabang dengan Yarn Spinner, backlog, penyimpanan & EN/中文 |
| `coop2d` | Aturan ruang co-op yang otoritatif: kode ruang, tautan undangan, bergabung ulang, revive & respawn (belum ada lapisan transport) | | |
| `versus2d` | Duel online 1 lawan 1 dengan netcode rollback, kode ruang dan tautan undangan lewat relay yang dilayani game itu sendiri, tanding ulang dan versus lokal | | |

## Contoh yang Bisa Dimainkan

Coba contoh-contohnya langsung di browser melalui [Playground](https://nsgo.games/playground/) atau jalankan secara lokal dengan `go tool nsgo dev ./examples/<name>`.

| Contoh | Genre / Fokus | Kode Sumber |
| --- | --- | --- |
| **Cave Run** | Platformer 2D side-scrolling dengan HUD & menu native | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Petualangan dungeon berbasis tile top-down di keenam target | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Arena shooter twin-stick dengan partikel, fisika & input | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Uji beban partikel yang mempertahankan 5.000 partikel aktif | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 geser 6×6 yang mengutamakan sentuhan tanpa aset eksternal | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Perpindahan scene 2D ↔ 3D dengan diorama glTF, pencahayaan PBR & input/audio bersama | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Game kecil yang menyertakan editor scene dan plugin editornya sendiri | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Game lengkap dari tutorial langkah demi langkah 9 bab | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Scene visual novel dua karakter dengan pilihan, backlog, auto, dan skip | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Pertandingan dengan langkah tetap dalam proses Go biasa, tanpa aplikasi NSGo atau cgo (`go build`, bukan `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Dokumentasi

| Topik | English | 简体中文 |
| --- | --- | --- |
| Ikhtisar & Arsitektur | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Instalasi & Game Pertama | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Panduan 9 Bab | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Editor Scene Visual | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Format YAML Teks Biasa & Schema | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Template Awal & CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D & Pipeline Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI Agent & MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Migrasi dari Engine Lain | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Stabilitas API, Platform & Rilis | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Struktur Repositori

```text
game/
├─ go.mod / go.work     Go module github.com/nsgo-dev/game (tanpa file Go di root; paket pustaka di bawah pkg/)
├─ cmd/                 binary yang dirilis ke pengguna (game, nsgo-game, editor, dan daemon layanan)
├─ internal/            helper yang dipakai bersama antar-subtree, implementasi CLI, library khusus repo, pemeriksaan seluruh repo, dan fixture CI sizeprobe
├─ pkg/                 package library (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           layanan online dan netplay
│  ├─ tooling/          tooling build dan saat pengembangan yang tidak di-link ke build rilis
│  └─ editor/           editor scene (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 template awal berupa Go module untuk game new / nsgo init
├─ examples/            game contoh yang bisa dimainkan, contoh dedicated server dan visual novel, serta tutorial 9 bab
├─ library/             indeks library aset, plugin, dan template bersama
├─ skills/              package Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                dokumentasi situs dwibahasa (en/ dan zh/)
├─ docs/design/editor/       artboard desain editor yang diimplementasikan oleh pkg/editor
├─ apps/website/             situs resmi di https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          baseline benchmark dan anggaran ukuran package
├─ tools/               module tooling untuk kontributor (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         fragmen changelog rilis
```

## Target & Kompatibilitas

| `game` | Go | NSGo | Target build |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriks fitur](../../docs/en/platforms.md)) |

Dukungan fitur dan cakupan pengujian CI berbeda untuk tiap target; lihat [Dukungan Platform](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) untuk matriks per fitur, target eksperimental (HarmonyOS, tvOS, watchOS, dan mini program), serta tautan ke kekurangan di upstream. Konsol (Nintendo Switch, PlayStation, dan Xbox) berada di luar cakupan: SDK-nya berada di bawah NDA dan membutuhkan toolchain C, sedangkan NSGo dan repositori ini adalah Go murni tanpa C yang ditulis tangan. Lihat [Membangun dan Merilis](../../docs/en/shipping.md) untuk penandatanganan, notarisasi, pengemasan untuk store, dan `nsgo check` lintas target.

## Kontribusi & Lisensi

Kontribusi sangat diterima; lihat [CONTRIBUTING.md](../CONTRIBUTING.md) untuk perintah pengujian lokal, pemeriksaan lintas target, konvensi penulisan kode, dan panduan pull request.

Dilisensikan di bawah [Lisensi Apache-2.0](../../LICENSE).
