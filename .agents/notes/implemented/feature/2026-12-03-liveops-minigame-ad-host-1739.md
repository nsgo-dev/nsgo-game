# Agent Note: Mini-game AdHost over a driver of platform ad objects

Status: implemented

## Problem

`Ads` enforced reward and frequency rules over `AdHost`, but no `AdHost` spoke to mini games, the platforms #1739 brought ads into scope for. WeChat's and Douyin's ad APIs are objects, not calls: `wx.createRewardedVideoAd` returns a singleton per unit ID whose `onClose` and `onError` handlers persist across shows, `show()` rejects when the ad has not loaded, and banners stay on screen until `hide()`. A host written naively registers `onClose` inside each show, so the second show's close reaches both handlers, which is the double-reward bug the issue names. NSGo has no mini-game ad API yet (nsgo-dev/nsgo#2672).

## Decision

`pkg/online/liveops/ads_minigame.go` adds `MiniGameAdHost`, an `AdHost` over a `MiniGameAdDriver` whose `CreateAd(kind, unitID)` returns a `MiniGameAd` mirroring the platform object: `Load`, `Show` and `Hide` take the promise's outcome as a callback, and `OnClose(func(ended bool))` and `OnError` register the events.

- **One object, one registration**: the host creates each object once per kind and unit ID and registers `OnClose` and `OnError` once, routing both to the show currently running on that object, so a close reaches exactly one show.
- **Retry once after load**: a rejected rewarded or interstitial `Show` triggers `Load` and one more `Show`, WeChat's documented recovery; a rejected `Load` or second `Show` ends the show with the error. A rejected banner `Show` ends the show at once, as WeChat's and Douyin's banner and custom ad objects have no `load()` and load themselves on creation.
- **Stale promises**: every show takes a sequence number; a promise that settles after its show ended, for example after an `onError` event, neither retries nor ends a later show on the same object.
- **Banners**: a banner's show ends when `Show` resolves, so `Ads` releases the pause while the banner stays up; `Ads.HideBanner` hides it through the optional `AdBannerHost` interface and returns `ErrAdUnsupported` for hosts without it.
- **No fill**: `MiniGameAdError{Code, Message}` matches `ErrAdNoFill` for code 1004, WeChat's no-fill code; drivers for platforms with another code wrap `ErrAdNoFill` themselves.
- **No driver**: `NewMiniGameAdHost(nil)` fails every show with `ErrAdUnavailable`, matching `MiniGameShareHost`'s nil-driver behavior until NSGo provides one.
- **Preloading**: `Prepare(cfg)` creates every placement's object up front, since creating a rewarded or interstitial ad starts the platform loading it.

## Driver contract

A driver must pass the close event's `isEnded` as `ended`, and `true` when the event carries no result object, as WeChat documents for base libraries before 2.1.0. It must not call `OnClose` or `OnError` handlers during registration, and may call any callback from any goroutine.

## Alternatives considered

- **A host taking WeChat's JavaScript objects through `syscall/js`**: NSGo owns the mini-game runtime bridge (nsgo-dev/nsgo#2672), and binding the objects here would bypass it and could not be tested without a runtime. The driver seam keeps the host's rules testable with a fake and lets NSGo's bridge plug in unchanged.
- **Registering handlers per show and removing them with `offClose`**: matches how sample code is often written, but depends on every runtime removing handlers reliably and loses events that arrive between registration and `show()`; one registration per object routed to the current show has neither problem.
- **Ending a banner's show only on hide**: would keep the game paused for as long as a banner is visible, which is the whole session for a menu banner.

## Consequences

- Games can show mini-game ads as soon as a driver exists, with the double-close, not-loaded and stale-promise cases handled once in the host.
- The host's correctness depends on the driver's `isEnded`; a driver that reports a skipped video as ended grants rewards, and `Ads` cannot detect it.
- The remaining #1739 items (show IDs, analytics, consent and the shared break wrapper in [2026-12-04-liveops-ads-wiring-1739.md](2026-12-04-liveops-ads-wiring-1739.md), and NSGo's `MiniProgramAdDriver`, per-platform `units` in `ads.yaml` and `AdBannerFrame` in [2026-12-06-liveops-ads-miniprogram-1739.md](2026-12-06-liveops-ads-miniprogram-1739.md)) have now landed.

## Verification

`pkg/online/liveops/ads_minigame_test.go` drives `Ads` over `MiniGameAdHost` with a fake driver whose promises the test settles: reward only on `ended` with one handler registration across shows, retry after load, no fill and failure ending a retry, stale promises after an error event, banners shown and hidden, a rejected banner show ending without a load, the nil driver, `Prepare`, and `MiniGameAdError`'s no-fill match.
