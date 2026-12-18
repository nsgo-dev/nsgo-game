---
title: steamworks
description: 用 Go 调用 Steamworks API：覆盖层、大厅、输入和创意工坊。
group: 构建与发布
order: 163
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
```

`steamworks` 管理一个进程内唯一的 Steamworks 客户端。它通过 `purego` 加载 Steamworks 共享库（无需 cgo 或手写 C），只初始化一次 Steamworks，在引擎 goroutine 上每个显示帧泵送一次 Steam 回调，并在最后一个打开它的 scope 销毁时关闭 Steamworks。[`presence.Steam`](presence.md#steam-丰富状态)、[`modding.SteamWorkshop`](modding.md#steam-创意工坊workshop)、[`achievements`](achievements.md#steamworks-成就与统计)、[`leaderboard`](leaderboard.md#steam-排行榜) 和 [`steam.NewClientDriver`](steam-stats.md) 都挂接到同一个客户端，不再各自初始化 Steamworks。

## 打开客户端

```go
client, err := steamworks.Open(cx, steamworks.Options{
	AppID:              480, // 你的 Steamworks App ID
	RestartIfNecessary: true,
})
switch {
case errors.Is(err, steamworks.ErrRestartRequired):
	os.Exit(0) // Steam 正通过 Steam 客户端重新启动游戏
case errors.Is(err, steamworks.ErrUnavailable):
	// 没有库、Steam 客户端未运行，或目标平台没有 Steam：不使用 Steam 功能继续运行。
case err != nil:
	return err
}
```

- `Open` 加载 `libsteam_api.dylib`（可执行文件同目录或 `Contents/Frameworks`）、`libsteam_api.so`（可执行文件同目录或 `lib64`）或 `steam_api64.dll`（可执行文件同目录），或 `Options.LibraryPath` 指定的文件。按[发布到 Steam](steam.md#打包-steamworks-可再分发库nsgo-nativesyaml) 所述用 `nsgo-natives.yaml` 打包该库；在 Steam 客户端之外运行时，在 `nsgo.yaml` 中设置 `steam.app_id`。
- 设置 `RestartIfNecessary` 且 `AppID` 非零时，`Open` 先调用 `SteamAPI_RestartAppIfNecessary`，Steam 重新启动游戏时返回 `ErrRestartRequired`。
- 初始化使用 `SteamAPI_InitFlat`。失败时返回 `*InitError`，其中包含 `ESteamAPIInitResult`（`InitNoSteamClient`、`InitVersionMismatch` 等）和 Steam 给出的消息；它匹配 `ErrUnavailable`。
- 其他 scope 再次调用 `Open` 时返回同一个 `*Client`，不会重复初始化；`AppID` 不同（非零）时返回 `ErrAppIDMismatch`，`Options.Driver` 不同时返回 `ErrDriverConflict`。`Current` 返回当前打开的客户端，没有则返回 nil。
- 回调经 `SteamAPI_ManualDispatch_*` 每个显示帧处理一次。下文所有事件处理函数都在该帧内、在引擎 goroutine 上运行。持有泵的 scope 销毁时，泵转交给另一个已挂接的 scope；最后一个 scope 销毁时调用 `SteamAPI_Shutdown`，未完成的等待以 `ErrClosed` 失败，客户端方法返回零值。
- 在 Web、iOS、Android 等没有 Steam 的目标上，除非 `Options.Driver` 提供了驱动，`Open` 返回 `ErrUnavailable`。

## 事件

| 方法 | Steamworks 回调 | 事件 |
| --- | --- | --- |
| `OnOverlay` | `GameOverlayActivated_t` | `OverlayEvent{Active, UserInitiated, AppID}`；`OverlayActive` 返回最近一次状态 |
| `OnJoin` | `GameRichPresenceJoinRequested_t`，或 `+connect` 启动参数 | `JoinEvent{FriendID, Connect, FromLaunch}` |
| `OnLobbyJoin` | `GameLobbyJoinRequested_t`，或 `+connect_lobby` 启动参数 | `LobbyJoinEvent{LobbyID, FriendID, FromLaunch}` |
| `OnShutdown` | `SteamShutdown_t` | `ShutdownEvent{}` |
| `OnGamepadTextInput` | `GamepadTextInputDismissed_t` | 调用 `ShowGamepadTextInput` 后的 `GamepadTextInputEvent{Submitted, Text, AppID}` |
| `OnFloatingGamepadTextInputDismissed` | `FloatingGamepadTextInputDismissed_t` | 由 `ShowFloatingGamepadTextInput` 打开的浮动键盘关闭时的通知 |
| `OnCallback` | 任意回调 ID | 原始回调结构体的副本，供自行解码回调的包使用（Workshop 用它接收 `ItemInstalled_t`） |

每个方法都返回一个注销处理函数的函数。启动游戏的那次加入（`os.Args` 或 `Options.Args` 中的 `+connect`、`+connect_lobby`）会在注册处理函数后的第一帧投递一次，并设置 `FromLaunch`，所以在 `Open` 之后注册的处理函数也不会错过它。`LaunchConnect` 返回捕获到的 `+connect` 值。

## Overlay 打开时暂停

```go
stop := client.PauseOnOverlay(loop)
defer stop()
```

`PauseOnOverlay` 在 Steam Overlay 打开时暂停 `gameloop.Loop`，关闭时恢复。Overlay 打开前已经设置的暂停（例如打开的暂停菜单）保持不变；`stop` 注销处理函数，并且只在暂停是它设置的情况下恢复循环。

## 身份、Overlay 与身份票据

- `SteamID`、`PersonaName`、`AppID`、`RunningOnSteamDeck` 和 `OverlayEnabled` 读取已登录用户和会话信息。
- `ShowTextInput(desc, existing, maxChars, multiLine, password, done)` 打开 Steam 的模态手柄键盘（`ShowGamepadTextInput`），键盘关闭时在引擎 goroutine 上调用一次 `done(text, submitted)`。Steam 无法显示键盘或上一个键盘仍未关闭时返回 false，且不会调用 `done`；`maxChars` 为 0 时允许 1024 个字符。`ShowFloatingTextInput(mode, x, y, width, height, dismissed)` 打开 Steam 的浮动手柄键盘（`ShowFloatingGamepadTextInput`，模式为 `FloatingTextInputSingleLine`、`FloatingTextInputMultipleLines`、`FloatingTextInputEmail` 或 `FloatingTextInputNumeric`），避开文本框在窗口坐标系中的矩形，将按键直接输入到聚焦的文本框，并在关闭时调用一次 `dismissed`（也可用 `DismissFloatingGamepadTextInput` 主动收起）。`gameui.Root.SystemKeyboard`（会传入 `SystemKeyboardRequest.Bounds`）和 `input.DeviceTracker.SetGamepadOverride` 借助这些接口与 `RunningOnSteamDeck` 在 Deck 上提供 Steam 键盘和 Deck 提示（[gameui](gameui.md)、[input](input.md)）。
- `OpenOverlay(dialog)` 和 `OpenOverlayURL(url)` 将 Overlay 打开到指定对话框（`"friends"`、`"achievements"` 等）或网页。
- `SetRichPresence` 和 `ClearRichPresence` 写入 `ISteamFriends` 富状态；设置了 `SteamConfig.Client` 的 `presence.Steam` 会替你调用它们。
- `AuthTicketForWebAPI(ctx, identity)` 用 `GetAuthTicketForWebApi` 请求会话票据并等待 `GetTicketForWebApiResponse_t`；把 `AuthTicket.Hex()` 发给服务器，由服务器用相同的 identity 调用 `ISteamUserAuth/AuthenticateUserTicket` Web API 校验。取消 `ctx` 会取消该票据。
- `AwaitCall(ctx, call, callbackID)` 和 `OnAPICall(call, callbackID, fn)` 等待或监听泵送来的 `SteamAPICall_t` 结果；`ResolveSymbol` 和 `CallbackPack` 让其他包从同一个库绑定更多 flat API 函数。

## 统计、成就与排行榜

- **普通统计**（`client.Stats()`）：`GetInt`、`SetInt`、`GetFloat`、`SetFloat`、`UpdateAvgRate(name, countThisSession, sessionLength)` 通过 `ISteamUserStats` 读写 INT、FLOAT 和 AVGRATE 统计项；`Store(ctx)` 或 `StoreAsync(done)` 提交修改并等待 `UserStatsStored_t`。
- **成就**：`GetAchievement`、`SetAchievement`、`ClearAchievement`、`IndicateAchievementProgress` 以及 `StoreStats` / `StoreStatsAsync`。对于用 YAML 声明、带统计映射、阈值提示和批量 `StoreStats` 的成就，优先使用 [`achievements`](achievements.md#steamworks-成就与统计)。
- **排行榜**：`FindOrCreateLeaderboard`、`FindLeaderboard`、`UploadLeaderboardScore`（保留最佳或强制覆盖，可选附带最多 64 个 `int32` 详情）、`DownloadLeaderboardEntries`（全球、玩家周围、好友）与 `FriendPersonaName`（`ISteamFriends::GetFriendPersonaName`），均同时提供上下文阻塞与回调（`*Async`）形式。对于用 YAML 声明的排行榜，优先使用 [`leaderboard`](leaderboard.md#steam-排行榜)。

## Steam Input

Steam Input 让玩家在 Steam 的配置界面里为任意手柄绑定游戏自己的动作，随游戏模式切换绑定，并按玩家的绑定显示 Steam 的按键图标。游戏只需在 `game.yaml` 的输入映射里声明一次动作：

1. `go tool game steam actions -appid <id>` 根据输入映射写出 Steam 的游戏内动作文件 `game_actions_<id>.vdf`（`InputActionsFor` 和 `InputActions.VDF`）。每个动作都成为数字动作。`default` 动作集（`DefaultInputActionSet`）包含顶层动作，每个输入上下文各成为一个动作集，包含顶层动作和它自己的动作，因为 Steam 同一时间只激活一个动作集。每个手柄轴和每个设置了 `stick` 的向量都在每个动作集里成为模拟摇杆动作；由两个动作组成的轴、体感轴和没有摇杆的向量读取各自的动作。命令拒绝名为 `default` 的上下文、含双引号、反斜杠或花括号的名称，与动作同名的手柄轴或向量，以及仅大小写不同的名称（Steam 把它们读作同一个）。开发期间 Steam 从它的 `controller_config` 目录读取该文件；发布时，在 Steamworks 合作伙伴网站上基于它发布配置。在 CI 里用 `-check` 保持它最新。
2. 运行时，`client.OpenInput(actions, m)` 启动 `ISteamInput` 并返回 `*InputBridge`。每步在 `actions.Step` 之前调用一次 `Poll`：Steam Input 有手柄时，它激活优先级最高、且有对应动作集的已启用输入上下文的动作集（否则为 `default`），在 `input.Actions` 上按下和松开数字动作，设置手柄轴，并用 `SetVector` 把摇杆值加到向量上（Steam 向上为正的 y 转为游戏向下为正的 y，并应用 `invert`、`invertX` 和 `invertY`）。没有手柄时它松开一切，游戏自己的手柄绑定照常生效。`Close` 关闭 Steam Input。

```go
m, err := steamworks.InputActionsFor(projectFile.Input)
if err != nil {
	return err
}
bridge, err := client.OpenInput(actions, m)
if err != nil {
	return err // ErrUnavailable：没有 Steam Input，游戏自己的绑定仍然可用
}
cx.Cleanup(bridge.Close)

