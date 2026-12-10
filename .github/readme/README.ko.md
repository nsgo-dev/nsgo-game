<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: Go로 게임을 작성하고 하나의 코드베이스를 여섯 개의 빌드 타깃으로 배포" width="100%">
</h1>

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
  <strong><a href="https://nsgo.dev">NSGo</a>용 순수 Go 2D &amp; 3D 게임 엔진이자 실시간 3D 툴킷 — 하나의 코드베이스로 macOS, iOS, Windows, Linux, Android, Web을 지원합니다.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">웹사이트</a> ·
  <a href="https://nsgo.games/docs/">문서</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">플레이그라운드</a> ·
  <a href="https://nsgo.games/showcase/">쇼케이스</a> ·
  <a href="https://nsgo.games/docs/api/">API 레퍼런스</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game**(`github.com/nsgo-dev/game`)은 [NSGo](https://github.com/nsgo-dev/nsgo) 앱에서 완전한 2D·3D 게임을 만들고 배포하는 데 필요한 모든 것을 제공합니다. 순수 Go만 사용하며 직접 작성한 C 코드는 전혀 없습니다.

게임은 하나의 NSGo 뷰(`Canvas`, 픽셀 버퍼, 셰이더 또는 GPU 뷰)에 그려지고, HUD, 일시 정지 화면, 대화 상자, 설정 화면은 네이티브 타이포그래피, 입력기, 접근성을 갖춘 일반 네이티브 NSGo 뷰로 남습니다. 모든 패키지는 독립적으로 import할 수 있고 NSGo의 공개 API만 사용하므로, 앱이 import하지 않은 패키지는 전혀 링크되지 않습니다.

## 주요 특징

- **순수 Go, 여섯 개의 빌드 타깃**: 하나의 Go 코드베이스를 **macOS, iOS, Windows, Linux, Android, Web**에 배포합니다. 직접 작성한 C나 `cgo`는 전혀 없습니다([플랫폼 지원](../../docs/en/platforms.md)).
- **게임은 직접 그리고, UI는 네이티브로**: 하나의 뷰에서 60 fps 또는 디스플레이 주사율로 게임 월드를 렌더링하면서, 점수, 메뉴, 대화 상자는 네이티브 NSGo 뷰로 유지합니다.
- **하나의 공통 기반 위의 2D와 3D**: 고정 스텝 `gameloop.Loop`, 입력 액션, 사운드 믹서, 에셋, 세이브, 씬 전환을 2D와 3D가 공유하므로 한 게임 안에서 둘을 자유롭게 섞을 수 있습니다.
- **게임을 넘어선 3D**: 프리미티브, glTF 모델, CSG 솔리드로 3D 씬을 텍스트 파일에 기술하고, 탐색 가능한 컷신 타임라인에서 재생하며, GPU 또는 창 없이 헤드리스로 렌더링합니다. [Kiln](https://github.com/nsgo-dev/kiln-app) 같은 도구도 같은 패키지로 동작합니다([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **비주얼 2D & 3D 씬 에디터**: `go tool game editor`를 실행하면 라이브 뷰포트, 씬 계층 구조, 인스펙터, 트랜스폼 기즈모, 에셋 브라우저, Go 플러그인 API를 사용할 수 있습니다([에디터 가이드](../../docs/en/editor.md)).
- **모든 것을 플레인 텍스트 YAML로**: 씬, 프리팹, 머티리얼, 애니메이션, 데이터 테이블, 탄막 패턴, 퀘스트, 입력 맵, 프로젝트 설정은 버전이 붙고 스키마로 검증되는 YAML입니다. Git에서 리뷰하기 깔끔하고 사람과 AI 에이전트 모두 편집하기 쉽습니다([파일 포맷](../../docs/en/formats.md)).
- **AI 코딩 에이전트를 위한 설계**: `llms.txt` / `llms-full.txt`, JSON Schema, [`game/mcp`](../../docs/en/mcp.md)를 통한 런타임 씬 검사, 결정적인 [`statedump`](../../docs/en/statedump.md) diff, 설치 가능한 [Agent Skill](../../docs/en/agent-skill.md)을 제공합니다.
- **141개의 모듈형 패키지와 23개의 스타터 템플릿**: 스프라이트, 타일맵, 강체 물리부터 glTF PBR 렌더링, 데디케이티드 서버, 자체 호스팅 리더보드까지, 모든 패키지에 문서가 있고 `stable` 또는 `experimental`로 표시되어 있습니다([API 안정성](../../docs/en/stability.md)).

## 빠른 시작

**Go 1.27+**와 **NSGo `v0.4.0+`**가 필요합니다(iOS 빌드에는 macOS와 Xcode가 필요합니다).

```sh
# 1. 새 게임 프로젝트 생성 (-template <name>을 추가하면 17개 장르 중에서 선택)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. 저장 시 핫 리로드와 함께 네이티브로 실행
cd mygame
go tool nsgo dev

# 3. 브라우저에서 실행 (WebAssembly)
go tool nsgo dev -target web
```

또는 [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest)에서 독립 실행형 데스크톱 **NSGo Game Editor**를 내려받거나(macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`. 프로젝트 생성, 게임 실행, 익스포트 빌드에는 [go.dev/dl](https://go.dev/dl/)의 **Go 1.27+**가 필요합니다), Go로 실행하거나, 코딩 에이전트용 스킬을 설치할 수 있습니다.

```sh
# 독립 실행형 NSGo Game Editor 설치 (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# 또는 Go로 씬 에디터를 직접 실행
go run github.com/nsgo-dev/game/cmd/game@latest editor

# 코딩 에이전트용 Agent Skill 설치
bunx skills add nsgo-dev/game
```

전체 과정은 [시작하기](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md))를 참고하거나, 빈 프로젝트에서 출시된 게임까지 이어지는 9장짜리 [튜토리얼: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md))를 따라가 보세요.

## 패키지 개요

`github.com/nsgo-dev/game`에서 필요한 것만 import하세요. 141개 패키지 전체의 인터랙티브 카탈로그는 [nsgo.games/packages](https://nsgo.games/packages/)에서 볼 수 있고, [API 안정성](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md))도 확인할 수 있습니다.

| 영역 | 주요 패키지 |
| --- | --- |
| **코어 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([오류](../../docs/en/errors.md)) |
| **물리 & 내비게이션** | `physics` ([2D 강체](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D & 렌더링** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Blender 가이드](../../docs/en/3d-models-blender.md)) |
| **애니메이션 & 시각 효과** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **게임플레이 & 장르 키트** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, 현지화 & 접근성** | `gameui`, `l10n`, `a11y` |
| **멀티플레이어 & 온라인** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **에디터, 도구 & 테스트** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## 스타터 템플릿

`go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame`(또는 `nsgo init -template github.com/nsgo-dev/game/template/<name>`)으로 17개 장르 중 어느 것이든 동작하고 테스트까지 갖춘 게임의 골격을 만들 수 있습니다. 자세한 내용은 `go run github.com/nsgo-dev/game/cmd/game@latest new -list`를 실행하거나 [템플릿](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md))을 읽어 보세요.

| 2D 템플릿 | 설명 | 3D & 특수 템플릿 | 설명 |
| --- | --- | --- | --- |
| `starter` | 탭해서 점수를 얻는 최소한의 2D 스타터(기본값) | `action3d` | 오빗 카메라와 블렌딩 애니메이션을 갖춘 3인칭 3D 액션 어드벤처 |
| `platformer2d` | 코요테 타임, 점프 버퍼, 룸을 갖춘 횡스크롤 플랫포머 | `fps3d` | 히트스캔/투사체 무기와 AI 웨이브가 있는 1인칭 3D 슈터 아레나 |
| `rpg2d` | 분기 대화, 인벤토리, 퀘스트, 세이브를 갖춘 탑다운 RPG | `racing3d` | 라이벌, 체크포인트, 베스트 랩 고스트가 있는 3D 레이캐스트 차량 서킷 레이서 |
| `roguelike2d` | BSP 동굴과 루트 테이블을 갖춘 시드 기반 5층 턴제 로그라이크 | `fighting2d` | 커맨드 입력, 콤보, 프레임 데이터, CPU 상대를 갖춘 1대1 2D 대전 격투 |
| `towerdefense2d` | 업그레이드 가능한 타워, YAML 적 웨이브, 경제 시스템과 목숨 | `cards2d` | YAML 덱과 딜을 갖춘 드래그 앤 드롭 싱글 플레이어 카드 게임 |
| `rts2d` | 전장의 안개, 플로 필드, 부대 지정을 갖춘 실시간 전략 소규모 전투 | `puzzle2d` | YAML 레벨, 실행 취소/다시 실행, 별점을 갖춘 그리드 슬라이딩 퍼즐 |
| `shmup2d` | YAML 탄막 패턴, 웨이브, 3페이즈 보스를 갖춘 종스크롤 슈터 | `rhythm` | 비트맵, 오디오 클록, 지연 보정을 갖춘 4레인 리듬 게임 |
| `idle` | 생산 시설, 업그레이드, 큰 수, 오프라인 진행, 환생(프레스티지) | `visualnovel` | 백로그, 세이브, EN/中文를 지원하는 Yarn Spinner 기반 분기형 비주얼 노벨 |
| `coop2d` | 서버 권한 방식의 협동 룸 규칙: 룸 코드, 초대 링크, 재접속, 부활, 리스폰(전송 계층은 아직 없음) | | |
| `versus2d` | 롤백 넷코드 기반 온라인 1대1 대전: 게임이 직접 제공하는 릴레이를 통한 룸 코드와 초대 링크, 재대결, 로컬 대전 | | |

## 플레이 가능한 예제

[플레이그라운드](https://nsgo.games/playground/)에서 브라우저로 바로 예제를 실행해 보거나, `go tool nsgo dev ./examples/<name>`으로 로컬에서 실행하세요.

| 예제 | 장르 / 초점 | 소스 |
| --- | --- | --- |
| **Cave Run** | 네이티브 HUD와 메뉴를 갖춘 횡스크롤 2D 플랫포머 | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | 여섯 개 타깃 모두에서 동작하는 탑다운 타일 던전 어드벤처 | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | 파티클, 물리, 입력을 활용한 트윈 스틱 아레나 슈터 | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | 5,000개의 파티클을 유지하는 파티클 스트레스 테스트 | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | 외부 에셋 없이 만든 터치 우선 6×6 슬라이딩 매치 3 | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | glTF 디오라마, PBR 라이팅, 공유 입력/오디오를 갖춘 2D ↔ 3D 씬 전환 | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | 자체 씬 에디터와 에디터 플러그인을 함께 배포하는 작은 게임 | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | 9장으로 구성된 단계별 튜토리얼의 완성 게임 | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | 선택지, 백로그, 자동 진행, 스킵을 갖춘 두 캐릭터 비주얼 노벨 씬 | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | NSGo 앱이나 cgo 없이 일반 Go 프로세스에서 돌아가는 고정 스텝 매치(`nsgo dev`가 아니라 `go build`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## 문서

| 주제 | English | 简体中文 |
| --- | --- | --- |
| 개요 & 아키텍처 | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| 설치 & 첫 게임 | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| 9장 구성 따라하기 | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| 비주얼 씬 에디터 | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| 플레인 텍스트 YAML 포맷 & 스키마 | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| 스타터 템플릿 & CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D & Blender 파이프라인 | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| AI 에이전트 & MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| 다른 엔진에서 이전하기 | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API 안정성, 플랫폼 & 배포 | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## 저장소 구조

```text
game/
├─ go.mod / go.work     Go 모듈 github.com/nsgo-dev/game (루트에 Go 파일 없음, 라이브러리 패키지는 pkg/ 하위)
├─ cmd/                 사용자에게 배포되는 바이너리 (game, nsgo-game, editor, 서비스 데몬)
├─ internal/            하위 트리 간 공유 헬퍼, CLI 구현, 저장소 전용 라이브러리, 저장소 전체 검사, sizeprobe CI 픽스처
├─ pkg/                 라이브러리 패키지 (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           온라인 서비스와 netplay
│  ├─ tooling/          릴리스 빌드에 링크되지 않는 빌드 및 개발 시점 도구
│  └─ editor/           씬 에디터 (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            game new / nsgo init용 Go 모듈 스타터 템플릿 23개
├─ examples/            플레이 가능한 샘플 게임, 데디케이티드 서버와 비주얼 노벨 샘플, 9장 구성 튜토리얼
├─ library/             공유 에셋, 플러그인, 템플릿 라이브러리 인덱스
├─ skills/              Agent Skills 패키지 (bunx skills add nsgo-dev/game)
├─ docs/                이중 언어 사이트 문서 (en/ 및 zh/)
├─ docs/design/editor/       pkg/editor가 구현하는 에디터 디자인 아트보드
├─ apps/website/             공식 사이트 https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          벤치마크 기준선과 패키지 크기 예산
├─ tools/               기여자용 도구 모듈 (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         릴리스 변경 로그 조각
```

## 타깃 & 호환성

| `game` | Go | NSGo | 빌드 타깃 |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([기능 매트릭스](../../docs/en/platforms.md)) |

기능 지원 범위와 CI 테스트 커버리지는 타깃마다 다릅니다. 기능별 매트릭스, 실험적 타깃(HarmonyOS, tvOS, watchOS, 미니 프로그램), 업스트림의 미지원 항목 링크는 [플랫폼 지원](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md))을 참고하세요. 콘솔(Nintendo Switch, PlayStation, Xbox)은 범위 밖입니다. 콘솔 SDK는 NDA 대상이고 C 툴체인을 요구하지만, NSGo와 이 저장소는 직접 작성한 C가 없는 순수 Go입니다. 서명, 공증, 스토어 패키징, 크로스 타깃 `nsgo check`는 [빌드 및 배포](../../docs/en/shipping.md)를 참고하세요.

## 기여 & 라이선스

기여를 환영합니다. 로컬 테스트 명령, 크로스 타깃 검사, 코딩 규칙, 풀 리퀘스트 가이드라인은 [CONTRIBUTING.md](../CONTRIBUTING.md)를 참고하세요.

[Apache-2.0 라이선스](../../LICENSE)로 배포됩니다.
