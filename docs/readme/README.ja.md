<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: Go でゲームを書き、1 つのコードベースを 6 つのターゲットへ出荷" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <strong>日本語</strong> |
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
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="リリース" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go リファレンス" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="ライセンス" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev">NSGo</a> 向けの純 Go 製 2D・3D ゲームエンジン＆リアルタイム 3D ツールキット — macOS、iOS、Windows、Linux、Android、Web へ単一コードベースで出荷。
</p>

**NSGo Game**（`github.com/nsgo-dev/nsgo-game`）は 1 つの NSGo ビューにゲームを描画しつつ、HUD・メニュー・ダイアログはネイティブ NSGo ビューのまま維持します。各パッケージは独立してインポートでき、手書き C なしで NSGo 公開 API のみを使用します。

[ウェブサイト](https://nsgo.games) · [ドキュメント](https://nsgo.games/docs/) · [プレイグラウンド](https://nsgo.games/playground/) · [ショーケース](https://nsgo.games/showcase/) · [API リファレンス](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## 主な機能

- **純 Go・6 ターゲット対応**：`cgo` なしで macOS、iOS、Windows、Linux、Android、Web へビルド（[プラットフォーム対応](../../docs/public/en/platforms.md)）。
- **2D・3D 共通基盤**：固定ステップループ、入力、サウンドミキサー、アセット管理、シーン遷移を共有し、1 つのゲームで 2D と 3D を自由に混在。
- **ゲーム以外の 3D 用途**：glTF・PBR・CSG シーンをタイムライン再生し、GPU またはヘッドレスで描画（[scenemodel](../../docs/public/en/scenemodel.md)、[render3d](../../docs/public/en/render3d.md)、[cutscene](../../docs/public/en/cutscene.md)）。
- **ビジュアルエディタ＆ランチャー**：`go tool game editor` や単体デスクトップアプリで 2D/3D シーンをライブ編集（[エディタ](../../docs/public/en/editor.md)、[ランチャー](../../docs/public/en/launcher.md)）。
- **すべてプレーンテキスト YAML**：シーン、プレハブ、マテリアル、アニメーション、データ表、設定をスキーマ検証付き YAML で管理（[ファイル形式](../../docs/public/en/formats.md)）。
- **AI コーディングエージェント対応**：`llms.txt`、JSON Schema、[`mcp`](../../docs/public/en/mcp.md) 実行時検査、[`statedump`](../../docs/public/en/statedump.md) 差分、[Agent Skill](../../docs/public/en/agent-skill.md) を同梱。

## クイックスタート

**Go 1.27.5+** と **NSGo `v0.7.0+`** が必要です（iOS ビルドには macOS と Xcode が必要）。

```sh
# 1. 新規プロジェクト作成（-template <name> で 27 種類から選択）
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. ホットリロード付きでネイティブ実行
cd mygame
go tool nsgo dev

# 3. ブラウザで実行（WebAssembly）
go tool nsgo dev -target web
```

[GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest) から単体デスクトップ版 **NSGo Game Editor** を入手するか、Go から起動、または Agent Skill を導入できます。

```sh
# 単体版 NSGo Game Editor のインストール（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# または Go からエディタを直接起動
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Agent Skill をインストール
bunx skills add nsgo-dev/nsgo-game
```

詳細は [Getting Started](../../docs/public/en/getting-started.md) や全 9 章の [Star Catcher チュートリアル](../../docs/public/en/tutorial.md) を参照してください。

## パッケージ概要

必要なものだけ `github.com/nsgo-dev/nsgo-game/pkg/<name>` からインポートできます。全体一覧は [nsgo.games/packages](https://nsgo.games/packages/)、安定度は [API Stability](../../docs/public/en/stability.md) を参照してください。

| 分野 | 主なパッケージ |
| --- | --- |
| **コア 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **物理・AI** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D・描画** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **アニメ・FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **ゲームプレイ** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI・L10n** | `gameui`, `l10n`, `a11y` |
| **オンライン** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **エディタ・ツール** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## テンプレートとサンプル

27 種のテンプレート（2D プラットフォーマー、RPG、ローグライク、タワーディフェンス、RTS、サバイバー、対戦格闘、協力マルチ、3D アクション、FPS、レース、カード、音ゲー、ノベル等）は `go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list` で一覧できます（[Templates](../../docs/public/en/templates.md)）。

`go tool nsgo dev ./examples/<name>` でローカル実行するか、[Playground](https://nsgo.games/playground/) でお試しください。

| サンプル | 焦点 | ソース |
| --- | --- | --- |
| **Cave Run** | ネイティブ HUD・メニュー付き 2D プラットフォーマー | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 全 6 ターゲット対応の見下ろし型ダンジョン | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | パーティクルと物理を備えたツインスティックシューター | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | glTF と PBR による 2D ↔ 3D シーン切替 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | スキニング、物理空、影、GPU パーティクル | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | 専用シーンエディタとプラグインを同梱する小型ゲーム | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | NSGo アプリ不要のヘッドレス固定ステップサーバー（`go build`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## ドキュメント

| トピック | English | 简体中文 |
| --- | --- | --- |
| 概要・入門 | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| チュートリアル・CLI | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| エディタ・形式・3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| AI エージェント・MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| 他エンジンからの移行 | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| 安定性・出荷 | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## ターゲットと互換性

| `game` | Go | NSGo | ビルドターゲット |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web（[対応表](../../docs/public/en/platforms.md)） |

家庭用ゲーム機（Nintendo Switch、PlayStation、Xbox）は SDK の NDA と C ツールチェーン要件のため対象外です。実験的ターゲットは [Platform Support](../../docs/public/en/platforms.md)、署名やストア配布は [Building & Shipping](../../docs/public/en/shipping.md) を参照してください。

## 開発

コードを変更する前に [ARCHITECTURE.md](../../ARCHITECTURE.md)、[AGENTS.md](../../AGENTS.md)、[CONTRIBUTING.md](../../.github/CONTRIBUTING.md) を読んでください。リポジトリルートで検証とテストを実行します。

```sh
go tool nsgo check
go tool nsgo test ./...
```

バグや提案・計画は [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues)、リリース履歴は [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases) で管理しています。

## スポンサー

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## ライセンス

[Apache-2.0 ライセンス](../../LICENSE)の下で公開されています。コントリビューションも同じライセンスで受け入れられます。
