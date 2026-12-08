# Agent Note: Windowless shader capability probe and Windows CI test stability

Status: implemented

## Problem

Four pre-existing failures kept `Test (Linux)` and `Test (Windows)` red on `main`:

1. `pkg/postfx/over_test.go` ran GPU pixel comparisons through `nsgotest.Render(outDraw, ...)` whenever `nsgotest.Render` returned `err == nil`. On macOS `nsgotest.Render` calls `apple.EnableCanvasShaders()` (`nsgo-dev/nsgo#3376`), whereas on Linux and Windows `nsgotest.Render` leaves `shadeCanvas == nil` and draws `DrawShader` ops as transparent black (`nsgo-dev/nsgo#3447`), failing all eleven subtests of `TestOverSpriteBatchCanvasMatchesReferenceAndPreservesTouches` and `TestOverScreenMountsKageAuxTexturesAndUniformsFunc` on both Linux and Windows.
2. `template/visualnovel/template`'s `TestGalleryCover` failed with 41,544 mismatched lantern-glow pixels after commit `e728b979dd` added two `app.Advance(frame)` steps to dismiss the first-launch accessibility prompt in `startNovel` without regenerating `gallery-1280x720.png` (and its synced copy in `internal/gamecli/_templates/projects/visualnovel/store/media/gallery-1280x720.png`).
3. Three `pkg/editor` UI tests raced background goroutines on slower Windows scheduling:
   - `TestOpeningAProjectCancelsAFetch` (`pkg/editor/library_test.go`) cancelled the pack fetch before verifying the `/packs/` HTTP request had entered the `httptest.Server` handler, so `r.Context().Done()` never fired on `cancelled`.
   - `TestProfilerConnectsToFixtureGameOverMCPChartsFramesAndZones` (`pkg/editor/profiler_test.go`) called `app.Settle()` once immediately after pressing `id:profiler-reset`, even though `ResetFromUI()` runs off the UI goroutine for remote HTTP MCP clients.
   - `TestProfilerCPUAndHeapSamplingTableSortAndActions` (`pkg/editor/profiler_test.go`) called `app.Settle()` once immediately after pressing `id:profiler-heap-snapshot`, even though `CaptureHeapProfileFromUI()` runs off the UI goroutine for non-local clients.
4. `Test (Windows)` in `.github/workflows/ci.yml` passed `-timeout=40m` per package while `internal/gamecli` (which sequentially builds and tests all 27 templates in `TestNewProjectBuildsAndPassesItsTests` plus plugin acceptance tests) runs in 38–42 minutes on `windows-2025`, intermittently panicking on timeout inside `TestPluginAcceptanceEndToEndAllContributionsAndTargets`.

## Decision

- **Probe `nsgotest.Render` canvas shader execution once per process in `pkg/postfx/over_test.go`.** `supportsWindowlessCanvasShaders(t)` compiles a minimal solid-red Kage shader, draws it with `DrawShader` via `nsgotest.Render`, and checks that the output pixel is red and opaque. The GPU pixel-comparison blocks in `TestOverSpriteBatchCanvasMatchesReferenceAndPreservesTouches` and `TestOverScreenMountsKageAuxTexturesAndUniformsFunc` require `hasGPU && supportsWindowlessCanvasShaders(t)`. On macOS (`runtime.GOOS == "darwin"`), a negative probe fails the test so macOS regressions cannot silently skip GPU parity. Once [nsgo-dev/nsgo#3447](https://github.com/nsgo-dev/nsgo/issues/3447) lands, Linux and Windows automatically begin running the GPU pixel comparisons without further edits; this updates the test parity expectation noted in [2026-12-08-postfx-over-native-kage.md](../feature/2026-12-08-postfx-over-native-kage.md).
- **Regenerate and sync the `visualnovel` gallery cover.** Re-capture `template/visualnovel/template/store/media/gallery-1280x720.png` with `UPDATE_GOLDEN=1` at the post-prompt clock phase and mirror it to `internal/gamecli/_templates/projects/visualnovel/store/media/gallery-1280x720.png` so `TestGalleryCover` and `TestTemplatesMatchTemplateModules` both pass.
- **Synchronize async UI tests explicitly.** `remoteLibrary` reports on an `inFlight` channel once a `/packs/` request reaches the handler, and `TestOpeningAProjectCancelsAFetch` waits for `inFlight` before calling `OpenProject(second)`. The two profiler UI tests wait via `app.WaitUntil` on the thread-safe `ed.ProfilerSnapshot()` before settling and asserting post-action UI state.
- **Raise the Windows per-package test timeout to `60m`.** In `.github/workflows/ci.yml`, `Test (Windows)` (introduced in [2026-12-06-ci-one-job-per-system.md](../process/2026-12-06-ci-one-job-per-system.md)) already has a 120-minute job timeout; increasing `-timeout=40m` to `-timeout=60m` gives `internal/gamecli` headroom without sharding or increasing CI job concurrency.

## Alternatives considered

- **Gate `pkg/postfx` GPU comparisons with `if runtime.GOOS == "darwin"` instead of probing**: simpler, but would keep Linux and Windows GPU pixel comparisons disabled even after `nsgo-dev/nsgo#3447` is fixed, and would not detect a working Linux/Windows backend automatically.
- **Run `TestNewProjectBuildsAndPassesItsTests` subtests with `t.Parallel()` instead of raising `-timeout`**: risks saturating CPU, disk I/O, and memory on 4-vCPU `windows-2025` runners because each subtest spawns nested `go build` and `go test` toolchains; raising `-timeout` to `60m` within the existing `120m` job limit is lower risk and keeps deterministic serial execution.
- **Reset `n.clock` inside `visualnovel`'s `TestGalleryCover` instead of updating `gallery-1280x720.png`**: would hide the real frame timing produced by the template's own `startNovel` flow rather than matching what the game actually renders at capture step 60.

## Consequences

- `pkg/postfx` still exercises full CPU `Chain.ReferenceWithTextures`, shader mounting metadata, uniform/texture bindings, and touch passthrough on every OS, enforces GPU pixel parity on macOS today, and will automatically enforce GPU parity on Linux and Windows once `nsgo-dev/nsgo#3447` is resolved (after which `supportsWindowlessCanvasShaders` can be removed).
- `TestGalleryCover` and `TestTemplatesMatchTemplateModules` stay in sync for `visualnovel`.
- The three `pkg/editor` tests no longer depend on goroutine scheduling winning a race against a single `app.Settle()` call.
- `internal/gamecli` on `Test (Windows)` has 20 minutes of additional per-package headroom under the unchanged 120-minute job limit.
