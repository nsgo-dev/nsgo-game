# Agent Note: Particle Effect & Emitter Lifecycle

Status: implemented

## Problem

`EffectPlayer` previously had no completion state (`Playing()` stayed `true` forever after all emitter windows ended and particles died), `TotalCount()` ignored 3D emitters (`slots3D`), and neither `pkg/particles` nor `pkg/sceneformat`/`pkg/scenemodel` provided `OnFinished` callbacks/signals, immediate `StopAndClear`, finite effect looping, deterministic `prewarm`, per-effect pause/seek/speed-scale, 2D `autostart: false`, or auto-recycle (`onFinished`) actions.

## Decision

1. **Unified completion and live-state tracking in `pkg/particles`**:
   - `EffectPlayer.TotalCount()` sums both `slots` (2D) and `slots3D` (3D).
   - `Emitter.Active()` matches `Emitter3D.Active()` by reporting whether live particles, fading trails, or child sub-emitters remain; both expose `IsEmitting()`.
   - When every allowed emitter window has ended (or `Stop()` was called) and `!hasLiveState()`, `EffectPlayer.Update` transitions `playing = false`, `finished = true`, and invokes `OnFinished` once per `Play`.
   - `Stop()` ends emission and lets live particles drain; `StopAndClear()` immediately clears 2D, 3D, sub-emitters, and trails in the same frame and marks the play finished without firing `OnFinished`.

2. **Deterministic looping, prewarm, and time control**:
   - `Effect` gains optional YAML fields `loop`, `duration`, `delay`, `prewarm`, `speedScale`, and `onFinished`; standalone 2D `Config` and 3D `Emitter3DConfig` gain `prewarm`. All default to zero so existing files round-trip byte-for-byte.
   - Looping effects track `cycleElapsed` modulo `loopDuration` (explicit `duration` or longest emitter window). At each cycle wrap, `restartCycle()` resets PRNG, `emitAcc`, `elapsed`, and scheduled burst state while keeping existing live particles alive so overlapping lifetimes age smoothly and same-seed cycles replay identically.
   - `DefaultPrewarmStep` (`time.Second / 60`) drives both `prewarm` and `Seek`/`Simulate` when `step <= 0`, with `OnEvent` and `OnFinished` suppressed during the prewarm/seek window.
   - `SetPaused`, `SetSpeedScale`, `Seek`, and `Simulate` are exposed consistently on `EffectPlayer`, `Emitter`, and `Emitter3D`.

3. **Scene lifecycle wiring in `pkg/sceneformat` and `pkg/scenemodel`**:
   - `ParticlesRef` gains `Autostart *bool` (default `true` when omitted, preserving byte-for-byte round-trips on existing scenes) and `OnFinished` (`none`, `disable`, `hide`, `destroy`); `Particles3DRef` gains `OnFinished`.
   - Objects with `particles` expose built-in `particles.finished` (and unambiguous bare `finished`) signal and `particles.start`/`stop`/`restart` (and unambiguous bare `start`/`stop`/`restart`) handlers in `connections.go` / `rules.go` without requiring a separate component.
   - `BuiltScene.Update` skips finished effects and applies `onFinished` (`QueueFree` for `destroy`, `inactive = true` for `disable`, `Visible = false` for `hide`); `scenemodel.Built` adds `ClearEmitter`, `StopAndClearEmitter`, prewarm handling, and `OnFinished` cleanup.

## Alternatives considered

- **Separate `TotalCount3D()` method while leaving `TotalCount()` 2D-only**: Rejected because callers checking `TotalCount() == 0` for completion on mixed or 3D-only effects would continue to see false zeros. Summing both 2D and 3D slots makes `TotalCount()` match `Finished()`.
- **Requiring a dedicated `"particles"` component for signals/handlers**: Rejected because scene objects already attach particles via `ObjectDoc.Particles`; built-in namespace resolution in `connections.go` mirrors `scene.*` handlers and works without duplicating scene YAML.
- **Wiping live particles on loop wrap**: Rejected because particles with lifetimes exceeding the loop duration would pop out abruptly; resetting only emission/burst/RNG state preserves smooth overlap while replaying identically when lifetimes fit within the cycle.

## Consequences

- **Benefits**: One-shot effects self-complete and auto-recycle cleanly; looping effects, prewarmed ambient effects, hit-stop/slow-motion, and editor scrubbing share one deterministic runtime path across 2D and 3D.
- **Costs**: `NewEmitter` and `NewEmitter3D` run deterministic fixed-step simulation on construction when `Prewarm > 0`; callers positioning world-space emitters after construction (such as `sceneformat.Build` and `scenemodel`) use `ReloadConfig` or `Seek` after setting the transform.
- **Related notes**: Builds on [particle effect files](2026-11-28-particle-effect-files.md) and [scenemodel particles3d runtime](2026-12-05-scenemodel-particles3d-runtime.md).
