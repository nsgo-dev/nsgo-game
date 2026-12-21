# Agent Note: Web builds of pkg/assets/remote download through fetch

Status: implemented

## Problem

[Decouple pkg/assets from net/http and crypto/tls via pkg/assets/remote](2026-12-02-assets-remote-split-2914.md) kept `net/http` out of games that load only bundled assets, but a web game that imports `pkg/assets/remote` still linked `net/http`, `net`, `crypto/tls`, HTTP/2 and x509, even when it passed its own `Options.Fetch` (#4637). Two things held the stack in: `newRemoteLoader` references `defaultRemoteFetch` whenever `Fetch` may be nil, so the default is always reachable, and the package imports `net/http` anyway for DLC (`DLCOptions.HTTPClient *http.Client`, Range downloads, catalog fetches) and for `http.StatusTooManyRequests` and `http.ParseTime`. An import alone is enough: a wasm build keeps the `init` of every imported package, so a blank `net/http` import adds about 570 KB (brotli -q 8) to a program that only prints (Go 1.27.5, `-trimpath -ldflags='-s -w'`).

## Decision

On js/wasm, `pkg/assets/remote` does not import `net/http`, `net` or `crypto/tls`; every download in the package goes through one internal seam:

- `getFunc(ctx, url, offset) (*response, error)` in `get.go` sends a GET (with `Range: bytes=<offset>-` when offset is positive) and returns the status, the `Content-Length`, the `Content-Range` and `Retry-After` headers and a streaming body. A request that cannot be built comes back wrapped in `*requestError`, which DLC reports as `build request` without retrying, as it did before.
- `get_other.go` (`!js || !wasm`) builds it on `*http.Client` (`clientGet`, `defaultGet` on `http.DefaultClient`), so native behavior, error texts and retries are unchanged.
- `get_js.go` (`js && wasm`) builds it on the browser's `fetch` through `syscall/js` with what `net/http`'s js transport asked for: credentials `same-origin`, redirects followed, an `AbortController` aborted when ctx ends (also while a body read waits). Unlike `pkg/online/httpfetch` it streams the body through the `ReadableStream` reader instead of buffering it, because DLC packs reach a gigabyte and resume with Range; and it treats the length of a `Content-Encoding` response as unknown, since the stream yields decoded bytes.
- The default `Options.Fetch`, `DLCManager` pack downloads and `FetchCatalog` all use it. Status codes are local constants and `parseHTTPDate` replaces `http.ParseTime` (`TestParseHTTPDateMatchesNetHTTP` pins it).
- `DLCOptions` is declared twice, in `dlc_options_other.go` and `dlc_options_js.go`; only the native one has `HTTPClient *http.Client`. `TestDLCOptionsAgreeAcrossTargets` parses both and fails when any other field or field doc differs.

`TestJSWasmDoesNotImportNetHTTP` runs `GOOS=js GOARCH=wasm go list -deps` on the package. The fetch path has wasm tests against Node's `fetch` (`get_js_test.go`), which the CI step that runs `pkg/online/httpfetch` under `go_js_wasm_exec` also runs.

## Alternatives considered

- **Move only `defaultRemoteFetch` into a `!js` file and require `Options.Fetch` on the web**: the smallest change. Rejected because DLC keeps the `net/http` import, so its package `init` still ships (about 570 KB brotli), and a web game without its own `Fetch` would stop loading remote assets.
- **Reuse `pkg/online/httpfetch` for the web default**: one fetch implementation. Rejected because its `Transport` buffers the whole response, never follows redirects and sends `cache: no-store`; CDN assets may redirect and DLC needs a streamed, resumable body.
- **Keep one `DLCOptions` with `HTTPClient` typed through an unexported per-platform alias**: no duplicated declaration. Rejected because the reference and `go doc` would show `*httpClient`, a type readers cannot name, and a web caller setting it would get a confusing error; the native-only field mirrors `httpfetch.HTTPTransport`.
- **Split DLC into its own package**: no per-platform struct. Rejected as a much larger API break than dropping one field on one target.

## Consequences

- **Benefits**: a web game that loads remote assets or DLC no longer ships Go's HTTP and TLS stack, whether or not it sets `Fetch`. A program that only calls `remote.With` with its own `Fetch` shrinks from 8,210,703 to 6,736,268 bytes raw, or from 1,917,408 to 1,549,076 bytes brotli (-368,332), with the same build flags. Native builds compile and behave as before.
- **Costs**: on js/wasm `DLCOptions` has no `HTTPClient`, so web code that set it no longer compiles (allowed for the experimental package, recorded in the changelog). The package carries a third copy of the small `syscall/js` promise helpers that `pkg/online/httpfetch` and `pkg/online/netplay` also have. Status text on the web comes from the browser's `statusText`, which is empty over HTTP/2, so status errors there may read `unexpected HTTP status 404` without the reason phrase.
