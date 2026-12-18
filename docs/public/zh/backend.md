---
title: backend
description: 用一个处理器提供账号、存档、排行榜和你自己的接口。
group: 联机与在线服务
order: 134
---

`github.com/nsgo-dev/nsgo-game/pkg/online/backend` 把在线服务的 HTTP 处理器和编译进游戏的 RPC 路由组合为一个可嵌入的 `http.Handler`，让一个服务器进程同时承载 [accounts](accounts.md)、[cloudsave](cloudsave.md)、[leaderboard/selfhost](leaderboard-selfhost.md) 以及游戏自己的服务端调用。

```go
b, err := backend.NewWithOptions(func(r *http.Request) (backend.Caller, error) {
    claims, err := verifyBearer(r)
    if err != nil {
        return backend.Caller{}, err
    }
    return backend.Caller{AccountID: claims.Subject}, nil
}, backend.Options{
    AllowedOrigins:       []string{"https://play.example.com"},
    RateLimit:            backend.RateLimit{Limit: 60, Window: time.Minute},
    GuestCreateRateLimit: backend.RateLimit{Limit: 5, Window: time.Minute},
})
if err != nil {
    log.Fatal(err)
}
if err := b.Mount("/accounts/", accountsService.Handler()); err != nil {
    log.Fatal(err)
}
if err := b.Mount("/saves/", cloudsaveService.Handler()); err != nil {
    log.Fatal(err)
}
if err := b.RPC("claim-daily-reward", func(ctx context.Context, caller backend.Caller, raw json.RawMessage) (any, error) {
    return rewards.Claim(ctx, caller.AccountID)
}); err != nil {
    log.Fatal(err)
}
log.Fatal(http.ListenAndServe(":8080", b))
```

不需要为 RPC 配置浏览器 CORS 或进程内限流时，可以继续使用 `backend.New(auth)`。

## 挂载

`Mount` 在一个前缀下提供处理器，并在处理器看到请求前去掉该前缀，所以挂载在 `/accounts/` 的账号服务会在 `GET /accounts/v1/me` 响应它自己的 `GET /v1/me`。每个服务保留自己的认证、CORS、校验和错误响应。没有结尾斜杠的前缀会补上一个。对于 `/`、不是规范路径的前缀、位于 `/v1/rpc/` 之下的前缀、含有字母、数字、`-`、`_`、`.` 和 `/` 以外字符的前缀、nil 处理器，以及重复挂载的前缀，`Mount` 返回错误。

## RPC

`RPC` 提供 `POST /v1/rpc/{name}`。名称由字母、数字、`-`、`_` 和 `.` 组成，每个名称只能注册一次。每次调用都会运行传给 `New` 或 `NewWithOptions` 的认证函数，它返回的 `Caller` 与原始 JSON 请求体一起传给处理函数；没有认证函数时，所有 RPC 都返回 401。`AddBeforeHook` 按注册顺序在认证后运行，可以改写 JSON 请求体（返回 nil 表示保持不变；替换内容不是有效 JSON 时返回 500），或返回对客户端可见的 `StatusError`。`AddAfterHook` 按注册顺序在 RPC 成功后运行，可以看到经过认证的调用者、最终请求体和结果，但不能改写响应。

| 情况 | 状态码 |
| --- | --- |
| 处理函数返回结果 | 200，结果编码为 JSON |
| 认证失败 | 401 |
| 请求体缺失、不是单个 JSON 值，或超过 1 MiB | 400 |
| 客户端超出已配置的速率限制 | 429，附带 `Retry-After` 与 `{"error":"rate_limited"}` |
| 处理函数返回 4xx 或 5xx 的 `backend.StatusError` | 该状态码，附带错误消息 |
| 处理函数返回其他错误，或返回无法编码的结果 | 500，附带通用消息 |

对客户端需要看到的错误（例如“已领取”），返回 `backend.StatusError{Code: http.StatusConflict, Err: err}`，其消息会发送给客户端。其他错误只留在服务端，因此数据库错误的文本不会泄露给玩家。

