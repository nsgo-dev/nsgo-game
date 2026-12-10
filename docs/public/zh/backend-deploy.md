---
title: 部署后端服务
description: 用 Postgres、备份和监控把服务部署到生产环境。
group: 联机与在线服务
order: 135
---

生产环境运行在 Postgres 上。嵌入式存储只适合开发、测试或由你自己负责备份的单台机器，内存存储仅用于测试。

## 选择存储

| 环境 | 账号（`accountsd`） | 云存档（`cloudsaved`） | 排行榜（`leaderboardd`） |
| --- | --- | --- | --- |
| 生产环境 | Postgres（`pgstore`，`-postgres`） | Postgres（`pgstore`，`-postgres`） | Postgres（`pgstore`，`-postgres` 或 `LEADERBOARD_POSTGRES_DSN`） |
| 自行备份的单节点、本地开发、测试 | SQLite（`sqlitestore`，`-sqlite`） | SQLite（`sqlitestore`，`-sqlite`） | SQLite（`sqlitestore`，`-sqlite`）或 JSON Lines（`-data`） |
| 仅用于测试 | `accounts.NewMemoryStore` | `cloudsave.NewMemoryStore` | `selfhost.NewMemoryStore` |

三个服务的表名各自带有前缀（`accounts`、`account_identities`、`account_sessions`、`accounts_schema`；`cloudsave_slots`、`cloudsave_versions`、`cloudsave_schema`；`leaderboard_records`、`leaderboard_period_counts`、`leaderboard_hidden`、`leaderboard_resets`、`leaderboard_schema`）。你可以让它们共用一个 Postgres 数据库（放在默认 schema，或通过 DSN 中的 `search_path` 为每个服务分配独立 schema），也可以在需要独立凭据或独立扩容时分别使用各自的数据库。

每个守护进程都支持从环境变量读取 Postgres 连接串，避免把密钥暴露在进程命令行中：

- `ACCOUNTS_POSTGRES_DSN`：`accountsd serve -postgres` 必需。
- `CLOUDSAVE_POSTGRES_DSN`：`cloudsaved serve -postgres` 必需。
- `LEADERBOARD_POSTGRES_DSN`：省略 `-data`、`-sqlite` 和 `-postgres` 时由 `leaderboardd serve` 读取（也可用 `-postgres <dsn>` 传入）。

## SQLite 的限制

SQLite（`sqlitestore`）是纯 Go 实现，不需要外部数据库服务器，适合笔记本本地开发或单台小型虚拟机。把玩家数据放到它上面之前，要清楚它无法承受哪些情况：

- **每个文件只能有一个进程**：每个 `sqlitestore` 以预写日志（WAL）模式打开单一写连接。你不能在负载均衡器后面启动第二个副本去共享同一个文件，把 SQLite 文件放到网络文件系统（NFS、EFS）上会导致损坏。
- **没有时间点恢复**：恢复精度最多只能到最近一次完整备份。
- **WAL 文件必须一同备份**：SQLite 会在 `<file>` 旁边写出 `<file>-wal` 和 `<file>-shm`。绝对不要在守护进程运行时只复制主 `.db` 文件。要么先停止守护进程再把三个文件一并复制，要么使用 SQLite 的在线备份接口生成一致快照（例如 `sqlite3 saves.db ".backup saves-backup.db"`）。
- **存储卷必须比容器活得久**：使用临时磁盘的容器一旦被编排器重新调度到另一台节点，就会丢失所有账号和存档。务必挂载持久卷并定期做异地备份。

## 排行榜持久化与排名

`leaderboardd` 支持三种存储：

- **文件存储（`-data <dir>`）**：每个榜单周期一个 JSON Lines 文件，外加 `_admin.yaml`。它通过 `selfhost.MemoryRanker` 在单进程内存中排名，启动时会加载所有活跃周期，启动时间随条目数增长。在可能断电的机器上可传 `-sync`，让每条成绩确认前先刷盘。
- **SQL 存储（`-sqlite <file>`、`-postgres` / `LEADERBOARD_POSTGRES_DSN`）**：以事务方式把成绩、周期计数、被隐藏账号和手动重置持久化到 SQLite 或 Postgres，并直接通过 SQL 执行排名查询（`selfhost.Ranker`），启动时无需把条目加载进内存。

