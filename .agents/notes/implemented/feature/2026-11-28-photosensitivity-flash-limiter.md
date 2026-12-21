# Agent Note: Photosensitivity flash limiter

Status: implemented

## Problem

`postfx.Flash.Trigger` (`pkg/postfx/flash.go`) jumps the whole frame toward a color and fades it, and refused only under reduced motion. A game that flashed on every hit of a fast weapon strobed the whole screen as often as it was hit, a saturated-red flash was treated like any other color, and the player's Reduce Flashes setting (`a11y.Assist.ReduceFlashes`) reached a flash only if the game folded it into `FlashConfig.ReduceMotion`, which turns the flash off rather than softening it. More than three flashes in a second, or a saturated-red flash, fail WCAG 2.3.1 and XAG 118 (#1775).

## Decision

- **Rate limit, on by default**: `postfx.FlashLimiter` counts the flashes it allows in a rolling one-second window and refuses one that would make more than `MaxPerSecond` in any closed second. `MaxPerSecond` of 0 or less, or above `MaxFlashesPerSecond` (3), means 3: the limit may be lowered, never raised past the guideline. `NewFlash` gives a flash whose `FlashConfig.Limiter` is nil a limiter of its own, so every flash is limited without configuration; a game shares one limiter between the full-screen flashes of a screen to budget them together. A refused `Trigger` returns false and leaves a running flash alone, like the other refusals.
- **Peak reduction while fading**: `Flash` and `FlashLimiter` track the active fade window (`fadeStart`, `fadeEnd`). When `Trigger` runs while a previous flash on the same `Flash` or shared `FlashLimiter` is still fading, the clamped peak is scaled by `1 - 0.5*remaining` (up to 50% reduction immediately on top of a running flash, tapering smoothly to zero reduction when the fade completes) so overlapping hits do not stack sharp luminance spikes. Calling `Flash.Stop` clears the active fade window.
- **The scope's clock**: `Trigger` passes `cx.Now()` to `FlashLimiter`. That is the system clock in a running game and the manual clock in `nsgotest`, so `Advance` moves the window and the limiter's tests are deterministic. `Allow` takes the time instead of reading a clock of its own so that a caller with its own clock (a replay) can drive it, and it holds a mutex because the limiter is meant to be shared.
- **Saturated red**: `NewFlash` replaces a `Color` whose red is 80% or more of red, green and blue together (XAG 118's red flash test) with the gray of the same relative luminance, linearizing sRGB, weighting by Rec. 709 and encoding back, and keeps its alpha. Pure red becomes a mid gray, not the dark gray a weighted sum of the encoded components gives.
- **Reduce Flashes is separate from reduced motion across `postfx`, `sprite`, and `particles`**:
  - `postfx.FlashConfig.ReduceFlashes`, asked untracked at each `Trigger`, caps the peak at `ReducedFlashPeak` (0.2) and stretches the fade to at least `ReducedFlashFade` (100 ms), so the feedback stays as a soft tint. Reduced motion still stops the flash entirely. A nil `ReduceFlashes` reduces nothing until upstream `nsgo-dev/nsgo#2677` adds `core.Env.DimFlashingLights`.
  - `sprite.Effect.ReduceFlashes` and `sprite.Batch.ReduceFlashes` cap sprite flash strength at `sprite.ReducedFlashStrength` (0.2) and desaturate saturated-red sprite flashes on CPU `Apply`/`Batch.Draw`, URI fallback, and GPU `Effect.Uniforms`, with the effective flash parameters included in `Batch`'s effect cache key so toggling invalidates cached pixels. The callback lives on `Effect` and `Batch` (both already incomparable) rather than `sprite.Flash` because `pkg/sprite` is `Stable` and `sprite.Flash` must remain comparable under `apidiff`.
  - `particles.Emitter.ReduceFlashes` and `particles.Emitter3D.ReduceFlashes` rate-limit scheduled and manual bursts to `particles.MaxReducedBurstsPerSecond` (3) per rolling simulated second on the emitter's deterministic `elapsed` clock, cap particle opacity at `particles.ReducedFlashAlpha` (0.25), desaturate saturated reds, and propagate to child sub-emitters.

## Related notes

- Frame-sequence analysis and `game check flashes` are recorded in [shared photosensitivity analyzer in a11y/flash](../architecture/2026-12-21-a11y-flash-analyzer-4147.md).

## Alternatives considered

- **Adding `ReduceFlashes func() bool` directly to `sprite.Flash`**. Rejected because `pkg/sprite` is `Stable` and `sprite.Flash` currently contains only value fields (`Color`, `Strength`); adding a function field would change `sprite.Flash` from comparable to incomparable and break `apidiff` compatibility. Placing `ReduceFlashes` on `sprite.Effect` and `sprite.Batch` preserves comparability and lets games wire a whole batch at once.
- **A limiter only when one is configured**, leaving `FlashConfig.Limiter` nil unlimited. Its strongest argument is that no existing `Trigger` changes behavior. Rejected because the limit protects players from a game that never thought about it, which is exactly the game that would not configure one; a game that needs more than three flashes a second from one `Flash` is the case the guideline forbids.
- **One limiter per scope, found through the scope**, so every flash under a screen shares a budget without the game passing one. It matches the issue's wording, but `core.Scope` has no place to hang per-scope values from this package without a context lookup at each `NewFlash`, and which flashes belong to "one screen" is the game's call. An explicit shared `FlashLimiter` states it.
- **Reading `time.Now` in the limiter or particle emitters.** Simpler to call, but the window then ignores `nsgotest`'s manual clock and breaks particle replay determinism.
- **Folding Reduce Flashes into reduced motion**, as the accessibility guide used to recommend. Rejected because the needs differ (photosensitive versus vestibular) and turning flashes off removes gameplay feedback a soft tint keeps.

## Consequences

- Benefit: every `postfx.Flash` stays within three flashes a second, attenuates overlapping fades, and never flashes saturated red without configuration; `ReduceFlashes` now softens full-screen flashes, sprite flashes, and strobe-like 2D/3D particle emitters consistently.
- Cost: a game that triggered one flash more than three times a second sees `Trigger` return false for extra calls, overlapping triggers peak lower while the previous flash is still fading, and a red flash color draws gray; games must still wire `assist.ReduceFlashes` into `postfx.Flash`, `sprite.Batch`/`Effect`, and strobe particle emitters, and share one `FlashLimiter` per screen.
- Tests in `pkg/postfx/flash_limiter_test.go`, `pkg/postfx/screen_test.go`, `pkg/sprite/effect_test.go`, and `pkg/particles/reduce_flashes_test.go` cover the rolling window, peak attenuation while fading, `MaxPerSecond` cap, shared limiter, red desaturation, sprite flash reduction/cache invalidation, and 2D/3D particle burst limiting.