## CORS

`Options.AllowedOrigins` 把与 `accounts`、`cloudsave` 和 `leaderboard/selfhost` 相同的严格来源白名单应用到 `/v1/rpc/` 下的所有 RPC 路由：

- 每个条目都必须是 `http` 或 `https` 来源，包含主机名，且不能包含路径、查询参数、片段、用户信息、通配符（`*`）或重复项。条目无效时 `NewWithOptions` 返回错误。
- 来自白名单来源的跨源预检请求（带有 `Origin` 和 `Access-Control-Request-Method` 的 `OPTIONS`）返回 `204 No Content`，附带 `Access-Control-Allow-Origin`、`Access-Control-Allow-Methods: POST`、`Access-Control-Allow-Headers: Authorization, Content-Type`、`Access-Control-Max-Age: 600`、`Cache-Control: no-store` 和 `Vary`。不在白名单内的来源（包括 `AllowedOrigins` 为空时）返回 `403 Forbidden`，且不发送 `Access-Control-Allow-Origin`。
- 来自白名单来源的实际 RPC 请求在成功和错误响应上都会附带 `Access-Control-Allow-Origin` 和 `Vary: Origin`，以便浏览器读取响应。不带 `Origin` 的原生客户端不会收到 CORS 头。
- 挂载的服务继续使用各自的 CORS 策略（例如 `cloudsave` 的 `PUT`、`DELETE`、`If-Match` 和 `ETag` 头），不会产生重复响应头。当后端限流在进入挂载处理器前返回 `429` 时，后端仍会为白名单来源附加 `Vary: Origin`、`Access-Control-Allow-Origin` 和 `Access-Control-Expose-Headers: Retry-After`。

## 速率限制

`NewWithOptions` 提供可选的进程内按客户端地址限流，不启动后台协程且内存有上界：

- `Options.RateLimit` 对所有非预检请求（包括挂载服务与 RPC）按滚动窗口限流（每个 `Window` 内最多 `Limit` 次请求）。CORS 预检 `OPTIONS` 请求不消耗配额。
- `Options.GuestCreateRateLimit` 对游客账号创建路由（默认匹配任意挂载前缀下的 `POST .../v1/guest`，或由 `Options.GuestCreatePaths` 指定的精确 POST 路径）执行独立、更严格的限流。游客创建配额耗尽不会影响同一客户端地址的普通 RPC 或其他路由。
- 超出限制时，后端返回 `429 Too Many Requests`，附带 `Cache-Control: no-store`、整数 `Retry-After` 头（`>= 1` 秒）以及 `{"error":"rate_limited"}`。
- 默认情况下，客户端地址严格取自 `r.RemoteAddr`（去除端口，并将 IPv4-mapped IPv6 规范化为 IPv4），忽略 `X-Forwarded-For` 以防客户端伪造地址。部署在反向代理后时，可在 `Options.TrustedProxies` 中配置受信任代理的 IP 或 CIDR，仅对来自受信任代理的请求按从右到左的顺序解析 `X-Forwarded-For`。
- `Options.MaxRateLimitBuckets` 限制每个限流器在内存中保留的不同客户端地址数量（默认 `DefaultMaxRateLimitBuckets`，即 10,000），满载时优先清理已过期桶，再淘汰最接近恢复的桶，避免随机地址洪泛导致内存无限增长或冲掉活跃限流记录。`Options.Now` 可注入时钟用于确定性测试。

## 限制

在开始提供服务前注册挂载、hook 和 RPC：注册不能与 `ServeHTTP` 并发进行。Hook 只作用于游戏 RPC，挂载的服务仍保留自己的请求生命周期。速率限制仅在单进程内生效；在负载均衡器后运行多个副本时，也应在边缘代理处配置共享限流。该 mux 本身不创建协程，也不持有服务存储。
