# Agent Note: Shared Fetch Transport in pkg/online/httpfetch

Status: implemented

## Problem

`pkg/online/leaderboard/selfhost/client` had the only HTTP transport in the module that keeps `net/http`, `net` and `crypto/tls` out of `js/wasm` builds: `net/http` natively and `window.fetch` through `syscall/js` on the web (#2930). It was private, its `Response` carried only `Retry-After`, its request headers were single-valued and it had no credentials mode, so a game calling its own JSON routes either linked `net/http` (about 1.29 MB of a 31.7 MB wasm, #2914) or copied the file (#4367).

## Decision

`pkg/online/httpfetch` is the public transport: `Request` (multi-valued `Header map[string][]string`, `Credentials`), `Response` (`StatusCode`, a read-only case-insensitive `ResponseHeader`, `Body`), `Transport`, `TransportFunc`, `DefaultTransport`, the native-only `HTTPTransport(*http.Client)`, `DefaultMaxResponseBytes`, `ErrResponseTooLarge` and `ErrRedirect`. The fetch implementation moved from the leaderboard client unchanged in its rules: `redirect: "manual"`, `cache: "no-store"`, an `AbortController` tied to ctx, the `Content-Length` check and the streamed body cap.

The leaderboard client keeps its own `Request`, `Response`, `Transport` and `TransportFunc`, and its `DefaultTransport` and `HTTPTransport` adapt an `httpfetch.Transport` (single-valued headers in, the first `Retry-After` value out, as `net/http`'s `Header.Get` gave it before; `Get` would join repeated values into a string that parses as neither seconds nor a date). `client.ErrResponseTooLarge` is `httpfetch.ErrResponseTooLarge`, and `client.DefaultMaxResponseBytes` is `httpfetch.DefaultMaxResponseBytes`, so errors from either layer match one sentinel.

### Transport contract

- Redirects are never followed. Native returns the 3xx response with its headers (the leaderboard client turns it into an `APIError`, which its redirect test pins); js/wasm sees only an opaque redirect and returns an error wrapping `ErrRedirect`.
- The zero `Credentials` is `same-origin`, the Fetch default, so the leaderboard client's browser requests are unchanged. An unknown mode fails `Do` on every target before anything is sent, so a typo found natively does not ship to the web.
- `ResponseHeader.Get` joins a name's values with ", " on both targets, as `Headers.get` does, because the browser combines repeated headers before Go sees them. `Values` keeps them apart where the target can.
- `NewResponseHeader` merges names that differ only in case in byte order of the source names, so a custom transport's header reads the same on every run rather than in map iteration order.
- Request header values for one name are sent joined with ", " on js/wasm and as separate lines natively; both are equivalent HTTP.
- On js/wasm the response headers are copied through `Headers.entries()`. A fetch shim whose `Headers` has `get()` but not `entries()` gets only `Content-Length`, `Content-Type` and `Retry-After`, read through `get()` as the leaderboard transport read its two (#4547): without them the shim loses the leaderboard client's `RetryAfter` and the declared-size check. Asking `get()` for every name a caller might want is impossible, since nothing enumerates them, so a caller that needs another header on such a shim adds its name to `getHeaderNames`. `TestFetchReadsHeadersThroughGetWithoutEntries` and `TestFetchChecksContentLengthThroughGetWithoutEntries` pin it with a `get`-only stub.

### Dependency rule

- `httpfetch` imports only the standard library, and on js/wasm never `net/http`, `net` or `crypto/tls` (`net/textproto` imports `net`, which is why header names are lowercased by hand). `TestJSWasmDoesNotImportNetHTTP` in `httpfetch` and in the leaderboard client run `GOOS=js GOARCH=wasm go list -deps` and fail on any of the three.
- `internal/repocheck`'s headless list holds `./pkg/online/httpfetch`, so it never links NSGo.

## Alternatives considered

- **Type aliases in the leaderboard client (`type Response = httpfetch.Response`)**: one set of types and no adapter. Rejected because the client's `Response.RetryAfter` and single-valued `Request.Header` are part of its API and its tests build them, and the issue requires those tests to pass unchanged; an alias would force a `RetryAfter` field into the general package or break the client.
- **Omit as the default credentials mode**: safer for bearer-token APIs. Rejected because it would silently change the leaderboard client's browser requests, and the Fetch default is what a reader of `fetch` documentation expects; callers set `CredentialsOmit` explicitly.
- **Returning an error for a native redirect too**: the same behavior on both targets. Rejected because native callers can read the `Location` and status, and the leaderboard client's tests pin a 302 `APIError`.

## Consequences

- **Benefits**: a web game can call its own server without the Go HTTP and TLS stack, through the same tested transport as the leaderboard client. The fetch path has js/wasm tests against Node's `fetch`, `Response` and `AbortController` (`transport_js_test.go`), which CI's Test (Linux) job runs under `go_js_wasm_exec`.
- **Costs**: the leaderboard client's errors on js/wasm now say `httpfetch:` instead of `leaderboard client:`, and `client.ErrResponseTooLarge`'s text changed with the shared sentinel. The adapter copies the request headers into a map of slices on every call.
