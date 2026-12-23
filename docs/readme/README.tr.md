<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: Go ile oyun yazın, tek kod tabanını altı hedefe yayınlayın" width="100%">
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
  <a href="README.id.md">Bahasa Indonesia</a> |
  <strong>Türkçe</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Sürüm" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go Referansı" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Lisans" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev">NSGo</a> için saf Go 2D/3D oyun motoru ve gerçek zamanlı 3D araç seti — macOS, iOS, Windows, Linux, Android ve Web için tek kod tabanı.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`), HUD, menü ve iletişim kutularını yerel NSGo görünümleri olarak korurken oyununuzu tek bir NSGo görünümünde çizer. Her paket elle yazılmış C olmadan yalnızca genel NSGo API'sini kullanarak bağımsız içe aktarılır.

[Web Sitesi](https://nsgo.games) · [Belgeler](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Vitrin](https://nsgo.games/showcase/) · [API Referansı](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Özellikler

- **Saf Go, altı hedef**: `cgo` olmadan tek kod tabanını macOS, iOS, Windows, Linux, Android ve Web için derleyin ([Platformlar](../../docs/public/en/platforms.md)).
- **Ortak 2D & 3D temel**: Aynı sabit adımlı döngü, giriş, ses mikseri, varlıklar ve sahneler üzerinde 2D ile 3D'yi birleştirin.
- **Oyun ötesi 3D**: glTF, PBR ve CSG sahnelerini zaman çizelgelerinde oynatın; GPU veya headless olarak işleyin ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Görsel editör & başlatıcı**: Canlı 2D/3D düzenleme için `go tool game editor` veya masaüstü uygulamasını kullanın ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Her şey düz metin YAML**: Sahneler, prefablar, materyaller, animasyonlar, tablolar ve ayarlar şema doğrulamalı YAML ([Biçimler](../../docs/public/en/formats.md)).
- **Yapay zeka ajanları için hazır**: `llms.txt`, JSON Schema, [`mcp`](../../docs/public/en/mcp.md) ile canlı inceleme, [`statedump`](../../docs/public/en/statedump.md) farkları ve [Agent Skill](../../docs/public/en/agent-skill.md).

## Hızlı başlangıç

**Go 1.27.5+** ve **NSGo `v0.7.0+`** gerekir (iOS derlemeleri için macOS ve Xcode gerekir).

```sh
# 1. Yeni proje oluştur (27 şablondan seçmek için -template <name> ekle)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Hot reload ile yerel çalıştır
cd mygame
go tool nsgo dev

# 3. Tarayıcıda çalıştır (WebAssembly)
go tool nsgo dev -target web
```

Bağımsız **NSGo Game Editor** uygulamasını [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest) üzerinden indirin, Go ile çalıştırın veya ajan becerisini kurun:

```sh
# Bağımsız NSGo Game Editor kur (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Veya editörü doğrudan Go ile çalıştır
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Agent Skill kur
bunx skills add nsgo-dev/nsgo-game
```

Tam rehber için [Getting Started](../../docs/public/en/getting-started.md) veya 9 bölümlük [Star Catcher](../../docs/public/en/tutorial.md) eğitimini izleyin.

## Paket özeti

Yalnızca gereken paketleri `github.com/nsgo-dev/nsgo-game/pkg/<name>` altından içe aktarın. Bkz. [nsgo.games/packages](https://nsgo.games/packages/) ve [API Stability](../../docs/public/en/stability.md).

| Alan | Temel paketler |
| --- | --- |
| **Çekirdek 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Fizik & YZ** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Render** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Animasyon & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Oynanış** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **Çevrimiçi** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editör & Araçlar** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Şablonlar ve örnekler

27 şablondan (2D platform, RPG, roguelike, kule savunma, RTS, survivors, rollback dövüş, ağ co-op, 3D aksiyon, FPS, yarış, kart, ritim, görsel roman vb.) `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ile proje oluşturun ([Templates](../../docs/public/en/templates.md)).

Örnekleri `go tool nsgo dev ./examples/<name>` ile çalıştırın veya [Playground](https://nsgo.games/playground/) üzerinde deneyin:

| Örnek | Odak | Kaynak |
| --- | --- | --- |
| **Cave Run** | Yerel HUD ve menülü 2D platform | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Altı hedefte üstten görünümlü zindan | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Parçacık ve fizikli çift çubuklu nişancı | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | glTF ve PBR ile 2D ↔ 3D sahne geçişi | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | İskeletli karakterler, fiziksel gökyüzü, gölgeler ve GPU parçacıkları | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Kendi sahne editörü ve eklentisiyle gelen oyun | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Headless sabit adımlı sunucu (`go build`, NSGo uygulaması yok) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Belgeler

| Konu | English | 简体中文 |
| --- | --- | --- |
| Genel Bakış & Başlangıç | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Eğitim & Şablonlar | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editör, Biçimler & 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| YZ Ajanları & MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Geçiş Rehberleri | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Kararlılık & Yayınlama | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Hedefler ve uyumluluk

| `game` | Go | NSGo | Derleme hedefleri |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([matris](../../docs/public/en/platforms.md)) |

Konsollar (Nintendo Switch, PlayStation, Xbox) NDA kapsamındaki SDK'lar ve C araç zincirleri nedeniyle kapsam dışıdır. Bkz. [Platform Support](../../docs/public/en/platforms.md) ve [Building & Shipping](../../docs/public/en/shipping.md).

## Geliştirme

Kod değiştirmeden önce [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) ve [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) belgelerini okuyun. Kontrolleri depo kökünde çalıştırın:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Hatalar, öneriler ve planlı işler [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), sürüm geçmişi [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases) üzerinden takip edilir.

## Sponsorlar

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Lisans

[Apache-2.0 Lisansı](../../LICENSE) ile lisanslanmıştır. Katkılar aynı lisans altında kabul edilir.
