---
title: 在中国大陆发布
description: 为中国大陆规划资质、隐私同意和应用商店。
group: 构建与发布
order: 166
---

为使用 NSGo Game 开发的游戏准备面向中国大陆玩家的发布工作：按顺序规划资质与备案流程、实现首次启动隐私同意弹窗与合规展示、处理缺少 Google Play 服务的 Android 设备，以及了解鸿蒙、小程序和小游戏预览目标的现状。

> 本页整理工程检查项、应用商店机制和官方入口链接，不构成法律意见。相关法规与各商店审核细则可能随时更新，提交前请以官方平台公告、出版单位或专业法律顾问的最新要求为准。

## 办理顺序与常见周期

在中国大陆发布游戏，排期通常由合规审批周期而非打包构建时间决定。国家新闻出版署（NPPA）的版号审批往往决定上线日期，而软著登记与 APP 备案需要提前与商店提交对齐。

| 步骤 | 目的 | 要求方 | 常见周期 |
| --- | --- | --- | --- |
| 1. 企业主体与 ICP 资质 | 注册中国大陆企业主体（营业执照）；商业化网络游戏自行运营通常还涉及 ICP 许可证（增值电信业务经营许可证），或委托具备资质的出版/运营单位。 | 备案接入商、出版单位、商店开发者账号 | 2–8 周 |
| 2. 计算机软件著作权登记（软著） | 向中国版权保护中心（CPCC）申请游戏软件著作权登记证书。 | 主流 Android 厂商商店、TapTap、版号申报 | 1–2 个月 |
| 3. APP 备案（工信部备案） | 按工业和信息化部（MIIT）要求，通过境内云服务/接入商（或小程序宿主平台）完成移动互联网应用程序备案，绑定应用包名（Bundle ID）及签名证书指纹。 | Apple App Store（中国大陆）、华为应用市场、各 Android 厂商商店、TapTap、鸿蒙、小程序 | 1–3 周 |
| 4. 网络游戏出版审批与 ISBN（版号） | 在付费下载、应用内购买或商业化运营前，经具备资质的出版单位向国家新闻出版署申请版号及 ISBN（国产与进口分队列审批）。 | Apple App Store（付费/内购游戏）、华为应用市场、各 Android 厂商商店、TapTap、商业化小游戏 | 数月至一年以上 |
| 5. 商店开发者账号与渠道包 | 完成各商店企业开发者认证、隐私与 SDK 清单填报，并按商店要求提交对应构建包。 | 各应用商店分别审核 | 每个商店 1–2 周 |

请在启动 APP 备案前确定最终的反向域名标识（`game.yaml` 与 `nsgo.yaml` 中的 `id`）以及 Android / 鸿蒙正式签名密钥库：APP 备案会同时绑定包名和签名证书的公钥 / MD5 指纹，各商店在审核时会核对上传包与备案信息是否一致。

## 游戏内必须展示的内容与时机

商店审核既会静态扫描安装包，也会在应用首次启动时动态监测网络请求和敏感接口调用。

### 首次启动隐私政策弹窗

中国大陆应用商店会拒审在玩家首次同意隐私政策之前就收集个人信息、读取设备标识符、上报统计/崩溃数据或初始化第三方 SDK 的应用。

1. 在进入主玩法、上报埋点或崩溃日志、初始化任何第三方 SDK 之前，先展示首次启动隐私政策弹窗。
2. 弹窗需包含简洁明了的数据收集与权限说明、可点击查看的完整隐私政策链接，以及明确的**同意**与**不同意**按钮。玩家选择**不同意**时，必须干净退出或停留在不收集任何数据的离线/浏览模式，不得读取设备标识或发送遥测数据。
3. 将玩家选择持久化到 `core.Storage`，后续启动不再重复弹窗（同时在设置页保留查看隐私政策和撤回同意的入口）。
4. 保持 `nsgo.yaml` 中的 `android.permissions` 最小化——仅声明游戏必需的权限，避免申请无关的设备识别类权限——并维护商店提审所需的第三方 SDK 共享清单（SDK 名称、提供方、使用目的、收集字段与隐私政策链接）。

