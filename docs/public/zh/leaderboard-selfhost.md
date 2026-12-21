---
title: leaderboard/selfhost
description: 运行自己的排行榜，支持签名分数和周期。
group: 联机与在线服务
order: 141
---

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
```

`leaderboard/selfhost` 是可自行部署的排行榜服务，面向跨多个平台运行、或运行在没有游戏服务的平台（Web、Windows、Linux）上的游戏。[`leaderboard`](leaderboard.md) 显示的是 Game Center 和 Play 游戏服务自己的排行榜；这个服务则为所有平台维护同一张榜，以[账号服务](accounts.md)登录的账号为键，所以浏览器里的成绩和手机上的成绩落在同一张榜上。

它是服务端代码，只依赖标准库、YAML 包、`accounts/authtoken` 和 [`admin`](admin.md)（其配置带有 admin 的设置块），不会链接账号服务的数据库驱动。

| 包 | 内容 |
| --- | --- |
| `leaderboard/selfhost` | `Service`、`Config`、`Store` 接口（`MemoryStore`、`FileStore`）、`Ranker` 接口（`MemoryRanker`）、`ProofSigner` 和 HTTP `Handler` |
| `leaderboard/selfhost/client` | 游戏侧 HTTP 客户端（`Client`、`Boards`、`Submit`、`Top`、`Around`、`Rank`、`Friends`、结构化 `APIError`），原生平台使用 `net/http`，`js/wasm` 使用浏览器 `fetch` 且不导入 `net/http` |
| `leaderboard/selfhost/sqlitestore` | 存于 SQLite 文件的 `Store` 与 `Ranker`（纯 Go，无 cgo）；本地开发、测试或带持久卷的单节点 |
| `leaderboard/selfhost/pgstore` | 存于 Postgres 的 `Store` 与 `Ranker`（生产环境，支持多进程共享） |
| `leaderboard/selfhost/sqlstore` | 两种 SQL 存储共用的表结构、迁移与排名查询 |
| `leaderboard/selfhost/storetest` | `Ranker` 契约测试套件，适用于任意自定义 `Ranker` 实现 |
| `apps/leaderboardd` | 支持 Postgres、SQLite 或目录持久化的独立 HTTP 服务器 |

生产环境请使用 Postgres（`leaderboard/selfhost/pgstore`），排名直接在 SQL 中完成，多个 `leaderboardd` 进程可在负载均衡器之后共同服务同一张榜。`sqlitestore` 或 `FileStore` 用于本地开发、测试或自行备份的单节点，`MemoryStore` 仅用于测试；详见[部署后端服务](backend-deploy.md)。

## 声明排行榜

服务从带版本号的 YAML 文件读取排行榜：

```yaml
version: 1
audience: leaderboard
proofTTL: 10m
boards:
  - name: high-score
    order: descending
    reset: allTime
  - name: weekly-sprint
    order: ascending
    reset: weekly
    weekStart: monday
    keep: 4
    validation: signed
    min: 1
    max: 3600000
