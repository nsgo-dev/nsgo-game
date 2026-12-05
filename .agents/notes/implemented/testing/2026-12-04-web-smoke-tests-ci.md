# Agent Note: CI web smoke test of the examples in Chromium

Status: implemented

## Problem

After #1306, `.github/workflows/examples.yml` played Cave Run and Star Catcher (`examples/tutorial/ch09-ship`) on an iOS simulator and an Android emulator ([CI mobile smoke tests](2026-12-02-mobile-smoke-tests-ci.md)), but on the web it only built them (`caverun-release`, `tutorial-web`). A bundle that builds can still panic in the wasm module, throw in the bridge, miss an asset or never draw, and nothing opened one in a browser except Starburst's startup budget ([web startup budget](2026-12-01-web-startup-budget.md)).

## Decision

- **A `web-smoke` job in `examples.yml`** on `ubuntu-24.04` builds Cave Run with `go run ./cmd/game release -target web` (as `caverun-release` does) and ch09-ship with `GOFLAGS=-tags=release go tool nsgo build -target web` (as `tutorial-web` does), installs Playwright's own Chromium (`playwright@1.65.1`, as `starburst-web-startup-budget` does), runs `tools/startupcheck/smoke-web.mjs` on each bundle, and uploads the frames as `web-smoke-screenshots`.
- **What the script asserts**: it waits for the start button, clicks it, waits for the view only play shows (`hud-top` in Cave Run, `hud` in Star Catcher), captures the game view (`game-view`), holds ArrowRight for one second, captures it again, and fails when either frame has fewer than 2% of its sampled pixels away from the dominant colour, when fewer than 0.1% of the pixels changed between the two, when the play view is gone, or when the page reported an uncaught error, a console error, or a `panic:` / `fatal error:` line (Go's `wasm_exec.js` writes stderr through `console.log`). The thresholds and sampling are those of the examples' `smoke_test.go`, ported to JavaScript and run inside the page, which decodes the PNG captures with `createImageBitmap`, so the script needs no image library.
- **Shared helpers**: `tools/startupcheck/browser.mjs` holds loading Playwright under `bunx`, launching Chromium (honouring `CHROMIUM_EXECUTABLE_PATH`) and serving a bundle through `go run ./tools/startupcheck -serve`; `measure-web.mjs` and `smoke-web.mjs` both use it.
- **Scope**: `internal/ciscope` writes `web_smoke`, true wherever `mobile_smoke` is and also for `tools/startupcheck/`, the code the job runs. The job uses a job-level `if:` on it, and `Examples Required CI` requires `success` when `web_smoke=true` and accepts `skipped` only when it is false, as for the mobile smoke jobs.

The workflow layout above is superseded in part by [CI one job per system](../process/2026-12-06-ci-one-job-per-system.md): pull requests and pushes run `.github/workflows/ci.yml`, one job per system, and the heavy checks run in `.github/workflows/nightly.yml`; what this note decides about the Chromium smoke run still holds there.

## Alternatives considered

- **`go tool nsgo test -target web -run Smoke` with the existing `TestMobileSmoke`**: one test for every target, and it reads the player's position rather than only pixels. Rejected for this job because it runs a test build, not the bundle `game release` ships, and does not watch the page for console errors; the issue asked for the shipped bundle in Playwright's Chromium.
- **Gate the job on `mobile_smoke`**: no new output. Rejected because the name would then mean two things, and a change to `smoke-web.mjs` or the bundle server would not run the job that tests it.
- **Decode the PNGs in Node with `pngjs`**: simpler code outside the page. Rejected because it adds a dependency to a script run through `bunx --package=playwright` only, while the page can already decode PNGs.
- **Read the game canvas with `getImageData`**: no screenshot. Rejected because a WebGL canvas without `preserveDrawingBuffer` reads back blank, and the native views over the canvas would be missed.

## Consequences

- **Benefits**: the web now gets the check the phone targets get, on the bundle that ships, and a regression fails with before, after and failure captures attached.
- **Costs**: Chromium renders without a GPU on the runner, so GPU-specific bugs can still pass; the frame difference proves the game is running but, unlike the mobile tests, not that the key moved the player, since the page does not expose the game's state.