使用 Postgres（`-postgres` / `LEADERBOARD_POSTGRES_DSN`）时，**多个 `leaderboardd` 副本可以在负载均衡器之后同时服务同一张榜**：原子 upsert 在跨进程并发提交时保留最优成绩和增量，在一个进程中提交的成绩、删除、隐藏和手动重置会立即对其他进程生效。SQLite 仍遵循上文所述的单文件单进程限制。

## 备份、恢复与 Schema 升级

使用托管 Postgres 快照（开启时间点恢复）或 `pg_dump` 备份，并在上线前以及重大升级后定期在全新数据库中演练恢复。

每个 SQL 存储都在各自的版本表中记录 schema 版本：`accounts_schema`（账号）、`cloudsave_schema`（云存档）和 `leaderboard_schema`（排行榜）。守护进程打开数据库时会自动创建缺失的表或迁移旧 schema；在 Postgres 上迁移会持有咨询锁，因此滚动部署期间多个实例可以同时启动。

每个守护进程都会拒绝 schema 版本比自己更新的数据库。升级只能**向前推进**：不要让旧版本二进制连接已经被新版本迁移过的数据库。部署会升级 schema 版本的发布前务必先备份，以便必须回退时从备份恢复。

## 参考拓扑

`accounts`、`cloudsave` 和 `leaderboard/selfhost` 的 HTTP 处理器本身都不终止 TLS，也不做限流。请把三个守护进程放在同一个终止 TLS 的反向代理（如 Caddy、nginx、Envoy 或云负载均衡器）之后，由代理按 IP 和路由实施限流，并按路径或主机名把请求转发到各守护进程面向玩家的监听地址。

为每个守护进程明确指定监听地址（`accountsd` 默认 `:8080`，`cloudsaved` 默认 `:8081`，`leaderboardd` 默认 `:8082`），并把 `metrics` 和 `admin` 监听器绑定到公开代理不会转发的私有地址：

```sh
ACCOUNTS_POSTGRES_DSN="$ACCOUNTS_DSN" \
  accountsd serve -config accounts.yaml -key key.pem -keyset keys.yaml -postgres -addr 127.0.0.1:8080

CLOUDSAVE_POSTGRES_DSN="$CLOUDSAVE_DSN" \
  cloudsaved serve -config cloudsave.yaml -keyset keys.yaml -postgres -addr 127.0.0.1:8081

LEADERBOARD_POSTGRES_DSN="$LEADERBOARD_DSN" \
  leaderboardd serve -config leaderboards.yaml -keyset keys.yaml -addr 127.0.0.1:8082
```

同时为三者配置独立的私有 `metrics` 地址（例如 `127.0.0.1:9101`、`127.0.0.1:9102` 和 `127.0.0.1:9103`），让代理和 Prometheus 访问 `/healthz`、`/readyz` 和 `/metrics` 而又不暴露给玩家。如果网页构建从其他 origin 访问服务，请在各守护进程配置中的 `allowedOrigins` 里列出游戏页面的 origin。

### 密钥共享与轮换

`accountsd genkey` 会创建私钥文件（`0600` 权限的 PEM）并把公钥原子地追加到 `keys.yaml`。私钥只应由 `accountsd` 读取，`keys.yaml` 通过受保护的密钥存储分发给 `cloudsaved`、`leaderboardd` 和游戏服务器。

`cloudsaved` 和 `leaderboardd` 只在启动时读取一次 `-keyset`。要在不让现有令牌失效的前提下轮换签名密钥：

1. 运行 `accountsd genkey -config accounts.yaml -key key-new.pem -keyset keys.yaml`，生成新密钥并把新公钥加入 `keys.yaml`。
2. 把更新后的 `keys.yaml` 分发给 `cloudsaved`、`leaderboardd` 和游戏服务器，并重启 `cloudsaved` 和 `leaderboardd` 使其加载新公钥。
3. 使用 `-key key-new.pem -keyset keys.yaml` 重启 `accountsd`；它会用新密钥签发新令牌，同时继续接受并提供 `keys.yaml` 中的所有公钥。
4. 等 `tokenTTL` 过去、旧密钥签发的所有令牌都过期后，从 `keys.yaml` 移除旧公钥、重新分发并删除旧私钥。

### 运维管理监听器