serverKeys:
  - id: 2317febd373fcbcd
    key: hze+0cYruVRddgjkbHzgCeWWJbEsBkn6K8JNHRDf6Wg=
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9103
```

| 字段 | 含义 |
| --- | --- |
| `version` | 模式版本，`1` |
| `audience` | 处理器接受的令牌受众，缺省为 `leaderboard`；账号服务必须在 `audiences` 中列出它，而且它必须与密钥集的受众不同 |
| `proofTTL` | 游戏服务器的成绩证明最长有效多久，`1s` 到 `24h`；缺省为 `10m` |
| `boards` | 排行榜，按服务列出它们的顺序 |
| `name` | 排行榜在 URL 和数据目录里的键：`a-z`、`0-9`、`.`、`_` 和 `-`，最多 64 个字符，以字母或数字开头 |
| `order` | `descending` 把最高分排在最前（积分），`ascending` 把最低分排在最前（用时） |
| `reset` | `allTime`、`daily`、`weekly`（在 `weekStart` 那天）或 `monthly`；默认按 UTC 午夜重置（`at: "00:00"`、`tz: UTC`） |
| `weekStart` | 周榜重置的那一天，小写英文星期名；缺省为 `monday` |
| `at` | 可选，可重置榜单在目标时区的 24 小时制 `"HH:MM"` 重置时刻（`00:00`..`23:59`）；缺省为 `"00:00"`。总榜（`allTime`）不可设置 |
| `tz` | 可选，可重置榜单计算周期所用的 IANA 时区，如 `Asia/Tokyo` 或 `America/New_York`（拒绝 `"Local"`）；缺省为 `UTC`。总榜（`allTime`）不可设置 |
| `keep` | 日榜、周榜或月榜重置后仍可读取的往期数量，1 到 1000；缺省为 1 |
| `validation` | `signed` 只接受带游戏服务器证明的成绩；缺省则信任玩家的客户端 |
| `min`、`max` | 排行榜接受的分数范围；正负都不超过 2^53-1，保证每个分数在 JavaScript 的 JSON 数字里不失真 |
| `serverKeys` | 游戏服务器签发证明所用的 Ed25519 公钥；`signed` 排行榜至少需要一个 |
| `allowedOrigins` | 允许其页面调用服务的网页 origin；为空时省略 |
| `metrics` | `leaderboardd serve` 在这个地址上提供 `/healthz`、`/readyz` 和 `/metrics`，例如 `127.0.0.1:9103`，使用独立的监听器（见[健康检查与指标](backend-deploy.md#健康检查与指标)）；未设置时省略，此时这些端点都不存在 |

`ParseConfig` 拒绝未知字段、重复键、其他版本、第二个 YAML 文档、不带端口的 `metrics` 地址，以及重复或带路径、查询、片段、用户信息、通配符、1 到 65535 以外端口或 `http`、`https` 以外协议的 origin。可选字段保留文件里写的内容，`Config.Marshal` 按上表的顺序写出字段并在为空时省略 `allowedOrigins`、未设置时省略 `metrics`，所以这种形式的文件解析后再写出，逐字节不变。

## 排名

排行榜为每个账号记录它在当前周期内的最好成绩。只有按排行榜的顺序胜过该账号最好成绩的分数才会计入；相同的分数保留较早的那一次。分数相同时先达到的排在前面，再按账号 ID 排序，所以每个条目都有自己的名次。

周期通过 [`liveops/schedule`](liveops.md#墙上时钟计划) 计算，默认按 UTC 午夜重置（`at: "00:00"`、`tz: UTC`），因此未设置 `at` 和 `tz` 的榜单会生成与此前完全一致的 UTC 午夜周期 ID。设置 `at` 和 `tz` 可将榜单重置对齐到游戏的本地运营重置时间（例如 `at: "04:00"`、`tz: Asia/Tokyo`，或带夏令时的 `America/New_York`）。日榜、周榜或月榜在重置时开始一个新的空周期，上一个周期仍可读取，更早的周期按 `keep` 的数量保留。每个周期都有 ID：总榜为 `all`，月榜为 `YYYY-MM`，其余为周期在目标时区的本地开始日期，例如 `2026-11-23`。查询用 `current`（默认）、`previous` 或往期的 ID 指定周期。

```go
svc, err := selfhost.New(ctx, cfg, selfhost.Options{
	Store:  store,      // selfhost.OpenFileStore("scores", selfhost.FileStoreOptions{})
	Tokens: verifier,   // authtoken.NewVerifierFor(keySet, cfg.TokenAudience())，不要用 authtoken.NewVerifier
	Logger: slog.Default(),
})

res, err := svc.Submit(ctx, selfhost.Submission{Board: "high-score", Account: claims.Subject, Score: 4200})
// res.Entry.Rank、res.Improved、res.Period.ID

