# Agent Note: physics3ddebug takes math3d.Mat4 and clips for [0, 1] depth by default

Status: implemented

## Problem

`pkg/physics3d` defined its own `Mat4` with `Mat4Identity`, `Mat4Mul`, `Mat4Perspective`, `Mat4Ortho` and `Mat4LookAt`, duplicating `math3d.Mat4`, `math3d.PerspectiveNO`, `math3d.OrthoNO` and `math3d.LookAt`. No simulation code used it; only `physics3ddebug` did, plus one cast in `navbake3d`. Its projections used `[-1, 1]` depth, so `physics3ddebug` clipped for `[-1, 1]` by default and opted into `[0, 1]` with `DebugStyle.DepthZO` and `DrawLine3DZO`. `render3d.DebugDraw` and `render3d.Gizmo` do the opposite: `[0, 1]` by default with a `DepthNO` opt-in. A game that drew its physics world with its real `[0, 1]` camera got the wrong near plane, and with an orthographic camera drew colliders behind it (#546), unless it found the flag (#4190).

## Decision

`physics3ddebug` takes `math3d.Mat4` for every `viewProj` parameter, in both the default and the `-tags release` builds. It matches render3d's depth contract: `DrawLine3D`, `Project` and every `Draw*` function clip for `[0, 1]` depth (clip `z >= 0`, `ndcZ` in `[0, 1]`) by default; `DebugStyle.DepthNO`, `DrawLine3DNO` and `ProjectNO` are the `[-1, 1]` opt-ins (clip `z >= -w`, `ndcZ` in `[-1, 1]`), mirroring `render3d.ProjectSegment` and `ProjectSegmentNO`. `DepthZO` and `DrawLine3DZO` are removed, not deprecated. `physics3d.Mat4` and its helpers are removed; `isFinite32` moves to `vec3.go`. `navbake3d.DrawDebug` passes its `math3d.Mat4` straight to `DrawLine3D`.

## Depth contract

- One spelling across debug drawers: the unsuffixed name is `[0, 1]`, the `NO` suffix or `DepthNO` field is `[-1, 1]`. A new debug drawer must follow it.
- `DrawContact` and `DrawSoftWorld` pinned markers use the same internal `project(viewProj, viewport, p, depthNO)` as `Project`/`ProjectNO`, so point markers and line clipping never disagree on the near plane.
- `pkg/physics3d` stays NSGo-free: `math3d` imports no NSGo package, and `TestHeadlessPackagesDoNotDependOnNSGo` covers it.

## Alternatives considered

- Keep `physics3d.Mat4` as a type alias of `math3d.Mat4` and deprecate the helpers. It spares callers a rename, but the helpers still produce `[-1, 1]` matrices next to a drawer whose default is now `[0, 1]`, which invites the exact mismatch this change removes. Both packages are Experimental, so the removal ships in a minor release with a changelog entry.
- Keep the `[-1, 1]` default and only switch the matrix type. It is the smaller break, but leaves physics3ddebug the one debug drawer whose default disagrees with every camera the engine builds, and every in-repo caller already opted out of it.
- Keep `DepthZO` as a deprecated no-op beside `DepthNO`. A caller who set it would silently keep compiling with an inverted meaning; removing it turns that into a compile error.

## Consequences

Callers drop their `physics3d.Mat4(viewProj)` casts and their `DepthZO`/`DrawLine3DZO` opt-ins; code that built matrices with `physics3d.Mat4Perspective`/`Mat4Ortho` must switch to `math3d.PerspectiveNO`/`OrthoNO` and set `DepthNO` (or move to `math3d.Perspective`/`Ortho` with the default). The exported physics3d surface shrinks by six names and physics3ddebug by one function and one field. The cost is a source break for Experimental callers, recorded under `Changed` and `Removed` in the changelog.

## Verification

`pkg/physics3d/physics3ddebug/debugdraw_depth_test.go` runs every clipping check in both conventions (`math3d.Perspective`/`Ortho` with the defaults, `math3d.PerspectiveNO`/`OrthoNO` with the `NO` variants) and keeps the #546 control: `DepthNO`, `DrawLine3DNO` and `ProjectNO` with a `[0, 1]` orthographic camera still see geometry behind it. `debugdraw_test.go` runs the projection and near-plane tests in both conventions.
