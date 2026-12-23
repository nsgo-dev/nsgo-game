<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game：用 Go 開發遊戲，一套程式碼發佈到六個建置目標" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <strong>繁體中文</strong> |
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
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="版本" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go 參考文件" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="授權條款" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  面向 <a href="https://nsgo.dev">NSGo</a> 的純 Go 2D/3D 遊戲引擎與即時 3D 工具組 — 一套程式碼涵蓋 macOS、iOS、Windows、Linux、Android 與 Web。
</p>

**NSGo Game**（`github.com/nsgo-dev/nsgo-game`）讓你在單一 NSGo 檢視中繪製遊戲畫面，同時將 HUD、選單與對話框保留為原生 NSGo 檢視。每個套件均可獨立匯入，僅使用 NSGo 公開 API，無手寫 C 程式碼。

[官網](https://nsgo.games) · [文件](https://nsgo.games/zh/docs/) · [演練場](https://nsgo.games/playground/) · [作品展示](https://nsgo.games/showcase/) · [API 參考](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## 特色

- **純 Go，六個建置目標**：無需 `cgo`，一套程式碼建置至 macOS、iOS、Windows、Linux、Android 與 Web（[平台支援](../../docs/public/zh/platforms.md)）。
- **統一的 2D 與 3D 基礎**：共用固定步長迴圈、輸入系統、混音器、資源管線與場景管理，可在同一遊戲中自由混用 2D 與 3D。
- **不止於遊戲的 3D**：以純文字撰寫 glTF、PBR 與 CSG 場景並依時間軸播放，支援 GPU 或無頭算繪（[scenemodel](../../docs/public/zh/scenemodel.md)、[render3d](../../docs/public/zh/render3d.md)、[cutscene](../../docs/public/zh/cutscene.md)）。
- **視覺化場景編輯器與啟動器**：執行 `go tool game editor` 或安裝獨立桌面應用，即時編輯 2D/3D 場景（[編輯器](../../docs/public/zh/editor.md)、[啟動器](../../docs/public/zh/launcher.md)）。
- **全純文字 YAML**：場景、預製體、材質、動畫、資料表與專案設定皆為帶版本與 Schema 驗證的 YAML（[檔案格式](../../docs/public/zh/formats.md)）。
- **為 AI 程式智能體打造**：內建 `llms.txt`、JSON Schema、[`mcp`](../../docs/public/zh/mcp.md) 執行期檢查、[`statedump`](../../docs/public/zh/statedump.md) 狀態差異與[智能體技能](../../docs/public/zh/agent-skill.md)。

## 快速開始

需要 **Go 1.27.5+** 與 **NSGo `v0.7.0+`**（建置 iOS 需要 macOS 與 Xcode）。

```sh
# 1. 建立新專案（使用 -template <name> 從 27 個範本中選擇）
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. 原生熱重載執行
cd mygame
go tool nsgo dev

# 3. 在瀏覽器中執行（WebAssembly）
go tool nsgo dev -target web
```

亦可從 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest) 下載獨立桌面版 **NSGo Game Editor**、透過 Go 直接啟動，或安裝智能體技能：

```sh
# 安裝獨立版 NSGo Game Editor（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# 或直接透過 Go 啟動場景編輯器
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# 安裝智能體技能
bunx skills add nsgo-dev/nsgo-game
```

閱讀[快速開始](../../docs/public/zh/getting-started.md)或 9 章[教學：Star Catcher](../../docs/public/zh/tutorial.md)，從零打造完整遊戲。

## 套件概覽