在每个守护进程的配置中加入 `admin:` 块，为运维人员提供[管理监听地址](admin.md)。把它绑定到私有地址，绝不要用代理向玩家转发的公开地址；只通过 VPN 或带访问控制、终止 TLS 并设置 `X-Forwarded-Proto: https` 的代理暴露它，这样会话 Cookie 才带 `Secure`。运维人员文件放在版本控制中，其 `.totp.yaml` 密钥文件和审计目录放在受保护的存储上，并让共用同一运维人员文件的每个守护进程都能写入它旁边记录已接受 TOTP 验证码的 `.totp-used` 目录；审计目录是只追加的文本，可以像其他日志一样发送到日志存储。

## 健康检查与指标

配置把 `metrics` 设为监听地址时，每个守护进程都会提供部署端点；不设置时这些端点不存在，它们也从不与玩家访问的监听器共用：

```yaml
metrics: 127.0.0.1:9101
```

| 端点 | 响应 |
| --- | --- |
| `GET /healthz` | 进程运行期间返回 `200` |
| `GET /readyz` | 数据库在 2 秒内响应 ping 时返回 `200`，否则返回 `503`；`leaderboardd -data` 检查分数目录是否存在 |
| `GET /metrics` | 下表中的序列，使用 Prometheus 文本格式 |

把负载均衡器的就绪探针指向 `/readyz`，失去数据库的实例会离开轮转，等数据库恢复后再回来；把存活探针指向不依赖数据库的 `/healthz`，这样数据库故障时编排器不会重启所有实例。使用 SQLite 且配置了 `metrics` 或 `admin` 时，`/readyz`、`GET /admin/v1/health` 和存储统计通过数据库文件上另开的一个只读句柄读取，所以存储唯一连接上的长时间写入（例如慢磁盘上的大存档）既不会让探针失败，也不必排在抓取之后。`metrics` 端点没有身份验证：把 `metrics` 绑定到 `127.0.0.1`、私有网卡，或代理不转发的端口。`metrics` 地址不是回环地址（例如为集群内 Prometheus 设的 `:9101`）时，守护进程启动时会记录一条警告作为提醒。配置了 `admin:` 块时，管理监听器也会在需要身份验证的 `GET /admin/v1/health` 上为拥有 `health.read` 权限的运维人员提供相同的就绪检查和 Prometheus 指标。

| 序列 | 守护进程 | 含义 |
| --- | --- | --- |
| `nsgo_http_requests_total{route,code}` | 全部 | 已处理的请求数，按路由模式（例如 `POST /v1/guest`）和状态码区分；没有匹配任何路由的请求计入 `route="unmatched"` |
| `nsgo_http_request_duration_seconds{route}` | 全部 | 处理请求耗时的直方图，从 5 ms 到 10 s |
| `nsgo_accounts_signins_total{method}` | `accountsd` | 返回了凭据的登录次数，`method` 为 `guest`、`register`、`email` 或 `identity` |
| `nsgo_accounts_signin_failures_total{method}` | `accountsd` | 以错误状态码结束的登录次数 |
| `nsgo_accounts_accounts`、`nsgo_accounts_sessions` | `accountsd` | 账号数，以及已登录且尚未登出的设备会话数 |
| `nsgo_cloudsave_accounts` | `cloudsaved` | 至少有一个槽位（有效或已删除）的账号数 |
| `nsgo_cloudsave_slots` | `cloudsaved` | 最新版本是存档而不是删除的槽位数 |
| `nsgo_cloudsave_stored_bytes` | `cloudsaved` | 所有槽位所有保留版本的载荷字节数 |
| `nsgo_leaderboard_entries{board}` | `leaderboardd` | 在排行榜当前周期有分数的账号数 |
| `nsgo_audit_dropped_total` | 全部（配置 `admin:` 时） | 在到达审计日志前被丢弃的审计记录数 |

账号、会话、槽位和字节数的统计会全表扫描，所以守护进程每 15 秒最多统计一次，其间的抓取都返回上一次的结果；抓取间隔短于 15 秒时会看到重复的值。每次统计 5 秒内未完成就放弃，下一次统计之前的抓取都不含这些序列，并在日志中记录一条警告。围绕 `accounts.New`、`cloudsave.New` 或 `selfhost.New` 构建自己服务器的程序，可以从 `servicehealth` 包得到相同的端点：用 `servicehealth.Requests` 包装玩家处理器，向 `servicehealth.Health` 添加收集器，再用 `servicehealth.Listen` 提供服务，或用 `Register` 挂到另一个监听器上。`servicehealth.AuditCollector` 把 `audit.Writer` 丢弃的记录导出为 `nsgo_audit_dropped_total`。
