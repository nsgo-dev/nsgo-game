---
title: accounts
description: 在自己的服务器上提供可升级为邮箱或其他登录方式的游客账号。
group: 联机与在线服务
order: 136
---

`github.com/nsgo-dev/nsgo-game/pkg/online/accounts` 是可自行部署的玩家账号服务。玩家以游客身份开始，之后可升级为邮箱账号，或绑定 OAuth 与平台身份（Game Center、Play Games、Steam），数据不会丢失；每台设备都会拿到短时效令牌，游戏服务器离线即可校验。

该服务是服务端代码，放在独立的包里。不导入它们的游戏客户端或游戏服务器不会链接它们的任何依赖（`golang.org/x/crypto` 的 argon2id、SQLite 与 Postgres 驱动）；只校验令牌的游戏服务器只导入 `accounts/authtoken`，它只依赖标准库和 YAML 包。

| 包 | 内容 |
| --- | --- |
| `accounts` | `Service`、`Config`、`Store` 接口、`MemoryStore`、argon2id 密码哈希与 HTTP `Handler` |
| `accounts/accountwire` | 服务与 `liveops.Account` 共用的账号、资料与身份类型、`Secret`、`ServiceAudience` 和错误哨兵；只依赖标准库 |
| `accounts/authtoken` | Ed25519 令牌 `Signer` 与离线 `Verifier`、`KeySet` YAML 文件和 PEM 签名密钥 |
| `accounts/sqlitestore` | 存于 SQLite 文件的 `Store`（纯 Go，无 cgo）；本地开发、测试或带持久卷的单节点 |
| `accounts/pgstore` | 存于 Postgres 的 `Store`，可供多个服务进程共享（生产环境） |
| `accounts/sqlstore` | 两种存储共用的 SQL 表结构与查询 |
| `accounts/storetest` | `Store` 契约测试，用于自己实现的存储 |
| `accounts/identity` | OIDC、Sign in with Apple、Apple Game Center、Google Play Games 与 EOS Connect 校验器，以及 Steam 和小程序提供方的脱敏兑换适配器 |
| `apps/accountsd` | 支持游客与邮箱账号的独立 HTTP 服务器 |
| `liveops` | 游戏端客户端 `Account`，在 `cx.Secrets()` 中保存会话、刷新令牌并绑定平台登录 |

生产环境请使用 Postgres（`accounts/pgstore`）。`accounts/sqlitestore` 用于本地开发、测试或自行备份的单节点，`MemoryStore` 仅用于测试；详见[部署后端服务](backend-deploy.md)。

## 账号、会话与令牌

账号是一个永久的随机 ID。游戏为玩家保存的一切（存档、进度、购买记录）都以这个 ID 为键：绑定邮箱或身份都不会改变它，所以升级后的游客保留自己的数据。

每次登录都返回 `Credentials`：

