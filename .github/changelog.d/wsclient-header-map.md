### Changed

- `online/wsclient`: `Options.Header` is a plain `map[string][]string` instead of `http.Header`, so a browser build no longer links `net/http` and `crypto/tls` and a Dial-only wasm binary is about 2 MB smaller; `http.Header` values stay assignable, but code that called `http.Header` methods on the field converts it with `http.Header(opts.Header)` (#4368).
