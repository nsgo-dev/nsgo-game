---
title: economy
description: 由服务器裁决的货币、道具、商店和购买。
group: 联机与在线服务
order: 138
---

`github.com/nsgo-dev/nsgo-game/pkg/online/economy` 是一个可自托管的服务端权威钱包与物品栏服务。所有货币余额、可堆叠物品数量、幂等记录、商店购买凭据和只追加流水账本都以服务端权威记录（`pkg/online/records`）存储，每次变更都在单个原子 `records.Tx` 事务内提交。游戏客户端通过 `liveops.EconomyClient` 与其通信，并可将 `liveops.Purchases` 直接接入服务端钱包，使消耗品内购入账到服务端而不是客户端存档。

| 包 | 职责 |
| --- | --- |
| `economy` | `Service`、`Config`、`Wallet`、`RecordStore`、`MemoryStore`、HTTP `Handler` 与 `AdminRoutes` |
| `economy/sqlitestore` | 基于 SQLite 文件的 `RecordStore`（纯 Go，无 cgo）；适合本地开发、测试或单节点持久化部署 |
| `economy/pgstore` | 基于 Postgres 的 `RecordStore`，可供多进程共享（生产环境） |
| `economy/sqlstore` | SQLite 与 Postgres 共用的表结构（`economy_records`、`economy_schema`）和事务查询 |
| `economy/storetest` | `RecordStore` 与 `Service` 契约测试套件 |
| `apps/economyd` | 独立 HTTP 守护进程（`init`、`genkey`、`codes generate`、`serve`） |
| `liveops` | 游戏客户端侧的 `EconomyClient` 与 `PurchasesOptions.Economy` |

生产环境请使用 Postgres（`economy/pgstore`）；`economy/sqlitestore` 适合本地开发、测试或自行备份的单节点；`MemoryStore` 仅用于测试；详见[部署后端服务](backend-deploy.md)。

## 配置（`economy.yaml`）

`Config` 是带版本的 YAML 配置文件，声明货币（及可选上限）、可堆叠物品种类、玩家可调用的目录兑换、内购商品、服务器公钥与 HTTP 监听设置：

```yaml
version: 1
audience: economy
serverAudience: economy-server
currencies:
  - id: coins
    cap: 1000000
  - id: gems
items:
  - id: health-potion
    cap: 99
  - id: starter-sword
    cap: 1
exchanges:
  - id: buy-potion
    spendCurrencies:
      - id: coins
        amount: 50
    grantItems:
      - id: health-potion
        amount: 1
products:
  - id: com.example.game.gems100
    currencies:
      - id: gems
        amount: 100
allowedOrigins:
  - https://play.example.com
metrics: 127.0.0.1:9104
```

`ParseConfig` 拒绝未知字段、尾随文档、重复 ID、负数上限、不消耗或不发放任何内容的兑换、引用未声明货币/物品的商品，以及玩家与服务端相同的 audience。`Config.Marshal` 输出规范的 2 空格 YAML，经加载与保存往返后逐字节不变。

## 操作、记录事务与幂等性

- **服务端权威记录**：每个账号的余额、物品栏和单调流水序号存在 `economy.wallet` / `state`（`OwnerRead`、`Private` 写入）；幂等键存在 `economy.idempotency`（`Private`）；只追加流水账本按 20 位补零序号存在 `economy.history`（`OwnerRead`、`Private` 写入）；全局商店交易去重记录存在系统所有者 `_economy` 的 `economy.purchase`（`Private`）。
- **幂等性**：每次 `Grant`、`GrantItem`、`GrantBundle`、`Spend`、`SpendItem`、`Exchange`、`CatalogExchange`、`AdminGrant` 与 `AdminDebit` 都必须提供非空 `key`。使用相同键重放同一请求会原样返回首次 `LedgerEntry` 而不修改任何余额；将已用键复用于不同操作、货币、物品或数量会返回 `ErrDuplicateKey`。
- **边界与原子性**：数量必须为正数（否则返回 `ErrInvalidAmount`）。消费与兑换绝不会让余额为负（不足时返回 `ErrInsufficient`），发放超过上限或超过 `math.MaxInt64` 时返回 `ErrCapExceeded`。兑换在提交单个 `records.Tx` 前校验全部消耗与发放，做到全有或全无。
- **与其他记录组合事务**：`Service.PlanGrant` 返回一次发放对应的 `records.Tx`（若该幂等键已执行则返回 `replayed=true`），对局结算等服务端流程可将自己的 `records.Put` 或 `records.Delete` 拼入同一事务并调用 `store.Apply` 原子提交。
- **商店购买入账与退款撤销**：`Service.CreditPurchase(ctx, account, tx)` 按 `tx.TransactionID` 全局去重发放 `Product` 内容（按 `tx.Quantity` 倍增），重试返回首次结果，其他账号重放同一交易返回 `ErrPurchaseClaimed`。`Service.RevokePurchase(ctx, tx)` 扣回已入账内容（余额和物品下限截断至 0，绝不为负），写入 `purchase_revoke` 流水；若交易尚未入账则写入撤销墓碑，阻止延迟入账（返回 `ErrPurchaseRevoked`）。`Service.HandleAppStoreNotification` 可直接接入 `storeverify.AppStore.NotificationHandler`。