- `Session` 是设备保存的长期密钥。用 `Refresh` 换取新令牌，用 `SignOut` 吊销。对游客来说，它是回到账号的唯一凭据。
- `Token` 是游戏发给自家服务器的短时效签名令牌，在配置的 `tokenTTL` 后过期，而且只对游戏服务器有效：见[令牌受众](#令牌受众)。
- `Created` 表示这次登录是否新建了账号。

```go
svc, err := accounts.New(cfg, accounts.Options{
	Store:      store,
	Key:        key, // 来自 authtoken.ParsePrivateKey
	Identities: map[string]accounts.IdentityVerifier{"gamecenter": gameCenter, "steam": steam},
	Logger:     slog.Default(),
})

guest, _ := svc.CreateGuest(ctx)                                  // 立即开玩
_ = svc.LinkEmail(ctx, guest.AccountID, "ada@example.com", pass)  // 升级，ID 不变
again, _ := svc.SignInEmail(ctx, "ada@example.com", pass)         // 第二台设备
fresh, _ := svc.Refresh(ctx, again.Session)                       // 新令牌
saves, _ := svc.RefreshFor(ctx, again.Session, "cloudsave")       // 云存档用的令牌
```

| 方法 | 作用 |
| --- | --- |
| `CreateGuest` | 新建既无邮箱也无身份的账号（配置了 `disableGuests` 时返回 `ErrGuestsDisabled`） |
| `Register` | 用邮箱和密码新建账号 |
| `LinkEmail` | 为没有邮箱的账号设置邮箱和密码 |
| `SignInEmail` | 用邮箱和密码登录 |
| `SignInIdentity` | 用身份提供方的凭据登录，身份是新的时会新建账号 |
| `LinkIdentity` | 把身份提供方的身份绑定到账号 |
| `ChangePassword` | 校验旧密码后替换邮箱账号的密码，并让其他所有设备退出登录 |
| `RequestEmailVerification` / `VerifyEmail` | 通过 `Options.Mailer` 发送一次性验证码 / 核销验证码并设置 `Profile.EmailVerified` |
| `RequestPasswordReset` / `ResetPassword` | 发送一次性密码重置码（不存在的邮箱应答相同）/ 核销重置码、设置新密码并撤销所有会话 |
| `UnlinkIdentity` | 移除身份提供方，但不会移除账号最后一种登录方式 |
| `Refresh` / `SignOut` | 为会话签发新的游戏服务器令牌 / 吊销会话 |
| `RefreshFor` | 为会话签发给其他受众的新令牌：`ServiceAudience` 或 `audiences` 中的一项 |
| `Profile` | 账号、邮箱、`EmailVerified` 及已绑定的身份；`Profile.Guest` 表示是否为游客 |

错误有 `ErrNotFound`、`ErrTaken`（邮箱或身份属于另一个账号）、`ErrAlreadyLinked`、`ErrLastCredential`、`ErrInvalidCredentials`（从不说明错的是邮箱、密码还是会话）、`ErrInvalidEmail`、`ErrInvalidCode`（从不说明验证码是不存在、已过期、已使用还是用途不符）、`ErrEmailUnverified`、`ErrRateLimited`、`ErrMailDisabled`、`ErrWeakPassword`、`ErrUnknownProvider` 和 `ErrUnknownAudience`（`RefreshFor` 请求了配置没有提供的受众）。

## 身份

`IdentityVerifier` 把设备拿到的凭据转换成身份提供方给该玩家的稳定标识（subject）：

```go
steam := identity.Steam(func(ctx context.Context, ticket string) (string, error) {
	return steamWebAPI.AuthenticateUserTicket(ctx, ticket) // SteamID
})

apple := identity.Apple("com.example.game")
```

`accounts/identity` 会通过 JWKS 端点校验 OIDC ID 令牌和 Apple 签名身份令牌（RS256、ES256 或 EdDSA），并检查签发方、受众、过期时间、not-before 与签名；被拒绝的令牌返回包装了 `identity.ErrInvalidToken` 的错误。它不校验 nonce：发送了 nonce 的游戏需要自行比对令牌中的 `nonce` 声明。内置校验器还涵盖 Apple Game Center 公钥签名（`identity.GameCenter`，仅允许 HTTPS `*.apple.com` 证书地址）、Google Play Games Services 授权码/ID 令牌/访问令牌（`identity.PlayGames`）以及 Epic Online Services Connect ID 令牌（`identity.EOSConnect`）。`identity.Steam` 和 `identity.MiniProgram` 包装游戏自己的服务端兑换回调，并脱敏提供方错误。游戏可在提供方名称中使用 `a-z`、`0-9`、`.`、`_`、`-`，最长 32 个字符。

绑定身份后，第二台设备可以用 `SignInIdentity` 登录同一账号。每个账号对每个提供方最多绑定一个身份，一个身份只属于一个账号：绑定已属于其他账号的身份会返回 `ErrTaken`。两台设备同时用一个新身份登录，只会得到同一个账号。

校验器的错误可能引用凭据本身，所以服务从不把它返回给调用方，也不写进日志；调用方得到的是 `ErrInvalidCredentials`。

## 令牌受众

令牌在受众（audience）里写明它只给哪一个使用方，每个使用方只接受自己的受众：

| 受众 | 谁接受 | 设备怎样拿到 |
| --- | --- | --- |
| 配置中的 `audience`（`my-game`） | 游戏服务器，用 `authtoken.NewVerifier` | 每次登录、`Refresh` |
| `accounts`（`ServiceAudience`） | 服务自己的 `GET /v1/me`、`POST /v1/link/*`、密码和身份管理接口 | `RefreshFor(session, "accounts")` |
| `audiences` 中的一项（`cloudsave`、`leaderboard`） | 对应的服务，用 `authtoken.NewVerifierFor` | `RefreshFor(session, "cloudsave")` |

玩家会把游戏服务器令牌发给它加入的每一台服务器，运营这台服务器的人在令牌过期前都可以重放它。云存档、排行榜和账号服务都拒绝这种令牌，所以游戏服务器只能知道玩家是谁：它读不到、覆盖不了也清除不了玩家的存档，不能替玩家提交分数，也不能给玩家的账号绑定邮箱或身份。设备的会话只留在设备上，发给每个服务的只是该服务的令牌。

## 在游戏服务器上校验令牌

令牌是用 Ed25519 签名（`"alg": "EdDSA"`）的紧凑 JWT，包含签发方、作为 subject 的账号 ID、受众、签发与过期时间以及随机 ID。游戏服务器从密钥集文件加载服务的公钥，无需网络请求即可校验每个令牌：

```go
data, _ := os.ReadFile("keys.yaml")
ks, err := authtoken.ParseKeySet(data)
v, err := authtoken.NewVerifier(ks)
v.Leeway = 5 * time.Second // 两台机器之间的时钟偏差

claims, err := v.Verify(tok)
if err != nil { /* 拒绝该玩家 */ }
player := claims.Subject // 账号 ID
```

`NewVerifier` 接受密钥集的受众，即游戏服务器的受众。代表玩家行事的服务则用 `authtoken.NewVerifierFor(ks, "cloudsave")` 校验自己的受众。`Verify` 检查签名、签发方、受众和有效期，错误包装 `ErrMalformed`、`ErrUnknownKey`、`ErrSignature`、`ErrIssuer`、`ErrAudience`、`ErrExpired` 或 `ErrNotYetValid`。长于 `MaxLength` 的令牌在做任何处理前就被拒绝。subject 须为 1 到 `MaxSubjectBytes`（128）字节、不含控制字符（U+0000 至 U+001F、U+007F 至 U+009F）的合法 UTF-8，由 `authtoken.ValidSubject` 检查：`Signer.IssueFor` 拒绝其他 subject，`Verify` 把携带这种 subject 的令牌报告为 `ErrMalformed`。云存档、实时、经济、收件箱、社交与自托管排行榜都按同一规则接受账号 ID（服务自留的 ID 除外），所以游戏服务器自行签发的 subject（如 `steam:<id>`）要么在所有这些服务中都可用，要么都不可用。被吊销的会话无法再换取新令牌，但已签发的令牌在过期前仍然有效，所以 `tokenTTL` 要设得短一些。

密钥集文件：

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
keys:
  - id: 2317febd373fcbcd
    key: hze+0cYruVRddgjkbHzgCeWWJbEsBkn6K8JNHRDf6Wg=
```

每个 `id` 是公钥 SHA-256 前 8 字节的十六进制，必须与公钥一致。轮换签名密钥时，先把新公钥加在旧公钥旁边，把新文件发给游戏服务器，再让服务切换到新密钥，等旧密钥签发的最后一批令牌过期后删掉旧公钥。把旧公钥也交给服务，即 `Options.KeySet`（或 `accountsd serve -keyset keys.yaml`）：服务会接受用密钥集中任一密钥签名的 bearer 令牌，`GET /v1/keys` 也会先返回签名密钥、再返回这些公钥，所以重启前签发的令牌在服务和游戏服务器上都继续有效，直到旧公钥从文件中删掉。

## 配置

服务读取带版本号的 YAML 文件：

```yaml
version: 1
issuer: https://accounts.example.com
audience: my-game
audiences:
  - cloudsave
  - leaderboard
tokenTTL: 15m
password:
  minLength: 10
  argon2id:
    time: 2
    memoryKiB: 19456
    threads: 1
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9101
```

| 字段 | 含义 |
| --- | --- |
| `version` | 结构版本，`1` |
| `issuer` / `audience` | 写入每个令牌，校验器会检查；`audience` 指游戏服务器和密钥集，不能是 `accounts` |
| `audiences` | 设备可以用 `RefreshFor` 为之换取令牌的其他服务，例如 `cloudsave` 和 `leaderboard`；不能是游戏的受众，也不能是始终可用的 `accounts`；为空时省略 |
| `tokenTTL` | 令牌有效期，`1s` 到 `24h` 之间的整秒数 |
| `disableGuests` | 拒绝 `CreateGuest`，每个账号都必须从邮箱或身份开始 |
| `requireVerifiedEmail` | 在账号邮箱验证前，以 `ErrEmailUnverified`（`403 email_unverified`）拒绝 `SignInEmail` |
| `password.minLength` | 密码最少字符数，至少 8；密码最长 1024 字节 |
| `password.argon2id` | argon2id 成本：迭代次数、以 KiB 计的内存和并行度 |
| `allowedOrigins` | 允许其页面调用服务的网页 origin；为空时省略 |
| `metrics` | `accountsd serve` 在这个地址上提供 `/healthz`、`/readyz` 和 `/metrics`，例如 `127.0.0.1:9101`，使用独立的监听器（见[健康检查与指标](backend-deploy.md#健康检查与指标)）；未设置时省略，此时这些端点都不存在 |
| `mail` | 邮箱验证和密码重置码的可选配置（`codeTTL`、`rateLimit`、`rateWindow`，默认 `15m` / `3` / `15m`）以及 `accountsd` 的 SMTP 投递配置（`from`、`smtp.host`、`smtp.port`、`smtp.username`、`smtp.passwordEnv`、`smtp.tls`、`templates`、`defaultLocale`）；未设置时省略 |

`ParseConfig` 拒绝未知字段、多余的文档、越界的值、不带端口的 `metrics` 地址，以及重复或带路径、查询、片段、用户信息、通配符、1 到 65535 以外端口或 `http`、`https` 以外协议的 origin。`Config.Marshal` 写出规范形式：按上表顺序写出字段，时长用最短写法（`15m` 而不是 `15m0s`），`disableGuests` 和 `requireVerifiedEmail` 只在为 true 时写出，`audiences` 和 `allowedOrigins` 只在有条目时写出，`metrics`、`mail` 和 `admin` 只在设置时写出。规范形式的文件（例如 `Marshal` 或 `accountsd init` 写出的文件）读入再写出不会变化；手写的文件若顺序或写法不同，会被规范化。`DefaultConfig` 返回上面展示的设置，不含 origin。没有 `audiences` 的版本 1 文件仍可读入，但这样的服务只为游戏服务器和它自己签发令牌，所以要加上它所服务的云存档和排行榜服务的受众。

## 密码与密钥

- 密码只以 PHC 格式的 argon2id 哈希保存（`$argon2id$v=19$m=19456,t=2,p=1$salt$hash`），默认使用 OWASP 推荐的成本。用旧成本哈希的密码在登录时会按当前配置重新哈希。`Options.MaxConcurrentHashes` 限制同时运行的哈希数量，避免一波登录耗尽服务器内存。
- 拒绝一个不存在的邮箱所花的时间与拒绝错误密码相同，所以登录不会暴露某个邮箱是否有账号。`Register` 和 `LinkEmail` 则会暴露：邮箱已属于某个账号时它们返回 `ErrTaken`（`409 taken`），任何人不需要密码就能在这里试探一个邮箱。请按客户端对这些请求限流。
- `Register`、`LinkEmail`、`ChangePassword` 与 `ResetPassword` 拒绝字符数少于 `password.minLength` 或字节数超过 `MaxPasswordBytes` 的密码，返回 `ErrWeakPassword`。`accounts.ValidatePassword` 不做哈希、按同一规则检查，客户端表单可以在提交前先校验密码。
- 会话密钥和邮箱验证 / 密码重置码都是 256 位随机数；存储里只保存其 SHA-256，并在常量时间内比对。
- `ChangePassword(ctx, account, keep, old, new)` 会结束账号除 `keep`（发起修改的设备的会话）之外的所有会话，用泄露的密码登录过的设备从此无法再刷新。`keep` 为零值时所有会话都会结束，包括调用方自己的；`keep` 属于其他账号时返回 `ErrInvalidCredentials`。在修改前一刻刚校验过旧密码的登录会得到 `ErrInvalidCredentials`，而不是一个在修改后仍然有效的会话；按新成本重新哈希旧密码也无法撤销修改。已签发的令牌在过期前仍然有效。
- `RequestEmailVerification` 与 `RequestPasswordReset` 签发短时效、一次性验证码（`mail.codeTTL`，默认 `15m`），按邮箱地址限流（每 `mail.rateWindow` 内最多 `mail.rateLimit` 次，默认每 `15m` 3 次），并通过 `Options.Mailer` 发送（`MailVerifyEmail` / `MailPasswordReset`，支持通过 `WithMailLocale` 传入语言区域）。`RequestPasswordReset` 对不存在（或被封禁）的邮箱返回与已知邮箱相同的应答并消耗同等时间，对两者施加相同的限流，并在记录日志后吞掉投递失败错误，防止枚举账号。`ResetPassword` 核销重置码、设置新密码并原子地撤销该账号的所有会话。开启 `requireVerifiedEmail: true` 时，`SignInEmail` 仅在密码校验通过后才返回 `ErrEmailUnverified`（`403 email_unverified`）。
- `UnlinkIdentity` 拒绝移除最后一种登录方式（`ErrLastCredential`）：存储在同一步里完成检查和移除，两台设备同时解绑账号的两个身份时不会都成功。
- `Credentials.Session` 与 `Credentials.Token` 是 `Secret` 值，打印、写日志和序列化时都显示为 `[redacted]`；只有真正要发送它的地方才调用 `Reveal` 取值。服务只记录账号事件（创建、登录、绑定、验证、重置）及账号 ID 和提供方名称，从不记录密码、会话密钥、令牌、验证码或身份凭据。
- 签名密钥是以 `0600` 权限写入的 PKCS #8 PEM 文件；Postgres DSN 从环境变量读取，不放在命令行上。

## 存储

`Store` 是服务保存记录的接口。实现必须以原子方式保证唯一性，两台设备抢同一个邮箱或身份时不会都成功。实现还要让 `UnlinkIdentity` 的最后凭据检查、`ChangePasswordHash` 对其他会话的撤销、`VerifyEmailCode` 与 `ResetPasswordCode` 的一次性验证码核销及会话撤销，以及 `CreateSession` 的密码和封禁检查，分别与它们所保护的修改原子地完成。

为运维人员，存储还要能搜索账号（`SearchAccounts`，按 ID 或邮箱前缀、身份和创建时间，按 ID 排序分页）、设置和解除封禁（`SetSuspension`）、不做最后凭据检查地移除身份（`RemoveIdentity`），以及列出和删除账号的会话（`Sessions`、`DeleteSessions`）。`Account`、`AccountByEmail`、`AccountByIdentity` 和 `SearchAccounts` 会返回账号的 `Suspension`，账号的 JSON 和数据导出都不包含它。

```go
store, err := sqlitestore.Open(ctx, "accounts.db")                  // 开发、测试或带持久卷的单节点
store, err := pgstore.Open(ctx, os.Getenv("ACCOUNTS_POSTGRES_DSN")) // 生产环境（多个进程）
```

`sqlitestore` 使用纯 Go 的 `modernc.org/sqlite` 驱动，启用预写日志并只用一个连接；`pgstore` 使用 `github.com/jackc/pgx/v5`，建表时持有咨询锁，在修改账号凭据或为账号创建会话时锁住该账号的行（`Dialect.RowLock`）。两者都会在表缺失时创建，并拒绝结构版本比自己新的数据库。表结构版本为 5：版本 2 给 `accounts` 加了封禁相关的列，版本 3 加了 `email_verified` 列和 `account_codes` 表，版本 4 加了 `account_public_profiles` 表，版本 5 给 `accounts` 加了实名认证相关的列并加了 `account_monthly_spend` 表；打开版本 1、2、3 或 4 的数据库时，会在记录新版本的同一个事务里完成升级。`NewMemoryStore` 把一切保存在内存中，用于测试和原型。

自己实现的存储要通过 `storetest.Run`：

```go
func TestContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) accounts.Store { return openEmptyStore(t) })
}
```

## HTTP

`Service.Handler` 以 JSON 请求体提供服务，每个响应都带 `Cache-Control: no-store`：

| 请求 | 请求体 | 响应 |
| --- | --- | --- |
| `POST /v1/guest` | | 凭据 |
| `POST /v1/register` | `{"email", "password"}` | 凭据 |
| `POST /v1/signin/email` | `{"email", "password"}` | 凭据 |
| `POST /v1/signin/identity` | `{"provider", "credential"}` | 凭据 |
| `POST /v1/refresh` | `{"session", "audience"}`，`audience` 可选 | 凭据 |
| `POST /v1/signout` | `{"session"}` | 204 |
| `POST /v1/link/email` | `{"email", "password"}`，带 `accounts` bearer 令牌 | 204 |
| `POST /v1/link/identity` | `{"provider", "credential"}`，带 `accounts` bearer 令牌 | 204 |
| `POST /v1/password` | `{"oldPassword", "newPassword", "session"}`，带 `accounts` bearer 令牌；结束账号的其他所有会话 | 204 |
| `POST /v1/password/reset/request` | `{"email", "locale"}`，`locale` 可选；若邮箱属于有效账号则发送重置码 | 204 |
| `POST /v1/password/reset` | `{"code", "newPassword"}`；替换密码并结束账号的全部会话 | 204 |
| `POST /v1/unlink/identity` | `{"provider"}`，带 `accounts` bearer 令牌 | 204 |
| `GET /v1/me` | `accounts` bearer 令牌 | 账号资料（含 `emailVerified`） |
| `POST /v1/me/email/verify/request` | 可选 `{"locale"}`，带 `accounts` bearer 令牌 | 204 |
| `POST /v1/me/email/verify` | `{"code"}`；把账号的邮箱标记为已验证 | 204 |
| `GET /v1/me/export` | `accounts` bearer 令牌 | 账号数据导出 |
| `DELETE /v1/me` | `accounts` bearer 令牌 | 204 |
| `GET /v1/keys` | | YAML 格式的密钥集 |

凭据为 `{"account", "session", "token", "expires", "created"}`，新建账号时状态码为 201。登录返回的令牌给游戏服务器用；带 `audience` 的 `refresh` 则返回该受众的令牌。需要 bearer 令牌的接口只接受 `accounts` 令牌，其他令牌一律返回 `invalid_token`。错误为 `{"error": code}`：`invalid_credentials` 和 `invalid_token` 为 401，`guests_disabled`、`email_unverified` 和 `suspended` 为 403（见[封禁](#封禁)），`not_found` 为 404，`taken`、`already_linked` 和 `last_credential` 为 409，`request_too_large` 为 413，`rate_limited` 为 429，`bad_request`、`invalid_email`、`invalid_code`、`weak_password`、`unknown_provider` 和 `unknown_audience` 为 400，请求被取消或超时（例如高负载下等待密码哈希槽位）时 `unavailable` 为 503，未配置邮件投递器时 `mail_disabled` 为 503，`internal` 为 500。`POST /v1/password` 只保留请求中的 `session`，它必须属于 bearer 令牌对应的账号（否则返回 `invalid_credentials`）；不带 `session` 时账号的所有会话都会结束，包括调用方自己的。请求体限制为 32 KiB，未知字段会被拒绝。对 `allowedOrigins` 中的 origin，处理器会应答 CORS 预检请求并允许 `Authorization` 和 `Content-Type`；其他 origin 不会收到 CORS 响应头。除按邮箱地址的邮件限流外，处理器本身不限制整体请求速率：请放在 TLS 和限流器之后运行。

`GET /v1/me/export` 以 `{"account": {"id", "email", "created"}, "identities": [{"provider", "subject"}]}`（`accounts.Export`）返回账号数据，不含密码、密码哈希、会话密钥或令牌。`DELETE /v1/me` 永久删除账号及其邮箱、身份、全部会话以及公开资料和用户名占用，此后任何设备都无法再刷新或登录该账号，其他账号也可以占用被释放的用户名；已签发的令牌在过期前仍然有效。删除账号不会擦除玩家的云存档和排行榜成绩：部署方必须先在其他服务中删除这些数据，才能对外提供完整的账号删除。

## accountsd

`apps/accountsd` 为游客和邮箱账号运行该服务：

```sh
accountsd init   -config accounts.yaml -issuer https://accounts.example.com -audience my-game
accountsd genkey -config accounts.yaml -key key.pem -keyset keys.yaml
accountsd serve  -config accounts.yaml -key key.pem -keyset keys.yaml -sqlite accounts.db -addr :8080
ACCOUNTS_POSTGRES_DSN=postgres://... accountsd serve -config accounts.yaml -key key.pem -keyset keys.yaml -postgres
```

`init` 从不覆盖已有配置，且不写入 `allowedOrigins`；如果网页构建需要从其他 origin 调用该服务，请在 `serve` 之前把游戏页面的 origin 加入 `accounts.yaml` 的 `allowedOrigins`。`genkey` 从不覆盖已有密钥，并把新公钥加进密钥集文件，这是轮换的第一步；它先写临时文件再改名替换，游戏服务器读取时不会读到写了一半的文件，密钥集写入失败时还会删掉刚生成的密钥。`serve -keyset` 接受并提供密钥集中的所有公钥，所以轮换后用旧密钥签名的令牌在服务上依然有效。`serve` 把 JSON 日志写到 stderr，收到 SIGINT 或 SIGTERM 时停止。设置了 `metrics` 时，`serve` 还会在该地址上响应 `/healthz`、`/readyz` 和 `/metrics`，导出请求、登录及其失败次数、账号数和未结束的会话数（见[健康检查与指标](backend-deploy.md#健康检查与指标)）。需要绑定平台身份的游戏，用自己的校验器围绕 `accounts.New` 构建自己的命令。

### 邮件投递与模板

在 `accounts.yaml` 中加入包含 `from` 和 `smtp:` 的 `mail:` 块即可在 `accountsd serve` 中启用邮箱验证与密码重置。`mail.smtp.tls` 可设为 `starttls`（默认，端口 587）、`tls`（隐式 TLS，如端口 465）或 `none`（仅限本地开发；非回环地址会在启动时打印警告）。设置了 `mail.smtp.username` 时，`serve` 从 `mail.smtp.passwordEnv` 指定的环境变量（默认 `ACCOUNTS_SMTP_PASSWORD`）读取 SMTP 密码，从不保存在 `accounts.yaml` 中。

邮件模板是位于 `mail.templates` 目录（相对配置文件目录解析；未设置时默认读取 `accounts.yaml` 同级的 `mail/`，不存在时回退到内置的 `en` 和 `zh` 模板）下的纯文本文件。将翻译文件放在 `<templates>/<locale>/verify_email.txt` 与 `<templates>/<locale>/password_reset.txt`（例如 `mail/en/verify_email.txt`、`mail/zh/verify_email.txt`）。每个文件以 `Subject: <模板>` 开头，空一行后接纯文本正文，可使用 Go `text/template` 字段 `{{.code}}`、`{{.ttl}}`、`{{.expires}}`、`{{.issuer}}`（`verify_email` 另提供 `{{.account}}`）。非 ASCII 主题会按 RFC 2047 Q 编码，请求的语言区域依次按完整标签（`zh-CN`）、语言代码（`zh`）回退到 `mail.defaultLocale`（`en`）。

### 运维人员访问

`accounts.yaml` 末尾可选的 `admin:` 块让 `serve` 在单独的地址上运行[管理监听地址](admin.md)，供运维人员文件中的运维人员使用；没有该块时不存在任何管理路由。`accountsd admin-token -config accounts.yaml -key key.pem -operator ci -ttl 24h` 为 `admin:` 块所指定的运维人员文件（没有该块时为 `-operators` 指定的文件）中的一个运维人员打印持有者令牌，用服务的密钥为 `admin` 受众签名，每个服务的管理监听地址都接受它。配置拒绝把 `admin` 用作 `audience` 或列入 `audiences`，因此玩家拿不到这种令牌。

### 运维路由

`serve` 把服务的运维路由（`Service.AdminRoutes`）加到管理监听地址上。每条路由要求一项权限。每次调用监听地址都写一条审计记录，读取也不例外，因为它们返回个人数据；记录中有运维人员、动作和 `account:<id>`，搜索的记录则写 `accounts`，并记下查询条件和返回的账号数：

| 请求 | 权限 | 应答 |
| --- | --- | --- |
| `GET /admin/v1/accounts?q=&cursor=` | `accounts.read` | `{"accounts": [...], "next"}` |
| `GET /admin/v1/accounts/{id}` | `accounts.read` | 账号及其 `guest`、`identities`、`sessions` 和 `suspension` |
| `POST /admin/v1/accounts/{id}/suspend` `{"until", "reason"}` | `accounts.suspend` | 封禁信息 |
| `DELETE /admin/v1/accounts/{id}/suspend` | `accounts.suspend`（审计动作为 `accounts.unsuspend`） | 204 |
| `POST /admin/v1/accounts/{id}/unlink` `{"provider", "force"}` | `accounts.unlink` | 204 |
| `POST /admin/v1/accounts/{id}/sessions/revoke` | `accounts.revoke` | `{"revoked": n}` |
| `GET /admin/v1/accounts/{id}/export` | `accounts.export` | 账号的数据导出 |
| `DELETE /admin/v1/accounts/{id}` | `accounts.delete` | 204 |

搜索接受 `q`：含 `@` 时为邮箱前缀，含 `:` 时为 `provider:subject`（例如 `steam:76561198000000000`），否则为 ID 前缀；也可以不用 `q`，改用 `id`（ID 前缀）、`email`（邮箱前缀）、`provider` 和 `subject` 这些字段。`from` 和 `to` 以 RFC 3339 限定创建时间（`from` 包含，`to` 不包含），`limit` 为 1 到 100，默认 50（存储的 `SearchAccounts` 最多接受 `MaxSearchLimit` 即 1000，超出时返回 `ErrInvalidSearchLimit`）；未知或重复的参数返回 `bad_request`。分页按账号 ID 排序，`next` 从上一页最后一个账号之后继续，所以运维人员翻页期间新建的账号既不会让已有账号重复出现，也不会把它们挤出页面。账号为 `{"id", "email", "created", "suspension"}`，封禁为 `{"since", "until", "reason", "by", "active"}`，没有结束时间的封禁不含 `until`；会话为 `{"id", "created"}`，从不包含其密钥或哈希。

移除账号最后一种登录方式时返回 `last_credential` 409，除非请求设置了 `"force": true`；此后只能通过账号仍有的会话进入该账号。撤销会话会结束账号的所有会话，就像 `ChangePassword` 结束其他会话那样。错误与玩家路由相同，另有 `invalid_suspension` 400：`until` 不是 RFC 3339 或不在未来，或原因超过 500 字节。内置角色中，`viewer` 只读，`support` 还能封禁、撤销会话和导出，`moderator` 能封禁和撤销会话，`operator` 和 `owner` 可以做所有操作。

### 封禁

`Service.Suspend(ctx, id, until, reason, actor)` 封禁账号直到 `until`；`until` 为零值时一直封禁到被解除。`Unsuspend` 解除封禁。封禁生效期间，`SignInEmail`、`SignInIdentity`、`Refresh` 和 `RefreshFor` 返回带 `Until` 和公开原因 `Reason` 的 `*SuspendedError`（`errors.Is(err, ErrSuspended)`），HTTP 路由返回 403 `{"error": "suspended", "until", "reason"}`：没有结束时间的封禁不含 `until`，没有原因时不含 `reason`。密码错误的登录仍然得到 `invalid_credentials`，所以不知道密码的人无从得知账号被封禁。存储在创建会话的同一步里拒绝被封禁账号的会话，所以在运维人员封禁之前一刻读到账号的登录也打不开会话。

封禁会保留账号的会话：封禁结束或被解除后，它们又能刷新。封禁开始前签发的令牌在过期前仍然有效（`tokenTTL`，默认 15 分钟）；需要立即让玩家下线的游戏服务器要自己处理，例如关闭该玩家的连接。被封禁账号的 `accounts` 令牌仍能读取账号（`GET /v1/me`、`GET /v1/me/export`），但修改账号的请求，即 `POST /v1/link/email`、`/v1/link/identity`、`/v1/unlink/identity`、`/v1/password` 和 `DELETE /v1/me`，都返回 403 `suspended`，这样玩家无法通过解绑身份或删除账号，再用同一身份注册出一个未被封禁的新账号。运维人员仍可用 `DELETE /admin/v1/accounts/{id}` 删除被封禁的账号。

## HTTP API 描述

玩家和运维路由的机器可读 OpenAPI 3.1 描述见 [accounts-openapi.v1.yaml](https://nsgo.games/schemas/accounts-openapi.v1.yaml)。服务也会在无需认证的 `/v1/openapi.yaml` 提供该文件。

## 会话生命周期核心

`accounts.SessionDirectory` 在内存中按 `SessionPolicy` 管理设备会话：空闲过期（`IdleTTL`）与绝对过期（`AbsoluteTTL`），设置 `Rotate` 时每次 `Refresh` 都换发新密钥。旧密钥在 `Overlap` 内仍然有效，丢失刷新响应后重试的客户端仍能进入；其他任何密钥都会撤销会话并返回 `ErrSessionReuse`。`List` 按最近使用时间倒序返回账号的会话，`RevokeAll` 注销除一个之外的全部会话，`Sweep` 清除已过期的会话。服务的 `Store`、配置与 HTTP 路由尚未使用该目录：它们的会话仍然永不过期。

## 游戏端客户端

游戏通过 `liveops.Account` 登录，它把长期会话密钥保存在平台钥匙串中（`cx.Secrets()`，即 Apple Keychain 或 Android Keystore），绝不写入 `core.Storage`。

- `liveops.NewAccountForScope(cx, opts)` 绑定 `cx.Secrets()`（`SecretsKey` 为空时使用 `"session"`），恢复上次启动保存的会话，为 NSGo 视图提供响应式信号（`ProfileSignal()`、`CurrentProfile()`、`SignedIn()`），并监听 `cx.Env().Lifecycle()` 在启动和回到前台时检查 `cx.AppleCredentialState`。
- `liveops.NewAccount(opts)` 提供相同的 HTTP 客户端，但不依赖 NSGo scope，使用调用方传入的 `SecretStore`（适合无头工具或测试）。
- `Token(ctx)` 返回 `AccountOptions.Audience` 的 bearer 令牌（为空时使用游戏服务器受众），在过期前 `RefreshMargin`（默认 30 秒）自动刷新，并发调用方共用同一次在途请求。开启 `AutoGuest: true` 时，若尚未保存会话且未登出，首次调用 `Token` 会自动创建一次游客账号。把 `account.Token` 直接传给 `CloudClientOptions.Token` 或其他服务客户端即可。每个受众使用一个 `Account`：`cloudsave` 的令牌会被游戏服务器拒绝，反之亦然（见[令牌受众](#令牌受众)）。
- 登录与绑定方法：`CreateGuest`、`Register`、`SignInEmail`、`SignInIdentity`、`SignInWithApple`、`SignInMiniProgram`、`LinkEmail`、`LinkIdentity`、`LinkWithApple`、`LinkMiniProgram`、`Profile` 与 `SignOut`。涉及网络或系统登录表单的方法会阻塞，应在引擎 goroutine 之外调用（例如在 `go func() { ... }()` 中）。
- 撤销与登出：当服务端以 `401` 拒绝会话，或 Sign in with Apple 报告 `core.AppleCredentialRevoked` 时，`Account` 会清除本地会话与钥匙串条目、重置信号并触发 `OnSignedOut`（`SignOutSessionRevoked` 或 `SignOutAppleRevoked`；主动调用 `SignOut` 时为 `SignOutExplicit`）。被封禁的账号（`403 suspended`）返回 `*accounts.SuspendedError` 且保留会话，解封后可继续刷新。

```go
account := liveops.NewAccountForScope(cx, liveops.AccountOptions{
	URL:       "https://accounts.example.com",
	Audience:  "cloudsave",
	AutoGuest: true,
	OnSignedOut: func(reason liveops.SignOutReason) {
		if reason != liveops.SignOutExplicit {
			showSignInPrompt()
		}
	},
})

