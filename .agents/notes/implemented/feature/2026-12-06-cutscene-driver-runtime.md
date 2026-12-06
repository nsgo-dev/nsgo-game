# Agent Note: Evaluate cutscene driver tracks in the timeline player

Status: implemented

## Problem

The `driver` track format from `2026-12-05-driver-track-format.md` (#3254) parses and validates, but `NewTimelinePlayer` refused every driver track with `errors.ErrUnsupported`. The issue's contract for evaluation has several parts that only hold together: direct `<objectID>.<channel>` names beside `vars` aliases, the bound names `t`, `local`, `self` and `pi`, extra math functions, errors at construction rather than at playback, a frame order that lets `ik` and cameras see driven objects in the same frame, dependency ordering with cycle rejection, and `Seek(t)` equal to stepping.

## Decision

`pkg/cutscene/timeline_driver.go` binds every driver track when the player is built and evaluates the bound tracks on every pose.

- Binding. `expr.VarNames` (new in `pkg/expr`) lists the names an expression reads without binding them. Each name is `t`, `local`, `self`, `pi`, a `vars` alias, or `<objectID>.<channel>` split at the first dot, where the object must exist and the channel must pass `isDriverChannel`; anything else is a `TimelineFieldError` at the track's `expr` (or `vars.<alias>`, `target`, `property`). `expr.ParseVars` then type-checks with the declared names and `driverFuncs` (`sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp`, floored `mod`), passed as funcs so other `pkg/expr` users are unaffected, and a non-number result is refused. With a scene, the player also reads every referenced channel and the target channel once, so a missing component field fails at construction. `light.*` and `camera.*` are refused: the issue puts them out of scope and `driverRead` has no accessor for them.
- Ordering. A driver depends on another when it reads the `<object>.<channel>` the other writes; reading its own written channel (directly or as `self`) is the value before it runs. Kahn's algorithm picks the lowest file index among ready drivers, so ties keep file order, and leftovers form a cycle whose tracks the error names (`track 0 (ab) -> track 1 (ba) -> track 0 (ab)`).
- Frame order. 2D runs drivers right after activation tracks and before control and camera tracks; 3D runs them after activation and before parent, copy, aim, ik, splineik, spring and camera tracks. The same-frame guarantee for cameras holds in 3D only: a 2D camera `follow` clip evaluates its target's actor track (`evalActor`), not the scene object, so it ignores driven and animated positions alike, as it did before drivers. In 2D a driver writing `x` or `y` updates the actor cache that `ActorPosition` reads, as animation clips do, and a driver that reports an error through `OnDriverError` stops the pose when the callback re-entered the player (`Reset`, `Stop`, `Seek`), like the other pose callbacks.
- Writes and restore. A driver writes through `applyAnimNumeric`, then `BuiltObject.Sync` in 2D and `writeAnimNode3D` in 3D, blending over the channel's undriven value with the clip's `clipBlendWeight` and the animation clip's hold rule. Its target is marked `touchedByAnimation` (plus `snapshotComponentField` for a component channel), so the existing per-frame restore resets it before each pose, which keeps easing from compounding across frames and makes `Seek(t)` equal stepping and `Reset` restore the object.
- Runtime errors. A failed evaluation (division by zero, `sqrt` of a negative number, a non-finite result, a channel that disappeared) skips the write for that frame and goes to the new `TimelineTarget.OnDriverError` once per track until `Reset`.
- `game check` calls the exported `cutscene.CheckDriverTracks` with the scene's object IDs and reports the first problem at its field's line; it cannot check component fields because its scene index does not keep components.

The earlier runtime branch's `OnDriver(target, property, value, weight)` callback is not kept: the player writes the scene directly, and a game reads the driven value from the scene like any other animated channel.

## Alternatives considered

- Binding every object's channels up front as typed variables (objects times thirteen channels plus every component field) and parsing with `ParseVars` alone. It needs no `pkg/expr` change, but the parsed `Expr` still does not say which names it reads, so ordering and cycle detection would need a second pass anyway, and the map grows with the scene for every driver.
- Parsing the expression on every frame and skipping the track on a parse error, as the first runtime branch did. That hid a direct `cart.x` name the vars-only binding could not resolve: the driver silently did nothing. Binding once at construction turns those into load errors with a path.
- Running drivers last in the frame, after cameras, as the first runtime branch did. A camera or `ik` goal following a driven object would then lag a frame, which the issue explicitly rules out.
- Keeping `OnDriver` as the only output and leaving scene writes to the game. Headless renderers such as kiln-app pose the scene with `Seek` and render it; they would each have to reimplement the write path, including the 3D node copy.

## Consequences

Driver tracks play in 2D and 3D, and a cutscene's driver mistakes surface when the player is built or in `game check`, not as silent no-ops. `driverRead` and `applyAnimNumeric` must stay in step with `driverChannels` and preserve every signed and unsigned integer component field width (clamping unsigned writes at `0` for cross-architecture determinism). `poseTransforms3DAt` (for `parent` precomputation and `worldPos3DAtTime` camera `move` queries) and `samplePose3D` (for `spring` tracks) evaluate drivers silently while preserving animated non-transform fields, each driver track selects a single active or latest held clip so consecutive `hold` clips do not double-apply `self`, and `TestDriverCartWheelGolden` covers the issue's cart+wheel repro through `scenemodel.Renderer`.
