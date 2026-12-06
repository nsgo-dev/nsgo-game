# Agent Note: Ad show IDs, ad analytics and one break wrapper for Ads and Portal

Status: implemented

## Problem

`Ads` (#1739) and `Portal` (#1766) both suspend the game while an ad covers it, but each wrote its own lifecycle: `Ads` took `Pause(bool)`, `Mute(bool)` and `ResetInput` and knew nothing of `hostbridge.Bridge`, while `Portal` composed `Bridge.HoldPause`, `Bridge.SuspendAudio` and `input.Actions` inside `NewPortal`. A web game could not put `Ads`' caps over a portal at all. The game's callback received only an `AdResult`, so a game granting currency for a rewarded ad had no key to make the server grant idempotent, and ad results never reached analytics.

## Decision

- **One break wrapper**: `pkg/online/liveops/breaks.go` holds `BreakBridge` and `BreakHooks` (renamed from `PortalBridge` and `PortalHooks`), `composeBreakHooks(bridge, actions, hooks)`, moved out of `NewPortal` unchanged, and `BreakHooks.suspend`, moved out of `Portal.suspend`. `NewPortal` and `NewAds` both call `composeBreakHooks`, and `Portal`'s breaks and `Ads.show` both call `suspend`, so the order (`Pause`, `Mute`, `ResetInput`, ad, `Unmute`, `Resume`) and the hostbridge holds are the same for both. `Ads` stays busy until `Unmute` and `Resume` have run, as `Portal` releases its guard only after restoring, because the composed hooks keep one hold of each kind and a show started in between would replace them and leave the loop paused. `Ads.Hooks` replaces `Ads.Pause`, `Ads.Mute` and `Ads.ResetInput`; `AdsOptions` takes `Bridge`, `Actions` and `Hooks` as `PortalOptions` does.
- **Portals as hosts**: `Portal.AdHost(cx)` (`ads_portal.go`) maps rewarded ads to `RewardedBreak` and interstitials to `CommercialBreak`. It takes the portal's break guard and `Timeout` but not its `Hooks`, since `Ads` already suspended the game, runs the SDK call off the engine goroutine and calls `done` on `cx`. Banners and a portal with no provider fail with `ErrAdUnavailable`, which moved from the mini-game host to `ads.go` and now names every host that cannot show.
- **Show records**: every request, capped and failed ones included, reaches the callback as `AdShow{ID, Kind, Placement, Result}`. `ID` is `crypto/rand.Text()` (128 random bits) unless `NewShowID` is set; the docs tell games to send it with a reward claim and use it as the economy service's grant key. `Ads.request` now holds the checks the three `Show*` methods duplicated.
- **Analytics and consent**: `Ads` tracks `ad_show` (`AdShowEvent`) with `id`, `kind`, `placement` and `result` through `*Analytics`, whose consent gate drops the event until the player opts in, so ads add no consent path of their own.

## Alternatives considered

- **Keep `Ads`' bool hooks and adapt them to `PortalHooks`**: leaves two hook shapes for one lifecycle in one package and lets their order drift; the issue asked for one implementation.
- **Granting rewards from the client through `EconomyClient`**: the economy service grants only with a server token, and a client claim cannot prove the video was watched, so the grant belongs on the game's server; `Ads` supplies the key, not the grant.
- **Deterministic show IDs (session plus counter)**: would collide across reinstalls and devices on the same account, which breaks idempotency keys; the IDs are runtime values, never written to a file people edit, so randomness does not affect reviewable output.
- **A consent purpose for ad personalization**: WeChat, Douyin, Poki and CrazyGames own the ad and its personalization consent; the game's own data about ads is analytics and follows the analytics purpose.

## Consequences

- Breaking for games on `Ads` and `PortalHooks`/`PortalBridge`: the changelog fragment `changelog.d/liveops-ads-wiring-1739.md` gives the migration.
- A web game can run the same `Ads` code over `Portal.AdHost` and over `MiniGameAdHost`.
- NSGo's `MiniProgramAdDriver`, per-platform `units` in `ads.yaml` and banner frames (`AdBannerFrame`, `ShowBannerAt`) followed in [2026-12-06-liveops-ads-miniprogram-1739.md](2026-12-06-liveops-ads-miniprogram-1739.md), completing #1739.

## Verification

`pkg/online/liveops/ads_test.go` covers show IDs and `AdShow` fields, the `ad_show` event dropped before consent and sent after, unique default IDs, the composed hook and bridge order, a show requested while the game is being restored reporting `ErrAdBusy` with no hold left behind, and `Portal.AdHost` granted, skipped, shown, failed, timed-out, busy, banner and no-provider shows. `TestAdsOverPortalWithHostBridgeAndActions` in `portal_integration_test.go` runs `Ads` over `Portal.AdHost` with a real `hostbridge.Bridge`, `game.Loop`, `sound.Mixer` and `input.Actions` under `nsgotest`, checking the loop paused, the mixer suspended and the held key released during the ad and restored after.
