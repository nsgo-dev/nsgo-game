---
title: admin
description: 各项服务的运营控制台，带角色和审计日志。
group: 联机与在线服务
order: 148
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/admin"
```

`admin` 为自部署服务提供运维人员专用的入口：有哪些运维人员、每人能做什么、如何登录、命令注册表，以及每次改变状态的运维调用都留下的审计记录。`accountsd`、`cloudsaved`、`leaderboardd` 和专用游戏服务器（`server.yaml`）在配置中有 `admin:` 块时，在第二个监听地址上提供它；专用服务器也可以在同一基础上挂载 `gameserver.Inspector` 与服务器命令。运维路由从不挂到面向玩家的监听地址上。

它是服务端代码，不依赖 NSGo。

## 启用

在守护进程或专用服务器的配置文件（`accounts.yaml`、`cloudsave.yaml`、`leaderboards.yaml` 或 `server.yaml`）末尾加上 `admin:` 块：

```yaml
admin:
  addr: 127.0.0.1:9090
  operators: operators.yaml
  audit: audit
  allowedOrigins:
    - https://console.example.com
  sessionTTL: 8h
  idleTimeout: 30m
  console: console.yaml
```

| 字段 | 含义 |
| --- | --- |
| `addr` | 管理监听地址。必须与守护进程的 `-addr` 不同；放在私有网络上，或放在只有运维人员能访问的代理之后。 |
| `operators` | 运维人员文件。有运维人员需要 TOTP 时，其密钥在同名、以 `.totp.yaml` 结尾的文件中。 |
| `audit` | 审计日志目录，每个 UTC 日一个 JSON Lines 文件（[审计日志](formats.md#审计日志)）。 |
| `allowedOrigins` | 允许在浏览器中使用会话的运维控制台的 Web 源。使用令牌的命令行工具不需要条目。 |
| `sessionTTL` | 会话从登录起持续多久，1m 到 24h；省略时为 8h。 |
| `idleTimeout` | 会话在没有请求时持续多久，1m 到会话 TTL；省略时为 30m（TTL 更短时取 TTL）。 |
| `console` | [运维控制台](#运维控制台)的 `console.yaml`，用于各服务的管理监听地址位于不同源的部署。省略时，控制台只管理本监听地址所属的服务。 |

相对路径相对于配置文件所在目录。没有这个块时，守护进程没有管理监听地址，对每个 `/admin/` 路径都回答 404。运维人员文件和密钥文件改动后几秒内，守护进程会重新加载；新文件加载失败时，它记录原因并沿用之前的文件。

## 运维人员与角色

`operators.yaml` 列出运维人员，每人有一个角色和一个 argon2id 密码哈希，从不保存明文密码：

```yaml
version: 1
operators:
  - id: ada
    role: owner
    password: $argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHRzYWx0c2FsdA$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g
    totp: required
  - id: ci
    role: viewer
    tokensNotBefore: "2026-11-30T12:00:00Z"
roles:
  support-lead:
    - '*.read'
    - accounts.*
