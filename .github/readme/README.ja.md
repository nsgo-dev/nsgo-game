<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game：Go でゲームを書き、ひとつのコードベースを 6 つのビルドターゲットに出荷" width="100%">
</h1>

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
  <strong><a href="https://nsgo.dev">NSGo</a> 向けの純粋な Go による 2D・3D ゲームエンジン兼リアルタイム 3D ツールキット。ひとつのコードベースで macOS、iOS、Windows、Linux、Android、Web に対応します。</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Web サイト</a> ·
  <a href="https://nsgo.games/docs/">ドキュメント</a> ·
  <a href="https://nsgo.games/zh/docs/">中国語ドキュメント</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">ショーケース</a> ·
  <a href="https://nsgo.games/docs/api/">API リファレンス</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game**（`github.com/nsgo-dev/game`）は、[NSGo](https://github.com/nsgo-dev/nsgo) アプリで完全な 2D・3D ゲームを作って出荷するために必要なものをすべて追加します。すべて純粋な Go で書かれており、手書きの C は一切ありません。

ゲームはひとつの NSGo ビュー（`Canvas`、ピクセルバッファ、シェーダー、GPU ビュー）に描画され、HUD、ポーズ画面、ダイアログ、設定画面は通常のネイティブ NSGo ビューのまま、ネイティブのタイポグラフィ、入力メソッド、アクセシビリティを備えます。各パッケージは個別にインポートでき、NSGo の公開 API だけを使うため、アプリがインポートしていないパッケージは一切リンクされません。

## 特長

- **純粋な Go、6 つのビルドターゲット**：ひとつの Go コードベースを **macOS、iOS、Windows、Linux、Android、Web** に出荷できます。手書きの C も `cgo` も不要です（[プラットフォームサポート](../../docs/en/platforms.md)）。
- **ゲームは描画、UI はネイティブ**：ゲーム世界はひとつのビューに 60 fps またはディスプレイのリフレッシュレートで描画し、スコア、メニュー、ダイアログはネイティブの NSGo ビューのまま保てます。
- **2D と 3D で共通の基盤**：固定ステップの `gameloop.Loop`、入力アクション、サウンドミキサー、アセット、セーブ、シーン遷移は 2D と 3D で共通なので、ひとつのゲームの中で自由に組み合わせられます。
- **ゲーム以外の 3D にも**：プリミティブ、glTF モデル、CSG ソリッドで 3D シーンをテキストファイルに記述し、シーク可能なカットシーンのタイムラインで再生し、GPU でもウィンドウなしのヘッドレスでもレンダリングできます。[Kiln](https://github.com/nsgo-dev/kiln-app) のようなツールも同じパッケージで動いています（[scenemodel](../../docs/en/scenemodel.md)、[render3d](../../docs/en/render3d.md)、[cutscene](../../docs/en/cutscene.md)）。
- **ビジュアルな 2D・3D シーンエディタ**：`go tool game editor` を実行すると、ライブビューポート、シーン階層、インスペクタ、トランスフォームギズモ、アセットブラウザ、Go プラグイン API が使えます（[エディタガイド](../../docs/en/editor.md)）。
- **すべてがプレーンテキストの YAML**：シーン、プレハブ、マテリアル、アニメーション、データテーブル、弾幕パターン、クエスト、入力マップ、プロジェクト設定は、バージョン付きでスキーマ検証される YAML です。Git でのレビューがしやすく、人間にも AI エージェントにも編集しやすい形式です（[ファイル形式](../../docs/en/formats.md)）。
- **AI コーディングエージェント向けの設計**：`llms.txt` / `llms-full.txt`、JSON Schema、[`game/mcp`](../../docs/en/mcp.md) による実行時のシーン検査、決定的な [`statedump`](../../docs/en/statedump.md) の差分、インストール可能な [Agent Skill](../../docs/en/agent-skill.md) を同梱しています。
- **141 のモジュール式パッケージと 23 のスターターテンプレート**：スプライト、タイルマップ、剛体物理から glTF PBR レンダリング、専用サーバー、セルフホストのリーダーボードまで、すべてのパッケージにドキュメントがあり、`stable` または `experimental` と明記されています（[API の安定性](../../docs/en/stability.md)）。

## クイックスタート

**Go 1.27+** と **NSGo `v0.4.0+`** が必要です（iOS ビルドには macOS と Xcode が必要）。

```sh
# 1. 新しいゲームプロジェクトを作成（-template <name> を付けると 17 ジャンルから選択可能）
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. ネイティブで実行し、保存時にホットリロード
cd mygame
go tool nsgo dev

# 3. ブラウザで実行（WebAssembly）
go tool nsgo dev -target web
```

または、スタンドアロンのデスクトップ版 **NSGo Game Editor** を [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) からダウンロードする（macOS `.dmg`、Windows `-setup.exe`、Linux `.AppImage`/`.deb`/`.pkg.tar.gz`。プロジェクトの作成、ゲームのプレイ、エクスポートのビルドには [go.dev/dl](https://go.dev/dl/) から入手した **Go 1.27+** が必要）、Go から起動する、あるいはコーディングエージェント向けのスキルをインストールすることもできます。

```sh
# スタンドアロンの NSGo Game Editor をインストール（macOS / Linux）
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# または Go から直接シーンエディタを実行
go run github.com/nsgo-dev/game/cmd/game@latest editor

# コーディングエージェント向けに Agent Skill をインストール
bunx skills add nsgo-dev/game
```

手順の全体は [はじめに](../../docs/en/getting-started.md)（[中文](../../docs/zh/getting-started.md)）を参照してください。全 9 章の [チュートリアル：Star Catcher](../../docs/en/tutorial.md)（[中文](../../docs/zh/tutorial.md)）では、空のプロジェクトから出荷できるゲームまでを順に作れます。

## パッケージ概要

`github.com/nsgo-dev/game` から必要なものだけをインポートします。全 141 パッケージのインタラクティブなカタログは [nsgo.games/packages](https://nsgo.games/packages/) で閲覧できます。[API の安定性](../../docs/en/stability.md)（[中文](../../docs/zh/stability.md)）も参照してください。

| 分野 | 主なパッケージ |
| --- | --- |
| **2D コア** | `game`（[ループ](../../docs/en/loop.md)）、`sprite`、`tilemap`、`tilemap/tileshape`、`scene`、`sceneformat`、`screen`、`input`、`sound`、`text`、`assets`、`resource`、`save`、`math2d`、`random`、`mempool`、`spatial`、`loaderr`（[エラー](../../docs/en/errors.md)） |
| **物理とナビゲーション** | `physics`（[2D 剛体](../../docs/en/physics2d-rigid.md)）、`physics3d`、`ai`、`ai/cover3d`、`ai/perception3d`、`pathfind`、`pathfind/navbake`、`pathfind3d`、`pathfind3d/navbake3d`、`vehicle3d` |
| **3D とレンダリング** | `math3d`、`scene3d`、`render3d`、`gltf`、`ktx2`、`scenemodel`、`anim3d`、`world3d`、`voxel`（[Blender ガイド](../../docs/en/3d-models-blender.md)） |
| **アニメーションと視覚効果** | `tween`、`motion`、`animclip`、`skeletal`、`particles`、`pixelfx`、`lights2d`、`postfx`、`cutscene`、`quality`、`sessionstats` |
| **ゲームプレイとジャンル別キット** | `flow`、`dialogue`、`entities`、`platformer`、`rooms`、`worldmap`、`fog`、`procgen`、`stats`、`tags`、`inventory`、`ability`、`cues`、`quest`、`loot`、`rpgdata`、`battle`、`spawn`、`cards`、`bullets`、`fighting`、`framedata`、`rts`、`rhythm`、`idle`、`vn`、`undo`、`cards/deck`、`farming`、`gametime`、`hostbridge`、`match3`、`mergegame`、`placement`、`progression` |
| **UI、ローカライズ、アクセシビリティ** | `gameui`、`l10n`、`a11y` |
| **マルチプレイとオンライン** | `online/netplay`、`online/gameserver`、`online/accounts`、`online/cloudsave`、`online/leaderboard`、`online/leaderboard/selfhost`、`online/achievements`、`online/presence`、`online/steam`、`online/steamworks`、`online/eos`、`online/liveops`、`online/admin`, `online/audit`、`online/servicehealth`、`online/backend`、`online/wsclient`、`online/economy`、`online/records`、`online/social`、`online/realtime`、`online/lan`、`online/portmap`、`online/antiaddiction`、`modding`、`gameplugin` |
| **エディタ、ツール、テスト** | `editor`、`project`、`tooling/refs`、`tooling/gamedebug`、`mcp`、`replay`、`statedump`、`tooling/playtest`、`gametest`、`softraster`、`placeholder`、`datatable`、`jsonschema`、`importsettings`、`tooling/library` |

## スターターテンプレート

`go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame`（または `nsgo init -template github.com/nsgo-dev/game/template/<name>`）で、17 ジャンルのいずれかについて動作しテスト済みのゲームを生成できます。詳しくは `go run github.com/nsgo-dev/game/cmd/game@latest new -list` を実行するか、[テンプレート](../../docs/en/templates.md)（[中文](../../docs/zh/templates.md)）を参照してください。

| 2D テンプレート | 説明 | 3D・特化型テンプレート | 説明 |
| --- | --- | --- | --- |
| `starter` | タップでスコアを稼ぐ最小構成の 2D スターター（デフォルト） | `action3d` | オービットカメラとアニメーションブレンドを備えた三人称 3D アクションアドベンチャー |
| `platformer2d` | コヨーテタイム、ジャンプバッファ、ルームを備えた横スクロールのプラットフォーマー | `fps3d` | ヒットスキャン/弾丸型の武器と AI のウェーブを備えた一人称 3D シューターのアリーナ |
| `rpg2d` | 分岐する会話、インベントリ、クエスト、セーブを備えた見下ろし型 RPG | `racing3d` | ライバル、チェックポイント、ベストラップのゴーストを備えた 3D レイキャスト車両のサーキットレース |
| `roguelike2d` | BSP による洞窟とドロップテーブルを備えた、シード指定の 5 フロアのターン制ローグライク | `fighting2d` | コマンド入力、コンボ、フレームデータ、CPU 対戦相手を備えた 1v1 の 2D 格闘ゲーム |
| `towerdefense2d` | アップグレード可能なタワー、YAML による敵のウェーブ、経済システム、残機 | `cards2d` | YAML のデッキと配札を備えたドラッグ＆ドロップ式の一人用カードゲーム |
| `rts2d` | 戦場の霧、フローフィールド、コントロールグループを備えたリアルタイムストラテジーの小規模戦 | `puzzle2d` | YAML のレベル、元に戻す/やり直し、星評価を備えたグリッドのスライドパズル |
| `shmup2d` | YAML の弾幕パターン、ウェーブ、3 段階のボスを備えた縦スクロールシューティング | `rhythm` | 譜面、オーディオクロック、レイテンシ補正を備えた 4 レーンのリズムゲーム |
| `idle` | ジェネレーター、アップグレード、巨大な数値、オフライン進行、プレステージ | `visualnovel` | バックログ、セーブ、EN/中文 を備えた Yarn Spinner による分岐型ビジュアルノベル |
| `coop2d` | 権威サーバー型の協力プレイ用ルームのルール：ルームコード、招待リンク、再参加、蘇生、リスポーン（通信層はまだなし） | | |
| `versus2d` | ロールバック型ネットコードによるオンライン 1 対 1 対戦：ゲーム自身が提供するリレー経由のルームコードと招待リンク、再戦、ローカル対戦 | | |

## プレイ可能なサンプル

サンプルは [Playground](https://nsgo.games/playground/) でブラウザから直接試せるほか、`go tool nsgo dev ./examples/<name>` でローカル実行もできます。

| サンプル | ジャンル / 主眼 | ソース |
| --- | --- | --- |
| **Cave Run** | ネイティブの HUD とメニューを備えた横スクロール 2D プラットフォーマー | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 6 つのターゲットすべてで動く見下ろし型タイルのダンジョンアドベンチャー | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | パーティクル、物理、入力を使ったツインスティックのアリーナシューター | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | 5,000 個のパーティクルを常時維持するパーティクルのストレステスト | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | 外部アセットを一切使わない、タッチ操作優先の 6×6 スライド式マッチ 3 | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | glTF のジオラマ、PBR ライティング、共通の入力/オーディオを使った 2D ↔ 3D のシーン切り替え | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | 独自のシーンエディタとエディタプラグインを同梱した小さなゲーム | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | 全 9 章の段階的なチュートリアルで作る完成版ゲーム | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | 選択肢、バックログ、オート、スキップを備えた 2 人のキャラクターによるビジュアルノベルのシーン | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | 通常の Go プロセスで動く固定ステップの対戦。NSGo アプリも cgo も不要（`nsgo dev` ではなく `go build`） | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## ドキュメント

| トピック | English | 简体中文 |
| --- | --- | --- |
| 概要とアーキテクチャ | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| インストールと最初のゲーム | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| 全 9 章のウォークスルー | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| ビジュアルシーンエディタ | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| プレーンテキストの YAML 形式とスキーマ | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| スターターテンプレートと CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D と Blender パイプライン | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI エージェントと MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| 他のエンジンからの移行 | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API の安定性、プラットフォーム、出荷 | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## リポジトリ構成

```text
game/
├─ go.mod / go.work     Go モジュール github.com/nsgo-dev/game（ルートに Go ファイルなし、ライブラリは pkg/ 配下）
├─ cmd/                 ユーザーに配布するバイナリ（game、nsgo-game、editor、各サービスのデーモン）
├─ internal/            サブツリー間で共有するヘルパー、CLI の実装、リポジトリ内専用ライブラリ、リポジトリ全体のチェック、sizeprobe の CI フィクスチャ
├─ pkg/                 ライブラリパッケージ（github.com/nsgo-dev/game/pkg/<name>）
│  ├─ online/           オンラインサービスと netplay
│  ├─ tooling/          リリースビルドにはリンクされないビルド・開発時ツール
│  └─ editor/           シーンエディタ（theme/、keychain/、editorcmd/、editormcp/、internal/<feature>/）
├─ template/            game new / nsgo init 用の 23 個の Go モジュール形式スターターテンプレート
├─ examples/            プレイ可能なサンプルゲーム、専用サーバーとビジュアルノベルのサンプル、全 9 章のチュートリアル
├─ library/             共有のアセット・プラグイン・テンプレートライブラリのインデックス
├─ skills/              Agent Skills パッケージ（bunx skills add nsgo-dev/game）
├─ docs/                2 言語のサイトドキュメント（en/ と zh/）
├─ docs/design/editor/       pkg/editor が実装するエディタのデザインアートボード
├─ apps/website/             公式サイト https://nsgo.games（TanStack Start + React）
├─ tools/benchmarks/          ベンチマークのベースラインとパッケージサイズの上限
├─ tools/               コントリビューター向けツールモジュール（changelog、agenteval、gameschema、gameapi、pixelfxref）
└─ .github/changelog.d/         リリース時の変更履歴フラグメント
```

## ターゲットと互換性

| `game` | Go | NSGo | ビルドターゲット |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS、iOS、Windows、Linux、Android、Web（[機能マトリクス](../../docs/en/platforms.md)） |

機能のサポート状況と CI のテスト範囲はターゲットごとに異なります。機能ごとのマトリクス、実験的ターゲット（HarmonyOS、tvOS、watchOS、ミニプログラム）、上流の未対応事項へのリンクは [プラットフォームサポート](../../docs/en/platforms.md)（[中文](../../docs/zh/platforms.md)）を参照してください。家庭用ゲーム機（Nintendo Switch、PlayStation、Xbox）は対象外です。それらの SDK は NDA の対象で C のツールチェーンを必要としますが、NSGo とこのリポジトリは手書きの C を含まない純粋な Go だからです。署名、公証、ストア向けパッケージング、クロスターゲットの `nsgo check` については [ビルドと出荷](../../docs/en/shipping.md) を参照してください。

## コントリビューションとライセンス

コントリビューションを歓迎します。ローカルでのテストコマンド、クロスターゲットのチェック、コーディング規約、プルリクエストのガイドラインは [CONTRIBUTING.md](../CONTRIBUTING.md) を参照してください。

[Apache-2.0 License](../../LICENSE) の下でライセンスされています。
