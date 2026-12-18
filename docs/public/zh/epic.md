---
title: eos
description: 使用 Epic 在线服务实现登录、大厅和成就。
group: 构建与发布
order: 165
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/eos"
```

`eos` 在桌面端 Epic Games Store 构建（macOS、Linux 和 Windows）上通过 `purego` 绑定 Epic Online Services（EOS），不含 cgo 或手写 C；同时提供可注入的回调式 `Driver` 契约，供测试与非桌面目标使用（在非桌面目标或缺少原生库时打开平台返回 `ErrUnavailable`）。所有操作均为异步，结果都在引擎 goroutine 上送达。

## 打开平台与配置

在 `game.yaml` 的 `eos` 节中配置产品 ID（或直接构造 `eos.Config`），使用 `WithArgs(os.Args[1:])` 解析启动器或开发者认证工具参数，然后用 `eos.Open` 打开共享平台：

```yaml
# game.yaml
eos:
  productId: <product-id>
  sandboxId: <sandbox-id>
  deploymentId: <deployment-id>
  clientId: <client-id>
```

```go
cfg, _ := proj.EOSConfig()
cfg.ClientSecret = os.Getenv("EOS_CLIENT_SECRET") // 或在 game.yaml 中设置 eos.clientSecret
cfg = cfg.WithArgs(os.Args[1:])

platform, err := eos.Open(cx, cfg)
if errors.Is(err, eos.ErrUnavailable) {
	// 缺少 EOS SDK 动态库或非桌面目标：无 Epic 功能照常运行。
} else if err != nil {
	return err
}
```

- `Open` 依次查找 `libEOSSDK-Mac-Shipping.dylib`（可执行文件同目录或 `Contents/Frameworks`）、`libEOSSDK-Linux-Shipping.so`（可执行文件同目录或 `lib64`）或 `EOSSDK-Win64-Shipping.dll`（可执行文件同目录），也可通过 `Config.LibraryPath` 指定路径。请按[Epic Games Store](shipping.md#epic-games-store)说明在项目内通过 `nsgo-natives.yaml` 打包动态库。
- `Open` 会将平台注册到 `eos.Current()`，每帧通过 `RequestAnimationFrame` 在引擎 goroutine 上自动驱动 `Tick()`，并在 `cx` 销毁时自动关闭。你也可以在固定步长循环中调用 `platform.Tick()`。
- `New(cx, cfg, driver)` 围绕注入的 `Driver` 创建独立平台，不注册 `Current()` 也不自动挂接显示帧泵。

## 登录认证

- **Epic 启动器**：以 `-AUTH_TYPE=exchangecode -AUTH_PASSWORD=<code>` 启动游戏。`ExchangeCodeFromArgs(os.Args[1:])` 与 `AuthFromArgs(os.Args[1:])` 读取该 code，`Config.WithArgs` 会自动填充 `ExchangeCode`。
- **EOS 开发者认证工具（Dev Auth Tool）**：本地开发时运行 Epic 的 Dev Auth Tool，并传入 `-AUTH_TYPE=developer -AUTH_LOGIN=localhost:6547 -AUTH_PASSWORD=<credential>`（或设置 `Config.AuthType = eos.AuthDeveloper`、`DevAuthHost` 和 `DevAuthCredential`）。
- 在引擎 goroutine 上调用 `platform.Login(done)`。成功后 `Player()` 和 `SignedIn()` 会响应式更新，提供 EOS Connect 的 `ProductUserID`（用于成就、统计和排行榜）与 Epic Account Services 的 `EpicAccountID`（用于富状态和好友）。缺少有效凭据时 `Login` 返回 `eos.ErrUnauthenticated`。

## 成就、统计、排行榜与富状态

登录后，游戏通常通过共享 `eos.Current()` 的上层在线包使用各项功能：

- **成就**：在 `version: 3` 成就文件中声明 `epic` ID（及可选统计名），使用 [`achievements.SignIn`](achievements.md#epic-online-services-成就) 或 `achievements.EOS(cx, platform)`。
- **排行榜**：在 `version: 3` 排行榜目录中声明 `epic` 榜单 ID（及可选底层统计名），使用 [`leaderboard.Service`](leaderboard.md#epic-排行榜)（`ProviderEpic`、`WithEOSPlatform`）。
- **富状态**：将 [`presence.NewEpic`](presence.md#epic-丰富状态) 加入 `presence.Manager`，发布富文本、加入信息（Join Info）和自定义状态键值。

`Platform` 也在引擎 goroutine 上直接提供底层原语：

- `UnlockAchievement(id, done)`、`ProgressAchievement(id, percent, done)`（`percent` 取值 `[0, 100]`）以及 `IngestStat(stat, amount, done)`。
- `SubmitScore(boardOrStat, score, done)` 与 `QueryLeaderboard(board, friends, limit, done)`（`limit > 0`，全球或好友排行）。
- `SetPresence(details, status, done)`、`SetRichPresence(update, done)`（`RichText`、`JoinInfo`、`Data`）与 `ClearPresence(done)`。

`Login` 成功前上报以 `eos.ErrUnauthenticated` 失败，ID 为空或参数越界以 `eos.ErrInvalidArgument` 失败，`Close` 之后的任何调用以 `eos.ErrClosed` 失败。`done` 从不在发起请求的调用内运行：平台把所有结果投递到自身 scope 的引擎 goroutine，并丢弃在 `Close` 之后或 scope 销毁之后到达的结果。

## Driver 与测试

`eos.NewFakeDriver()` 返回纯 Go 进程内替身 `*FakeDriver`，同时实现 `Driver`、`AuthDriver`、`StatsDriver` 和 `RichPresenceDriver`。通过 `eos.Open(cx, cfg, eos.WithDriver(fake))` 或 `eos.New(cx, cfg, fake)` 传入，即可在不依赖闭源 EOS SDK 二进制的情况下完整测试 exchange code 与开发者认证工具登录、成就解锁与统计写入、全球与好友排行（`SeedLeaderboard`、`SeedLeaderboardDefinition`）、富状态与加入信息、错误注入以及关闭后的过期回调丢弃。
