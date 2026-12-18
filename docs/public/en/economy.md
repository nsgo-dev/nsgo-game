---
title: economy
description: Currencies, items, stores and purchases the server decides.
group: Multiplayer & Online
order: 138
---

`github.com/nsgo-dev/nsgo-game/pkg/online/economy` is a self-hostable, server-owned wallet and inventory service. Every currency balance, stackable item count, idempotency record, store purchase receipt and append-only ledger entry is stored as server-owned records (`pkg/online/records`), and every operation runs inside one atomic `records.Tx`. Games talk to it through `liveops.EconomyClient`, and `liveops.Purchases` can credit consumables straight into the server wallet instead of the client save.

| Package | What it holds |
| --- | --- |
| `economy` | `Service`, `Config`, `Wallet`, `RecordStore`, `MemoryStore`, HTTP `Handler` and `AdminRoutes` |
| `economy/sqlitestore` | A `RecordStore` in a SQLite file (pure Go, no cgo); local development, tests or a single durable node |
| `economy/pgstore` | A `RecordStore` in Postgres, shared by several service processes (production) |
| `economy/sqlstore` | The SQL schema (`economy_records`, `economy_schema`) and transactional queries both stores share |
| `economy/storetest` | The `RecordStore` and `Service` contract tests |
| `apps/economyd` | Standalone HTTP daemon (`init`, `genkey`, `codes generate`, `serve`) |
| `liveops` | `EconomyClient` and `PurchasesOptions.Economy`, the game client side |

Production: Postgres (`economy/pgstore`). Use `economy/sqlitestore` for local development, tests or a single node you back up yourself, and `MemoryStore` for tests only; see [Deploying backend services](backend-deploy.md).

## Configuration (`economy.yaml`)

`Config` is a versioned YAML file declaring currencies (with optional caps), stackable item kinds, player-callable catalog exchanges, in-app store products, server keys and HTTP listener settings:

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

`ParseConfig` refuses unknown fields, trailing documents, duplicate IDs, negative caps, exchanges that spend or grant nothing, products referencing undeclared currencies or items, and equal player/server audiences. `Config.Marshal` writes canonical 2-space YAML that round-trips byte for byte.

## Operations, records transactions and idempotency

- **Server-owned records**: each account's balances, inventory and monotonic ledger sequence live in `economy.wallet` / `state` (`OwnerRead`, `Private` write); idempotency keys live in `economy.idempotency` (`Private`); append-only history entries live in `economy.history` (`OwnerRead`, `Private` write) under zero-padded sequence keys; and global store transaction deduplication records live under owner `_economy` in `economy.purchase` (`Private`).
- **Idempotency**: every `Grant`, `GrantItem`, `GrantBundle`, `Spend`, `SpendItem`, `Exchange`, `CatalogExchange`, `AdminGrant` and `AdminDebit` requires a non-empty `key`. Replaying the same request with the same key returns the first `LedgerEntry` without changing any balance. Reusing a key for a different operation, currency, item or amount returns `ErrDuplicateKey`.
- **Bounds and atomicity**: amounts must be positive (`ErrInvalidAmount` otherwise). Spends and exchanges fail with `ErrInsufficient` rather than going negative, and grants fail with `ErrCapExceeded` before passing a cap or `math.MaxInt64`. Exchanges validate every spend and grant before committing one `records.Tx`, so they are all or nothing.
- **Composing with other records**: `Service.PlanGrant` returns the `records.Tx` for a currency grant (or `replayed=true` when the key already ran) so a match result commit can append its own `records.Put` or `records.Delete` and commit everything atomically via `store.Apply`.
- **Store purchases and revocations**: `Service.CreditPurchase(ctx, account, tx)` credits a configured `Product` multiplied by `tx.Quantity`, keyed globally by `tx.TransactionID` so retries are idempotent and another account cannot replay the same transaction (`ErrPurchaseClaimed`). `Service.RevokePurchase(ctx, tx)` claws back credited amounts (clamping at zero so balances never go negative), records a `purchase_revoke` ledger entry, and writes a tombstone for unseen transaction IDs so late credits fail with `ErrPurchaseRevoked`. `Service.HandleAppStoreNotification` connects directly to `storeverify.AppStore.NotificationHandler`.

