---
title: backend
description: Serve accounts, saves, leaderboards and your own calls from one handler.
group: Multiplayer & Online
order: 134
---

`github.com/nsgo-dev/nsgo-game/pkg/online/backend` composes the online services' HTTP handlers and compiled game RPC routes into one embeddable `http.Handler`, so one server process can host [accounts](accounts.md), [cloudsave](cloudsave.md), [leaderboard/selfhost](leaderboard-selfhost.md) and the game's own server-side calls.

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

Use `backend.New(auth)` when you do not need browser CORS on RPCs or in-process rate limiting.

## Mounts

`Mount` serves a handler below a prefix and removes the prefix before the handler sees the request, so the accounts service mounted at `/accounts/` answers `GET /v1/me` at `GET /accounts/v1/me`. Each service keeps its own authentication, CORS, validation and error responses. A prefix without a trailing slash gets one. `Mount` returns an error for `/`, a prefix that is not a clean path, a prefix under `/v1/rpc/`, a prefix with characters other than letters, digits, `-`, `_`, `.` and `/`, a nil handler, and a prefix mounted twice.

## RPCs

`RPC` serves `POST /v1/rpc/{name}`. A name is letters, digits, `-`, `_` and `.`, and each name is registered once. Every call runs the authentication function given to `New` or `NewWithOptions`, which returns the `Caller` passed to the handler together with the raw JSON body; without an authentication function every RPC answers 401. `AddBeforeHook` callbacks run in registration order after authentication and may rewrite the JSON body (returning nil keeps it; a replacement that is not valid JSON answers 500) or return a client-visible `StatusError`. `AddAfterHook` callbacks run in registration order after a successful RPC, observe the authenticated caller, final request body and result, and cannot change the response.

| Case | Status |
| --- | --- |
| The handler returns a result | 200, the result encoded as JSON |
| Authentication fails | 401 |
| The body is missing, not one JSON value, or larger than 1 MiB | 400 |
| The client exceeds a configured rate limit | 429, with `Retry-After` and `{"error":"rate_limited"}` |
| The handler returns a `backend.StatusError` with a 4xx or 5xx code | That code, with the error's message |
| The handler returns any other error, or a result that cannot be encoded | 500, with a generic message |

Return `backend.StatusError{Code: http.StatusConflict, Err: err}` for errors the client should see, such as "already claimed"; its message is sent to the client. Any other error stays on the server, so a database error never leaks its text to players.

## CORS

`Options.AllowedOrigins` applies the same strict origin allowlist used by `accounts`, `cloudsave` and `leaderboard/selfhost` to every RPC route under `/v1/rpc/`:

- Each entry must be an `http` or `https` origin with a host and no path, query, fragment, userinfo, wildcard (`*`) or duplicate. `NewWithOptions` returns an error for invalid entries.
- Cross-origin preflight requests (`OPTIONS` with `Origin` and `Access-Control-Request-Method`) from listed origins receive `204 No Content` with `Access-Control-Allow-Origin`, `Access-Control-Allow-Methods: POST`, `Access-Control-Allow-Headers: Authorization, Content-Type`, `Access-Control-Max-Age: 600`, `Cache-Control: no-store` and `Vary`. Unlisted origins (including when `AllowedOrigins` is empty) receive `403 Forbidden` with no `Access-Control-Allow-Origin` header.
- Actual RPC requests from listed origins receive `Access-Control-Allow-Origin` and `Vary: Origin` on both successful and error responses so browsers can read the response. Native clients without `Origin` receive no CORS headers.
- Mounted services continue to serve their own CORS policies (such as `cloudsave`'s `PUT`, `DELETE`, `If-Match` and `ETag` headers) without duplicate headers. When a backend rate limit rejects a cross-origin request with `429` before the mounted handler runs, the backend still attaches `Vary: Origin`, `Access-Control-Allow-Origin` and `Access-Control-Expose-Headers: Retry-After` for listed origins.

## Rate limiting

`NewWithOptions` supports optional, in-memory per-client-address rate limiting with zero background goroutines and bounded memory:

- `Options.RateLimit` enforces a rolling limit (`Limit` requests per `Window`) across all non-preflight routes (both mounted services and RPCs). CORS preflight `OPTIONS` requests do not consume quota.
- `Options.GuestCreateRateLimit` enforces an independent, tighter limit on guest account creation (`POST .../v1/guest` on any mounted accounts service by default, or exact POST paths listed in `Options.GuestCreatePaths`). Exhausting guest creation does not starve normal RPCs or other routes from the same client address.
- When a limit is exceeded, the backend answers `429 Too Many Requests` with `Cache-Control: no-store`, an integer `Retry-After` header (`>= 1` second) and `{"error":"rate_limited"}`.
- By default, client addresses come strictly from `r.RemoteAddr` (port stripped, IPv4-mapped IPv6 unmapped); `X-Forwarded-For` is ignored so clients cannot spoof their address. When running behind a reverse proxy, list the proxy's IP or CIDR ranges in `Options.TrustedProxies` so `X-Forwarded-For` is walked right-to-left only for requests arriving from trusted proxies.
- `Options.MaxRateLimitBuckets` caps the number of distinct client addresses kept in memory per limiter (default `DefaultMaxRateLimitBuckets`, 10,000), pruning expired buckets first and evicting the bucket closest to refilling when full so random-address floods cannot grow memory without bound or wipe active throttles. `Options.Now` overrides the clock for deterministic tests.

## Limits

Register mounts, hooks and RPCs before serving: registration is not safe to run concurrently with `ServeHTTP`. Hooks are process-local and apply to game RPCs, while mounted services retain their own request lifecycle. Rate limits are process-local; when running multiple replicas behind a load balancer, enforce shared limits at the edge proxy as well. The mux has no goroutines or service stores of its own.
