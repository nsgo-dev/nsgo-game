---
title: Live operations
description: Crash reports, analytics, purchases, ads, remote config and events.
group: Multiplayer & Online
order: 147
---

## Web portal breaks ([#1766](https://github.com/nsgo-dev/nsgo-game/issues/1766))

`liveops.Portal` coordinates Poki (`PortalPoki`) and CrazyGames SDK v3 (`PortalCrazyGames`) on web builds (`js/wasm`), while degrading to `PortalNone` (a safe no-op) on native targets and in tests. It builds directly on [`pkg/hostbridge`](shipping.md#web-host-bridge) (#1486) rather than duplicating pause, mute, loading, or gameplay handling.

- **Provider selection**: configure `portal:` in `game.yaml` (`provider: auto | none | poki | crazygames`, optional `scriptURL` for local SDK testing) and pass `gameProject.Portal.EffectiveProvider()` to `liveops.NewPortal`, or pass `AutoDetect: true` to match the browser's page host or iframe referrer via `DetectPortalProvider`.
- **Web SDK bindings (`js/wasm`)**:
  - **Poki (`PokiSDK`)**: loads `poki-sdk.js` if not already on the page, awaits `PokiSDK.init()`, reports `gameLoadingFinished()`, `gameplayStart()` and `gameplayStop()`, and runs `commercialBreak()` and `rewardedBreak()` (granting only when the promise resolves `true`).
  - **CrazyGames SDK v3 (`CrazyGames.SDK`)**: loads `crazygames-sdk-v3.js` if absent, awaits `SDK.init()`, supports `LoadingStart` (`game.loadingStart()`), `LoadingFinished` (`game.loadingStop()`), `GameplayStart` / `GameplayStop`, `Happytime` (`game.happytime()`), `ad.requestAd("midgame" | "rewarded", {adStarted, adFinished, adError})`, and follows `game.settings.muteAudio` via `addSettingsChangeListener` (holding a separate `Bridge.SuspendAudio()` so ad breaks never unmute a portal-muted game).
- **Break lifecycle & safety**: `Break` / `BreakAsync` and `Rewarded` / `RewardedAsync` enforce one active break at a time (`ErrPortalBusy` on overlap), run hooks in strict order (`Pause` -> `Mute` -> `ResetInput` -> SDK break -> `Unmute` -> `Resume`), bound every SDK call with `Timeout` (default 10 s, recovering even when an SDK never calls back and returning `ErrPortalTimeout`), and grant a reward **only** when the SDK reports verified success before timeout.
- **HostBridge wiring**: passing `Bridge: bridge` and `Actions: actions` to `NewPortal` composes pause and audio holds with `Bridge.HoldPause()` and `Bridge.SuspendAudio()`, forwards `Bridge.Loaded()`, `GameplayStarted()`, and `GameplayStopped()` to the portal SDK in FIFO order, and releases JS callbacks and listeners on `cx.Cleanup` or `Portal.Close()`. See [`examples/slidegem`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem) for a complete wired example.
- **As an `AdHost`**: `portal.AdHost(cx)` shows [`Ads`](#mini-game-ads)' rewarded ads as rewarded breaks and its interstitials as commercial breaks, so a web game gets show IDs, interstitial caps and `ad_show` analytics on Poki and CrazyGames too. Its shows share the portal's one-break guard (`ErrPortalBusy`) and `Timeout` and run `done` on `cx`; `Ads` suspends the game with the same `BreakHooks` composition, so pass `Bridge` and `Actions` to `NewAds` rather than to the portal's breaks. Banners and a portal without a provider fail with `ErrAdUnavailable`.

```go
bridge := hostbridge.Attach(cx, &loop, mixer)
portal, err := liveops.NewPortal(cx, liveops.PortalOptions{
	Config:  gameProject.Portal.EffectiveProvider(), // "auto", "poki", "crazygames", or "none"
	Bridge:  bridge,
	Actions: actions,
})

// Before restarting a run:
portal.BreakAsync(cx, func(error) {
	restartRun()
})

// Opt-in rewarded continue:
portal.RewardedAsync(cx, func(granted bool, err error) {
	if err == nil && granted {
		revivePlayer()
	}
})
```

For Newgrounds web games, declare medal IDs in `achievements.yaml` (`platforms.newgrounds`) with `achievements.NewgroundsReporter` and scoreboard IDs in `leaderboards.yaml` (`newgrounds`) with `leaderboard.WithNewgrounds`. See [Achievements](achievements.md#newgroundsio-medals) and [leaderboard](leaderboard.md#newgroundsio-scoreboards).

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
```

`liveops` holds provider-agnostic live operations primitives for NSGo games. It uses only Go's standard library, `github.com/nsgo-dev/nsgo-game` and NSGo's public `core` and `cloud` APIs, and links no third-party crash, analytics, ad or payment SDKs. For mainland China releases—first-launch privacy consent gating, self-hosted fallbacks on Android devices without Google Play Services, and planned anti-addiction hooks—see [Releasing in Mainland China](shipping-china.md).

## Scope decision ([#194](https://github.com/nsgo-dev/nsgo-game/issues/194))

| Area | Status | Rationale |
| --- | --- | --- |
| **Crash reports** ([#195](https://github.com/nsgo-dev/nsgo-game/issues/195)) | In scope | Provider-agnostic panic capture with a fixed-size step ring buffer, stack trace, metadata and optional state snapshot. |
| **Analytics** ([#198](https://github.com/nsgo-dev/nsgo-game/issues/198)) | In scope | Provider-agnostic, strictly consent-gated event API backed by `core.Storage`. Zero events are sent or buffered before explicit opt-in consent. |
| **Cloud saves** ([#196](https://github.com/nsgo-dev/nsgo-game/issues/196)) | In scope | Provider-agnostic `CloudSync` interface, `PlatformCloud` over NSGo's `cloud` package (iCloud on macOS/iOS, Google Play Games Saved Games on Android, in-memory store in `nsgotest`), `DirCloud` for Steam Auto-Cloud and other synced directories, `CloudClient` for the self-hosted [cloudsave](cloudsave.md) service ([#557](https://github.com/nsgo-dev/nsgo-game/issues/557)), and `CloudSyncer` conflict resolution ([#539](https://github.com/nsgo-dev/nsgo-game/issues/539)). |
| **In-app purchases** ([#369](https://github.com/nsgo-dev/nsgo-game/issues/369)) | In scope | `Purchases` over NSGo's purchase services: consumables credited into the save exactly once, unlocks and subscriptions from the store's entitlements, restore, Ask to Buy and an optional server check. |
| **Local reminders** ([#1310](https://github.com/nsgo-dev/nsgo-game/issues/1310)) | In scope | `Reminders` over NSGo's `core.Scope.ShowNotification`: versioned YAML definitions (`RemindersConfig`), permission prompted only on first `Schedule` or explicit `RequestPermission`, persisted player toggle, local-time `QuietHours`, and foreground cancel/reschedule/keep rules. |
| **Review prompts** ([#1767](https://github.com/nsgo-dev/nsgo-game/issues/1767)) | In scope | `ReviewPrompt` over `core.Storage` and `core.Scope.RequestReview`: gates store rating requests on sessions, elapsed days, positive moments, cooldown and once-per-version rules, suppresses prompts after negative moments, and fails closed on corrupt state or unsupported platforms. |
| **Share cards and invites** ([#1738](https://github.com/nsgo-dev/nsgo-game/issues/1738)) | In scope | `Invites` over `ShareHost`: bounded canonical `key=value&…` payloads with optional HMAC-SHA256 signing, at-most-once cold-launch and warm-resume delivery, native/web `PlatformShareHost`, mini-game `MiniGameShareHost` (ready for [nsgo#2672](https://github.com/nsgo-dev/nsgo/issues/2672)), and 5:4 frame snapshot helpers. |
| **Remote push** ([#1310](https://github.com/nsgo-dev/nsgo-game/issues/1310)) | Pending upstream | Waiting on NSGo remote push ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59)) and its design decisions ([nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)). Remote push is currently unavailable everywhere. |
| **Mini-game ads** ([#1739](https://github.com/nsgo-dev/nsgo-game/issues/1739)) | In scope | `Ads` over a host `AdHost`: rewards only for a video watched to the end and at most once per show, no-fill and failure results, one ad at a time, interstitial cap, interval and `Disabled` predicate, per-platform unit IDs and banner frames in `ads.yaml`, banners shown (`ShowBanner` / `ShowBannerAt`) and hidden, and pause and input-reset hooks. `MiniGameAdHost` drives WeChat and Douyin ad objects through `MiniGameAdDriver`, wired to NSGo's `miniprogram` package by `NewMiniProgramAdDriver`. |
| **Web portal SDKs** ([#1766](https://github.com/nsgo-dev/nsgo-game/issues/1766)) | In scope | `Portal` and `NewPortal` over `hostbridge.Bridge` (#1486) and `input.Actions`: Poki (`PokiSDK`) and CrazyGames SDK v3 (`CrazyGames.SDK`) bindings on `js/wasm` with script loading, `game.yaml` or host detection, `muteAudio`, non-overlapping commercial/rewarded breaks with timeout fallback, and no-op `PortalNone` off the web. |
| **Wall-clock schedules** ([#1333](https://github.com/nsgo-dev/nsgo-game/issues/1333)) | In scope | NSGo-free `pkg/online/liveops/schedule` for daily, weekly and monthly resets and half-open `[start, end)` event windows in IANA time zones (embedded `time/tzdata` on every platform except Android, which reads the system tzdata), driven by caller-supplied server time. |
| **Signed remote config & A/B experiments** ([#1645](https://github.com/nsgo-dev/nsgo-game/issues/1645)) | In scope | NSGo-free `pkg/online/liveops/remoteconfig` (`remoteconfig.yaml`, Ed25519 signing/verification, deterministic bucketing evaluator, `GET /v1/config` hot-reloading service) paired with client `liveops.RemoteConfig` (ETag caching, `Activate` isolation, forced-update `minAppVersion`, consent-gated exposure events) and `game remoteconfig check\|sign\|diff\|keygen`. |
| **Native ad SDKs** ([#199](https://github.com/nsgo-dev/nsgo-game/issues/199)) | Out of scope | Ad networks (AdMob, AppLovin and similar) require proprietary native SDKs with heavy store-policy and privacy obligations. Keep them out of the core `game` module; games that need them embed native SDK views directly via NSGo. |

## Crash reports

`CrashReporter` keeps the most recent simulation steps in a pre-allocated ring buffer (`DefaultHistorySize` = 120, zero allocations in steady state) and guards `gameloop.Loop` callbacks or arbitrary functions against panics.

- `RecordStep(dt, summary)` and `RecordStepData(dt, summary, data)` append a `StepRecord` to the ring buffer and return its monotonic step number.
- `WrapLoop(l)` returns a guarded `*gameloop.Loop`; `GuardLoop(l)` wraps `l.Update` and `l.Draw` in place. When `Update` does not call `RecordStep` itself during a step, the guard records an `"update"` step automatically, including for the step that panicked.
- `RunSafe(fn)` guards any callback and reports whether it panicked.
- On panic, the reporter builds a JSON-marshalable `CrashReport` holding `Timestamp`, `Panic`, `Message`, `Stack` (`runtime/debug.Stack`), `Step`, chronological `LastSteps` (oldest to newest), optional `State` from `CaptureState`, a copy of `Metadata`, release-safe `Logs` from `LogRing`, `Environment` (OS/CPU/Go/build info and optional `GPUAdapter`), and an optional rolling `ReplayTail` (`*replay.Recording`), then passes it to `Reporter`.
- Set `Rethrow: true` when the process should still panic after `Reporter` finishes persisting or shipping the report.
- Set `QueueDir` to a private data-directory path to atomically persist each recovered report before `Reporter` runs. `LoadQueuedReports` reads valid queued JSON in lexical order and skips corrupt files for the next upload attempt.
- `CrashReport.Fingerprint()` returns a stable `sha256:` grouping key after removing runtime addresses, goroutine IDs and source line numbers from the stack.
- `crashreport.ScrubPII` (and `liveops.ScrubCrashReport`) redacts macOS/Linux/Windows user home paths, email addresses, bearer/auth/API tokens and `analytics.IsForbiddenKey` metadata keys across `Message`, `Panic`, `Stack`, `Logs`, `LastSteps`, `Metadata`, `State`, `Environment` and `ReplayTail` while keeping `Fingerprint()` stable.
- `CrashUploader` flushes queued reports only after a consent callback allows the crash purpose. `Scrub` runs before `Upload` (defaulting to `crashreport.ScrubPII` when `Scrub` is nil), successful files are removed, and an upload error leaves the remaining queue for retry on the next launch.
- `NewLogRing`, `CollectEnvironment` and `NewReplayTailRecorder` work identically under `-tags release` (unlike `pkg/tooling/gamedebug`, which compiles out in release builds). `ExportCrashBundle` writes a scrubbed, byte-for-byte deterministic offline `.zip` archive (`crash.yaml`, `logs.txt`, `replay.yaml`, `stack.txt`) without mutating the caller's report.
- `CrashReport`, `StepRecord`, `LogLine`, `LogRing`, `GPUAdapter` and `Environment` are aliases for the types in `pkg/online/liveops/crashreport`, a package that imports no NSGo packages, so a headless dedicated server builds the same report schema (`gameserver.Panic.Report`, see [the server guide](gameserver.md#stopping)). Existing code keeps working unchanged.

```go
reporter := liveops.NewCrashReporter(liveops.CrashOptions{
	HistorySize:  120,
	Reporter:     func(r liveops.CrashReport) { uploadOrSave(r) },
	CaptureState: func() any { return world.Snapshot() },
	Metadata:     map[string]string{"version": appVersion, "scene": "level-1"},
	Now:          cx.Now,
})

loop := reporter.WrapLoop(&gameloop.Loop{
	Update: func(dt time.Duration) {
		reporter.RecordStep(dt, "world.step")
		world.Step(dt)
	},
	Draw: func(alpha float64) { world.Draw(alpha) },
})
loop.Run(cx)
```

### Crash fingerprints

`liveops.CrashReport.Fingerprint()` returns a stable SHA-256 grouping key derived from the top application stack frames. It omits file paths, line numbers, goroutine IDs and runtime frames, so moving a line or recovering the same panic on another goroutine keeps the same grouping key. Include the fingerprint with an uploaded report, while retaining the full stack for diagnosis.

## Analytics

`Analytics` gates every event on explicit opt-in consent (`ConsentGranted`) and ships no third-party telemetry SDK.

- Consent states are `ConsentUnknown` (default), `ConsentDenied` and `ConsentGranted`.
- `NewAnalytics(store, key, provider)` persists the choice in `core.Storage` under `key` (`DefaultConsentKey` when empty) and fails closed to `ConsentUnknown` if the stored value is missing or unrecognized. `NewMemoryAnalytics(provider)` keeps consent in memory only.
- `Track(name, props)` returns `false` and drops the event immediately whenever consent is `ConsentUnknown` or `ConsentDenied` — events are never sent and never buffered for retroactive replay.
- When consent is `ConsentGranted`, `Track` defensively copies `props` and dispatches an `Event` (an alias for `analytics.Event`) to `AnalyticsProvider.Send`.
- Calling `SetConsent(ConsentDenied)` immediately stops all subsequent `Track` and `Flush` calls.
- A buffering provider may implement `ConsentRevoker.Purge`; revoking or clearing consent calls it once after the stored choice changes so queued events are discarded before future delivery.

```go
analytics := liveops.NewAnalytics(cx.Storage(), "liveops.consent", myProvider)
analytics.SetClock(cx.Now)

// Dropped before explicit opt-in:
analytics.Track("app_open", nil) // returns false, 0 events sent

// After player opts in:
_ = analytics.SetConsent(liveops.ConsentGranted)
analytics.Track("level_complete", map[string]any{"level": 1})
```

### Durable analytics batches and session context ([#1646](https://github.com/nsgo-dev/nsgo-game/issues/1646))

`liveops.NewBatchProviderWithOptions` builds an offline-durable, non-blocking `BatchProvider` backed by a bounded JSON Lines queue file in the app's data directory and a versioned JSON state sidecar (`<queue>.state.json`):

- **Never blocks `Track`**: `Send` validates the event and pushes it onto a buffered channel without disk or network I/O. One background worker persists bursts to disk, enforces `MaxBytes` (default 1 MiB) and `MaxAge` (default 7 days) by dropping the oldest whole events first, and uploads batches of up to `MaxBatchEvents` (default 100) with exponential backoff and jitter (`InitialBackoff`, `MaxBackoff`, `JitterFraction`).
- **Session and install context**: every queued `Event` receives a random `install` ID, a `session` ID (rotated after `SessionTimeout`, default 30 minutes, spent in the background or idle), a monotonic per-install `seq` persisted across restarts, plus `app_version`, `platform` and `locale`.
- **Background flush and lifecycle**: call `OnBackground()` / `OnForeground()` directly or wire NSGo lifecycle transitions with `AttachLifecycle(cx)` so going to the background triggers a non-blocking flush and returning after `SessionTimeout` starts a fresh session. Call `Close()` on exit so queued events survive restarts.
- **Consent revocation**: calling `Purge()` (automatically invoked by `Analytics` on revocation) clears the in-memory channel, deletes both the queue and state files, resets `seq` to 0 and rotates the `install` ID.
- **Property validation and forbidden keys**: `BatchProvider` and the collector accept only finite JSON scalars (`nil`, `bool`, integers, finite floats, strings) within size caps (`analytics.Limits`) and refuse nested objects, arrays, non-finite numbers and PII/free-text keys (`analytics.ForbiddenKeys()`: `access_token`, `address`, `bio`, `card_number`, `chat`, `comment`, `credit_card`, `e_mail`, `email`, `first_name`, `free_text`, `full_name`, `ip`, `ip_address`, `last_name`, `message`, `mobile`, `notes`, `passwd`, `password`, `phone`, `phone_number`, `real_name`, `refresh_token`, `secret`, `ssn`, `street_address`, `token`, `user_input`).

```go
provider, err := liveops.NewBatchProviderWithOptions(liveops.BatchOptions{
	Path:       filepath.Join(cx.DataDir(), "analytics.jsonl"),
	Endpoint:   "https://analytics.example.com/v1/events",
	Token:      currentAccessToken, // optional; empty sends anonymously
	AppVersion: appVersion,
	Platform:   runtime.GOOS,
	Locale:     activeLocale,
})
if err != nil {
	return err
}
provider.AttachLifecycle(cx)
defer provider.Close()

an := liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, provider)
```

For minimal synchronous queues without background workers, `liveops.NewBatchProvider(path, maxBytes, sink)` remains available.

### Self-hosted collector, sinks and event catalog (`pkg/online/liveops/analytics`)

Games that avoid third-party SDKs can run `apps/analyticsd` or mount `analytics.Service.Handler()` inside `pkg/online/backend` (`backend.Mount("/analytics", svc.Handler())`). `pkg/online/liveops/analytics` has no NSGo or SQL driver dependencies:

- **HTTP sink contract**:
  - `POST /v1/events` accepts `Content-Encoding: gzip` (default for `analytics.NewHTTPSink` and `BatchOptions.Endpoint`) or plain JSON Lines batches up to `MaxBatchBytes` uncompressed. `Authorization: Bearer <token>` is optional unless `RequireAuth` is true; any token that is sent is strictly verified with `authtoken.Verifier` (401 on invalid/expired/wrong-audience tokens). Retried batches are idempotently deduplicated by `(install, seq)`.
  - `POST /v1/properties` requires a valid account bearer token and merges validated JSON-scalar properties onto the account profile while maintaining `first_seen` and `last_seen`.
- **Versioned YAML event catalog**: `analytics.ParseCatalog` / `EncodeCatalog` define `version: 1` catalogs controlling `unknownEvents` (`accept` or `refuse`), global size caps and per-event property types (`string`, `number`, `bool`, `any`), required flags and `maxLength`.
- **Pluggable `analytics.Sink` backends**:
  - `analytics.OpenFileSink` writes daily UTC `<yyyy-mm-dd>.jsonl` files (with optional `Retain` day expiry and `Sync`), persistent `(install, seq)` deduplication across restarts, and atomic `profiles.json` for warehouse ingestion.
  - `pkg/online/liveops/analytics/pgstore` (`pgstore.Open(ctx, dsn)`) stores events in one PostgreSQL table (`analytics_events`) with `JSONB` properties and a partial unique index on `(install_id, seq)`, plus `analytics_profiles` with atomic `JSONB` merges for `first_seen`, `last_seen` and custom properties.
  - `analytics.NewMemorySink` provides an in-memory sink for tests.
- **Server-side events, profiles and derived sessions**: server code (match results, granted purchases) emits through the same `Service.Emit(ctx, account, ev)` path and updates audience attributes via `Service.UpdateProperties(ctx, account, props)` / `Service.Profile(ctx, account)`. `analytics.DeriveSessions` and `analytics.DeriveSessionEvents` derive `session_start` and `session_end` (`duration_ms`, `event_count`) directly from event `session` IDs without relying on fragile client-side exit hooks.

```sh
analyticsd init  -config analytics.yaml -catalog catalog.yaml
analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -data events -addr :8083
ANALYTICS_POSTGRES_DSN=postgres://... analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -addr :8083
```

### Load funnel ([#1487](https://github.com/nsgo-dev/nsgo-game/issues/1487))

`liveops.LoadFunnel` measures web and native startup from page open through `.wasm` download and compilation to first playable, emitting **at most one** consent-gated `load` event per session through `Analytics`:

- **Canonical stages (deterministic order)**: `LoadStagePageOpen` (`"page_open"`), `LoadStageDownloadStart` (`"download_start"`), `LoadStageDownloadEnd` (`"download_end"`), `LoadStageCompileEnd` (`"compile_end"`), `LoadStageGoStart` (`"go_start"`), `LoadStageFirstUpdate` (`"first_update"`), `LoadStageFirstFrame` (`"first_frame"`), `LoadStageFirstAssetGroup` (`"first_asset_group"`), and `LoadStagePlayable` (`"playable"`).
- **Loader stages and host bridge**: until NSGo forwards loader timings directly ([nsgo#2688](https://github.com/nsgo-dev/nsgo/issues/2688)), pass loader timestamps in milliseconds from navigation start through `MarkLoader(stage, elapsedMs)` or wire `AttachHost(cx)` to ingest `HostEventLoadStage` (`"loadStage"`) events sent by a web host module via `player.hostEvent` ([#1486](https://github.com/nsgo-dev/nsgo-game/issues/1486)). `AttachHost(cx)` also watches `cx.Env().Lifecycle()` so moving to the background during loading latches `page_hidden` to `true`.
- **Startup marks and metadata**: import Go startup milestones ([#1625](https://github.com/nsgo-dev/nsgo-game/issues/1625)) via `RecordStartup(LoadStartup{...})` (works in both development and release builds) or `SyncStartup()` (reads the development startup recorder; no-op in `-tags release`), and record environment details with `SetBytes`, `SetGPUBackend`, `SetPageHidden` (latched once `true` before `Finish`), and `SetFirstAssetGroupDuration`.
- **Non-negative monotonic timings**: non-finite (`NaN`/`Inf`) or overflowing loader timestamps are ignored, negative values clamp to `0`, canonical stages are clamped monotonically non-decreasing, and repeated marks keep the first valid timestamp. All properties are flat JSON scalars validated for `BatchProvider` ([#1646](https://github.com/nsgo-dev/nsgo-game/issues/1646)) and `apps/analyticsd`.
- **Strict consent boundary**: **nothing is sent from Go before consent allows analytics.** Calling `Finish()` while consent is `ConsentUnknown` freezes the load timings in memory and sends nothing; once consent is granted, `LoadFunnel` flushes the single `load` event automatically (or when `Flush()` is called after an external storage change). If consent is refused or revoked (including GPC or `AgeGate` child mode), the pending payload is dropped cleanly and never replayed.

| Property | Type | Meaning |
| --- | --- | --- |
| `<stage>_ms` | `int64` | Elapsed milliseconds from funnel origin (`page_open` on web, first Go mark on native) to each recorded stage. |
| `download_ms` | `int64` | `download_end_ms - download_start_ms` when both stages are recorded. |
| `compile_ms` | `int64` | `compile_end_ms - download_end_ms` when both stages are recorded. |
| `go_boot_ms` | `int64` | `go_start_ms - compile_end_ms` when both stages are recorded. |
| `first_asset_group_load_ms` | `int64` | Load duration of the first `assets.Group` when supplied via `RecordStartup`, `SyncStartup`, or `SetFirstAssetGroupDuration`. |
| `total_ms` | `int64` | Total elapsed milliseconds from funnel origin to `playable`. |
| `bytes` | `int64` | Total module/load bytes downloaded (omitted when 0). |
| `gpu_backend` | `string` | Active GPU backend name such as `"webgpu"`, `"webgl2"`, `"metal"`, `"vulkan"` (omitted when empty). |
| `page_hidden` | `bool` | `true` if the page or app was hidden at any point before `Finish()` (helps filter throttled background tabs). |
| `stage_order` | `string` | Comma-separated canonical list of stages reached in this session. |

```go
funnel := liveops.NewLoadFunnel(an)
funnel.SetClock(cx.Now)
funnel.AttachHost(cx) // ingests "loadStage" host events and lifecycle backgrounding
funnel.SetGPUBackend("webgpu")

// When the first playable scene is ready:
funnel.SyncStartup() // or funnel.RecordStartup(...) in release builds
funnel.Finish()      // emits once when consented, or queues in memory until consent is decided
```

**Host module snippet (including pre-Go abandon counts).** Players who close the tab during the `.wasm` download or compilation never start Go, so Go cannot observe them. Point `web.host` in `nsgo.yaml` at a JavaScript host module that forwards loader milestones to `LoadFunnel` over `player.hostEvent("loadStage", ...)` and optionally sends an anonymous `pagehide` beacon when the player leaves before the game posts `"loaded"`:

> **Consent notice:** Go sends **zero** load-funnel events before analytics consent is granted. The optional `pagehide` beacon below sends **no user, install, device, or session identifiers**—only the last stage name reached and whether the tab was hidden—for authors whose privacy and consent policy allows anonymous aggregate load-drop counts. Leave `abandonURL` empty if your policy requires prior consent even for anonymous aggregate counts.

```js
// web/host.js: forwards loader stages to liveops.LoadFunnel and optionally
// counts abandoned loads without any user or session identifier.
const abandonURL = "" // set to e.g. "/metrics/load-abandon" only if your consent policy allows anonymous aggregate counts

let player = null
let downloadStarted = false
let downloadEnded = false
let loaded = false
let bytesLoaded = 0
let lastStage = "page_open"
let pageHidden = document.visibilityState === "hidden"
const queued = [{ stage: "page_open", ms: 0 }]

function sendStage(payload) {
  if (player) player.hostEvent("loadStage", payload)
  else queued.push(payload)
}

document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "hidden" && !loaded) {
    pageHidden = true
    sendStage({ pageHidden: true })
  }
})

