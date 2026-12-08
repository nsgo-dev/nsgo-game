### Added

- `game/pkg/online/storeverify/wechatpay`: `Client.QueryOrder` calls WeChat's `POST /wxa/game/queryorderinfo` (`pay_v2.queryOrder`) with `pay_sig` and session-key `signature` signing for order reconciliation (#1740).
- `game/pkg/online/economy`: `Service.CreditWeChatDelivery` credits verified WeChat mini game goods deliveries into the player's server-owned wallet atomically using `OutTradeNo` as the transaction idempotency key (#1740).
- `game/pkg/online/liveops`: `PurchasesOptions.MiniGame` (`MiniGamePurchasesOptions`, `MiniGameOrder`, `NewWeChatGameItemPayment`, `Purchases.ConfirmMiniGameDelivery`) drives mini game virtual payments through `miniprogram.RequestPayment` with server-signed orders, polling or realtime push delivery confirmation (`BuyPending` while waiting), and mapping of WeChat's minor-protection error `-15009` (`MiniGameMinorLimitCode`) to `antiaddiction.ErrSpendCapExceeded` and `accounts.ErrSpendCapExceeded` (#1740).
