<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../../.github/banner/en-dark.webp">
    <source media="(prefers-color-scheme: light)" srcset="../../.github/banner/en-light.webp">
    <img src="../../.github/banner/en-light.webp" alt="NSGo Game: Go로 게임을 작성하고 하나의 코드베이스로 6개 타깃에 배포" width="100%">
  </picture>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <strong>한국어</strong> |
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
  <a href="https://github.com/nsgo-dev/nsgo-game/releases/latest"><img alt="릴리스" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/nsgo-game"><img alt="Go 레퍼런스" src="https://pkg.go.dev/badge/github.com/nsgo-dev/nsgo-game.svg"></a>
  <a href="../../LICENSE"><img alt="라이선스" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.dev">NSGo</a>용 순수 Go 2D/3D 게임 엔진 및 실시간 3D 툴킷 — macOS, iOS, Windows, Linux, Android, Web에 하나의 코드베이스로 배포합니다.
</p>

**NSGo Game**(`github.com/nsgo-dev/nsgo-game`)은 단일 NSGo 뷰에 게임을 그리면서 HUD, 메뉴, 대화 상자는 네이티브 NSGo 뷰로 유지합니다. 모든 패키지는 독립적으로 임포트되며 수동 C 코드 없이 NSGo 공개 API만 사용합니다.