```

运维人员 ID 由 1 到 64 个 `a-z`、`0-9`、`.`、`_` 和 `-` 组成；审计记录以 `op:<id>` 指代它。没有密码的运维人员不能用会话登录，只能使用持有者令牌，CI 任务就是这样。`totp: required` 要求登录时再输入验证器应用中的验证码。`tokensNotBefore` 是精确到秒的 UTC 时间，该运维人员在此之前签发的持有者令牌都会被拒绝。

权限是 `service.action` 形式的字符串，如 `accounts.suspend` 或 `cloudsave.restore`。角色授予一组模式：`*`（全部）、`service.*`（某个服务的所有动作）、`*.action`（每个服务的某个动作）或一个确切的权限。`*.read` 授予 `accounts.read`，但不授予 `cloudsave.read.payload`，因此读取存档内容（可能含个人数据）需要单独授权。内置角色：

| 角色 | 模式 |
| --- | --- |
| `viewer` | `*.read`，其中包括 `audit.read`：审计日志，含每个运维人员的操作和失败的登录 |
| `support` | `*.read`、`accounts.export`、`accounts.revoke`、`accounts.suspend`、`cloudsave.read.payload`、`cloudsave.restore` |
| `moderator` | `*.read`、`accounts.revoke`、`accounts.suspend`、`leaderboard.delete`、`leaderboard.hide`、`server.kick` |
| `operator` | `*.read`、`accounts.*`、`cloudsave.*`、`leaderboard.*`、`server.*` |
| `owner` | `*` |

文件可以在 `roles:` 下定义更多角色，但不能重新定义内置角色。本包、`gameserver.Inspector` 与游戏服务器内置命令检查的权限是 `audit.read`（审计日志）、`server.read`（运行时、对局、房间、peer，以及 `rooms` 和 `version` 命令）、`server.pprof`（性能剖析）、`server.kick`（`kick`）、`server.broadcast`（`broadcast`）、`server.drain`（`drain`）以及 `server.reload`（`tables reload`）；各服务在自己的页面上说明其运维路由的权限，例如云存档的[运维路由](cloudsave.md#运维路由)。

## 管理运维人员

`game admin` 负责编辑这些文件，无需手写哈希或密钥：

```sh
printf '%s\n' "$ADA_PASSWORD" | go tool game admin operator add -role owner -totp ada
go tool game admin operator add -role viewer -no-password ci
printf '%s\n' "$NEW_PASSWORD" | go tool game admin operator passwd ada
go tool game admin operator totp ada
go tool game admin operator totp -off ada
go tool game admin operator revoke-tokens ci
```

`-file` 指定运维人员文件（默认 `operators.yaml`）。密码从标准输入的第一行读取，12 到 1024 个字符；在终端中这一行会回显，所以请从密码管理器或密钥存储用管道传入。`add -totp` 和 `totp` 把新的 160 位密钥写入 `.totp.yaml` 文件（只有所有者可读），并打印密钥及其供验证器应用使用的 `otpauth://` URI（`-issuer` 设置应用中显示的名称）。`revoke-tokens` 把运维人员的 `tokensNotBefore` 设为当前时间，此前为它签发的所有持有者令牌都被拒绝；`add` 也会设置它，因此先前同一 ID 的运维人员的令牌仍被拒绝。`.totp.yaml` 文件不要放进版本控制；运维人员文件不含明文密钥，可以像其他文本文件一样评审。两种格式见[文件格式](formats.md#运维人员)。

## 登录

浏览器控制台用会话登录：

```http
POST /admin/v1/session
Content-Type: application/json

{"operator": "ada", "password": "...", "totp": "123456"}
```

响应为 `{"service", "operator", "role", "permissions", "via": "session", "csrf", "expires"}`，并设置名为 `nsgo_admin_<service>` 的 Cookie（如 `nsgo_admin_accounts`，这样同一主机上多个服务的监听地址各自保持会话）：`HttpOnly`、`SameSite=Strict`、只作用于 `/admin/`，在 TLS 之后（或设置 `X-Forwarded-Proto: https` 的代理之后）还带 `Secure`。运维人员、密码或验证码错误都回答 401 `invalid_credentials`。TOTP 验证码在它的 30 秒时间步以及前后各一步内有效，且只能用一次：即使仍在有效窗口内，用同一验证码再次登录也会被拒绝，在共用该运维人员文件的每个服务上、以及重启之后都是如此。监听地址把接受过的验证码记录在运维人员文件旁的 `.totp-used` 目录中（`operators.yaml` 对应 `operators.totp-used`），每个守护进程都需要能写入它；无法在那里记录的 TOTP 登录回答 503。连续被拒五次后，该运维人员 ID 锁定五分钟（429 `locked`）；一个 ID 同时进行中的登录不会多于它在锁定前剩余的拒绝次数，因此同时发来的尝试会被以 429 拒绝，而不会被逐一检查。会话保存在守护进程内存中，重启会让所有人退出登录；运维人员被移出运维人员文件或修改了密码时，其会话也随之结束。

每个携带该 Cookie 的改变状态的请求，都必须在 `X-CSRF-Token` 中带上会话的 CSRF 令牌，并带有指向允许的源或监听地址自身的 `Origin` 头；否则回答 403 `csrf`。来自浏览器的登录也必须来自这样的源。`GET /admin/v1/whoami` 返回运维人员、其角色和权限，对会话还会再次返回 CSRF 令牌，便于重新加载的控制台页面取回。`DELETE /admin/v1/session` 退出登录。

## 工具与 CI 的令牌

命令行工具或 CI 任务改为发送 `Authorization: Bearer <token>`，令牌面向 `admin` 受众，由账号服务的密钥签名。在密钥所在处签发：

```sh
accountsd admin-token -config accounts.yaml -key key.pem -operator ci -ttl 24h
```

该运维人员必须在配置的 `admin:` 块所指定的运维人员文件中；`accounts.yaml` 没有这个块时，则须在 `-operators` 指定的文件中。令牌的主体是 `op:ci`；每个守护进程的管理监听地址都用它本来验证玩家所用的密钥集接受该令牌，有效期为 `-ttl`（1m 到 720h），且运维人员需仍在其运维人员文件中、令牌的签发时间不早于该运维人员的 `tokensNotBefore`。修改密码不会使令牌失效，`game admin operator revoke-tokens` 才会。带令牌的请求不需要 CSRF 令牌，因为浏览器从不自动附带它。账号服务从不为玩家签发 `admin` 受众的令牌：每个服务的配置都拒绝把 `admin` 作为自己的受众。

