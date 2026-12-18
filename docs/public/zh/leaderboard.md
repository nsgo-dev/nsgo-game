---
title: leaderboard
description: 在 Game Center、Play Games、Steam 或自己的服务器上提交和展示分数。
group: 联机与在线服务
order: 140
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
```

`leaderboard` 向平台自带的排行榜提交分数并显示排行榜：iOS、iPadOS、tvOS 和 macOS 上是 Game Center，Android 上是 Play 游戏服务，桌面端打开共享 [`steamworks.Client`](steamworks.md) 时是 Steamworks `ISteamUserStats`，桌面端打开共享 [`eos.Platform`](epic.md) 时是 Epic Online Services，微信和抖音小游戏上是通过宿主云托管与开放数据域实现的好友排行，通过 `WithSelfHost` 时是[自部署排行榜服务](leaderboard-selfhost.md)。它让游戏在一个 YAML 文件里一次性声明排行榜的名字，代码里不再到处传平台 ID。

## 声明排行榜

目录把每个排行榜在游戏里的名字对应到它在各个平台服务里的配置：

```yaml
version: 3
leaderboards:
  - name: high-score
    gameCenter: com.example.game.high_score
    playGames: CgkIxxxxxxxxxxEAIQAQ
    steam: global_high
    epic: high_score
    miniGame:
      key: best
      order: desc
  - name: fastest-run
    gameCenter: com.example.game.fastest_run
    steam:
      name: fastest_run
      sort: asc
      display: milliseconds
    epic:
      id: fastest_run_board
      stat: fastest_run_ms
    miniGame:
      key: fastest
      order: asc
```

| 字段 | 含义 |
| --- | --- |
| `version` | 格式版本，`1`、`2`、`3` 或 `4`（旧版本目录照常兼容加载；`version: 2` 新增 `steam.sort`、`steam.display` 和 `steam.upload`；`version: 3` 新增 `epic`；`version: 4` 新增 `selfHost`） |
| `leaderboards` | 排行榜列表，按游戏列出的顺序 |
| `name` | 游戏自己给排行榜起的键；不可重复，不含控制字符，首尾不能有空白 |
| `gameCenter` | 在 App Store Connect 注册的排行榜 ID；不能与其他排行榜重复 |
| `playGames` | Google Play 管理中心生成的排行榜 ID；不能与其他排行榜重复 |
| `steam` | 纯 Steamworks 排行榜名称（默认 `sort: desc`、`display: numeric`、`upload: keepBest`），或在 `version: 2+` 中使用映射配置 `name` 以及可选的 `sort`（`desc` 或 `asc`）、`display`（`numeric`、`seconds` 或 `milliseconds`）和 `upload`（`keepBest` 或 `forceUpdate`）；不能与其他排行榜共用名称 |
| `epic` | 在 `version: 3` 中为纯 EOS 排行榜 ID（底层统计名相同时），或映射 `{id, stat}` 同时指定 EOS 排行榜 ID 与 `Submit` 写入的 EOS 统计名；不能与其他排行榜共用 Epic ID |
| `selfHost` | 在 `version: 4` 中为[自部署排行榜服务](leaderboard-selfhost.md)上的榜单名；不能与其他排行榜重复 |
| `miniGame` | 微信和抖音小游戏好友排行配置：`key`（宿主用户云存储键，目录内不可重复，最多 128 字节）以及可选的 `order`（`desc` 或 `asc`，省略时默认为 `desc`） |
| `newgrounds` | 正整数 Newgrounds.io 记分板 ID（以十进制字符串表示，如 `"12345"`），目录内不可重复 |

每个排行榜至少要有一项平台配置（`gameCenter`、`playGames`、`steam`、`epic`、`selfHost`、`miniGame` 或 `newgrounds`）。Game Center、Play Games、Steam、Epic 和自部署的 ID 最多 100 个字符，只能是 ASCII 字母、数字、`.`、`_` 或 `-`。目录中最多声明 128 个 `miniGame` 键（`MaxMiniGameKeys`），每个键最多 128 字节（`MaxMiniGameKeyLength`），与微信用户云存储上限一致。

`Parse` 拒绝未知字段、重复键、超出 `1..4` 的版本、在 `version: 1` 文件中使用 version 2 Steam 字段、在 `version: 1` 或 `2` 文件中使用 `epic` 字段、在早于 `version: 4` 的文件中使用 `selfHost` 字段，以及第二个 YAML 文档。`Catalog.Encode` 按格式定义的顺序写出字段并省略缺少的配置，所以 `Encode` 写出的文件解析后再编码，逐字节不变。

## 提交和显示

```go
//go:embed leaderboards.yaml
var leaderboardsYAML []byte

