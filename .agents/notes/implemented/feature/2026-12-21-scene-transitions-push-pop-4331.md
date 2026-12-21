# Agent Note: Built-in scene transitions and PushWithTransition/PopWithTransition

Status: implemented

## Problem

`pkg/scene` previously shipped only `Fade`, `Crossfade`, cardinal `Wipe`, and raw `CustomTransition`, and `Manager.Push` / `Manager.Pop` accepted no `*Transition`, so 2D and 2D/3D games could not run built-in room-scroll `Slide`/`Push`, circular `Iris`, radial `ClockWipe`, luma/noise `Dissolve`, or custom fragment-shader transitions, nor animate stacked pause/dialog overlays in and out through `Manager` (issue #4331). This extends [Switching between 2D and 3D scenes in scene.Manager](./2026-11-24-scene-switching-2d-and-3d.md).

## Decision

Add six built-in `*Transition` constructors in `pkg/scene/transition.go`, animated stack overlay methods in `pkg/scene/manager.go`, and full host parity in `pkg/scene/view_switch.go`, staying strictly within `pkg/scene`'s Stable dependency set (`nsgo/core`, `pkg/input`, `pkg/screen`, standard library):

### Built-in transitions (`pkg/scene/transition.go`)

- **`Slide(duration, dir)` and `Push(duration, dir)`**: Reuse existing `Direction` constants (`DirectionLeft`, `DirectionRight`, `DirectionUp`, `DirectionDown`) with the same travel convention as `Wipe` (`DirectionLeft` brings the incoming scene from the right edge moving left). Each translated pass clips to the intersection of the canvas rectangle and the translated scene box so out-of-viewport scene content never bleeds across seams.
- **`Iris(duration, center, out)`**: Interprets `center` as normalized canvas coordinates when both `center.X` and `center.Y` lie in `[0, 1]` and as canvas-space points otherwise, falling back to the canvas center on non-finite values. Maximum radius is `hypot(max(|cx|, |w-cx|), max(|cy|, |h-cy|)) + 1` so the farthest corner is always covered. Drawing the background side across the full canvas and clipping only the foreground side to a single circular arc (`out=true` reveals incoming inside an expanding circle; `out=false` shrinks outgoing inside a closing circle over incoming) eliminates anti-aliased clip seams.
- **`ClockWipe(duration, startAngle)`**: Normalizes finite `startAngle` modulo `2π` (defaulting to `0` if non-finite) to preserve `float32` precision at large angles, and sweeps a closed radial wedge clockwise by `2π*p` over the full-canvas outgoing scene with radius `hypot(w/2, h/2) + 2`, leaving zero radial seams.
- **`Dissolve(duration, maskImage, feather)`**: Guards typed-nil `image.Image` values and normalizes non-empty `maskImage` values once on construction into a 0-based opaque RGBA luminance texture (reading alpha for `*image.Alpha` and unpremultiplied Rec.709 luminance for general images), or binds a lazily cached deterministic 64x64 SplitMix64 noise texture when `maskImage` is nil or empty. A lazily compiled Kage shader blends `image0` (old) and `image1` (new) across `image2` (mask) using `smoothstep`-shaped feathering (`clamp((p*(1+f)-m)/f, 0, 1)`) so `p=0` is strictly old and `p=1` is strictly new even at `m=0`/`m=1`. Non-positive or NaN `feather` produces a hard threshold; builds tagged `nsgo_noshader` fall back cleanly to crossfade.
- **`ShaderTransition(duration, program, uniforms)`**: Captures outgoing and incoming scenes into `image0` and `image1`, invokes `uniforms(progress)` if non-nil, automatically populates `"Progress"` into a shallow copy when `program.HasUniform("Progress")` and the map does not already set it (never mutating caller maps), and draws via `Drawing.DrawShader`. A nil `program` falls back cleanly to crossfade. All transitions reject non-finite or non-positive canvas sizes via `validTransitionSize`.

### Reusable offscreen captures and zero leaks (`pkg/scene/manager.go`, `pkg/scene/transition.go`)

- Under `Manager`, each `activeTransition` that requires offscreens (`Dissolve`, `ShaderTransition`) creates a child `*core.Scope` owning two reusable `*core.OffscreenImage` instances (`oldOff`, `newOff`) recorded inside `core.Untracked` (so `OffscreenImage.rev` never creates a reactive loop with `Canvas.Draw`). Frames reuse the same two offscreen IDs with advancing versions across animation ticks and canvas resizes; completion, interruption, or Manager disposal calls `Release()` on both and disposes the transition scope, emitting `ItemReleaseOffscreen` with zero leaks. Direct standalone `Transition.Draw` calls outside a `Manager` reuse a fixed pair of offscreen IDs under the disjoint prefix `(1 << 62) | (1 << 61) | (1 << 60)` (disjoint from `pkg/lights2d`, `pkg/scene`'s `DrawLit`, and `pkg/sceneformat`).

### Stack overlay transitions and lifecycle invariants (`pkg/scene/manager.go`, `pkg/scene/view_switch.go`)

- **`PushWithTransition(next, tr)` and `PopWithTransition(tr)`**: `Push` delegates to `PushWithTransition(next, nil)`. `activeTransition.toExit` is always explicit (no fallback to exiting `old`), so `PushWithTransition` leaves underlying scenes alive and paused; `PopWithTransition` is a safe no-op on empty or single-scene stacks when no pop transition is running (`len(stack) <= 1 && (trans == nil || !trans.isPop)`, never snapping an unrelated active `Switch`/`Reload`), pops the top controller off `m.stack` immediately, keeps it alive to draw until completion/interruption, and then exits/disposes its scope before resuming the underlying scene (`toResume`).
- **`finishTransition`, `interruptTransitions`, `managedScene.paused`, and `Manager.opGen`**: `finishTransition` always calls both `bumpEntries()` and `bump()` so interrupting/double-tap transitions redraw `Manager.Draw` and `Manager.View` immediately. Interrupting operations (`Switch`, `Reload`, `PushWithTransition`, `Pop`, `PopWithTransition`) drain via `interruptTransitions()` (`for m.trans != nil && !m.cx.Disposed()`) so re-entrant transitions started from `Exit`/`Resume` cannot be overwritten or leak scopes/offscreens, while timer completion calls a single `finishTransition()` so naturally chained transitions stay running. Explicit `paused` state prevents double-pause, double-resume, ticking `Update`, and forwarding `DispatchPress`/`DispatchTouch` (or `PointerEventsAuto` in `Manager.View`) to a still-paused scene during `PopWithTransition`. Monotonic `opGen` guards all mutating operations against re-entrant calls inside `Enter`, `Pause`, `Resume`, and `Exit` callbacks.
- **Shared visible base separation and opaque `Slide` pop parity**: For `Crossfade`, `Slide`, and `Push` transitions between stacks sharing a visible base prefix (such as a `Transparent: true` overlay pushed or popped over a base scene), `Manager.Draw` and pure-2D `Manager.View` draw the shared base once inside `Save`/`Restore` stationary at full opacity and animate only the non-shared overlay on top. On `PopWithTransition(Slide)` (both transparent and opaque overlays), the underlying scene stays stationary while the popped overlay slides out along `dir`, matching view-backed `Manager.View` behavior.
- **`Manager.View` host parity**: Pure-2D `Wipe`, `Slide`, `Push`, `Iris`, `ClockWipe`, `Dissolve`, `ShaderTransition`, and `CustomTransition` render through the top overlay canvas (hiding entry wrappers to avoid double-drawing shared bases) for exact pixel parity with `Manager.Draw`. Across `Controller.View` boundaries, `stage` sets `Overflow: core.Hidden`, `Slide` and `Push` animate wrapper `Transform` percentage translations without resizing GPU surfaces, and `Iris`, `ClockWipe`, `Dissolve`, and `ShaderTransition` fall back to smooth wrapper `Opacity` crossfade.

## Alternatives considered

### Software-rasterize `Dissolve` on CPU inside `pkg/scene`

Strongest argument: Importing `pkg/softraster` and blending pixels on CPU would produce identical dissolve pixels even under `-tags nsgo_noshader` and windowless Linux/Windows renders without canvas shader support.

Rejected because `pkg/scene` is Stable while `pkg/softraster` is Experimental (`TestStabilityTable` forbids Stable packages from importing Experimental ones), and per-frame full-canvas CPU rasterization would degrade real-time 60fps performance and omit text, gradients, and shader-backed content inside scenes. A lazily compiled Kage shader with crossfade fallback under `nsgo_noshader` preserves Stable boundaries and GPU speed.

### Fire `Resume` immediately at the start of `PopWithTransition` instead of on completion

Strongest argument: Resuming the underlying scene immediately would allow gameplay updates to run while the pause menu animates away, matching how `Switch` enters the incoming scene before the outgoing scene exits.

Rejected because synchronous `Pop()` guarantees `Exit -> Cleanup -> Resume`, and games rely on the overlay releasing modal state in `Exit` before the underlying scene's `Resume` runs. Deferring `Resume` to `finishTransition` (while skipping `Update` on still-paused scenes and skipping `Resume` on Manager disposal) preserves exact `Pop()` lifecycle ordering and guarantees balanced pause/resume pairs under mid-transition interruptions.

### Allow `PopWithTransition` to pop the last remaining scene on a 1-element stack

Strongest argument: Mirroring `Pop()`'s ability to pop down to an empty stack would keep `Pop` and `PopWithTransition` identical at depth 1.

Rejected because an animated pop requires an underlying scene to reveal and double-tapping a close/back input during a `PopWithTransition` would otherwise pop the base gameplay scene to a blank screen. Treating `len(stack) <= 1` as a safe no-op makes overlay dismissal idempotent while leaving synchronous `Pop()` unchanged.

## Consequences

- **Benefits**:
  - Games gain `Slide`, `Push`, `Iris`, `ClockWipe`, `Dissolve`, and `ShaderTransition` plus animated `PushWithTransition`/`PopWithTransition` overlays with pixel parity in `Manager.Draw` and `Manager.View`, zero offscreen leaks, and safe mid-transition interruption and callback re-entrancy.
  - `clamp01` now guards `NaN`, preventing non-finite progress values from corrupting transition draws.
  - View-backed `Slide` and `Push` animate real 3D/native `Controller.View` layers via transforms without recreating or resizing GPU swapchains.
- **Costs**:
  - Under `-tags nsgo_noshader`, `Dissolve` falls back to crossfade rather than CPU mask blending.
  - Across a `Controller.View` boundary in `Manager.View`, `Iris`, `ClockWipe`, `Dissolve`, and `ShaderTransition` fall back to wrapper opacity crossfade rather than capturing live GPU swapchain textures into 2D offscreen canvases.

## Verification

- `pkg/scene/transition_test.go`: Pixel-verified `nsgotest.Render` (and `softraster.Rasterize`) tests for `Slide`, `Push`, `Iris` (out/in, normalized/screen-space/non-finite centers, corner coverage), `ClockWipe` (quadrants, zero seams), `Dissolve` (luma/alpha/sub-image/mismatched-size masks, hard and soft feather, deterministic seeded noise), and `ShaderTransition` (custom Kage shader, auto `Progress`, nil fallback); `Manager.View` 2D pixel parity and 3D `gpu.View` transform/opacity/transparent/opaque overlay tests; `PushWithTransition`/`PopWithTransition` lifecycle ordering, transparency, no-ops, interruptions, parent disposal, and re-entrant callback tests.
- `pkg/scene/transition_internal_test.go`: Verifies `activeTransition` offscreen ID reuse across frames and full `Released()` + scope disposal on completion, interruption, and Manager disposal.
- `pkg/scene/transition_noshader_test.go`: Verifies `-tags nsgo_noshader` crossfade fallback in both `Manager.Draw` and `Manager.View`.