page, err := svc.Top(ctx, "high-score", "current", 0, 25)               // 第 1-25 名
near, err := svc.Around(ctx, "weekly-sprint", "previous", account, 5)   // 上下各 5 名
pals, err := svc.Friends(ctx, "high-score", "", friendIDs)              // 这些账号的排名
```

| 方法 | 作用 |
| --- | --- |
| `Submit` | 在排行榜的当前周期记录一个分数；`Result.Improved` 表示它是否成为该账号的最好成绩 |
| `Top` | 从第 `offset+1` 名起最多 `limit` 个条目（最多 100） |
| `Around` | 该账号的条目及其上下各最多 `radius` 个条目（最多 50）；靠近两端时窗口会平移，保持大小不变 |
| `Friends` | 游戏提供的最多 200 个账号（平台好友列表或游戏自己的社交关系）的条目，每个都带它在整张榜上的名次 |
| `Rank` | 单个账号的条目 |
| `Boards` | 所有排行榜及其当前周期和仍可读取的往期 |

错误有 `ErrUnknownBoard`、`ErrUnknownPeriod`（没有这个周期，或已不再保留）、`ErrNotRanked`、`ErrInvalidAccount`、`ErrScoreOutOfRange`、`ErrProofRequired`、`ErrInvalidProof`、`ErrProofExpired` 和 `ErrInvalidQuery`。

排名逻辑位于 `Ranker` 接口之后（`Submit`、`Top`、`Around`、`Rank`、`Friends`、`Total`、`DropPeriod`）。对于 `MemoryStore`、`FileStore` 或自定义 `Store`，`Service` 会用 `MemoryRanker` 包装该存储，每个周期在内存中维护一个顺序统计跳表（开销为 `O(log n)` 加上返回的条目数）。在一百万个账号的排行榜上，进程内基准测试取前 100 名约 7 µs，取榜单深处的 100 个条目约 60 µs，取账号附近的条目约 40 µs，提交约 10 µs（`go tool nsgo test ./pkg/online/leaderboard/selfhost -- -run '^$' -bench .`）；任何进程内查询超过 50 ms 时基准测试失败，CI 在每个拉取请求上运行这些查询基准测试。当存储本身实现了 `Ranker`（如 `sqlstore.Store`）时，`Service` 直接委托 SQL 执行排名，而不会把条目加载进内存。

## 服务器校验的成绩

客户端可以发送任意分数。`validation: signed` 的排行榜只接受带游戏服务器证明的成绩：服务器判定一局比赛或检查完回放后，对排行榜、账号和分数签名，把证明交给该玩家的客户端，客户端连同分数一起提交。

```go
key, err := authtoken.ParsePrivateKey(pemData) // 来自 leaderboardd genkey
prover, err := selfhost.NewProofSigner(key)
proof, err := prover.Sign("weekly-sprint", claims.Subject, result.TimeMillis)
// 把 proof 随比赛结果发给玩家
```

证明的形式是 `v1.<密钥 id>.<unix 秒>.<签名>`，即对排行榜、账号、分数和时间的 Ed25519 签名。服务拒绝缺少证明的成绩（`ErrProofRequired`），拒绝由不在 `serverKeys` 里的密钥签发、针对其他排行榜、账号或分数、或签发时间在未来的证明（`ErrInvalidProof`），也拒绝超过 `proofTTL` 的证明，以及在每日或每周排行榜上于当前周期开始之前签发的证明（`ErrProofExpired`），所以重置之前签发的成绩不会计入重置之后的周期。`Options.Leeway` 容许机器之间的时钟偏差。证明里写明了账号，所以玩家无法提交别人的证明。

## 操作符、元数据与月度周期

排行榜可以声明 `operator: best|set|increment|decrement`、`metadataMaxBytes` 和 `reset: monthly`。`best` 是默认值，保留更好的分数。`set` 替换分数，`increment` 加上提交的分数（不能为负），`decrement` 减去它；结果超出 `MaxSafeScore` 时返回 `score_out_of_range`。这三个操作符都要求 `validation: signed`，否则客户端可以提交任意变化；配置会拒绝未知的操作符。提交可以带一个子分数和一个 JSON 元数据对象，它们与分数一起替换条目中的值：在 best 榜上，分数相同时子分数较高者胜出；元数据大小受 `metadataMaxBytes` 限制（0 到 4096，为零时为 4096）。服务器证明签署的是榜单、账号和分数，不包括子分数和元数据。月度榜在每个 UTC 日历月的第一天重新开始，周期命名为 `YYYY-MM`。不含这些字段的配置含义不变。

## HTTP

`Service.Handler` 以 JSON 提供服务。除 `GET /v1/openapi.yaml` 外，每个请求都在 `Authorization: Bearer <token>` 里携带玩家的账号令牌；处理器用 `Options.Tokens` 离线校验，只接受签给配置中受众的令牌（见[令牌受众](accounts.md#令牌受众)），所以玩家发给游戏服务器的令牌无法替玩家提交成绩；`New` 拒绝其他受众的校验器，也拒绝接受其密钥集中游戏服务器受众的校验器，配置也不能写 `accounts`（账号服务自身的受众）。令牌的主体就是提交成绩的账号，所以玩家只能提交自己的成绩。完整的机器可读契约以 [OpenAPI 3.1 描述文件](https://nsgo.games/schemas/leaderboard-selfhost-openapi.v1.yaml) 发布，也通过 `GET /v1/openapi.yaml` 在线提供。

| 请求 | 响应 |
| --- | --- |
| `GET /v1/openapi.yaml` | YAML 格式的 OpenAPI 3.1 描述（无需认证） |
| `GET /v1/boards` | `{"boards": [{"name", "order", "operator", "metadataMaxBytes", "reset", "validation", "current", "previous"}]}` |
| `POST /v1/boards/{board}/scores` `{"score", "subscore", "metadata", "proof"}` | `{"period", "entry", "total", "improved"}` |
| `GET /v1/boards/{board}/top?period=&offset=&limit=` | 一页条目；缺省 `limit` 为 25 |
| `GET /v1/boards/{board}/around?period=&radius=` | 令牌所属账号附近的一页条目；缺省 `radius` 为 5 |
| `GET /v1/boards/{board}/friends?period=` | 从 `Options.Friends` 读取的令牌所属账号及其好友的一页条目（未配置时返回 `400 bad_request`） |
| `POST /v1/boards/{board}/friends?period=` `{"accounts": [id]}` | 这些账号的一页条目（配置了 `Options.Friends` 时忽略请求体，直接按服务端好友图排名） |

将 `Options.Friends` 设为 `FriendGraph`（例如 `pkg/online/social` 中的 `*social.Service` 或 `*social.Graph`）后，`Service.FriendsOf`、`GET /v1/boards/{board}/friends` 与 `POST /v1/boards/{board}/friends` 都从服务端好友图读取调用者的互为好友，不再信任客户端请求体中的账号列表，始终包含调用者自身并限制在 `MaxFriends` 以内。不设置 `Options.Friends` 则保持原有客户端传入账号列表的 `POST` 模式以向后兼容。

页面会去掉运维人员隐藏的账号（见[运维路由](#运维路由)），令牌自己的账号除外，被隐藏账号之下的名次随之前移。一页是 `{"board", "period", "total", "entries"}`，周期是 `{"id", "start", "end"}`（总榜没有 `start` 和 `end`），条目是 `{"rank", "account", "score", "subscore", "metadata", "achieved"}`。错误是 `{"error": code}`：`invalid_token` 401；`proof_required`、`invalid_proof` 和 `proof_expired` 403；`unknown_board`、`unknown_period` 和 `not_ranked` 404；`bad_request`、`invalid_account`、`invalid_metadata` 和 `score_out_of_range` 400；`request_too_large` 413；`unavailable` 503；`internal` 500。

条目里是账号 ID；要显示名字的游戏到自己的玩家资料里查找。对 `allowedOrigins` 中的 origin，处理器会应答 CORS 预检请求并允许 `Authorization` 和 `Content-Type`；其他 origin 不会收到 CORS 响应头。处理器要放在 TLS 和限流器之后。

## 游戏客户端

```go
import lbclient "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
```

`leaderboard/selfhost/client` 供游戏直接调用上述 HTTP 接口，不导入服务端包 `leaderboard/selfhost`，也不依赖 NSGo：

```go
c, err := lbclient.New(lbclient.Options{
	URL:   "https://scores.example.com",
	Token: acct.Token, // Audience 设为 lbclient.DefaultAudience 的 liveops.Account
})

