# startupcheck

`tools/startupcheck` measures web startup timings for a built NSGo game bundle in headless Chromium under throttled network conditions and evaluates the result against a JSON startup budget (such as `tools/benchmarks/startup-budget.json` for `examples/starburst` or `tools/benchmarks/tap2d-startup-budget.json` for `template/tap2d/template`).

## Usage

Run from the repository root:

```sh
# 1. Build Starburst (or template/tap2d/template) for the web
go run ./cmd/game release -target web -output examples/starburst/.startupcheck-web examples/starburst
web_dir=$(find examples/starburst/.startupcheck-web -maxdepth 1 -type d -name '*-web' -print -quit)

# 2. Measure first frame and first playable under the budget's network profile
bunx --bun --package=playwright@1.65.1 node tools/startupcheck/measure-web.mjs "$web_dir" tools/benchmarks/startup-budget.json \
  | go run ./tools/startupcheck -budget tools/benchmarks/startup-budget.json -markdown
```

For `template/tap2d/template`, build `template/tap2d/template` with `game release -target web` and pass `tools/benchmarks/tap2d-startup-budget.json` to both `measure-web.mjs` and `go run ./tools/startupcheck`.

Set `CHROMIUM_EXECUTABLE_PATH` when running locally against an existing Chrome or Chromium binary instead of Playwright's downloaded browser.

## Smoke run

`smoke-web.mjs` opens a built bundle of Cave Run (`caverun`) or Star Catcher's last chapter (`starcatcher`) in the same headless Chromium and bundle server, presses Start, holds the right arrow key for a second, and fails when the game view's frame before or after is blank, when the two frames do not differ (the thresholds of the examples' `smoke_test.go`), or on an uncaught page error, a console error or a Go panic. It saves the frames, and a full-page capture on failure, to the screenshot directory (default `web-smoke-screenshots`). The `web-smoke` job in `.github/workflows/nightly.yml` runs it each night.

```sh
bunx --bun --package=playwright@1.65.1 node tools/startupcheck/smoke-web.mjs <web-bundle-dir> caverun|starcatcher [screenshot-dir]
```

`browser.mjs` holds what both scripts share: loading Playwright, launching Chromium and serving the bundle.

## Flags (`go run ./tools/startupcheck`)

- `-serve <dir>`: serve a web bundle directory on `127.0.0.1:0` with `application/wasm` and `.br`/`.gz` content-encoding negotiation, printing `{"url":"..."}` on stdout.
- `-budget <path>`: startup budget JSON file (default `tools/benchmarks/startup-budget.json`).
- `-measured <path>`: measurement JSON file, or `-` to read from stdin (default `-`).
- `-markdown`: print a GitHub-flavored Markdown report for `$GITHUB_STEP_SUMMARY`.
- `-json`: print the structured report as JSON.

Exit codes: `0` when all limits pass, `1` when over budget or on invalid input/runtime error, `2` on invalid flags.
