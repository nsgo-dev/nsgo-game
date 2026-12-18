---
title: steam
description: 保存 Steam 统计和成就。
group: 构建与发布
order: 164
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/steam"
```

`steam` 是 Steam 成就、统计、排行榜和富状态的引擎边界。它定义由 Steamworks 适配器实现的 `Driver` 接口，以及为一个 `core.Scope` 包装驱动的 `Platform`。传入基于共享 [`steamworks.Client`](steamworks.md) 的 `steam.NewClientDriver(client)` 即可通过 Steamworks `ISteamUserStats` 通信而无需重复初始化 Steamworks（其 `RunCallbacks` 和 `Shutdown` 为空操作，因为共享客户端管理泵送与关闭），或在测试中注入自定义 `Driver`；传入 nil 驱动时 `New` 返回 `ErrUnavailable`。在 Steam 上发布构建见[发布到 Steam](steam.md)。

## 使用 Platform

用 `steam.New(cx, driver)` 创建平台；scope 销毁时它会自动关闭。调用 `Init` 登录用户，使用独立驱动时在固定循环中执行 `Tick`，并使用 `Unlock`、`IndicateAchievementProgress`、`GetStatInt`、`SetStatInt`、`GetStatFloat`、`SetStatFloat`、`UpdateAvgRateStat`、`StoreStats`、`UploadScore`、`Scores` 和 `SetPresence`。成就和统计只有在 `StoreStats` 提交后才会到达 Steam。

每个调用都接收一个完成回调，它通过 `Scope.Post` 在 scope 的 goroutine 上运行，scope 销毁后不再运行。驱动未返回 Steam ID 时 `Init` 报告 `ErrUnauthenticated`，在已关闭的平台上的每个调用都会立即报告 `ErrClosed`。

## 测试

测试中用 fake 实现 `Driver`：fake 记录收到的成就、统计和分数，`nsgotest.Start` 在 `Advance` 时运行投递的回调。
