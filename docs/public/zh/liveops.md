---
title: 线上运营（Live operations）
description: 崩溃报告、数据分析、内购、广告、远程配置和活动。
group: 联机与在线服务
order: 147
---

## Web 门户广告间隔（[#1766](https://github.com/nsgo-dev/nsgo-game/issues/1766)）

`liveops.Portal` 在 Web 构建（`js/wasm`）上协调 Poki（`PortalPoki`）和 CrazyGames SDK v3（`PortalCrazyGames`），并在原生目标和测试中自动退化为无副作用的 `PortalNone`。它直接构建在 [`pkg/hostbridge`](shipping.md#web-宿主桥接)（#1486）之上，不重复实现暂停、静音、加载与游玩状态管理。

- **供应商选择**：在 `game.yaml` 中配置 `portal:`（`provider: auto | none | poki | crazygames`，可选 `scriptURL` 用于本地 SDK 测试）并将 `gameProject.Portal.EffectiveProvider()` 传给 `liveops.NewPortal`，或设置 `AutoDetect: true` 通过 `DetectPortalProvider` 从浏览器页面主机名或 iframe `referrer` 自动识别门户。
- **Web SDK 绑定（`js/wasm`）**：
  - **Poki（`PokiSDK`）**：若页面尚未加载则注入 `poki-sdk.js`，等待 `PokiSDK.init()`，上报 `gameLoadingFinished()`、`gameplayStart()` 和 `gameplayStop()`，并执行 `commercialBreak()` 与 `rewardedBreak()`（仅当 Promise 解析为 `true` 时发放奖励）。
  - **CrazyGames SDK v3（`CrazyGames.SDK`）**：若页面尚未加载则注入 `crazygames-sdk-v3.js`，等待 `SDK.init()`，支持 `LoadingStart`（`game.loadingStart()`）、`LoadingFinished`（`game.loadingStop()`）、`GameplayStart` / `GameplayStop`、`Happytime`（`game.happytime()`）、`ad.requestAd("midgame" | "rewarded", {adStarted, adFinished, adError})`，并通过 `addSettingsChangeListener` 遵循 `game.settings.muteAudio`（单独持有一个 `Bridge.SuspendAudio()`，避免广告结束后错误解除门户静音）。
- **广告间隔生命周期与安全性**：`Break` / `BreakAsync` 和 `Rewarded` / `RewardedAsync` 保证同一时间只运行一个广告间隔（重叠调用返回 `ErrPortalBusy`），严格按 `Pause` -> `Mute` -> `ResetInput` -> SDK 广告 -> `Unmute` -> `Resume` 顺序执行，用 `Timeout`（默认 10 秒）限制每次 SDK 调用（即使 SDK 永不回调也会超时恢复并返回 `ErrPortalTimeout`），并且**仅在**超时前收到供应商确认成功时才发放奖励。
- **与 HostBridge 协作**：向 `NewPortal` 传入 `Bridge: bridge` 与 `Actions: actions` 后，广告暂停与静音通过 `Bridge.HoldPause()` 和 `Bridge.SuspendAudio()` 组合，不覆盖游戏自身暂停或门户静音；`Bridge.Loaded()`、`GameplayStarted()` 与 `GameplayStopped()` 按 FIFO 顺序转发给门户 SDK；在 `cx.Cleanup` 或 `Portal.Close()` 时释放全部 JS 回调与监听器。完整接入示例见 [`examples/slidegem`](https://github.com/nsgo-dev/nsgo-game/tree/main/examples/slidegem)。
- **作为 `AdHost`**：`portal.AdHost(cx)` 把 [`Ads`](#小游戏广告) 的激励视频作为激励广告间隔、插屏作为商业广告间隔展示，让 Web 游戏在 Poki 和 CrazyGames 上同样获得展示 ID、插屏限频和 `ad_show` 统计。它的展示与门户共用同一时间只允许一个广告间隔的保护（`ErrPortalBusy`）和 `Timeout`，并在 `cx` 上执行 `done`；`Ads` 用同一套 `BreakHooks` 组合暂停游戏，所以请把 `Bridge` 与 `Actions` 传给 `NewAds`，而不是门户的广告间隔。横幅以及没有供应商的门户会以 `ErrAdUnavailable` 失败。

```go
bridge := hostbridge.Attach(cx, &loop, mixer)
portal, err := liveops.NewPortal(cx, liveops.PortalOptions{
	Config:  gameProject.Portal.EffectiveProvider(), // "auto"、"poki"、"crazygames" 或 "none"
	Bridge:  bridge,
	Actions: actions,
})

// 重新开始一局前触发插屏广告间隔：
portal.BreakAsync(cx, func(error) {
	restartRun()
})

// 自选激励视频复活：
portal.RewardedAsync(cx, func(granted bool, err error) {
	if err == nil && granted {
		revivePlayer()
	}
})
```

面向 Newgrounds 的 Web 游戏可在 `achievements.yaml` 中通过 `platforms.newgrounds` 与 `achievements.NewgroundsReporter` 接入勋章，在 `leaderboards.yaml` 中通过 `newgrounds` 与 `leaderboard.WithNewgrounds` 接入记分板，详见[成就](achievements.md#newgroundsio-勋章)与[排行榜](leaderboard.md#newgroundsio-记分板)。

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
```

`liveops` 为 NSGo 游戏提供与具体服务商无关的线上运营基础能力。它只依赖 Go 标准库、`github.com/nsgo-dev/nsgo-game` 和 NSGo 的公开 `core`、`cloud` API，不内置任何第三方崩溃上报、埋点分析、广告或支付 SDK。面向中国大陆发布时的首次启动隐私同意门控、无 Google Play 服务 Android 设备的自部署替代方案及规划中的防沉迷合规能力，详见[在中国大陆发布](shipping-china.md)。

## 范围决策（[#194](https://github.com/nsgo-dev/nsgo-game/issues/194)）

| 能力 | 状态 | 说明 |
| --- | --- | --- |
| **崩溃报告**（[#195](https://github.com/nsgo-dev/nsgo-game/issues/195)） | 纳入范围 | 与服务商无关的 panic 捕获，附带固定大小步长环形缓冲区、堆栈、元数据和可选状态快照。 |
| **统计分析**（[#198](https://github.com/nsgo-dev/nsgo-game/issues/198)） | 纳入范围 | 与服务商无关、严格以显式同意为前提的事件 API，同意状态保存在 `core.Storage`。未显式同意前不会发送也不会缓存任何事件。 |
| **云存档**（[#196](https://github.com/nsgo-dev/nsgo-game/issues/196)） | 纳入范围 | 与服务商无关的 `CloudSync` 接口、基于 NSGo `cloud` 包的 `PlatformCloud`（macOS/iOS 上的 iCloud、Android 上的 Google Play Games 存档服务以及 `nsgotest` 内存存储）、面向 Steam Auto-Cloud 及其他目录同步商店的 `DirCloud`、访问自部署 [cloudsave](cloudsave.md) 服务的 `CloudClient`（[#557](https://github.com/nsgo-dev/nsgo-game/issues/557)），以及 `CloudSyncer` 冲突解决（[#539](https://github.com/nsgo-dev/nsgo-game/issues/539)）。 |
| **应用内购买**（[#369](https://github.com/nsgo-dev/nsgo-game/issues/369)） | 纳入范围 | 基于 NSGo 购买服务的 `Purchases`：消耗型商品恰好一次入账到存档，解锁项与订阅来自商店权益，支持恢复购买、“询问后购买”和可选的服务器校验。 |
| **本地提醒**（[#1310](https://github.com/nsgo-dev/nsgo-game/issues/1310)） | 纳入范围 | 基于 NSGo `core.Scope.ShowNotification` 的 `Reminders`：带版本号的 YAML 声明（`RemindersConfig`）、仅在首次 `Schedule` 或显式 `RequestPermission` 时申请权限、持久化玩家开关、本地时间 `QuietHours` 免打扰时段，以及应用回到前台时的取消/重排/保留规则。 |
| **商店评分提示**（[#1767](https://github.com/nsgo-dev/nsgo-game/issues/1767)） | 纳入范围 | 基于 `core.Storage` 与 `core.Scope.RequestReview` 的 `ReviewPrompt`：按会话数、距首次启动天数、正向时刻、冷却期和每个版本最多一次的策略控制商店评分请求，负向时刻后在本会话内抑制提示，状态损坏或平台不支持时默认关闭。 |
| **分享卡片与邀请**（[#1738](https://github.com/nsgo-dev/nsgo-game/issues/1738)） | 纳入范围 | 基于 `ShareHost` 接口的 `Invites`：有界规范 `key=value&…` 负载、可选 HMAC-SHA256 签名校验、冷启动与运行期重入各至多一次投递、原生/Web 适配器 `PlatformShareHost`、小游戏适配器 `MiniGameShareHost`（等待 [nsgo#2672](https://github.com/nsgo-dev/nsgo/issues/2672)）以及 5:4 画面截图助手。 |
| **远程推送**（[#1310](https://github.com/nsgo-dev/nsgo-game/issues/1310)） | 等待上游 | 等待 NSGo 落地远程推送（[nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59)）并确定开放设计决策（[nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)）。在此之前，远程推送在所有平台上均不可用。 |
| **小游戏广告**（[#1739](https://github.com/nsgo-dev/nsgo-game/issues/1739)） | 纳入范围 | 基于宿主 `AdHost` 的 `Ads`：仅在视频完整播放时发放奖励且每次展示至多一次，区分无填充与失败结果，同一时间只展示一个广告，插屏广告遵守会话上限、最小间隔与 `Disabled` 条件，在 `ads.yaml` 中按平台声明广告单元 ID 与横幅位置尺寸，支持横幅的展示（`ShowBanner` / `ShowBannerAt`）与隐藏，并提供暂停与输入重置钩子。`MiniGameAdHost` 通过 `MiniGameAdDriver` 驱动微信与抖音的广告对象，由 `NewMiniProgramAdDriver` 接入 NSGo 的 `miniprogram` 包。 |
| **Web 门户 SDK**（[#1766](https://github.com/nsgo-dev/nsgo-game/issues/1766)） | 纳入范围 | 基于 `hostbridge.Bridge`（#1486）和 `input.Actions` 的 `Portal` 与 `NewPortal`：在 `js/wasm` 上绑定 Poki（`PokiSDK`）和 CrazyGames SDK v3（`CrazyGames.SDK`），支持脚本加载、`game.yaml` 或宿主检测、`muteAudio`、防重叠且带超时恢复的插屏/激励广告间隔，以及非 Web 目标的空操作 `PortalNone`。 |
| **墙上时钟计划**（[#1333](https://github.com/nsgo-dev/nsgo-game/issues/1333)） | 纳入范围 | 不依赖 NSGo 的 `pkg/online/liveops/schedule`：基于 IANA 时区（除 Android 外内置 `time/tzdata`，Android 读取系统时区数据）与调用方提供的服务端时间计算日/周/月重置周期和半开区间 `[start, end)` 活动窗口。 |
| **签名远程配置与 A/B 实验**（[#1645](https://github.com/nsgo-dev/nsgo-game/issues/1645)） | 纳入范围 | 不依赖 NSGo 的 `pkg/online/liveops/remoteconfig`（`remoteconfig.yaml`、Ed25519 签名与验签、确定性分桶求值器、支持热重载的 `GET /v1/config` 服务），配合客户端 `liveops.RemoteConfig`（ETag 缓存、`Activate` 隔离、强制更新 `minAppVersion`、受同意门控的曝光事件）和 `game remoteconfig check\|sign\|diff\|keygen`。 |
| **原生广告 SDK**（[#199](https://github.com/nsgo-dev/nsgo-game/issues/199)） | 不纳入核心层 | 广告网络（AdMob、AppLovin 等）依赖专有原生 SDK，并伴随繁重的商店政策与隐私合规义务，不放入核心 `game` 模块；需要的游戏可直接通过 NSGo 嵌入原生 SDK 视图。 |

## 崩溃报告

`CrashReporter` 用预分配的环形缓冲区保存最近若干次模拟步长（`DefaultHistorySize` = 120，稳态零堆分配），并为 `gameloop.Loop` 回调或任意函数提供 panic 防护。

- `RecordStep(dt, summary)` 与 `RecordStepData(dt, summary, data)` 向环形缓冲区追加一条 `StepRecord` 并返回单调递增的步数。
- `WrapLoop(l)` 返回带防护的 `*gameloop.Loop`；`GuardLoop(l)` 原地包装 `l.Update` 和 `l.Draw`。如果 `Update` 在单步内未自行调用 `RecordStep`，防护层会自动记录一条 `"update"` 步长（包含触发 panic 的那一步）。
- `RunSafe(fn)` 防护任意回调并报告是否发生 panic。
- 发生 panic 时，报告器构造可 JSON 序列化的 `CrashReport`（包含 `Timestamp`、`Panic`、`Message`、`Stack`、`Step`、按时间从旧到新排列的 `LastSteps`、来自 `CaptureState` 的可选 `State`、`Metadata` 副本、来自 `LogRing` 的发布安全 `Logs`、`Environment` 硬件/构建/GPU 适配器信息，以及可选的滚动 `ReplayTail`），并交给 `Reporter`。
- 需要上报后继续抛出 panic 时，可设置 `Rethrow: true`。
- 将 `QueueDir` 设为私有数据目录路径，可在 `Reporter` 运行前原子地保存每份恢复的报告。`LoadQueuedReports` 按文件名字典序读取有效 JSON，损坏文件会跳过，留给下一次上传尝试。
- `CrashReport.Fingerprint()` 会从堆栈中移除运行时地址、goroutine 编号和源代码行号，并返回稳定的 `sha256:` 分组键。
- `crashreport.ScrubPII`（以及 `liveops.ScrubCrashReport`）会脱敏 `Message`、`Panic`、`Stack`、`Logs`、`LastSteps`、`Metadata`、`State`、`Environment` 和 `ReplayTail` 中的 macOS/Linux/Windows 用户主目录路径、邮箱地址、Bearer/认证/API 令牌，以及匹配 `analytics.IsForbiddenKey` 的元数据键，同时保持 `Fingerprint()` 稳定不变。
- `CrashUploader` 只有在同意回调允许崩溃报告用途后才会发送队列。上传前会调用 `Scrub`（未设置时默认运行 `crashreport.ScrubPII`），成功后删除文件；上传失败会保留剩余队列，供下次启动重试。
- `NewLogRing`、`CollectEnvironment` 和 `NewReplayTailRecorder` 在 `-tags release` 下同样可用（不像 `pkg/tooling/gamedebug` 在发布构建中会被编译移除）。`ExportCrashBundle` 会无条件脱敏并导出字节确定性的离线 `.zip` 诊断包（`crash.yaml`、`logs.txt`、`replay.yaml`、`stack.txt`），且不修改调用方的报告对象。
- `CrashReport`、`StepRecord`、`LogLine`、`LogRing`、`GPUAdapter` 和 `Environment` 是 `pkg/online/liveops/crashreport` 中类型的别名；该包不依赖任何 NSGo 包，因此无头专用服务器也能构造同样的报告结构（`gameserver.Panic.Report`，见[服务器指南](gameserver.md#停止)）。已有代码无需改动。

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

### 崩溃指纹

`liveops.CrashReport.Fingerprint()` 返回稳定的 SHA-256 分组键，来自堆栈顶部的应用帧。它忽略文件路径、行号、goroutine ID 和 runtime 帧，因此移动代码行或在另一个 goroutine 中恢复同一个 panic 时仍使用相同的分组键。上传报告时应一并发送指纹，同时保留完整堆栈用于诊断。

## 统计分析

`Analytics` 要求玩家显式同意（`ConsentGranted`）后才分发任何事件，且不内置任何第三方埋点 SDK。

- 同意状态为 `ConsentUnknown`（默认）、`ConsentDenied` 和 `ConsentGranted`。
- `NewAnalytics(store, key, provider)` 把同意状态持久化到 `core.Storage` 的 `key` 下（为空时使用 `DefaultConsentKey`）；缺失或无法识别的值一律按默认关闭处理（`ConsentUnknown`）。`NewMemoryAnalytics(provider)` 仅在内存中保存状态。
- 处于 `ConsentUnknown` 或 `ConsentDenied` 时，`Track(name, props)` 直接丢弃事件并返回 `false`，绝不发送，也不缓存供后续补发。
- 处于 `ConsentGranted` 时，`Track` 对 `props` 做防御性拷贝，并通过 `AnalyticsProvider.Send` 分发 `Event`（`analytics.Event` 的类型别名）。
- 调用 `SetConsent(ConsentDenied)` 撤回同意后，所有后续 `Track` 和 `Flush` 调用会立即停止。
- 需要缓冲的提供方可以实现 `ConsentRevoker.Purge`；撤回或清除同意后，存储的状态更新完成即调用一次该方法，先丢弃队列中的事件再进行后续投递。

```go
analytics := liveops.NewAnalytics(cx.Storage(), "liveops.consent", myProvider)
analytics.SetClock(cx.Now)

// 未显式同意前直接丢弃：
analytics.Track("app_open", nil) // 返回 false，发送 0 条事件

// 玩家同意后：
_ = analytics.SetConsent(liveops.ConsentGranted)
analytics.Track("level_complete", map[string]any{"level": 1})
```

### 持久化分析批次与会话上下文（[#1646](https://github.com/nsgo-dev/nsgo-game/issues/1646)）

`liveops.NewBatchProviderWithOptions` 提供离线持久化、不阻塞主线程的 `BatchProvider`，底层使用数据目录中有边界的 JSON Lines 队列文件与版本化 JSON 状态文件（`<queue>.state.json`）：

- **绝不阻塞 `Track`**：`Send` 校验事件后将其推入有界通道，在调用方 goroutine 上不执行任何磁盘或网络 I/O。单一后台工作 goroutine 按批落盘，超出 `MaxBytes`（默认 1 MiB）或 `MaxAge`（默认 7 天）时优先丢弃最旧的完整事件，并按 `MaxBatchEvents`（默认 100）在后台通过带抖动的指数退避（`InitialBackoff`、`MaxBackoff`、`JitterFraction`）重试上传。
- **会话与安装上下文**：每条排队 `Event` 自动填充随机 `install` ID、`session` ID（切后台或空闲超过 `SessionTimeout`，默认 30 分钟后轮换）、跨重启持久化的单调递增序号 `seq`，以及 `app_version`、`platform` 和 `locale`。
- **切后台刷新与生命周期**：可直接调用 `OnBackground()` / `OnForeground()`，或用 `AttachLifecycle(cx)` 绑定 NSGo 生命周期，使应用进入后台时异步刷新队列、超时返回前台后开启新会话。退出时调用 `Close()` 将内存缓冲全部落盘，确保队列跨重启不丢失。
- **撤回同意即清除并轮换 ID**：调用 `Purge()`（`Analytics` 撤回同意时自动调用）会清空内存通道、删除队列与状态文件、重置 `seq` 为 0 并轮换 `install` ID。
- **属性校验与禁止键名**：`BatchProvider` 与收集器仅接受大小受限的有限 JSON 标量（`nil`、`bool`、整数、有限浮点数、字符串，由 `analytics.Limits` 控制），拒绝嵌套对象、数组、非有限浮点数以及个人信息/自由文本键名（`analytics.ForbiddenKeys()`：`access_token`、`address`、`bio`、`card_number`、`chat`、`comment`、`credit_card`、`e_mail`、`email`、`first_name`、`free_text`、`full_name`、`ip`、`ip_address`、`last_name`、`message`、`mobile`、`notes`、`passwd`、`password`、`phone`、`phone_number`、`real_name`、`refresh_token`、`secret`、`ssn`、`street_address`、`token`、`user_input`）。

```go
provider, err := liveops.NewBatchProviderWithOptions(liveops.BatchOptions{
	Path:       filepath.Join(cx.DataDir(), "analytics.jsonl"),
	Endpoint:   "https://analytics.example.com/v1/events",
	Token:      currentAccessToken, // 可选；为空时匿名上报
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

不需要后台工作线程的极简同步队列仍可使用 `liveops.NewBatchProvider(path, maxBytes, sink)`。

### 自部署收集器、Sink 与事件目录（`pkg/online/liveops/analytics`）

不希望引入第三方 SDK 的游戏可独立运行 `apps/analyticsd`，或将 `analytics.Service.Handler()` 挂载到 `pkg/online/backend`（`backend.Mount("/analytics", svc.Handler())`）。`pkg/online/liveops/analytics` 不依赖 NSGo 或任何 SQL 驱动：

- **HTTP 上报契约**：
  - `POST /v1/events` 接受 `Content-Encoding: gzip`（`analytics.NewHTTPSink` 与 `BatchOptions.Endpoint` 的默认编码）或纯文本 JSON Lines 批次，并限制解压后的最大字节数 `MaxBatchBytes`。除非配置 `RequireAuth: true`，否则 `Authorization: Bearer <token>` 为可选项；一旦携带 token，则严格通过 `authtoken.Verifier` 校验（非法、过期或 audience 不符返回 401）。重试批次按 `(install, seq)` 幂等去重。
  - `POST /v1/properties` 必须携带有效账号 token，将校验通过的 JSON 标量属性合并到账号画像并维护 `first_seen` 与 `last_seen`。
- **版本化 YAML 事件目录**：`analytics.ParseCatalog` / `EncodeCatalog` 解析 `version: 1` 事件目录，配置 `unknownEvents`（`accept` 或 `refuse`）、全局大小上限及各事件的属性类型（`string`、`number`、`bool`、`any`）、必填项与 `maxLength`。
- **可插拔 `analytics.Sink` 后端**：
  - `analytics.OpenFileSink` 按 UTC 日期写出 `<yyyy-mm-dd>.jsonl` 文件（支持 `Retain` 天数清理与 `Sync` 刷盘）、跨重启持久化 `(install, seq)` 去重并原子维护 `profiles.json`，便于导入任意数据仓库。
  - `pkg/online/liveops/analytics/pgstore`（`pgstore.Open(ctx, dsn)`）将事件存入单张 PostgreSQL 表（`analytics_events`，`properties` 列为 `JSONB`，并通过 `(install_id, seq)` 部分唯一索引实现去重），在 `analytics_profiles` 表中以原子 `JSONB` 合并维护 `first_seen`、`last_seen` 与自定义属性。
  - `analytics.NewMemorySink` 提供用于测试的内存 Sink。
- **服务端事件、账号属性与派生会话**：服务端代码（对局结果、发货购买等）通过同一 `Service.Emit(ctx, account, ev)` 路径上报，并通过 `Service.UpdateProperties(ctx, account, props)` / `Service.Profile(ctx, account)` 维护面向受众分群的账号属性。`analytics.DeriveSessions` 与 `analytics.DeriveSessionEvents` 直接从事件 `session` ID 推导 `session_start` 和 `session_end`（含 `duration_ms` 与 `event_count`），不依赖易被系统杀死的客户端退出回调。

```sh
analyticsd init  -config analytics.yaml -catalog catalog.yaml
analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -data events -addr :8083
ANALYTICS_POSTGRES_DSN=postgres://... analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -addr :8083
```

### 加载漏斗（[#1487](https://github.com/nsgo-dev/nsgo-game/issues/1487)）

`liveops.LoadFunnel` 记录 Web 与原生端从页面打开、`.wasm` 下载与编译到首个可游玩画面的完整启动过程，并在获得同意后通过 `Analytics` 为每次会话**至多发送一条** `load` 事件：

- **规范阶段（确定性顺序）**：`LoadStagePageOpen`（`"page_open"`）、`LoadStageDownloadStart`（`"download_start"`）、`LoadStageDownloadEnd`（`"download_end"`）、`LoadStageCompileEnd`（`"compile_end"`）、`LoadStageGoStart`（`"go_start"`）、`LoadStageFirstUpdate`（`"first_update"`）、`LoadStageFirstFrame`（`"first_frame"`）、`LoadStageFirstAssetGroup`（`"first_asset_group"`）与 `LoadStagePlayable`（`"playable"`）。
- **加载器阶段与宿主桥接**：在 NSGo 直接向 Go 上报加载器计时（[nsgo#2688](https://github.com/nsgo-dev/nsgo/issues/2688)）之前，可通过 `MarkLoader(stage, elapsedMs)` 传入相对于导航起点的毫秒时间戳，或调用 `AttachHost(cx)` 监听 Web 宿主模块通过 `player.hostEvent` 发送的 `HostEventLoadStage`（`"loadStage"`）事件（[#1486](https://github.com/nsgo-dev/nsgo-game/issues/1486)）。`AttachHost(cx)` 还会监听 `cx.Env().Lifecycle()`，若加载期间应用切到后台则自动将 `page_hidden` 锁存为 `true`。
- **启动里程碑与环境元数据**：可通过 `RecordStartup(LoadStartup{...})`（开发与发布构建均可用）或 `SyncStartup()`（读取开发态启动计时器，`-tags release` 下为空操作）导入 Go 侧启动里程碑（[#1625](https://github.com/nsgo-dev/nsgo-game/issues/1625)），并用 `SetBytes`、`SetGPUBackend`、`SetPageHidden`（`Finish` 前一旦为 `true` 即锁存）及 `SetFirstAssetGroupDuration` 记录环境信息。
- **非负单调计时与格式校验**：忽略非有限（`NaN`/`Inf`）或溢出的加载器时间戳，负值钳制为 `0`，规范阶段按单调非递减钳制，重复标记保留首次有效值。所有属性均为扁平 JSON 标量，直接通过 `BatchProvider`（[#1646](https://github.com/nsgo-dev/nsgo-game/issues/1646)）与 `apps/analyticsd` 校验。
- **严格的同意边界**：**在获得分析同意前，Go 侧绝不发送任何数据。**若在 `ConsentUnknown` 状态下调用 `Finish()`，漏斗会冻结阶段数据并仅暂存于内存；玩家同意后自动刷新发送该条 `load` 事件（若同意状态由外部写入存储，可调用 `Flush()`）；若玩家拒绝或撤回同意（含 GPC 与 `AgeGate` 儿童模式），暂存数据会立即丢弃，绝不补发。

| 属性 | 类型 | 含义 |
| --- | --- | --- |
| `<stage>_ms` | `int64` | 从漏斗起点（Web 为 `page_open`，原生为首个 Go 标记）到各已记录阶段的耗时（毫秒）。 |
| `download_ms` | `int64` | `download_end_ms - download_start_ms`（两个阶段均记录时输出）。 |
| `compile_ms` | `int64` | `compile_end_ms - download_end_ms`（两个阶段均记录时输出）。 |
| `go_boot_ms` | `int64` | `go_start_ms - compile_end_ms`（两个阶段均记录时输出）。 |
| `first_asset_group_load_ms` | `int64` | 首个 `assets.Group` 的加载时长（通过 `RecordStartup`、`SyncStartup` 或 `SetFirstAssetGroupDuration` 提供时输出）。 |
| `total_ms` | `int64` | 从漏斗起点到 `playable` 的总耗时（毫秒）。 |
| `bytes` | `int64` | 启动阶段下载的模块/资源总字节数（为 0 时省略）。 |
| `gpu_backend` | `string` | 实际 GPU 后端名称，如 `"webgpu"`、`"webgl2"`、`"metal"`、`"vulkan"`（为空时省略）。 |
| `page_hidden` | `bool` | 在 `Finish()` 之前的任意时刻页面或应用是否曾处于隐藏/后台状态（便于过滤浏览器后台限速样本）。 |
| `stage_order` | `string` | 本次会话已到达阶段的逗号分隔规范列表。 |

```go
funnel := liveops.NewLoadFunnel(an)
funnel.SetClock(cx.Now)
funnel.AttachHost(cx) // 接收 "loadStage" 宿主事件并监听切后台状态
funnel.SetGPUBackend("webgpu")

// 首个可游玩场景就绪时：
funnel.SyncStartup() // 发布构建中可改用 funnel.RecordStartup(...)
funnel.Finish()      // 已同意则发送一次；未决定则仅暂存内存等待同意结果
```

**宿主模块示例（统计 Go 启动前的流失）。** 在 `.wasm` 下载或编译期间关闭标签页的玩家不会运行任何 Go 代码，因此 Go 侧无法统计这部分流失。可在 `nsgo.yaml` 中用 `web.host` 指向如下 JavaScript 宿主模块：它将加载器里程碑通过 `player.hostEvent("loadStage", ...)` 传给 `LoadFunnel`，并在玩家于游戏上报 `"loaded"` 前离开页面时可选地发送匿名 `pagehide` 信标：

> **同意合规说明：** 在玩家授予分析同意前，Go 侧发送 **0** 条加载漏斗事件。下方可选的 `pagehide` 信标**不包含任何用户、安装、设备或会话标识符**——仅发送离开前到达的最后阶段名与页面是否隐藏——供隐私与同意政策允许无标识聚合流失计数的作者使用。如果你的政策要求连匿名聚合计数也须先获同意，请将 `abandonURL` 保持为空。

```js
// web/host.js：向 liveops.LoadFunnel 转发加载器阶段，并可选地在不含任何用户或会话标识的前提下统计加载流失。
const abandonURL = "" // 仅在隐私与同意政策允许匿名聚合计数时配置，例如 "/metrics/load-abandon"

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

// 统计在游戏加载完成前离开页面的玩家，不携带任何用户、安装、设备或会话标识。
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

## 隐私与同意（[#1647](https://github.com/nsgo-dev/nsgo-game/issues/1647)）

`liveops.Consent` 是基于 `core.Storage`（或任意 `ConsentStorage` 文本适配器）的共享按用途同意管理器，以带严格校验的版本化 JSON 文本持久化（默认键 `DefaultConsentManagerKey` = `"liveops.consent"`）。统计分析、崩溃诊断和游戏自定义功能均可共用同一个管理器，让玩家能够分别授权——例如允许崩溃诊断，同时拒绝统计分析。

- **声明用途**：内置用途为 `AnalyticsPurpose`（`"analytics"`）、`CrashPurpose`（`"crash"`）、`PersonalizationPurpose`（`"personalization"`）和 `MarketingPurpose`（`"marketing"`），由 `DefaultPurposes()` 返回。可通过 `ConsentOptions.Purposes` 裁剪或追加游戏自定义的 `PurposeSpec`；未声明的用途一律按安全关闭（拒绝）处理。
- **同意记录与严格解码**：每个用途保存一条 `ConsentRecord`，包含选择 `Choice`（`UnknownChoice`、`GrantedChoice`、`DeniedChoice`，编码为 `"unknown"`、`"granted"`、`"denied"`）、UTC 时间戳 `At`、隐私政策版本 `Policy` 以及来源 `Source`（`ConsentSourcePrompt`、`ConsentSourceSettings`、`ConsentSourceDefault`、`ConsentSourceGPC`、`ConsentSourceMigration`）。损坏的 JSON、未知字段、尾随数据、不支持的版本号或无法识别的取值在所有模式下都会安全关闭，且不会静默覆盖原数据，直到玩家重新保存有效选择。
- **合规模式、政策版本更新与 Global Privacy Control**：
  - `OptIn`（默认）在玩家显式同意前拒绝收集，适用于 GDPR、英国 GDPR、ePrivacy 与 LGPD。
  - `OptOut` 在玩家拒绝或退出前允许收集，适用于 CCPA/CPRA。当浏览器发送 Global Privacy Control（`navigator.globalPrivacyControl`）信号时，设置 `ConsentOptions.GPC: true`（或调用 `ApplyGPC()`）会将所有标记 `RespectsGPC` 的用途记录为 `ConsentSourceGPC` 退出。
  - 递增 `ConsentOptions.Policy` 会使旧版本政策下的回答失效：`RequiresPrompt(p)`、`RequiresPromptForPolicy(v)` 与 `NeedsPrompt()` 返回 `true`，而 `Record(p)` 仍保留上次授权的时间戳和政策版本供设置页展示。
- **兼容迁移旧版分析同意**：当管理器存储键不存在（或该键保存着旧版裸字符串 `"granted"`/`"denied"`）时，`NewConsentWithOptions` 会自动把 `DefaultConsentKey`（`"liveops.analytics.consent"`）中的旧值迁移到 `AnalyticsPurpose`（来源记为 `ConsentSourceMigration`）。无法识别的旧值会安全关闭。
- **`Analytics` 与 `CrashReporter` 共享门控**：
  - `NewAnalyticsWithConsent(consent, purpose, provider)` 按 `consent.Allowed(purpose)`（默认 `AnalyticsPurpose`）门控 `Track` 和 `Flush`，并在通过 `SetConsent`、`consent.Set`、`DenyAll` 或 `ApplyGPC` 撤销同意时调用 `ConsentRevoker.Purge()`。原有的 `NewAnalytics(store, key, provider)` 保持兼容并映射到 `AnalyticsPurpose`。
  - 配置 `CrashOptions.Consent`（及可选 `ConsentPurpose`，默认 `CrashPurpose`）即可门控 `CrashReporter`：panic 依然会被恢复（`Rethrow` 为 true 时照常重新抛出），但在未获同意时不会调用 `CaptureState`，不会写入 `QueueDir`，也不会回调 `Reporter`。`CrashUploader.Consent` 可直接绑定为 `func() bool { return consent.Allowed(liveops.CrashPurpose) }`。
- **同意弹窗与设置分区（`gameui`）**：
  - `gameui.NewConsentScreen` 根据 `consent.Purposes()` 自动生成首次启动与政策变更同意弹窗，提供同等醒目的 **Reject all**、**Save choices** 与 **Accept all** 操作、可选 GPC 提示横幅，并通过 `View(cx)` 在保存后自动隐藏。
  - `gameui.NewConsentSettingsSection` 提供可嵌入设置界面的隐私分区（原生界面用 `View(cx)`，纯画布菜单用 `Widgets()` 生成 `*gameui.VBox`），展示每个用途上次记录的时间、政策版本与来源，并以 `ConsentSourceSettings` 保存修改。
  - 二者均通过 `*l10n.Catalog` 本地化全部文案（`privacy.consent.*`、`privacy.settings.*`、`privacy.purpose.<id>.{title,description}`），支持通过 `*gameui.Theme` 调整样式，也可直接调用 `Consent` 方法自行替换界面。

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

### 用途与商店隐私声明对照

在 App Store Connect 与 Google Play 提交审核时，只声明游戏实际收集的用途，并将各用途与隐私政策说明保持一致：

| `liveops.Purpose` | 常见收集数据 | Apple 隐私清单（`PrivacyInfo.xcprivacy`） | Google Play 数据安全表单（Data safety） |
| --- | --- | --- | --- |
| `AnalyticsPurpose`（`"analytics"`） | 关卡进度、会话时长、加载漏斗耗时、功能使用情况 | `NSPrivacyCollectedDataTypeProductInteraction` / `NSPrivacyCollectedDataTypePerformanceData` · 用途：`NSPrivacyCollectedDataTypePurposeAnalytics` | **应用活动**（应用交互）与**应用信息和性能**（其他应用性能数据）· 用途：**分析** |
| `CrashPurpose`（`"crash"`） | 堆栈跟踪、步长环形缓冲区、设备/构建元数据、可选 `CaptureState` 快照 | `NSPrivacyCollectedDataTypeCrashData` · 用途：`NSPrivacyCollectedDataTypePurposeAppFunctionality` 或 `Analytics`（避免在 `CaptureState` 中夹带个人信息或按实声明） | **应用信息和性能**（崩溃日志、诊断信息）· 用途：**分析** / **应用功能** |
| `PersonalizationPurpose`（`"personalization"`） | 玩家分群、优惠偏好、玩法画像 | `NSPrivacyCollectedDataTypeProductInteraction` / `NSPrivacyCollectedDataTypeOtherUsageData` · 用途：`NSPrivacyCollectedDataTypePurposeProductPersonalization` | **应用活动**（应用内搜索/交互）· 用途：**个性化** |
| `MarketingPurpose`（`"marketing"`） | 渠道归因、邀请码、促销活动转化、第三方共享 | `NSPrivacyCollectedDataTypeAdvertisingData` · 用途：`NSPrivacyCollectedDataTypePurposeThirdPartyAdvertising` 或 `DeveloperAdvertising`（跨应用/网站追踪时设置 `NSPrivacyTracking: true`） | **设备或其他 ID** / **应用活动** · 用途：**广告或营销**（发往第三方时勾选**已共享**） |

Apple 的应用跟踪透明度（ATT）弹窗独立于应用内同意管理器，仍在等待 NSGo 平台 API；在 Apple 要求请求 ATT 的场景下，未完成 ATT 授权前不应开启跨应用追踪。

### 年龄门与儿童模式

`liveops.AgeGate` 与 `gameui.AgeGateScreen`、`gameui.ParentalGate` 为所有线上运营能力提供面向 COPPA、GDPR 第 8 条、Apple 儿童类别（审核指南 1.3）与 Google Play 家庭政策的统一合规控制（[#1648](https://github.com/nsgo-dev/nsgo-game/issues/1648)）：

- **中性年龄门与仅保存年龄段**：`NewAgeGateWithOptions` 只将推导出的 `AgeBand`（`Under13`、`Age13To15`、`Age16To17`、`Adult`）及回答时的 UTC 时间戳 `asked_at` 以严格版本化 JSON 文本（`AgeRecordVersion = 1`）保存在 `core.Storage`（或任意 `AgeStorage` 适配器）的 `Key` 下（默认 `DefaultAgeGateKey` = `"age_gate"`）。`SetBirthDate` 与 `AgeBandForBirthDate` 计算年龄段后立即丢弃出生日期。未回答、内容损坏、含未知字段或不支持版本号的记录一律安全关闭为 `ChildMode() == true`，且不覆写原存储。
- **按地区配置数字同意年龄与强制儿童模式**：可通过 `AgeGateOptions.Region`（ISO 3166-1 两位国家/地区代码，内置 `DefaultRegionConsentAges()`：美国 COPPA/英国 13 岁、GDPR 第 8 条各成员国 13–16 岁，可通过 `RegionConsentAges` 覆盖）、`ConsentAge` 或面向儿童类别应用的 `ForceChildMode: true` 控制儿童模式边界。由于只保存年龄段，下界低于地区数字同意年龄的年龄段（例如在同意年龄为 14、15 或 16 岁的地区处于 `13to15`）一律安全关闭为儿童模式。
- **平台年龄信号钩子**：通过 `AgeGateOptions.PlatformSignal`（或直接调用 `ApplyPlatformSignal` / `SyncPlatformSignal`）对接 NSGo 未来暴露的 Apple Declared Age Range 或 Google Play Age Signals；跨越年龄段边界的区间按区间下界安全关闭，平台未提供信号时回退展示 `gameui.AgeGateScreen`。
- **线上运营全链路 `ChildMode` 自动门控**：
  - `Consent`（`ConsentOptions.AgeGate`）：在所有模式（含 `OptOut` 及先前已同意的记录）下拒绝 `AnalyticsPurpose`、`PersonalizationPurpose` 与 `MarketingPurpose`，尝试授权返回 `ErrChildModeRestricted`，并通知监听器让 `Analytics` 立即清除缓冲事件。
  - `BatchProvider`（`BatchOptions.AgeGate` / `SetAgeGate`）：儿童模式下不发送任何数据（`Send` 返回 `ErrChildModeRestricted`，`Flush` 与后台上传为空操作，不生成持久 `install` ID，切入儿童模式时立即清除队列与状态文件）。
  - `CrashReporter`（`CrashOptions.AgeGate` 或通过 `ConsentOptions.AgeGate` 自动生效）与 `CrashUploader`（`CrashUploader.AgeGate`）：儿童模式下绝不调用 `CaptureState`，并丢弃 `CrashReport.State` 状态快照。
  - `Account`（`AccountOptions.AgeGate`）：仅允许创建无邮箱游客账号（`CreateGuest` 与 `AutoGuest` `Token` 正常工作且邮箱为空；`Register`、`SignInEmail` 与 `LinkEmail` 返回 `ErrChildModeRestricted`；`SignInWithApple` 与 `LinkWithApple` 自动清空 `Email` 与 `FullName` 权限）。
- **面向购买与外部链接的家长门**：
  - `gameui.NewAgeGateScreen` 提供中性年龄段选择（`AgeGateModeBands`）或空白出生日期输入（`AgeGateModeBirthDate`），无预填值，也无任何倾向性提示。
  - `gameui.NewParentalGate` 展示面向成人的两步多位数算术文字指令与数字键盘，答错后立即刷新题目且超过 `MaxAttempts`（默认 3 次）即安全失败关闭。将 `parentalGate.Ask` 直接传入 `PurchasesOptions.ParentalGate` 与 `liveops.OpenURL(cx, url, ageGate, parentalGate.Ask, done)`：儿童模式开启时，未配置家长门的 `Purchases.Buy` / `BuyOffer` 会直接返回 `ErrParentalGateRequired`，家长门未通过返回 `ErrParentalGateFailed`，`liveops.OpenURL` 也会在通过家长门前拒绝打开外链。

```go
ageGate := liveops.NewAgeGateWithOptions(liveops.AgeGateOptions{
	Storage: cx.Storage(),
	Region:  "US", // COPPA 13 岁；GDPR 第 8 条地区可设 "DE"（16）、"FR"（15）等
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

// 儿童模式下打开外部链接前自动经过家长门校验：
liveops.OpenURL(cx, "https://example.com/privacy", ageGate, parental.Ask, nil)
```

## 云存档

`CloudSync` 定义了与服务商无关的存档槽位接口（`Load`、`Save`、`Delete`、`List`，以及 `ErrSlotNotFound`、`ErrCloudUnavailable`、`ErrCloudConflict`、`ErrSlotTooLarge` 和 `ErrTooManySlots` 哨兵错误）。`ConditionalCloudSync` 增加了 `SaveIf` 和 `DeleteIf`，它们只在槽位仍保存着调用方读到的负载（以 `PayloadHash` 标识）时才写入。

三个内置适配器在同一个 `CloudSync` 接口背后工作：

| 适配器 | 服务 / 目标平台 | 说明 |
| --- | --- | --- |
| `PlatformCloud` | **iCloud**（macOS、iOS、iPadOS、tvOS）、**Google Play Games 存档服务**（Android）、`nsgotest` 隔离内存存储 | 基于 `github.com/nsgo-dev/nsgo/cloud`。在 Windows、Linux、Web 或未登录/缺少权限时返回 `ErrCloudUnavailable`，绝不悄悄丢弃写入。 |
| `DirCloud` | **Steam Auto-Cloud** 及其他按目录同步的桌面商店（Windows、Linux、macOS） | 实现 `ConditionalCloudSync`，将每个槽位原子写入同步目录中的 `<slot>.json` 文件（例如 `filepath.Join(cx.DataDir(), "cloud")`）。 |
| `CloudClient` | 自部署 [cloudsave](cloudsave.md) 服务（[#557](https://github.com/nsgo-dev/nsgo-game/issues/557)）（含 Web 在内的全部平台） | 经 HTTPS 访问的 `ConditionalCloudSync`，通过[账号服务](accounts.md)登录，支持大小上限和历史版本（`Versions`、`LoadVersion`、`Restore`、`Purge`）。 |

游戏也可以针对自有后端或内存测试替身实现 `CloudSync`。

### 平台云存档：iCloud、Play Games 与 Steam Cloud（[#196](https://github.com/nsgo-dev/nsgo-game/issues/196)）

`PlatformCloud` 通过 NSGo 的 `cloud` 文件/快照 API，把每个存档槽位存为 `<Prefix><slot>.json`（默认 `DefaultCloudPrefix` = `"save."`，例如 `save.main.json`）。扁平的点分隔文件名不含路径分隔符，因此 Apple iCloud 通用容器和 Google Play Games `SnapshotsClient` 都能接受，同时把存档槽位与容器中的其他文件隔离开来。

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

// 另一台设备更新槽位时重新同步：
pc.WatchChanges(func(ev liveops.CloudChange) {
	syncer.SyncAsync(cx, ctx, func(res liveops.SyncResult, err error) { /* 更新界面 */ })
})

// 平台报告 iCloud / Play Games 原生文件冲突时予以解决：
pc.OnConflict(func(c liveops.PlatformConflict) {
	chosen := c.Remote
	if c.LocalTime.After(c.RemoteTime) {
		chosen = c.Local
	}
	_ = c.Resolve(chosen)
})
```

- `CloudProviderFor(env)` 与 `pc.Provider()` 报告目标平台内置的云存档服务（`CloudProviderICloud`、`CloudProviderPlayGames`、`CloudProviderNone`；`CloudProviderSteam` 表示 Steam Auto-Cloud）；当 `env` 为 nil 或 `env.Simulated()` 为 true（例如运行在 iOS/Android 上的小程序，或带 `--nsgo-os` 的 Web 构建）时返回 `CloudProviderNone`，不会报告 iCloud 或 Play Games。`pc.Available()` 以响应式方式读取 `cx.Env().CanUseCloudStorage()`（且在 `Simulated()` 为 true 时返回 false），便于界面随 iCloud 或 Play Games 可用性变化而更新。
- 在真实的 Apple 和 Android 设备上，NSGo `cloud` 会通过 `cx.Post` 在引擎 goroutine 上派发回调，因此请通过 `CloudSyncer.SyncAsync` 运行 `PlatformCloud` 同步（或在引擎 goroutine 之外调用 `PlatformCloud`），避免同步 `Sync` 阻塞引擎 goroutine。`SyncAsync`、`SyncSlotAsync` 和 `ResolveAsync` 在工作 goroutine 上执行云端 I/O，同时把 `Local`、`State`、`Summarize`、`Now` 和 `Ask` 调度回 `cx` 的引擎 goroutine，按顺序串行化并发调用，并在云端读取期间本地有新存档写入时拒绝覆盖（`ErrConflictChanged`）。
- 在 macOS 和 iOS 上，需在 `nsgo.yaml` 的 `cloud:` 下声明 iCloud 权限（`kv_store` / `containers: [iCloud.com.example.myapp]`）；Mac App Store 构建需要带对应权限的描述文件，否则 iCloud 会返回 `ErrCloudUnavailable`。
- 当 iCloud（`NSFileVersion`）或 Google Play Games（`SnapshotsClient`）对某槽位存在未解决的原生冲突时，`PlatformCloud.Load` 会返回包装了 `ErrCloudConflict`、`cloud.ErrConflict` 和 `*cloud.ConflictError` 的错误；`CloudSyncer` 会跳过该槽位并继续同步其他槽位，直到通过 `PlatformConflict.Resolve`（或重新写入）解决冲突。
- 在 **Steam**（Windows、Linux、macOS）上，配置 Steam Auto-Cloud 同步 `cx.DataDir()` 下的目录即可。不需要 `CloudSyncer` 冲突信封的游戏可直接让 Steam Auto-Cloud 同步 `save.FileBackend(cx.DataDir())`（`*.json`）；希望所有平台共用同一套 `CloudSync` + `CloudSyncer` 冲突解决流程的游戏，可将 `liveops.NewDirCloud(filepath.Join(cx.DataDir(), "cloud"))` 作为 `Cloud` 传入。`DirCloud` 实现了 `ConditionalCloudSync`，具备原子临时文件写入、目录同步和大小写折叠冲突检测。Windows、macOS 与 Linux / SteamOS 上对应的 Steamworks Auto-Cloud 根目录与覆盖规则见 [Steam 云存档](steam.md#steam-云存档)。
- 在 `nsgotest` 中，以 `nsgotest.CloudAvailable(true)` 启动应用，并通过 `app.SimulateCloudChange`、`app.SimulateCloudConflict` 和 `app.SetCloudAvailable` 驱动跨设备变更、原生冲突和离线回退；`liveops/cloud_platform_test.go` 与 `liveops/cloud_dir_test.go` 覆盖了上述每种场景。

### 解决冲突（[#539](https://github.com/nsgo-dev/nsgo-game/issues/539)）

`CloudSyncer` 把设备上的 `save.Backend` 与 `CloudSync` 对齐；同一槽位在两台设备上都有改动时，绝不会悄悄丢掉进度。

```go
syncer, err := liveops.NewCloudSyncer(liveops.CloudSyncOptions{
	Local:  save.StorageBackend(cx.Storage(), "mygame"),
	Cloud:  myCloud,
	State:  cx.Storage(),
	Device: deviceID, // 1 到 64 个 ASCII 字母、数字、'-' 或 '_'
	Policy: liveops.PolicyAsk,
	Ask: func(ctx context.Context, c liveops.Conflict) (liveops.Choice, error) {
		pending = append(pending, c) // 交给游戏的冲突对话框展示
		return liveops.ChoiceDefer, nil
	},
	Summarize: func(slot string, data []byte) string { return describeSave(data) }, // "第 12 关，已玩 3 小时 40 分"
})
if err != nil {
	return err
}
store := save.NewStore(syncer.Backend()) // 为每次本地写入记下时间

res, err := syncer.Sync(ctx)
for _, r := range res.Conflicts() {
	log.Printf("%s: %s", r.Slot, r.Outcome)
}

// 稍后，玩家在对话框中选定一份副本时：
r, err := syncer.Resolve(ctx, c, liveops.ChoiceLocal) // 或 ChoiceCloud、ChoiceBoth
if errors.Is(err, liveops.ErrConflictChanged) {
	// 对话框打开期间，存档或同步改动了该槽位：重新同步，并就新的冲突再次询问。
}
```

冲突如何检测：

- 同步器为每个槽位记住基线：上次同步后两端共同持有的内容哈希（`sha256:…`）和云端修订号，以 JSON 文本保存在 `State` 的 `StateKey` 前缀下（为空时用 `DefaultSyncStateKey`）。
- `Sync` 按名称顺序处理本地、云端或同步状态中出现过的每个槽位。只有一端与基线不同时，把这一端复制到另一端（`OutcomeUploaded`、`OutcomeDownloaded`、`OutcomeDeletedCloud`、`OutcomeDeletedLocal`）。两端都与基线不同且彼此也不同时，该槽位就是冲突。从未同步过某槽位的设备若持有与云端不同的副本，同样视为冲突，绝不直接覆盖。
- 每次写云端前，同步器都会重新读取云端副本；如果其间另一台设备已上传，该槽位以 `ErrCloudChanged` 失败，不写入任何内容，下次同步会看到新副本。当 `Cloud` 实现了 `ConditionalCloudSync`（`CloudClient` 和 `DirCloud` 皆是）时，写入本身以该副本为条件，因此在重新读取之后才落地的上传也会以同样方式失败，而不会被覆盖。
- 失败的槽位（损坏的负载、不安全的槽位名、`Ask` 返回错误）会被跳过，错误合并进返回值，其余槽位照常同步；`ErrCloudUnavailable` 或已结束的 context 会中止同步。

每个 `Conflict` 为两端各带一个 `SaveVersion`：是否存在（某一端可能删除了该槽位）、修订号、哈希、修改时间、写入设备、存档 `EnvelopeVersion`、游戏 `Summarize` 给出的摘要以及原始数据。将 `CloudSyncOptions.SaveVersion` 设为当前构建写入的 `save.Store.Version`，可保证较新游戏版本写入的云端副本绝不会覆盖本地槽位（返回 `OutcomeNeedsUpdate`，附带 `SlotResult.LocalVersion`、`SlotResult.CloudVersion` 及 `SyncResult.NeedsUpdate()`），也不会被旧版本客户端覆盖。各策略如下：

| 策略 | 行为 |
| --- | --- |
| `PolicyNewest`（默认） | 保留修改时间较晚的副本并覆盖另一份（`OutcomeKeptLocal` 或 `OutcomeKeptCloud`）。任一时间未知（例如未经 `Backend()` 写入的本地副本；记下的时间只对应记录时的那份副本）或两者相等时保留两份。一端删除、另一端修改时保留修改后的副本。两端存档信封版本不同时，绝不偏向较旧的信封版本，而是回退为保留两份。 |
| `PolicyKeepBoth` | 槽位中保留云端副本，把本地副本在两端都移到 `<slot>.conflict-<device>`（依次再用 `-2`、`-3`……）（`OutcomeKeptBoth`，`SlotResult.Fork`）。云端副本高于 `SaveVersion` 时，本地副本会在两端分叉保留，但本地与云端主槽位均保持不动（`OutcomeNeedsUpdate`）。该名称超过 200 字节的槽位名上限时，槽位部分会被截短，并在其后加上 `~` 和槽位名 SHA-256 的 8 位十六进制。在覆盖任何内容之前，先在本地写好分叉副本及其同步状态，因此上传失败时，下次同步会上传同一个分叉，而不是再建一个。删除对修改时保留修改。 |
| `PolicyAsk` | 用冲突（含两端 `EnvelopeVersion`）调用 `Ask` 并执行其 `Choice`：`ChoiceLocal`、`ChoiceCloud`、`ChoiceBoth`（同 `PolicyKeepBoth`）或 `ChoiceDefer`；`ChoiceDefer` 不写入任何内容，下次同步再次询问。`Ask` 返回错误时两份副本都保持不变。偏向较旧信封版本的决议会回退为保留两份，应用高于 `SaveVersion` 的云端副本会返回 `OutcomeNeedsUpdate` 而不覆盖本地槽位。 |

`Ask` 在同步过程中、在应用线程上运行，因此不能等待玩家作答。要通过对话框询问，就保存 `Conflict`、返回 `ChoiceDefer`、展示两份摘要，再用 `Resolve(ctx, conflict, choice)` 执行玩家的选择，如上例所示。`Resolve` 会重新读取两端，只有两端仍持有玩家看到的那两份副本（是否存在、哈希和云端修订号都相同）时才执行选择；否则不写入任何内容并返回 `ErrConflictChanged`。它在任何策略下都可用。

只要某次解决替换了一份副本，`SlotResult.Discarded` 都会返回它，方便游戏展示或归档。被替换的本地副本是有效的存档信封且云端副本存在时，本地后端也会把它保留为备份（`ReadBackup`）；云端副本是删除，或本地副本不是存档信封时，`Discarded` 是仅存的一份。

云端负载是键顺序固定的 JSON 文本：`format`（`CloudSaveFormat`）、`version`（`CloudSaveVersion`）、`revision`、`hash`、`modified`（RFC 3339，UTC）、`device` 和 `data`；`data` 是按原样保存存档的字符串（非 UTF-8 数据改用 `data_base64`）。`DecodeCloudSave` 以 `ErrCorruptCloudSave` 拒绝未知字段、更新的版本、尾随数据以及与数据不符的哈希；把 `EncodeCloudSave` 写出的负载解码后再编码，得到的字节完全相同。没有格式标记的云端负载（由直接使用 `CloudSync` 的游戏写入）按修订号 0 读取，并在下次上传时升级。云端槽位名在交给本地后端之前会先经 `save.ValidateSlot` 检查。

`Backend()` 通过 `Unwrap` 暴露本地后端，因此基于它创建的设置存储（`save.NewDefaultSettingsStore(syncer.Backend())`）会把设置保存在本地后端自己的设置键下，设置永远不会作为槽位同步。

`CloudSyncer` 不支持并发同步调用；请在应用代码运行的地方调用 `Sync`、`SyncSlot` 和 `Resolve`（这是 `core.Storage` 的要求），或使用 `SyncAsync`、`SyncSlotAsync` 和 `ResolveAsync` 在引擎 goroutine 之外执行云端 I/O，同时把本地存储和 `Ask` 调度回 `cx`（在 Apple 和 Android 设备上搭配 `PlatformCloud` 时必须如此，搭配 `CloudClient` 时也推荐如此）。普通的 `CloudSync` 没有条件写入，因此另一台设备的上传若恰好落在同步器重新读取与自身写入之间，仍可能被覆盖；这个窗口只隔一次 `Load` 和一次 `Save`。`ConditionalCloudSync` 消除了这个窗口。

## 应用内购买

`Purchases` 基于 NSGo 的购买服务（`cx.Purchase`、`cx.OnPurchaseUpdate`、`cx.CurrentEntitlements`、`cx.SyncPurchases`）出售游戏的商品。它只在 `cx.Env().CanPurchase()` 为 true 时可用，在 NSGo v0.3.0 中即 macOS、iOS 和 tvOS 上 `nsgo.yaml` 设置了 `apple.purchases: true` 的构建所连接的 App Store；其他平台上 `Buy` 以 `core.PurchasesUnavailable` 失败，`Available` 返回 false。

- 消耗型商品只入账一次。把 `Ledger` 放进存档，与 `Credit` 修改的状态放在一起：`Purchases` 先调用 `Credit`，把交易 ID 记入账本，再调用 `Save`，之后才完成（finish）交易。在保存前被杀掉，入账和记录一起丢失，商店会在下次启动时再次交付该交易；在保存后被杀掉，下次启动会在账本中找到该 ID，只完成交易而不重复入账。`Save` 失败时交易保持未完成。
- 非消耗型商品和订阅是“拥有”而非“入账”：`Owned(product)` 读取商店的权益（`NewPurchases` 启动时加载，`Refresh` 重新加载），并用 `cx.WallTime()` 判断订阅是否过期。在响应式计算中读取 `Owned` 和 `Pending`，购买、退款和恢复购买会自动更新视图；应用运行期间到期的订阅要到下次读取或 `Refresh` 时才会反映出来，因此请在应用回到前台时调用 `Refresh`。同一商品较旧的交易（例如启动时作为未完成交易再次交付的已过期续订）不会取代较新的交易。
- `Restore` 执行商店同步（只能由玩家按下“恢复购买”按钮时调用，因为它可能要求登录），然后重新加载权益，使重装后存档已被清空的解锁项恢复。
- `Buy` 的结果为 `Bought`、`BuyPending`（“询问后购买”等待审批；`Pending(product)` 会一直为 true，直到批准后的交易通过商店更新到达，并像 `Buy` 一样被交付；请求被拒绝时不会产生交易，`Pending` 会保持为 true，直到该商品之后的购买到达或应用重启）、`BuyCancelled`，或带错误的 `BuyFailed`。
- 退款或撤销会移除解锁项；对已入账的消耗型商品，若游戏设置了 `Revoke`，会调用它一次。账本只保留最新的 `LedgerLimit`（1024）个 ID，因此在其后又有这么多笔消耗型商品入账后，再到达的旧交易退款只会被完成，不会调用 `Revoke`。
- `Verify` 在交付前把每笔交易（其 `Signed` 为商店的 JWS）交给游戏服务器校验，可以在任意 goroutine 中回答；被拒绝的交易既不交付也不完成。未设置 `Verify` 时，只交付设备已校验的交易。
- `OnError` 接收没有 `Buy` 或 `Restore` 回调可报告的失败，例如启动时某笔未完成交易的保存失败。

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

shop.Buy("com.example.coins.100", 1, func(r liveops.BuyResult, err error) { /* 已购买、等待审批、已取消或失败 */ })
showNoAds := !shop.Owned("com.example.noads")
```

测试通过 `nsgotest` 驱动购买：用 `nsgotest.Environment(core.Environment{Purchases: true})` 启动应用并设置 `app.Products`；用 `app.PurchaseAnswer` 模拟取消或“询问后购买”，用 `app.UpdatePurchase` 模拟批准或退款，用 `nsgotest.UnfinishedTransactions` 加 `nsgotest.Storage` 模拟完成交易前被杀掉的一次运行，用 `app.Entitlements` 加 `Restore` 模拟重装。`liveops/purchases_test.go` 覆盖了以上每种情况。

要在 StoreKit Testing 下手动验证恢复购买：在 iOS 应用的 Xcode scheme 中加入包含一个非消耗型商品的 StoreKit 配置文件，以 `apple.purchases: true` 构建，在模拟器中购买该商品，删除并重新安装应用，然后按下游戏的“恢复购买”按钮，`Owned` 会再次报告拥有该商品。NSGo v0.3.0 在 Android 上没有商店（Google Play Billing 等待 [nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369)）。

### App Store 服务端校验、服务器通知与促销优惠

`github.com/nsgo-dev/nsgo-game/pkg/online/storeverify` 是不依赖 NSGo 的 App Store 应用内购买服务端包：

- **账户令牌**：把 `PurchasesOptions.AccountToken` 设为 `accounts.AppAccountToken(accountID)`，每笔 App Store 交易与 Server Notifications V2 都会以 StoreKit 的 UUID `appAccountToken` 把玩家账号带给游戏服务器。它由 32 位十六进制账号 ID 经 SHA-256 派生，同一账号在每台设备上都相同且不暴露账号 ID；传入非法 ID 时返回 `""`。
- **购买前合规拦截**：配置 `PurchasesOptions.PreCheck`（同步）或 `PurchasesOptions.PreCheckAsync`（异步，例如请求服务端的 `POST /v1/me/spend/check`），即可在拉起系统商店支付页之前拒绝超出未成年人消费上限的订单；`Buy` 与 `BuyOffer` 会直接返回 `BuyFailed` 与对应错误，不会弹出商店页。
- **交易校验（`AppStore.VerifyTransaction`）**：以纯 Go 离线校验 StoreKit 2 的 JWS（`Transaction.Signed`）。要求 `alg: "ES256"`，用内置的 **Apple Root CA - G3**（测试中可通过 `AppStore.Roots` 覆盖）校验 3 级 `x5c` 证书链，强制检查 Apple 叶子证书 OID（`1.2.840.113635.100.6.11.1`）与 WWDR 中间证书 OID（`1.2.840.113635.100.6.2.1`），绝不信任 `x5c[2]` 中自报的根证书，校验 64 字节原始 ES256 签名，并核对 `BundleID`、`AppAppleID`（存在时）以及 `Environments`（为空时默认仅允许 `EnvProduction`，防止沙箱或 Xcode 凭证混入生产环境）。切勿在生产环境开启 `EnvXcode`：Xcode StoreKit Testing 的 JWS 不带 Apple 签发的 `x5c` 证书链。
- **服务器通知 V2（`AppStore.VerifyNotification` 与 `AppStore.NotificationHandler`）**：校验外层 `signedPayload` JWS，核对 `BundleID`、`Environment` 与（生产环境必需的）`AppAppleID`，并独立校验内嵌的 `signedTransactionInfo` 和 `signedRenewalInfo` JWS。`NotificationHandler` 接收 `POST {"signedPayload":"..."}` 并遵循 Apple 的重试语义：回调返回 `nil` 时应答 `200 OK`（Apple 停止重试），回调返回错误时应答 `500 Internal Server Error`（Apple 会在 1、12、24、48、72 小时重试生产通知），负载格式错误或验签失败应答 `400 Bad Request`，非 POST 请求应答 `405 Method Not Allowed`。请按 `Notification.NotificationUUID` 保证回调幂等。
- **促销优惠（`AppStore.SignPromotionalOffer` 与 `Purchases.BuyOffer`）**：`ParseOfferKey` 加载 App Store Connect 的 In-App Purchase `.p8` P-256 私钥，`SignPromotionalOffer(key, productID, offerID, appAccountToken)` 以 ES256（ASN.1 DER）和全新的小写 UUID v4 nonce 签名 Apple 要求的 `U+2063` 分隔负载。返回的 `storeverify.PromotionalOffer` 序列化为 JSON 后与 `core.PromotionalOffer` 字段一致，客户端解码后即可直接传给 `Purchases.BuyOffer(product, offer, done)`。

```go
verifier := &storeverify.AppStore{
	BundleID:     "com.example.game",
	AppAppleID:   6449012345,
	Environments: []storeverify.Environment{storeverify.EnvProduction},
}

// 1. 校验客户端 PurchasesOptions.Verify 钩子发来的交易 JWS：
tx, err := verifier.VerifyTransaction(signedJWS)
if err != nil {
	return err
}
_ = tx.ProductID

// 2. 接收 Apple App Store Server Notifications V2（退款、续订、过期）：
mux.Handle("/webhooks/appstore", verifier.NotificationHandler(func(ctx context.Context, n storeverify.Notification) error {
	switch n.NotificationType {
	case storeverify.NotificationRefund:
		// 按 n.Transaction.AppAccountToken 撤销 n.Transaction.TransactionID。
	case storeverify.NotificationDidRenew:
		// 将订阅有效期续到 n.Transaction.ExpiresDate。
	case storeverify.NotificationExpired:
		// 标记 n.Transaction.AppAccountToken 的订阅已过期。
	}
	return nil
}))

// 3. 在服务端签名促销优惠，供客户端调用 Purchases.BuyOffer：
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

### 服务端钱包内购

当游戏部署了自托管[经济服务](economy.md)（`pkg/online/economy` / `apps/economyd`）时，在 `PurchasesOptions.Economy` 中传入 `EconomyClient`，即可让消耗品交易在服务端验签后直接入账到服务端权威钱包，而无需写入客户端存档：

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

设置 `PurchasesOptions.Economy` 后，消耗品不再需要 `Ledger`、`Credit`、`Revoke` 或 `Save`：`Purchases` 会把每笔消耗品的 `Signed` JWS 发往 `POST /v1/purchases/verify`（服务端按交易 ID 幂等执行 `economy.Service.CreditPurchase`），仅在服务端确认入账后才结束 StoreKit 交易。退款与撤销由服务端通过 App Store Server Notifications V2 回调（`POST /v1/webhooks/appstore` -> `economy.Service.RevokePurchase`）处理。客户端可通过 `econ.Wallet(ctx)`、`econ.Exchange(ctx, exchangeID, key)` 与 `econ.History(ctx, limit, beforeSeq)` 读取余额、执行目录兑换和查看流水账本；若已有自定义 `PurchasesOptions.Verify` 钩子，也可复用 `econ.PurchaseVerifier()` 或直接调用 `econ.VerifyPurchase(ctx, tr.Signed)`。

### 微信小游戏支付

微信小游戏通过虚拟支付（`wx.requestMidasPaymentGameItem`）出售道具：平台要求订单由游戏的 AppKey 签名，而 AppKey 绝不能交给客户端；发货也由平台调用游戏的服务器完成，而不是客户端。`github.com/nsgo-dev/nsgo-game/pkg/online/storeverify/wechatpay` 就是这部分服务端，不依赖 NSGo：

- `SignOrder(appKey, sessionKey, Order)` 返回 `signData` JSON、它的 `paySig`（以 AppKey 对 `requestMidasPaymentGameItem&` + `signData` 做 HMAC-SHA256）以及用户态 `signature`（以登录换取的玩家会话密钥做 HMAC-SHA256）。客户端把这三者原样交给平台。`GoodsPrice` 以分为单位；`OutTradeNo` 最多 32 个字母、数字或 `_-|*@`，且不能以 `_` 开头。
- `Handler.Handle(ctx, event, payload, payEventSig)` 校验 `minigame_game_pay_goods_deliver_notify` 推送：事件名、`PayEventSig`（以 AppKey 对事件名 + `&` + `Payload` 做 HMAC-SHA256），以及负载的 `Env` 与处理器的 `Env` 一致，因此沙箱购买永远不会在正式环境发货。之后它对每个 `OutTradeNo` 只调用一次 `Deliver`，并把订单记录到 `DeliveryStore`；平台的重试（包括同一进程中首次发货尚未结束时到达的重试）返回 nil 而不再发货；`Deliver` 返回错误时不记录订单，下一次重试会重新发货。`Handle` 返回 nil 时应答 `{"ErrCode":0,"ErrMsg":"Success"}`，否则应答非零的 `ErrCode`。
- `Client.QueryOrder(ctx, QueryOrderRequest)` 调用 `POST /wxa/game/queryorderinfo`（`pay_v2.queryOrder`），以 `AppKey` 对 `"/wxa/game/queryorderinfo&"` + 请求体计算 `pay_sig`，并以玩家 `SessionKey` 对请求体计算 `signature`，在推送延迟或丢失时对账订单的支付与发货状态（`OrderInfo.Paid()`、`OrderInfo.Delivered()`）。平台返回非零错误码时返回 `*wechatpay.APIError`，错误消息绝不包含 `AppKey`、`SessionKey` 或 `access_token`。

调用 `Deliver` 之前，`Handle` 会以 `ErrInvalid` 拒绝缺少 `OpenId`、`OutTradeNo` 不符合上述规则、缺少 `GoodsInfo.ProductId`、`GoodsInfo.Quantity` 小于 1 或价格为负的负载，因此格式错误的推送永远不会发货；`Delivery.Validate` 执行同样的检查。负载属于线上传输数据，平台新增的字段仍会被接受；[`delivery.v1.json`](../../../pkg/online/storeverify/wechatpay/schema/delivery.v1.json) 是处理器所读字段的 JSON Schema。

`Endpoint` 是消息推送设置中所填推送 URL（数据格式为 JSON）的 `http.Handler`。设置 `Token`；安全模式下还要设置 `EncodingAESKey` 和 `AppID`；`EncodingAESKey` 留空即为明文模式。

- GET 是平台的 URL 校验：当 `signature` 等于 token、`timestamp`、`nonce` 排序拼接后的 SHA-1 时，`Endpoint` 原样返回 `echostr`，否则返回 403。
- 明文模式的 POST 必须带上这个 `signature`。安全模式的 POST 必须带上 `encrypt_type=aes` 以及对 token、`timestamp`、`nonce` 和请求体中 `Encrypt` 计算的 `msg_signature`；消息以解码后的 `EncodingAESKey` 做 AES-256-CBC 加密，消息之后的 AppID 必须等于 `AppID`。任一检查不通过的推送都返回 403，且不会到达 `Handler`；安全模式的端点拒绝明文推送。
- 道具发货推送交给 `Handler.Handle`，应答 `{"ErrCode":0,"ErrMsg":"Success"}`；`Handle` 拒绝或发货失败时应答 `{"ErrCode":99999,...}`，平台会重试。安全模式下应答按平台要求加密并签名。同一 URL 上的其他推送以解密后的 JSON 交给 `Other`，并应答 `success`。
- `OnError` 接收每一个被拒绝或失败的推送，用于记录日志。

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

`economy.Service.CreditWeChatDelivery` 校验发货负载，并以 `OutTradeNo` 作为交易幂等键，将配置好的商品内容原子地入账到玩家的服务端经济钱包中：同一账号重复提交同一 `OutTradeNo` 会直接返回首次 `PurchaseResult` 而不会重复发放，其他账号认领同一 `OutTradeNo` 则返回 `economy.ErrPurchaseClaimed`。

`MemoryStore` 在重启后会忘记已发货的订单，因此重启后到达的重试会再次发货。服务器可以用 `wechatpay/sqlitestore`（`sqlitestore.Open(ctx, path)`，适合单个服务器进程）或 `wechatpay/pgstore`（`pgstore.Open(ctx, dsn)`，适合共用一个 Postgres 数据库的多个进程）把它们保存在数据库中；两者都返回 `wechatpay/sqlstore.Store`，其 `wechatpay_deliveries` 表保存每个订单的原始 `Payload` 和发货时间。Postgres 存储同时是 `DeliveryLocker`：`Handle` 在检查、发货和记录订单期间持有该订单的事务级咨询锁，因此另一个进程收到的重试会等待，随后发现订单已发货。使用不是 `DeliveryLocker` 的存储时，多个进程必须让 `Deliver` 自身对 `OutTradeNo` 幂等，例如通过 `economy.Service.CreditWeChatDelivery` 入账或在记录订单的同一个数据库事务中发放道具。游戏自己实现的存储可以用 `wechatpay/storetest` 检查：`Run` 检查 `DeliveryStore` 契约，`RunShared` 检查多个进程共用的存储。

订单在 `Deliver` 返回之后才被记录，因此两者之间发生崩溃或写入失败时，下一次重试会再次发货；发放绝不能重复的游戏，无论使用哪种存储，都应让 `Deliver` 对 `OutTradeNo` 幂等。

在客户端，通过设置 `PurchasesOptions.MiniGame` 让 `Purchases` 驱动微信小游戏虚拟支付：

- `Available()` 以响应式方式跟踪 `cx.Env().HasMiniProgramAPI(core.MiniProgramPayment)`（配置自定义 `MiniGamePurchasesOptions.RequestPayment` 时返回 `true`）。
- `Buy(product, quantity, done)` 会先执行 `AgeGate`/`ParentalGate` 与 `PreCheck`/`PreCheckAsync`，再通过 `CreateOrder` 向游戏服务器请求已签名的 `MiniGameOrder`（可用 `NewWeChatGameItemPayment(signData, paySig, signature)` 构造微信的 `miniprogram.Payment`），随后调用 NSGo 的 `miniprogram.RequestPayment`。
- 客户端支付成功回调绝不被当作发货凭证：支付面板返回成功后，`Pending(product)` 变为 `true`，`Purchases` 通过轮询 `CheckDelivery`（间隔为 `PollInterval`，默认 1 秒）和/或实时推送（`pkg/online/realtime`）调用 `Purchases.ConfirmMiniGameDelivery(outTradeNo)` 等待服务端确认发货。只有在服务端确认后，`Buy` 才会返回 `Bought`（即使推送在较慢或丢失的客户端回调之前到达也是如此）。若 `ConfirmTimeout`（默认 15 秒；负值立即返回）先到期，`Buy` 会返回 `BuyPending`，同时保持 `Pending(product)` 为 `true`，直到 `ConfirmMiniGameDelivery` 或 `Refresh` 确认发货并触发 `OnDelivered`。
- 平台的未成年人消费限制拒绝（`MiniGameMinorLimitCode`，微信错误码 `-15009`）会被映射为同时匹配 `antiaddiction.ErrSpendCapExceeded` 与 `accounts.ErrSpendCapExceeded` 的错误，并保留 `core.PurchaseFailed` 与 `*miniprogram.HostError`，使游戏可以用同一条消费限额提示处理服务端 `PreCheck` 与平台限制。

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

## 本地提醒

`Reminders` 基于 NSGo 的 `core.Scope.ShowNotification` 调度、取消和重排本地召回通知。只要 `cx.Env().CanScheduleNotifications()` 为 true，它就能工作：在 macOS、iOS、watchOS、Android 和 Windows 上由系统原生调度（应用关闭后依然生效），在 Linux 和 Web 上于应用或页面运行期间生效。

- **带版本号的 YAML 声明**：在 `reminders.yaml`（Schema `https://nsgo.games/schemas/reminders.v1.json`）中声明提醒，用 `ParseReminders` 或 `LoadRemindersFS` 加载，用 `EncodeReminders` 确定性写出。每条 `ReminderDef` 包含唯一 `id`、本地化键 `title` 和可选 `body`、正数延迟 `delay` 或 24 小时制本地挂钟时间 `at`（二者互斥；按周触发时可搭配 `weekday`）、可选 `repeat`（`daily` 或 `weekly`）、可选 `onOpen`（`cancel`、`reschedule` 或 `keep`，省略时默认为 `cancel`）以及可选 `silent`。未知键、重复键、YAML 锚点/别名和不支持的版本号都会被拒绝。
- **权限申请时机**：`NewReminders` 绝不在启动时查询或弹窗申请通知权限。只有在游戏首次调用 `Schedule` / `ScheduleWith`（且提醒处于开启状态并受平台支持）或显式调用 `RequestPermission` 时才会申请权限。并发调用会合并为一次系统请求，`Permission()` 以响应式方式暴露最近观察到的 `core.NotificationPermission`。
- **玩家开关与免打扰时段**：`Enabled()` / `SetEnabled(bool)` 将玩家开关持久化到 `core.Storage`；关闭提醒会立即取消所有已调度的提醒，并阻止后续 `Schedule` 弹窗申请权限。`QuietHours` 定义每日本地时间窗口 `[Start, End)`（支持跨午夜，如 `"22:00"` 到 `"08:00"`），落在窗口内的提醒会自动顺延到 `End` 触发。`SetQuietHours` 会持久化玩家自定义设置（传入 `nil` 会保存 `"off"`，避免重启后回退到配置文件默认值），并在不弹窗申请权限的前提下顺延已落入新窗口的待触发提醒。
- **回到前台时自动对账**：`Reminders` 监听 `cx.Env().Lifecycle()`，在启动和每次应用回到前台时对已调度提醒进行对账——取消 `onOpen: cancel`、按当前 `WallTime()` 无感重排 `onOpen: reschedule`，并保留 `onOpen: keep`。
- **平台能力与点击事件**：`CanScheduleNotifications()` 响应式转发 `cx.Env().CanScheduleNotifications()`，方便游戏在不支持定时通知的平台（如 tvOS）隐藏相关设置。玩家点击已送达的提醒通知时，`RemindersOptions.OnPress` 会收到 `ReminderPress{ID}`；内部使用专用通知 ID 前缀（`DefaultReminderPrefix`），确保 `CancelAll` 和点击路由不会干扰应用的其他通知。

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

// 在不支持定时通知的平台上隐藏开关：
showReminderToggle := reminders.CanScheduleNotifications()

// 仅在合适时机申请权限并调度（绝不在启动时弹窗）：
_ = reminders.Schedule("daily_reward", func(scheduled bool) { /* 更新界面 */ })
```

测试通过 `nsgotest` 无头驱动提醒：用 `nsgotest.Environment(core.Environment{ScheduledNotifications: true})` 和 `nsgotest.WallTime(...)` 启动应用，用 `app.FastForward(...)` 推进时间，用 `app.SetEnvironment(...)` 模拟切后台与回前台，用 `app.PressNotification(...)` 模拟点击通知，并用 `nsgotest.Storage(...)` 验证重启后的持久化行为。`liveops/reminders_test.go` 覆盖了上述每条路径。

### 远程推送（等待上游）

远程推送通知（`liveops.Push`）目前在所有平台上均不可用，且有意暂不提供实现。游戏层封装——包括向游戏服务器上报设备令牌、把推送负载路由到线上活动处理器，以及将远程通知点击统一转为 `ReminderPress`——需等待 NSGo 实现远程推送（[nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59)）并敲定其开放 API 设计决策（[nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)）。

## 商店评分提示

`ReviewPrompt` 负责决定何时调用 NSGo 的 `core.Scope.RequestReview`，使游戏只在正向时刻之后请求商店评分、每个应用版本最多询问一次，且绝不在令玩家受挫的时机打扰玩家。

### 商店规范摘要

- **Apple App Store（StoreKit）**：每个应用在任意 365 天内最多展示三次系统评分弹窗（跨版本累计）。不要由按钮或玩家直接点击触发 `RequestReview`，也不要打断对局或弹窗流程；应在任务完成或正向里程碑后的自然停顿处请求。
- **Google Play（In-App Review API）**：由商店自行施加配额且不会告知应用弹窗是否实际显示。应等玩家充分体验游戏、能够给出有效反馈后再请求，并且不要在调用商店 API 之前先弹出诱导性前置问卷（如“你喜欢这款游戏吗？”）。

### 策略与持久化

- **阈值与默认值**：`NewReviewPrompt(store, opts)` 在启动时递增会话次数，并在 `MaybeAsk(cx)` 中依次检查：`MinSessions`（默认 `DefaultReviewMinSessions` = 3，绝不在首次会话询问）、距首次启动的 `MinDays`（默认 `DefaultReviewMinDays` = 3 天）、当前 `AppVersion` 下的 `MinPositiveMoments`（默认 `DefaultReviewMinPositiveMoments` = 3）、跨版本的请求冷却期 `Cooldown`（默认 `DefaultReviewCooldown` = 122 天，确保任意 365 天窗口内不超过 Apple 的 3 次上限），以及每个 `AppVersion` 最多一次。
- **正向/负向时刻与抑制**：在通关、刷新纪录等正向里程碑后调用 `Moment(MomentPositive)`，在失败或出错后调用 `Moment(MomentNegative)`。只要当前会话记录过 `MomentNegative`，本会话剩余时间将不再弹出评分请求；下次启动或调用 `RecordSession()` 会开启干净的新会话。可通过 `Suppress` 在购买页、广告流程或模态框打开期间临时抑制提示。
- **带版本号的 JSON 状态与失败即关闭**：状态以确定性的带版本号 JSON 文本（`ReviewPromptStateVersion` = 1）持久化到 `core.Storage` 的 `StorageKey`（为空时使用 `DefaultReviewPromptKey`）。遇到未知字段、尾随数据、非法时间戳、负数计数或未知/更高版本号时一律默认关闭（`Eligible()` 与 `MaybeAsk(cx)` 返回 `false`，且不覆写已存数据）。`AppVersion` 变更时会重置当前版本的 `positiveMoments`，同时保留 `firstLaunch`、`sessions` 与 `lastPromptedAt`，确保热修版本仍受冷却期约束。`MaybeAsk` 会先持久化本次请求记录，写入成功后再调用 `cx.RequestReview()`，避免存储写入失败导致重复弹窗。
- **不支持平台上的空操作**：在 `cx.Env().CanRequestReview()` 为 `false` 的平台（Windows、Linux、Web）上，`MaybeAsk(cx)` 为安全空操作，直接返回 `false` 且不记录已提示状态，游戏可无条件调用。

```go
review := liveops.NewReviewPrompt(cx.Storage(), liveops.ReviewPromptOptions{
	AppVersion: Project.AppVersion,
	Now:        cx.WallTime,
	Suppress:   func() bool { return purchaseOpen },
})

// 通关后在自然停顿处（例如结算卡片出现时）：
review.Moment(liveops.MomentPositive)
review.MaybeAsk(cx)

// 失败或出现受挫体验后：
review.Moment(liveops.MomentNegative)
```

测试可通过 `nsgotest` 无头驱动评分策略：搭配 `nsgotest.Environment(core.Environment{OS: core.OSIOS, CanRequestReview: true})`、`nsgotest.WallTime(...)`、`app.FastForward(...)`、`nsgotest.Storage(...)` 与 `app.ReviewRequests`；`liveops/review_test.go` 覆盖了全部规则。

## 分享卡片与邀请

`Invites` 基于精简的 `ShareHost` 接口发送携带负载的分享卡片与邀请链接，并在其他玩家通过卡片冷启动或热切回游戏时读回邀请负载。

### 负载格式与 HMAC 校验

- **规范编码格式**：负载按字典序编码为 `key=value&…` 查询字符串（`EncodeInvitePayload` / `DecodeInvitePayload`），使用 URL 查询转义。键名限 1–64 字节 ASCII `[A-Za-z0-9._-]`，值须为不含 ASCII 控制字符的合法 UTF-8，单个负载最多 `MaxInvitePayloadKeys`（32）个键，且总字节数不超过宿主上限（默认 `DefaultMaxInvitePayloadBytes` = 1024）。满足校验规则的未知键会被保留。
- **分享前拦截与畸形负载安全拒绝**：`Invites.Share` 在调用 `ShareHost.Share` 之前完成校验与编码；超长（`ErrInvitePayloadTooLarge`）或非法（`ErrInvalidInvitePayload`、`ErrInvalidCard`）卡片会直接拒绝，不会唤起平台分享界面。畸形、重复键、超长或被篡改的入站负载会被安全拒绝并通过 `InvitesOptions.OnError` 报告，绝不交付无效邀请。
- **可选 HMAC-SHA256 签名**：配置 `HMACKey` 后，`EncodeInvitePayload` 对按字典序规范化的无签名串计算 base64url raw HMAC-SHA256 签名并附加到 `InviteSigKey`（`"sig"`）。解码端在常量时间比对（`hmac.Equal`）前会重新规范化键顺序与空格转义（`+` 与 `%20`），确保签名在聊天软件和浏览器改写参数顺序后仍能通过校验。设置 `RequireSignature: true` 可拒绝所有未签名邀请。
- **服务端验签与奖励幂等**：生产环境中建议将邀请奖励签名密钥留在游戏服务器——由服务端调用 `SignInvitePayload` 生成签名（客户端通过 `Card.Signature` 携带），被邀请客户端将收到的 `Invite.RawQuery` 上报给服务端调用 `VerifyInvitePayload` 验签；用 `Invite.ID`（对应 `InviteIDKey` = `"id"`，由 `Card.InviteID` 设置）作为邀请奖励发放的幂等键（[#1643](https://github.com/nsgo-dev/nsgo-game/issues/1643)），并将 `Invite.Payload` 中的房间/队伍参数交给组队加入流程（[#1688](https://github.com/nsgo-dev/nsgo-game/issues/1688)）。

### 启动读回、运行期重入与菜单转发

- **冷启动读回（`Opened`）**：`Opened() (Invite, bool)` 返回冷启动携带的邀请并立即消费，后续调用一律返回 `false`。
- **运行期重入（`Consume`、`Incoming`、`OnInvite`）**：游戏运行期间到达的邀请（移动端/桌面端深度链接、Web 地址或片段变更、小游戏 `onShow`）通过 `Consume() (Invite, bool)`（可在 `core.Effect` 中响应式消费）与 `InvitesOptions.OnInvite` / `OnInvite(...)` 监听各投递一次；`Incoming()` 与 `PendingCount()` 响应式查看待消费队列。
- **菜单转发卡片（`SetMenuCard`）**：为带系统转发菜单的宿主（如微信小游戏右上角菜单的“转发”）注册动态 `func() Card` 回调；返回的卡片同样经过长度、合法性与签名检查后再交给宿主，传入 `nil` 可关闭菜单转发。

### 平台宿主与 5:4 截图助手

| 宿主适配器 | 目标平台 | 实现方式 |
| --- | --- | --- |
| `PlatformShareHost`（`InvitesOptions.Host` 为空时的默认宿主） | 移动端（iOS、Android）、桌面端（macOS、Windows、Linux） | 基于 `BaseURL`（如 `mygame://invite`）拼接邀请链接，经 `core.Scope.Share` 分享文案与附加图片字节，并通过 `core.Scope.AppURL` 与 `core.Scope.OnOpenLinks` 接收冷启动和运行期链接。 |
| `PlatformShareHost`（`core.OSWeb`） | Web | 未显式设置 `BaseURL` 时自动从 `cx.AppURL()` 推导（去掉查询串与片段），支持查询串（`InviteEncodeQuery`）或片段（`InviteEncodeFragment`）编码，经 `core.Scope.Share` 分享（不支持 `navigator.share` 时可选 `FallbackToClipboard` 复制到剪贴板），并通过 `cx.AppURL()` 与 `cx.OnAppURLChange` 接收邀请。 |
| `MiniGameShareHost` | 微信等小游戏 | 包装 `MiniGameShareDriver`（`ShareAppMessage`、带 `WithShareTicket` 的 `ShowShareMenu`、`OnShareAppMessage`、`LaunchOptions`、`OnShow`），完整保留 `Invite.Scene` 与 `Invite.ShareTicket`。在 NSGo 落地小游戏原生分享卡片与启动参数 API（[nsgo#2672](https://github.com/nsgo-dev/nsgo/issues/2672)）前，传入 `nil` 驱动会安全退化为不可用宿主（返回 `ErrShareUnavailable`）。 |

使用 `CaptureCardSnapshot(cx, target, opts, done)`（或对任意 `image.Image` 调用 `CropCardSnapshot` / `EncodeCardSnapshotPNG`）可将当前游戏画面居中裁剪并缩放为 5:4 PNG（默认 `DefaultCardSnapshotWidth` = 500、`DefaultCardSnapshotHeight` = 400），直接返回可用于 `Card.Image` 的 `core.ImageSource`。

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

// 冷启动邀请（消费一次）：
if inv, ok := invites.Opened(); ok {
	handleInvite(inv) // 将 inv.RawQuery 交服务端验签，用 inv.ID 作为发奖幂等键
}

// 运行期重入邀请（响应式，每条消费一次）：
cx.Effect(func() {
	for {
		inv, ok := invites.Consume()
		if !ok {
			break
		}
		handleInvite(inv)
	}
})

// 截取 5:4 画面并分享邀请卡片：
liveops.CaptureCardSnapshot(cx, gameCanvasRef, liveops.CardSnapshotOptions{}, func(img core.ImageSource, err error) {
	invites.Share(liveops.Card{
		Title:    "来和我一起组队！",
		Image:    img,
		InviteID: inviteID,
		Payload:  map[string]string{"room": roomCode},
	}, func(shown bool, err error) { /* 处理分享结果 */ })
})
```

`liveops/invites_test.go` 覆盖了假 `ShareHost` 往返编解码、字节上限、畸形负载拒绝、HMAC 校验、冷启动与重入各一次投递、`MiniGameShareHost`、基于 `nsgotest` 的原生与 Web `PlatformShareHost` 以及 5:4 截图裁剪测试。

## 小游戏广告

微信、抖音等小游戏通过宿主自身的 API 展示广告，无需嵌入 SDK。`Ads` 承担每个游戏本来要各自实现的规则，底层是一个 `AdHost`：它请求平台展示一个广告，并在广告关闭时调用 `done(ended, err)`。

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

- `ShowRewarded` 仅在宿主报告视频完整播放时返回 `AdRewarded`；提前关闭返回 `AdSkipped`；宿主错误包装了 `ErrAdNoFill` 时返回 `AdNoFill`；其他错误返回 `AdFailed`。即使宿主调用两次 `done`，回调每次展示也只执行一次。
- `ShowInterstitial` 在 `Disabled` 返回 true、本次会话已展示 `InterstitialCap` 次，或距上次展示不足 `InterstitialInterval` 时直接返回 `AdCapped`，不会请求宿主；插屏关闭时返回 `AdShown`。`Disabled` 不影响激励视频，因为是否观看由玩家自己选择。
- 同一时间只展示一个广告：已有广告展示时再次请求会返回 `AdFailed`，并返回错误 `ErrAdBusy`。
- `ShowBanner` 展示横幅广告位，生命周期与重叠检查和其他类型相同；若 `ads.yaml` 声明了 `banner` 区域且宿主实现 `AdBannerFrameHost`，会按该位置与宽度展示，横幅出现在屏幕上后即报告 `AdShown`；`ShowBannerAt` 可在运行时用 `AdBannerFrame{Left, Top, Width}`（单位为点）覆盖位置与宽度（例如根据屏幕尺寸居中定位）。横幅会一直显示到调用 `HideBanner`，宿主未实现 `AdBannerHost` 时 `HideBanner` 返回 `ErrAdUnsupported`。`Disabled` 会以 `AdCapped` 抑制它，它也不计入插屏次数上限；`Disabled` 变为 true 时（例如玩家买下 `noads` 之后）请调用 `HideBanner`。
- 广告展示期间，`Ads` 与[门户广告间隔](#web-门户广告间隔1766)用同一套 `BreakHooks` 暂停游戏：`Bridge.HoldPause()` 与 `Bridge.SuspendAudio()` 让循环保持暂停、混音器保持静音，`Actions.Reset()` 释放按住的按键，`Hooks` 在广告前依次调用 `Pause`、`Mute` 与 `ResetInput`，在报告结果前调用 `Unmute` 与 `Resume`。
- 每次展示（包括被限频和失败的）都会以 `AdShow` 交给回调，带有新生成的 `ID`、它的 `Kind`、游戏传入的 `Placement` 和 `Result`，并通过 `Analytics` 记录为 `ad_show` 事件（`AdShowEvent`，属性为 `id`、`kind`、`placement` 与 `result`）；玩家[同意](#隐私与同意1647)之前该事件会被丢弃。广告个性化的同意由拥有广告的平台负责。

激励视频的结果由客户端报告，因此请在服务器上发放货币：随领取请求发送 `AdShow.ID`，并把它作为[经济服务](economy.md)发放的幂等键，这样重试或重放的请求只会发放一次。

```go
// 服务器端，检查过领取限制之后。
entry, err := svc.Grant(ctx, account, "coins", 50, "ad:"+showID, "rewarded ad")
```

把广告位、它们的广告单元 ID（单个 `unitId`，或按 `wechat`、`douyin` 等小写平台名映射的 `units`）、可选的横幅区域 `banner`（`left`、`top`、`width`，单位为点）以及插屏间隔与次数上限写入版本化的 `ads.yaml`（[文件格式](formats.md#小游戏广告)，Schema 为 `https://nsgo.games/schemas/ads.v1.json`），用 `ParseAds` 或 `LoadAdsConfigFS` 读取后传给 `NewAds`：

```go
cfg, err := liveops.ParseAds(adsYAML)
if err != nil {
	return err
}
ads := liveops.NewAds(liveops.AdsOptions{Host: host, Config: cfg, Disabled: noAds, Bridge: bridge, Actions: actions})
```

`ParseAds` 拒绝未知字段、缺失或不支持的版本、无效的间隔、未知的类型、重复的广告位名称、同时设置或均未设置 `unitId` 与 `units` 的广告位、非法平台名，以及非横幅广告位上或畸形的 `banner` 区域；`EncodeAds` 会按排序后的平台键以规范形式写回文件。文件声明了广告位时，每次展示都要指定其中一个类型匹配的广告位，宿主收到的是它的广告单元 ID（使用 `units` 时依次按 `AdsOptions.Platform`、宿主平台或 `miniprogram.Current().Platform` 解析）；其他名称或当前平台缺失的映射会报告 `AdFailed` 并返回 `ErrAdPlacement`。

### 小游戏宿主

`MiniGameAdHost` 是小游戏的 `AdHost`，底层是一个 `MiniGameAdDriver`（及可选的 `MiniGameBannerDriver`）：它创建平台的广告对象（`wx.createRewardedVideoAd`、`wx.createInterstitialAd` 与 `wx.createBannerAd`，或抖音对应的 `tt` 接口），并以 `MiniGameAd` 接口提供：`Load`、`Show`、`Hide` 对应对象的方法，`OnClose`、`OnError` 对应它的事件。`NewMiniProgramAdDriver(cx)` 基于 NSGo 的 `miniprogram` 包（`miniprogram.NewRewardedAd`、`NewInterstitialAd` 与 `NewBannerAd`）同时实现了这两个驱动接口。

```go
host := liveops.NewMiniGameAdHost(liveops.NewMiniProgramAdDriver(cx))
if err := host.Prepare(cfg); err != nil {
	return err
}
ads := liveops.NewAds(liveops.AdsOptions{Host: host, Config: cfg, Disabled: noAds, Bridge: bridge, Actions: actions})
```

- 每种类型与广告单元 ID 只创建一个广告对象，关闭与错误回调也只注册一次，因此复用的激励视频不会把一次关闭报告给两次展示。`Prepare` 为当前平台（`MiniGameAdHost.Platform`、驱动平台或 `miniprogram.Current().Platform`）预先创建每个广告位的对象并开始预加载；`units` 中未包含当前平台的广告位会被跳过。
- 平台拒绝的激励视频或插屏展示（`ErrAdUnavailable` 除外，例如广告尚未加载）会按微信的建议在 `Load` 之后重试一次；加载被拒绝则结束本次展示。横幅对象在创建时自行加载，横幅展示被拒绝时立即结束。在其展示结束之后（例如错误事件之后）才完成的 Promise 既不会重试，也不会结束之后的展示。
- 对空闲横幅调用 `ShowBannerAt` 修改位置或宽度时，会先隐藏并销毁旧的横幅对象，再按新的 `AdBannerFrame` 重新创建。
- `MiniGameAdError` 携带运行时的 `errCode` 与 `errMsg`，代码为 1004（`MiniGameAdNoFillCode`，微信与抖音的无填充代码）时匹配 `ErrAdNoFill`；`NewMiniProgramAdDriver` 会把 `*miniprogram.HostError` 转换为同时匹配 `*MiniGameAdError`（1004 时亦匹配 `ErrAdNoFill`）和 `*miniprogram.HostError` 的错误，并把 `miniprogram.ErrUnsupported` 转换为 `ErrAdUnavailable`。
- 自定义驱动把关闭事件的 `isEnded` 作为 `ended` 传入；事件不带结果时传 `true`，这是微信为 2.1.0 以前的基础库所规定的行为。

在不支持对应小游戏广告 API 的目标或宿主上（以及使用 `NewMiniGameAdHost(nil)` 或 `NewMiniProgramAdDriver(nil)` 时），创建或展示广告会以 `ErrAdUnavailable` 失败。发放货币类奖励请如上文所述在服务端进行，并以 `AdShow.ID` 作为幂等键。

## 墙上时钟计划

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
```

`pkg/online/liveops/schedule` 从带版本号的 `schedule.yaml` 文件（[文件格式](formats.md#线上运营定时计划)）计算墙上时钟的周期重置（`day`、`week`、`month`）以及限时活动窗口。它不导入任何 NSGo 包，并在除 Android 外的所有平台内置 Go 标准库的 `time/tzdata`，因此无头专用服务器、后端守护进程和精简容器无需宿主系统的时区文件即可解析 IANA 时区；Android 构建改为读取系统时区数据（Go 的 time 包在 Android 上支持这一点），从而节省约 450 KB。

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

- `schedule.Load` 解析 `version: 1`，拒绝未知字段、重复键、多余的 YAML 文档、未知时区（含 `"Local"`）、非法 `"HH:MM"` 时间、重复的活动 ID、缺少时区偏移的时间戳，以及 `end` 不严格晚于 `start` 的活动窗口。`(*Schedule).Marshal` 输出确定性的 2 空格 YAML，解析后再写出逐字节不变。
- `Period(reset, now)` 返回包含 `now` 的半开周期 `Period{ID, Start, End}`，其中 `ID` 是周期在目标时区的本地起始日期（日/周重置为 `YYYY-MM-DD`，月重置为 `YYYY-MM`）。跨越夏令时切换时，回拨日周期为 25 小时、拨快日周期为 23 小时，始终按配置的本地时刻切换，不会重复触发重置。
- `Next(reset, now)` 返回严格晚于 `now` 的下一次重置时刻（即 `Period.End`）；若重置名不存在，则返回零值 `time.Time`。
- `Active(now)` 按声明顺序返回当前所有满足半开区间 `[Start, End)` 的进行中活动。
- 每个接口都由调用方传入 `now`。请传入权威的服务端时间（或在客户端使用服务端签发的时间戳），不要信任玩家设备本地时钟，以免篡改系统时间刷取重置奖励或提前解锁活动。
- `game check`（`pkg/tooling/assetcheck`）会校验项目中的 `schedule.yaml` 和 `*.schedule.yaml`，检查未知时区、`end` 早于 `start` 以及单文件内或跨文件的重复活动 ID。
- `pkg/online/leaderboard/selfhost` 通过此包计算可重置榜单的周期（见 [leaderboard/selfhost](leaderboard-selfhost.md)），使排行榜与日常/周常任务共享同一重置时刻。

## 新闻与公告

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
```

`pkg/online/liveops/inbox` 与经济守护进程（`economyd serve -news news.yaml [-schedule schedule.yaml]`）一起提供带版本号的 `news.yaml` 公告源（[文件格式](formats.md#线上运营公告源)，Schema 为 `https://nsgo.games/schemas/liveops-news.v1.json`）。该包不依赖 NSGo，并与经济服务共用 `economy.RecordStore`。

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

- `inbox.ParseNews` 使用 `KnownFields(true)` 严格解析 `version: 1`，拒绝重复键、尾随 YAML 文档、非法语义版本号、缺少显式时区偏移的时间戳，以及同时设置 `eventId` 和 `start`/`end` 的公告。`NewsConfig.Marshal` 输出确定性的 2 空格 YAML，经加载与保存往返后逐字节不变。
- 受众过滤支持小写平台列表（`platforms`）、最低客户端版本号（`minAppVersion`）以及 BCP 47 语言前缀（`locales`，例如 `zh-Hans` 会匹配 `zh-Hans-CN`）。
- 展示时间窗口复用 `pkg/online/liveops/schedule` 的半开区间 `[Start, End)`，既可以直接写 `start`/`end`，也可以通过 `eventId` 引用 `schedule.yaml` 中声明的活动。
- `GET /v1/news?platform=...&appVersion=...&locale=...` 返回 JSON `{"posts": [...]}`、强 `ETag` 与 `Cache-Control: no-cache`；当请求的 `If-None-Match` 匹配时返回 `304 Not Modified`。
- 在客户端侧，`liveops.NewNews` 携带 `If-None-Match` 拉取 `/v1/news`，把公告列表、ETag 和已读 ID 缓存到应用数据目录的 `news-cache.json`（`CacheDir`，或在 Web 构建中使用 `core.Storage`），并提供 `Posts()`、`Unread()`、`UnreadCount()`、`IsRead(id)` 与 `MarkRead(id)`。

## 玩家收件箱

`pkg/online/liveops/inbox` 在与 `pkg/online/economy` 相同的 `economy.RecordStore`（内存、SQLite 或 Postgres）中存储玩家邮件：

- **定向邮件**（`SendMessage` / `POST /v1/server/inbox/messages` / `POST /admin/v1/liveops/inbox/send`）：按账号存储，可附带经济奖励附件（`currencies` 与 `items`）和可选过期时间 `expires`。
- **延迟物化广播邮件**（`Broadcast` / `POST /v1/server/inbox/broadcasts` / `POST /admin/v1/liveops/inbox/broadcast`）：面向全服账号（`segment: ""`）或指定玩家分群，仅在 `_liveops` 下写入一条记录。发送广播和列表查询都不会为每个玩家预写行；仅当某玩家实际阅读或领取附件时，才延迟创建该账号的回执记录。
- **原子幂等领取**（`Claim(ctx, account, messageID)` / `POST /v1/inbox/{id}/claim`）：把 `economy.Service.PlanGrantBundle`（直接以 `messageID` 作为经济幂等键）与收件箱已领取状态合并进同一个 `records.Tx` 事务提交。网络重试或多设备并发领取只会发放一次奖励。
- **客户端**：`liveops.NewInboxClient` 使用玩家的经济服务 Bearer 令牌，通过 HTTPS 调用 `GET /v1/inbox`、`POST /v1/inbox/{id}/read`、`POST /v1/inbox/{id}/claim` 和 `POST /v1/codes/redeem`。

## 可兑换礼包码与促销码

兑换码活动定义在带版本号的 `codes.yaml` 文件中（[文件格式](formats.md#可兑换礼包码与促销码活动)，Schema 为 `https://nsgo.games/schemas/liveops-codes.v1.json`），可通过 `inbox.ParseCodes` 或 `economyd serve -codes codes.yaml` 加载：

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

- **唯一码生成**：`economyd codes generate -campaign press-keys -count 100 -codes codes.yaml -sqlite economy.db` 使用加密随机数和 Crockford Base32 字符表（排除易混淆的 `I`、`L`、`O`、`U`）生成附带 GF(32) 校验位的唯一码（可检测 100% 的单字符错输和相邻字符换位），把其 SHA-256 摘要注册到数据库，并将格式化后的 `XXXX-XXXX-XXXX` 兑换码输出到标准输出或 `-out` 文件。
- **限流与原子兑换**：`Service.Redeem(ctx, account, code, clientIP)` 与 `POST /v1/codes/redeem` 在查询兑换码之前先执行按账号与按 IP 的 GCRA 限流，返回明确的类型化错误（`ErrCodeUnknown`、`ErrCodeUsed`、`ErrCodeExpired`、`ErrCodeLimit`、`ErrCodeDisabled`、`ErrCodeRateLimited`），并以规范化后的兑换码作为幂等键通过经济服务原子入账，确保唯一码在多账号并发竞争下只会被成功兑换一次。
- **运维命令**：`Service.RegisterAdminCommands` 在 `economyd` 中把 `inbox-send`（`liveops.inbox.send`）与 `codes-disable`（`liveops.codes.disable`）注册到 `admin.Registry`（`POST /admin/v1/run`），同时提供 `/admin/v1/liveops/` 下的 JSON 运维接口。内置角色 `support` 拥有 `liveops.inbox.send`，`operator` 拥有 `liveops.*`。

### App Store 与 Google Play 对兑换码的商店规则

Apple App Store 审核指南（第 3.1.1 条）与 Google Play 支付政策严格限制绕过商店内购的应用内兑换码入口：

- **允许的用途**：免费赠送的宣传礼包、媒体/KOL 体验码、停服维护补偿、预约奖励以及未在商店外售卖的免费活动福利，以及通过商店原生机制核销的官方促销码。
- **禁止的用途**：在外部网站出售礼包码、货币包或付费 DLC 解锁码，并让 iOS/Android 玩家在移动端应用内输入以绕过应用内购或 Google Play 结算（除非明确获得商店所在地区的外部购买资质）。若移动端可能被审核判定为绕过内购，请在 iOS/Android 客户端隐藏兑换码输入框、改为在网页端核销后发放到玩家服务端收件箱，或确保活动仅用于免费运营福利。

服务端持有的余额见[经济系统](economy.md)。钱包核心支持并发和幂等，持久化 records、授权与购买通知集成由经济服务负责。

## 签名远程配置与 A/B 实验

```go
import (
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)
```

`pkg/online/liveops/remoteconfig` 定义了带版本号的 `remoteconfig.yaml` 格式（[文件格式](formats.md#签名远程配置与-ab-实验)）、Ed25519 签名与验签、客户端与服务端共享的无 NSGo 依赖求值器、语义差异比较，以及可选的自部署 HTTP 求值服务（`Service.Handler()`，可挂载到 `pkg/online/backend`）。客户端通过 `liveops.RemoteConfig` 提供 ETag 条件拉取、离线缓存、`Activate` 隔离、强制更新检查和受同意门控的实验曝光上报。

### 格式、签名与求值顺序

- **`remoteconfig.yaml`（`version: 1`）** 声明带类型的配置键（`bool`、`int`、`float`、`string`）与默认值、用于防回滚保护的可选 `serial`、面向无专用服务器游戏的强制更新 `minAppVersion`（支持全局及按平台的最低语义版本和 HTTPS 商店链接）、按顺序匹配的受众 `rules` 以及带权重的 `experiments`。
- **受众条件（`when`）** 支持 `platforms`、`minAppVersion`..`maxAppVersion`（SemVer 2.0.0）、支持语言前缀匹配的 BCP 47 `locales`、ISO 3166-1 alpha-2 `countries`、`minAccountAge`..`maxAccountAge`、来自分析画像的账号自定义 `properties`（`eq`、`neq`、`gt`、`gte`、`lt`、`lte`、`in`、`exists`），以及 `[0, 10000)` 万分比区间的确定性 `percentage` 分桶。
- **实验窗口** 支持显式的半开区间 RFC 3339 时间戳 `[start, end)`，或引用 `schedule.Schedule` 的活动窗口 ID（`event: halloween-2026`）。
- **求值顺序**严格确定：
  1. 按声明顺序第一个命中且其分配变体覆盖该键的进行中实验。
  2. 按声明顺序第一个命中且覆盖该键的受众规则。
  3. 该键声明的默认值。
- **稳定分桶**对 `"nsgo-remoteconfig-bucket-v1\x00" || salt || "\x00" || subject` 计算 SHA-256，取摘要前 8 字节大端 `uint64` 对 `10000` 取模；其中已登录玩家以 `AccountID` 作为 `subject`，匿名玩家以 `InstallID` 作为 `subject`。玩家在多次重启、跨设备及多个服务副本间保持同一实验分组。
- **Ed25519 签名**对带域分隔符的规范无签名 YAML 字节（`"nsgo-remoteconfig-v1\x00" || CanonicalBytes(doc)`）签名，并以 `v1.<keyID>.<base64url>` 写入 `signature` 字段。客户端固定一个或多个 Ed25519 公钥（`RemoteConfigOptions.PublicKeys`），防止 CDN 或过期缓存篡改开关或回滚 `serial`。

### 客户端（`liveops.RemoteConfig`）

- `NewRemoteConfig` 要求至少配置一个固定的 Ed25519 `PublicKey`，拒绝非 HTTPS 端点（本地开发回环地址除外），加载内嵌的 `Defaults`/`DefaultsYAML`，并在启动时重新校验 `CachePath`（或 `core.Storage`）中的缓存签名，使离线启动在第一帧即可使用上次有效配置；缓存被篡改或损坏时安全关闭并回退到内嵌默认值。
- `Fetch(ctx)` 在存在缓存 ETag 时发送 `If-None-Match`，强制限制 `Timeout` 与 `MaxResponseBytes`（默认 1 MiB），校验 Ed25519 签名，拒绝 `serial` 回滚（`remoteconfig.ErrRollback`），将验签后的内容持久化到缓存，并仅暂存到待激活区，不修改当前生效值。
- `Activate()` 在游戏选择的安全边界（例如关卡切换或返回主界面）原子切换生效配置，确保关卡中途不会改变数值。类型化读取接口（`Bool`、`Int`、`Float`、`String`）、`Lookup` 与 `UpdateRequired` 均只读取已生效配置。
- **曝光事件**通过 `liveops.Analytics` 上报 `liveops.ExposureEventName`（`"experiment_exposure"`，附带 `experiment`、`variant`、`bucket` 与 `serial`）。严格遵循隐私同意：未授权分析同意时不发送也不缓存任何曝光事件；玩家同意后调用 `ReportExposures()` 即可将当前尚未上报的实验曝光每会话去重发送一次。

### 服务端（`remoteconfig.Service`）与 CLI（`game remoteconfig`）

- `remoteconfig.NewService` 在 Go 侧提供 `Evaluate(ctx, identity)`，并通过 HTTP 提供 `GET /v1/config`（按玩家求值的 JSON 响应，带 `ETag` / `If-None-Match` -> `304`、可选 `Authorization: Bearer` 鉴权、`X-Install-ID`、分析 `ProfileProvider` 画像补全和可选 Ed25519 `SigningKey` 签名）以及 `GET /v1/config/document`（带 `ETag` 的规范签名 YAML）。
- `Reload()` 与 `AutoReload: true` 支持无需重启原子热重载 `remoteconfig.yaml` 及可选的 `schedule.yaml`。两个文件各自独立加载：某个文件校验或验签失败时，它保留上一份有效版本，另一个文件照常更新；`AutoReload` 对一个损坏的文件只向 `OnReloadError` 报告一次，在文件再次改动之前不会重新读取。
- 签名的 `GET /v1/config` 响应只证明它由服务端生成，不证明它是为哪位玩家生成的：签名覆盖 `version`、`serial`、`values`、`exposures` 与 `update`，不含账号、安装 ID 或签发时间。它防止 CDN 或缓存篡改按玩家求值的结果，而响应与请求之间的对应关系由 HTTPS 保证。不要把按玩家求值的响应放进共享缓存，也不要在远程配置值里放机密或权益；这类内容应通过[经济系统](economy.md)等权威服务发放。
- `game remoteconfig keygen|check|sign|diff` 用于生成 Ed25519 密钥、校验配置文件（支持 `-verify -key` 与 `-schedule` 交叉校验）、签名并可选更新 `-serial`，以及输出两个版本间的语义差异（见 [CLI](cli.md#remoteconfig)）。