// Count players who leave before the game finishes loading, using zero
// identifiers (no user, install, device, or session ID).
window.addEventListener("pagehide", () => {
  if (loaded || !abandonURL || typeof navigator.sendBeacon !== "function") return
  const body = JSON.stringify({ stage: lastStage, page_hidden: pageHidden })
  navigator.sendBeacon(abandonURL, new Blob([body], { type: "application/json" }))
})

export function onProgress(state) {
  const now = performance.now()
  if (state === null) {
    if (!downloadEnded) {
      downloadEnded = true
      lastStage = "download_end"
      sendStage({ stage: "download_end", ms: now, bytes: bytesLoaded })
    }
    lastStage = "compile_end"
    sendStage({ stage: "compile_end", ms: now })
    return
  }
  if (!downloadStarted) {
    downloadStarted = true
    lastStage = "download_start"
    sendStage({ stage: "download_start", ms: now })
  }
  if (typeof state.loaded === "number" && state.loaded > bytesLoaded) {
    bytesLoaded = state.loaded
  }
  if (!downloadEnded && typeof state.total === "number" && state.total > 0 && state.loaded >= state.total) {
    downloadEnded = true
    lastStage = "download_end"
    sendStage({ stage: "download_end", ms: now, bytes: state.total })
  }
}

