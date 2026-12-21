### Added

- `game/online/httpfetch`: a public HTTP client transport for a game's own server, `net/http` on native targets and the browser's `fetch` on `js/wasm` without linking `net/http`, `net` or `crypto/tls`, with multi-valued request headers, case-insensitive response headers, a fetch credentials mode, a response size limit, context cancellation and no redirect following (#4367).

### Changed

- `game/online/leaderboard/selfhost/client`: `DefaultTransport` and `HTTPTransport` send through `game/online/httpfetch`, and `ErrResponseTooLarge` is `httpfetch.ErrResponseTooLarge` (#4367).