catalog, err := leaderboard.Parse(leaderboardsYAML)
boards, err := leaderboard.New(cx, catalog)

boards.SignIn(nil) // 启动时调用；平台可能弹出自己的登录界面

// 一局结束时：
boards.Submit("high-score", int64(score), func(err error) {
	if err != nil {
		status.Set("分数未提交")
	}
})

// 在按钮里：
if err := boards.Show("high-score"); err != nil { ... }
```

- `SignIn` 让本地玩家登录，并把结果保存在信号里：读取 `Player` 和 `SignedIn` 的视图会随之更新。
- `Submit` 为已登录的玩家提交分数（`SubmitWithDetails` 还可在 Steam 上附带最多 64 个 `int32` 详情值）。Game Center 和 Play Games 由平台按排行榜自身的排序方式保留最好成绩；在 Steam（`ProviderSteam`）上，`Service` 按目录中的 `sort` 与 `display` 查找或创建排行榜，并以 `keepBest`（默认）或 `forceUpdate` 上传；在小游戏（`ProviderMiniGame`）上，`Service` 仅当新分数按排行榜的 `order` 优于玩家此前最好成绩时才调用宿主用户云存储（`setUserCloudStorage`），并将最好成绩缓存在 `cx.Storage()` 中以跨重启保留，因此游戏同样可以在每局结束时直接提交。
- `Show` 打开平台的排行榜界面（在 `ProviderSteam` 上打开 Steam Overlay 的 `"stats"` 对话框）。在小游戏上，`Show` 在整个游戏视图上展示开放数据域好友排行；`ShowIn(name, bounds)` 将其放到指定的 `core.Bounds` 矩形区域内，`Hide()` 用于关闭它。
- `Scores` 加载排名数据，供自己绘制排行榜的游戏使用。`Query` 选择 `Global` 或 `Friends`、`AroundPlayer`（在 `ProviderSteam` 上以当前玩家为中心拉取周围排名）、`AllTime`、`Week` 或 `Today`，以及条数上限（默认 25，最多 100）。在 `ProviderMiniGame` 上，由于好友云数据被隔离在开放数据域中且不会返回给主游戏，`Scores`（包含 `Friends`）始终返回 `ErrUnsupported`。

所有回调都在引擎 goroutine 上运行，且在发起它的调用返回之后，所以可以直接设置信号。

## 小游戏（微信与抖音）

在小程序宿主中（`cx.Env().CanSignInMiniProgram()`），即使设备系统是 iOS 或 Android，`ProviderFor(cx.Env())` 也会选择 `ProviderMiniGame`，绝不会在微信或抖音小游戏里报告 Game Center 或 Play Games。

- 在 `js/wasm` 构建中，只要宿主提供 `setUserCloudStorage`，`New` 会自动对接 `nsgoMP.api`、`wx` 或 `tt`。`Submit` 按微信的 `{"wxgame":{"score":...,"update_time":...}}` 格式编码分数（`EncodeMiniGameScore` / `DecodeMiniGameScore`）并校验 1 KiB 键值对上限（`MaxMiniGameValueBytes`）；`Show` / `ShowIn` / `Hide` 将区域和键消息发往 `getOpenDataContext().postMessage`（或在宿主提供 NSGo 开放数据域桥接时走该桥接）。
- 由于主游戏作用域无法读取好友云数据，请使用 `Show` / `ShowIn` 和 `Hide` 展示宿主开放数据域排行，而不是调用 `Scores`。
- `SignIn` 向宿主请求登录（`cx.SignInMiniProgram`），成功后登录的 `Player` 设置了 `Authenticated`，`ID` 与 `DisplayName` 为空：宿主的登录 code 是交给游戏服务器换取会话的短期凭据，不是玩家身份。需要玩家身份的游戏自行调用 `cx.SignInMiniProgram`，在服务器上换取 code。这里的 `Submit` 不需要先 `SignIn`。
- 在 NSGo 自己合成开放数据域之前（nsgo-dev/nsgo#2672），开放数据域脚本由游戏提供：它接收 `{type: "nsgo.leaderboard.show", key, order, x, y, width, height}` 与 `{type: "nsgo.leaderboard.hide"}` 消息，并用 `getFriendCloudStorage` 绘制排行。`setUserCloudStorage` 与 `getOpenDataContext` 只在小游戏中存在；在小程序（NSGo 目前构建的形态）中找不到宿主，`Available` 为 false，所有调用都报告 `ErrUnsupported`。

## 没有游戏服务的平台

`ProviderFor(env)` 与 `Service.Provider()` 表示游戏当前对接的服务（`ProviderGameCenter`、`ProviderPlayGames`、`ProviderMiniGame`、`ProviderSteam` 或 `ProviderNone`）。当 `env.Simulated()` 为 true 且不在小程序宿主中时（例如带 `--nsgo-os ios` 运行的 Web 构建），`ProviderFor(env)` 返回 `ProviderNone`，不会报告 Game Center、Play Games 或 Steam。`Available` 表示这里能否使用该服务，`Supports(name)` 表示某个排行榜能否提交和显示；两者都以响应式方式读取环境，视图可以用它们隐藏排行榜按钮。

| 错误 | 何时出现 |
| --- | --- |
| `ErrUnknownLeaderboard` | 目录里没有这个名字。所有平台都会报告，所以在桌面上也能发现拼错的名字 |
| `ErrUnsupported` | 这里没有游戏服务（未打开 Steamworks 客户端的 Windows 和 Linux、Web、watchOS、没有小游戏宿主的模拟系统构建），或在 `ProviderMiniGame` 上调用 `Scores` |
| `ErrNoPlatformID` | 该排行榜没有当前平台服务的 ID 或 `miniGame` 配置 |
| `ErrUnauthenticated` | 没有玩家登录；`SignedIn` 变为 false |
| `ErrCancelled` | 玩家关闭了登录界面 |
| `ErrUnavailable` | 无法连接该服务，或服务未启用 |

`Submit`、`Show`、`ShowIn` 和 `Scores` 在访问平台之前先检查前三项（`ErrUnknownLeaderboard`、`ErrUnsupported`、`ErrNoPlatformID`）。

需要一张跨平台共享的排行榜，或要在没有游戏服务的平台上提供排行榜的游戏，改用[可自行部署的排行榜服务](leaderboard-selfhost.md)。

## 测试

nsgotest 为每个测试应用提供独立的模拟游戏服务：

```go
app := nsgotest.Start(t, root, nsgotest.Environment(core.Environment{CanUseGameServices: true, OS: core.OSIOS}))
app.SetGameServicesPlayer(leaderboard.Player{ID: "p1", DisplayName: "Ada"})
boards.SignIn(nil)
app.Settle()