export async function createHost(p) {
  player = p
  const gpuBackend = navigator.gpu ? "webgpu" : "webgl2"
  sendStage({ gpuBackend, pageHidden })
  while (queued.length > 0) player.hostEvent("loadStage", queued.shift())
  return {
    call(name) {
      throw new Error(`the host does not answer ${name}`)
    },
    post(name) {
      if (name === "loaded") {
        loaded = true
        lastStage = "loaded"
      }
    },
  }
}
```

## Privacy and consent ([#1647](https://github.com/nsgo-dev/nsgo-game/issues/1647))

`liveops.Consent` is a shared, per-purpose consent manager persisted over `core.Storage` (or any `ConsentStorage` text adapter) as strict versioned JSON text (`DefaultConsentManagerKey` = `"liveops.consent"`). Analytics, crash diagnostics and game-specific features can all query the same manager so players can, for example, allow crash reports while refusing analytics.

- **Declared purposes**: built-in purposes are `AnalyticsPurpose` (`"analytics"`), `CrashPurpose` (`"crash"`), `PersonalizationPurpose` (`"personalization"`) and `MarketingPurpose` (`"marketing"`), returned by `DefaultPurposes()`. Pass `ConsentOptions.Purposes` to restrict or add game-specific `PurposeSpec` entries; undeclared purposes always fail closed.
- **Consent records & strict decoding**: each purpose stores a `ConsentRecord` with `Choice` (`UnknownChoice`, `GrantedChoice`, `DeniedChoice`, encoded as `"unknown"`, `"granted"`, `"denied"`), UTC timestamp `At`, privacy policy version `Policy`, and `Source` (`ConsentSourcePrompt`, `ConsentSourceSettings`, `ConsentSourceDefault`, `ConsentSourceGPC`, `ConsentSourceMigration`). Malformed JSON, unknown fields, trailing tokens, unsupported schema versions or unrecognised values fail closed across every regime without overwriting the stored payload until the player saves fresh choices.
- **Regimes, policy bumps and Global Privacy Control**:
  - `OptIn` (default) denies collection until explicitly granted, fitting GDPR, UK GDPR, ePrivacy and LGPD.
  - `OptOut` allows collection until denied or opted out, fitting CCPA/CPRA. Set `ConsentOptions.GPC: true` (or call `ApplyGPC()`) when a web browser reports Global Privacy Control (`navigator.globalPrivacyControl`) to opt out every purpose marked `RespectsGPC` with source `ConsentSourceGPC`.
  - Bumping `ConsentOptions.Policy` invalidates answers recorded under older policy versions: `RequiresPrompt(p)`, `RequiresPromptForPolicy(v)` and `NeedsPrompt()` report `true`, while `Record(p)` still exposes the previous timestamp and policy version for audit display.
- **Legacy analytics migration**: when the consent manager key is absent (or holds a bare `"granted"`/`"denied"` string), `NewConsentWithOptions` automatically migrates an existing bare value from `DefaultConsentKey` (`"liveops.analytics.consent"`) into `AnalyticsPurpose` with `ConsentSourceMigration`. Unrecognised legacy values fail closed.
- **Shared gating for `Analytics` and `CrashReporter`**:
  - `NewAnalyticsWithConsent(consent, purpose, provider)` gates `Track` and `Flush` on `consent.Allowed(purpose)` (defaulting to `AnalyticsPurpose`) and invokes `ConsentRevoker.Purge()` whenever consent is revoked through `SetConsent`, `consent.Set`, `DenyAll`, or `ApplyGPC`. Existing `NewAnalytics(store, key, provider)` remains unchanged and maps to `AnalyticsPurpose`.
  - Setting `CrashOptions.Consent` (with optional `ConsentPurpose`, defaulting to `CrashPurpose`) gates `CrashReporter`: panics are still recovered (and rethrown if `Rethrow` is true), but without consent `CaptureState` is never called, nothing is written to `QueueDir`, and `Reporter` is not invoked. Wire `CrashUploader.Consent` to `func() bool { return consent.Allowed(liveops.CrashPurpose) }`.
- **Consent screen and settings UI (`gameui`)**:
  - `gameui.NewConsentScreen` builds a first-launch and policy-update prompt directly from `consent.Purposes()` with equal-prominence **Reject all**, **Save choices** and **Accept all** actions, optional GPC notice, and reactive auto-dismissal via `View(cx)`.
  - `gameui.NewConsentSettingsSection` builds an embeddable Settings privacy section (`View(cx)` for native overlays, or `Widgets()` for canvas-only `gameui.VBox` menus) displaying each purpose's last recorded timestamp, policy version and source and persisting updates with `ConsentSourceSettings`.
  - Both localize every string through `*l10n.Catalog` (`privacy.consent.*`, `privacy.settings.*`, `privacy.purpose.<id>.{title,description}`) and can be restyled with `*gameui.Theme` or replaced entirely using the `Consent` methods directly.

```go
consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
	Storage: cx.Storage(),
	Policy:  "2026-11",
	Regime:  liveops.OptIn,
	Now:     cx.Now,
})

analytics := liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, myProvider)
reporter := liveops.NewCrashReporter(liveops.CrashOptions{
	Consent:      consent,
	CaptureState: func() any { return world.Snapshot() },
	Reporter:     func(r liveops.CrashReport) { uploadOrSave(r) },
	QueueDir:     filepath.Join(cx.DataDir(), "crashes"),
	Now:          cx.Now,
})
screen := gameui.NewConsentScreen(gameui.ConsentScreenConfig{
	Consent: consent,
	Catalog: catalog,
	Locale:  activeLocale,
})
```

### Mapping purposes to store privacy declarations

When preparing App Store Connect and Google Play submissions, declare only the purposes your game actually collects and link each purpose to your privacy policy:

| `liveops.Purpose` | Typical data collected | Apple Privacy Manifest (`PrivacyInfo.xcprivacy`) | Google Play Data safety form |
| --- | --- | --- | --- |
| `AnalyticsPurpose` (`"analytics"`) | Gameplay progression, session duration, funnel timings, feature usage | `NSPrivacyCollectedDataTypeProductInteraction` / `NSPrivacyCollectedDataTypePerformanceData` · Purpose: `NSPrivacyCollectedDataTypePurposeAnalytics` | **App activity** (App interactions) & **App info and performance** (Other app performance data) · Purpose: **Analytics** |
| `CrashPurpose` (`"crash"`) | Stack traces, step ring buffer, device/build metadata, optional `CaptureState` snapshot | `NSPrivacyCollectedDataTypeCrashData` · Purpose: `NSPrivacyCollectedDataTypePurposeAppFunctionality` or `Analytics` (omit `CaptureState` PII or declare it) | **App info and performance** (Crash logs, Diagnostics) · Purpose: **Analytics** / **App functionality** |
| `PersonalizationPurpose` (`"personalization"`) | Player segment, offer preferences, gameplay style profile | `NSPrivacyCollectedDataTypeProductInteraction` / `NSPrivacyCollectedDataTypeOtherUsageData` · Purpose: `NSPrivacyCollectedDataTypePurposeProductPersonalization` | **App activity** (In-app search / interactions) · Purpose: **Personalization** |
| `MarketingPurpose` (`"marketing"`) | Campaign attribution, referral codes, promotional engagement, third-party sharing | `NSPrivacyCollectedDataTypeAdvertisingData` · Purpose: `NSPrivacyCollectedDataTypePurposeThirdPartyAdvertising` or `DeveloperAdvertising` (`NSPrivacyTracking: true` when tracking across apps/sites) | **Device or other IDs** / **App activity** · Purpose: **Advertising or marketing** (mark **Shared** when sent to third parties) |

Apple's App Tracking Transparency (ATT) prompt is separate from in-app consent and waits on an NSGo platform API; do not claim `NSPrivacyTracking` without requesting ATT where Apple requires it.

### Age gate and child mode

`liveops.AgeGate` and `gameui.AgeGateScreen` / `gameui.ParentalGate` provide COPPA, GDPR Article 8, Apple Kids category (Guideline 1.3) and Google Play Families compliance across every liveops feature ([#1648](https://github.com/nsgo-dev/nsgo-game/issues/1648)):

- **Neutral age gate and band-only persistence**: `NewAgeGateWithOptions` stores only the derived `AgeBand` (`Under13`, `Age13To15`, `Age16To17`, `Adult`) and the UTC `asked_at` timestamp as strict versioned JSON text (`AgeRecordVersion = 1`) in `core.Storage` (or any `AgeStorage` adapter) under `Key` (`DefaultAgeGateKey` = `"age_gate"`). `SetBirthDate` and `AgeBandForBirthDate` derive the band and discard the date of birth immediately. Unanswered, unreadable, unknown-field or unsupported-version records fail closed into `ChildMode() == true` without overwriting storage.
- **Regional digital-consent ages and forced child mode**: configure `AgeGateOptions.Region` (ISO 3166-1 alpha-2, using `DefaultRegionConsentAges()`: 13 for US COPPA/UK, 13–16 across GDPR Article 8 member states, overridable via `RegionConsentAges`), `ConsentAge`, or `ForceChildMode: true` for kids-category apps. Because only the band is stored, any band whose lower bound is below the regional consent age (such as `13to15` in a region with digital-consent age 14, 15 or 16) fails closed as child mode.
- **Platform age signal hook**: pass `AgeGateOptions.PlatformSignal` (or call `ApplyPlatformSignal` / `SyncPlatformSignal`) to consume Apple's Declared Age Range or Google Play's Age Signals once NSGo exposes them; ranges crossing a band boundary fail closed to the lower bound's band, and unavailable signals fall back to showing `gameui.AgeGateScreen`.
- **Automatic `ChildMode` gating across liveops**:
  - `Consent` (`ConsentOptions.AgeGate`): refuses `AnalyticsPurpose`, `PersonalizationPurpose` and `MarketingPurpose` across all regimes (including `OptOut` and previously granted records), returning `ErrChildModeRestricted` on grant attempts and notifying listeners so `Analytics` purges buffered events immediately.
  - `BatchProvider` (`BatchOptions.AgeGate` / `SetAgeGate`): sends nothing in child mode (`Send` returns `ErrChildModeRestricted`, `Flush` and background uploads are no-ops, no install ID is created, and entering child mode purges queued events and state).
  - `CrashReporter` (`CrashOptions.AgeGate` or via `ConsentOptions.AgeGate`) and `CrashUploader` (`CrashUploader.AgeGate`): never invoke `CaptureState` and drop `CrashReport.State` snapshots while child mode is on.
  - `Account` (`AccountOptions.AgeGate`): restricts accounts to email-free guests (`CreateGuest` and `AutoGuest` `Token` succeed with empty email; `Register`, `SignInEmail` and `LinkEmail` return `ErrChildModeRestricted`; `SignInWithApple` and `LinkWithApple` clear `Email` and `FullName` scopes).
- **Parental gate for purchases and external links**:
  - `gameui.NewAgeGateScreen` renders a neutral age-band (`AgeGateModeBands`) or empty date-of-birth (`AgeGateModeBirthDate`) prompt with no pre-filled values and no hint toward a preferred answer.
  - `gameui.NewParentalGate` renders an adult-only two-step multi-digit arithmetic instruction with a numeric keypad, rotating challenges on wrong answers and failing closed after `MaxAttempts` (default 3). Pass `parentalGate.Ask` as `PurchasesOptions.ParentalGate` and to `liveops.OpenURL(cx, url, ageGate, parentalGate.Ask, done)`: when `ChildMode` is on, `Purchases.Buy` and `Purchases.BuyOffer` refuse with `ErrParentalGateRequired` if no gate is set or `ErrParentalGateFailed` if the gate fails, and `liveops.OpenURL` refuses to open the URL until the gate passes.

```go
ageGate := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
	Storage: cx.Storage(),
	Region:  "US", // COPPA 13; use "DE" (16), "FR" (15), etc. for GDPR Article 8
	Now:     cx.Now,
})
parental := gameui.NewParentalGate(gameui.ParentalGateConfig{
	Catalog: catalog,
	Locale:  activeLocale,
})
ageScreen := gameui.NewAgeGateScreen(gameui.AgeGateScreenConfig{
	Gate:    ageGate,
	Catalog: catalog,
	Locale:  activeLocale,
})

consent := liveops.NewConsentWithOptions(liveops.ConsentOptions{
	Storage: cx.Storage(),
	Policy:  "2026-11",
	Regime:  liveops.OptIn,
	AgeGate: ageGate,
	Now:     cx.Now,
})
shop := liveops.NewPurchases(cx, liveops.PurchasesOptions{
	Ledger:       &progress.Purchases,
	AgeGate:      ageGate,
	ParentalGate: parental.Ask,
	Credit:       creditCoins,
	Save:         saveProgress,
})

