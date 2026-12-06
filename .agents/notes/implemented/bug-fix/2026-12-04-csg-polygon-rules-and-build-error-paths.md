# Agent Note: CSG polygon rules in sceneformat.Validate and field paths on CSG build errors

Status: implemented

## Problem

A CSG polygon's outline must be simple (no edge crossing or touching another), have non-zero area and, in spin mode, stay at X >= 0. `pkg/world3d/csg` enforced these rules only when `scenemodel.Build` evaluated the subtree, while `sceneformat.Validate` checked only that the points were finite (#3090). A scene with such a polygon passed `Parse` and `game check` and failed on load, and the build error was a chain of `fmt.Errorf` wraps naming the object but no field, so an editor or agent had no line to point at.

## Decision

The outline rules live in one place, `internal/csgpoly` (`Normalize` for simplicity, area and the point limit, `CheckSpin` for the spin axis). `csg.Polygon.Build` and the new `csg.ValidatePolygon` call it, and `sceneformat.validateCSG` calls it for `shape: polygon`, reporting a rule about one point as a `*FieldError` at `csg.points[i]` and any other at `csg.points`. `csg` reports a rule about one point as `*csg.PolygonPointError` (which wraps `ErrInvalidInput`); the messages are otherwise the ones `Build` already returned. The package is in the root `internal/` because `sceneformat` cannot import `pkg/world3d/csg`: `csg` imports `render3d`, which imports `animclip`, which imports `sceneformat`.

A CSG error found while `scenemodel` evaluates a subtree (shape evaluation, a combine step, an unknown op, a `csg.path` that is not a Path3D, a `csg.mesh` that does not load) is tagged inside the package with its path relative to the root CSG object (`csgError`). `Build` and `BakeCSG` find the root object's document path (`["layers", li, "objects", i, "children", j, ...]`) and replace the tag with a `*sceneformat.FieldError` at that path plus the relative one (`csg`, `csg.op`, `csg.path` or `csg.mesh` of the failing object). `Build` keeps its `scenemodel: layer %q object %q:` prefix and every message is unchanged; only `errors.As` now finds a `FieldError`.

The scene-format side of CSG is in [the CSG scene format note](../architecture/2026-11-29-csg-scene-format-1394.md), the evaluator in [the world3d CSG note](../architecture/2026-12-02-world3d-csg-bsp-1394.md), and inner hole outlines in [the CSG polygon holes note](../feature/2026-12-06-csg-polygon-holes-3206.md).

## Alternatives considered

- Export the check from `pkg/world3d/csg` (`csg.ValidatePolygon`) and call it from `sceneformat`, as the issue proposed: the import cycle above rules it out. `csg.ValidatePolygon` is still exported for callers that build polygons in code, and it delegates to the shared package.
- Copy the rules into `sceneformat`: two implementations of a geometric predicate with tolerances drift; a single package costs one more internal directory.
- Run the full ear-clipping triangulation in `Validate` as well, so `Validate` accepts exactly what `Build` triangulates: triangulation is quadratic in the point count and runs on every `Parse`, and it fails only on outlines the simplicity check already refuses, so `Validate` stops at the documented rules.
- Give every object error from `Build` (models, materials, grid maps) a `FieldError` at the object: broader than the issue, and an inner `loaderr.Error` from the referenced file would then sit under a scene-file `FieldError` that tools might prefer; left to a change that decides that precedence.

## Consequences

- `Parse`, `Validate` and `game check` refuse a self-intersecting, zero-area or (in spin mode) left-of-axis polygon with the field and line; scenes that relied on them loading and failing later now fail to parse, which they did at load before.
- Tools can `errors.As(err, &fe)` on a `Build` or `BakeCSG` error for a CSG failure and map `fe.Path` to a line the way `sceneformat.Parse` does.
- Errors from non-CSG objects in `Build` are unchanged and still carry no field path.

## Testing

`internal/csgpoly` is covered through `pkg/world3d/csg` (`TestValidatePolygonMatchesBuild`: `ValidatePolygon` and `Polygon.Build` give the same error and index), `pkg/sceneformat` (`TestCSGPolygonOutlineRules`: field paths for each rule), `pkg/tooling/assetcheck` (`TestCSGPolygonOutlineReportsLine`: file and line) and `pkg/scenemodel` (`TestCSGBuildErrorsCarryFieldPath`: `Build` and `BakeCSG` paths for an evaluation error and a bad `csg.path`).