`liveops.Analytics` 内置了显式同意门槛：默认处于 `liveops.ConsentUnknown`，在调用 `SetConsent(liveops.ConsentGranted)` 之前会直接丢弃所有 `Track` 调用（不发送，也不缓存供后续补发；详见[线上运营](liveops.md#统计分析)）。将 `liveops.CrashReporter` 上报与任何网络/SDK 初始化也置于同一份持久化同意状态之后：

```go
store := cx.Storage()
analytics := liveops.NewAnalytics(store, "privacy.analytics", myAnalyticsProvider)
analytics.SetClock(cx.Now)

// 玩家点击同意前，analytics.Track 会直接丢弃事件且不缓存。
// 将崩溃上报和任何第三方 SDK 初始化也绑定到同一同意状态：
reporter := liveops.NewCrashReporter(liveops.CrashOptions{
	Reporter: func(r liveops.CrashReport) {
		if analytics.Consent() == liveops.ConsentGranted {
			uploadCrashReport(r)
		}
	},
	Now: cx.Now,
})

// 首次启动隐私弹窗点击“同意”时调用：
onAgreePrivacy := func() {
	_ = analytics.SetConsent(liveops.ConsentGranted)
	initPostConsentServices()
}

// 点击“不同意”时调用：
onDisagreePrivacy := func() {
	_ = analytics.SetConsent(liveops.ConsentDenied)
	// 干净退出，或停留在零数据收集的离线模式。
}
```

### 健康游戏忠告、适龄提示与资质公示

- **健康游戏忠告**：在启动屏或登录界面醒目展示国家新闻出版署规定的 48 字《健康游戏忠告》（“抵制不良游戏，拒绝盗版游戏。注意自我保护，谨防受骗上当。适度游戏益脑，沉迷游戏伤身。合理安排时间，享受健康生活。”）。
- **适龄提示**：按中国音像与数字出版协会（CADPA）标准在起始画面与商店详情页展示适龄提示标识（如 8+、12+、16+、18+）。
- **版号与备案号公示**：按要求在启动屏、登录页或“关于”界面公示版号审批文号、ISBN、出版单位、著作权人以及 APP / ICP 备案号，并在各商店后台填报一致的信息。

`pkg/gameui` 提供 `gameui.NewHealthAdvisoryScreen`，内置 `gameui.ChinaHealthAdvisoryTitle`、`gameui.ChinaHealthAdvisoryText`、CADPA 适龄标识（`CADPAAge8Plus`、`CADPAAge12Plus`、`CADPAAge16Plus`、`CADPAAge18Plus`）或自定义 `AgeBadgeSlot` 插槽，以及可选的 `HealthAdvisoryDisclosure` 资质公示栏：

```go
advisory := gameui.NewHealthAdvisoryScreen(gameui.HealthAdvisoryConfig{
	AgeRating: gameui.CADPAAge12Plus,
	Disclosure: gameui.HealthAdvisoryDisclosure{
		ApprovalNumber: "国新出审〔2026〕0001号",
		ISBN:           "ISBN 978-7-000-00000-0",
		Publisher:      "示例出版单位",
		FilingNumber:   "京ICP备00000000号-1A",
	},
})
```

### 实名认证与未成年人防沉迷

在中国大陆商业化发行的网络游戏必须接入国家新闻出版署网络游戏防沉迷实名认证系统，强制执行未成年人游戏时长限制（未满 18 周岁玩家仅可在周五、周六、周日及法定节假日每日 20:00–21:00 北京时间游玩）、按年龄分级执行充值限额（未满 8 周岁禁止付费；8 至 15 周岁单次不超过 50 元、每月累计不超过 200 元；16 至 17 周岁单次不超过 100 元、每月累计不超过 400 元），并由服务端上报登录/登出行为，绝不能依赖客户端本地时钟。

NSGo Game 现已内置完整的服务端与客户端合规构件，无需引入第三方 SDK：

- **策略规则与节假日日历（`pkg/online/antiaddiction`）**：固定 UTC+8 北京时间（移动端无需内嵌 `time/tzdata`）、严格校验的版本化 YAML 节假日/调休工作日历（`ParseCalendar` / `LoadCalendarFromRoot`）、18 位居民身份证号校验（`ParseResidentID`，含 ISO 7064 Mod 11-2 校验位与闰年生日检查）、精确及保守按年月年龄计算（`AgeAt`、`AgeFromYearMonth`）、游客试玩规则（`GuestPolicy`）、以分为单位的整数充值上限（`SpendLimitFen`、`SpendAllowedFen`、`MonthKey`）与并发安全的 `SpendTracker`。
- **NPPA HTTP 客户端（`pkg/online/antiaddiction/nppa`）**：纯 Go 标准库实现 AES-128-GCM 请求体加密与 SHA-256 签名，覆盖 `/authentication/check`、`/authentication/query` 与支持单批最多 128 条记录的 `/behavior/collection/loginout`（`Client`、`BatchReporter`）。
- **账号服务集成（`pkg/online/accounts`）**：表结构第 4 版（`MemoryStore`、`sqlitestore`、`pgstore`）仅持久化认证状态 `Status`（`pending`、`verified`、`failed`）、出生年月与去标识化的 `PI`，绝不存储明文姓名或身份证号。配置 `Options.RealNameVerifier`、`Options.BehaviorReporter` 与 `Options.AntiAddiction` 即可通过 `POST /v1/me/realname` 提交实名认证、通过 `GET /v1/me/compliance` 查询当前游戏资格与倒计时提醒、在未成年人可玩时段外或游客试玩到期后拒绝游戏受众的 `Refresh`（返回 `403 play_window_closed` / `guest_trial_expired` / `realname_required`，同时保持 `ServiceAudience` 可用以便完成实名认证），并通过 `POST /v1/me/spend/check` 原子校验并记录按分月度消费。专用游戏服务器可在 21:00 CST 通过 `netplay` 的 `PeerByAccount` 定位并踢出在线未成年连接。
- **商店拉起前拦截（`pkg/online/liveops`）**：在 `PurchasesOptions.PreCheck` 或 `PurchasesOptions.PreCheckAsync` 中接入服务端充值限额检查，在弹出系统支付页之前拦截超限购买。

## 缺少 Google Play 服务时各在线包的行为

中国大陆销售的 Android 手机不预装 Google Play 服务（GMS）、Google Play 游戏服务、Google Play 结算服务和 Google Play 商店，且 Firebase Cloud Messaging（FCM）无法直接访问。下表列出 NSGo Game 中每一个 `pkg/online` 包在无 Google 服务 Android 设备上的表现及替代方案。

| 包 | 无 Google 服务状态 | 无 Google 服务 Android 上的行为与替代方案 |
| --- | --- | --- |
| `pkg/online/accounts` | 可用 | 自部署 HTTPS 账号服务（`apps/accountsd`，含 `accounts/authtoken`、`sqlitestore`、`pgstore`、`sqlstore`、`storetest`）。支持游客、邮箱密码，以及通过自定义 `IdentityVerifier` 对接微信、华为、TapTap、Apple 或小程序身份，不依赖 Play 游戏服务，并内置中国大陆实名认证（`VerifyRealName`）、`Refresh` 时段拦截、按分消费限额与登录/登出行为上报钩子。 |
| `pkg/online/achievements` | 部分可用 | 本地 `Tracker` 与 `Persist`（`core.Storage`）在所有平台均无 Google 依赖。`ServiceFor(core.OSAndroid)` 会选择 `PlayGames`，在无 Google Play 服务的 Android 设备（以及当前 NSGo `v0.3.4` 的 Android 整体；见[平台支持](platforms.md)）上 `SignIn` 会返回 `gameservices.ErrUnsupported`。可自行绘制游戏内成就界面，或通过 `Tracker.Connect` 挂载自定义 `Reporter`。 |
| `pkg/online/admin` | 可用 | 纯服务端的运维人员登录、角色与带审计的管理路由，供自部署守护进程使用（`pkg/online/admin`），无客户端或 Google 依赖。 |
| `pkg/online/admin/console` | 可用 | 运维控制台，由守护进程的管理监听地址从自身的源提供的 Web 应用；不从第三方主机或 CDN 加载任何内容，也不需要 Google 服务。 |
| `pkg/online/antiaddiction` | 可用 | 纯服务端的中国大陆未成年人游戏时段、带版本的 YAML 节假日/调休日历、18 位身份证校验、游客试玩策略、按分消费上限与并发安全的 `SpendTracker`，以及 `pkg/online/antiaddiction/nppa` 纯 Go 标准库 NPPA 实名认证与批量登录/登出上报客户端，无客户端或 Google 依赖。 |
| `pkg/online/audit` | 可用 | 纯服务端只追加 JSON Lines 审计日志（`pkg/online/audit`），无客户端或 Google 依赖。 |
| `pkg/online/backend` | 可用 | 纯服务端 HTTP 路由，组合自部署服务与游戏 RPC（`pkg/online/backend`），无客户端或 Google 依赖。 |
| `pkg/online/cloudsave` | 可用 | 自部署 HTTPS 云存档服务（`apps/cloudsaved`，含 `sqlitestore`、`pgstore`、`sqlstore`、`storetest`），由 `accounts/authtoken` 鉴权。推荐作为无 Google 服务 Android 与鸿蒙的云存档替代方案。 |
| `pkg/online/economy` | 可用 | 自托管服务端权威钱包与物品栏服务（`apps/economyd` 及 `sqlitestore`、`pgstore`、`sqlstore`、`storetest`），基于 `records.Tx` 与 `accounts/authtoken`，无 Google 依赖。 |
| `pkg/online/eos` | 不可用 | 面向桌面端 Epic Games Store 的 Epic Online Services purego 客户端；在 Android 及其他非桌面目标上 `Open` 返回 `ErrUnavailable`。Android 上不使用；无 Google 依赖。 |
| `pkg/online/gameserver` | 可用 | 纯服务端无头固定步长对局运行器、房间、匹配、健康检查与指标，无 Google 依赖。 |
| `pkg/online/httpfetch` | 可用 | 原生平台走 `net/http`、`js/wasm` 走浏览器 `fetch` 的 HTTP 客户端传输，无 Google 依赖。宿主没有 `fetch` 时（如小程序），游戏传入基于宿主请求 API 的 `TransportFunc`。 |
| `pkg/online/lan` | 可用 | 基于 NSGo 原生 DNS-SD（Bonjour/NsdManager/Avahi）的局域网游戏发布与发现（`pkg/online/lan`），附带确定性 RFC 6763 TXT 元数据，无 Google 依赖。 |
| `pkg/online/leaderboard` | 不可用 | `ProviderFor(core.OSAndroid)` 选择 `ProviderPlayGames`；缺少 Google Play 服务时 `Available()` 返回 `false`，`SignIn`/`Submit`/`Show`/`Scores` 返回 `ErrUnsupported`（iOS/macOS 上的 Game Center 仍正常）。请改用 [`pkg/online/leaderboard/selfhost`](leaderboard-selfhost.md)。 |
| `pkg/online/leaderboard/selfhost` | 可用 | 自部署跨平台 HTTPS 排行榜服务（`apps/leaderboardd`），由 `accounts/authtoken` 鉴权。推荐用于无 Google 服务 Android、鸿蒙、桌面端与 Web。 |
| `pkg/online/liveops` | 部分可用 | `CrashReporter`（及 `liveops/crashreport`）、`liveops/schedule`、`liveops/remoteconfig`（及客户端 `RemoteConfig`）、显式同意门控的 `Analytics`（`BatchProvider` 及自部署 `liveops/analytics` / `pgstore` / `apps/analyticsd`）、`CloudClient`（对接 `cloudsave`）、`DirCloud`、`Reminders`（系统原生本地通知）以及 `MiniGame` 模式下的 `Purchases`（通过 `miniprogram.RequestPayment` 调起微信小游戏虚拟支付并将 `-15009` 映射为 `antiaddiction.ErrSpendCapExceeded`）均不依赖 Google 服务。`PlatformCloud` 在 Android 上选择 `CloudProviderPlayGames` 并返回 `ErrCloudUnavailable`，请改用 `CloudClient`。商店模式下的 `Purchases` 在 Android 上不可用（返回 `core.PurchasesUnavailable`；[nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369)、[nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)；中国大陆 iOS 上 Apple StoreKit 可用）。`ReviewPrompt` 在 `CanRequestReview()` 为 `false` 时安全空操作。远程推送目前在所有平台均不可用（[nsgo#59](https://github.com/nsgo-dev/nsgo/issues/59)、[nsgo#1323](https://github.com/nsgo-dev/nsgo/issues/1323)）。 |
| `pkg/online/netplay` | 可用 | 纯 Go 实现的 UDP、WebSocket、WebTransport 与回环传输（含 `netplay/wire`、`netplay/roomstate` 以及基于物理的 `netplay/lagcomp` 查询），无 Google 依赖。建议部署在已完成 ICP 备案的中国大陆服务器与域名上以保证连通性与延迟。 |
| `pkg/online/netplay/lagcomp` | 可用 | 基于物理的服务端延迟补偿查询，使用最近的 2D 与 3D 命中体并限制回溯范围，无 Google 依赖。 |
| `pkg/online/portmap` | 可用 | 纯 Go 原生路由器端口映射（`pkg/online/portmap`），依次尝试 PCP、NAT-PMP 与 UPnP IGD v2/v1，内置双层 NAT/CGNAT 检测与后台续租；无 Google 依赖（Web 端返回 `ErrUnsupported`，位于运营商级 NAT 后应回退到 `netplay.RelayTransport`）。 |
| `pkg/online/presence` | 不可用 | 仅限桌面端的丰富状态集成（Steam `ISteamFriends` 与 Discord 本地 IPC）；在 Android、iOS 与 Web 上返回 `ErrUnavailable`。无 Google 依赖（中国大陆桌面端 Steam 可用，Discord 通常不可达）。 |
| `pkg/online/realtime` | 可用 | 自部署实时 WebSocket、在线状态广播与持久通知收件箱（`pkg/online/realtime`，含 `client`、`sqlstore`、`sqlitestore`、`pgstore`、`storetest`）；原生与 Web 均为纯 Go 实现，无 Google 或 Firebase Cloud Messaging 依赖。 |
| `pkg/online/records` | 可用 | 纯服务端版本化 JSON 记录（`pkg/online/records`），无客户端或 Google 依赖。 |
| `pkg/online/servicehealth` | 可用 | 自托管守护进程和游戏服务器的纯服务端部署端点（`/healthz`、`/readyz`、Prometheus `/metrics`，`pkg/online/servicehealth`），无客户端或 Google 依赖。 |
| `pkg/online/social` | 可用 | 纯服务端好友、屏蔽、群组、队伍与聊天（`pkg/online/social`），无客户端或 Google 依赖。 |
| `pkg/online/steam` | 不可用 | Steam 成就、统计、排行榜与丰富状态的 Steamworks 边界；需要游戏提供桌面端 Steamworks `Driver`，没有时返回 `ErrUnavailable`。无 Google 依赖（中国大陆桌面端 Steam 可用）。 |
| `pkg/online/steamworks` | 不可用 | 仅限桌面端的 Steamworks 客户端（purego）；在 Android、iOS 与 Web 上返回 `ErrUnavailable`。无 Google 依赖（中国大陆桌面端 Steam 可用）。 |
| `pkg/online/storeverify` | 可用 | 纯服务端的 Apple App Store StoreKit 2 JWS 交易与 Server Notifications V2 校验（内置 Apple Root CA - G3），以及 ES256 促销优惠签名（[liveops](liveops.md)），无客户端或 Google 依赖（适用于中国大陆 iOS App Store 发行）。 |
| `pkg/online/storeverify/wechatpay` | 可用 | 纯服务端的微信小游戏虚拟支付订单签名、`Client.QueryOrder` 查单对账（`POST /wxa/game/queryorderinfo`）、支持安全模式解密的推送 URL 端点，以及按 `OutTradeNo` 只发货一次的道具发货推送处理，附内存、SQLite 与 Postgres 发货存储（[liveops](liveops.md)），无客户端或 Google 依赖。 |
| `pkg/online/voice` | 可用 | 纯 Go 语音聊天，内置 IMA-ADPCM 与 PCM 编解码、抖动缓冲、语音活动检测，以及经 `pkg/online/netplay` 转发全局、队伍、小队与 2D/3D 近距离频道的权威中继；麦克风采样来自游戏提供的 `CaptureSource`（例如由 NSGo 麦克风采集写入的 `BufferCapture`），播放经由 `pkg/sound`。无 Google 依赖。 |
| `pkg/online/wsclient` | 可用 | 原生与浏览器 `js/wasm` 通用的纯 Go RFC 6455 WebSocket 客户端，无 Google 依赖（小程序暂不可用，见 [nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)）。 |

### 自部署替代组合

如需在 iOS、无 Google 服务 Android、桌面端与 Web 上提供一致的账号、云存档与排行榜体验：

1. 部署 [`pkg/online/accounts`](accounts.md)（`apps/accountsd` 或集成自定义 `IdentityVerifier` 的自有服务）签发短期 Ed25519 令牌。
2. 部署 [`pkg/online/cloudsave`](cloudsave.md)（`apps/cloudsaved`），客户端使用 `liveops.CloudClient` + `liveops.CloudSyncer`（`SyncAsync`）替代 `liveops.PlatformCloud`。
3. 部署 [`pkg/online/leaderboard/selfhost`](leaderboard-selfhost.md)（`apps/leaderboardd`）替代 `pkg/online/leaderboard`。
4. 成就进度通过 `achievements.Tracker` 与 `Persist(cx.Storage(), ...)` 留在本地，必要时通过自定义 `achievements.Reporter` 同步到自有后端。
5. 所有接口通过已完成 ICP 备案的中国大陆域名和 HTTPS 证书对外提供，以满足网络稳定性与商店合规要求。

## 各商店与平台说明

### Apple App Store（中国大陆）

- 在 App Store Connect 启用中国大陆地区上架前，必须填写工信部 APP 备案号。
- 付费下载或含应用内购买的游戏还必须在 App Store Connect 填报国家新闻出版署版号。
- Apple 原生服务不依赖 Google：StoreKit 应用内购买（`liveops.Purchases` 搭配 `apple.purchases: true`）、Game Center（`achievements`、`leaderboard`）、iCloud（`liveops.PlatformCloud`）以及 StoreKit 评分提示（`liveops.ReviewPrompt`）在中国大陆 iOS 设备上均可正常工作。

### Android 厂商商店与 TapTap

华为应用市场（Android）、小米应用商店、OPPO、vivo、荣耀与 TapTap 各自独立运作，均有独立的开发者后台、提审队列与隐私合规扫描器。

- **提交已签名的正式 `.apk`，而非 `.aab`**：中国大陆 Android 商店普遍分发已签名的 64 位（`arm64-v8a`）`.apk`，而非 Google Play 的 `.aab`。构建时请使用 `-channel direct`（不要使用会输出 `.aab` 的 `-channel store`）并配置正式签名密钥库：
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    go tool game release -channel direct -target android
  ```
  或以 `GOFLAGS=-tags=release` 直接调用 `nsgo build`：
  ```sh
  NSGO_KEYSTORE_PASSWORD="$STORE_PW" NSGO_KEY_PASSWORD="$KEY_PW" \
    GOFLAGS=-tags=release go tool nsgo build -channel direct -target android_arm64 \
    -keystore certs/upload.p12 -key-alias upload
  ```
- **渠道 SDK 与支付**：厂商联运（渠道服）通常要求接入各商店的渠道 SDK（登录、渠道支付、防沉迷、更新/退出弹窗）并分别打渠道包。NSGo 不内置各厂商专有渠道 SDK，且 Android 结算服务尚未在 NSGo 中实现（[nsgo#1369](https://github.com/nsgo-dev/nsgo/issues/1369)、[nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)）。TapTap 常用于官服 APK 分发与测试。
- **在无 Google 服务的真机上验证**：提审前务必确认登录、存档、排行榜/成就及购买入口在缺少 Google Play 服务时能优雅降级，不会卡死或崩溃。
- **目标 SDK 与权限**：按各商店当前规范设置 `android.target_sdk`，并在 `nsgo.yaml` 的 `android.permissions` 中仅声明最小权限集合。

### 鸿蒙（HarmonyOS NEXT 华为应用市场）

HarmonyOS NEXT 仅运行原生鸿蒙安装包（`.hap` / `.app`），无法运行 Android APK。

- **构建与签名（预览阶段）**：NSGo 提供预览版 `harmonyos` 目标（在 ArkWeb 中运行 WebAssembly，并由 ArkTS/ArkUI 宿主绘制界面），输出 `<name>-<version>-harmonyos.hap`：
  ```sh
  NSGO_HARMONY_KEYSTORE_PASSWORD="$STORE_PW" NSGO_HARMONY_KEY_PASSWORD="$KEY_PW" \
    GOFLAGS=-tags=release go tool nsgo build -target harmonyos
  ```
  签署正式发布 HAP 需要 OpenHarmony SDK（`OHOS_BASE_SDK_HOME`，API 26）、`hvigorw`、Java（`hap-sign-tool.jar`）以及在 `nsgo.yaml` 中配置 AppGallery Connect 正式签名材料（详见 [NSGo 构建指南——HarmonyOS](https://nsgo.dev/docs/building/#harmonyos)）：
  ```yaml
  harmonyos:
    signing:
      keystore: signing/app.p12
      key_alias: app
      certificate: signing/app.cer
      profile: signing/app.p7b
  ```
  在项目目录中运行 `go tool nsgo doctor` 可校验签名配置和描述文件中的包名。
- **NSGo `v0.3.4` 预览阶段限制**：`harmonyos` 属于实验性预览目标，目前尚不满足正式游戏发布条件。如[平台支持](platforms.md)所述，当前仍缺少 3D GPU 视图、音频（`CanPlayAudio()` 为 `false`）、手柄、触觉反馈、运动传感器、持久化 `core.Storage`（目前仅内存存储）、原生本地通知、UDP、游戏服务以及鸿蒙 IAP Kit（[nsgo#1521](https://github.com/nsgo-dev/nsgo/issues/1521)、[nsgo#1320](https://github.com/nsgo-dev/nsgo/issues/1320)、[nsgo#1370](https://github.com/nsgo-dev/nsgo/issues/1370)）。
- **应用市场上架要求**：HarmonyOS NEXT 应用上架同样需要鸿蒙 APP 备案（绑定鸿蒙包名与签名公钥）、软件著作权、隐私声明，商业化游戏还需国家新闻出版署版号。

### 小程序（微信、QQ、抖音、支付宝）

NSGo 提供实验性目标 `miniprogram_wechat`、`miniprogram_qq`、`miniprogram_alipay` 与 `miniprogram_douyin`，在 `dist/releases/miniprogram/<platform>` 生成对应开发者工具工程，并在 `nsgo.yaml` 的 `miniprogram.appid` 中填写各平台 AppID：

```sh
GOFLAGS=-tags=release go tool nsgo build -target miniprogram_wechat
```

- **备案与审核**：小程序通过各宿主平台后台直接办理小程序备案。商业化/含内购的小游戏同样需要软著与版号（仅广告变现或非内购小游戏的最新规则请查阅各宿主平台官方文档）。
- **NSGo `v0.3.4` 实验阶段限制**：如[平台支持](platforms.md)所述，小程序受 2 MB 压缩包体上限约束，且当前缺少 3D GPU 视图、音频、着色器（`nsgo_noshader`）、手柄，以及浏览器标准 `fetch`/`WebSocket` 全局对象（[nsgo#1505](https://github.com/nsgo-dev/nsgo/issues/1505)）。本地存档可通过 `save.StorageBackend(cx.Storage(), ...)` 写入宿主存储，NSGo 亦提供 `core.SignInMiniProgram` 用于宿主登录。

### 小游戏（微信、抖音）

NSGo 提供实验性目标 `minigame_wechat` 与 `minigame_douyin`（[nsgo#2671](https://github.com/nsgo-dev/nsgo/issues/2671)），`minigame` 同时指代两者，`all` 不包含它们。每个目标会在 `dist/releases/minigame/<platform>` 生成小游戏工程（`game.js`、`game.json`，以及 `compileType` 为 `game` 的 `project.config.json`），AppID 填在 `nsgo.yaml` 的 `minigame.appid` 下（小游戏的 AppID 与开发者小程序的不同；未设置时 NSGo 会回退到 `miniprogram.appid` 并给出警告），屏幕方向填在 `minigame.orientation`。`game.yaml` 中的 `minigame` 导出预设通过 `go tool game release` 构建它们：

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

- **包体限制**：微信小游戏主包上限 4 MB、整个游戏上限 30 MB；抖音小游戏主包上限 4 MB，每个分包和整个游戏上限 20 MB。NSGo 把 Go 模块放在单独的分包中，任一包超限时构建失败。`game release` 运行期间，预设的 `delivery.subpackages` 会以 `nsgo.yaml` 的 `minigame.subpackages` 交给 NSGo，因此 NSGo 检查主包时这些资源组已经移出主包（见[资源交付与包容量上限](shipping.md#资源交付与包容量上限)）；未列出的资源组留在主包。
- **发布**：`go tool nsgo publish miniprogram -target minigame_wechat -version 1.2.0 -desc "新关卡"` 上传构建好的工程，`-preview qr.png` 上传预览版本并写出二维码，`-check` 只询问这台机器能否上传（微信上传密钥的 IP 白名单、抖音的 `tmg login`）。编辑器的上传审核运行的是同一条命令（见[微信与抖音小游戏和小程序发布](shipping.md#微信与抖音小游戏和小程序发布)）。
- **限制**：小游戏使用 `nsgo_noshader` 构建，目前没有 GPU 视图、着色器和手柄；它在屏幕画布上绘制，并通过宿主的音频上下文播放声音。见[平台支持](platforms.md)。

## 官方参考链接

- [国家新闻出版署（NPPA）](https://www.nppa.gov.cn/)——网络游戏审批信息与政策公告
- [国家新闻出版署网络游戏防沉迷实名认证系统](https://wlc.nppa.gov.cn/)——实名认证与行为数据上报接口文档及入口
- [工业和信息化部政务服务平台（ICP / APP 备案管理系统）](https://beian.miit.gov.cn/)——ICP 与移动应用备案查询与规定
- [中国版权保护中心（CPCC）](https://www.ccopyright.com.cn/)——计算机软件著作权登记
- [中国音像与数字出版协会（CADPA）](https://www.cadpa.org.cn/)——网络游戏适龄提示团体标准
- [Apple App Store Connect 中国大陆支持](https://developer.apple.com/cn/support/app-store-connect/)——中国大陆 APP 备案号与版号提交流程
- [华为开发者联盟与 AppGallery Connect](https://developer.huawei.com/consumer/cn/doc/)——Android 应用市场及 HarmonyOS NEXT 签名与发布文档
- Android 厂商与分发后台：[小米开放平台](https://dev.mi.com/)、[OPPO 开放平台](https://open.oppomobile.com/)、[vivo 开放平台](https://dev.vivo.com.cn/)、[荣耀开发者服务平台](https://developer.honor.com/)、[TapTap 开发者中心](https://developer.taptap.cn/)
- 小程序开发文档：[微信](https://developers.weixin.qq.com/miniprogram/dev/framework/)、[QQ](https://q.qq.com/wiki/)、[抖音](https://developer.open-douyin.com/)、[支付宝](https://opendocs.alipay.com/mini)
- [NSGo 构建指南](https://nsgo.dev/docs/building/)——鸿蒙、小程序与 Android 密钥库配置详情

### 可复用的合规策略检查

`pkg/online/antiaddiction` 在固定 UTC+8 北京时间下评估未成年人游戏时段（`Window`、`Calendar.Allowed`、`Calendar.GraceRemaining`），加载严格校验的版本化节假日/调休日历（`ParseCalendar`、`LoadCalendarFromRoot`），校验 18 位居民身份证号（`ParseResidentID`），管理游客试玩窗口（`GuestPolicy`），并按人民币元或整数分实施单笔与北京自然月消费上限（`SpendLimit`、`SpendAllowed`、`SpendLimitFen`、`SpendAllowedFen`、`SpendTracker`）。结合 `pkg/online/antiaddiction/nppa`（`Client`、`BatchReporter`）、`pkg/online/accounts`（`Options.RealNameVerifier`、`Options.BehaviorReporter`、`Options.AntiAddiction`）、`liveops.PurchasesOptions.PreCheck` 以及 `gameui.NewHealthAdvisoryScreen` 即可组成完整的端到端防沉迷合规链路。
