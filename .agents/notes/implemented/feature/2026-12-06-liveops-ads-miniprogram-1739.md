# Agent Note: NSGo miniprogram ad driver, per-platform ad units and banner frames

Status: implemented

## Problem

After [Mini-game AdHost over a driver of platform ad objects](2026-12-03-liveops-minigame-ad-host-1739.md) and [Ad show IDs, ad analytics and one break wrapper for Ads and Portal](2026-12-04-liveops-ads-wiring-1739.md), three items remained under #1739: wiring `MiniGameAdDriver` to NSGo's `miniprogram` ad APIs (landed in `nsgo-dev/nsgo#2672`), declaring per-platform ad unit IDs in a single `ads.yaml`, and positioning/sizing banner ads (`left`, `top`, `width` in points).

## Decision

- **NSGo `miniprogram` driver (`pkg/online/liveops/ads_miniprogram.go`)**: `NewMiniProgramAdDriver(cx)` returns `*MiniProgramAdDriver`, implementing `MiniGameAdDriver` and the new optional `MiniGameBannerDriver` over `miniprogram.NewRewardedAd`, `NewInterstitialAd` and `NewBannerAd`. It checks `cx.Env().HasMiniProgramAPI(...)` per `AdKind` up front (returning `ErrAdUnavailable` wrapping `miniprogram.ErrUnsupported` when absent, so rewarded/interstitial still work in WeChat mini programs where banners are absent), translates `*miniprogram.HostError` via `errors.Join(&MiniGameAdError{Code, Message}, err)` so code `1004` matches `ErrAdNoFill` while preserving both error types, and preloads via `Load(nil)` when `MiniGameAdHost.Prepare` creates a slot because `miniprogram` instantiates host ad objects lazily on first `Load` or `Show`.
- **Per-platform unit IDs in `ads.yaml` (`ads_format.go`, `ads.go`, `ads_minigame.go`)**: `AdPlacement` keeps `unitId` for single-platform files and adds `units: map[string]string` keyed by lowercase platform identifiers (`wechat`, `douyin`, etc., matching `miniprogram.Platform`). `unitId` and `units` are mutually exclusive (enforced by `Validate` and `ads.v1.json`'s `oneOf`) so a WeChat unit ID can never silently fall through on Douyin. `AdsOptions.Platform`, `MiniGameAdHost.Platform`, driver platform, and `miniprogram.Current().Platform` resolve the active platform automatically in that order; `Prepare(cfg)` skips placements whose `units` omit the active platform, and showing one returns `ErrAdPlacement`.
- **Banner frames (`AdBannerFrame`, `AdBannerFrameHost`, `MiniGameBannerDriver`, `Ads.ShowBannerAt`)**: `AdBannerFrame` carries `Left`, `Top` and `Width` in points (finite, non-negative `Left`/`Top`, positive `Width` within `float32`/`core.Points` bounds), matching `miniprogram.BannerFrame` without adding a height field that NSGo and WeChat ignore. Static frames live under `banner:` on banner placements in `ads.yaml`; dynamic layouts use `Ads.ShowBannerAt(placement, frame, done)`. Repositioning an idle banner in `MiniGameAdHost` hides and destroys the previous banner object before creating the new one; repositioning while a banner show is active returns `ErrAdBusy`.

## Alternatives considered

- **Adding `frame` directly to `AdHost.Show` and `MiniGameAdDriver.CreateAd`**: would break existing `AdHost` and `MiniGameAdDriver` implementations and force non-banner calls to pass an unused frame. Optional `AdBannerFrameHost` and `MiniGameBannerDriver` interfaces follow the existing `AdBannerHost` pattern and remain backward-compatible.
- **Allowing both `unitId` (as fallback) and `units` on the same placement**: risks silently sending one platform's ad unit ID to another mini-game platform whose unit IDs are incompatible; making them mutually exclusive catches misconfiguration at parse time and maps directly to JSON Schema `oneOf`.
- **Bumping `ads.yaml` to version 2**: unnecessary because every valid version 1 `ads.yaml` remains valid unchanged; `units` and `banner` are strictly additive on version 1.

## Consequences

- Games shipping to WeChat and Douyin from one codebase share one `ads.yaml`, wire `NewMiniGameAdHost(NewMiniProgramAdDriver(cx))` with automatic platform detection and preloading, and position banners either declaratively or dynamically via `ShowBannerAt`.
- Adding `MiniGameAdHost.Platform` and `AdsOptions.Platform` lets tests and custom hosts select platforms off `js/wasm` without global state.
- `MiniGameAdHost.Show` skips the `Load` retry when `Show` fails with `ErrAdUnavailable`, avoiding redundant calls on unsupported targets.

## Verification

- `pkg/online/liveops/ads_format_test.go`: multi-platform `units` and `banner` round-trip determinism and strict validation (mutually exclusive `unitId`/`units`, invalid platform keys, non-banner `banner`, NaN/Inf/negative/zero/overflow banner dimensions).
- `pkg/online/liveops/ads_test.go`: platform resolution, config immutability after `NewAds`, missing platform returning `ErrAdPlacement`, `ShowBanner` and `ShowBannerAt` forwarding and invalid-frame rejection.
- `pkg/online/liveops/ads_minigame_test.go`: multi-platform `Prepare`, once-only preloading, banner reuse and reposition destroy/recreate, `ErrAdBusy` on reposition while active, no `Load` retry on `ErrAdUnavailable`.
- `pkg/online/liveops/ads_miniprogram_test.go`: real `nsgotest.Start` capability gating (nil scope, zero APIs, mini-program rewarded+interstitial without banner, off-mini-game unavailable fallback) and end-to-end driver adapter tests with `*miniprogram.HostError` (code 1004 -> `ErrAdNoFill`), `miniprogram.ErrUnsupported`, `miniprogram.BannerFrame`, and auto-detected platform.
- `tools/gameschema/main_test.go`: `ads.v1.json` validation of `testdata/ads.yaml` and rejection of malformed `units` and `banner` definitions.
