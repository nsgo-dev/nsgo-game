<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: viết game bằng Go, phát hành một mã nguồn lên sáu nền tảng" width="100%">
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
  <strong>Tiếng Việt</strong> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="Phiên bản" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Tài liệu Go" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="Giấy phép" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  Engine game 2D/3D và bộ công cụ 3D thời gian thực thuần Go cho <a href="https://nsgo.dev">NSGo</a> — một mã nguồn cho macOS, iOS, Windows, Linux, Android và Web.
</p>

**NSGo Game** (`github.com/nsgo-dev/nsgo-game`) vẽ game trong một view NSGo trong khi giữ HUD, menu và hộp thoại là view NSGo gốc. Mọi gói đều import độc lập qua API công khai của NSGo mà không viết C thủ công.

[Trang chủ](https://nsgo.games) · [Tài liệu](https://nsgo.games/docs/) · [Playground](https://nsgo.games/playground/) · [Trưng bày](https://nsgo.games/showcase/) · [Tham chiếu API](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## Tính năng

- **Thuần Go, sáu nền tảng**: Build một mã nguồn cho macOS, iOS, Windows, Linux, Android và Web không cần `cgo` ([Nền tảng](../../docs/public/en/platforms.md)).
- **Nền tảng 2D & 3D chung**: Kết hợp 2D và 3D trên cùng vòng lặp bước cố định, nhập liệu, bộ trộn âm, tài nguyên và cảnh.
- **3D ngoài game**: Dựng cảnh glTF, PBR, CSG trên timeline và render bằng GPU hoặc headless ([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **Trình chỉnh sửa & launcher**: Chạy `go tool game editor` hoặc cài ứng dụng desktop để sửa cảnh 2D/3D trực tiếp ([Editor](../../docs/public/en/editor.md), [Launcher](../../docs/public/en/launcher.md)).
- **Mọi thứ bằng YAML văn bản thuần**: Cảnh, prefab, vật liệu, hoạt ảnh, bảng dữ liệu và cấu hình có phiên bản và schema ([Định dạng](../../docs/public/en/formats.md)).
- **Tối ưu cho tác nhân AI**: Đi kèm `llms.txt`, JSON Schema, kiểm tra chạy thực qua [`mcp`](../../docs/public/en/mcp.md), diff [`statedump`](../../docs/public/en/statedump.md) và [Agent Skill](../../docs/public/en/agent-skill.md).

## Bắt đầu nhanh

Yêu cầu **Go 1.27.5+** và **NSGo `v0.7.0+`** (build iOS yêu cầu macOS và Xcode).

```sh
# 1. Tạo dự án mới (-template <name> chọn từ 27 mẫu)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. Chạy native kèm hot reload
cd mygame
go tool nsgo dev

# 3. Chạy trên trình duyệt (WebAssembly)
go tool nsgo dev -target web
```

Tải **NSGo Game Editor** độc lập tại [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest), chạy qua Go hoặc cài đặt skill:

```sh
# Cài đặt NSGo Game Editor độc lập (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# Hoặc chạy trực tiếp trình chỉnh sửa bằng Go
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Cài đặt Agent Skill
bunx skills add nsgo-dev/nsgo-game
```

Xem [Getting Started](../../docs/public/en/getting-started.md) hoặc hướng dẫn 9 chương [Star Catcher](../../docs/public/en/tutorial.md).

## Tổng quan gói

Chỉ import gói cần dùng từ `github.com/nsgo-dev/nsgo-game/pkg/<name>`. Xem danh mục tại [nsgo.games/packages](https://nsgo.games/packages/) hoặc [API Stability](../../docs/public/en/stability.md).

| Nhóm | Gói chính |
| --- | --- |
| **Lõi 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **Vật lý & AI** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Render** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **Hoạt ảnh & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **Lối chơi** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **Trực tuyến** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor & Công cụ** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Mẫu và ví dụ

Khởi tạo từ 27 mẫu (platformer 2D, RPG, roguelike, thủ thành, RTS, survivors, đối kháng rollback, co-op mạng, hành động 3D, FPS, đua xe, thẻ bài, nhịp điệu, visual novel…) bằng `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` ([Templates](../../docs/public/en/templates.md)).

Chạy ví dụ bằng `go tool nsgo dev ./examples/<name>` hoặc thử trên [Playground](https://nsgo.games/playground/):

| Ví dụ | Trọng tâm | Mã nguồn |
| --- | --- | --- |
| **Cave Run** | Platformer 2D với HUD và menu gốc | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Hầm ngục góc nhìn trên trên cả 6 nền tảng | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Bắn súng twin-stick với hạt và vật lý | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | Chuyển cảnh 2D ↔ 3D với glTF và PBR | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | Nhân vật skinned, bầu trời vật lý, bóng và hạt GPU | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | Game đi kèm trình sửa cảnh và plugin riêng | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | Máy chủ headless bước cố định (`go build`, không app NSGo) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Tài liệu

| Chủ đề | English | 简体中文 |
| --- | --- | --- |
| Tổng quan & Bắt đầu | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| Hướng dẫn & Mẫu | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| Editor, Định dạng & 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| Tác nhân AI & MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| Chuyển đổi engine | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| Ổn định & Phát hành | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## Nền tảng và tương thích

| `game` | Go | NSGo | Nền tảng build |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([ma trận](../../docs/public/en/platforms.md)) |

Hệ máy console (Nintendo Switch, PlayStation, Xbox) nằm ngoài phạm vi do NDA và yêu cầu toolchain C. Xem [Platform Support](../../docs/public/en/platforms.md) và [Building & Shipping](../../docs/public/en/shipping.md).

## Phát triển

Đọc [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md) và [CONTRIBUTING.md](../../.github/CONTRIBUTING.md) trước khi sửa mã. Chạy kiểm tra từ thư mục gốc:

```sh
go tool nsgo check
go tool nsgo test ./...
```

Theo dõi lỗi, đề xuất và kế hoạch tại [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues), và lịch sử phát hành tại [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases).

## Nhà tài trợ

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## Giấy phép

Phát hành theo [Giấy phép Apache-2.0](../../LICENSE). Mọi đóng góp được chấp nhận theo cùng giấy phép.
