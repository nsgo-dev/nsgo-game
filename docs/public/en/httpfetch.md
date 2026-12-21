---
title: httpfetch
description: Call your server's HTTP API without shipping net/http in web builds.
group: Multiplayer & Online
order: 132.5
---

`game/online/httpfetch` sends HTTP requests to a game's own server. On native targets it uses `net/http`; on the web (`js/wasm`) it uses the browser's `fetch` and never imports `net/http`, `net` or `crypto/tls`, which the browser already provides and which would otherwise add over a megabyte to the first download. [leaderboard/selfhost](leaderboard-selfhost.md#game-client)'s client sends through it.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/online/httpfetch"
```

```go
resp, err := httpfetch.DefaultTransport().Do(ctx, httpfetch.Request{
	Method: "POST",
	URL:    "https://api.example.com/v1/runs",
	Header: map[string][]string{
		"Authorization": {"Bearer " + token},
		"Content-Type":  {"application/json"},
	},
	Body: body,
}, 64<<10)
if err != nil {
	return err
}
retryAfter := resp.Header.Get("retry-after") // case-insensitive
_ = retryAfter
```

`Do` reads the whole body into `resp.Body`, up to its last argument (4 MiB when it is 0): a larger body, or a larger declared `Content-Length`, fails with `ErrResponseTooLarge`. Cancelling `ctx` aborts the request.

## Rules it keeps

- **Redirects are never followed**, so a bearer token never reaches another host. Native targets return the 3xx response with its headers; on the web the browser hides the redirect and `Do` fails with `ErrRedirect`.
- **Credentials**: `Request.Credentials` is the `fetch` credentials mode. The zero value is `CredentialsSameOrigin`, the browser default, which sends cookies only to the page's own origin; `CredentialsOmit` never sends them and `CredentialsInclude` sends them to another origin that allows it. Native targets ignore it.
- **Headers on the web**: a cross-origin response shows only the CORS-safelisted headers and those the server lists in `Access-Control-Expose-Headers`, and the server must allow the page's origin.
- **No `fetch`**: where the host has none, such as a mini program, pass a `TransportFunc` over the host's request API. Tests use one as a fake server.
