---
title: Releasing in Mainland China
description: Plan licenses, privacy consent and stores for mainland China.
group: Build & Release
order: 166
---

Prepare a game built with NSGo Game for players in mainland China: plan regulatory registrations in order, implement first-launch privacy consent and required disclosures, handle Android devices without Google Play Services, and track HarmonyOS, mini program and mini game preview status.

> This page summarizes engineering checkpoints, store mechanics, and links to official portals. It is not legal advice; rules and store review checklists change frequently, so confirm current requirements with the official portals below, your publisher, or qualified counsel before submitting.

## Order of steps and lead times

Publishing in mainland China is gated by regulatory lead times rather than build time. The National Press and Publication Administration (NPPA) approval queue usually sets the release date, while software copyright and app filing must line up before store submission.

| Step | Purpose | Asked for by | Typical lead time |
| --- | --- | --- | --- |
| 1. Legal entity & ICP qualifications | Register a mainland China corporate entity (business license); commercial online game operation also involves an ICP license (value-added telecom permit) or a licensed operator/publisher. | Filing providers, publishers, store accounts | 2–8 weeks |
| 2. Software copyright registration (软著) | Register the game's software copyright with the Copyright Protection Center of China (CPCC). | Major Android OEM stores, TapTap, NPPA approval | 1–2 months |
| 3. App filing (APP 备案) | File the mobile app with the Ministry of Industry and Information Technology (MIIT) through your mainland hosting/cloud provider (or mini-program host platform), binding your bundle ID and signing certificate fingerprint. | Apple App Store (mainland China), Huawei AppGallery, Android OEM stores, TapTap, HarmonyOS, mini programs | 1–3 weeks |
| 4. Publishing approval & ISBN (版号) | Obtain NPPA publishing approval and an ISBN through a licensed publishing unit before paid downloads, in-app purchases, or commercial/monetized operation (separate domestic and imported queues). | Apple App Store (monetized games), Huawei AppGallery, Android OEM stores, TapTap, monetized mini-games | Several months to 1+ year |
| 5. Store accounts & channel builds | Verify developer accounts, complete privacy/SDK disclosures, and upload store-specific builds. | Each store separately | 1–2 weeks per store |

Lock your reverse-DNS bundle identifier (`id` in `game.yaml` and `nsgo.yaml`) and your Android / HarmonyOS release signing keystore before starting APP filing: the filing records both the package ID and the signing certificate's public-key / MD5 fingerprint, and stores verify that uploaded packages match the filed record.

## Required in-game screens and timing

Store reviewers check both static packages and runtime network traffic from the moment the app starts.

### First-launch privacy consent dialog

Mainland China app stores reject builds that collect personal information, read device identifiers, transmit telemetry, or initialize third-party SDKs before the player explicitly accepts the privacy policy on first launch.

1. Show a privacy consent dialog before entering gameplay, opening analytics/crash uploads, or initializing any third-party SDK.
2. Include a clear summary of data collection and permissions, a clickable link to the full privacy policy, and explicit **Agree** and **Disagree** buttons. Choosing **Disagree** must exit cleanly or remain in a non-collecting offline/browse mode without reading device identifiers or sending telemetry.
3. Persist the player's choice in `core.Storage` so subsequent launches skip the prompt (while keeping a way in settings to view the policy or withdraw consent).
4. Keep `android.permissions` in `nsgo.yaml` minimal—declare only what the game uses, and avoid unnecessary device-identifier permissions—and maintain the third-party SDK disclosure table (SDK name, provider, purpose, collected fields, privacy policy URL) requested during store submission.

