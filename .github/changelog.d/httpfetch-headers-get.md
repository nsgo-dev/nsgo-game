### Fixed

- `game/online/httpfetch`: on `js/wasm`, a fetch shim whose `Headers` has `get` but not `entries` still reports `Content-Length`, `Content-Type` and `Retry-After`, as the leaderboard client's transport did, so the declared-size check and the leaderboard client's `RetryAfter` keep working there (#4547).