## Authentication separation

Who may call what is enforced by separate token audiences and signing keys:

- **Player routes** accept bearer tokens issued by the [account service](accounts.md) for `Config.TokenAudience` (`economy` by default). A player token may only read the player's own wallet and history, execute catalog-defined exchanges (`POST /v1/exchanges/{id}`) and submit verified store purchases (`POST /v1/purchases/verify`). A player token can never grant currency or call `/v1/server/` routes (`401 invalid_token`), and a game-server player token is refused everywhere.
- **Server routes** under `/v1/server/` accept bearer tokens for `Config.ServerTokenAudience` (`economy-server` by default), signed by Ed25519 keys listed in `serverKeys` (generated with `economyd genkey`) or loaded via `-server-keyset`.
- **Operator routes** (`Service.AdminRoutes`) run only on the daemon's admin listener (`package admin`).

## HTTP API

The machine-readable OpenAPI 3.1 contract is published at [economy-openapi.v1.yaml](https://nsgo.games/schemas/economy-openapi.v1.yaml) and served live at `GET /v1/openapi.yaml`. Every response carries `Cache-Control: no-store`.

| Request | Auth | Answer |
| --- | --- | --- |
| `GET /v1/openapi.yaml` | None | OpenAPI 3.1 YAML specification |
| `GET /v1/wallet` | Player token | `{"account", "balances", "inventory", "sequence"}` |
| `GET /v1/history` | Player token | `{"entries": [...], "nextCursor"}` (`?limit=&before=`) |
| `POST /v1/exchanges/{id}` | Player token | `{"key"}` -> `LedgerEntry` |
| `POST /v1/purchases/verify` | Player token | `{"signedTransaction"}` -> `PurchaseResult` |
| `GET /v1/server/accounts/{id}/wallet` | Server token | `{"account", "balances", "inventory", "sequence"}` |
| `POST /v1/server/accounts/{id}/grant` | Server token | `{"currency"\|"item"\|"currencies"\|"items", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/server/accounts/{id}/spend` | Server token | `{"currency"\|"item"\|"currencies"\|"items", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/server/accounts/{id}/exchange` | Server token | `{"from", "to", "amount", "receive", "key", "reason"}` -> `LedgerEntry` |
| `POST /v1/webhooks/appstore` | Apple JWS | App Store Server Notifications V2 (`REFUND` / `REVOKE` -> `RevokePurchase`) |

### Operator routes

Mounted on the admin listener via `Service.AdminRoutes()` and audited through `pkg/online/audit`:

| Request | Permission | Answer |
| --- | --- | --- |
| `GET /admin/v1/economy/accounts/{id}/wallet` | `economy.read` | `{"account", "balances", "inventory", "sequence"}` |
| `GET /admin/v1/economy/accounts/{id}/ledger` | `economy.read` | `{"entries": [...], "nextCursor"}` |
| `POST /admin/v1/economy/accounts/{id}/grant` | `economy.grant` | `{"currency", "amount", "key", "reason"}` -> `LedgerEntry` |
| `POST /admin/v1/economy/accounts/{id}/debit` | `economy.debit` | `{"currency", "amount", "key", "reason"}` -> `LedgerEntry` |

## economyd

`apps/economyd` runs the service as a standalone daemon:

```sh
economyd init   -config economy.yaml
economyd genkey -key server.pem
economyd codes generate -campaign press-keys -count 100 -codes codes.yaml -sqlite economy.db
economyd serve  -config economy.yaml -keyset keys.yaml -sqlite economy.db [-news news.yaml] [-codes codes.yaml] [-schedule schedule.yaml] -addr :8083
ECONOMY_POSTGRES_DSN=postgres://... economyd serve -config economy.yaml -keyset keys.yaml -postgres -addr :8083
```

See [liveops](liveops.md#news-and-announcements) for `news.yaml`, the player inbox, `codes.yaml`, and the `inbox-send` / `codes-disable` admin commands served by `economyd`.

## On the device

Use `liveops.NewEconomyClient` in the game client and pass it as `PurchasesOptions.Economy` so consumables credit the server wallet instead of a client save:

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

See [liveops](liveops.md#server-wallet-purchases) for full purchase wiring details.