`liveops.Analytics` already enforces opt-in consent: it starts in `liveops.ConsentUnknown` and drops every `Track` call (zero events sent or buffered for retroactive replay) until `SetConsent(liveops.ConsentGranted)` is called (see [Live operations](liveops.md#analytics)). Gate `liveops.CrashReporter` uploads and any network/SDK initialization behind the same persisted consent flag:

```go
store := cx.Storage()
analytics := liveops.NewAnalytics(store, "privacy.analytics", myAnalyticsProvider)
analytics.SetClock(cx.Now)

// Before the player taps Agree, analytics.Track drops events without buffering.
// Gate crash report uploads and any third-party SDK init on the same consent state:
reporter := liveops.NewCrashReporter(liveops.CrashOptions{
	Reporter: func(r liveops.CrashReport) {
		if analytics.Consent() == liveops.ConsentGranted {
			uploadCrashReport(r)
		}
	},
	Now: cx.Now,
})

// Called from the first-launch privacy dialog's Agree button:
onAgreePrivacy := func() {
	_ = analytics.SetConsent(liveops.ConsentGranted)
	initPostConsentServices()
}

// Called from the Disagree button:
onDisagreePrivacy := func() {
	_ = analytics.SetConsent(liveops.ConsentDenied)
	// Exit cleanly or stay in offline mode with zero data collection.
}
```

### Health advisory, age rating, and publishing disclosures

- **Health game advisory (健康游戏忠告)**: display the standard NPPA advisory text on the splash/login screen (*抵制不良游戏，拒绝盗版游戏。注意自我保护，谨防受骗上当。适度游戏益脑，沉迷游戏伤身。合理安排时间，享受健康生活。*).
- **Age-appropriateness notice (适龄提示)**: display the CADPA age badge (such as 8+, 12+, 16+, or 18+) on the start screen and store listing pages.
- **Publishing & filing information**: display your NPPA approval number (文号), ISBN, publisher (出版单位), copyright holder (著作权人), and APP/ICP filing number (备案号) on the start/login/about screen and enter the matching fields in every store console.

`pkg/gameui` provides `gameui.NewHealthAdvisoryScreen` with `gameui.ChinaHealthAdvisoryTitle`, `gameui.ChinaHealthAdvisoryText`, built-in CADPA age badges (`CADPAAge8Plus`, `CADPAAge12Plus`, `CADPAAge16Plus`, `CADPAAge18Plus`) or a custom `AgeBadgeSlot`, and an optional `HealthAdvisoryDisclosure` footer:

```go
advisory := gameui.NewHealthAdvisoryScreen(gameui.HealthAdvisoryConfig{
	AgeRating: gameui.CADPAAge12Plus,
	Disclosure: gameui.HealthAdvisoryDisclosure{
		ApprovalNumber: "国新出审〔2026〕0001号",
		ISBN:           "ISBN 978-7-000-00000-0",
		Publisher:      "Example Publisher",
		FilingNumber:   "京ICP备00000000号-1A",
	},
})
```

### Real-name verification and minors anti-addiction

Commercial online games published in mainland China must verify every player against the NPPA real-name verification system (网络游戏防沉迷实名认证系统), enforce minor play-time windows (under 18: 20:00–21:00 Beijing time on Fridays, Saturdays, Sundays, and statutory holidays), enforce age-tiered spending caps (under 8: no payments; 8–15: max 50 CNY per payment and 200 CNY per month; 16–17: max 100 CNY per payment and 400 CNY per month), and report login/logout behavior from the server rather than trusting the client clock.

NSGo Game ships the full server- and client-side building blocks without third-party SDKs:

- **Policy rules & holiday calendar (`pkg/online/antiaddiction`)**: fixed UTC+8 Beijing time (no embedded `time/tzdata` required on mobile), strict versioned YAML holiday/workday calendar (`ParseCalendar` / `LoadCalendarFromRoot`), 18-digit PRC Resident ID validation (`ParseResidentID`, ISO 7064 Mod 11-2 checksum + leap-year birth date checks), exact and conservative year-month age calculation (`AgeAt`, `AgeFromYearMonth`), guest trial rules (`GuestPolicy`), minor-unit fen spending caps (`SpendLimitFen`, `SpendAllowedFen`, `MonthKey`), and concurrent-safe `SpendTracker`.
- **NPPA HTTP client (`pkg/online/antiaddiction/nppa`)**: pure-Go stdlib AES-128-GCM payload encryption and SHA-256 request signing for `/authentication/check`, `/authentication/query`, and batched `/behavior/collection/loginout` (`Client`, `BatchReporter` up to 128 records per batch).
- **Account service integration (`pkg/online/accounts`)**: schema version 4 (`MemoryStore`, `sqlitestore`, `pgstore`) stores only verification `Status` (`pending`, `verified`, `failed`), birth year and month, and pseudonymized `PI`—never the plaintext legal name or Resident ID number. Configure `Options.RealNameVerifier`, `Options.BehaviorReporter`, and `Options.AntiAddiction` to verify via `POST /v1/me/realname`, expose play status at `GET /v1/me/compliance`, refuse game-audience `Refresh` outside the minor window or after guest trial expiry (`403 play_window_closed` / `guest_trial_expired` / `realname_required`, while keeping `ServiceAudience` open for verification), and atomically enforce monthly spending caps at `POST /v1/me/spend/check`. Dedicated game servers look up and kick active minor connections at 21:00 CST using `netplay`'s `PeerByAccount`.
- **Store sheet pre-check (`pkg/online/liveops`)**: pass `PurchasesOptions.PreCheck` or `PurchasesOptions.PreCheckAsync` backed by the server's spend check to refuse capped purchases before the platform store sheet opens.

## Online packages without Google Play Services

Android devices sold in mainland China ship without Google Play Services (GMS), Google Play Games Services, Google Play Billing, or Google Play Store, and Firebase Cloud Messaging (FCM) is unreachable. The table below lists every `pkg/online` package in NSGo Game and how it behaves on Google-free Android devices.

| Package | Without Google services | Behavior on Google-free Android & fallback |
| --- | --- | --- |
| `pkg/online/accounts` | Works | Self-hosted HTTPS account service (`apps/accountsd`, plus `accounts/authtoken`, `sqlitestore`, `pgstore`, `sqlstore`, `storetest`). Works with guest accounts, email/password, or custom `IdentityVerifier` backends (WeChat, Huawei, TapTap, Apple, mini programs) instead of Play Games, plus built-in China real-name verification (`VerifyRealName`), play-window enforcement on `Refresh`, atomic fen spending caps, and login/logout behavior reporting hooks. |
| `pkg/online/achievements` | Partial | Local `Tracker` and `Persist` (`core.Storage`) work everywhere without Google services. `ServiceFor(core.OSAndroid)` selects `PlayGames`, so `SignIn` fails with `gameservices.ErrUnsupported` on Google-free Android (and on NSGo `v0.3.4` Android overall; see [Platform support](platforms.md)). Render your own in-game UI or attach a custom `Reporter` through `Tracker.Connect`. |
| `pkg/online/admin` | Works | Pure server-side operator sign-in, roles and audited admin routes for the self-hosted daemons (`pkg/online/admin`); no client or Google dependency. |
| `pkg/online/admin/console` | Works | The operator console, a web app the daemons' admin listeners serve from their own origin; it loads nothing from a third-party host or CDN, and needs no Google service. |
| `pkg/online/antiaddiction` | Works | Pure server-side mainland China minor play windows, versioned YAML holiday/workday calendar, 18-digit Resident ID validation, guest trial policy, fen spending caps and atomic `SpendTracker`, plus the pure-Go stdlib NPPA real-name verification and batched login/logout reporting client in `pkg/online/antiaddiction/nppa`; no client or Google dependency. |
| `pkg/online/audit` | Works | Pure server-side append-only JSON Lines audit log (`pkg/online/audit`); no client or Google dependency. |
| `pkg/online/backend` | Works | Pure server-side HTTP mux for the self-hosted services and game RPCs (`pkg/online/backend`); no client or Google dependency. |
| `pkg/online/cloudsave` | Works | Self-hosted HTTPS cloud save service (`apps/cloudsaved`, plus `sqlitestore`, `pgstore`, `sqlstore`, `storetest`), authenticated by `accounts/authtoken`. Recommended fallback for Android without Google Play Services and HarmonyOS. |
| `pkg/online/economy` | Works | Self-hosted server-owned wallet and inventory service (`apps/economyd`, plus `sqlitestore`, `pgstore`, `sqlstore`, `storetest`), backed by `records.Tx` and authenticated by `accounts/authtoken`; no Google dependency. |
| `pkg/online/eos` | Unavailable | Epic Online Services purego client for the Epic Games Store on desktop PCs; `Open` returns `ErrUnavailable` on Android and other non-desktop targets. Not used on Android; no Google dependency. |
| `pkg/online/gameserver` | Works | Server-side headless fixed-step match runner, rooms, matchmaking, health, and metrics; no Google dependency. |
| `pkg/online/httpfetch` | Works | HTTP client transport over `net/http` on native targets and the browser `fetch` on `js/wasm`; no Google dependency. Where the host has no `fetch`, such as a mini program, a game passes a `TransportFunc` over the host's request API. |
| `pkg/online/lan` | Works | Local network DNS-SD game discovery (`pkg/online/lan`) over NSGo's native mDNS/Bonjour/NsdManager/Avahi APIs with deterministic RFC 6763 TXT metadata; no Google dependency. |
| `pkg/online/leaderboard` | Unavailable | `ProviderFor(core.OSAndroid)` selects `ProviderPlayGames`; without Google Play Services `Available()` is `false` and `SignIn`/`Submit`/`Show`/`Scores` return `ErrUnsupported` (Game Center still works on iOS/macOS). Use [`pkg/online/leaderboard/selfhost`](leaderboard-selfhost.md) instead. |
| `pkg/online/leaderboard/selfhost` | Works | Self-hosted cross-platform leaderboards over HTTPS (`apps/leaderboardd`), authenticated by `accounts/authtoken`. Recommended fallback on Google-free Android, HarmonyOS, Windows, Linux, and the web. |
| `pkg/online/liveops` | Partial | `CrashReporter` (and `liveops/crashreport`), `liveops/schedule`, `liveops/remoteconfig` (and client `RemoteConfig`), consent-gated `Analytics` (`BatchProvider`, self-hosted `liveops/analytics` / `pgstore` / `apps/analyticsd`), `CloudClient` (backed by `cloudsave`), `DirCloud`, `Reminders` (OS-native local notifications), and `Purchases` in `MiniGame` mode (WeChat mini game virtual payments via `miniprogram.RequestPayment` with `-15009` mapped to `antiaddiction.ErrSpendCapExceeded`) all work without Google services. `PlatformCloud` picks `CloudProviderPlayGames` on Android and fails with `ErrCloudUnavailable`—use `CloudClient` instead. Store-mode `Purchases` is unavailable on Android (`core.PurchasesUnavailable`; [nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369), [nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370); Apple StoreKit works on iOS mainland China). `ReviewPrompt` is a safe no-op where `CanRequestReview()` is `false`. Remote push is unavailable everywhere ([nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59), [nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)). |
| `pkg/online/netplay` | Works | Pure-Go UDP, WebSocket, WebTransport, and loopback transports (plus `netplay/wire`, `netplay/roomstate`, and the physics-backed `netplay/lagcomp` queries); no Google dependency. Host mainland servers on ICP-filed domains and mainland infrastructure for reliable latency. |
| `pkg/online/netplay/lagcomp` | Works | Physics-backed bounded server-side lag-compensation queries over recent 2D and 3D hit volumes; no Google dependency. |
| `pkg/online/portmap` | Works | Pure-Go native router port mapping (`pkg/online/portmap`) trying PCP, NAT-PMP, and UPnP IGD v2/v1 with CGNAT/double-NAT detection and background lease renewal; no Google dependency (`ErrUnsupported` on web; fall back to `netplay.RelayTransport` behind CGNAT). |
| `pkg/online/presence` | Unavailable | Desktop-only rich presence (Steam `ISteamFriends` and Discord local IPC); returns `ErrUnavailable` on Android, iOS, and the web. No Google dependency (Steam works on mainland desktop PCs; Discord is generally unreachable). |
| `pkg/online/realtime` | Works | Self-hosted realtime WebSocket, online status fan-out, and persistent notification inbox (`pkg/online/realtime`, plus `client`, `sqlstore`, `sqlitestore`, `pgstore`, `storetest`); pure Go on native and web with no Google or Firebase Cloud Messaging dependency. |
| `pkg/online/records` | Works | Pure server-side versioned JSON records (`pkg/online/records`); no client or Google dependency. |
| `pkg/online/servicehealth` | Works | Pure server-side deployment endpoints (`/healthz`, `/readyz`, Prometheus `/metrics`) for the self-hosted daemons and the game server (`pkg/online/servicehealth`); no client or Google dependency. |
| `pkg/online/social` | Works | Pure server-side friends, blocks, groups, parties and chat (`pkg/online/social`); no client or Google dependency. |
| `pkg/online/steam` | Unavailable | Steamworks boundary for achievements, stats, leaderboards, and rich presence; it needs a game-supplied desktop Steamworks `Driver` and returns `ErrUnavailable` without one. No Google dependency (Steam works on mainland desktop PCs). |
| `pkg/online/steamworks` | Unavailable | Desktop-only Steamworks client (purego); returns `ErrUnavailable` on Android, iOS, and the web. No Google dependency (Steam works on mainland desktop PCs). |
| `pkg/online/storeverify` | Works | Pure server-side verification of Apple App Store StoreKit 2 JWS transactions and Server Notifications V2 against embedded Apple Root CA - G3, plus ES256 promotional offer signing ([liveops](liveops.md)); no client or Google dependency (works for mainland China iOS App Store releases). |
| `pkg/online/storeverify/wechatpay` | Works | Pure server-side signing of WeChat mini game virtual payment orders, `Client.QueryOrder` reconciliation (`POST /wxa/game/queryorderinfo`), the push URL endpoint with safe-mode decryption, and once-per-`OutTradeNo` handling of goods delivery pushes with memory, SQLite and Postgres delivery stores ([liveops](liveops.md)); no client or Google dependency. |
| `pkg/online/voice` | Works | Pure-Go voice chat with built-in IMA-ADPCM and PCM codecs, jitter buffering, voice activity detection and an authoritative relay that routes global, team, party and 2D/3D proximity channels over `pkg/online/netplay`; microphone samples come from a game-supplied `CaptureSource`, such as `BufferCapture` fed by NSGo's microphone capture, and playback goes through `pkg/sound`. No Google dependency. |
| `pkg/online/wsclient` | Works | Pure-Go RFC 6455 WebSocket client on native targets and browser `js/wasm`; no Google dependency (unavailable in mini programs until [nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)). |

### Self-hosted fallback stack

For cross-platform saves, accounts, and leaderboards that work identically across iOS, Google-free Android, desktop, and web:

1. Deploy [`pkg/online/accounts`](accounts.md) (`apps/accountsd` or a custom server with your chosen `IdentityVerifier` providers) to issue short-lived Ed25519 tokens.
2. Deploy [`pkg/online/cloudsave`](cloudsave.md) (`apps/cloudsaved`) and connect clients with `liveops.CloudClient` + `liveops.CloudSyncer` (`SyncAsync`) instead of `liveops.PlatformCloud`.
3. Deploy [`pkg/online/leaderboard/selfhost`](leaderboard-selfhost.md) (`apps/leaderboardd`) instead of `pkg/online/leaderboard`.
4. Keep achievements locally in `achievements.Tracker` (with `Persist(cx.Storage(), ...)`), optionally syncing via a custom `achievements.Reporter`.
5. Serve every endpoint over HTTPS on an ICP-filed mainland China domain (required for reliable connectivity and store compliance).

## Store-by-store notes

### Apple App Store (mainland China)

- Enter your MIIT APP filing number in App Store Connect before enabling mainland China availability.
- Paid games and games with in-app purchases require an NPPA publishing approval number in App Store Connect.
- Apple's native services work without Google dependencies: StoreKit in-app purchases (`liveops.Purchases` with `apple.purchases: true`), Game Center (`achievements`, `leaderboard`), iCloud (`liveops.PlatformCloud`), and StoreKit review prompts (`liveops.ReviewPrompt`).

### Android OEM stores and TapTap

Huawei AppGallery (Android), Xiaomi GetApps, OPPO, vivo, Honor, and TapTap each maintain a separate developer console, review queue, and privacy compliance scanner.

- **Signed release `.apk`, not `.aab`**: mainland Android stores distribute signed 64-bit (`arm64-v8a`) `.apk` files rather than Google Play App Bundles. Build with `-channel direct` (never `-channel store`, which outputs `.aab`) and your release keystore:
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    go tool game release -channel direct -target android
  ```
  Or invoke `nsgo build` directly with `GOFLAGS=-tags=release`:
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    GOFLAGS=-tags=release go tool nsgo build -channel direct -target android_arm64 \
    -keystore certs/upload.p12 -key-alias upload
  ```
- **Channel SDKs and payments**: OEM channel distribution (联运) typically requires integrating each store's channel SDK (account login, channel billing, anti-addiction, update/exit dialogs) and shipping separate per-channel packages. NSGo does not bundle proprietary OEM SDKs, and Android billing is not yet implemented in NSGo ([nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369), [nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)). TapTap is commonly used for official-server (官服) APK distribution and testing.
- **Test on a Google-free device**: verify before submission that signing in, saving, viewing leaderboards/achievements, and checking purchases degrade cleanly without hanging or crashing when Google Play Services is absent.
- **Target SDK and permissions**: keep `android.target_sdk` aligned with each store's current requirement and declare only minimal `android.permissions` in `nsgo.yaml`.

### HarmonyOS (AppGallery on HarmonyOS NEXT)

HarmonyOS NEXT runs native HarmonyOS packages (`.hap` / `.app`) exclusively—Android APKs do not run on HarmonyOS NEXT.

- **Building and signing (preview)**: NSGo includes a preview `harmonyos` target (WebAssembly running in ArkWeb with an ArkTS/ArkUI host) that writes `<name>-<version>-harmonyos.hap`:
  ```sh
  NSGO_HARMONY_KEYSTORE_PASSWORD="$STORE_PW" NSGO_HARMONY_KEY_PASSWORD="$KEY_PW" \
    GOFLAGS=-tags=release go tool nsgo build -target harmonyos
  ```
  Signed release HAPs require the OpenHarmony SDK (`OHOS_BASE_SDK_HOME`, API 26), `hvigorw`, Java (`hap-sign-tool.jar`), and AppGallery Connect signing materials in `nsgo.yaml` (see [NSGo's Building guide — HarmonyOS](https://nsgo.dev/docs/building/#harmonyos)):
  ```yaml
  harmonyos:
    signing:
      keystore: signing/app.p12
      key_alias: app
      certificate: signing/app.cer
      profile: signing/app.p7b
  ```
  Run `go tool nsgo doctor` in your project directory to verify the signing config and profile bundle name.
- **Preview limitations in NSGo `v0.3.4`**: `harmonyos` is an experimental preview target and is not yet ready for production game releases. As documented in [Platform support](platforms.md), it currently lacks 3D GPU views, audio (`CanPlayAudio()` is `false`), gamepads, haptics, motion sensors, persistent `core.Storage` (currently in-memory only), native local notifications, UDP, game services, and HarmonyOS IAP Kit ([nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521), [nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320), [nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)).
- **AppGallery submission**: HarmonyOS NEXT apps require HarmonyOS APP filing (bound to the HarmonyOS bundle name and signing public key), software copyright, privacy disclosure, and NPPA publishing approval for monetized games.

### Mini programs (WeChat, QQ, Douyin, Alipay)

NSGo provides experimental targets `miniprogram_wechat`, `miniprogram_qq`, `miniprogram_alipay`, and `miniprogram_douyin`, writing a project for each platform's DevTools under `dist/releases/miniprogram/<platform>` with AppIDs configured under `miniprogram.appid` in `nsgo.yaml`:

```sh
GOFLAGS=-tags=release go tool nsgo build -target miniprogram_wechat
```

- **Filing and review**: mini programs complete mini-program filing (小程序备案) through their host platform console. Commercial/monetized mini-games also require software copyright and NPPA approval (check each host platform's current policies for non-IAP or ad-supported mini-games).
- **Experimental limitations in NSGo `v0.3.4`**: as documented in [Platform support](platforms.md), mini programs enforce a 2 MB compressed package limit and currently lack 3D GPU views, audio, shaders (`nsgo_noshader`), gamepads, and standard browser `fetch`/`WebSocket` globals ([nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)). Local saves persist via `save.StorageBackend(cx.Storage(), ...)`, and NSGo exposes `core.SignInMiniProgram` for host sign-in.

### Mini games (WeChat, Douyin)

NSGo provides experimental targets `minigame_wechat` and `minigame_douyin` ([nsgo#2671](https://github.com/nsgo-dev/nsgo/issues/2671)), which `minigame` names together and `all` leaves out. Each writes a mini game project (`game.js`, `game.json`, `project.config.json` with `compileType` `game`) under `dist/releases/minigame/<platform>`, with the game's AppID under `minigame.appid` in `nsgo.yaml` (a mini game's AppID is not its developer's mini program's; NSGo falls back to `miniprogram.appid` with a warning) and the screen's orientation in `minigame.orientation`. A `minigame` export preset in `game.yaml` builds them through `go tool game release`:

```yaml
export:
  presets:
    - platform: minigame
      targets: [minigame_wechat]
      delivery:
        main: [boot, ui]
        subpackages:
          chapter1: [level1, level2]
          music: [music]
```

- **Package limits**: WeChat holds a mini game's main package to 4 MB and the whole game to 30 MB; Douyin holds the main package to 4 MB and each subpackage and the whole game to 20 MB. NSGo puts the Go module in a subpackage of its own and fails the build when a package is past its limit. A preset's `delivery.subpackages` reaches NSGo as `nsgo.yaml`'s `minigame.subpackages` during `game release`, so the groups are already out of the main package when NSGo checks it ([Asset delivery and package caps](shipping.md#asset-delivery-and-package-caps)); groups not named stay in the main package.
- **Publishing**: `go tool nsgo publish miniprogram -target minigame_wechat -version 1.2.0 -desc "New levels"` uploads the built project, `-preview qr.png` uploads a preview and writes its QR code, and `-check` only asks whether this machine may upload (WeChat's IP allowlist for an upload key, Douyin's `tmg login`). The editor's Review uploads runs the same command ([WeChat and Douyin mini game and mini program publishing](shipping.md#wechat-and-douyin-mini-game-and-mini-program-publishing)).
- **Limitations**: mini games build with `nsgo_noshader` and have no GPU view, shaders or gamepad yet; they draw on the screen canvas and play audio through the host's audio contexts. See [Platform support](platforms.md).

## Official resources

- [National Press and Publication Administration (NPPA / 国家新闻出版署)](https://www.nppa.gov.cn/) — game publishing approval (版号) notices and lists
- [NPPA Online Game Anti-Addiction Real-Name System (网络游戏防沉迷实名认证系统)](https://wlc.nppa.gov.cn/) — real-name verification and play-behavior reporting portal
- [MIIT ICP / APP Filing Portal (工业和信息化部政务服务平台)](https://beian.miit.gov.cn/) — ICP and mobile APP filing queries and rules
- [Copyright Protection Center of China (中国版权保护中心)](https://www.ccopyright.com.cn/) — software copyright registration (软著)
- [China Audio-video and Digital Publishing Association (中国音像与数字出版协会 / CADPA)](https://www.cadpa.org.cn/) — age-appropriateness notice standards (适龄提示)
- [Apple App Store Connect China Support](https://developer.apple.com/cn/support/app-store-connect/) — mainland China APP filing and ISBN submission rules
- [Huawei Developer & AppGallery Connect](https://developer.huawei.com/consumer/cn/doc/) — Android AppGallery and HarmonyOS NEXT signing & release guides
- Android OEM & distribution consoles: [Xiaomi Developer](https://dev.mi.com/), [OPPO Open Platform](https://open.oppomobile.com/), [vivo Open Platform](https://dev.vivo.com.cn/), [Honor Developer](https://developer.honor.com/), [TapTap Developer](https://developer.taptap.cn/)
- Mini program developer docs: [WeChat](https://developers.weixin.qq.com/miniprogram/dev/framework/), [QQ](https://q.qq.com/wiki/), [Douyin](https://developer.open-douyin.com/), [Alipay](https://opendocs.alipay.com/mini)
- [NSGo Building guide](https://nsgo.dev/docs/building/) — HarmonyOS, mini programs, and Android keystore configuration details

### Reusable policy checks

`pkg/online/antiaddiction` evaluates minor play windows on a fixed UTC+8 Beijing clock (`Window`, `Calendar.Allowed`, `Calendar.GraceRemaining`), loads strict versioned holiday/workday calendars (`ParseCalendar`, `LoadCalendarFromRoot`), validates 18-digit PRC Resident IDs (`ParseResidentID`), tracks guest trial windows (`GuestPolicy`), and enforces statutory per-payment and Beijing-calendar-month spending caps in yuan or integer fen (`SpendLimit`, `SpendAllowed`, `SpendLimitFen`, `SpendAllowedFen`, `SpendTracker`). Pair it with `pkg/online/antiaddiction/nppa` (`Client`, `BatchReporter`), `pkg/online/accounts` (`Options.RealNameVerifier`, `Options.BehaviorReporter`, `Options.AntiAddiction`), `liveops.PurchasesOptions.PreCheck`, and `gameui.NewHealthAdvisoryScreen` for end-to-end compliance.
