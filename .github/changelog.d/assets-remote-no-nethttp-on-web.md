### Changed

- `pkg/assets/remote`: on `js/wasm` the package no longer imports `net/http`, `net` or `crypto/tls`: the default `Options.Fetch`, DLC pack downloads and catalog fetches go through the browser's `fetch` (streamed, with Range resume), so a web build that loads remote assets or DLC no longer ships Go's HTTP and TLS stack, and `DLCOptions.HTTPClient` exists only on native targets (#4637).