boards.Submit("high-score", 4200, nil)
app.Settle()
app.GameServicesSubmittedScores()   // [{LeaderboardID: "com.example.game.high_score", Score: 4200, ...}]
app.GameServicesShownLeaderboards() // 传给 Show 的 ID
```

把 `OS` 设为 `core.OSAndroid` 可以测试 `playGames` ID；用 `SeedLeaderboardScores`、`SetGameServicesFriends` 和 `SetGameServicesError` 测试 `Scores` 和失败路径。

要在 `nsgotest` 中测试小游戏好友排行，使用 `core.Environment{OS: core.OSIOS, Simulated: true, MiniProgramSignIn: true}` 启动测试应用，并通过 `leaderboard.WithMiniGameHost(host)` 传入 `MiniGameHost` 测试替身，以验证最好成绩写入、`Show` / `ShowIn` 区域、`Hide` 以及 `Scores` 返回 `ErrUnsupported`。

## 示例

[Starburst](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/starburst) 在 `leaderboards.yaml` 里声明 `high-score` 排行榜，一局结束时提交分数，玩家登录后在游戏结束界面显示 LEADERBOARD 按钮，未登录时显示 SIGN IN 按钮，登录后补交这一局的分数。

## Steam 排行榜

桌面端（Windows、Linux 或 macOS）打开共享 [`steamworks.Client`](steamworks.md) 后，`ProviderFor` 会自动选择 `ProviderSteam`（也可向 `New` 传入 `WithSteamClient(client)`）：

- `SignIn` 用已登录 Steam 用户的 64 位 SteamID 与昵称填充 `Player`。
- `Submit` 和 `SubmitWithDetails` 按目录中的 `sort`（`desc`/`asc`）和 `display`（`numeric`/`seconds`/`milliseconds`）通过 `ISteamUserStats::FindOrCreateLeaderboard` 解析并缓存排行榜句柄，再用 `keepBest`（默认）或 `forceUpdate` 调用 `UploadLeaderboardScore`。
- `Scores` 通过 `DownloadLeaderboardEntries` 拉取全球（`Global`）、当前玩家周围（`Query{AroundPlayer: true}`）或好友（`Friends`）范围，并用玩家的 Steam 昵称（`ISteamFriends::GetFriendPersonaName`）填充每条 `Entry.DisplayName`。
- 测试中用 `steamworks.NewFakeDriver()` 打开 `steamworks.Open`，通过 `SeedLeaderboardScore` 写入初始分数并推进帧来泵送调用结果。

## Newgrounds.io 记分板

向 `leaderboard.New` 传入 `leaderboard.WithNewgrounds(leaderboard.NewgroundsConfig{...})` 即可为 Newgrounds Web 游戏启用 `ProviderNewgrounds`：

- 在 `leaderboards.yaml` 中通过 `newgrounds:` 声明每个排行榜的正整数记分板 ID。
- `SignIn` 调用 `App.checkSession`（`js/wasm` 上留空的 `SessionID` 自动从页面查询参数 `ngio_session_id` 读取），并用 Newgrounds 用户 ID 和昵称填充 `Player`。
- `Submit` 调用 `ScoreBoard.postScore`（配置 `EncryptionKey` 时自动使用 AES-128-CBC 加密请求）。
- `Scores` 调用 `ScoreBoard.getScores`，将 `AllTime`/`Week`/`Today` 映射为 `"A"`/`"W"`/`"D"`，将 `Friends` 映射为 `social: true`。由于 Newgrounds 没有原生浮层界面，`Show` 返回 `ErrUnsupported`，游戏直接绘制 `Scores` 返回的条目即可。
- 单元测试中可通过 `NewgroundsConfig.HTTPClient` 注入模拟传输层，在不访问网络的情况下验证 `SignIn`、`Submit`、`Scores` 与会话过期处理（`ErrUnauthenticated`）。

## Epic 排行榜

桌面端（Windows、Linux 或 macOS）打开共享 [`eos.Platform`](epic.md) 且未打开 Steamworks 客户端时，`ProviderFor` 会自动选择 `ProviderEpic`（也可向 `New` 传入 `WithEOSPlatform(platform)`）：

- `SignIn` 在尚未登录时发起 EOS 登录，并用 EOS 的 `ProductUserID` 和显示名填充 `Player`。
- `Submit` 通过 EOS Stats 使用 `epic.stat`（省略时使用 `epic.id`）写入分数，驱动 Epic Developer Portal 中配置的统计型排行榜。
- `Scores` 拉取全球排行（`Global`）或好友排行（`Friends`），最多返回 `Limit` 条（默认 25，上限 100），并映射为 `Entry`。
- EOS 没有独立的原生排行榜浮层界面，因此 `Show` 和 `ShowIn` 返回 `ErrUnsupported`，`Hide` 返回 `nil`。
- 测试中通过 `eos.Open(cx, cfg, eos.WithDriver(eos.NewFakeDriver()))` 打开替身，用 `SeedLeaderboard` 与 `SeedLeaderboardDefinition` 预置数据，并推进帧泵送回调。

## 自部署排行榜

可在 `version: 4` 目录条目中添加 `selfHost` 榜单名，并通过 `leaderboard.WithSelfHost(c)` 传入 [`leaderboard/selfhost/client`](leaderboard-selfhost.md#游戏客户端) 客户端以选择 `ProviderSelfHost`。`SignIn` 向服务验证令牌，`Submit` 提交分数，`Scores` 拉取榜单当前周期的全局排名。自部署榜单的时间窗口（全部时间、每日或每周）由服务端的榜单配置决定，因此 `Time: Week` 或 `Today` 的 `Scores` 查询返回 `ErrUnsupported`，`Show` / `ShowIn` 以及 `Friends` 查询同样返回 `ErrUnsupported`（由游戏自行绘制榜单，并直接调用 `client.Friends` 传入好友账号 ID）。在 `js/wasm` 上 `selfhost/client` 使用其 `fetch` 传输，不会将 `net/http` 引入客户端调用。
