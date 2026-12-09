<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game：用 Go 撰寫遊戲，一套程式碼發佈到六個建置目標" width="100%">
</h1>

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
  <strong>為 <a href="https://nsgo.dev">NSGo</a> 打造的純 Go 2D 與 3D 遊戲引擎和即時 3D 工具包：一套程式碼涵蓋 macOS、iOS、Windows、Linux、Android 和 Web。</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">官網</a> ·
  <a href="https://nsgo.games/docs/">英文文件</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文件</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">作品展示</a> ·
  <a href="https://nsgo.games/docs/api/">API 參考</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game**（`github.com/nsgo-dev/game`）為 [NSGo](https://github.com/nsgo-dev/nsgo) 應用程式補齊了建置與發佈完整 2D、3D 遊戲所需的一切，全部以純 Go 撰寫，沒有任何手寫 C。

遊戲畫面繪製在一個 NSGo 視圖中（`Canvas`、像素緩衝區、著色器或 GPU 視圖），HUD、暫停畫面、對話框和設定頁則仍是一般的原生 NSGo 視圖，保有原生的字體排版、輸入法和無障礙支援。每個套件都可以單獨匯入，而且只使用 NSGo 的公開 API，應用程式沒有匯入的套件不會被連結進來。

## 特色

- **純 Go，六個建置目標**：一套 Go 程式碼發佈到 **macOS、iOS、Windows、Linux、Android 和 Web**，不含手寫 C，也不用 `cgo`（[平台支援](../../docs/zh/platforms.md)）。
- **繪製的遊戲畫面，原生的介面**：在單一視圖中以 60 fps 或螢幕更新率算繪遊戲世界，分數、選單和對話框仍是原生 NSGo 視圖。
- **2D 與 3D 共用同一套基礎**：固定步長的 `gameloop.Loop`、輸入動作、混音器、資源、存檔和場景切換在 2D 與 3D 之間共用，同一款遊戲裡可以自由混用兩者。
- **不只用於遊戲的 3D**：用基本體、glTF 模型和 CSG 實體在文字檔裡描述 3D 場景，在可跳轉的過場時間軸上播放，再用 GPU 或無視窗的 headless 方式算繪；[Kiln](https://github.com/nsgo-dev/kiln-app) 這類工具用的也是同一套套件（[scenemodel](../../docs/zh/scenemodel.md)、[render3d](../../docs/zh/render3d.md)、[cutscene](../../docs/zh/cutscene.md)）。
- **視覺化 2D 與 3D 場景編輯器**：執行 `go tool game editor`，即可使用即時視埠、場景階層、屬性檢視器、變換操作器、資源瀏覽器和 Go 外掛 API（[編輯器指南](../../docs/zh/editor.md)）。
- **一切皆為純文字 YAML**：場景、預製物件、材質、動畫、資料表、彈幕模式、任務、輸入對應和專案設定都是帶有版本號、經過 schema 驗證的 YAML，在 Git 中審查清楚，人和 AI 代理都容易編輯（[檔案格式](../../docs/zh/formats.md)）。
- **為 AI 程式設計代理而設計**：附帶 `llms.txt` / `llms-full.txt`、JSON Schema、透過 [`game/mcp`](../../docs/zh/mcp.md) 進行的執行期場景檢視、具決定性的 [`statedump`](../../docs/zh/statedump.md) 差異比對，以及可安裝的[代理技能](../../docs/zh/agent-skill.md)。
- **141 個模組化套件與 23 個入門範本**：從精靈圖、圖塊地圖、剛體物理到 glTF PBR 算繪、專用伺服器和自架排行榜，每個套件都有文件，並標示為 `stable` 或 `experimental`（[API 穩定性](../../docs/zh/stability.md)）。

## 快速開始

需要 **Go 1.27+** 和 **NSGo `v0.4.0+`**（建置 iOS 需要 macOS 和 Xcode）。

```sh
# 1. 建立新的遊戲專案（加上 -template <name> 可從 17 種類型中選擇）
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. 以原生方式執行，存檔時熱重載
cd mygame
go tool nsgo dev

# 3. 在瀏覽器中執行（WebAssembly）
go tool nsgo dev -target web
```

也可以從 [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) 下載獨立的桌面版 **NSGo Game Editor**（macOS `.dmg`、Windows `-setup.exe`、Linux `.AppImage`/`.deb`/`.pkg.tar.gz`；建立專案、執行遊戲和建置匯出需要從 [go.dev/dl](https://go.dev/dl/) 安裝 **Go 1.27+**），或是透過 Go 啟動它，或是安裝給程式設計代理使用的技能：

```sh
# 安裝獨立的 NSGo Game Editor（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# 或直接透過 Go 執行場景編輯器
go run github.com/nsgo-dev/game/cmd/game@latest editor

# 為程式設計代理安裝 Agent Skill
bunx skills add nsgo-dev/game
```

完整流程請見[快速開始](../../docs/zh/getting-started.md)，也可以跟著共 9 章的[教學：Star Catcher](../../docs/zh/tutorial.md)，從空專案一路做到發佈遊戲。

## 套件總覽

從 `github.com/nsgo-dev/game` 中只匯入你需要的部分。在 [nsgo.games/packages](https://nsgo.games/packages/) 瀏覽全部 141 個套件的互動式目錄，或查看 [API 穩定性](../../docs/zh/stability.md)。

| 領域 | 主要套件 |
| --- | --- |
| **2D 核心** | `game`（[迴圈](../../docs/zh/loop.md)）、`sprite`、`tilemap`、`tilemap/tileshape`、`scene`、`sceneformat`、`screen`、`input`、`sound`、`text`、`assets`、`resource`、`save`、`math2d`、`random`、`mempool`、`spatial`、`loaderr`（[錯誤](../../docs/zh/errors.md)） |
| **物理與導航** | `physics`（[2D 剛體](../../docs/zh/physics2d-rigid.md)）、`physics3d`、`ai`、`ai/cover3d`、`ai/perception3d`、`pathfind`、`pathfind/navbake`、`pathfind3d`、`pathfind3d/navbake3d`、`vehicle3d` |
| **3D 與算繪** | `math3d`、`scene3d`、`render3d`、`gltf`、`ktx2`、`scenemodel`、`anim3d`、`world3d`、`voxel`（[Blender 指南](../../docs/zh/3d-models-blender.md)） |
| **動畫與視覺特效** | `tween`、`motion`、`animclip`、`skeletal`、`particles`、`pixelfx`、`lights2d`、`postfx`、`cutscene`、`quality`、`sessionstats` |
| **玩法與類型套組** | `flow`、`dialogue`、`entities`、`platformer`、`rooms`、`worldmap`、`fog`、`procgen`、`stats`、`tags`、`inventory`、`ability`、`cues`、`quest`、`loot`、`rpgdata`、`battle`、`spawn`、`cards`、`bullets`、`fighting`、`framedata`、`rts`、`rhythm`、`idle`、`vn`、`undo`、`cards/deck`、`farming`、`gametime`、`hostbridge`、`match3`、`mergegame`、`placement`、`progression` |
| **介面、在地化與無障礙** | `gameui`、`l10n`、`a11y` |
| **多人與線上** | `online/netplay`、`online/gameserver`、`online/accounts`、`online/cloudsave`、`online/leaderboard`、`online/leaderboard/selfhost`、`online/achievements`、`online/presence`、`online/steam`、`online/steamworks`、`online/eos`、`online/liveops`、`online/admin`, `online/audit`、`online/servicehealth`、`online/backend`、`online/wsclient`、`online/economy`、`online/records`、`online/social`、`online/realtime`、`online/lan`、`online/portmap`、`online/antiaddiction`、`modding`、`gameplugin` |
| **編輯器、工具與測試** | `editor`、`project`、`tooling/refs`、`tooling/gamedebug`、`mcp`、`replay`、`statedump`、`tooling/playtest`、`gametest`、`softraster`、`placeholder`、`datatable`、`jsonschema`、`importsettings`、`tooling/library` |

## 入門範本

用 `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame`（或 `nsgo init -template github.com/nsgo-dev/game/template/<name>`）可以產生 17 種類型中任一種可執行、附測試的遊戲。執行 `go run github.com/nsgo-dev/game/cmd/game@latest new -list` 或閱讀[範本](../../docs/zh/templates.md)了解詳情。

| 2D 範本 | 說明 | 3D 與特色範本 | 說明 |
| --- | --- | --- | --- |
| `starter` | 最精簡的點擊得分 2D 入門專案（預設） | `action3d` | 第三人稱 3D 動作冒險，附環繞攝影機和動畫混合 |
| `platformer2d` | 橫向捲軸平台跳躍，附土狼時間、跳躍緩衝和房間 | `fps3d` | 第一人稱 3D 射擊競技場，附即時命中/拋射物武器和 AI 波次 |
| `rpg2d` | 俯視角 RPG，附分支對話、背包、任務和存檔 | `racing3d` | 3D 射線偵測車輛賽道競速，附對手、檢查點和最佳單圈幽靈 |
| `roguelike2d` | 以種子產生的 5 層回合制 Roguelike，附 BSP 洞窟和掉落表 | `fighting2d` | 1v1 2D 格鬥，附搓招輸入、連段、幀數資料和電腦對手 |
| `towerdefense2d` | 可升級的防禦塔、YAML 敵人波次、經濟系統和生命數 | `cards2d` | 拖放式單人卡牌遊戲，附 YAML 牌組和發牌 |
| `rts2d` | 即時戰略遭遇戰，附戰爭迷霧、流場尋路和編隊 | `puzzle2d` | 網格滑塊解謎，附 YAML 關卡、復原/重做和星級評分 |
| `shmup2d` | 縱向射擊，附 YAML 彈幕模式、波次和三階段 Boss | `rhythm` | 4 軌節奏遊戲，附譜面、音訊時鐘和延遲校準 |
| `idle` | 產生器、升級、大數值、離線收益和轉生 | `visualnovel` | 以 Yarn Spinner 製作的分支視覺小說，附回顧、存檔和 EN/中文 |
| `coop2d` | 權威端合作房間規則：房間代碼、邀請連結、重新加入、復活和重生（尚無傳輸層） | | |
| `versus2d` | 帶回滾網路同步的線上一對一對決，經由遊戲自帶中繼的房間代碼和邀請連結、再戰和本機對戰 | | |

## 可遊玩範例

在 [Playground](https://nsgo.games/playground/) 中直接用瀏覽器試玩範例，或用 `go tool nsgo dev ./examples/<name>` 在本機執行。

| 範例 | 類型 / 重點 | 原始碼 |
| --- | --- | --- |
| **Cave Run** | 橫向捲軸 2D 平台跳躍，附原生 HUD 和選單 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 俯視角圖塊地城冒險，支援全部六個目標 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 雙搖桿競技場射擊，涵蓋粒子、物理和輸入 | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | 粒子壓力測試，維持 5,000 個存活粒子 | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | 觸控優先的 6×6 滑動三消，不依賴任何外部資源 | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | 2D ↔ 3D 場景切換，附 glTF 立體場景、PBR 光照和共用的輸入/音訊 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | 自帶場景編輯器和編輯器外掛的小遊戲 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | 完整的 9 章逐步教學遊戲 | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | 雙角色視覺小說場景，附選項、回顧、自動和略過 | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | 在一般 Go 行程中執行的固定步長對局，不需要 NSGo 應用程式或 cgo（用 `go build`，而不是 `nsgo dev`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 文件

| 主題 | 文件 |
| --- | --- |
| 概覽與架構 | [概覽](../../docs/zh/index.md) |
| 安裝與第一款遊戲 | [快速開始](../../docs/zh/getting-started.md) |
| 9 章完整教學 | [教學：Star Catcher](../../docs/zh/tutorial.md) |
| 視覺化場景編輯器 | [場景編輯器](../../docs/zh/editor.md) |
| 純文字 YAML 格式與 Schema | [檔案格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| 入門範本與命令列 | [範本](../../docs/zh/templates.md) · [命令列](../../docs/zh/cli.md) |
| 3D 與 Blender 流程 | [從 Blender 匯入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI 代理與 MCP | [MCP](../../docs/zh/mcp.md) · [代理技能](../../docs/zh/agent-skill.md) |
| 從其他引擎遷移 | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API 穩定性、平台與發佈 | [API 穩定性](../../docs/zh/stability.md) · [平台支援](../../docs/zh/platforms.md) · [建置與發佈](../../docs/zh/shipping.md) · [發佈到 Steam](../../docs/zh/steam.md) |

## 儲存庫結構

```text
game/
├─ go.mod / go.work     Go 模組 github.com/nsgo-dev/game（根目錄無 Go 檔案，函式庫套件位於 pkg/）
├─ cmd/                 交付給使用者的執行檔（game、nsgo-game、editor 以及各服務常駐程式）
├─ internal/            跨子目錄共用的輔助程式碼、CLI 實作、僅供本儲存庫使用的函式庫、全儲存庫檢查和 sizeprobe CI 測試夾具
├─ pkg/                 函式庫套件（github.com/nsgo-dev/game/pkg/<name>）
│  ├─ online/           線上服務與 netplay
│  ├─ tooling/          正式版建置不會連結的建置與開發期工具
│  └─ editor/           場景編輯器（theme/、keychain/、editorcmd/、editormcp/、internal/<feature>/）
├─ template/            23 個 Go 模組形式的入門範本，供 game new / nsgo init 使用
├─ examples/            可遊玩的範例遊戲、專用伺服器與視覺小說範例，以及 9 章教學
├─ library/             共用的資源、外掛與範本庫索引
├─ skills/              Agent Skills 套件（bunx skills add nsgo-dev/game）
├─ docs/                雙語網站文件（en/ 和 zh/）
├─ docs/design/editor/       pkg/editor 所實作的編輯器設計畫板
├─ apps/website/             官網 https://nsgo.games（TanStack Start + React）
├─ tools/benchmarks/          效能基準基線和套件大小預算
├─ tools/               貢獻者工具模組（changelog、agenteval、gameschema、gameapi、pixelfxref）
└─ .github/changelog.d/         發佈變更記錄片段
```

## 目標平台與相容性

| `game` | Go | NSGo | 建置目標 |
| --- | --- | --- | --- |
| `v0.5.0` | `1.27+` | `v0.4.0+` | macOS、iOS、Windows、Linux、Android、Web（[功能矩陣](../../docs/zh/platforms.md)） |

各目標的功能支援和 CI 測試涵蓋範圍不同，逐項功能矩陣、實驗性目標（HarmonyOS、tvOS、watchOS 和小程式）以及上游缺口連結請見[平台支援](../../docs/zh/platforms.md)。遊戲主機（Nintendo Switch、PlayStation 和 Xbox）不在支援範圍內：它們的 SDK 受 NDA 約束且需要 C 工具鏈，而 NSGo 和本儲存庫是不含手寫 C 的純 Go 專案。簽署、公證、商店打包和跨目標 `nsgo check` 請見[建置與發佈](../../docs/zh/shipping.md)。

## 貢獻與授權

歡迎貢獻。本機測試指令、跨目標檢查、程式碼慣例和 Pull Request 指南請見 [CONTRIBUTING.md](../CONTRIBUTING.md)。

以 [Apache-2.0 授權條款](../../LICENSE)發佈。
