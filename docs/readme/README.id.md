<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: tulis game dengan Go, kirim satu basis kode ke enam target" width="100%">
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
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <strong>Bahasa Indonesia</strong> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Rilis" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Referensi Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Lisensi" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Engine game 2D/3D dan toolkit 3D real-time murni Go untuk <a href="https://nsgo.dev">NSGo</a> — satu basis kode untuk macOS, iOS, Windows, Linux, Android, dan Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) menggambar game di satu tampilan NSGo sambil menjaga HUD, menu, dan dialog tetap menjadi tampilan asli NSGo. Setiap paket diimpor secara independen melalui API publik NSGo tanpa kode C manual.

[Situs Web](https://nsgo.games) · [Dokumentasi](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Etalase](https://nsgo.games/showcase/) · [Referensi API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Fitur

- **Murni Go, enam target**: Kirim satu basis kode ke macOS, iOS, Windows, Linux, Android, dan Web tanpa `cgo` ([Platform](../../docs/public/en/platforms.md)).
- **Fondasi 2D & 3D bersama**: Gabungkan 2D dan 3D pada satu loop langkah tetap, input, mixer audio, aset, dan manajemen adegan.
- **3D di luar game**: Susun adegan glTF, PBR, dan CSG di timeline lalu render di GPU atau headless ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Editor visual & launcher**: Jalankan `go tool game editor` atau aplikasi desktop mandiri untuk mengedit adegan 2D/3D ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Semua dalam YAML teks polos**: Adegan, prefab, material, animasi, tabel data, dan pengaturan berversi dan tervalidasi skema ([Format](../../docs/public/en/formats.md)).
- **Siap untuk agen AI**: Menyertakan `llms.txt`, JSON Schema, inspeksi langsung via [`mcp`](../../docs/public/en/mcp.md), diff [`statedump`](../../docs/public/en/statedump.md), dan [Agent Skill](../../docs/public/en/agent-skill.md).

## Mulai cepat

Memerlukan **Go 1.27.5+** dan **NSGo `v0.7.0+`** (build iOS memerlukan macOS dan Xcode).

```sh
# 1. Buat proyek baru (-template <name> untuk memilih dari 27 templat)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Jalankan native dengan hot reload
cd mygame
go tool nsgo dev

# 3. Jalankan di browser (WebAssembly)
go tool nsgo dev -target web
```

Unduh **NSGo Game Editor** mandiri di [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), jalankan lewat Go, atau pasang skill agen:

```sh
# Pasang NSGo Game Editor mandiri (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Atau jalankan editor langsung lewat Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Pasang Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Ikuti [Getting Started](../../docs/public/en/getting-started.md) atau tutorial 9 bab [Star Catcher](../../docs/public/en/tutorial.md).

## Ringkasan paket

Impor hanya yang dibutuhkan dari `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Lihat katalog di [nsgo.games/packages](https://nsgo.games/packages/) atau [API Stability](../../docs/public/en/stability.md).

| Area | Paket utama |
| --- | --- |
| **Inti 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Fisika & AI** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Render** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animasi & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Gameplay** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **Online** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor & Alat** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Templat dan contoh

Buat proyek awal dari 27 templat (platformer 2D, RPG, roguelike, tower defense, RTS, survivors, pertarungan rollback, co-op jaringan, aksi 3D, FPS, balapan, kartu, ritme, novel visual, dll.) dengan `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Jalankan contoh dengan `go tool nsgo dev ./examples/<name>` atau coba di [Playground](https://nsgo.games/playground/):

| Contoh | Fokus | Kode sumber |
| --- | --- | --- |
| **Cave Run** | Platformer 2D dengan HUD & menu asli | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Dungeon top-down di semua enam target | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter twin-stick dengan partikel & fisika | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Perpindahan adegan 2D ↔ 3D dengan glTF & PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Karakter skinned, langit fisik, bayangan & partikel GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Game dengan editor adegan & plugin sendiri | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Server headless langkah tetap (`go build`, tanpa app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Dokumentasi

| Topik | English | 简体中文 |
| --- | --- | --- |
| Ringkasan & Mulai | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Tutorial & Templat | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, Format & 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Agen AI & MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Panduan migrasi | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Stabilitas & Rilis | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Target dan kompatibilitas

| `game` | Go | NSGo | Target build |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriks](../../docs/public/en/platforms.md)) |

Konsol (Nintendo Switch, PlayStation, Xbox) di luar cakupan karena SDK terikat NDA dan membutuhkan toolchain C. Lihat [Platform Support](../../docs/public/en/platforms.md) dan [Building & Shipping](../../docs/public/en/shipping.md).

## Pengembangan

Baca [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md), dan [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) sebelum mengubah kode. Jalankan pemeriksaan dari direktori akar:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Laporkan bug, usulan, dan rencana di [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), dan riwayat rilis di [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Sponsor

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Lisensi

Berlisensi [Apache-2.0](../../LICENSE). Kontribusi diterima di bawah lisensi yang sama.