## 鉴权隔离

不同角色的权限通过独立的令牌 audience 与签名密钥严格隔离：

- **玩家接口**接收[账号服务](accounts.md)为 `Config.TokenAudience`（默认 `economy`）签发的 Bearer 令牌，仅允许读取本人钱包与历史、执行 `economy.yaml` 声明的目录兑换（`POST /v1/exchanges/{id}`）及校验商店购买（`POST /v1/purchases/verify`）。玩家令牌永远无法发放货币或访问 `/v1/server/` 接口（`401 invalid_token`），游戏服玩家令牌也会在所有接口被拒绝。
- **服务端接口**（`/v1/server/`）接收 `Config.ServerTokenAudience`（默认 `economy-server`）的 Bearer 令牌，由 `serverKeys`（可用 `economyd genkey` 生成）或 `-server-keyset` 配置的 Ed25519 密钥签发。
- **运维接口**（`Service.AdminRoutes`）仅挂载在守护进程独立的管理监听器（`package admin`）上。

## HTTP 接口

机器可读的 OpenAPI 3.1 规范发布在 [economy-openapi.v1.yaml](https://nsgo.games/schemas/economy-openapi.v1.yaml)，并在运行时通过 `GET /v1/openapi.yaml` 提供。所有响应均带 `Cache-Control: no-store`。

| 请求 | 鉴权 | 响应 |
| --- | --- | --- |
| `GET /v1/openapi.yaml` | 无 | OpenAPI 3.1 YAML 规范 |
| `GET /v1/wallet` | 玩家令牌 | `{"account", "balances", "inventory", "sequence"}` |
| `GET /v1/history` | 玩家令牌 | `{"entries": [...], "nextCursor"}`（`?limit=&before=`） |
| `POST /v1/exchanges/{id}` | 玩家令牌 | `{"key"}` -> `LedgerEntry` |
| `POST /v1/purchases/verify` | 玩家令牌 | `{"signedTransaction"}` -> `PurchaseResult` |
| `GET /v1/server/accounts/{id}/wallet` | 服务端令牌 | `{"account", "balances", "inventory", "sequence"}` |
| `POST /v1/server/accounts/{id}/grant` | 服务端令牌 | `{"currency"\|"item"\|"currencies"\|"items", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/server/accounts/{id}/spend` | 服务端令牌 | `{"currency"\|"item"\|"currencies"\|"items", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/server/accounts/{id}/exchange` | 服务端令牌 | `{"from", "to", "amount", "receive", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/webhooks/appstore` | Apple JWS | App Store Server Notifications V2（`REFUND` / `REVOKE` -> `RevokePurchase`） |

### 运维接口

通过 `Service.AdminRoutes()` 挂载到管理监听器，并经 `pkg/online/audit` 记录审计日志：

| 请求 | 权限 | 响应 |
| --- | --- | --- |
| `GET /admin/v1/economy/accounts/{id}/wallet` | `economy.read` | `{"account", "balances", "inventory", "sequence"}` |
| `GET /admin/v1/economy/accounts/{id}/ledger` | `economy.read` | `{"entries": [...], "nextCursor"}` |
| `POST /admin/v1/economy/accounts/{id}/grant` | `economy.grant` | `{"currency", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /admin/v1/economy/accounts/{id}/debit` | `economy.debit` | `{"currency", "amount", "key", "reason"}` -> `LedgerEntry` |

## economyd

`apps/economyd` 以独立守护进程运行经济服务：

```sh
economyd init   -config economy.yaml
economyd genkey -key server.pem
economyd codes generate -campaign press-keys -count 100 -codes codes.yaml -sqlite economy.db
economyd serve  -config economy.yaml -keyset keys.yaml -sqlite economy.db [-news news.yaml] [-codes codes.yaml] [-schedule schedule.yaml] -addr :8083
ECONOMY_POSTGRES_DSN=postgres://... economyd serve -config economy.yaml -keyset keys.yaml -postgres -addr :8083
```

`economyd` 提供的 `news.yaml`、玩家收件箱、`codes.yaml` 与 `inbox-send` / `codes-disable` 运维命令详见 [liveops](liveops.md#新闻与公告)。

## 客户端接入

在游戏客户端中使用 `liveops.NewEconomyClient` 并传入 `PurchasesOptions.Economy`，即可把消耗品购买直接入账到服务端钱包，而无需写入客户端存档：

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
	Economy: econ,
})
_ = shop
```

完整内购接入方式见 [liveops](liveops.md#服务端钱包内购)。
