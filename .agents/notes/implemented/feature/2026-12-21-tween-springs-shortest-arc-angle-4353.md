# Agent Note: Analytical spring-damper tweens and shortest-arc angle interpolation

Status: implemented

## Problem

`pkg/tween` previously offered only fixed-duration tweens (`Tween`, `Timeline`, `Sequence`) with one-shot start values and no velocity state; the named `SpringOut`/`SpringIn` eases are fixed-duration analytic waves rather than damped harmonic oscillators. In addition, `pkg/tween` had no shortest-arc angle tween, so `CameraRotate` and `CameraMove` linearly interpolated `cam.Rotation` and spun the long way around when crossing `±π` (issue #4353). This extends [tween sequences and named eases](2026-11-27-tween-sequences-eases.md) and [camera tween reset start recapture](../bug-fix/2026-11-28-tween-camera-reset-start.md).

## Decision

Add unconditionally stable, closed-form analytical spring-damper oscillators, `Group` spring management, and shortest-arc angle interpolation inside `pkg/tween`:

### Closed-form spring solver (`pkg/tween/spring.go`)

- `SpringConfig{Stiffness, Damping, Mass, RestEpsilon, VelEpsilon}` and `SpringByFreq(freqHz, dampingRatio)` precompute `springParams` (`omega0`, `zeta`, `alpha`, `omegaD` or `gamma`/`r1`/`r2`) once on construction and guard non-finite or out-of-range inputs cleanly. `zeta` is computed via `(0.5 * c / sqrt(k)) / sqrt(mass)` (dividing before multiplying to avoid denominator overflow at extreme stiffness/mass), and `sqrt(zeta^2 - 1)` simplifies directly to `zeta` for `zeta >= 1e8` to prevent overflow above `1.34e154`. A zero `SpringConfig{}` defaults to critically damped `Stiffness: 144, Damping: 24, Mass: 1` (`omega0 = 12`, `zeta = 1.0`) with `1e-4` epsilons; an explicit positive `Stiffness` with `Damping == 0` runs an exact undamped harmonic oscillator (`zeta = 0`) that conserves energy and never claims settled while oscillating.
- All four damping regimes associate scale factors (`s`, `omega0*s`, `inv2g`) with large parameters (`omega0`, `alpha`, `r1`, `r2`) before multiplying by `d0`/`v0` so extreme stiffness or damping never triggers intermediate `omega0^2*d0` or `r2*d0` overflow. High-damping overdamped (`zeta >= 1.01`) uses the eigenmode form `c1*e^(r1*t) + c2*e^(r2*t)` with rationalized slow root `r1 = -omega0 / (zeta + s)` to avoid fast/slow mode cancellation.
- Near `zeta == 1`, underdamped steps evaluate `sinc(omegaD*t)` with a degree-4 Taylor branch for `|u| < 1e-4`, and near-critical overdamped steps (`1 < zeta < 1.01`) evaluate `S = e^(r1*t) * t * phi(2*gamma*t)` using `-expm1(-w)/(2*gamma)` or a degree-4 Taylor branch for `w < 1e-4`. Whenever `exp(-alpha*t)` or `exp(r1*t)` underflows to `0`, `step` returns `(0, 0)` immediately so huge `dt` values never multiply `0 * Inf` or `0 * cos(Inf)`.

### Spring types and lifecycle (`pkg/tween/spring.go`, `pkg/tween/tween.go`)

- `Spring` (`NewSpring`, `NewSpring32`), `Spring2D` (`NewSpring2D` over `core.Point`, independent X/Y oscillators integrated in `float64` internally and coupled in the Euclidean settle threshold), and `SpringAngle` (`NewSpringAngle`, `NewSpringAngle32`, preserving exact `float32(±math.Pi)` sign) expose `SetTarget`, `Target`, `Value`, `Velocity`, `Impulse`, `Snap`, `Update(dt time.Duration) bool`, `Done() bool`, and `OnSettle(fn)`.
- All three types store `target` and signed displacement `disp` (preserving full float64 precision at large target magnitudes) plus an `active bool` flag so zero-value structs start settled (`Done() == true`) without spuriously firing `OnSettle`, and canceling impulses (`disp == 0 && vel == 0`) deactivate cleanly.
- `SpringAngle` wraps `target` into `[-π, π]` and re-wraps `disp = wrapPi(currentAngle - newTarget)` on `SetTarget` while leaving `vel` untouched, guaranteeing shortest-arc retargeting across `±π` with zero C0/C1 discontinuity and exact step-rate independence during `Update`.
- `OnSettle` fires once per active-to-settled transition inside `Update`, re-arms on `SetTarget` or `Impulse`, and is gated by a monotonic `gen uint64` counter (incremented in `SetTarget`, `Impulse`, and `Snap`) so re-entrant `set` callbacks cannot double-fire `OnSettle` or fire it after `Snap`.
- `Group.AddSpring(springs ...SpringStepper)`, `Group.RemoveSpring`, and `Group.SpringLen` deduplicate comparable `SpringStepper` values, filter typed-nil spring pointers without reflection, and step springs in `Group.Update` after `SetPaused` and overflow-safe `SetSpeed` scaling (ignoring `±Inf` and saturating `float64(dt)*speed` at `math.MaxInt64`) using a stack-backed 8-slot snapshot buffer (zero steady-state heap allocations for up to 8 springs). Registered springs stay in `Group` while settled so subsequent `SetTarget` or `Impulse` calls wake them automatically until `RemoveSpring`, `Clear`, or `Bind(cx)` cleanup. `Group.Len()` keeps reporting active tweens only to preserve its existing contract.

### Shortest-arc `tween.Angle` and camera rotation (`pkg/tween/tween.go`, `pkg/tween/camera.go`)

- `tween.Angle(from, to float32, d time.Duration, curve core.Curve, set func(float32)) *Tween` interpolates via `lerpAngle`. Because `float32(math.Pi)` rounds slightly above `float64(math.Pi)` (`~8.7e-8`), `lerpAngle` wraps `float64(to) - float64(from)` modulo `2π` against `float64(float32(math.Pi))` so exact `float32(±math.Pi)` deltas keep their requested sign while larger deltas wrap across `±π`.
- `CameraRotate` and `CameraMove` use `lerpAngle` for `cam.Rotation` so camera rotations always follow the shortest arc across `±π`.

## Alternatives considered

- **Auto-remove settled springs from `Group` like finished `Tween`s**: Keeps `Group` membership semantics identical across tweens, timelines, and springs, but breaks live-retargetable springs—a spring initialized at rest would be dropped on the first tick, and every settled UI/camera spring would require callers to track membership and re-add before calling `SetTarget` or `Impulse`. Keeping springs registered until `RemoveSpring`/`Clear` makes settled springs O(1) no-ops while enabling fire-and-forget retargeting.
- **Semi-implicit Euler or fixed substepping for springs**: Simpler to implement, but depends on frame rate and diverges or explodes on large `dt` or stiff springs. The closed-form analytical solution is unconditionally stable, matches `1 x 100ms` vs `100 x 1ms` well inside `1e-5`, and allocates zero heap memory.
- **Separate `Spring32` struct instead of `NewSpring32` / `NewSpringAngle32`**: Would expose `float32` getters directly, but duplicates the entire spring API surface and reduces integration accuracy unless still backed by `float64`. Constructor helpers wrapping the setter keep one canonical `Spring` / `SpringAngle` type with full `float64` step-rate precision.
- **Keep `CameraRotate` linear and add a separate `CameraRotateShortest` helper**: Preserves linear multi-turn camera spins if any caller relied on them, but existing tests only rotate within `|Δ| <= 2 < π` and issue #4353 explicitly calls out `CameraRotate` spinning the long way across `±π`. Updating `CameraRotate` and `CameraMove` directly fixes the default behavior without API fragmentation.

## Consequences

- **Benefits**: Callers get zero-allocation, step-rate-independent 1D/2D/angular springs with C1-continuous mid-flight retargeting, `Group` pause/speed control, and shortest-arc angle tweens and camera rotations without adding any third-party dependencies.
- **Costs**: `Group` now maintains a third collection (`springs`) whose lifecycle differs from auto-removed `tweens`/`timelines` (`RemoveSpring` or `Clear` is required to drop long-lived springs); `CameraRotate` and `CameraMove` can no longer perform multi-turn (`> π`) spins in a single tween call (callers needing multi-turn spins can use `tween.Float32` directly on `cam.Rotation`).