// External links in child mode require passing the parental gate first:
liveops.OpenURL(cx, "https://example.com/privacy", ageGate, parental.Ask, nil)
```

## Cloud saves

`CloudSync` defines the provider-agnostic slot interface (`Load`, `Save`, `Delete`, `List`, with sentinel errors `ErrSlotNotFound`, `ErrCloudUnavailable`, `ErrCloudConflict`, `ErrSlotTooLarge` and `ErrTooManySlots`). `ConditionalCloudSync` adds `SaveIf` and `DeleteIf`, which write only while the slot still holds the payload the caller read, identified by `PayloadHash`.

Three built-in adapters implement `CloudSync` behind the same interface:

| Adapter | Services / targets | Notes |
| --- | --- | --- |
| `PlatformCloud` | **iCloud** (macOS, iOS, iPadOS, tvOS), **Google Play Games Saved Games** (Android), isolated in-memory store (`nsgotest`) | Built on `github.com/nsgo-dev/nsgo/cloud`. Returns `ErrCloudUnavailable` on Windows, Linux, the web or when signed out / missing entitlements, and never silently drops writes. |
| `DirCloud` | **Steam Auto-Cloud** and other directory-synced desktop stores (Windows, Linux, macOS) | `ConditionalCloudSync` keeping each slot as an atomically written `<slot>.json` file in a synced directory (such as `filepath.Join(cx.DataDir(), "cloud")`). |
| `CloudClient` | Self-hosted [cloudsave](cloudsave.md) service ([#557](https://github.com/nsgo-dev/nsgo-game/issues/557)) (every target, including the web) | `ConditionalCloudSync` over HTTPS signed in through the [account service](accounts.md), with size limits and version history (`Versions`, `LoadVersion`, `Restore`, `Purge`). |

Games can also implement `CloudSync` over their own backend or an in-memory test double.

### Platform cloud saves: iCloud, Play Games and Steam Cloud ([#196](https://github.com/nsgo-dev/nsgo-game/issues/196))

`PlatformCloud` stores each save slot as `<Prefix><slot>.json` (default `DefaultCloudPrefix` = `"save."`, e.g. `save.main.json`) using NSGo's `cloud` file/snapshot API. The flat dot-separated name avoids path separators so both Apple iCloud ubiquity containers and Google Play Games `SnapshotsClient` accept it, while keeping save slots separate from other files in the container.

```go
pc, err := liveops.NewPlatformCloud(cx, liveops.PlatformCloudOptions{})
if err != nil {
	return err
}
syncer, err := liveops.NewCloudSyncer(liveops.CloudSyncOptions{
	Local:  save.StorageBackend(cx.Storage(), "mygame"),
	Cloud:  pc,
	State:  cx.Storage(),
	Device: deviceID,
	Policy: liveops.PolicyKeepBoth,
})
if err != nil {
	return err
}

// Re-sync when another device updates a save slot:
pc.WatchChanges(func(ev liveops.CloudChange) {
	syncer.SyncAsync(cx, ctx, func(res liveops.SyncResult, err error) { /* update UI */ })
})

// Resolve native iCloud / Play Games file conflicts when the platform reports one:
pc.OnConflict(func(c liveops.PlatformConflict) {
	chosen := c.Remote
	if c.LocalTime.After(c.RemoteTime) {
		chosen = c.Local
	}
	_ = c.Resolve(chosen)
})
```

- `CloudProviderFor(env)` and `pc.Provider()` report the target's built-in service (`CloudProviderICloud`, `CloudProviderPlayGames`, `CloudProviderNone`; `CloudProviderSteam` identifies Steam Auto-Cloud), returning `CloudProviderNone` when `env` is nil or `env.Simulated()` is true (such as inside a mini program on iOS/Android or a web build run with `--nsgo-os`). `pc.Available()` reads `cx.Env().CanUseCloudStorage()` reactively (and is false when `Simulated()` is true) so views update when iCloud or Play Games availability changes.
- On real Apple and Android targets, NSGo's `cloud` delivers operation callbacks on `cx`'s engine goroutine via `cx.Post`, so run `PlatformCloud` syncs through `CloudSyncer.SyncAsync` (or call `PlatformCloud` off the engine goroutine) rather than blocking the engine goroutine with synchronous `Sync`. `SyncAsync`, `SyncSlotAsync` and `ResolveAsync` run cloud I/O on a worker goroutine while marshaling `Local`, `State`, `Summarize`, `Now` and `Ask` onto `cx`'s engine goroutine, serialize concurrent calls, and refuse to overwrite a local save made while a cloud read was in flight (`ErrConflictChanged`).
- On macOS and iOS, declare iCloud entitlements in `nsgo.yaml` under `cloud:` (`kv_store` / `containers: [iCloud.com.example.myapp]`); Mac App Store builds require a provisioning profile carrying those entitlements, otherwise iCloud returns `ErrCloudUnavailable`.
- If iCloud (`NSFileVersion`) or Google Play Games (`SnapshotsClient`) holds an unresolved native conflict for a slot, `PlatformCloud.Load` fails with an error wrapping `ErrCloudConflict`, `cloud.ErrConflict` and `*cloud.ConflictError`; `CloudSyncer` skips that slot while syncing other slots until `PlatformConflict.Resolve` (or a write) clears it.
- On **Steam** (Windows, Linux, macOS), configure Steam Auto-Cloud to sync a directory under `cx.DataDir()`. Games that do not need `CloudSyncer`'s conflict envelopes can point Steam Auto-Cloud directly at `save.FileBackend(cx.DataDir())` (`*.json`); games that want the same `CloudSync` + `CloudSyncer` conflict-resolution flow across every platform pass `liveops.NewDirCloud(filepath.Join(cx.DataDir(), "cloud"))` as `Cloud`. `DirCloud` implements `ConditionalCloudSync` with atomic temp-file writes, directory sync and case-folding collision checks. See [Steam Cloud](steam.md#steam-cloud) for the exact Steamworks Auto-Cloud roots and Root Overrides on Windows, macOS and Linux / SteamOS.
- Under `nsgotest`, start apps with `nsgotest.CloudAvailable(true)` and drive cross-device updates, native conflicts and offline fallback with `app.SimulateCloudChange`, `app.SimulateCloudConflict` and `app.SetCloudAvailable`; `liveops/cloud_platform_test.go` and `liveops/cloud_dir_test.go` cover each.

### Resolving conflicts ([#539](https://github.com/nsgo-dev/nsgo-game/issues/539))

`CloudSyncer` reconciles a device's `save.Backend` with a `CloudSync` and never silently loses progress when the same slot changed on two devices.

```go
syncer, err := liveops.NewCloudSyncer(liveops.CloudSyncOptions{
	Local:  save.StorageBackend(cx.Storage(), "mygame"),
	Cloud:  myCloud,
	State:  cx.Storage(),
	Device: deviceID, // 1-64 ASCII letters, digits, '-' or '_'
	Policy: liveops.PolicyAsk,
	Ask: func(ctx context.Context, c liveops.Conflict) (liveops.Choice, error) {
		pending = append(pending, c) // shown by the game's conflict dialog
		return liveops.ChoiceDefer, nil
	},
	Summarize: func(slot string, data []byte) string { return describeSave(data) }, // "Level 12, 3h 40m"
})
if err != nil {
	return err
}
store := save.NewStore(syncer.Backend()) // stamps each local write with its time

res, err := syncer.Sync(ctx)
for _, r := range res.Conflicts() {
	log.Printf("%s: %s", r.Slot, r.Outcome)
}

// Later, when the player picks a copy in the dialog:
r, err := syncer.Resolve(ctx, c, liveops.ChoiceLocal) // or ChoiceCloud, ChoiceBoth
if errors.Is(err, liveops.ErrConflictChanged) {
	// A save or sync changed the slot while the dialog was open: sync again and ask about the new conflict.
}
```

How a conflict is detected:

- For each slot the syncer remembers the base: the content hash (`sha256:…`) and cloud revision both sides held after the last sync, kept as JSON text in `State` under `StateKey` (`DefaultSyncStateKey` when empty).
- `Sync` visits every slot known locally, in the cloud or in the sync state, in name order. When only one side differs from the base, that side is copied to the other (`OutcomeUploaded`, `OutcomeDownloaded`, `OutcomeDeletedCloud`, `OutcomeDeletedLocal`). When both differ from the base and from each other, the slot is a conflict. A device that has never synced a slot and holds a different copy from the cloud is a conflict too, never an overwrite.
- Before every cloud write the syncer reads the cloud copy again; if another device uploaded in between, the slot fails with `ErrCloudChanged`, nothing is written, and the next sync sees the new copy. When `Cloud` implements `ConditionalCloudSync`, as `CloudClient` and `DirCloud` do, the write itself is conditional on that copy, so an upload landing after the re-read fails the same way instead of being overwritten.
- A slot that fails (a corrupt payload, an unsafe slot name, `Ask` returning an error) is skipped and its error joined into the result while the others still sync; `ErrCloudUnavailable` or a done context stops the sync.

Each `Conflict` carries a `SaveVersion` for both sides: whether it exists (a side may have deleted the slot), its revision, hash, modified time, writing device, save `EnvelopeVersion`, the game's `Summarize` text and the raw data. Set `CloudSyncOptions.SaveVersion` to the `save.Store.Version` this build writes so a cloud copy from a newer game version is never written locally (`OutcomeNeedsUpdate`, with `SlotResult.LocalVersion`, `SlotResult.CloudVersion` and `SyncResult.NeedsUpdate()`) and never overwritten by an older build. The policies:

| Policy | Behaviour |
| --- | --- |
| `PolicyNewest` (default) | Keeps the copy with the later modified time and overwrites the other (`OutcomeKeptLocal` or `OutcomeKeptCloud`). When either time is unknown, such as a local copy written without `Backend()` (a recorded time counts only for the exact copy it was recorded with), or both are equal, it keeps both. When one side deleted the slot and the other changed it, it keeps the changed copy. When both copies carry save envelopes of different versions, it never resolves in favour of the older envelope version and falls back to keeping both. |
| `PolicyKeepBoth` | Keeps the cloud copy in the slot and moves the local copy to `<slot>.conflict-<device>` (then `-2`, `-3`…) on both sides (`OutcomeKeptBoth`, `SlotResult.Fork`). When the cloud copy exceeds `SaveVersion`, the local copy is forked to both sides while both the local and cloud slots stay untouched (`OutcomeNeedsUpdate`). When that name would exceed the 200-byte slot limit, the slot part is shortened and followed by `~` and 8 hex digits of its SHA-256. The fork and its sync state are written locally before anything is overwritten, so if the upload fails the next sync uploads the same fork rather than creating another. A deletion against a change keeps the change. |
| `PolicyAsk` | Calls `Ask` with the conflict (including both copies' `EnvelopeVersion`) and applies its `Choice`: `ChoiceLocal`, `ChoiceCloud`, `ChoiceBoth` (as `PolicyKeepBoth`) or `ChoiceDefer`, which writes nothing and asks again on the next sync. An error from `Ask` leaves both copies untouched. Resolving in favour of an older envelope version falls back to keeping both, and applying a cloud copy newer than `SaveVersion` reports `OutcomeNeedsUpdate` without overwriting the local slot. |

`Ask` runs inside the sync, on the app's thread, so it must not wait for the player. To ask through a dialog, keep the `Conflict`, return `ChoiceDefer`, show both summaries, and apply the answer with `Resolve(ctx, conflict, choice)`, as in the example above. `Resolve` reads both sides again and applies the choice only while they still hold the copies the player saw (the same existence, hash and cloud revision); otherwise it writes nothing and returns `ErrConflictChanged`. It works under every policy.

Whenever a resolution replaces a copy, `SlotResult.Discarded` returns it so the game can show or archive it. When the replaced local copy is a valid save envelope and the cloud copy exists, the local backend also keeps it as its backup (`ReadBackup`); when the cloud copy is a deletion, or the local copy is not a save envelope, `Discarded` is the only copy left.

Cloud payloads are JSON text with a fixed key order: `format` (`CloudSaveFormat`), `version` (`CloudSaveVersion`), `revision`, `hash`, `modified` (RFC 3339, UTC), `device` and `data`, a string holding the save as written (or `data_base64` for data that is not UTF-8). `DecodeCloudSave` refuses unknown fields, newer versions, trailing data and a hash that does not match the data with `ErrCorruptCloudSave`; decoding a payload `EncodeCloudSave` wrote and encoding it again gives back the same bytes. A cloud payload without the format marker, written by a game that used `CloudSync` directly, is read as revision 0 and upgraded on the next upload. Cloud slot names are checked with `save.ValidateSlot` before they reach the local backend.

`Backend()` exposes the local backend through `Unwrap`, so a settings store built on it (`save.NewDefaultSettingsStore(syncer.Backend())`) keeps settings under the local backend's own settings key, and settings are never synced as a slot.

A `CloudSyncer` is not safe for concurrent synchronous use; call `Sync`, `SyncSlot` and `Resolve` where the app's code runs, as `core.Storage` requires, or use `SyncAsync`, `SyncSlotAsync` and `ResolveAsync` to run cloud I/O off the engine goroutine while marshaling local storage and `Ask` back onto `cx` (required with `PlatformCloud` on Apple and Android devices, and recommended with `CloudClient`). With a plain `CloudSync`, which has no conditional write, an upload by another device that lands between the syncer's re-read and its own write can still be overwritten; the window is a single `Load` and `Save` apart. A `ConditionalCloudSync` closes it.

## In-app purchases

`Purchases` sells a game's products over NSGo's purchase services (`cx.Purchase`, `cx.OnPurchaseUpdate`, `cx.CurrentEntitlements`, `cx.SyncPurchases`). It sells where `cx.Env().CanPurchase()` is true, which in NSGo v0.3.0 is the App Store on macOS, iOS and tvOS in a build whose `nsgo.yaml` sets `apple.purchases: true`; elsewhere `Buy` fails with `core.PurchasesUnavailable` and `Available` reports false.

- A consumable is credited exactly once. Keep a `Ledger` inside the save, beside the state `Credit` changes: `Purchases` calls `Credit`, records the transaction ID in the ledger, calls `Save` and only then finishes the transaction. A kill before the save loses both the credit and its record, and the store hands the transaction to the app again at the next launch; a kill after the save finds the ID in the ledger and only finishes it. A failed `Save` leaves the transaction unfinished.
- Non-consumables and subscriptions are owned, not credited: `Owned(product)` reads the store's entitlements, which `NewPurchases` loads at start and `Refresh` reloads, and checks a subscription's expiration date against `cx.WallTime()`. Read in a reactive computation, `Owned` and `Pending` update the view on purchases, refunds and restores; a subscription that expires while the app runs is noticed at the next read or `Refresh`, so call `Refresh` as the app returns to the foreground. An older transaction for a product, such as an expired renewal handed back unfinished at launch, never replaces a later one.
- `Restore` runs the store's sync (call it only from a Restore Purchases button, as it may ask the user to sign in) and reloads the entitlements, which brings unlocks back after a reinstall that wiped the save.
- `Buy` answers `Bought`, `BuyPending` (Ask to Buy and other approvals; `Pending(product)` stays true until the approved transaction arrives through the store's updates, which deliver it as `Buy` would have; a declined request produces no transaction, so `Pending` stays true until a later purchase of the product arrives or the app restarts), `BuyCancelled`, or `BuyFailed` with the error.
- A refund or revocation removes an unlock, and runs `Revoke` once for a credited consumable when the game sets it. The ledger keeps the newest `LedgerLimit` (1024) IDs, so a refund of a consumable credited before that many newer ones is finished without `Revoke`.
- `Verify` hands each transaction, whose `Signed` is the store's JWS, to the game's server before delivery and may answer from any goroutine; a refused transaction is neither delivered nor finished. Without `Verify`, only transactions the device verified are delivered.
- `OnError` hears failures no `Buy` or `Restore` answers, such as an unfinished transaction at launch whose save failed.

```go
type Progress struct {
	Coins     int            `json:"coins"`
	Purchases liveops.Ledger `json:"purchases"`
}

