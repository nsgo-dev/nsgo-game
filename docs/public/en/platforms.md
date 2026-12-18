---
title: Platform support
description: What works on each target, and what is tested there.
group: Build & Release
order: 153
---

NSGo Game targets six primary build targets (macOS, Windows, Linux, iOS, Android, and Web) and also compiles with NSGo's experimental targets (HarmonyOS, tvOS, watchOS, mini programs, and mini games), though feature availability and CI test coverage differ by target. Every cell below is verified against NSGo `v0.3.4` and this repository's build tags and workflows, with links to the upstream issue tracking each gap.

- **Supported**: works in NSGo `v0.3.4` and `nsgo-dev/nsgo-game` without missing platform plumbing.
- **Partial (N)**: works with platform limits or missing pieces explained in [Footnotes](#footnotes).
- **Not available**: returns an unsupported/unavailable error or is excluded at compile time; links the tracking issue.
- **Out of scope**: the platform has no native equivalent or the feature does not belong on that target.

## Feature matrix

| Feature | macOS | Windows | Linux | iOS | Android | Web | HarmonyOS | tvOS | watchOS | Mini programs |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2D rendering | Supported | Supported | Supported | Supported | Supported | Supported | Partial (1) | Supported | Partial (2) | Partial (3) |
| 3D rendering (GPU view) | Supported | Supported | Supported | Supported | Supported | Supported | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Not available ([nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317)) | Out of scope ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Out of scope ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Audio | Supported | Partial (4) | Supported | Supported | Partial (4) | Partial (5) | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Not available ([nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317)) | Not available ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Keyboard and mouse | Supported | Supported | Supported | Partial (6) | Partial (6) | Supported | Partial (6) | Partial (7) | Out of scope | Out of scope |
| Gamepad | Supported | Supported | Supported | Supported | Supported | Supported | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Supported | Out of scope ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Touch | Partial (8) | Supported (8) | Supported (8) | Supported | Supported | Supported | Supported | Out of scope | Supported | Supported |
| Haptics | Out of scope | Out of scope | Out of scope | Supported | Supported | Partial (9) | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Out of scope | Not available ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Motion sensors | Out of scope | Out of scope | Out of scope | Supported | Supported | Partial (10) | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Out of scope | Supported | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Local saves | Supported | Supported | Supported | Supported | Supported | Partial (11) | Partial (12) | Supported | Supported | Partial (11) |
| OS cloud save | Partial (13) | Out of scope | Out of scope | Supported | Partial (14) | Out of scope | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Supported | Not available ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Out of scope |
| Self-hosted cloud save | Supported | Supported | Supported | Supported | Supported | Supported | Partial (15) | Supported | Supported | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| UDP | Supported | Supported | Supported | Supported | Supported | Out of scope | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Supported | Supported | Out of scope |
| WebSocket | Supported | Supported | Supported | Supported | Supported | Supported (16) | Partial (16) | Supported | Supported | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Game services | Supported | Out of scope | Out of scope | Supported | Partial (17) | Out of scope | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Supported | Not available ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Out of scope |
| In-app purchases | Supported | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)) | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)) | Supported | Not available ([nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369)) | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)) | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370), [nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521)) | Supported | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370), [nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Not available ([nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370), [nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |
| Local notifications | Supported | Supported | Partial (18) | Supported | Supported | Partial (18) | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Out of scope | Supported | Out of scope |
| Remote push | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) | Not available ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)) |
| Steam integration | Partial (19) | Partial (19) | Partial (19) | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope |
| The editor | Supported | Supported | Supported | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope | Out of scope |
| Tested in CI | Supported | Partial (20) | Supported | Partial (21) | Partial (21) | Partial (22) | Not available ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)) | Not available ([nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317)) | Not available ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)) | Not available ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)) |

## Footnotes

