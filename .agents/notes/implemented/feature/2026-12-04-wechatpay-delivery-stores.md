# Agent Note: WeChat payment delivery stores

Status: implemented

## Problem

[The payment boundary](2026-11-28-wechat-mini-payments.md) delivered each order once through a `DeliveryStore`, but the only store was `MemoryStore`, which forgets deliveries on restart, so a push the platform retries after a restart grants the goods again. Its per-key lock lives inside one `Handler`, so several server processes behind one durable store could each pass `Get`, each call `Deliver` and grant twice; the docs left that to every game's own `Deliver`.

## Decision

`wechatpay/sqlstore` is the `DeliveryStore` over `database/sql`, written once for SQLite and Postgres with a `Dialect` as the cloud save store has, and opened through `wechatpay/sqlitestore` (modernc.org/sqlite, one connection, one process) or `wechatpay/pgstore` (pgx), so a game links one driver:

- One table, `wechatpay_deliveries(out_trade_no PRIMARY KEY, payload, delivered_at)`, versioned in `wechatpay_schema` (`SchemaVersion` 1); `New` refuses a newer schema. `payload` is a byte column (`BLOB`, `BYTEA`), not text, because Go's JSON decoder accepts a `Payload` that is not valid UTF-8 and a Postgres `TEXT` column would refuse it, failing `Put` after `Deliver` on every retry.
- `Put` is `INSERT ... ON CONFLICT (out_trade_no) DO NOTHING`, so the first record of an order stays, as `DeliveryStore` requires.
- `wechatpay.DeliveryLocker` is a new optional interface on the store: `Lock(ctx, outTradeNo) (unlock, error)`. `Handle` takes it after its in-process lock and holds it around `Get`, `Deliver` and `Put`. `sqlstore.Store.Lock` opens a transaction running the dialect's `LockOrder`, on Postgres `pg_advisory_xact_lock(2004381817, hashtext(outTradeNo))` (class key "wxpy"), and unlock rolls it back. SQLite has no `LockOrder`, so its `Lock` returns at once: a SQLite store serves one process, whose `Handler` already serializes.
- `wechatpay/storetest.Run` is the `DeliveryStore` contract (empty store, round trip of non-UTF-8 bytes, first put wins, separate orders, copied payloads, concurrent puts, a `Handler` delivering ten retries once and retrying a failed delivery), and `RunShared` takes two stores on one database as two processes: each sees the other's records, a locked order blocks the other until released while other orders do not, and two `Handler`s splitting sixteen concurrent retries with a slow `Deliver` deliver once. `MemoryStore`, both SQLite modes and Postgres run `Run`; Postgres also runs `RunShared`, in CI's Postgres job with `WECHATPAY_POSTGRES_DSN`, and `wechatpay`'s own tests run `RunShared` over a memory store with a shared lock, which fails without the `DeliveryLocker` call in `Handle`.

## Alternatives considered

### A session-level advisory lock on a dedicated connection

Strongest argument: no transaction stays open while `Deliver` runs. Rejected: if the unlock statement fails, `database/sql` returns the connection to the pool still holding the lock and every later retry of that order waits forever; a transaction-level lock is released by rollback, by the connection closing and by `ctx` ending.

### Making `Lock` a `Handler` field the game wires to the store

Strongest argument: explicit wiring, no type assertion. Rejected: a game that sets `Store` to the Postgres store and forgets the field gets the race back silently; the optional interface, like `io.WriterTo`, makes the safe path the default.

### Granting inside the store's transaction

Strongest argument: recording and granting commit together, so a crash between them cannot deliver twice. Rejected for now: it ties `Deliver` to the store's database and `*sql.Tx`, while games grant through their own economy service; the docs keep saying that a game whose grants must never repeat keeps `Deliver` idempotent on `OutTradeNo`.

## Consequences

A Postgres-backed push URL may run on several processes without an idempotent `Deliver`, except for a crash between `Deliver` and `Put`. Each order being delivered holds one pooled Postgres connection for its lock for the length of `Deliver` and takes a second for `Get` and `Put`, so a pool capped with `SetMaxOpenConns` must allow two per order handled at once or `Get` waits until `ctx` ends. The table only grows; pruning old deliveries is left to the operator, since a retry can arrive up to the platform's last retry and a pruned order would deliver again. The remaining pieces of #1740 (order query reconciliation, economy crediting, client `Purchases` mode and `-15009` mapping) are covered in [the client Purchases mode and order query](2026-12-06-wechat-minigame-purchases-and-query.md).