saves := save.NewStorageStore(cx.Storage(), "game")
var p Progress
_ = saves.Load("main", &p)

shop := liveops.NewPurchases(cx, liveops.PurchasesOptions{
	Ledger:       &p.Purchases,
	AccountToken: accounts.AppAccountToken(accountID),
	Credit:       func(t core.Transaction) { p.Coins += 100 * t.Quantity },
	Revoke:       func(t core.Transaction) { p.Coins -= 100 * t.Quantity },
	Save:         func() error { return saves.Save("main", &p) },
	Verify:       func(t core.Transaction, done func(error)) { go done(verifyTransactionOnServer(t.Signed)) },
})

shop.Buy("com.example.coins.100", 1, func(r liveops.BuyResult, err error) { /* bought, pending, cancelled or failed */ })
showNoAds := !shop.Owned("com.example.noads")
```

Tests drive purchases through `nsgotest`: start the app with `nsgotest.Environment(core.Environment{Purchases: true})`, set `app.Products`, and use `app.PurchaseAnswer` for a cancel or Ask to Buy, `app.UpdatePurchase` for an approval or a refund, `nsgotest.UnfinishedTransactions` together with `nsgotest.Storage` for a run killed before it finished a transaction, and `app.Entitlements` with `Restore` for a reinstall. `liveops/purchases_test.go` covers each.

To check a restore by hand under StoreKit Testing, add a StoreKit configuration file with a non-consumable to the iOS app's Xcode scheme, build with `apple.purchases: true`, buy the product in the simulator, delete and reinstall the app, then press the game's Restore Purchases button: `Owned` reports the product again. Android has no store in NSGo v0.3.0 (Google Play Billing waits on [nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369)).

### App Store server verification, notifications and promotional offers

`github.com/nsgo-dev/nsgo-game/pkg/online/storeverify` is the NSGo-free server side of App Store purchases:

- **Account tokens**: set `PurchasesOptions.AccountToken` to `accounts.AppAccountToken(accountID)` so every App Store transaction and Server Notification V2 carries the player's account as StoreKit's UUID `appAccountToken`. It is derived from the 32-hex account ID with SHA-256, is identical across devices without exposing the account ID, and returns `""` for invalid IDs.
- **Pre-purchase compliance checks**: set `PurchasesOptions.PreCheck` (synchronous) or `PurchasesOptions.PreCheckAsync` (asynchronous, e.g. querying the server's `POST /v1/me/spend/check` endpoint) to refuse purchases that violate minor spending caps before the platform store sheet opens; `Buy` and `BuyOffer` answer `BuyFailed` with the returned error without invoking the store.
- **Transaction verification (`AppStore.VerifyTransaction`)**: verifies a StoreKit 2 JWS (`Transaction.Signed`) offline in pure Go. It requires `alg: "ES256"`, validates the 3-certificate `x5c` chain against the embedded **Apple Root CA - G3** (overridable via `AppStore.Roots` for tests), enforces Apple's leaf (`1.2.840.113635.100.6.11.1`) and WWDR intermediate (`1.2.840.113635.100.6.2.1`) OIDs, ignores any root embedded in `x5c[2]` as a trust anchor, verifies the raw 64-byte ES256 signature, and checks `BundleID`, `AppAppleID` (when present) and `Environments` (defaulting to `EnvProduction` only so Sandbox and Xcode tokens are rejected unless explicitly allowed). Never include `EnvXcode` in production: Xcode StoreKit Testing tokens carry no Apple-signed `x5c` chain.
- **Server Notifications V2 (`AppStore.VerifyNotification` and `AppStore.NotificationHandler`)**: verifies the outer `signedPayload` JWS, checks `BundleID`, `Environment` and (for Production) `AppAppleID`, and independently verifies nested `signedTransactionInfo` and `signedRenewalInfo` JWS payloads. `NotificationHandler` decodes `POST {"signedPayload":"..."}` and answers Apple's retry contract: `200 OK` when the callback returns `nil` (Apple stops retrying), `500 Internal Server Error` when the callback returns an error (Apple retries Production notifications at 1, 12, 24, 48 and 72 hours), `400 Bad Request` on malformed or unverified payloads, and `405 Method Not Allowed` on non-POST requests. Make callbacks idempotent on `Notification.NotificationUUID`.
- **Promotional offers (`AppStore.SignPromotionalOffer` and `Purchases.BuyOffer`)**: `ParseOfferKey` loads an App Store Connect In-App Purchase `.p8` P-256 key, and `SignPromotionalOffer(key, productID, offerID, appAccountToken)` signs Apple's `U+2063`-delimited payload with ES256 (ASN.1 DER) and a fresh lowercase UUID v4 nonce. The returned `storeverify.PromotionalOffer` marshals to JSON matching `core.PromotionalOffer`, which the client passes to `Purchases.BuyOffer(product, offer, done)`.

```go
verifier := &storeverify.AppStore{
	BundleID:     "com.example.game",
	AppAppleID:   6449012345,
	Environments: []storeverify.Environment{storeverify.EnvProduction},
}

// 1. Verify a transaction JWS sent by the client's PurchasesOptions.Verify hook:
tx, err := verifier.VerifyTransaction(signedJWS)
if err != nil {
	return err
}
_ = tx.ProductID

// 2. Serve Apple App Store Server Notifications V2 (refunds, renewals, expirations):
mux.Handle("/webhooks/appstore", verifier.NotificationHandler(func(ctx context.Context, n storeverify.Notification) error {
	switch n.NotificationType {
	case storeverify.NotificationRefund:
		// Revoke n.Transaction.TransactionID for n.Transaction.AppAccountToken.
	case storeverify.NotificationDidRenew:
		// Extend subscription until n.Transaction.ExpiresDate.
	case storeverify.NotificationExpired:
		// Mark subscription expired for n.Transaction.AppAccountToken.
	}
	return nil
}))

// 3. Sign a promotional offer on the server for Purchases.BuyOffer on the client:
key, err := storeverify.ParseOfferKey(iapKeyID, iapKeyPEM)
if err != nil {
	return err
}
offer, err := verifier.SignPromotionalOffer(key, "com.example.pass.monthly", "winback_50", accounts.AppAccountToken(accountID))
if err != nil {
	return err
}
_ = offer
```

### Server wallet purchases

When a game runs the self-hosted [economy](economy.md) service (`pkg/online/economy` / `apps/economyd`), pass an `EconomyClient` in `PurchasesOptions.Economy` so consumables are verified on the server and credited directly into the player's server-owned wallet instead of the client save:

```go
econ, err := liveops.NewEconomyClient(liveops.EconomyClientOptions{
	URL: "https://economy.example.com",
	Token: func(ctx context.Context) (string, error) {
		return fetchToken(ctx, "economy")
	},
})
if err != nil {
	return err
}

