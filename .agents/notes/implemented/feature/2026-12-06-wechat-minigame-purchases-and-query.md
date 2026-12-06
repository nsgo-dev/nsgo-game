# Agent Note: WeChat mini game Purchases mode, QueryOrder reconciliation and economy delivery

Status: implemented

## Problem

[The payment boundary](2026-11-28-wechat-mini-payments.md), [the push endpoint](2026-12-03-wechatpay-push-endpoint.md) and [the delivery stores](2026-12-04-wechatpay-delivery-stores.md) completed WeChat order signing and idempotent delivery notification handling, leaving four parts of #1740 open: reconciling delayed or missed pushes against WeChat's server order query API, crediting verified deliveries into the economy service keyed by `OutTradeNo`, driving NSGo's `miniprogram.RequestPayment` from `liveops.Purchases` with server-confirmed delivery (`BuyPending` while waiting), and mapping WeChat's minor-protection error `-15009` to the spending-limit error defined in #1649.

## Decision

1. **`wechatpay.Client.QueryOrder` (`pkg/online/storeverify/wechatpay/query.go`)**: calls WeChat mini game virtual payment 2.0 `POST /wxa/game/queryorderinfo` (`pay_v2.queryOrder`), signing `pay_sig = hmac_sha256(AppKey, "/wxa/game/queryorderinfo&" + body)` and `signature = hmac_sha256(SessionKey, body)` with fixed JSON field order and `sig_method=hmac_sha256`. `BizID` defaults to `BizGoods` (2) and `ZoneID` to `"1"`. Non-zero `errcode` returns `*APIError`, response bodies are capped at 1 MiB, and `*url.Error` is unwrapped on transport failures so `access_token` in the query string never leaks into error logs.
2. **`economy.Service.CreditWeChatDelivery` (`pkg/online/economy/wechat.go`)**: validates `wechatpay.Delivery` and delegates to `CreditPurchase` with `TransactionID: d.OutTradeNo`, `ProductID: d.GoodsInfo.ProductID` and `Quantity: d.GoodsInfo.Quantity`. Grants commit atomically with the purchase record keyed by `OutTradeNo`, so replays after a crash between `Deliver` and `DeliveryStore.Put` return the first `PurchaseResult` without double-granting, and cross-account claims fail with `ErrPurchaseClaimed`.
3. **`PurchasesOptions.MiniGame` (`pkg/online/liveops/purchases_minigame.go`)**: switches `liveops.Purchases` to mini game virtual payment mode without requiring a client `Ledger` or `Save`:
   - `Available()` reactively tracks `cx.Env().HasMiniProgramAPI(core.MiniProgramPayment)` (or `true` when a custom `RequestPayment` hook is supplied).
   - `Buy` enforces `AgeGate`/`ParentalGate` and `PreCheck`/`PreCheckAsync` before calling `CreateOrder`, tracks the returned `OutTradeNo` immediately (so an early push confirmation that races ahead of a slow or lost client payment callback resolves the order cleanly), and calls `miniprogram.RequestPayment` (with `NewWeChatGameItemPayment` building WeChat's `Item: true` params).
   - A `nil` payment callback never reports `Bought`: it marks `Pending(product)` true and waits up to `ConfirmTimeout` (default 15 s; negative values answer `BuyPending` immediately) for server confirmation via `CheckDelivery` polling (`cx.AfterFunc`, default 1 s) and/or `ConfirmMiniGameDelivery(outTradeNo)` (such as from a `pkg/online/realtime` push). Expiring `ConfirmTimeout` answers `BuyPending` while keeping `Pending(product)` true until `ConfirmMiniGameDelivery` or `Refresh` confirms delivery and fires `OnDelivered`.
4. **Mapping `-15009` (`MiniGameMinorLimitCode`)**: when `RequestPayment` fails with a `*miniprogram.HostError` whose `Code == -15009`, `Purchases` wraps it in an error whose `Unwrap() []error` matches both `antiaddiction.ErrSpendCapExceeded` and `accounts.ErrSpendCapExceeded` while preserving `core.PurchaseFailed` and `*miniprogram.HostError`, so one `errors.Is` check handles both server-side `PreCheck` spending caps and platform minor refusals.

## Alternatives considered

### Calling WeChat's mini program `/xpay/query_order` endpoint instead of `/wxa/game/queryorderinfo`

Strongest argument: `/xpay/query_order` does not require a player `session_key` signature. Rejected: mini game virtual payment 2.0 (`requestMidasPaymentGameItem` / `minigame_game_pay_goods_deliver_notify`) uses the `pay_v2` game endpoints (`/wxa/game/queryorderinfo`) which accept `out_trade_no`, `offer_id`, `zone_id` and `biz_id`, matching the rest of `wechatpay`.

### Reporting `Bought` as soon as `miniprogram.RequestPayment` returns `nil`

Strongest argument: simpler and avoids polling or push wiring. Rejected: WeChat explicitly documents that the client callback can be lost and is not the delivery signal; trusting it causes the UI to show items granted before the server has verified and credited the push.

### Wrapping `-15009` with only `antiaddiction.ErrSpendCapExceeded`

Strongest argument: `antiaddiction` is the policy package from #1649. Rejected: `pkg/online/accounts` also exports `accounts.ErrSpendCapExceeded` for `POST /v1/me/spend/check` in `PreCheckAsync`; matching both in `Unwrap()` lets callers check either sentinel with one handler.

## Consequences

Issue #1740 is complete across server signing, push endpoint, durable stores, order reconciliation, economy crediting, client `Purchases` integration and `-15009` error mapping. `miniprogram.RequestPayment` has no `nsgotest` host hook outside `js && wasm && nsgominiprogram`, so `MiniGamePurchasesOptions.RequestPayment` provides the test and custom-host seam while production mini game builds leave it nil to call `miniprogram.RequestPayment` directly.
