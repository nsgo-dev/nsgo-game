# Agent Note: Land the cutscene driver track format before its evaluation

Status: implemented

## Problem

Issue #3254 asks for a built-in `driver` timeline track that sets one object channel from a `pkg/expr` expression over time and other objects' channels, so a wheel's spin stays tied to its cart when the cart's keys change. The whole feature spans the YAML format, load-time validation, scene binding, dependency ordering between drivers, per-frame evaluation in 2D and 3D, editor support and a golden render. That is too much for one reviewable change, and the format is the part every later piece depends on.

## Decision

Land the format first as a complete built-in kind. `TrackDriver` (`"driver"`) is in `builtinTrackKinds`, so `IsBuiltinTrackKind`, the editor and `assetcheck` treat it as built in rather than as an unregistered custom kind. `Track` gains `property`, `expr` and `vars`, and `cutscene.v2.json` describes them.

`Parse` checks everything that needs no scene: `target`, `property` and `expr` are required; `property` is one of the numeric channels `applyAnimNumeric` blends (`x`, `y`, `posZ`, `originX`, `originY`, `rotation`, `rotX`, `rotY`, `rotZ`, `scaleX`, `scaleY`, `scaleZ`, `alpha`) or `<component>.<field>`; `expr` passes `expr.CheckSyntax`, whose `*expr.ParseError` (with its column) stays wrapped; each `vars` alias is an identifier that is not one of the bound names `t`, `local`, `self` or `pi`, and each value is `<objectID>.<channel>`. Driver clips allow only timing, `easeIn`, `easeOut`, `easing` and `hold`, and `property`, `expr` and `vars` are refused on every other kind, the same way `upper`, `lower` and `end` are refused outside `ik`. `game check` reports a driver `target` the scene lacks.

Evaluation landed separately and is recorded in `2026-12-06-cutscene-driver-runtime.md`; until it did, `NewTimelinePlayer` refused a cutscene with a driver track with a `TimelineFieldError` at `tracks[i].kind` that wrapped `errors.ErrUnsupported`.

## Alternatives considered

- Leaving `driver` out of `builtinTrackKinds` while `Parse` accepts it. That is the smallest diff, but the player then sends the track down the custom-kind path and fails with "track kind \"driver\" is not registered", and the editor and `assetcheck` treat it as a custom kind, which contradicts the format.
- Having the player skip driver tracks silently. A cutscene would then play and render with the driven channels at their undriven values and nothing would say why, which is worse than an explicit error for an agent that renders headless and compares images.
- Shipping the format together with evaluation in one change. That is the end state, but it couples a format review with the ordering, cycle detection and frame-order questions, and any of those holding back the format holds back the editor and tooling work that only needs the format.

## Consequences

Authors and tools can write, validate and diff driver tracks now, and the schema, docs and editor already know the kind, so the evaluation change only adds runtime code and the scene-bound checks (`expr.ParseVars` against scene objects, non-number results, driver cycles). The cost is that a cutscene containing a driver track cannot be played until that change lands, and the error says so. The channel list in `driverChannels` must stay in step with `applyAnimNumeric` when either changes.
