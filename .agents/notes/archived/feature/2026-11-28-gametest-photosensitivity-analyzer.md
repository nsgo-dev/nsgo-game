# Agent Note: gametest photosensitivity analyzer

Status: implemented
Archived: 2026-12-21

## Problem

Flash limiting protects runtime effects, but test suites had no deterministic way to detect a synthetic strobe or a high-contrast stripe pattern in rendered frames before release.

## Decision

`gametest.NewPhotosensitivity` (streaming) and `gametest.AnalyzePhotosensitivity` (slice) check rendered frames against WCAG 2.3.1 / XAG 118 thresholds across screen area:

- **Spatial 20% screen-area grid**: frames are sampled onto a grid capped at 64×64 cells (exact 1:1 pixels for images up to 64×64) using a precomputed sRGB-to-linear LUT. Each cell tracks its own opposing transition pairs in the rolling one-second window, and a failure fires when at least 20% of cells exceed three flashes in one second. This catches partial-screen flashes (25%+) and out-of-phase split-screen strobes while ignoring small (<20%) HUD indicators that whole-frame averaging mishandled.
- **General luminance flashes (`flash`)**: opposing changes of at least `0.1` in relative luminance where the darker extreme is below `0.8`; monotonic fades count as one change.
- **Saturated-red flashes (`red_flash`)**: opposing transitions involving saturated red (`R/(R+G+B) >= 0.8`) with a red-excess delta `|max(0, R-G-B)_1 - max(0, R-G-B)_2| >= 20/320`, catching iso-luminant red strobes that luminance-only checks miss.
- **Horizontal and vertical stripe patterns (`pattern`)**: native-resolution scan checking both horizontally and vertically adjacent pixels for `|ΔL| >= 0.5` across at least 20% of the frame.
- **Test and CLI integration**: `Photosensitivity` streams frames via `Add`, `AddDrawing`, and `AssertGoldenAt` without retaining full RGBA history in memory, and exposes `Assert` / `AssertPhotosensitivity`. `game check flashes <recording>` analyzes PNG frame directories, single PNG images, and `.replay.yaml` input recordings (either rendered headlessly via `-scene` + `sceneformat.Build` or delegated to `go tool nsgo test -run <regexp>` with `gametest.EnvFlashRecording` and `gametest.EnvFlashFPS`, failing loudly if zero tests pass). See [Photosensitivity flash limiter](2026-11-28-photosensitivity-flash-limiter.md) for the runtime side.

## Alternatives considered

- **Averaging luminance across the whole frame** (the earlier slice). Simpler, but missed out-of-phase split-screen strobes and 25%-area moderate flashes while falsely flagging 10%-area blinking HUD elements. Replaced by the 64×64 per-cell tracker.
- **Checking only runtime `postfx.Flash` calls**. Misses flashes baked into sprites, particles, video, or custom drawing.
- **Requiring a custom binary format for recorded frames**. Violates the repository's plain-text/standard-media rule; supporting PNG frame directories alongside `.replay.yaml` (via `-scene` or project tests) reuses existing formats directly.

## Consequences

- Benefit: games can assert photosensitivity directly inside existing golden or replay tests (`Photosensitivity.AddDrawing`, `AssertGoldenAt`, `Assert`) and in CI via `game check flashes <recording>`, catching general flashes, iso-luminant red strobes, partial-screen strobes (≥ 20%), and horizontal or vertical stripe patterns with exact failure kinds and frame ranges.
- Cost: per-cell tracking allocates a small grid (up to 4096 cells) per analyzer, and checking a `.replay.yaml` that relies on Go game logic rather than a pure `.scene.yaml` requires a project test matching `-run` (default `Flashes`) that reads `gametest.EnvFlashRecording`.