## 运维控制台

`accountsd`、`cloudsaved` 和 `leaderboardd` 的每个管理监听地址都在 `/admin/` 提供运维控制台，例如 `http://127.0.0.1:9090/admin/`：这是一个用 NSGo 编写的 Web 应用，其构建产物由 `console` 包（`github.com/nsgo-dev/nsgo-game/pkg/online/admin/console`）嵌入，从监听地址自身的源提供，因此会话 Cookie 无需 CORS 即可使用。面向玩家的监听地址从不提供它；没有 `admin:` 块的守护进程什么也不提供。

控制台用运维人员的密码和 TOTP 验证码登录每个服务的管理监听地址。每个监听地址只接受一次同一个 TOTP 验证码，所以当服务需要 TOTP 时，控制台先登录第一个服务，再为其余服务要求输入下一个验证码。每个页面都会询问 `whoami`，只显示运维人员角色允许的内容：

| 页面 | 作用 | 权限 |
| --- | --- | --- |
| 仪表盘 | 每个服务的会话、就绪状态与指标汇总（`GET /admin/v1/health`）、云存档统计、排行榜，以及游戏服务器的运行时信息 | `health.read`、`cloudsave.read`、`leaderboard.read`、`server.read` |
| 玩家 | 搜索账号；查看账号的身份、会话、封禁、存档和成绩；封禁与解封、解绑、吊销会话、导出和删除 | `accounts.*`、`cloudsave.read`、`leaderboard.read` |
| 云存档 | 账号的存档槽及保留的版本；下载某个版本、恢复某个版本 | `cloudsave.read`、`cloudsave.read.payload`、`cloudsave.restore` |
| 排行榜 | 各排行榜及其每个周期的条目；删除、隐藏和取消隐藏账号的条目，重置排行榜 | `leaderboard.*` |
| 实时服务器 | 游戏服务器的运行时、对局、房间和对端（`gameserver.Inspector`） | `server.read` |
| 审计日志 | 某个服务的审计日志，可按执行者、动作和时间筛选 | `audit.read` |
| 运维人员 | 当前生效的运维人员文件中的运维人员和角色（`GET /admin/v1/operators`），只读：`operators.yaml` 仍是唯一的事实来源 | `operators.read` |

破坏性操作会打开确认框，要求填写理由。控制台把理由放在 `X-Admin-Reason` 头中发送，并做百分号编码，因为浏览器只能以 Latin-1 发送头的值；监听地址把它作为 `reason` 写入这次调用的审计记录，除非路由自己记录了理由（如封禁和隐藏），并对超过 500 字节或含控制字符的理由回答 400；确认框不允许运维人员提交更长的理由。工具也可以发送这个头。理由在 API 层面是可选的：监听地址从不要求理由，工具或持 bearer 令牌的调用方可以不带理由执行破坏性调用，只有控制台强制要求填写。