依需求從 `github.com/nsgo-dev/nsgo-game/pkg/<name>` 匯入。於 [nsgo.games/packages](https://nsgo.games/packages/) 瀏覽完整目錄，或查閱 [API 穩定性](../../docs/public/zh/stability.md)。

| 領域 | 核心套件 |
| --- | --- |
| **核心 2D** | `gameloop`（[主迴圈](../../docs/public/zh/loop.md)）、`sprite`、`tilemap`、`tilemap/tileshape`、`scene`、`sceneformat`、`screen`、`input`、`sound`、`text`、`assets`、`resource`、`save`、`math2d`、`random`、`mempool`、`spatial`、`loaderr`（[錯誤](../../docs/public/zh/errors.md)）、`lfs`（[Git LFS](../../docs/public/zh/assets.md)）、`expr`（[運算式](../../docs/public/zh/expr.md)） |
| **物理與 AI** | `physics`（[2D 剛體](../../docs/public/zh/physics2d-rigid.md)）、`physics3d`、`ai`、`ai/cover3d`、`ai/perception3d`、`ai/smart3d`、`ai/tactical3d`、`pathfind`、`pathfind/navbake`、`pathfind3d`、`pathfind3d/navbake3d`、`vehicle3d` |
| **3D 與算繪** | `math3d`、`mesh3d`、`scene3d`、`render3d`、`fluid3d`、`gltf`、`ktx2`、`scenemodel`、`proctex`、`anim3d`、`world3d`、`voxel`（[Blender](../../docs/public/zh/3d-models-blender.md)） |
| **動畫與特效** | `tween`、`motion`、`animclip`、`skeletal`、`particles`、`pixelfx`、`lights2d`、`postfx`、`cutscene`、`camera`、`quality`、`sessionstats` |
| **玩法套件** | `flow`、`dialogue`、`entities`、`platformer`、`rooms`、`worldmap`、`fog`、`procgen`、`stats`、`tags`、`inventory`、`ability`、`cues`、`quest`、`loot`、`rpgdata`、`battle`、`spawn`、`cards`、`bullets`、`fighting`、`framedata`、`rts`、`rhythm`、`idle`、`vn`、`undo`、`cards/deck`、`farming`、`gametime`、`hostbridge`、`match3`、`mergegame`、`placement`、`progression` |
| **UI 與本地化** | `gameui`、`l10n`、`a11y` |
| **連線與線上** | `online/netplay`、`online/voice`、`online/gameserver`、`online/accounts`、`online/cloudsave`、`online/leaderboard`、`online/leaderboard/selfhost`、`online/achievements`、`online/presence`、`online/steam`、`online/steamworks`、`online/eos`、`online/liveops`、`online/storeverify`、`online/admin`、`online/audit`、`online/servicehealth`、`online/backend`、`online/wsclient`、`online/httpfetch`、`online/economy`、`online/records`、`online/social`、`online/realtime`、`online/lan`、`online/portmap`、`online/antiaddiction`、`modding`、`gameplugin` |
| **編輯器與工具** | `editor`、`launcher`（[啟動器](../../docs/public/zh/launcher.md)）、`project`、`tooling/refs`、`tooling/gamedebug`、`mcp`、`replay`、`statedump`、`tooling/playtest`、`gametest`、`softraster`、`placeholder`、`datatable`、`jsonschema`、`importsettings`、`tooling/library` |

## 範本與範例

執行 `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` 查看 27 個開箱即用的遊戲範本（平台跳躍、RPG、Roguelike、塔防、RTS、倖存者、回滾格鬥、連線合作、3D 動作、FPS、賽車、卡牌、音遊、視覺小說等），詳見[範本說明](../../docs/public/zh/templates.md)。

使用 `go tool nsgo dev ./examples/<name>` 本機執行範例，或於[演練場](https://nsgo.games/playground/)直接體驗：

| 範例 | 重點 | 原始碼 |
| --- | --- | --- |
| **Cave Run** | 搭配原生 HUD 與選單的 2D 平台遊戲 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 支援全部六個目標的俯視角地牢冒險 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 結合粒子與物理的雙搖桿射擊遊戲 | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | glTF 與 PBR 光照的 2D ↔ 3D 場景切換 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | 蒙皮角色、物理天空、陰影與 GPU 粒子 | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | 自帶場景編輯器與外掛的小型遊戲 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | 無 NSGo 應用的無頭固定步長伺服器（`go build`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 文件

| 主題 | 中文 | English |
| --- | --- | --- |
| 概覽與快速開始 | [概覽](../../docs/public/zh/index.md) · [快速開始](../../docs/public/zh/getting-started.md) | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) |
| 教學與範本 | [教學](../../docs/public/zh/tutorial.md) · [範本](../../docs/public/zh/templates.md) · [命令列](../../docs/public/zh/cli.md) | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) |
| 編輯器、格式與 3D | [編輯器](../../docs/public/zh/editor.md) · [檔案格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) |
| AI 智能體與 MCP | [MCP](../../docs/public/zh/mcp.md) · [智能體技能](../../docs/public/zh/agent-skill.md) | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) |
| 引擎遷移指南 | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) |
| 穩定性與發佈 | [穩定性](../../docs/public/zh/stability.md) · [平台支援](../../docs/public/zh/platforms.md) · [建置與發佈](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) |

## 建置目標與相容性

| `game` | Go | NSGo | 建置目標 |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS、iOS、Windows、Linux、Android、Web（[支援矩陣](../../docs/public/zh/platforms.md)） |

主機平台（Nintendo Switch、PlayStation、Xbox）因 SDK 受 NDA 限制且依賴 C 工具鏈而不在支援範圍內。實驗性目標見[平台支援](../../docs/public/zh/platforms.md)，簽章與商店打包見[建置與發佈](../../docs/public/zh/shipping.md)。

## 開發

修改程式碼前請先閱讀 [ARCHITECTURE.md](../../ARCHITECTURE.md)、[AGENTS.md](../../AGENTS.md) 與 [CONTRIBUTING.md](../../.github/CONTRIBUTING.md)。於儲存庫根目錄執行檢查與測試：

```sh
go tool nsgo check
go tool nsgo test ./...
```

問題、提案與計畫工作統一於 [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues) 追蹤，版本歷史見 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases)。

## 贊助

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## 授權條款

採用 [Apache-2.0 授權條款](../../LICENSE)。提交的貢獻亦適用相同授權。
