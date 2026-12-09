<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: viết game bằng Go, phát hành một codebase cho sáu nền tảng build" width="100%">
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
  <strong>Tiếng Việt</strong> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>Game engine 2D &amp; 3D và bộ công cụ 3D thời gian thực thuần Go cho <a href="https://nsgo.dev">NSGo</a> — một codebase cho macOS, iOS, Windows, Linux, Android và Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Trang web</a> ·
  <a href="https://nsgo.games/docs/">Tài liệu</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Giới thiệu dự án</a> ·
  <a href="https://nsgo.games/docs/api/">Tham chiếu API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) bổ sung mọi thứ bạn cần để xây dựng và phát hành game 2D và 3D hoàn chỉnh trong các ứng dụng [NSGo](https://github.com/nsgo-dev/nsgo), chỉ dùng Go thuần và không có dòng C nào viết tay.

Game của bạn vẽ vào một view NSGo (`Canvas`, pixel buffer, shader hoặc GPU view), trong khi HUD, màn hình tạm dừng, hộp thoại và phần cài đặt vẫn là các view NSGo native thông thường, với typography, bộ gõ và khả năng truy cập native. Mỗi package được import độc lập và chỉ dùng API công khai của NSGo, nên ứng dụng không import package nào thì không link bất kỳ phần nào của package đó.

## Điểm nổi bật

- **Go thuần, sáu nền tảng build**: Phát hành một codebase Go cho **macOS, iOS, Windows, Linux, Android và Web**, không có C viết tay hay `cgo` ([Hỗ trợ nền tảng](../../docs/en/platforms.md)).
- **Game tự vẽ, UI native**: Render thế giới game ở 60 fps hoặc theo tần số quét của màn hình trong một view duy nhất, trong khi điểm số, menu và hộp thoại vẫn là view NSGo native.
- **2D & 3D trên cùng một nền tảng chung**: `gameloop.Loop` bước cố định, input action, bộ trộn âm thanh, asset, save và chuyển cảnh được dùng chung giữa 2D và 3D, nên có thể kết hợp tự do cả hai trong một game.
- **3D không chỉ cho game**: Mô tả scene 3D trong file văn bản bằng primitive, mô hình glTF và khối CSG, phát chúng trên timeline cutscene có thể tua, rồi render trên GPU hoặc headless không cần cửa sổ—chính các gói này cũng chạy các công cụ như [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Trình chỉnh sửa scene 2D & 3D trực quan**: Chạy `go tool game editor` để có viewport trực tiếp, cây phân cấp scene, inspector, gizmo biến đổi, trình duyệt asset và API plugin bằng Go ([Hướng dẫn Editor](../../docs/en/editor.md)).
- **Mọi thứ đều là YAML văn bản thuần**: Scene, prefab, material, animation, bảng dữ liệu, mẫu đạn, nhiệm vụ, input map và cài đặt dự án đều là YAML có phiên bản và được kiểm tra theo schema, dễ review trên Git và dễ chỉnh sửa cho cả con người lẫn AI agent ([Định dạng tệp](../../docs/en/formats.md)).
- **Thiết kế cho AI coding agent**: Đi kèm `llms.txt` / `llms-full.txt`, JSON Schema, kiểm tra scene lúc chạy qua [`game/mcp`](../../docs/en/mcp.md), diff [`statedump`](../../docs/en/statedump.md) tất định và một [Agent Skill](../../docs/en/agent-skill.md) có thể cài đặt.
- **141 package mô-đun & 23 template khởi đầu**: Từ sprite, tilemap và vật lý vật rắn đến render glTF PBR, dedicated server và bảng xếp hạng tự host, mọi package đều có tài liệu và được đánh dấu `stable` hoặc `experimental` ([Độ ổn định API](../../docs/en/stability.md)).

## Bắt đầu nhanh

Yêu cầu **Go 1.27+** và **NSGo `v0.4.0+`** (build iOS cần macOS và Xcode).

```sh
# 1. Tạo dự án game mới (thêm -template <name> để chọn một trong 17 thể loại)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Chạy native với hot reload mỗi khi lưu
cd mygame
go tool nsgo dev

# 3. Chạy trong trình duyệt (WebAssembly)
go tool nsgo dev -target web
```

Hoặc tải **NSGo Game Editor** bản desktop độc lập từ [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; cần **Go 1.27+** từ [go.dev/dl](https://go.dev/dl/) để tạo dự án, chơi game và build bản xuất), khởi chạy nó bằng Go, hoặc cài skill cho coding agent:

```sh
# Cài NSGo Game Editor bản độc lập (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Hoặc chạy trực tiếp trình chỉnh sửa scene qua Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Cài Agent Skill cho coding agent
bunx skills add nsgo-dev/game
```

Xem [Bắt đầu](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) để có hướng dẫn đầy đủ, hoặc làm theo [Hướng dẫn: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) gồm 9 chương, từ một dự án trống đến một game đã phát hành.

## Tổng quan package

Chỉ import những gì bạn cần từ `github.com/nsgo-dev/game`. Xem danh mục tương tác đầy đủ của cả 141 package tại [nsgo.games/packages](https://nsgo.games/packages/) hoặc tham khảo [Độ ổn định API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Lĩnh vực | Package chính |
| --- | --- |
| **Lõi 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Lỗi](../../docs/en/errors.md)) |
| **Vật lý & Điều hướng** | `physics` ([Vật rắn 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & Render** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Hướng dẫn Blender](../../docs/en/3d-models-blender.md)) |
| **Animation & Hiệu ứng hình ảnh** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay & Bộ công cụ theo thể loại** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, Bản địa hóa & Khả năng truy cập** | `gameui`, `l10n`, `a11y` |
| **Nhiều người chơi & Trực tuyến** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, Công cụ & Kiểm thử** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Template khởi đầu

Tạo khung một game chạy được, có sẵn test, thuộc bất kỳ thể loại nào trong 17 thể loại bằng `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (hoặc `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Chạy `go run github.com/nsgo-dev/game/cmd/game@latest new -list` hoặc đọc [Template](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) để biết chi tiết.

| Template 2D | Mô tả | Template 3D & Chuyên biệt | Mô tả |
| --- | --- | --- | --- |
| `starter` | Bản khởi đầu 2D tối giản, chạm để ghi điểm (mặc định) | `action3d` | Game phiêu lưu hành động 3D góc nhìn thứ ba với camera quỹ đạo & animation hòa trộn |
| `platformer2d` | Platformer cuộn ngang với coyote time, jump buffer & phòng | `fps3d` | Đấu trường bắn súng 3D góc nhìn thứ nhất với vũ khí hitscan/đạn bay & các đợt AI |
| `rpg2d` | RPG góc nhìn từ trên xuống với hội thoại phân nhánh, túi đồ, nhiệm vụ & save | `racing3d` | Game đua xe vòng đua 3D dùng raycast car, có đối thủ, checkpoint & ghost vòng tốt nhất |
| `roguelike2d` | Roguelike theo lượt 5 tầng dựa trên seed, với hang động BSP & bảng loot | `fighting2d` | Game đối kháng 2D 1v1 với lệnh di chuyển, combo, frame data & đối thủ CPU |
| `towerdefense2d` | Tháp nâng cấp được, đợt kẻ địch định nghĩa bằng YAML, kinh tế & mạng sống | `cards2d` | Game bài một người chơi kéo thả với bộ bài YAML & chia bài |
| `rts2d` | Trận giao tranh chiến thuật thời gian thực với sương mù chiến tranh, flow field & nhóm điều khiển | `puzzle2d` | Câu đố trượt trên lưới với màn chơi YAML, hoàn tác/làm lại & xếp hạng sao |
| `shmup2d` | Game bắn súng dọc với mẫu đạn YAML, các đợt địch & boss 3 giai đoạn | `rhythm` | Game nhịp điệu 4 làn với beat map, đồng hồ âm thanh & hiệu chỉnh độ trễ |
| `idle` | Máy sản xuất, nâng cấp, số lớn, tiến trình offline & prestige | `visualnovel` | Visual novel phân nhánh dùng Yarn Spinner với backlog, save & EN/中文 |
| `coop2d` | Luật phòng co-op do server quyết định: mã phòng, link mời, vào lại, hồi sinh & respawn (chưa có tầng truyền tải) | | |
| `versus2d` | Đấu tay đôi 1 đấu 1 trực tuyến với netcode rollback, mã phòng và link mời qua relay do chính game cung cấp, tái đấu và đấu cục bộ | | |

## Ví dụ chơi được

Chơi thử các ví dụ ngay trong trình duyệt tại [Playground](https://nsgo.games/playground/) hoặc chạy chúng cục bộ với `go tool nsgo dev ./examples/<name>`.

| Ví dụ | Thể loại / Trọng tâm | Mã nguồn |
| --- | --- | --- |
| **Cave Run** | Platformer 2D cuộn ngang với HUD & menu native | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Phiêu lưu hầm ngục dạng tile góc nhìn từ trên xuống, chạy trên cả sáu nền tảng | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Game bắn súng đấu trường twin-stick với hạt, vật lý & input | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Kiểm thử chịu tải hạt, duy trì 5.000 hạt cùng lúc | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 trượt 6×6 ưu tiên cảm ứng, không dùng asset bên ngoài | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Chuyển đổi scene 2D ↔ 3D với diorama glTF, ánh sáng PBR & input/âm thanh dùng chung | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Game nhỏ đi kèm trình chỉnh sửa scene và plugin editor của riêng nó | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Game hoàn chỉnh của hướng dẫn từng bước gồm 9 chương | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Scene visual novel hai nhân vật với lựa chọn, backlog, tự động chạy và bỏ qua | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Trận đấu bước cố định trong một tiến trình Go thông thường, không cần ứng dụng NSGo hay cgo (`go build`, không phải `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Tài liệu

| Chủ đề | English | 简体中文 |
| --- | --- | --- |
| Tổng quan & Kiến trúc | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Cài đặt & Game đầu tiên | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Hướng dẫn 9 chương | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Trình chỉnh sửa scene trực quan | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Định dạng YAML văn bản thuần & Schema | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Template khởi đầu & CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D & Quy trình Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI Agent & MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Chuyển từ engine khác | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Độ ổn định API, Nền tảng & Phát hành | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Cấu trúc repository

```text
game/
├─ go.mod / go.work     Go module github.com/nsgo-dev/game (không có tệp Go ở thư mục gốc; thư viện nằm trong pkg/)
├─ cmd/                 các binary phát hành cho người dùng (game, nsgo-game, editor và các service daemon)
├─ internal/            helper dùng chung giữa các cây con, phần cài đặt CLI, thư viện chỉ dùng trong repo, kiểm tra toàn repo và fixture CI sizeprobe
├─ pkg/                 các package thư viện (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           dịch vụ trực tuyến và netplay
│  ├─ tooling/          công cụ build và lúc phát triển, không được link vào bản release
│  └─ editor/           trình chỉnh sửa scene (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 template khởi đầu dạng Go module cho game new / nsgo init
├─ examples/            game mẫu chơi được, mẫu dedicated server và visual novel, cùng hướng dẫn 9 chương
├─ library/             chỉ mục thư viện asset, plugin và template dùng chung
├─ skills/              package Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                tài liệu trang web song ngữ (en/ và zh/)
├─ docs/design/editor/       artboard thiết kế editor mà pkg/editor hiện thực
├─ apps/website/             trang chính thức tại https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          baseline benchmark và ngân sách kích thước package
├─ tools/               module công cụ cho người đóng góp (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         các mảnh changelog của bản phát hành
```

## Nền tảng & Tương thích

| `game` | Go | NSGo | Nền tảng build |
| --- | --- | --- | --- |
| `v0.5.0` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([ma trận tính năng](../../docs/en/platforms.md)) |

Mức hỗ trợ tính năng và độ phủ kiểm thử CI khác nhau tùy nền tảng; xem [Hỗ trợ nền tảng](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) để biết ma trận theo từng tính năng, các nền tảng thử nghiệm (HarmonyOS, tvOS, watchOS và mini program) và liên kết đến những phần upstream còn thiếu. Máy console (Nintendo Switch, PlayStation và Xbox) nằm ngoài phạm vi: SDK của chúng chịu NDA và đòi hỏi toolchain C, trong khi NSGo và repository này là Go thuần, không có C viết tay. Xem [Build và phát hành](../../docs/en/shipping.md) về ký số, notarization, đóng gói cho store và `nsgo check` đa nền tảng.

## Đóng góp & Giấy phép

Mọi đóng góp đều được hoan nghênh; xem [CONTRIBUTING.md](../CONTRIBUTING.md) để biết lệnh test cục bộ, kiểm tra đa nền tảng, quy ước viết code và hướng dẫn tạo pull request.

Phát hành theo [Giấy phép Apache-2.0](../../LICENSE).