cloud, err := liveops.NewCloudClient(liveops.CloudClientOptions{
	URL:   "https://saves.example.com",
	Token: account.Token,
})
```

### 绑定平台登录与解决账号冲突

当游客调用 `LinkWithApple`、`LinkMiniProgram` 或 `LinkIdentity` 绑定平台身份，而该身份已归属于另一个账号时，客户端不会改动当前会话，而是返回带类型的 `*liveops.AccountConflict`，其中包含 `Provider`、`Current`（当前账号资料）和 `Existing`（已拥有该身份的账号资料）。游戏应弹出确认对话框让玩家明确选择保留当前游客进度还是切换到已有账号，再通过 `ResolveConflict` 应用选择：

```go
var pendingConflict = core.NewSignal[*liveops.AccountConflict](cx, nil)

// 在引擎 goroutine 之外调用（例如点击“绑定 Apple 账号”按钮后）：
go func() {
	err := account.LinkWithApple(ctx, core.AppleSignInOptions{Email: true})
	var conflict *liveops.AccountConflict
	if errors.As(err, &conflict) {
		cx.Post(func() { pendingConflict.Set(conflict) })
	}
}()

// 在视图中同时展示两个账号资料，再调用 ResolveConflict：
core.Show{
	When: func() bool { return pendingConflict.Get() != nil },
	Then: func(cx *core.Scope) core.Node {
		c := pendingConflict.Get()
		choose := func(choice liveops.ConflictChoice) {
			pendingConflict.Set(nil)
			go func() { _ = account.ResolveConflict(ctx, c, choice) }()
		}
		return core.Column{Children: []core.Node{
			core.Text{Content: fmt.Sprintf("该 %s 身份已绑定到账号 %s。", c.Provider, c.Existing.ID)},
			core.Text{Content: fmt.Sprintf("保留当前游客 %s，还是切换到已有账号 %s？", c.Current.ID, c.Existing.ID)},
			core.Text{Content: "保留当前进度", OnPress: func(core.PressEvent) { choose(liveops.KeepCurrent) }},
			core.Text{Content: "切换到已有账号", OnPress: func(core.PressEvent) { choose(liveops.SwitchToExisting) }},
		}}
	},
}
```

选择 `KeepCurrent` 会保留当前会话并撤销为查看 `Existing` 而临时打开的探测会话；选择 `SwitchToExisting` 会把 `Existing` 的会话（以及 Apple 用户 ID）写入 `cx.Secrets()`、更新资料信号并撤销旧会话。

## 公开资料

`accounts.PublicDirectory` 保存显示在账号 ID 旁的公开字段。`Set` 使用 NFKC 与大小写折叠规范化用户名，执行 3–20 个字符的规则并原子占用名称。`Users` 可按账号 ID 或用户名批量查询，每个资料只返回一次并按账号 ID 排序，不返回邮箱或已绑定身份。`Delete` 移除账号的公开资料并释放其用户名。可设置 `UsernameCooldown` 与 `NameFilter` 实现游戏策略，并用 `Now` 驱动确定性测试。

`NewPublicDirectory` 将资料保存在内存中；`NewPublicDirectoryWithStore` 可将目录接入任意 `PublicProfileStore`，包括 `MemoryStore`、`sqlitestore` 和 `pgstore`。SQL 存储会在 `account_public_profiles` 表中跨重启持久化公开资料、显示名、元数据、不区分大小写的用户名唯一性以及改名冷却时间戳。当 `Service` 与 `PublicDirectory` 共用同一个 `MemoryStore` 或 `sqlstore.Store` 时，`DeleteAccount` 会在同一个事务里删除该账号的公开资料并释放用户名；若使用独立目录，则可在 `accounts.New` 中传入 `Options.PublicDirectory`。`storetest.Run` 与 `storetest.RunPublicProfiles` 用于校验该契约。

## 中国防沉迷规则

`accounts.Service` 内置中国大陆实名认证（`VerifyRealName`、`QueryRealName`、`POST /v1/me/realname`）、`Refresh` 未成年游戏时段门控（`Options.AntiAddiction`、`PlayStatus`、`GET /v1/me/compliance`）、按分原子校验的未成年消费上限（`CheckSpend`、`CheckAndRecordSpend`、`POST /v1/me/spend/check`）以及登录/登出行为上报钩子（`Options.BehaviorReporter`）。存储层（`sqlstore`、`sqlitestore`、`pgstore` 第 5 版表结构及 `MemoryStore`）仅保存认证状态、出生年月与去标识化的 `PI`，绝不持久化明文姓名或身份证号。搭配 `online/antiaddiction`（固定 UTC+8 北京时间、版本化 YAML 节假日/调休日历、18 位身份证校验、游客试玩策略与按分消费上限）以及 `online/antiaddiction/nppa`（纯 Go 标准库 AES-128-GCM 与 SHA-256 的 NPPA 客户端）使用。其余发布要求见[在中国大陆发布](shipping-china.md)。

另见[部署后端服务](backend-deploy.md)，了解生产存储和守护进程拓扑。
