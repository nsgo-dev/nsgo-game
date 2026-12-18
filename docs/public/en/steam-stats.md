---
title: steam
description: Store Steam stats and achievements.
group: Build & Release
order: 164
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/steam"
```

`steam` is the engine-facing boundary for Steam achievements, stats, leaderboards and rich presence. It defines a `Driver` interface that a Steamworks adapter implements and a `Platform` that wraps the driver for one `core.Scope`. Pass `steam.NewClientDriver(client)` backed by the shared process-wide [`steamworks.Client`](steamworks.md) to talk to Steamworks `ISteamUserStats` without initializing Steamworks a second time (its `RunCallbacks` and `Shutdown` are no-ops because the shared client owns the pump and shutdown), or inject your own `Driver` in tests; calling `New` with a nil driver returns `ErrUnavailable`. To ship a build on Steam, see [Shipping on Steam](steam.md).

## Using a Platform

Create the platform with `steam.New(cx, driver)`; it closes itself when the scope is disposed. Call `Init` to sign the user in, pump `Tick` from the fixed loop when using a standalone driver, and use `Unlock`, `IndicateAchievementProgress`, `GetStatInt`, `SetStatInt`, `GetStatFloat`, `SetStatFloat`, `UpdateAvgRateStat`, `StoreStats`, `UploadScore`, `Scores` and `SetPresence`. Achievements and stats reach Steam only when `StoreStats` commits them.

Every call takes a completion callback that runs on the scope's goroutine through `Scope.Post`, and none runs after the scope is disposed. `Init` reports `ErrUnauthenticated` when the driver returns no Steam ID, and every call on a closed platform reports `ErrClosed` at once.

## Testing

Implement `Driver` with a fake in tests: the fake records the achievements, stats and scores it receives, and `nsgotest.Start` runs the posted callbacks on `Advance`.