loop.Update = func(dt float64) {
	bridge.Poll()
	actions.Step()
	if bridge.Active() {
		tracker.SetGamepadOverride(bridge.ControllerType().DeviceKind())
	}
	// ...
}
```

- `Active` 报告上一次 `Poll` 是否找到手柄，`ActionSet` 给出它激活的动作集名称，`ControllerType` 给出第一个手柄的 `SteamInputType`，其 `DeviceKind` 能区分 Deck 自带的控制器（`DeviceGamepadSteamDeck`）和插在 Deck 上的 Xbox、PlayStation 或 Nintendo 手柄。
- `Origins(action, size)` 列出玩家在当前动作集里为某个动作绑定的控件，每项带 Steam 本地化的 `Name` 和 `GlyphSmall`、`GlyphMedium` 或 `GlyphLarge` 尺寸 PNG 图标的路径 `Glyph`，用于显示提示。
- `ShowBindingPanel` 打开 Steam 的绑定面板，玩家在其中重新绑定动作；它在 Big Picture、Deck 上或启用 Overlay 时可用。

## 测试

`NewFakeDriver` 返回同时实现 `Driver`、`FloatingTextInputDriver`、`UserStatsDriver` 和 `InputDriver` 的进程内 `*FakeDriver`。将它传入 `Options.Driver`，用 `EmitOverlay`、`EmitJoin`、`EmitLobbyJoin`、`EmitShutdown`、`EmitGamepadTextInput`、`EmitFloatingGamepadTextInputDismissed`、`EmitAuthTicket`、`EmitUserStatsStored`、`CompleteAPICall` 或 `EmitCallback` 排队回调，用 `SeedLeaderboard` 和 `SeedLeaderboardScore` 写入测试排行榜数据，运行一个显示帧，再检查 `InitCount`、`ShutdownCount`、`RichPresence`、`Achievements`、`IntStats`、`FloatStats`、`AvgRateUpdates`、`ProgressToasts`、`StoreStatsCount`、`UploadedScores`、`DownloadRequests`、`GamepadTextInputs`、`FloatingTextInputs` 和 `FloatingTextDismissals`；设置 `SteamDeck` 可模拟 Deck，设置 `GamepadKeyboardUnavailable` 可让模态键盘打开失败，设置 `FloatingKeyboardUnavailable` 可让浮动键盘打开失败。对于 Steam Input，`ConnectController` 和 `DisconnectController` 增删手柄，`SetDigitalAction`、`SetAnalogAction` 和 `SetActionOrigins` 驱动它们，`OriginNames` 和 `OriginGlyphs` 为按键来源命名，`SteamInputUnavailable` 让 `OpenInput` 失败，`ActiveActionSet`、`SteamInputInitialized` 和 `BindingPanels` 报告游戏发出的请求。