shop := liveops.NewPurchases(cx, liveops.PurchasesOptions{
	Economy:      econ,
	AccountToken: accounts.AppAccountToken(accountID),
	OnError:      func(tr core.Transaction, err error) { logError(tr.ID, err) },
})
_ = shop
```

With `PurchasesOptions.Economy` set, `Ledger`, `Credit`, `Revoke` and `Save` are not needed for consumables: `Purchases` submits each consumable's `Signed` JWS to `POST /v1/purchases/verify` (which calls `economy.Service.CreditPurchase` idempotently by transaction ID) and finishes the StoreKit transaction only after the server confirms the credit. Refunds and revocations arrive server-side through the App Store Server Notifications V2 webhook (`POST /v1/webhooks/appstore` -> `economy.Service.RevokePurchase`). Call `econ.Wallet(ctx)`, `econ.Exchange(ctx, exchangeID, key)` and `econ.History(ctx, limit, beforeSeq)` to display balances, run catalog exchanges and show the player's ledger. Games with a custom `PurchasesOptions.Verify` hook can also compose `econ.PurchaseVerifier()` or call `econ.VerifyPurchase(ctx, tr.Signed)` directly.

### WeChat mini game payments

WeChat mini games sell items through virtual payments (`wx.requestMidasPaymentGameItem`): the platform needs an order signed with the game's AppKey, which must never reach a client, and it delivers goods by calling the game's server, not the client. `github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay` is that server side, with no NSGo dependency:

- `SignOrder(appKey, sessionKey, Order)` returns the `signData` JSON with its `paySig` (HMAC-SHA256 with the AppKey over `requestMidasPaymentGameItem&` + `signData`) and the user-state `signature` (HMAC-SHA256 with the player's session key from the login exchange). The client passes all three to the platform unchanged. `GoodsPrice` is in fen; `OutTradeNo` is at most 32 letters, digits or `_-|*@` and does not start with `_`.
- `Handler.Handle(ctx, event, payload, payEventSig)` checks a `minigame_game_pay_goods_deliver_notify` push: the event, the `PayEventSig` (HMAC-SHA256 with the AppKey over event + `&` + `Payload`), and that the payload's `Env` is the handler's `Env`, so sandbox purchases never grant goods in production. It then calls `Deliver` once per `OutTradeNo`, recording the order in a `DeliveryStore`; the platform's retries, including ones that arrive while the first delivery is still running in the same process, return nil without delivering again, and a `Deliver` error is not recorded, so the next retry delivers. Answer `{"ErrCode":0,"ErrMsg":"Success"}` when `Handle` returns nil and a non-zero `ErrCode` otherwise.
- `Client.QueryOrder(ctx, QueryOrderRequest)` calls `POST /wxa/game/queryorderinfo` (`pay_v2.queryOrder`), signing `pay_sig` with `AppKey` over `"/wxa/game/queryorderinfo&"` + request body and `signature` with the player's `SessionKey` over the request body, to reconcile an order's payment and delivery state (`OrderInfo.Paid()`, `OrderInfo.Delivered()`) when a push is delayed or missed. Non-zero platform error codes return `*wechatpay.APIError`, and errors never include `AppKey`, `SessionKey` or `access_token`.

Before calling `Deliver`, `Handle` refuses with `ErrInvalid` a payload without an `OpenId`, with an `OutTradeNo` outside the grammar above, without a `GoodsInfo.ProductId`, with a `GoodsInfo.Quantity` below 1 or with a negative price, so a malformed push never grants goods; `Delivery.Validate` runs the same check. The payload is data on the wire and keeps accepting fields the platform adds; [`delivery.v1.json`](../../../pkg/online/storeverify/wechatpay/schema/delivery.v1.json) is the JSON Schema of the fields the handler reads.

`Endpoint` is the `http.Handler` for the push URL set in the message push settings (消息推送) with the JSON data format. Set `Token`, and in safe mode (安全模式) also `EncodingAESKey` and `AppID`; leaving `EncodingAESKey` empty serves plaintext mode.

- A GET is the platform's URL verification: `Endpoint` answers `echostr` when `signature` is the SHA-1 of the sorted token, `timestamp` and `nonce`, and 403 otherwise.
- A plaintext POST must carry that `signature`. A safe-mode POST must carry `encrypt_type=aes` and a `msg_signature` over the token, `timestamp`, `nonce` and the body's `Encrypt`; its message is AES-256-CBC with the decoded `EncodingAESKey`, and the AppID after the message must be `AppID`. A push that fails any of these checks is answered 403 and never reaches `Handler`, and a safe-mode endpoint refuses plaintext pushes.
- A goods delivery goes to `Handler.Handle` and is answered `{"ErrCode":0,"ErrMsg":"Success"}`, or `{"ErrCode":99999,...}` when `Handle` refuses or fails it, so the platform retries; in safe mode the answer is encrypted and signed as the platform requires. Any other push on the same URL goes to `Other` with its decrypted JSON and is answered `success`.
- `OnError` receives every refused or failed push for logging.

```go
http.Handle("/wechat/push", &wechatpay.Endpoint{
	Token:          cfg.PushToken,
	EncodingAESKey: cfg.PushAESKey,
	AppID:          cfg.AppID,
	Handler: &wechatpay.Handler{
		AppKey: cfg.PayAppKey,
		Env:    wechatpay.EnvProduction,
		Store:  store,
		Deliver: func(ctx context.Context, d wechatpay.Delivery) error {
			accountID, err := resolveAccount(ctx, d.OpenID)
			if err != nil {
				return err
			}
			_, err = econSvc.CreditWeChatDelivery(ctx, accountID, d)
			return err
		},
	},
	OnError: func(err error) { log.Print(err) },
})
```

`economy.Service.CreditWeChatDelivery` validates the delivery and credits the configured product contents into the player's server-owned economy wallet atomically using `OutTradeNo` as the transaction idempotency key: replaying the same `OutTradeNo` for the same account returns the first `PurchaseResult` without granting again, and another account claiming the same `OutTradeNo` receives `economy.ErrPurchaseClaimed`.

`MemoryStore` forgets deliveries on restart, so a retry that arrives after a restart delivers again. A server keeps them in a database with `wechatpay/sqlitestore` (`sqlitestore.Open(ctx, path)`, for one server process) or `wechatpay/pgstore` (`pgstore.Open(ctx, dsn)`, for several processes sharing one Postgres database); both return a `wechatpay/sqlstore.Store`, whose `wechatpay_deliveries` table keeps each order's raw `Payload` and delivery time. The Postgres store is also a `DeliveryLocker`: `Handle` holds a transaction-level advisory lock on the order while it checks, delivers and records it, so a retry another process receives waits and then finds the order delivered. With a store that is not a `DeliveryLocker`, several processes must make `Deliver` itself idempotent on `OutTradeNo`, for example by crediting through `economy.Service.CreditWeChatDelivery` or granting in the database transaction that records the order. A store of a game's own checks itself with `wechatpay/storetest`: `Run` for the `DeliveryStore` contract and `RunShared` for a store several processes share.

An order is recorded after `Deliver` returns, so a crash or a failed write between the two lets the next retry deliver again; a game whose grants must never repeat keeps `Deliver` idempotent on `OutTradeNo` with any store.

On the client, set `PurchasesOptions.MiniGame` to drive WeChat mini game virtual payments through `Purchases`:

- `Available()` reactively tracks `cx.Env().HasMiniProgramAPI(core.MiniProgramPayment)` (or returns `true` when a custom `MiniGamePurchasesOptions.RequestPayment` is configured).
- `Buy(product, quantity, done)` enforces `AgeGate`/`ParentalGate` and `PreCheck`/`PreCheckAsync`, requests a server-signed `MiniGameOrder` through `CreateOrder` (building WeChat's `miniprogram.Payment` with `NewWeChatGameItemPayment(signData, paySig, signature)`), and calls NSGo's `miniprogram.RequestPayment`.
- The client payment callback is never treated as proof of delivery: after payment succeeds, `Pending(product)` turns `true` while `Purchases` waits for server delivery confirmation via `CheckDelivery` polling (every `PollInterval`, default 1 s) and/or a realtime push (`pkg/online/realtime`) calling `Purchases.ConfirmMiniGameDelivery(outTradeNo)`. `Buy` answers `Bought` only once the server confirms delivery (even if a push arrives before a slow or lost client callback returns). If `ConfirmTimeout` (default 15 s; negative values answer immediately) elapses first, `Buy` answers `BuyPending` while `Pending(product)` remains `true` until `ConfirmMiniGameDelivery` or `Refresh` confirms delivery and invokes `OnDelivered`.
- Platform minor-protection refusals (`MiniGameMinorLimitCode`, WeChat errCode `-15009`) are mapped so `errors.Is` matches both `antiaddiction.ErrSpendCapExceeded` and `accounts.ErrSpendCapExceeded` while preserving `core.PurchaseFailed` and `*miniprogram.HostError`, letting the game show one spending-limit message for both server `PreCheck` caps and platform refusals.

```go
shop := liveops.NewPurchases(cx, liveops.PurchasesOptions{
	PreCheck: checkMinorSpendCap,
	MiniGame: &liveops.MiniGamePurchasesOptions{
		CreateOrder: func(product string, qty int, done func(liveops.MiniGameOrder, error)) {
			go func() {
				ord, err := createServerOrder(product, qty)
				if err != nil {
					done(liveops.MiniGameOrder{}, err)
					return
				}
				done(liveops.MiniGameOrder{
					OutTradeNo: ord.OutTradeNo,
					Payment:    liveops.NewWeChatGameItemPayment(ord.SignData, ord.PaySig, ord.Signature),
				}, nil)
			}()
		},
		CheckDelivery: pollServerOrderDelivered,
		OnDelivered: func(product, outTradeNo string) {
			refreshPlayerWallet()
		},
	},
})
_ = shop
```

## Local reminders

`Reminders` schedules, cancels and reschedules local re-engagement notifications over NSGo's `core.Scope.ShowNotification`. It works natively (including after the app closes) on macOS, iOS, watchOS, Android and Windows, and while the app or page runs on Linux and the web — anywhere `cx.Env().CanScheduleNotifications()` is true.

- **Versioned YAML definitions**: declare reminders in a `reminders.yaml` file (schema `https://nsgo.games/schemas/reminders.v1.json`) loaded with `ParseReminders` or `LoadRemindersFS` and written deterministically with `EncodeReminders`. Each `ReminderDef` carries a unique `id`, localization keys `title` and optional `body`, either a positive `delay` or a 24-hour local wall-clock `at` (optionally paired with `weekday` for weekly schedules), optional `repeat` (`daily` or `weekly`), optional `onOpen` (`cancel`, `reschedule`, or `keep`; defaults to `cancel`), and optional `silent`. Unknown keys, duplicate keys, anchors/aliases and unsupported versions are refused.
- **Permission timing**: `NewReminders` never queries or prompts for notification permission at launch. Permission is requested only when the game first calls `Schedule` / `ScheduleWith` (while reminders are enabled and supported) or an explicit `RequestPermission`. Concurrent calls coalesce into one prompt, and `Permission()` exposes the last observed `core.NotificationPermission` reactively.
- **Player setting & quiet hours**: `Enabled()` / `SetEnabled(bool)` persists the player's toggle in `core.Storage`; turning reminders off immediately cancels every active reminder and stops future `Schedule` calls from prompting. `QuietHours` defines a daily local-time window `[Start, End)` (including overnight ranges such as `"22:00"` to `"08:00"`); any reminder landing inside quiet hours is deferred to `End`. `SetQuietHours` persists player overrides (`nil` saves `"off"` so config defaults do not return on restart) and defers any already-scheduled reminder that now falls inside the new window without prompting.
- **Foreground reconciliation**: `Reminders` observes `cx.Env().Lifecycle()` and reconciles active reminders on launch and whenever the app returns to the front — cancelling `onOpen: cancel`, rescheduling `onOpen: reschedule` from the current `WallTime()` without prompting, and leaving `onOpen: keep` untouched.
- **Platform capability & presses**: `CanScheduleNotifications()` reactively forwards `cx.Env().CanScheduleNotifications()` so a game can hide its reminders toggle where scheduled notifications do nothing (such as tvOS). `RemindersOptions.OnPress` receives a `ReminderPress{ID}` when the player taps a delivered reminder notification, using a dedicated ID prefix (`DefaultReminderPrefix`) so `CancelAll` and press routing never interfere with the app's other notifications.

```go
cfg, err := liveops.LoadRemindersFS(assetsFS, "reminders.yaml")
if err != nil {
	return err
}
reminders, err := liveops.NewReminders(cx, liveops.RemindersOptions{
	Config:   cfg,
	Localize: func(key string) string { return loc.T(key) },
	OnPress: func(ev liveops.ReminderPress) {
		openReminderDestination(ev.ID)
	},
})
if err != nil {
	return err
}

// Hide the toggle on platforms that cannot schedule notifications:
showReminderToggle := reminders.CanScheduleNotifications()

// Ask permission and schedule only at a natural moment (never at launch):
_ = reminders.Schedule("daily_reward", func(scheduled bool) { /* update UI */ })
```

Tests drive reminders headlessly through `nsgotest`: start the app with `nsgotest.Environment(core.Environment{ScheduledNotifications: true})` and `nsgotest.WallTime(...)`, advance the clock with `app.FastForward(...)`, test background/foreground transitions with `app.SetEnvironment(...)`, simulate notification taps with `app.PressNotification(...)`, and check persistence across restarts with `nsgotest.Storage(...)`. `liveops/reminders_test.go` covers each path.

### Remote push (pending upstream)

Remote push notifications (`liveops.Push`) are currently unavailable everywhere and are intentionally not shipped yet. The game-layer wrapper — registering device tokens with a game server, routing push payloads to live-event handlers and delivering remote notification presses alongside `ReminderPress` — waits on NSGo implementing remote push ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59)) and resolving its open API design decisions ([nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)).

## Review prompts

`ReviewPrompt` decides when to call NSGo's `core.Scope.RequestReview` so a game asks for a store rating only after positive moments, at most once per app version, and never at a frustrating time.

### Store guidelines

- **Apple App Store (StoreKit)**: shows the system rating prompt at most three times in any 365-day period per app, regardless of version updates. Never trigger `RequestReview` from a button or direct user tap, and never interrupt gameplay or active modals; ask at a natural pause after a completed task or positive milestone.
- **Google Play (In-App Review API)**: enforces its own opaque quota without reporting whether the dialog appeared. Wait until the player has used the game enough to give meaningful feedback, and never show a leading pre-prompt ("Are you enjoying the game?") before calling the store API.

### Policy and persistence

