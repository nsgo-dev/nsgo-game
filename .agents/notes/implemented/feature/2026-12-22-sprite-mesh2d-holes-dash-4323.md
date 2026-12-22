# Agent Note: Deformable 2D meshes (`Mesh2D`, `MeshPlane`, `MeshRope`), multi-hole `Polygon`, and dashed/antialiased `Line`

Status: implemented

## Problem

`pkg/sprite` previously exposed `core.Drawing.DrawVertices` only through cached single-contour `sprite.Polygon` and solid-stroke `sprite.Line` (documented in [Textured 2D polylines and polygons](2026-12-02-sprite-line2d-polygon2d.md)). Games still lacked standalone deformable 2D mesh primitives (indexed meshes, subdivided deformable grids for flags/water/squash, and spine-driven textured ribbons for tentacles/whips/trails), multi-hole polygon cutouts, and dashed strokes, UV scrolling, and diagonal edge anti-aliasing on `Line` and `sceneformat`'s `line2d` / `polygon2d` components.

## Decision

`pkg/sprite` adds `Mesh2D`, `MeshPlane`, and `MeshRope` as additive Stable-package types, generalizes `pkg/sprite/triangulate.go` for multi-hole ear clipping on `Polygon.Holes`, and extends `Line` with `Dash`, `DashOffset`, `TextureOffset`, `Antialiased`, and `Contains`. `pkg/sceneformat` adds `FieldFloatList` and `FieldPointRings` plus the matching fields on `line2d` and `polygon2d` with strict validation, deterministic YAML flow encoding, JSON Schema publication, and exact `BuiltScene.HitTest` parity.

### Deformable 2D mesh primitives (`pkg/sprite/mesh2d.go`)

- **`Mesh2D`** holds caller-owned `Vertices []math2d.Vec2`, normalized `[0, 1]` `UVs []math2d.Vec2` (scaled by `meshTextureSize` at draw time, or mapped onto `whiteMeshTexture()` when untextured), optional `Colors []core.Color`, `Indices []uint16`, `Texture core.ImageSource`, standard TRS (`X`, `Y`, `OriginX`, `OriginY`, `Rotation`, `ScaleX`, `ScaleY`), `Alpha`, `Tint`, `Blend`, `Mask`, and `Z`. `Draw(d)` reuses an internal `[]core.CanvasVertex` scratch buffer to submit 1 `DrawVertices` call with zero steady-state allocations when callers mutate `Vertices` in place. Out-of-range indices, trailing indices past a multiple of 3, and non-finite coordinates are skipped safely.
- **`MeshPlane`** embeds `Mesh2D` and builds a `(Cols+1) × (Rows+1)` uniform grid with `Cols × Rows × 2` indexed triangles and uniform `[0, 1]` UVs, exposing `VertexAt(col, row)` for zero-alloc in-place deformation and `ResetVertices()` to restore the undeformed grid.
- **`MeshRope`** builds a mutable spine-driven ribbon with miter-clamped perpendicular normals (clamped at 2x half-width, falling back cleanly to the incoming normal on 180-degree foldbacks without `NaN`), optional per-point `Widths` and `Colors`, `LineTextureStretch` or arc-length `LineTextureTile` UVs with `TextureOffset` scrolling, and reused internal scratch buffers for zero steady-state allocations per frame.

### Multi-hole `Polygon` ear clipping (`pkg/sprite/triangulate.go`, `pkg/sprite/polygon.go`)

- `triangulatePolygonWithHoles` cleans the outer contour (normalized CW in Y-down coordinates, `signedArea2 > 0`) and each valid hole (normalized CCW, `signedArea2 < 0`), skips degenerate (`< 3` vertices, non-finite, zero-area) and wholly external holes, caps total vertices at `maxMeshPoints`, and sorts holes by rightmost vertex `X` descending (tie-break `Y` ascending).
- Each hole is bridged into the active doubly-linked `earNode` ring via Eberly's `+X` ray intersection from its rightmost vertex `M` plus triangle `(M, I, P)` reflex-vertex visibility refinement and `locallyInsideCW` pinch-sector selection, then ear-clipped with the existing bounded multi-pass clipper. `Polygon.Invert` keeps its exact single-contour behavior.
- `Polygon.Contains` and `sceneformat.polygonContainsPoint` exclude points strictly inside any valid hole so `BuiltScene.HitTest` / `HitTestAll` never pick through cutouts.

