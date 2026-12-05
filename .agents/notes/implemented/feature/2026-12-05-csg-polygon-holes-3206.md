# Agent Note: CSG polygon holes

Status: implemented

## Problem

A CSG `polygon` took one outline (#3206). Profiles with holes, such as washers, frames, gear blanks, letters and hollow pipes, had to be modelled as a combiner with one `op: subtract` polygon per hole. Each subtractor repeated the outer shape's mode and extrusion parameters by hand, ran a BSP boolean that split the caps of everything combined with it, and in path mode had end caps coplanar with the outer sweep's.

## Decision

`CSGDoc.Holes` (`holes: [[[x, y], ...], ...]`) and `csg.Polygon.Holes` list inner outlines in the profile's XY plane, in either winding. The hole rules live in `internal/csgpoly.NormalizeHoles`, beside the outline rules, so `sceneformat` and `csg` share them as they share `Normalize` (see [the polygon rules note](../bug-fix/2026-12-04-csg-polygon-rules-and-build-error-paths.md)):

- the outline and all holes together have at most `csgpoly.MaxPoints` points;
- each hole passes `Normalize`;
- every hole point lies strictly inside the outline;
- no hole edge crosses or touches an outline edge or another hole's edge, and no hole lies inside another.

`NormalizeHoles` takes the outline already normalized and returns the hole index at fault separately from the `csgpoly.Error`, whose `Index` is the point within that hole or -1 for the whole hole. Keeping the hole index out of `csgpoly.Error` means `Normalize` and `CheckSpin`, which know nothing of holes, need no sentinel value for it.

`sceneformat.validateCSGOutline` checks holes only after the outline passes, so an outline error is always reported at `csg.points`. A hole error is reported at `csg.holes.<h>.<i>` for a point rule, at `csg.holes.<h>` for a whole-hole rule, and at `csg.holes` for the point limit and for `holes` on a shape other than `polygon`. `csg.ValidatePolygonHoles` returns the same rules as `*csg.PolygonHoleError{Hole, Index, Reason}`; `ValidatePolygon` and `PolygonPointError` are unchanged.

Geometry: `normalizePolygon` returns the outline counter-clockwise and each hole clockwise, so every loop has the solid on its left and the existing wall code, which takes the edge's right-hand normal, emits hole walls facing into the hole. `extrudeDepth`, `extrudeSpin` and `extrudePath` walk every loop for side walls, each with its own `perimeterCoords` for wall UVs, and triangulate the caps once. `triangulateWithHoles` joins each hole to the boundary with a zero-width bridge (Eberly's method: from the hole's rightmost vertex, cast a ray along +X, take the nearest edge's right endpoint unless a reflex vertex inside the triangle blocks it) and runs the existing ear clipper over the merged index sequence. Holes are bridged in order of decreasing rightmost X, so a ray only meets edges already merged. A vertex at a bridge appears twice in the sequence; `positionFacing` picks the occurrence whose interior angle faces the new hole, and the ear clipper never tests a vertex against a triangle that uses its own index. A polygon without holes takes the old path through `triangulate2D`, so its geometry is byte-identical.

`scenemodel` passes holes to `csg.Polygon` and hashes them into the CSG cache key. The lightmap hash in `sceneformat` includes holes only when present, like `topRadius`, so existing lightmap sidecars stay fresh. Document clones deep-copy hole points.

## Alternatives considered

- Accept and validate `holes` in the scene format first and build them later: a scene that passes `game check` would render as a solid slab with no error, which is worse than refusing the key.
- Adopt an established earcut port as a dependency: the issue allowed either, and the bridge is about 100 lines on top of the ear clipper the package already has, with no new module to vet; a library would also change triangulation for polygons without holes unless wired only for the holed path.
- Build holes as a BSP subtract inside `Build`: it is the workaround the issue exists to remove, with split caps and coplanar faces in path mode.
- Report a hole's point limit at `csg.holes.<h>`: the limit counts the outline and every hole, so no single hole is at fault.

## Consequences

- A washer, frame or hollow pipe is one primitive with exact caps and one wall per hole; its volume matches the subtract-built solid.
- The ear clipper is still quadratic in the merged point count, and `NormalizeHoles` checks every hole edge against every other edge, so a profile near the 2048-point limit costs as much as an outline of that size did.
- The bridge picks the hole's rightmost vertex and assumes the hole lies strictly inside the merged boundary; a ray that meets no edge, which only rounding can cause, is an `ErrInvalidInput` from `Build` rather than a panic.

## Testing

`internal/csgpoly` (`TestNormalizeHoles`: each rule, the hole index and the winding), `pkg/world3d/csg` (`TestPolygonHolesDepth`, `TestPolygonHolesSpin`, `TestPolygonHolesPath`: closed meshes with the expected Euler characteristic and volume in every mode; `TestPolygonHoleWallsFaceTheHole`; `TestPolygonHolesInBooleans`: equality with the subtract-built solid and union, intersection and subtract volumes; `TestValidatePolygonHoles`; `FuzzPolygonExtrude` with a random hole), `pkg/sceneformat` (`TestCSGPolygonHoleRules`: field paths; `TestCSGPolygonHolesRoundTrip`) and `pkg/scenemodel` (`TestCSGHoleEditMissesCache`; `TestCSGPolygonHolesGoldenRender` on the software GPU with a washer, a hollow pipe and a 270-degree spin).