当每个服务的管理监听地址各在自己的源上时，给提供控制台的监听地址一个 `console.yaml`（[格式](formats.md#运维控制台)），写明其他每个监听地址的源，并在其他每个监听地址的 `allowedOrigins` 中列出控制台的源：

```yaml
version: 1
title: Star Catcher
services:
  cloudsave: https://admin-cloudsave.example.com
  leaderboard: https://admin-leaderboard.example.com
  server: https://admin-server.example.com
```

由于这些 Cookie 是 `SameSite=Strict`，只有当控制台与监听地址属于同一站点时，浏览器才会把监听地址的会话 Cookie 发给它。因此 `console.yaml` 中的每个源都必须与控制台自身的源使用相同的协议，并共享同一个可注册域名（公共后缀下一级的部分，端口不限）：`admin-accounts.example.com` 和 `admin-cloudsave.example.com` 是同一站点，但 `admin-accounts.internal` 和 `admin-cloudsave.internal` 是两个站点，因为 `.internal` 不是公共后缀，每个名字各自算作一个域名；`http://` 与 `https://` 的源也永远不属于同一站点。源不满足这一点时，登录看似成功，但之后对其他监听地址的每次调用都会回答 401。当服务需要 TOTP 时，登录每个监听地址都要一个新的验证码，因为共享同一运维人员文件的监听地址对每个验证码只接受一次。游戏服务器要提供控制台，就在构建其 `admin.Server` 时把 `Options.Console` 设为 `console.Handler`。该页面拒绝被嵌入框架，其 `Content-Security-Policy` 只允许从自身的源加载脚本，只允许连接自身的源和 `console.yaml` 列出的源。

每当改动涉及 `pkg/online/admin/**`、在线服务包或 `accountsd`、`cloudsaved`、`leaderboardd` 守护进程时，CI 会在 Linux runner 上用 Chromium 运行 `tools/adminconsole-smoke/browser-smoke.mjs`。该 smoke test 会构建并启动这三个守护进程，让它们的管理监听地址位于同一站点下的不同 `*.admin.localhost` 源（`accounts.admin.localhost`、`cloudsave.admin.localhost` 和 `leaderboard.admin.localhost`），加载嵌入的控制台，在出现意外 CSP 违规时失败，使用 `SameSite=Strict` Cookie 和 `credentials: include` 跨源登录，用非 Latin-1 原因封禁预置账户，通过带预检的 `X-CSRF-Token` 和百分号编码的 `X-Admin-Reason` 请求头跨源恢复存档版本，读回账户和云存档两条审计记录，并在退出前关闭所有浏览器与守护进程。

控制台的 WebAssembly 模块为 23.2 MiB，gzip 后 5.5 MiB；浏览器首次加载下载的整个构建为 5.8 MiB（模块以 gzip 形式发送）。[`tools/benchmarks/admin-console-budget.json`](../../../tools/benchmarks/admin-console-budget.json) 为它设定预算，超出时该包的测试失败。带哈希的文件缓存一年，所以之后的加载只获取页面及其配置。`go generate ./pkg/online/admin/console` 会重新构建它，并在 `dist.inputs` 中记录构建所用的输入；控制台的源码或依赖改变而未重新构建时，CI 失败。

## 审计日志

每个改变状态的请求，无论是否被拒绝，都会写入一条 `audit.Record`：执行者 `op:<id>`、路由的动作（如 `accounts.suspend`）、作用对象，以及方法、路径、状态码和请求是凭会话还是令牌。缺少权限时，读取请求也会写入 `admin.denied`。登录写入 `admin.signin` 或 `admin.signin.failed`，退出写入 `admin.signout`。没有会话或令牌的请求被拒绝为 401；如果它本会改变状态，则以执行者 `anonymous` 记为 `admin.denied`。监听地址写入的每条记录都在 `remote` 中带有远端地址；在代理之后，这是代理的地址。

匿名请求对发送者没有成本，所以它们的记录（执行者为 `anonymous` 的 `admin.denied` 和 `admin.signin.failed`）每个远端地址每分钟最多 30 条；过了一分钟后，该地址的下一条记录在 `suppressed` 中给出被略去的条数。运维人员的记录从不被略去：它们最多等待十秒，直到审计日志的队列有空位。记录在这段时间内无法入队的登录被以 503 `audit_unavailable` 拒绝；已经完成的调用的记录则改写到守护进程的日志中。审计日志丢弃记录时，守护进程也会记录一条错误日志。

`GET /admin/v1/audit` 为拥有 `audit.read` 的运维人员读回记录：

| 参数 | 含义 |
| --- | --- |
| `from`、`to` | RFC 3339 时间；时间不早于 `from` 且早于 `to` 的记录。 |
| `actor` | 只要这个执行者，如 `op:ada`。 |
| `action` | 只要这个动作；末尾带 `*`（`accounts.*`）时，要所有以其开头的动作。 |
| `limit` | 最多返回这么多条，1 到 1000（默认值）。 |
| `cursor` | 从上一次响应的 `next` 处继续。 |

响应为 `{"records": [{"time", "actor", "action", "subject", "data"}], "next", "corrupt"}`，按写入顺序排列；没有更多记录时不含 `next`，`corrupt` 在不为零时出现，统计因不是记录而被跳过的行，例如因崩溃而写了一半的行。仍在写入的最后一行留待以后读取。

另有两个路由服务于控制台和工具。`GET /admin/v1/operators` 面向拥有 `operators.read` 的运维人员，回答 `{"operators": [{"id", "role", "password", "totp", "tokensNotBefore"}], "roles": {"<role>": ["<pattern>"]}}`：当前生效文件中的运维人员（从不返回哈希），以及每个角色（包括内置角色）的权限模式。每人是否有密码以及是否需要 TOTP 只列给同时拥有 `operators.read.auth` 的运维人员，因为它能看出哪些账号没有第二因素；否则没有 `password` 和 `totp`。`GET /admin/v1/health` 面向拥有 `health.read` 的运维人员，回答 `{"service", "ready", "error", "metrics"}`：服务的就绪检查、失败原因（只给同时拥有 `health.read.detail` 的运维人员，因为错误可能含有内部主机名；对其他人，守护进程把它写进日志），以及 Prometheus 文本格式的指标，与其指标监听地址提供的相同；守护进程通过 `ListenOptions.Health` 传入各自的 `servicehealth.Health`（`admin.Listen` 还会为其审计日志写入器挂上 `servicehealth.AuditCollector`，让 `/metrics` 和 `GET /admin/v1/health` 都导出 `nsgo_audit_dropped_total`），没有它的监听地址回答 404。内置 `viewer` 角色的 `*.read` 授予 `operators.read` 和 `health.read`，但不授予 `operators.read.auth` 和 `health.read.detail`，内置角色中只有 `owner` 拥有后两者。

## 服务的路由

服务在监听地址的 `Server` 上注册自己的运维路由，每条路由要求一个权限（账号服务的路由见 [accounts](accounts.md#运维路由)）：

```go
err := srv.Handle(admin.Route{
	Method:     http.MethodPost,
	Path:       "/admin/v1/accounts/{id}/suspend",
	Permission: "accounts.suspend",
	Handler: func(w http.ResponseWriter, r *http.Request, c *admin.Call) {
		c.SetSubject("account:" + r.PathValue("id"))
		c.Set("until", until)
		// ...
	},
})
```

`leaderboardd` 就以这种方式提供排行榜的路由：列出榜单和条目、删除和隐藏账号的条目以及重置榜单（见 [leaderboard/selfhost](leaderboard-selfhost.md#运维路由)）。

`Server` 负责认证请求、检查 CSRF 令牌和权限、运行处理函数，并用处理函数给出的作用对象、细节和它回答的状态码写入审计记录；`AuditReads` 让 `GET` 路由也被审计，用于读取个人数据。守护进程通过 `ListenOptions.Routes` 把路由交给 `admin.Listen`。自行授权请求的处理器（如 `gameserver.Inspector`）用 `Server.Mount` 挂载；`admin.Require(authorizer, w, r, permission)` 为任意处理器提供同样的检查，而 `*admin.Server` 就是它接受的 `Authorizer`。传入 `*admin.Server` 时，`Require` 会像路由一样记录拒绝；挂载的处理器若改变状态，需自行为每次调用写入审计记录：

```go
insp := gameserver.NewOperatorInspector(srv) // server.read；性能剖析需要 server.pprof
insp.Pprof = true
_ = srv.Mount("/admin/v1/runtime", insp)
_ = srv.Mount("/admin/v1/pprof/", insp)
```

## 命令注册表

`admin.Registry` 存储具名运维命令及其帮助文本、所需的 `service.action` 权限和 `func(ctx context.Context, args []string) (string, error)` 处理函数。它不依赖 NSGo；`pkg/tooling/gamedebug` 的 `Console` 在本地以空权限复用 `Registry`，而 HTTP 端点会拒绝所有没有权限的命令。

将注册表传入 `Options.Commands`（或 `admin.Listen` 的 `ListenOptions.Commands`），或用 `admin.CommandHandler(reg, auth, auditLog)` 构建独立处理器，挂到单独监听地址上或通过 `Server.Mount` 挂载：

- `GET /admin/v1/commands` 按名称排序返回 `{"commands": [{"name", "help", "permission"}]}`，只包含已认证运维人员有权执行的命令（未认证时返回 401）。
- `POST /admin/v1/run` 接受 `{"command": "<name>", "args": ["..."]}`（最大 64 KiB，拒绝未知 JSON 字段）：
  - 成功时返回 `200 OK` 及 `{"command", "output"}`。
  - 命令返回错误时返回 `400 Bad Request` 及 `{"error": "command_failed", "command", "message"}`；JSON 格式错误或 `X-Admin-Reason` 头无效时返回 `bad_request`。
  - 未认证时返回 `401 Unauthorized`，CSRF 校验失败或缺少权限时返回 `403 Forbidden`（`csrf` 或带 `permission` 的 `forbidden`），未注册该命令名时返回 `404 Not Found`。
  - 每次调用都写入一条 `audit.Record`（`Action: "admin.run"`、`Subject: "command:<name>"`，含 `command`、`args`、`permission`、`reason`、`status`、`error`、`method`、`path`、`via` 和 `remote`），每次拒绝都写入 `admin.denied`。

对于专用服务器，[`gameserver.RegisterAdminCommands`](gameserver.md#管理命令) 会在 `Registry` 上注册内置的 `rooms`、`kick`、`broadcast`、`drain`、`tables reload` 和 `version` 命令。