1. **HarmonyOS 2D rendering**: `Canvas` replays onto an ArkUI `Canvas`, but `core.Shader` has no view host on HarmonyOS yet (`docs/architecture/harmonyos.md`; tracked in [nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521) and [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)).
2. **watchOS 2D rendering**: `Canvas` draws on the SwiftUI host, while `KindShader` renders as an empty box because watchOS has no Metal view (`internal/platform/watchos/watchos.go`; [nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)).
3. **Mini programs 2D rendering**: `Canvas` draws into an offscreen canvas (`canvas2d`), WeChat supports pixel images while QQ, Douyin, and Alipay lack image-view pixel binding, `nsgo_noshader` disables `core.Shader`, and the 2 MB package cap constrains bundled code and assets (`docs/architecture/miniprogram.md`; [nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)).
4. **Windows and Android audio**: `Env.CanPlayAudio()` is true on both (XAudio2 + Media Foundation on Windows; SoundPool + MediaPlayer on Android, with SoundPool's 1 MiB decoded sample cap), while `Env.CanScheduleAudio()` is false (`windows/env.go` and `android/protocol.go` do not set `AudioSchedule`, so timed sample scheduling is unavailable).
5. **Web audio**: Web Audio (`AudioContext`) and `HTMLAudioElement` are supported, but browsers mute output until the first trusted user gesture (`docs/architecture/audio.md`; see [sound](sound.md)).
6. **iOS, Android, and HarmonyOS keyboard and mouse**: external hardware keyboards dispatch `EventKeyDown` / `EventKeyUp`, but `Env.CanLockPointer()` and `Env.SupportsCustomCursor()` are false (no desktop pointer lock or custom image cursor).
7. **tvOS keyboard and mouse**: Apple TV uses the Siri Remote for focus navigation (`ios/keycommands.go` skips hardware key commands when `onTV()`); mouse pointers and pointer lock are absent ([nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317)).
8. **Desktop touch**: macOS has no touchscreen hardware and maps mouse presses as finger 0 for views that listen to `OnTouch` (`macos/macos.go`). Windows (`WM_POINTER` in `windows/touch.go`) and Linux (GTK touch events in `linux/callback.go`) support multi-touch on touchscreen hardware in addition to pointer input.
9. **Web haptics**: `mobile.PlayHapticPattern` uses `navigator.vibrate` where the browser implements the Vibration API (primarily Android browsers); `mobile.PlayHaptic` is a no-op and Safari/iOS lacks `navigator.vibrate` (`web/env.go`, `web/haptics.go`).
10. **Web motion sensors**: `WatchMotion` reads `DeviceMotionEvent` and `DeviceOrientationEvent` in secure mobile browser contexts only (Safari requires `RequestPermission(PermissionMotion)` from a user gesture); desktop browsers and magnetometers report unavailable (`docs/architecture/location-motion.md`; [nsgo#1208](https://github.com/nsgo-dev/nsgo/issues/1208)).
11. **Web and mini program local saves**: `save.StorageBackend(cx.Storage(), ...)` persists to browser `localStorage` or mini program host storage, but `cx.DataDir()` is empty so `save.FileBackend` does not apply (`pkg/save/backend.go`).
12. **HarmonyOS local saves**: `internal/platform/harmonyos/harmonyos.go` passes no persistent `Storage` store to `engine.Start`, so `cx.Storage()` falls back to an in-memory store (`core.NewStore(nil)`) and `js/wasm` cannot write directly to host paths in `DataDir` ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)).
13. **macOS OS cloud save**: Apple iCloud ubiquity containers require a provisioning profile with iCloud entitlements, which NSGo embeds only in Mac App Store builds (`sign.macos_profile`); Developer ID and ad hoc builds leave iCloud out and return `ErrCloudUnavailable` (`docs/architecture/cloud.md`).
14. **Android OS cloud save**: Google Play Games Saved Games works via `CloudStorage.java` reflection only when the Play Games Services SDK is packaged with the app/host and the player is signed in; otherwise `Env.CanUseCloudStorage()` is false and `liveops.PlatformCloud` returns `ErrCloudUnavailable` (`docs/architecture/cloud.md`, `android/protocol.go`).
15. **HarmonyOS self-hosted cloud save**: `liveops.CloudClient` runs Go's `net/http` over ArkWeb's `fetch`, requiring network permission and CORS `allowedOrigins`, and is not tested in CI ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)).
16. **Web and HarmonyOS WebSocket**: `pkg/online/netplay/ws_js.go` wraps the browser `WebSocket` global for client `DialWebSocket` only (`ListenWebSocket` is native-only). On HarmonyOS this runs inside ArkWeb and is not tested in CI ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)).
17. **Android game services**: the Go wire protocol (`gameservices_android.go`) is implemented, but NSGo `v0.3.4`'s prebuilt `NsgoView.java` does not yet set the Play Games Services capability bit (`more & 64`), so `Env.CanUseGameServices()` is false and `achievements` / `leaderboard` return `ErrUnsupported` until the Java reflection hook lands (`docs/architecture/gameservices.md`).
18. **Linux and Web local notifications**: immediate notifications work, and `Env.CanScheduleNotifications()` is true, but scheduled notifications are held in memory by `driver.NotificationScheduler` and fire only while the app or browser page remains open (`linux/env.go`, `web/env.go`, `docs/architecture/services.md`).
19. **Steam integration**: `pkg/online/presence` (`ISteamFriends` via `purego`), `pkg/modding` (`SteamWorkshop` via `purego`), and `liveops.DirCloud` (Steam Auto-Cloud) build and run on macOS, Windows, and Linux, but running NSGo games under the Steam client, Steam Linux Runtime, Steam Deck / gamescope, Steam Overlay, and Steam Input is still being verified in [nsgo#1228](https://github.com/nsgo-dev/nsgo/issues/1228).
20. **Windows CI**: `.github/workflows/ci.yml` cross-compiles and vets `windows` with `go tool nsgo check` and runs `go tool nsgo test ./...` and the affected examples' tests on a Windows runner ([game#1305](https://github.com/nsgo-dev/nsgo-game/issues/1305)), but no example is smoke-run in a Windows window.
21. **iOS and Android CI**: `.github/workflows/ci.yml` compiles and vets `ios`, `ios_simulator`, and `android` with `go tool nsgo check`, and `.github/workflows/nightly.yml` smoke-runs Cave Run and the tutorial's last chapter on an iOS simulator and an Android emulator each night ([game#1306](https://github.com/nsgo-dev/nsgo-game/issues/1306)), but the test suite does not run on either.
22. **Web CI**: `.github/workflows/ci.yml` cross-compiles and vets `web` with `go tool nsgo check` and `.github/workflows/nightly.yml` smoke-runs Cave Run and the tutorial's last chapter in headless Chromium each night, but the test suite does not run in a browser.

## How each row is decided

Reviewers can keep the matrix current by checking these exact runtime guards, build tags, and workflow files:

| Feature | Runtime check or build tag | Deciding source |
| --- | --- | --- |
| 2D rendering | `core.Canvas` (`driver.ItemCanvas`), `core.Pixels`, `core.Shader`, `nsgo_noshader` | NSGo `internal/platform/*/canvas*`, `internal/platform/watchos/watchos.go`, `docs/architecture/harmonyos.md`, `docs/architecture/miniprogram.md` |
| 3D rendering (GPU view) | `core.Env.SupportsGPU()` | NSGo `core/env.go` (`SupportsGPU`), `gpu/view.go`, `internal/platform/ios/env.go`, `docs/architecture/gpu.md` |
| Audio | `core.Env.CanPlayAudio()`, `core.Env.CanScheduleAudio()` | NSGo `core/env.go` (`CanPlayAudio`, `CanScheduleAudio`), `internal/platform/ios/env.go`, `internal/platform/harmonyos/env.go`, `internal/platform/miniprogram/env.go`, `docs/architecture/audio.md` |
| Keyboard and mouse | `driver.EventKeyDown`, `core.Env.CanLockPointer()`, `core.Env.SupportsCustomCursor()` | NSGo `core/env.go` (`CanLockPointer`, `SupportsCustomCursor`), `internal/platform/ios/keycommands.go`, `internal/platform/harmonyos/keyboard.go`; game [`pkg/input`](../../../pkg/input/) |
| Gamepad | `core.Env.SupportsGamepads()`, `nsgo/gamepad` build tags | NSGo `core/env.go` (`SupportsGamepads`), `gamepad/gamepad_apple.go`, `gamepad/gamepad_other.go` (`(ios && nsgowatch) \|\| (js && wasm && (nsgominiprogram \|\| nsgoharmony))`) |
| Touch | `driver.EventTouch`, `core.Env.Pointer()` | NSGo `core/env.go` (`Pointer`), `internal/platform/macos/macos.go`, `internal/platform/windows/touch.go`, `internal/platform/linux/callback.go`, `internal/platform/ios/touch.go`, `docs/architecture/device-differences.md` |
| Haptics | `mobile.PlayHaptic`, `core.Env.CanPlayHapticPattern()` | NSGo `core/env.go` (`CanPlayHapticPattern`), `internal/platform/ios/ios.go`, `internal/platform/android/protocol.go`, `internal/platform/web/haptics.go`, `docs/architecture/services.md` |
| Motion sensors | `core.Scope.WatchMotion`, `core.PermissionMotion` | NSGo `internal/platform/apple/sensors.go`, `internal/platform/watchos/watchos.go`, `docs/architecture/location-motion.md` |
| Local saves | `core.Scope.Storage()`, `core.Scope.DataDir()` | Game [`pkg/save/backend.go`](../../../pkg/save/backend.go); NSGo `internal/platform/web/web.go`, `internal/platform/harmonyos/harmonyos.go`, `internal/platform/miniprogram/miniprogram.go` |
| OS cloud save | `core.Env.CanUseCloudStorage()`, `nsgo/cloud` (`darwin`, `android`, `!darwin && !android`) | Game [`pkg/online/liveops/cloud_platform.go`](../../../pkg/online/liveops/cloud_platform.go) (`CloudProviderFor`, `PlatformCloud`); NSGo `core/env.go` (`CanUseCloudStorage`), `cloud/cloud_apple.go`, `cloud/cloud_android.go`, `cloud/cloud_other.go`, `docs/architecture/cloud.md` |
| Self-hosted cloud save | `net/http` client (`liveops.CloudClient`); server SQLite/Postgres `!js && !wasip1` | Game [`pkg/online/liveops/cloudclient.go`](../../../pkg/online/liveops/cloudclient.go), [`pkg/online/cloudsave/doc.go`](../../../pkg/online/cloudsave/doc.go) |
| UDP | `//go:build !js` | Game [`pkg/online/netplay/udp_native.go`](../../../pkg/online/netplay/udp_native.go), [`pkg/online/netplay/udp_session_native.go`](../../../pkg/online/netplay/udp_session_native.go) |
| WebSocket | `//go:build !js` and `//go:build js && wasm` (`js.Global().Get("WebSocket").Truthy()`) | Game [`pkg/online/netplay/ws_native.go`](../../../pkg/online/netplay/ws_native.go), [`pkg/online/netplay/ws_js.go`](../../../pkg/online/netplay/ws_js.go) |
| Game services | `core.Env.CanUseGameServices()`, `nsgo/gameservices` (`darwin && !nsgowatch`, `android`, other) | Game [`pkg/online/achievements/services.go`](../../../pkg/online/achievements/services.go), [`pkg/online/leaderboard`](../../../pkg/online/leaderboard/); NSGo `core/env.go` (`CanUseGameServices`), `gameservices/gameservices.go`, `internal/platform/android/java/dev/oneo/nsgo/NsgoView.java`, `docs/architecture/gameservices.md` |
| In-app purchases | `core.Env.CanPurchase()` | Game [`pkg/online/liveops/purchases.go`](../../../pkg/online/liveops/purchases.go) (`Purchases.Available`); NSGo `core/env.go` (`CanPurchase`), `internal/platform/macos/macos.go`, `internal/platform/ios/env.go` |
| Local notifications | `core.Scope.ShowNotification`, `core.Env.CanScheduleNotifications()` | NSGo `core/env.go` (`CanScheduleNotifications`), `internal/platform/ios/env.go`, `internal/platform/watchos/watchos.go`, `docs/architecture/services.md` |
| Remote push | No public API in NSGo `v0.3.4` | NSGo `docs/architecture/remote-push.md` |
| Steam integration | `//go:build (darwin && !ios) \|\| (linux && !android) \|\| windows` | Game [`pkg/online/presence/steam_unix.go`](../../../pkg/online/presence/steam_unix.go), [`pkg/online/presence/steam_windows.go`](../../../pkg/online/presence/steam_windows.go), [`pkg/online/presence/steam_unsupported.go`](../../../pkg/online/presence/steam_unsupported.go), [`pkg/modding/workshop_steam.go`](../../../pkg/modding/workshop_steam.go) |
| The editor | `//go:build ios \|\| android \|\| js` (disabled stubs) | Game [`pkg/editor/agent_runner_other.go`](../../../pkg/editor/agent_runner_other.go), [`pkg/editor/run_game_unsupported.go`](../../../pkg/editor/run_game_unsupported.go), [`pkg/editor/build_device_other.go`](../../../pkg/editor/build_device_other.go) |
| Tested in CI | CI workflow jobs and `nsgo check` target lists | Game [`.github/workflows/ci.yml`](../../../.github/workflows/ci.yml), [`.github/workflows/nightly.yml`](../../../.github/workflows/nightly.yml) |

## Experimental targets

HarmonyOS, tvOS, watchOS, and mini programs are outside the first stage of NSGo Game and are not built or vetted by this repository's CI. In NSGo `v0.3.4`, all four disable `Env.SupportsGPU()` and `Env.CanPlayAudio()`, so a 3D game renders an empty fallback view and any game using `pkg/sound` runs silent:

- **HarmonyOS**: preview ArkWeb + ArkUI target; lacks GPU views, audio, gamepads, haptics, motion sensors, persistent `core.Storage`, native notifications, UDP, and game services ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)).
- **tvOS**: shares the iOS backend with gamepads, Game Center, StoreKit, and iCloud, but `ios/env.go` disables audio and GPU views until tvOS verification finishes ([nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317)).
- **watchOS**: SwiftUI host with 2D `Canvas`, touch, motion sensors, local saves, and local notifications, but no Metal/GPU view, no audio, no gamepads, no haptics, no iCloud, and no Game Center ([nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318)).
- **Mini programs** (WeChat, QQ, Alipay, Douyin): logic-layer `js/wasm` with `nsgo_noshader` and a 2 MB package cap; no GPU view, no audio, no gamepads, no haptics, no motion sensors, and no standard browser `fetch` or `WebSocket` globals ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)).

