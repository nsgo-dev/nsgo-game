# Agent Note: `camera` names easings through the leaf `resource/interp`

Status: implemented

## Problem

`pkg/camera` imported `pkg/resource` only for `BlendDef.Interp`, `BlendDef.Curve` and three `InterpCubic*` evaluations. `pkg/resource` reads every resource kind, so it imports `pkg/gameui/gamewidget`, `pkg/physics`, `pkg/physics3d`, `pkg/sound`, `pkg/text` and `pkg/jsonschema`, and runs an `init` with package-level tables over those types. `go list -deps ./pkg/camera` listed 44 nsgo-game packages, 21 of them only through that edge: glTF with its Draco and meshopt decoders, 3D physics, the settings widgets and the consent UI. A 2D game that wanted the virtual-camera director linked and initialized all of it (#4192).

## Decision

The easing enum lives in `pkg/resource/interp`, which imports only `math` and `slices`. It holds `Interp`, the modes as unprefixed constants (`interp.Linear`, `interp.CubicIn`, …), `Interps`, `Valid`, `Eases`, `Eval` and the private evaluation helpers.

`pkg/resource` keeps its public surface: `type Interp = interp.Interp` with the original doc comment, every `InterpXxx` as a constant forwarding to the leaf, and `Interps` as a wrapper. `Key`, `ColorKey`, `Extrapolate` and `Curve` stay in `resource`, so the schema field descriptions that `tools/gameschema` reads from `resource` sources do not move.

`camera.BlendDef.Interp` is `interp.Interp`, the same type through the alias. `camera.BlendDef.Curve` is a `BlendCurve` interface (`Eval(float32) float32`, `KeySpan() (start, end float32, ok bool)`), and `(*resource.Curve).KeySpan` makes a `*resource.Curve` satisfy it. `BlendDef` asks `KeySpan` whether a curve is present, so a nil interface, a nil `*resource.Curve` and a keyless curve all count as absent in both `IsCut` and `Eval`.

`internal/repocheck/camera_deps_test.go` fails when `./pkg/camera` depends on `pkg/resource`, `pkg/gltf`, `pkg/physics3d` or `pkg/gameui/gamewidget`, or when `./pkg/resource/interp` depends on any `github.com/nsgo-dev` package.

## Alternatives considered

- **Move `Key`, `Curve` and `Extrapolate` into the leaf too** — `camera` could then keep a concrete `*Curve` field. Rejected because `generateDocs` keys schema descriptions by the package a format reads, so moving the struct types would change the published `.curve.yaml` and animation schema descriptions, and `Curve` carries `Header`, which drags the resource format back in.
- **Keep `Curve *resource.Curve` and only move `Interp`** — Rejected because the field type alone keeps the whole `resource` edge.
- **Copy the cubic easings into `camera`** — Removes the import but forks the engine's canonical easing enum, so `BlendDef.Interp` could no longer take the names scenes and cutscenes use.

## Consequences

- **Benefits**: `go list -deps ./pkg/camera` drops from 44 to 24 nsgo-game packages (the 23 of its other imports plus `resource/interp`), and none of `resource`, `gltf`, `physics3d`, `gamewidget`, `webmcpbridge` or `liveops/consent` remain. Any future runtime package can name the same easings without the hub. Existing `resource.Interp*` code and `camera.BlendDef{Curve: someResourceCurve}` compile unchanged.
- **Costs and known limits**: `BlendDef.Curve` changing from a pointer to an interface is a break for code that read `b.Curve.Keys`; both packages are Experimental, and no caller in the module did. A `BlendCut` blend holding a non-nil keyless curve used to blend linearly and now cuts. A custom `BlendCurve` whose `KeySpan` does not handle a nil receiver panics when stored as a typed nil. `nsgo/gpu` and `nsgo/audio` still reach `camera` through `scene3d` and `save`; that is a separate boundary.

## Verification

`go list -deps ./pkg/camera | grep -c nsgo-game` prints 24 with no `pkg/resource` line, and `go list -deps ./pkg/resource/interp` lists no `github.com/nsgo-dev` package but itself. `TestCameraDoesNotLinkResourceHub` pins both. `TestBlendDefNilOrKeylessCurveCountsAsAbsent` covers the nil interface, a nil `*resource.Curve` and a keyless curve; `TestCurveKeySpan` and the existing `resource` easing tests cover the alias and the leaf; `go run ./tools/gameschema -check` reports no change.