- **Thresholds and defaults**: `NewReviewPrompt(store, opts)` increments the session count on launch and gates `MaybeAsk(cx)` on `MinSessions` (`DefaultReviewMinSessions` = 3, never prompting in the first session), `MinDays` since first launch (`DefaultReviewMinDays` = 3), `MinPositiveMoments` in the current `AppVersion` (`DefaultReviewMinPositiveMoments` = 3), `Cooldown` between requests across versions (`DefaultReviewCooldown` = 122 days, keeping requests within Apple's 3-per-365-day cap), and once per `AppVersion`.
- **Moments and suppression**: call `Moment(MomentPositive)` after rewarding milestones (such as clearing a level or setting a record) and `Moment(MomentNegative)` after losses or errors. Any `MomentNegative` suppresses prompts for the rest of the current session; a new launch or `RecordSession()` starts a fresh session. Set `Suppress` to block prompts while a purchase sheet, ad flow or modal dialog is open.
- **Versioned JSON state and fail-closed safety**: state is stored as deterministic versioned JSON text (`ReviewPromptStateVersion` = 1) in `core.Storage` under `StorageKey` (`DefaultReviewPromptKey` when empty). Any unrecognised field, trailing token, invalid timestamp, negative counter or unknown/future schema version fails closed (`Eligible()` and `MaybeAsk(cx)` return `false` without overwriting stored data). When `AppVersion` changes, per-version `positiveMoments` resets to 0 while `firstLaunch`, `sessions`, and `lastPromptedAt` stay intact so cooldown still protects store quotas across hotfixes. `MaybeAsk` persists the prompt record before calling `cx.RequestReview()`, failing closed if storage cannot be written.
- **Platform no-op**: on targets where `cx.Env().CanRequestReview()` is false (Windows, Linux, the web), `MaybeAsk(cx)` is a no-op returning `false` without marking the version as prompted, so games call it unconditionally.

```go
review := liveops.NewReviewPrompt(cx.Storage(), liveops.ReviewPromptOptions{
	AppVersion: Project.AppVersion,
	Now:        cx.WallTime,
	Suppress:   func() bool { return purchaseOpen },
})

// After clearing a level, at a natural pause (for example when the result card appears):
review.Moment(liveops.MomentPositive)
review.MaybeAsk(cx)

// After a defeat or frustrating failure:
review.Moment(liveops.MomentNegative)
```

Tests drive review prompts headlessly through `nsgotest` with `nsgotest.Environment(core.Environment{OS: core.OSIOS, CanRequestReview: true})`, `nsgotest.WallTime(...)`, `app.FastForward(...)`, `nsgotest.Storage(...)`, and `app.ReviewRequests`; `liveops/review_test.go` covers every rule.

## Share cards and invites

`Invites` shares payload-carrying cards and invite links over a small `ShareHost` interface and reads incoming invite payloads back when another player opens or resumes the game from one.

### Payload format and HMAC verification

- **Canonical wire encoding**: payloads are encoded as sorted `key=value&…` query strings (`EncodeInvitePayload` / `DecodeInvitePayload`) using URL query escaping. Keys must be 1–64 bytes of ASCII `[A-Za-z0-9._-]`, values must be valid UTF-8 free of ASCII control characters, and payloads carry at most `MaxInvitePayloadKeys` (32) keys within the host's byte cap (`DefaultMaxInvitePayloadBytes` = 1024). Unknown keys that satisfy validation are kept.
- **Pre-share enforcement and safe rejection**: `Invites.Share` validates and encodes the card before calling `ShareHost.Share`; oversized (`ErrInvitePayloadTooLarge`) or malformed (`ErrInvalidInvitePayload`, `ErrInvalidCard`) cards are refused immediately without opening the platform share UI. Malformed, duplicate-key, oversized or tampered incoming payloads are rejected safely and reported to `InvitesOptions.OnError` without delivering an invite.
- **Optional HMAC-SHA256 signing**: when `HMACKey` is configured, `EncodeInvitePayload` computes a base64url raw HMAC-SHA256 tag over the canonical sorted unsigned query and appends it under `InviteSigKey` (`"sig"`). Because decoding canonicalizes parameter order and space escaping (`+` vs `%20`) before verifying with `hmac.Equal`, signatures survive URL re-encoding by chat apps and browsers. Set `RequireSignature: true` to reject unsigned invites.
- **Server-side verification and reward idempotency**: keep production reward-grant signing secrets on the game server when possible — mint signatures on the server with `SignInvitePayload` (passed to clients via `Card.Signature`), and have the recipient client send `Invite.RawQuery` to the server to verify with `VerifyInvitePayload`. Use `Invite.ID` (carried under `InviteIDKey` = `"id"`, set via `Card.InviteID`) as the server's idempotency key for invite reward grants ([#1643](https://github.com/nsgo-dev/nsgo-game/issues/1643)), and pass room or party parameters from `Invite.Payload` to your party/room join flow ([#1688](https://github.com/nsgo-dev/nsgo-game/issues/1688)).

### Launch, resume and menu cards

- **Cold launch (`Opened`)**: `Opened() (Invite, bool)` returns the invite that cold-started the game and consumes it so subsequent calls return `false`.
- **Warm resume (`Consume`, `Incoming`, `OnInvite`)**: invites that arrive while the game is already running (mobile/desktop deep links, web URL/hash edits, or mini-game `onShow`) are delivered at most once through `Consume() (Invite, bool)` (reactive inside `core.Effect`) and to `InvitesOptions.OnInvite` / `OnInvite(...)` listeners. `Incoming()` and `PendingCount()` reactively inspect the unconsumed queue.
- **Menu share card (`SetMenuCard`)**: registers a dynamic `func() Card` callback for platforms with a built-in share menu (such as WeChat mini games' Forward button); every returned card passes through the same size, validation and signing checks before reaching the host. Passing `nil` clears and disables the menu card.

### Platform hosts and 5:4 card snapshots

| Host | Targets | Mechanism |
| --- | --- | --- |
| `PlatformShareHost` (default when `InvitesOptions.Host` is nil) | Mobile (iOS, Android), desktop (macOS, Windows, Linux) | Builds a link from `BaseURL` (such as `mygame://invite`), shares text and attached image bytes through `core.Scope.Share`, and receives launch/resume links through `core.Scope.AppURL` and `core.Scope.OnOpenLinks`. |
| `PlatformShareHost` on `core.OSWeb` | Web | Auto-derives `BaseURL` from `cx.AppURL()` when omitted, supports query (`InviteEncodeQuery`) or fragment (`InviteEncodeFragment`) payloads, shares via `core.Scope.Share` (with optional `FallbackToClipboard` when `navigator.share` is unavailable), and reads launch/navigation payloads via `cx.AppURL()` and `cx.OnAppURLChange`. |
| `MiniGameShareHost` | WeChat and other mini games | Wraps a `MiniGameShareDriver` (`ShareAppMessage`, `ShowShareMenu` with `WithShareTicket`, `OnShareAppMessage`, `LaunchOptions`, `OnShow`), preserving `Invite.Scene` and `Invite.ShareTicket`. Passing a `nil` driver yields a safe unavailable host (`ErrShareUnavailable`) until NSGo ships native mini-game share-card APIs ([nsgo#2672](https://github.com/nsgo-dev/nsgo/issues/2672)). |

Use `CaptureCardSnapshot(cx, target, opts, done)` (or `CropCardSnapshot` / `EncodeCardSnapshotPNG` on any `image.Image`) to center-crop and scale the current game frame into a 5:4 PNG (`DefaultCardSnapshotWidth` = 500, `DefaultCardSnapshotHeight` = 400) returned as a `core.ImageSource` ready for `Card.Image`.

```go
invites, err := liveops.NewInvites(cx, liveops.InvitesOptions{
	Platform: liveops.PlatformShareHostOptions{
		BaseURL:             "mygame://invite",
		FallbackToClipboard: true,
	},
})
if err != nil {
	return err
}

// Cold-start invite (consumed once):
if inv, ok := invites.Opened(); ok {
	handleInvite(inv) // verify inv.RawQuery on server; use inv.ID as grant idempotency key
}

// Warm resume invites (reactive, consumed once each):
cx.Effect(func() {
	for {
		inv, ok := invites.Consume()
		if !ok {
			break
		}
		handleInvite(inv)
	}
})

// Capture a 5:4 frame snapshot and share an invite card:
liveops.CaptureCardSnapshot(cx, gameCanvasRef, liveops.CardSnapshotOptions{}, func(img core.ImageSource, err error) {
	invites.Share(liveops.Card{
		Title:    "Join my squad!",
		Image:    img,
		InviteID: inviteID,
		Payload:  map[string]string{"room": roomCode},
	}, func(shown bool, err error) { /* handle result */ })
})
```

Tests cover fake `ShareHost` round-trips, size boundaries, malformed-input rejection, HMAC verification, at-most-once launch/resume delivery, `MiniGameShareHost`, `PlatformShareHost` (native & web via `nsgotest`), and 5:4 snapshots in `liveops/invites_test.go`.

## Mini-game ads

Mini games (WeChat, Douyin) show ads through the host's own API rather than an embedded SDK. `Ads` holds the rules every game otherwise writes for itself, over an `AdHost` that asks the platform to show one ad and calls `done(ended, err)` when it closes.

```go
bridge := hostbridge.Attach(cx, &loop, mixer)
ads := liveops.NewAds(liveops.AdsOptions{
	Host:      host,
	Config:    cfg,
	Disabled:  func() bool { return shop.Owned("noads") },
	Bridge:    bridge,
	Actions:   actions,
	Analytics: analytics,
})
ads.ShowRewarded("revive", func(s liveops.AdShow) {
	if s.Result == liveops.AdRewarded {
		grantRevive(s.ID)
	}
})
```

- `ShowRewarded` reports `AdRewarded` only when the host says the video played to the end, `AdSkipped` when it closed early, `AdNoFill` when the host's error wraps `ErrAdNoFill`, and `AdFailed` for any other error. The callback runs once per show even if the host calls `done` twice.
- `ShowInterstitial` reports `AdCapped` without asking the host when `Disabled` returns true, `InterstitialCap` shows have already been made this session, or less than `InterstitialInterval` has passed since the last one, and `AdShown` when the interstitial closes. `Disabled` leaves rewarded ads alone, since the player chooses to watch them.
- Only one ad shows at a time: a show requested while another is active reports `AdFailed` and returns `ErrAdBusy`.
- `ShowBanner` shows a banner placement with the same lifecycle and overlap check as the other kinds, using its `banner` frame from `ads.yaml` when declared and supported by the host (`AdBannerFrameHost`), and reports `AdShown` once the banner is on screen; `ShowBannerAt` overrides the frame (`AdBannerFrame{Left, Top, Width}` in points) at runtime, such as to position a banner relative to screen bounds. The banner stays on screen until `HideBanner`, which returns `ErrAdUnsupported` when the host does not implement `AdBannerHost`. `Disabled` suppresses it with `AdCapped`, and it does not count against the interstitial cap; call `HideBanner` when `Disabled` turns true, such as after the player buys `noads`.
- While an ad shows, `Ads` suspends the game exactly as [portal breaks](#web-portal-breaks-1766) do, through the same `BreakHooks`: `Bridge.HoldPause()` and `Bridge.SuspendAudio()` keep the loop paused and the mixer silent, `Actions.Reset()` releases held keys, and `Hooks` runs `Pause`, `Mute` and `ResetInput` before the ad and `Unmute` and `Resume` before the result is reported.
- Every show, capped and failed ones included, reaches the callback as an `AdShow` with a fresh `ID`, its `Kind`, the game's `Placement` and the `Result`, and is tracked as an `ad_show` event (`AdShowEvent`, with `id`, `kind`, `placement` and `result`) through `Analytics`, which drops it until the player [consents](#privacy-and-consent-1647). Ad personalization consent stays with the platform, which owns the ad.

A rewarded ad is reported by the client, so grant currency on the server: send `AdShow.ID` with the claim and use it as the idempotency key of the [economy service](economy.md)'s grant, so a retried or replayed claim grants once.

```go
// Server side, after checking the claim's limits.
entry, err := svc.Grant(ctx, account, "coins", 50, "ad:"+showID, "rewarded ad")
```

Declare the placements, their unit IDs (either a single `unitId` or per-platform `units` keyed by lowercase platform names such as `wechat` and `douyin`), optional `banner` frames (`left`, `top`, `width` in points), and the interstitial interval and cap in a versioned `ads.yaml` ([File formats](formats.md#mini-game-ads), schema `https://nsgo.games/schemas/ads.v1.json`), read it with `ParseAds` or `LoadAdsConfigFS`, and pass it to `NewAds`:

```go
cfg, err := liveops.ParseAds(adsYAML)
if err != nil {
	return err
}
ads := liveops.NewAds(liveops.AdsOptions{Host: host, Config: cfg, Disabled: noAds, Bridge: bridge, Actions: actions})
```

`ParseAds` refuses unknown fields, a missing or unsupported version, an invalid interval, an unknown kind, a duplicate placement name, a placement with both or neither of `unitId` and `units`, invalid platform keys, and non-banner or malformed `banner` frames; `EncodeAds` writes the file back in canonical form with sorted platform keys. When the file declares placements, a show names one of them with the matching kind and the host receives its unit ID (selected for `AdsOptions.Platform`, the host's platform, or `miniprogram.Current().Platform` when `units` is used); any other name or missing platform entry reports `AdFailed` and returns `ErrAdPlacement`.

### Mini-game host

`MiniGameAdHost` is the `AdHost` for mini games, over a `MiniGameAdDriver` (and optionally `MiniGameBannerDriver`) that creates the platform's ad objects (`wx.createRewardedVideoAd`, `wx.createInterstitialAd` and `wx.createBannerAd`, or Douyin's `tt` equivalents) behind the `MiniGameAd` interface: `Load`, `Show` and `Hide` for the object's methods and `OnClose` and `OnError` for its events. `NewMiniProgramAdDriver(cx)` implements both driver interfaces over NSGo's `miniprogram` package (`miniprogram.NewRewardedAd`, `NewInterstitialAd` and `NewBannerAd`).

```go
host := liveops.NewMiniGameAdHost(liveops.NewMiniProgramAdDriver(cx))
if err := host.Prepare(cfg); err != nil {
	return err
}
ads := liveops.NewAds(liveops.AdsOptions{Host: host, Config: cfg, Disabled: noAds, Bridge: bridge, Actions: actions})
```

- It creates each ad object once per kind and unit ID and registers its close and error handlers once, so a reused rewarded video never reports one close to two shows. `Prepare` creates every placement's object for the active platform (`MiniGameAdHost.Platform`, the driver's platform, or `miniprogram.Current().Platform`) and starts preloading it; placements whose `units` omit the active platform are skipped.
- A rewarded or interstitial show the platform rejects (other than `ErrAdUnavailable`), such as one whose ad has not loaded, is retried once after `Load`, as WeChat recommends; a rejected load ends the show. A rejected banner show ends at once, since banner objects load themselves on creation. A promise that settles after its show ended, for example after an error event, neither retries nor ends a later show.
- Repositioning an idle banner with `ShowBannerAt` hides and destroys the previous banner object and creates one at the new `AdBannerFrame`.
- `MiniGameAdError` carries a runtime's `errCode` and `errMsg` and matches `ErrAdNoFill` for code 1004 (`MiniGameAdNoFillCode`), WeChat's and Douyin's no-fill code; `NewMiniProgramAdDriver` translates `*miniprogram.HostError` into an error matching both `*MiniGameAdError` (and `ErrAdNoFill` for 1004) and `*miniprogram.HostError`, and translates `miniprogram.ErrUnsupported` into `ErrAdUnavailable`.
- A custom driver passes the close event's `isEnded` as `ended`, and `true` when the event carries no result, as WeChat documents for base libraries before 2.1.0.

On targets or hosts without a requested mini-game ad API (or with `NewMiniGameAdHost(nil)` or `NewMiniProgramAdDriver(nil)`), creating or showing an ad fails with `ErrAdUnavailable`. Grant currency rewards on the server, keyed by `AdShow.ID` as described above.

## Wall-clock schedules

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
```

`pkg/online/liveops/schedule` evaluates wall-clock recurring resets (`day`, `week` and `month`) and limited-time event windows from a versioned `schedule.yaml` file ([File formats](formats.md#liveops-schedules)). It imports no NSGo packages and embeds Go's `time/tzdata` on every platform except Android, so headless dedicated servers, backend daemons and minimal containers resolve IANA time zones without host zoneinfo files; Android builds read the system tzdata instead, which Go's time package supports there, and save about 450 KB.

```yaml
version: 1
resets:
  - name: daily
    every: day
    at: "04:00"
    tz: Asia/Tokyo
  - name: weekly
    every: week
    on: monday
    at: "04:00"
    tz: Asia/Tokyo
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
```

- `schedule.Load` parses `version: 1`, refuses unknown fields, duplicate keys, trailing YAML documents, unknown zones (including `"Local"`), invalid `"HH:MM"` times, overlapping event IDs, missing time-zone offsets on timestamps and event windows whose `end` is not strictly after `start`. `(*Schedule).Marshal` writes deterministic 2-space YAML that round-trips byte for byte.
- `Period(reset, now)` returns a half-open `Period{ID, Start, End}` containing `now`, where `ID` is the period's local start date (`YYYY-MM-DD` for `day`/`week`, `YYYY-MM` for `month`). Across DST transitions, periods stretch to 25 hours on fall-back and shrink to 23 hours on spring-forward so the reset always lands on the configured wall-clock time without firing twice.
- `Next(reset, now)` returns the next reset instant strictly after `now` (`Period.End`), or the zero `time.Time` if the reset name is unknown.
- `Active(now)` returns every event active on the half-open interval `[Start, End)` in declaration order.
- Every call takes `now` from the caller. Pass authoritative server time—or a signed server timestamp on clients—rather than the player's device clock so changing the device time cannot farm resets or unlock events early.
- `game check` (`pkg/tooling/assetcheck`) validates `schedule.yaml` and `*.schedule.yaml` files in a project, catching unknown zones, `end` before `start`, and overlapping event IDs within or across schedule files.
- `pkg/online/leaderboard/selfhost` computes resetting board periods through this package (see [leaderboard/selfhost](leaderboard-selfhost.md)), so leaderboards and daily/weekly liveops quests can share the same reset boundary.

## News and announcements

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
```

`pkg/online/liveops/inbox` serves a versioned `news.yaml` feed ([File formats](formats.md#liveops-news-feed), schema `https://nsgo.games/schemas/liveops-news.v1.json`) alongside the economy daemon (`economyd serve -news news.yaml [-schedule schedule.yaml]`). It is NSGo-free and shares `economy.RecordStore`.

```yaml
version: 1
posts:
  - id: patch-1-2
    titleKey: news.patch12.title
    bodyKey: news.patch12.body
    title:
      en: Patch 1.2 is live
      zh-Hans: 1.2 版本已上线
    body:
      en: Balance changes and a new arena.
      zh-Hans: 包含平衡性调整与全新竞技场。
    image: banners/patch-1-2.png
    audience:
      platforms:
        - ios
        - android
      minAppVersion: 1.2.0
      locales:
        - en
        - zh-Hans
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T00:00:00Z
  - id: winter-event
    titleKey: news.winter.title
    bodyKey: news.winter.body
    eventId: winter-2026
```

- `inbox.ParseNews` decodes `version: 1` with `KnownFields(true)`, refuses duplicate keys, trailing YAML documents, invalid semantic versions, invalid timestamps without explicit offsets, and posts that set both `eventId` and `start`/`end`. `NewsConfig.Marshal` writes canonical 2-space YAML that round-trips byte for byte.
- Audience filters match lowercase `platforms`, minimum semantic version (`minAppVersion`), and BCP 47 `locales` prefixes (for example, `zh-Hans` matches `zh-Hans-CN`).
- Visibility windows reuse `pkg/online/liveops/schedule` half-open `[Start, End)` intervals, either directly via `start`/`end` or by referencing a named `eventId` in `schedule.yaml`.
- `GET /v1/news?platform=...&appVersion=...&locale=...` returns JSON `{"posts": [...]}` with a strong `ETag` and `Cache-Control: no-cache`, answering `304 Not Modified` when `If-None-Match` matches.
- On the client, `liveops.NewNews` fetches `/v1/news` with `If-None-Match`, caches the feed, ETag and read post IDs to `news-cache.json` in the app's data directory (`CacheDir`, or `core.Storage` on web builds), and exposes `Posts()`, `Unread()`, `UnreadCount()`, `IsRead(id)` and `MarkRead(id)`.

## Player inbox

`pkg/online/liveops/inbox` stores player inbox messages in the same `economy.RecordStore` (memory, SQLite or Postgres) as `pkg/online/economy`:

- **Direct messages** (`SendMessage` / `POST /v1/server/inbox/messages` / `POST /admin/v1/liveops/inbox/send`): stored per account with optional economy attachments (`currencies` and `items`) and an optional `expires` timestamp.
- **Lazy broadcast messages** (`Broadcast` / `POST /v1/server/inbox/broadcasts` / `POST /admin/v1/liveops/inbox/broadcast`): target all accounts (`segment: ""`) or a named segment with a single stored record under `_liveops`. No per-player rows are written when a broadcast is sent or listed; a per-account receipt record is created lazily only when that player marks the broadcast read or claims its attachment.
- **Atomic idempotent claims** (`Claim(ctx, account, messageID)` / `POST /v1/inbox/{id}/claim`): combines `economy.Service.PlanGrantBundle` (using `messageID` as the economy idempotency key) with the inbox claimed state in a single `records.Tx`. Retries and concurrent claims from multiple devices grant the attachment exactly once.
- **Client**: `liveops.NewInboxClient` calls `GET /v1/inbox`, `POST /v1/inbox/{id}/read`, `POST /v1/inbox/{id}/claim` and `POST /v1/codes/redeem` over HTTPS with the player's economy bearer token.

## Redeemable gift and promo codes

Campaigns are declared in a versioned `codes.yaml` file ([File formats](formats.md#redeemable-code-campaigns), schema `https://nsgo.games/schemas/liveops-codes.v1.json`) and loaded with `inbox.ParseCodes` or `economyd serve -codes codes.yaml`:

```yaml
version: 1
rateLimit:
  perAccount: 5
  perIP: 20
  window: 1m0s
campaigns:
  - id: launch-promo
    kind: shared
    code: WELCOME-2026
    currencies:
      - id: coins
        amount: 250
    start: 2026-12-01T00:00:00Z
    end: 2026-12-31T23:59:59Z
    totalLimit: 10000
    perAccountLimit: 1
  - id: press-keys
    kind: unique
    currencies:
      - id: gems
        amount: 200
    items:
      - id: potion
        amount: 3
    start: 2026-12-01T00:00:00Z
    end: 2027-01-31T23:59:59Z
    perAccountLimit: 1
```

- **Unique code generation**: `economyd codes generate -campaign press-keys -count 100 -codes codes.yaml -sqlite economy.db` generates cryptographically random Crockford Base32 codes (omitting ambiguous `I`, `L`, `O`, `U`) with a trailing GF(32) check digit that detects every single-character typo and adjacent transposition, registers their SHA-256 digests in the database, and writes formatted `XXXX-XXXX-XXXX` codes to stdout or `-out`.
- **Rate-limited atomic redemption**: `Service.Redeem(ctx, account, code, clientIP)` and `POST /v1/codes/redeem` enforce per-account and per-IP GCRA rate limits before checking code existence, return typed errors (`ErrCodeUnknown`, `ErrCodeUsed`, `ErrCodeExpired`, `ErrCodeLimit`, `ErrCodeDisabled`, `ErrCodeRateLimited`), and grant rewards atomically through `economy` with the canonical code as idempotency key so a unique code redeems at most once across competing accounts.
- **Operator commands**: `Service.RegisterAdminCommands` wires `inbox-send` (`liveops.inbox.send`) and `codes-disable` (`liveops.codes.disable`) onto `admin.Registry` (`POST /admin/v1/run`) in `economyd`, alongside the JSON operator routes under `/admin/v1/liveops/`. Built-in `support` has `liveops.inbox.send`; `operator` has `liveops.*`.

### App Store and Google Play rules for redeemable codes

Apple App Store Review Guidelines (Section 3.1.1) and Google Play's Payments policy restrict in-app code entry fields that bypass store billing:

- **Allowed**: promotional gifts, press or creator giveaways, downtime compensation, pre-registration rewards, and free event bonuses that are not sold for money outside the store, as well as platform-native offer or promo codes redeemed through the store itself.
- **Not allowed**: selling gift codes, currency bundles, or paid DLC unlocks on an external website and having iOS or Android players type those codes inside the mobile app to bypass In-App Purchase / Google Play Billing (unless explicitly permitted by a store's regional external-purchase entitlement). On mobile builds where codes could look like an external payment bypass, either hide the in-app code box on iOS/Android and redeem codes through the game's web portal into the player's server inbox, or restrict campaigns strictly to free promotional rewards.

For server-owned balances, see [Economy](economy.md). The wallet core is concurrency-safe and idempotent, while durable records, authorization and purchase notification integration belong to the economy service.

## Signed remote config and A/B experiments

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)
```

`pkg/online/liveops/remoteconfig` defines the versioned `remoteconfig.yaml` format ([File formats](formats.md#signed-remote-config-and-ab-experiments)), Ed25519 signing and verification, the NSGo-free evaluator shared by client and server, semantic diffing, and an optional self-hosted HTTP evaluation service (`Service.Handler()`, mountable into `pkg/online/backend`). `liveops.RemoteConfig` wraps it on the client with ETag conditional fetching, offline caching, `Activate` isolation, forced-update checks, and consent-gated exposure reporting.

### Format, signing and evaluation order

- **`remoteconfig.yaml` (`version: 1`)** declares typed keys (`bool`, `int`, `float`, `string`) with defaults, optional `serial` for anti-rollback protection, optional `minAppVersion` (default and per-platform minimum semantic versions plus HTTPS store links for games without a dedicated server), ordered targeting `rules`, and weighted `experiments`.
- **Targeting conditions (`when`)** support `platforms`, `minAppVersion`..`maxAppVersion` (SemVer 2.0.0), BCP 47 `locales` (prefix-aware), ISO 3166-1 alpha-2 `countries`, `minAccountAge`..`maxAccountAge`, custom per-account `properties` from analytics profiles (`eq`, `neq`, `gt`, `gte`, `lt`, `lte`, `in`, `exists`), and deterministic `percentage` buckets in `[0, 10000)` basis points.
- **Experiment windows** use either explicit half-open RFC 3339 `[start, end)` timestamps or a `schedule.Schedule` event ID (`event: halloween-2026`).
- **Evaluation order** is strictly deterministic:
  1. First active experiment (in declaration order) whose assigned variant overrides the key.
  2. First matching targeting rule (in declaration order) that overrides the key.
  3. The key's declared default value.
- **Stable bucketing** hashes `SHA-256("nsgo-remoteconfig-bucket-v1\x00" || salt || "\x00" || subject)` and takes the big-endian `uint64` of the first 8 digest bytes modulo `10000`, where `subject` is `AccountID` when signed in and `InstallID` otherwise. Players keep their variant across launches, devices and server replicas.
- **Ed25519 signatures** sign the domain-separated canonical unsigned YAML bytes (`"nsgo-remoteconfig-v1\x00" || CanonicalBytes(doc)`), encoded as `v1.<keyID>.<base64url>` in the `signature` field. Clients pin one or more Ed25519 public keys (`RemoteConfigOptions.PublicKeys`), so a CDN or stale cache cannot alter flags or roll back `serial`.

### Client (`liveops.RemoteConfig`)

- `NewRemoteConfig` requires at least one pinned Ed25519 `PublicKey`, rejects non-HTTPS endpoints (except loopback for local development), loads embedded `Defaults`/`DefaultsYAML`, and re-verifies any cached signed payload in `CachePath` (or `core.Storage`) so offline launches immediately have the last good config. Corrupt or tampered caches fail closed to embedded defaults.
- `Fetch(ctx)` sends `If-None-Match` when an ETag is cached, enforces `Timeout` and `MaxResponseBytes` (1 MiB default), verifies the Ed25519 signature, refuses `serial` rollbacks (`remoteconfig.ErrRollback`), persists the verified payload to the cache, and stages it without modifying active values.
- `Activate()` atomically promotes staged updates at a boundary the game chooses (such as between levels or on the title screen) so values never change mid-level. Typed getters (`Bool`, `Int`, `Float`, `String`), `Lookup`, and `UpdateRequired` read only from the active set.
- **Exposure events** emit `liveops.ExposureEventName` (`"experiment_exposure"` with `experiment`, `variant`, `bucket`, and `serial`) through `liveops.Analytics` when configured. Consent applies strictly: while analytics consent is not granted, zero exposure events are sent or buffered; once granted, `ReportExposures()` dispatches any unreported active exposures once per session.

### Server (`remoteconfig.Service`) and CLI (`game remoteconfig`)

- `remoteconfig.NewService` exposes `Evaluate(ctx, identity)` in Go and serves `GET /v1/config` (per-player resolved JSON with `ETag` / `If-None-Match` -> `304`, optional `Authorization: Bearer` verification, `X-Install-ID`, analytics `ProfileProvider` enrichment, and optional Ed25519 `SigningKey`) plus `GET /v1/config/document` (the canonical signed YAML with `ETag`).
- `Reload()` and `AutoReload: true` reload `remoteconfig.yaml` and the optional `schedule.yaml` atomically without restarting. The two files load independently: an invalid or failed-signature file keeps its last good version active while the other one still updates, and `AutoReload` reports a broken file to `OnReloadError` once and does not read it again until it changes.
- A signed `GET /v1/config` response proves the server produced it, not which player it was produced for: the signature covers `version`, `serial`, `values`, `exposures` and `update`, with no account, install ID or issue time. It protects per-player values from tampering by a CDN or cache, while HTTPS ties a response to the request that asked for it. Do not cache per-player responses in a shared cache, and do not put secrets or entitlements in remote config values; grant those through an authoritative service such as [Economy](economy.md).
- `game remoteconfig keygen|check|sign|diff` generates Ed25519 keys, validates files (with optional `-verify -key` and `-schedule` cross-checks), signs canonical documents with optional `-serial`, and prints semantic diffs between revisions ([CLI](cli.md#remoteconfig)).
