# Agent Note: Cutscene driver tracks with deterministic expression evaluation

Status: implemented

## Problem

Timeline cutscenes could only drive scene objects with literal keyframes or Go-registered custom track kinds, forcing authors and agents to duplicate and manually re-key secondary motion (such as a wheel spinning proportionally to a cart's position or a counterweight mirroring a door) whenever primary motion changes. Issue #3254 asks for a built-in `driver` track kind in both 2D and 3D cutscenes that evaluates a deterministic expression over timeline time and other objects' channels, orders dependent drivers, rejects cycles in `NewTimelinePlayer` and `game check`, and runs before `ik` and camera tracks so derived motion is visible in the same frame.

## Decision

`TrackDriver` (`"driver"`) is a built-in track kind in `pkg/cutscene`, listed in `builtinTrackKinds` and described in `website/public/schemas/cutscene.v2.json`. Each driver track carries `target`, `property` (one of the 13 numeric channels `x`, `y`, `posZ`, `originX`, `originY`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`, `alpha`, or a numeric `component.field`, refusing `light.*` and `sprite.frame`), `expr` (a number-valued `pkg/expr` expression), optional `vars` mapping identifier aliases to `"<objectID>.<channel>"` references (for non-identifier-safe object IDs), and `clips` supporting `easeIn`, `easeOut`, `easing` and `hold`.

`cutscene.Parse` validates the expression grammar with `expr.CheckSyntax` (preserving column numbers), refuses missing or invalid `target`/`property`/`expr`/`vars`, refuses `markers` and foreign clip fields on driver tracks, and refuses `property`/`expr`/`vars` on non-driver tracks with `loaderr` field paths. `NewTimelinePlayer` and `game check` (`pkg/tooling/assetcheck`) share `compileDriverTracks` / `cutscene.ValidateDrivers`: both bind `expr` and `vars` against the scene via `expr.ParseVars`, refuse unknown objects or channels and non-number expressions, extract exact variable dependencies via `(*expr.Expr).Vars` (added to `pkg/expr`), topologically order drivers with file-order tie-breaking (and file-order chaining for multiple drivers targeting the same channel), and refuse dependency cycles (including direct `<target>.<property>` self-reads rather than `self`) naming every track on the cycle.

The extra math functions (`sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp`, and floored `mod`) are pure float64 and passed through `expr.Env.Funcs` inside `pkg/cutscene` instead of modifying `pkg/expr`'s builtins, leaving all other `pkg/expr` consumers unchanged. On every `Update` and `Seek`, driven targets are restored from their initial snapshot alongside animation targets, and `evalDrivers` runs after actor, animation and activation tracks and before `aim`, `ik`, `splineik` and camera tracks, writing through `applyAnimNumeric` and `writeAnimNode3D` so 2D and 3D transforms stay in sync and `Seek`/`Reset` stay deterministic. Runtime evaluation errors (division by zero, negative `sqrt`, `mod` by zero, or non-finite results) leave the channel undriven for that frame and report once per track until `Reset` through `TimelineTarget.OnError`.

## Alternatives considered

- Adding `sin`, `cos`, `tan`, `atan2`, `sqrt`, `pow`, `lerp` and `mod` directly to `pkg/expr`'s built-in functions. That would expose floating-point trigonometry to dialogue, battle, rpgdata and rules expressions that do not need or expect them; passing them via `funcs` in `pkg/cutscene` keeps `pkg/expr`'s surface minimal.
- Parsing driver variable dependencies with ad-hoc regexes in `pkg/cutscene` instead of adding `(*expr.Expr).Vars`. Regex scanning risks misclassifying string literals, comments or function names; walking the parsed AST in `pkg/expr` is exact, tiny and reusable.
- Evaluating drivers after `ik` and camera tracks or in raw file order. Running after `ik`/camera would make an IK goal or camera target moved by a driver lag by a frame, and raw file order would break reverse-ordered driver chains; running before `aim`/`ik`/`splineik`/camera in topological order with file-order ties avoids both pitfalls.

## Consequences

Authors and agents can express secondary motion declaratively in cutscene YAML across 2D and 3D scenes with full static checking in `game check`, deterministic seeking and golden-tested rendering. The `TimelineTarget.OnError` callback provides a non-panicking reporting hook for runtime math errors while leaving callers who omit it unaffected. Driving light, material or camera parameters and drivers inside `*.animation.yaml` remain explicitly out of scope and can layer on top of this design later.