Mini games (`minigame_wechat`, `minigame_douyin`, the `minigame` export platform) came after the matrix above was verified and have no column in it. They run `js/wasm` on WeChat's and Douyin's game runtimes with `nsgo_noshader`: NSGo paints the view tree on the screen canvas, takes touches and text through the host keyboard, and plays audio through the host's audio contexts (`Env.CanPlayAudio()` is true), but there is no GPU view, no shader and no gamepad yet, and this repository's CI does not build them. The main package is held to 4 MB, so a game past it splits its resources into subpackages through an export preset's `delivery` ([Releasing in Mainland China](shipping-china.md#mini-games-wechat-douyin); [nsgo#2671](https://github.com/nsgo-dev/nsgo/issues/2671)).

## Upstream gaps

Every "Not available" or runtime-blocked cell in the matrix points to an open tracking issue:

| Issue | Scope |
| --- | --- |
| [nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369) | In-app purchases on Android (Google Play Billing) |
| [nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370) | In-app purchases on Windows, Linux, Web, and other targets |
| [nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59) | Remote push notifications (APNs and FCM) |
| [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323) | Remote push open design decisions and provider adapters |
| [nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521) | HarmonyOS platform parity |
| [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320) | HarmonyOS preview target gaps |
| [nsgo#1317](https://github.com/nsgo-dev/nsgo/issues/1317) | Apple TV (tvOS) remaining gaps (audio, GPU view) |
| [nsgo#1318](https://github.com/nsgo-dev/nsgo/issues/1318) | Apple Watch (watchOS) remaining gaps |
| [nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505) | Mini programs larger apps and 2 MB package constraints |
| [nsgo#2671](https://github.com/nsgo-dev/nsgo/issues/2671) | WeChat and Douyin mini game targets |
| [nsgo#1208](https://github.com/nsgo-dev/nsgo/issues/1208) | Web motion sensors (`WatchMotion`) |
| [nsgo#1228](https://github.com/nsgo-dev/nsgo/issues/1228) | Steam client, Steam Linux Runtime, Steam Deck, overlay, and Steam Input verification |
| [game#1305](https://github.com/nsgo-dev/nsgo-game/issues/1305) | Running the `nsgo-dev/nsgo-game` test suite on Windows in CI |
| [game#1306](https://github.com/nsgo-dev/nsgo-game/issues/1306) | Smoke-running examples on an iOS simulator and Android emulator in CI |

## Out of scope

- **Game consoles** (Nintendo Switch, PlayStation, Xbox): console SDKs are under NDA and require C toolchains, whereas NSGo and NSGo Game are pure Go with no hand-written C.
- **VR and AR**: currently out of scope until NSGo exposes an XR runtime ([#495](https://github.com/nsgo-dev/nsgo-game/issues/495); see [VR and AR](#vr-and-ar)).
- **Target-specific exclusions**: desktop operating systems have no OS-wide cloud save daemon (use `liveops.DirCloud` with Steam Auto-Cloud or `liveops.CloudClient` over [cloudsave](cloudsave.md)), desktop targets have no mobile haptic or Core Motion APIs, browsers cannot open raw UDP sockets, Steamworks is desktop-only, and the visual [Scene Editor](editor.md) is a desktop tool.

See [Building and Shipping](shipping.md) for packaging, signing, notarization, store channels, and `nsgo check` commands across the six primary build targets.

## VR and AR

NSGo Game does not support VR or AR for now ([#495](https://github.com/nsgo-dev/nsgo-game/issues/495)). Every package draws into one flat NSGo view, a `Canvas` or a GPU view, and reads touch, mouse, keyboard, gamepads and device motion. NSGo currently has no XR runtime on any of its targets, and this repository uses only NSGo's public API and holds no platform code, so it cannot add one itself.

XR work here can start once NSGo provides, on at least one runtime (OpenXR on desktop and Android headsets, visionOS, ARKit, ARCore or WebXR):

- **An XR session**: starting it, pausing when the headset is taken off or the app loses focus, and ending it.
- **Poses**: the head's and each controller's pose every frame, predicted for when the frame is shown, and the runtime's controller and hand input.
- **Stereo rendering**: a render target per eye with its own view and projection, drawn by the GPU view at the headset's rate and handed to the runtime's compositor.
- **For AR**: the camera's passthrough behind the drawing, detected planes, hit tests against the real world and anchors that stay in place.

OpenXR is the runtime to target first, since one API covers headsets on Windows, Linux and Android, three of NSGo's targets; visionOS, ARKit, ARCore and WebXR can follow. The session, poses and stereo rendering come first and are enough for VR; the AR items come after them.

With those, this repository would add an XR camera rig to `scene3d` and XR actions to `input`, reusing `math3d`'s transforms for poses. Until then a 3D game runs on a flat screen.
