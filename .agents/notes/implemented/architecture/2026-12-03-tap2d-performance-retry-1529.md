# Agent Note: Tap2D performance and retry contract

Status: implemented

## Problem

The Tap2D template already had deterministic gameplay and a retry test, but no benchmark or explicit one-fixed-frame assertion. A future asset or startup change could make a retry reload the gameplay group or leave the next tap unplayable without a test showing the regression.

## Decision

Keep the benchmark at the template's fixed-step `run` layer. It resets a game-over run in memory (reusing the obstacles slice) and steps at 60 Hz, so it measures gameplay without renderer or wall-clock noise. Keep the headless regression test that advances exactly one fixed frame after a game-over retry and verifies the next tap scores, alongside full playthrough tests for touch, mouse and Space. Enforce release WebAssembly size and slow-4G web time-to-first-frame/first-playable budgets for `template/tap2d/template` in `.github/workflows/nightly.yml` through `benchmarks/tap2d-web-budget.json`, `benchmarks/tap2d-startup-budget.json`, `game size`, and `tools/startupcheck/measure-web.mjs` (which dispatches per-target probes by `budget.target` and verifies interactive tap scoring after recording timings). Document the commands and budgets in both language guides, `package-size-budgets.md`, and the template README.

## Alternatives considered

- Measuring first-frame wall time in a unit test would depend on browser download, device scheduling and CI load. Running headless Chromium under slow-4G throttling in `tools/startupcheck` via the nightly workflow isolates those measurements from PR unit-test noise.
- Reloading the asset manager during retry would make the test pass while violating the instant-retry contract. The regression test uses the running app and requires the next fixed frame to be playable.
- Duplicating `measure-web.mjs` into a separate Tap2D script was rejected in favor of a target-keyed probe table inside `tools/startupcheck/measure-web.mjs`, sharing the HTTP bundle server, Brotli negotiation, CDP throttling and resource-timing collection with `examples/starburst`.

## Consequences

The template exposes a repeatable fixed-step benchmark, guards the one-frame retry path across touch, mouse and Space, and holds its release WebAssembly download size (5% headroom over baseline) and slow-4G first-frame/first-playable startup times (~25% headroom over baseline) to automated nightly CI budgets. Adding Tap2D jobs to `nightly.yml` adds two Ubuntu runner jobs per night while keeping pull-request checks fast.

See also [Tap2D one-touch endless template](2026-11-29-tap2d-template-1529.md).
