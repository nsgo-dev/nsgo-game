---
title: eos
description: Use Epic Online Services for sign-in, lobbies and achievements.
group: Build & Release
order: 165
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/eos"
```

`eos` binds Epic Online Services (EOS) for desktop Epic Games Store builds (macOS, Linux, and Windows) through `purego` with no cgo or hand-written C, and provides an injectable callback `Driver` contract for tests and non-desktop targets (where opening the native library returns `ErrUnavailable`). Every operation is asynchronous and delivers its result on the engine goroutine.

## Opening and configuration

Configure your product IDs in `game.yaml` under `eos` (or construct an `eos.Config` directly), parse launcher or developer authentication tool arguments with `WithArgs(os.Args[1:])`, and open the shared platform with `eos.Open`:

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
cfg.ClientSecret = os.Getenv("EOS_CLIENT_SECRET") // or set eos.clientSecret in game.yaml
cfg = cfg.WithArgs(os.Args[1:])

platform, err := eos.Open(cx, cfg)
if errors.Is(err, eos.ErrUnavailable) {
	// Missing EOS SDK library or non-desktop target: play without Epic features.
} else if err != nil {
	return err
}
```

- `Open` probes `libEOSSDK-Mac-Shipping.dylib` (beside the executable or in `Contents/Frameworks`), `libEOSSDK-Linux-Shipping.so` (beside the executable or in `lib64`), or `EOSSDK-Win64-Shipping.dll` (beside the executable), or the explicit path in `Config.LibraryPath`. Bundle the SDK library with a game-local `nsgo-natives.yaml` as [Epic Games Store](shipping.md#epic-games-store) describes.
- `Open` registers the platform for `eos.Current()`, ticks EOS automatically once per display frame via `RequestAnimationFrame` on the engine goroutine, and closes the platform when `cx` is disposed. You can also call `platform.Tick()` from a fixed-step loop.
- `New(cx, cfg, driver)` creates a standalone platform around an injected `Driver` without registering `Current()` or scheduling display-frame ticks.

## Authentication

- **Epic Games Launcher**: launches the game with `-AUTH_TYPE=exchangecode -AUTH_PASSWORD=<code>`. `ExchangeCodeFromArgs(os.Args[1:])` and `AuthFromArgs(os.Args[1:])` read the code; `Config.WithArgs` populates `ExchangeCode` automatically.
- **EOS Developer Authentication Tool**: during local development, run Epic's Dev Auth Tool and pass `-AUTH_TYPE=developer -AUTH_LOGIN=localhost:6547 -AUTH_PASSWORD=<credential>` (or set `Config.AuthType = eos.AuthDeveloper`, `DevAuthHost`, and `DevAuthCredential`).
- Call `platform.Login(done)` on the engine goroutine. On success, `Player()` and `SignedIn()` update reactively with both the EOS Connect `ProductUserID` (for Achievements, Stats, and Leaderboards) and the Epic Account Services `EpicAccountID` (for Presence and Friends). Without valid credentials `Login` fails with `eos.ErrUnauthenticated`.

## Achievements, stats, leaderboards and presence

Once logged in, games typically use the higher-level online packages that share `eos.Current()`:

- **Achievements**: declare `epic` IDs (and optional stat names) in a `version: 3` achievements file and call [`achievements.SignIn`](achievements.md#epic-online-services-achievements) or `achievements.EOS(cx, platform)`.
- **Leaderboards**: declare `epic` board IDs (and optional backing stat names) in a `version: 3` leaderboard catalog and use [`leaderboard.Service`](leaderboard.md#epic-leaderboards) (`ProviderEpic`, `WithEOSPlatform`).
- **Presence**: attach [`presence.NewEpic`](presence.md#epic-rich-presence) to a `presence.Manager` to publish rich text, join info, and custom presence data.

`Platform` also exposes the direct primitives on the engine goroutine:

- `UnlockAchievement(id, done)`, `ProgressAchievement(id, percent, done)` (`percent` in `[0, 100]`), and `IngestStat(stat, amount, done)`.
- `SubmitScore(boardOrStat, score, done)` and `QueryLeaderboard(board, friends, limit, done)` (`limit > 0`, global or friends).
- `SetPresence(details, status, done)`, `SetRichPresence(update, done)` (`RichText`, `JoinInfo`, `Data`), and `ClearPresence(done)`.

Reporting before `Login` succeeds fails with `eos.ErrUnauthenticated`, an empty ID or out-of-range argument with `eos.ErrInvalidArgument`, and any call after `Close` with `eos.ErrClosed`. `done` never runs inside the call that started the request: the platform posts every result to its scope on the engine goroutine and drops results that arrive after `Close` or after the scope is disposed.

## Drivers and testing

`eos.NewFakeDriver()` returns an in-process pure-Go `*FakeDriver` implementing `Driver`, `AuthDriver`, `StatsDriver`, and `RichPresenceDriver`. Pass it through `eos.Open(cx, cfg, eos.WithDriver(fake))` or `eos.New(cx, cfg, fake)` to test exchange-code and developer-auth login, achievement unlocks and stat ingestion, global and friends leaderboards (`SeedLeaderboard`, `SeedLeaderboardDefinition`), rich presence and join info, error injection, and stale callback suppression without the proprietary EOS SDK binary.