boards, err := c.Boards(ctx)
res, err := c.Submit(ctx, "high-score", lbclient.Submission{
	Score:    4200,
	Subscore: 12,
	Metadata: json.RawMessage(`{"character":"knight"}`),
	Proof:    proof, // 仅 validation: signed 的榜单需要
})
top, err := c.Top(ctx, "high-score", lbclient.TopOptions{Period: "current", Limit: 25})
near, err := c.Around(ctx, "weekly-sprint", lbclient.AroundOptions{Period: "previous", Radius: 5})
me, err := c.Rank(ctx, "high-score", "current")
pals, err := c.Friends(ctx, "high-score", friendIDs, lbclient.FriendsOptions{})
```

- **账号令牌**：`Options.Token` 的签名与 `liveops.Account.Token` 一致（`func(context.Context) (string, error)`；测试或工具里可用 `lbclient.StaticToken(tok)`）。仅回环地址（`localhost`、`127.0.0.1`、`::1`）允许明文 `http://`；客户端拒绝跟随重定向，避免泄露持有者令牌。
- **Web 构建不引入 `net/http`**：`DefaultTransport()` 经 [httpfetch](httpfetch.md) 发送请求，在原生平台使用 `net/http`（可用 `lbclient.HTTPTransport(httpClient)` 或自定义 `Transport` 替换），在 `js/wasm` 上通过 `syscall/js` 直接调用浏览器 `fetch`（支持 `AbortController` 取消、`redirect: "manual"` 与有界流读取），完全不导入 `net/http`，避免把 Go 的 HTTP 与 TLS 栈打进 `.wasm`。跨 origin 调用时需在 `leaderboards.yaml` 的 `allowedOrigins` 中加入游戏页面 origin。
- **结构化错误与响应上限**：非 2xx 响应解码为 `*lbclient.APIError`（含 `StatusCode`、`Code`、`Message`、`RetryAfter`、`RawRetryAfter`），并可用 `errors.Is` 匹配哨兵错误（`ErrInvalidToken`、`ErrProofRequired`、`ErrInvalidProof`、`ErrProofExpired`、`ErrUnknownBoard`、`ErrUnknownPeriod`、`ErrNotRanked`、`ErrBadRequest`、`ErrInvalidAccount`、`ErrScoreOutOfRange`、`ErrInvalidMetadata`、`ErrRequestTooLarge`、`ErrRateLimited`、`ErrUnavailable`、`ErrInternal`）。响应体大小受 `Options.MaxResponseBytes` 限制（默认 4 MiB，超限时返回 `ErrResponseTooLarge`）。
- **接入 `leaderboard` 前端**：若想通过统一的 [`leaderboard.Service`](leaderboard.md#自部署排行榜) 提交和读取自部署榜单，在目录条目中添加 `selfHost` 并在 `leaderboard.New` 传入 `leaderboard.WithSelfHost(c)`。

## 存储

服务把记录保存在 `Store` 里。`NewMemoryStore` 用于测试。`OpenFileStore` 为每个排行榜周期保存一个 JSON Lines 文件，路径为 `<dir>/<board>/<period>.jsonl`，每创一次新的最好成绩写一行：

```json
{"account":"3f9a...","score":4200,"achieved":"2026-11-24T09:15:02.5Z"}
```

`New` 读取这些文件。它截掉崩溃时写了一半的最后一行，把大多是已被超越的成绩的文件改写为每个账号一行，并删除比排行榜保留的周期更早的周期；重置发生时也会随即删除。写入失败时会撤回已写的部分，所以文件里不会留下已告知客户端丢失的成绩。`New` 只删除它能归位的周期：从配置里移除的排行榜的成绩，以及在排行榜修改 `reset` 或 `weekStart` 之前保存的周期，都留在磁盘上，不再提供，并记录一条警告。比当前周期更晚的周期（开机时时钟落后的机器会看到这种情况）会保留下来，等时钟走到它时再提供。`FileStoreOptions.Sync` 让每次写入都刷到磁盘，适用于可能断电的机器。成绩之外的运维改动，即被隐藏的账号和手动重置，保存在 `<dir>/_admin.yaml` 中，这是一个带版本的 YAML 文件（见[文件格式](formats.md)），通过临时文件加重命名改写；删除账号的条目时也以同样方式改写其周期文件。自己实现的 `Store` 需要提供 `Load`、`Save`、`Drop`、`DeleteAccount`、`LoadAdmin`、`SaveHidden`、`DeleteHidden` 和 `SaveReset`。

## SQL 存储与排名

`selfhost/sqlitestore.Open` 打开纯 Go 的 SQLite 数据库，`selfhost/pgstore.Open` 打开 Postgres；通过 `Options.Store`（或 `Options.Ranker`）把任一 `*sqlstore.Store` 传给 `selfhost.New` 即可。由于 `sqlstore.Store` 同时实现了 `Store` 和 `Ranker`，`Service` 启动时不会把榜单条目加载到内存中，所有排名查询都在 SQL 中执行，因此共享同一个 Postgres 数据库的多个 `leaderboardd` 进程可以同时服务同一张榜。

两种后端都会在事务锁（Postgres 事务级咨询锁，或 SQLite 立即写事务）下把结构迁移到版本 4（`leaderboard_schema`）：

- `leaderboard_records` 按 `(board, period, account)` 保存每条记录的 `score`、`achieved`、`subscore` 和 `metadata`，并建立两个带方向的覆盖索引：`leaderboard_rank_desc` `(board, period, score DESC, subscore DESC, achieved ASC, account ASC)` 与 `leaderboard_rank_asc` `(board, period, score ASC, subscore DESC, achieved ASC, account ASC)`（在 Postgres 上为 `account` 指定 `COLLATE "C"`，确保在任意区域设置下都与 Go 的 UTF-8 字节序一致）。
- `leaderboard_period_counts` 通过 `AFTER INSERT` 和 `AFTER DELETE` 触发器精确维护每个 `(board, period)` 的条目总数，使 `Total`、`Top` 总数和启动时的周期发现保持 `O(1)`。
- `leaderboard_hidden` 和 `leaderboard_resets` 分别保存运维隐藏记录和手动重置；版本 1、2、3 的数据库会自动向前迁移，更新的 schema 版本会被拒绝。

每次 `Submit` 以单条原子 SQL upsert（`INSERT ... ON CONFLICT DO UPDATE`）执行：在 `best` 榜上，`WHERE` 子句只在分数更优（或同分且 `subscore` 更高）时更新；在 `set` 榜上直接替换；在 `increment` / `decrement` 榜上带 `MaxSafeScore` 边界检查并 `RETURNING score`，因此多进程并发提交绝不会丢失更优成绩或增量。`Top` 直接顺序读取方向索引；`Rank` 通过四段纯覆盖索引范围扫描统计严格更优的行数；`Around` 结合 `Rank` 与基于键值的双向邻域定位；`Friends` 对排序后的好友逐段计算互不相交区间的行数，使总扫描量不超过单次遍历。SQLite 使用 WAL 模式与单写连接（配合 `sqlitestore.OpenReader` 供健康探针只读查询）；Postgres 使用 `github.com/jackc/pgx/v5`。

自定义 `Ranker` 应通过 `storetest.Run` 契约测试：

```go
storetest.Run(t, func(t *testing.T) selfhost.Ranker { return openEmptyRanker(t) })
```

### 百万条目 SQL 基准测试

在一张含 1,000,000 条记录的 `descending` 总榜上（随机分数分布于 `[0, 10_000_000)`）：

| 后端 | `Top`（前 100 名） | `Around`（随机名次，radius 10） | `Submit`（高分段刷新） | 命令 |
| --- | --- | --- | --- | --- |
| 进程内（`MemoryRanker`） | 约 0.007 ms | 约 0.04 ms | 约 0.01 ms | `go tool nsgo test ./pkg/online/leaderboard/selfhost -- -run '^$' -bench .` |
| SQLite（`modernc.org/sqlite`，WAL，Apple M 系列） | 约 0.24 ms | 约 80 ms | 约 0.84 ms | `go tool nsgo test ./pkg/online/leaderboard/selfhost/sqlitestore -- -run '^$' -bench BenchmarkSQLite` |
| Postgres（`pgx/v5`） | 亚毫秒级索引扫描 | 覆盖索引名次计数 + 键值定位 | 亚毫秒级 upsert + 名次计数 | `LEADERBOARD_POSTGRES_DSN=... go tool nsgo test ./pkg/online/leaderboard/selfhost/pgstore -- -run '^$' -bench BenchmarkPostgres` |

得益于 `leaderboard_period_counts` 以 `O(1)` 返回总数以及方向索引免排序读取前 N 条，`Top` 和高分段 `Submit` 在百万条目下均保持亚毫秒级。榜单中段的 `Around` 主要耗时在于对前方约 500,000 条记录做精确覆盖索引计数（纯 Go 转译版 SQLite 约 80 ms；可在目标 Postgres 实例上运行 `BenchmarkPostgres` 测量原生 C 覆盖索引扫描延迟）。

## leaderboardd

```sh
leaderboardd init   -config leaderboards.yaml
leaderboardd genkey -key server.pem
leaderboardd serve  -config leaderboards.yaml -keyset keys.yaml -data scores -addr :8082
LEADERBOARD_POSTGRES_DSN=postgres://... leaderboardd serve -config leaderboards.yaml -keyset keys.yaml -addr :8082
```

`init` 写出一份只有一个总榜 `high-score` 且不含 `allowedOrigins` 的配置供修改；如果网页构建需要从其他 origin 调用该服务，请在 `serve` 之前把游戏页面的 origin 加入 `leaderboards.yaml` 的 `allowedOrigins`。`genkey` 写出一个游戏服务器签名密钥，并打印要粘贴进配置的 `serverKeys` 条目。`serve` 用账号服务的密钥集文件（由 `accountsd genkey` 写出）校验玩家令牌，只接受配置中 `audience` 的令牌，如果它等于密钥集的受众（即游戏服务器的受众）就拒绝启动，把成绩保存在 `-data` 下，收到 SIGINT 或 SIGTERM 时停止。`-sync` 在确认每条成绩之前先把它刷到磁盘，适用于可能断电的机器。也可以不用 `-data`，改用 `-sqlite <file>` 把成绩保存在 SQLite 数据库中，或用 `-postgres <dsn>`（或 `LEADERBOARD_POSTGRES_DSN`）保存在 Postgres 中；三者同时给出多个时 `serve` 会拒绝。设置了 `metrics` 时，`serve` 还会在该地址上响应 `/healthz`、`/readyz` 和 `/metrics`，导出请求和每个排行榜当前周期的条目数（见[健康检查与指标](backend-deploy.md#健康检查与指标)）。

`leaderboards.yaml` 末尾可选的 `admin:` 块让 `serve` 在单独的地址上运行[管理监听地址](admin.md)，接受运维人员会话和账号服务签发的 `admin` 持有者令牌，并提供[运维路由](#运维路由)；没有该块时不存在任何管理路由。配置拒绝把 `admin` 用作 `audience`。

## 运维路由

`Service.AdminRoutes` 返回排行榜的运维路由；配置中有 `admin:` 块时，`leaderboardd serve` 把它们加到自己的[管理监听地址](admin.md)上。每条路由要求一个权限，每次改变状态的调用都会写入一条审计记录，记下运维人员，作用对象为 `board:<board>/<account>` 或 `board:<board>`。内置的 `moderator` 角色可以读取、删除和隐藏；`operator` 和 `owner` 还可以重置。

| 请求 | 权限 | 响应 |
| --- | --- | --- |
| `GET /admin/v1/leaderboard/boards` | `leaderboard.read` | `{"boards": [{"name", "reset", "current", "previous", "hidden"}]}`，每个周期带有条目数 `entries`，`hidden` 是该榜上被隐藏的账号数 |
| `GET /admin/v1/leaderboard/boards/{board}/entries?period=&account=&offset=&limit=` | `leaderboard.read` | 一页条目，排名包括被隐藏的条目，每条带 `"hidden"`；给出 `account` 时只返回该账号的条目 |
| `DELETE /admin/v1/leaderboard/boards/{board}/entries/{account}?period=` | `leaderboard.delete` | `{"board", "account", "periods"}`，最新的周期在前；`period` 必填：`current`、`previous`、仍保留的周期 ID，或表示从该榜清除此账号的 `all` |
| `GET /admin/v1/leaderboard/boards/{board}/hidden` | `leaderboard.read` | `{"hidden": [{"account", "until", "reason", "by", "at"}]}` |
| `POST /admin/v1/leaderboard/boards/{board}/hide` `{"account", "until", "reason"}` | `leaderboard.hide` | 当前生效的隐藏 |
| `POST /admin/v1/leaderboard/boards/{board}/unhide` `{"account"}` | `leaderboard.hide` | 204；审计动作为 `leaderboard.unhide` |
| `POST /admin/v1/leaderboard/boards/{board}/reset` | `leaderboard.reset` | `{"board", "current", "previous"}` |

每项改动都经过内存中的排名，所以下一次查询就能看到；同时写入存储，所以重启后依然有效。删除的条目从 `top`、`around` 和 `friends` 中消失，其下的名次随之前移。被隐藏的账号不出现在其他玩家的任何页面中，对他们而言其下的名次也随之前移；而该账号自己的 `top`、`around`、`friends` 和提交结果仍会显示它，名次按它在未被隐藏账号中的位置计算。`until` 是未来的 RFC 3339 时间，到时隐藏结束；不给出时账号一直隐藏到被取消隐藏。`reason`（最多 256 字节）和运维人员只供运维查看，从不展示给玩家。重置每日、每周或每月榜时，当前周期在当前这一秒结束，并开始一个 ID 为该 UTC 时间（`20261125T163000Z`）的新周期，一直持续到被截断的周期原本的结束时间；结束的周期成为 `previous`，排行榜按 `keep` 保留更早的周期，自身的定期重置照常进行。总榜不保留更早的周期，所以重置会删除全部条目。同一秒内再次重置，或因时钟回拨而早于该榜上一次重置的重置，返回 `reset_too_soon`（409）。删除的审计记录列出每条被删条目的周期、分数、子分数和达成时间，重置的审计记录写明删除的条目数，因此运维失误可以查明并手工修复。错误是 `{"error": code}`：`bad_request` 和 `invalid_account` 400，`unauthorized` 401，`forbidden` 和 `csrf` 403，`unknown_board`、`unknown_period`、`not_ranked` 和 `not_hidden` 404，`request_too_large` 413，`unavailable` 503，`internal` 500。这些路由与玩家路由一起列在 [OpenAPI 描述文件](https://nsgo.games/schemas/leaderboard-selfhost-openapi.v1.yaml)中。

在 Go 中，`Service.DeleteAccount`、`Hide`、`Unhide`、`HiddenAccounts` 和 `ResetBoard` 完成同样的操作；`DeleteAccount(ctx, board, selfhost.AllPeriods, account)` 从该榜清除账号数据：它还会在服务不提供的周期中删除该账号，并移除对它的隐藏及其原因和运维人员；即使服务提供的周期里没有它的条目也会成功。`Top` 和 `Friends` 显示任何玩家看到的内容；`TopAs` 和 `FriendsAs` 接受查看的账号，HTTP 处理器从令牌中取得它。多个进程共享同一个 Postgres 存储时，在一个进程中提交的成绩、删除、隐藏和手动重置会立即对其他进程生效，无需重启。

## 锦标赛生命周期核心

`selfhost.Tournament` 为限额竞赛提供确定性的生命周期边界。`Join` 检查赛程窗口和 `MaxEntrants`，`Submit` 检查 `JoinRequired` 与 `MaxAttempts`，`Round` 根据配置的持续时长计算重复窗口。每一轮各自保存最佳成绩和尝试次数，因此 `MaxAttempts` 按轮计算；最后一轮在 `End` 结束，即使因此短于设定时长。`EndRound` 按轮次顺序结算所有已经结束的轮次，每轮只结算一次，按账号 ID 为同分结果确定排序，并在不持有锦标赛锁的情况下通过 `OnRoundEnd` 传递每轮的排名条目；向已结算轮次提交成绩返回 `ErrTournamentClosed`。该核心保存在内存中：重启会丢失参赛者、成绩以及哪些轮次已结算，因此持久化适配器必须先记录已结束的轮次，再启用奖励发放。

另见[部署后端服务](backend-deploy.md)，了解生产存储和守护进程拓扑。
