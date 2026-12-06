# Agent Note: CSG polygon shapes with holes (inner outlines) across depth, spin and path modes

Status: implemented

## Problem

CSG `polygon` primitives only accepted a single simple outline (`CSGDoc.Points` / `csg.Polygon.Points`). Modeling profiles with holes — washers, gaskets, frames, letters and hollow pipes — required a combiner subtracting a second matching primitive per hole, duplicating all extrusion parameters by hand, running BSP booleans that split cap triangles, and creating coplanar end caps in `path` mode that could not be offset without modifying the `Path3D` (#3206).

## Decision

`CSGDoc.Holes` (`holes: [[[x, y], ...], ...]`, valid only on `shape: polygon`) and `csg.Polygon.Holes` (`[][]math3d.Vec2`) add inner outlines to CSG polygons across `depth`, `spin` and `path` modes:

- **Shared validation (`internal/csgpoly`)**: `NormalizeWithHoles` validates the outer outline (returned CCW) and every hole (returned CW): each hole must have at least 3 distinct finite points with non-zero area and no self-intersections, total input points across the outline and all holes must stay within `csgpoly.MaxPoints` (2048), every hole must lie strictly inside the outline without touching or crossing it (tested with exact crossing signs and scale-invariant `1e-9` point-to-segment distance), and no two holes may touch, cross or enclose one another. `csgpoly.Error` carries `Hole` (`-1` for the outline, `>= 0` for a hole) alongside `Index`. Both `sceneformat.Validate` (reporting `csg.holes.<h>.<i>`, `csg.holes.<h>`, and `csg.holes` on non-polygon shapes) and `csg.ValidatePolygonHoles` / `csg.Polygon.Build` (setting `PolygonPointError.Hole` on per-point errors) call this single implementation so validation and geometry building cannot drift.
- **Triangulation with holes (`pkg/world3d/csg`)**: When `Holes` is empty, `Polygon.Build` takes the exact existing `triangulate2D` path so polygons without holes produce byte-identical geometry. When holes are present, `triangulateWithHoles` sorts holes by rightmost vertex (`max X`, then `max Y`) descending, casts a `+X` ray from each hole's rightmost vertex to find a mutually visible ring vertex (resolving blocking reflex vertices inside the visibility triangle and checking the interior angular cone when a ring vertex was already duplicated by an earlier bridge), splices the CW hole into the CCW ring, and ear-clips the bridged ring into triangles indexing the shared 2D vertex table.
- **Walls, caps and UVs**: `extrudeDepth`, `extrudeSpin` and `extrudePath` emit caps from the holed triangulation (when capped) and emit side walls for the CCW outer outline and every CW hole loop. Because each hole is oriented CW, the same `(dy, -dx)` edge-normal formula points outer wall normals outward and hole wall normals inward toward the hole center while matching cap triangle edges in opposite half-edge direction for a closed, consistently wound solid. Each loop computes its own `perimeterCoords` for wall UVs.
- **Scene format, caching and schemas**: `CSGDoc.Holes` is deep-cloned in `cloneScene3D`, hashed in `scenemodel.hashCSGSubtree` and `sceneformat.hashCSGForLightmap` only when non-empty (preserving existing hashes for scenes without holes), passed through in `scenemodel.evalCSGShape`, and published in `website/public/schemas/scene.v1.json` through `scene.v4.json`.

This extends [CSG polygon rules and build error paths](../bug-fix/2026-12-04-csg-polygon-rules-and-build-error-paths.md), [CSG scene format](../architecture/2026-11-29-csg-scene-format-1394.md) and [world3d CSG BSP](../architecture/2026-12-02-world3d-csg-bsp-1394.md).

## Alternatives considered

- Implementing holes inside `Polygon.Build` by extruding each hole and subtracting it via `Solid.Subtract`: avoids writing hole bridging, but produces extra BSP split faces, fails on coplanar end caps in `mode: path` without inventing curve extensions, and hits the boolean polygon budget on multi-hole profiles.
- Adding a third-party earcut dependency to `go.mod`: unnecessary for a ~170-line standard Eberly rightmost-vertex visibility bridge over the existing pure-Go ear clipper, and keeps the module's dependency graph unchanged.
- Validating holes only in `pkg/world3d/csg` during `scenemodel.Build`: breaks the contract established in [CSG polygon rules and build error paths](../bug-fix/2026-12-04-csg-polygon-rules-and-build-error-paths.md) where `sceneformat.Parse` and `game check` catch malformed polygons with file and line before building.

## Consequences

- Washers, frames, letters and hollow swept pipes are single `polygon` primitives in YAML and Go, produce closed consistently wound solids with exact `(outer - holes)` area and volume, and work as operands of `union`, `intersection` and `subtract` as well as `game bake csg` and `collision: true`.
- Polygons without `holes` remain byte-identical and retain identical cache and lightmap hashes.
- Validation in `internal/csgpoly` is quadratic in loop edge count when holes are present, bounded by `csgpoly.MaxPoints` (2048).
- Coverage: `internal/csgpoly/csgpoly_test.go` tests every hole rule; `pkg/world3d/csg/validate_polygon_test.go`, `polygon_holes_test.go` and `csg_fuzz_test.go` verify validation parity, watertight half-edge consistency, Euler characteristic, volume, hole wall normals, depth/spin/path modes, booleans against subtract equivalents, randomized multi-hole stress and fuzzing; `pkg/sceneformat/csg_polygon_test.go` and `pkg/tooling/assetcheck/csg_polygon_test.go` verify round-trip, JSON schemas, field paths, lightmap hashing and `game check` line numbers; `pkg/scenemodel/csg_cache_test.go` and `csg_polygon_holes_test.go` verify cache invalidation, `Build`/`BakeCSG` and software GPU goldens `csg_polygon_holes.png` and `csg_polygon_holes_spin.png`.