### Dashed, UV-scrolled, and anti-aliased `Line` (`pkg/sprite/line.go`)

- **`Dash` & `DashOffset`**: splits open and closed polylines along cumulative arc length into dash runs that retain exact original arc-length spans per segment, keeping `WidthCurve`, `Gradient`, and `Texture` anchored to the original curve. Closed loops whose trailing and leading dashes meet at distance `0 / totalLen` merge at vertex `0` for a clean corner joint; patterns exceeding `maxLineDashes` (`4096`) fall back to solid strokes so tiny dash lengths cannot hang or OOM.
- **`TextureOffset`**: wraps the offset modulo `tileLen` (in `LineTextureTile`) or `totalLen` (in `LineTextureStretch` when non-zero) and splits at wrapped tile seams so every vertex's `TexCoord.X` stays within `[0, texW]` across arbitrary positive and negative scrolling offsets.
- **`Antialiased`**: emits all core stroke triangles first (`coreVerts`), computes `Bounds()` exclusively from `vertices[:coreVerts]`, and appends a 1-point outer feather strip whose outer vertices use `transparentEdgeColor(col)` (preserving RGB with alpha `0`, avoiding `core.Color(0)` which `DrawVertices` interprets as opaque white) inside the same `DrawVertices` call. `Line.Contains` and `sceneformat.lineContainsPoint` test only `vertices[:coreVerts]`, preventing alpha-0 fringe triangles from inflating hit targets.

### Scene format and schemas (`pkg/sceneformat/`)

- `Line2DComponent()` adds `dash` (`FieldFloatList`), `dashOffset` (`FieldFloat`), `textureOffset` (`FieldFloat`), and `antialiased` (`FieldBool`); `Polygon2DComponent()` adds `holes` (`FieldPointRings`).
- `checkMesh2DCrossFields` and `resolveMesh2DComponent` refuse negative/non-finite/all-zero `dash` patterns, `dash` slices longer than 128 entries, hole rings with fewer than 3 vertices, and total polygon+hole vertex counts above 16,384. `canonicalComponentMap` formats `dash` as compact flow YAML (`[20, 20]`) and `holes` as one compact flow ring per line for deterministic round-trips.

## Alternatives considered

### Separate `DrawVertices` pass for `Line.Antialiased` fringe

Rendering the 1-point AA feather strip in a second `DrawVertices` call would avoid splitting `coreVerts` from trailing fringe vertices inside one buffer. Rejected because Issue #4323 requires a single `DrawVertices` submission per line, and keeping core triangles in `vertices[:coreVerts]` followed by AA triangles in `vertices[coreVerts:]` preserves single-draw batching while keeping `Bounds()` and `Contains()` exact.

### Reusing `FieldStringList` for `line2d.dash` and `polygon2d.holes`

Encoding dash numbers or nested hole rings as formatted strings (like `gradient`) would avoid adding `FieldFloatList` and `FieldPointRings` to `sceneformat.FieldKind`. Rejected because YAML authors and JSON Schema validators expect native numeric arrays (`dash: [12, 6]`) and nested coordinate rings (`holes: [[[20, 20], ...]]`), matching `points: [[x, y], ...]` and `graphics2d`'s typed YAML style.

## Consequences

- **Benefits**: games gain zero-allocation deformable 2D meshes (`Mesh2D`, `MeshPlane`, `MeshRope`), multi-hole solid/gradient/textured polygons, and dashed, UV-scrolling, anti-aliased polylines in both Go and `sceneformat` YAML with exact hit-test parity.
- **Costs**: `sceneformat.FieldKind` gains two new kinds (`FieldFloatList`, `FieldPointRings`) that fall back to the default control in the editor inspector until dedicated list/ring drawers are added in a follow-up; `Line.Antialiased: true` roughly triples vertex count on straight segments due to the two 1-point outer feather strips (capped by `maxMeshVertices`).
- **Verification**: covered by `pkg/sprite/mesh2d_test.go`, `pkg/sprite/mesh_internal_test.go`, `pkg/sceneformat/mesh2d_test.go`, `pkg/sceneformat/schema_test.go`, `tools/gameschema -check`, `GOOS=js GOARCH=wasm` build, `staticcheck`, and `tools/changelog check`.