[웹사이트](https://nsgo.games) · [문서](https://nsgo.games/docs/) · [플레이그라운드](https://nsgo.games/playground/) · [쇼케이스](https://nsgo.games/showcase/) · [API 레퍼런스](https://nsgo.games/docs/api/) · [llms.txt](https://nsgo.games/llms.txt)

## 주요 기능

- **순수 Go, 6개 빌드 타깃**: `cgo` 없이 macOS, iOS, Windows, Linux, Android, Web으로 빌드([플랫폼 지원](../../docs/public/en/platforms.md)).
- **통합 2D & 3D 기반**: 고정 스텝 루프, 입력, 사운드 믹서, 에셋 파이프라인, 씬 관리를 공유해 한 게임에서 2D와 3D를 자유롭게 혼합.
- **게임을 넘는 3D**: glTF, PBR, CSG 씬을 타임라인으로 재생하고 GPU 또는 헤드리스로 렌더링([scenemodel](../../docs/public/en/scenemodel.md), [render3d](../../docs/public/en/render3d.md), [cutscene](../../docs/public/en/cutscene.md)).
- **비주얼 씬 에디터 & 런처**: `go tool game editor` 또는 독립 데스크톱 앱으로 2D/3D 씬 실시간 편집([에디터](../../docs/public/en/editor.md), [런처](../../docs/public/en/launcher.md)).
- **모든 파일이 평문 YAML**: 씬, 프리팹, 머티리얼, 애니메이션, 데이터 테이블, 설정을 버전과 스키마 검증이 있는 YAML로 저장([파일 형식](../../docs/public/en/formats.md)).
- **AI 코딩 에이전트 지원**: `llms.txt`, JSON Schema, [`mcp`](../../docs/public/en/mcp.md) 런타임 검사, [`statedump`](../../docs/public/en/statedump.md) diff, [Agent Skill](../../docs/public/en/agent-skill.md) 제공.

## 빠른 시작

**Go 1.27.5+** 및 **NSGo `v0.7.0+`**가 필요합니다(iOS 빌드는 macOS 및 Xcode 필요).

```sh
# 1. 새 프로젝트 생성 (-template <name>으로 27개 템플릿 중 선택)
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new mygame

# 2. 핫 리로드로 네이티브 실행
cd mygame
go tool nsgo dev

# 3. 브라우저에서 실행 (WebAssembly)
go tool nsgo dev -target web
```

[GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases/latest)에서 독립형 **NSGo Game Editor**를 내려받거나 Go로 실행하고 Agent Skill을 설치할 수 있습니다.

```sh
# 독립형 NSGo Game Editor 설치 (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/nsgo-game/releases/latest/download/install.sh | sh

# 또는 Go로 에디터 직접 실행
go run github.com/nsgo-dev/nsgo-game/cmd/game@latest editor

# Agent Skill 설치
bunx skills add nsgo-dev/nsgo-game
```

[Getting Started](../../docs/public/en/getting-started.md) 또는 9장 구성의 [Star Catcher 튜토리얼](../../docs/public/en/tutorial.md)에서 전체 과정을 확인하세요.

## 패키지 개요

`github.com/nsgo-dev/nsgo-game/pkg/<name>`에서 필요한 패키지만 임포트하세요. 전체 목록은 [nsgo.games/packages](https://nsgo.games/packages/), 안정성은 [API Stability](../../docs/public/en/stability.md)를 참고하세요.

| 영역 | 주요 패키지 |
| --- | --- |
| **코어 2D** | `gameloop` ([Loop](../../docs/public/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errors](../../docs/public/en/errors.md)), `lfs` ([Git LFS](../../docs/public/en/assets.md)), `expr` ([Expressions](../../docs/public/en/expr.md)) |
| **물리 & AI** | `physics` ([2D Rigid](../../docs/public/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `ai/smart3d`, `ai/tactical3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & 렌더링** | `math3d`, `mesh3d`, `scene3d`, `render3d`, `fluid3d`, `gltf`, `ktx2`, `scenemodel`, `proctex`, `anim3d`, `world3d`, `voxel` ([Blender](../../docs/public/en/3d-models-blender.md)) |
| **애니메이션 & FX** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `camera`, `quality`, `sessionstats` |
| **게임플레이** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI & L10n** | `gameui`, `l10n`, `a11y` |
| **온라인** | `online/netplay`, `online/voice`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/storeverify`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/httpfetch`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **에디터 & 도구** | `editor`, `launcher` ([Launcher](../../docs/public/en/launcher.md)), `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## 템플릿 및 예제

`go run github.com/nsgo-dev/nsgo-game/cmd/game@latest new -list`로 27개 스타터 템플릿(2D 플랫포머, RPG, 로그라이크, 타워 디펜스, RTS, 서바이버, 롤백 대전, 협동 멀티, 3D 액션, FPS, 레이싱, 카드, 리듬, 비주얼 노벨 등)을 확인하세요([Templates](../../docs/public/en/templates.md)).

`go tool nsgo dev ./examples/<name>`로 로컬에서 실행하거나 [Playground](https://nsgo.games/playground/)에서 체험해 보세요.

| 예제 | 초점 | 소스 |
| --- | --- | --- |
| **Cave Run** | 네이티브 HUD·메뉴가 있는 2D 플랫포머 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 6개 타깃 전체를 지원하는 탑다운 던전 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 파티클과 물리를 활용한 트윈스틱 슈터 | [`examples/starburst`](../../examples/starburst/) |
| **Lantern 3D** | glTF와 PBR을 사용한 2D ↔ 3D 씬 전환 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Showcase 3D** | 스키닝 캐릭터, 물리 하늘, 그림자, GPU 파티클 | [`examples/showcase3d`](../../examples/showcase3d/) |
| **Field Medic** | 자체 씬 에디터와 플러그인을 포함한 소형 게임 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Dedicated Server** | NSGo 앱 없는 헤드리스 고정 스텝 서버(`go build`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 문서

| 주제 | English | 简体中文 |
| --- | --- | --- |
| 개요 및 시작 | [Overview](../../docs/public/en/index.md) · [Getting Started](../../docs/public/en/getting-started.md) | [概览](../../docs/public/zh/index.md) · [快速开始](../../docs/public/zh/getting-started.md) |
| 튜토리얼 및 CLI | [Star Catcher](../../docs/public/en/tutorial.md) · [Templates](../../docs/public/en/templates.md) · [CLI](../../docs/public/en/cli.md) | [教程](../../docs/public/zh/tutorial.md) · [模板](../../docs/public/zh/templates.md) · [命令行](../../docs/public/zh/cli.md) |
| 에디터, 형식, 3D | [Editor](../../docs/public/en/editor.md) · [Formats](../../docs/public/en/formats.md) · [Schemas](../../docs/public/en/schemas.md) · [Blender](../../docs/public/en/3d-models-blender.md) | [编辑器](../../docs/public/zh/editor.md) · [文件格式](../../docs/public/zh/formats.md) · [Schema](../../docs/public/zh/schemas.md) · [Blender](../../docs/public/zh/3d-models-blender.md) |
| AI 에이전트 & MCP | [MCP](../../docs/public/en/mcp.md) · [Agent Skill](../../docs/public/en/agent-skill.md) | [MCP](../../docs/public/zh/mcp.md) · [智能体技能](../../docs/public/zh/agent-skill.md) |
| 엔진 마이그레이션 | [Godot](../../docs/public/en/from-godot.md) · [Unity](../../docs/public/en/from-unity.md) · [Unreal](../../docs/public/en/from-unreal.md) · [Ebitengine](../../docs/public/en/from-ebitengine.md) · [GameMaker](../../docs/public/en/from-gamemaker.md) · [Construct](../../docs/public/en/from-construct.md) · [RPG Maker](../../docs/public/en/from-rpgmaker.md) | [Godot](../../docs/public/zh/from-godot.md) · [Unity](../../docs/public/zh/from-unity.md) · [Unreal](../../docs/public/zh/from-unreal.md) · [Ebitengine](../../docs/public/zh/from-ebitengine.md) · [GameMaker](../../docs/public/zh/from-gamemaker.md) · [Construct](../../docs/public/zh/from-construct.md) · [RPG Maker](../../docs/public/zh/from-rpgmaker.md) |
| 안정성 및 배포 | [API Stability](../../docs/public/en/stability.md) · [Platforms](../../docs/public/en/platforms.md) · [Shipping](../../docs/public/en/shipping.md) · [Steam](../../docs/public/en/steam.md) | [稳定性](../../docs/public/zh/stability.md) · [平台支持](../../docs/public/zh/platforms.md) · [构建与发布](../../docs/public/zh/shipping.md) · [Steam](../../docs/public/zh/steam.md) |

## 타깃 및 호환성

| `game` | Go | NSGo | 빌드 타깃 |
| --- | --- | --- | --- |
| `v0.7.0` | `1.27.5+` | `v0.7.0+` | macOS, iOS, Windows, Linux, Android, Web ([지원 매트릭스](../../docs/public/en/platforms.md)) |

콘솔(Nintendo Switch, PlayStation, Xbox)은 SDK NDA 및 C 툴체인 요구사항으로 인해 지원 대상에서 제외됩니다. 실험적 타깃은 [Platform Support](../../docs/public/en/platforms.md), 서명 및 스토어 패키징은 [Building & Shipping](../../docs/public/en/shipping.md)을 참조하세요.

## 개발

코드를 수정하기 전에 [ARCHITECTURE.md](../../ARCHITECTURE.md), [AGENTS.md](../../AGENTS.md), [CONTRIBUTING.md](../../.github/CONTRIBUTING.md)를 읽으세요. 저장소 루트에서 검사와 테스트를 실행합니다.

```sh
go tool nsgo check
go tool nsgo test ./...
```

버그, 제안, 계획은 [GitHub Issues](https://github.com/nsgo-dev/nsgo-game/issues)에서 추적하며 릴리스 이력은 [GitHub Releases](https://github.com/nsgo-dev/nsgo-game/releases)에 있습니다.

## 후원

<a href="https://blacksmith.sh"><img src="../../.github/sponsors/blacksmith-powered-wob.png" alt="CI powered by Blacksmith" width="300"></a>
<a href="https://getmac.io"><img alt="Builds Powered by GetMac" src="https://getmac.io/badge.svg"></a>

## 라이선스

[Apache-2.0 라이선스](../../LICENSE)로 배포됩니다. 모든 기여도 동일한 라이선스로 수락됩니다.
