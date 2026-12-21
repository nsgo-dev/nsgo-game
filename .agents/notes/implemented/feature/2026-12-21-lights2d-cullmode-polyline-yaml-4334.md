# Agent Note: One-Sided Occluder CullMode, Open Polylines, Light TextureOffset, Layer/Z Ranges, and YAML lighting2d

Status: implemented

## Problem

`pkg/lights2d`, `pkg/scene`, and `pkg/sceneformat` lacked five 2D lighting authoring controls needed for top-down and side-view games (#4334):

1. All occluder edges were double-sided, so solid wall occluders shadowed their own light-facing surface instead of letting the front face receive light while the back edges cast shadows behind the wall.
2. Polygon occluders unconditionally closed `(n-1 -> 0)` for `len(Vertices) >= 3`, preventing open polyline occluders (fences, curtains) in both Go and `occluder2d` YAML.
3. Cookie textures on `lights2d.Light` were always centered at the shadow-casting origin `(X, Y)`, preventing offset flashlight/lamp beams.
4. Neither `Light` nor `DirectionalLight` supported layer-order or Z range bounds, forcing depth isolation onto scarce 32-bit `ItemMask` bits.
5. `SceneDoc` only exposed `ambientColor` and always constructed `lights2d.Scene` in default `Overlay` mode at `BufferScale: 1`, so `Multiply` lightmaps, downscaled buffers, and `LightComposite` could not be authored in `.scene.yaml`.

## Decision

### One-sided `CullMode` and open polylines (`pkg/lights2d`)

- Add `CullMode` (`CullDisabled`, `CullClockwise`, `CullCounterClockwise`) and `Open bool` to `lights2d.Occluder`, plus `PolylineOccluder(vertices ...core.Point)`.
- In Y-down screen coordinates (`+X` right, `+Y` down), evaluate `cross = (A.x - ox)*(B.y - oy) - (A.y - oy)*(B.x - ox)` for point/spot lights and its directional limit `dirCross = (B.y - A.y)*dx - (B.x - A.x)*dy` for directional lights:
  - `CullClockwise` culls segments with `cross >= -eps` (clockwise triangle `(L, A, B)`).
  - `CullCounterClockwise` culls segments with `cross <= eps` (counter-clockwise triangle `(L, A, B)`), which illuminates the front face and interior of a clockwise-wound `RectOccluder` while its back edges cast the shadow behind it.
- Enforce `CullMode` and `Open` consistently across `VisibilityPolygon`, `Visible`/`visibleSegments`, `directionalVisible`, `EvaluateAt`/`EvaluateAtRange`, `drawShadowQuads`, `buildPolarShadowRow`, `buildDirectionalShadowData`, `NormalSprite` (CPU and GPU shadow atlas), `BuildOccluderSDF` (open polylines stay unsigned), and all offscreen/cache hashes.

### `Light.TextureOffset`

- Add `TextureOffset core.Point` to `lights2d.Light`, applied in light-local coordinates (rotated by `ConeAngle` into world space) across `drawTexturedLight`, GPU `pointLightShadowKageSource` (`CookieOffset` uniform), and CPU `drawPointLightFilteredCPU`, while shadows remain cast from `(X, Y)`.
- Guard non-finite components to `0` and expand `Light.effectiveReach()` by `(|tx| + w/2, |ty| + h/2)` so culling, visibility polygons, and polar shadow maps cover offset cookies at any rotation.

### Zero-value-safe layer and Z range bounds (`pkg/lights2d`, `pkg/scene`, `pkg/sceneformat`)

- Add optional `*int` fields `RangeLayerMin`, `RangeLayerMax`, `RangeZMin`, `RangeZMax` (plus `MatchesLayer`, `MatchesZ`, `MatchesRange`, `SetLayerRange`, `SetZRange`) on both `lights2d.Light` and `lights2d.DirectionalLight`, so `nil` means unbounded and `0` or negative integers are valid bounds.
- Add `RangeFilter`, `DrawMaskRange`, `EvaluateAtRange`, `WithRange` (scoping `Draw`, `DrawMask`, `EvaluateAt`/`EvaluateAtMask`, and `NormalSprite` CPU/GPU shading), and `HasLayerRangeBounds`/`HasZRangeBounds`/`HasRangeBounds` on `lights2d.Scene`, incorporating active range state into offscreen buffer IDs and content hashes.
- Because `pkg/scene` is Stable and must not import Experimental `pkg/lights2d` or break `DrawLit`, keep `Scene.DrawLit` unchanged and add `LitRange` + `Scene.DrawLitRange(d, splitZ, drawLight)` to partition lit world layers by `(Mask, Order)` and optional ascending item/sprite `Z` slices. Layers with active `Layer.Filters` are captured once as a single composite (never split across multiple `FilterStack` calls in the same frame), and batches with active `Batch.Filters` stay intact at `Item.Z`.
- In `pkg/sceneformat`, add `BuiltScene.DrawLayersLitRange` (used automatically by `BuiltScene.Draw` when any light sets layer or Z bounds) while keeping `BuiltScene.DrawLayersLit`'s signature unchanged and automatically splitting by `Layer.Order` + `Lights2D.WithRange` when layer bounds are present so existing callers (including the editor preview) enforce layer bounds without signature churn. Isolated lit-run offscreen IDs preserve the top 4-bit namespace prefix (`(1<<62)|(1<<60)` in `pkg/scene`, `(1<<62)|(1<<61)` in `pkg/sceneformat`).

### YAML `sceneformat` extensions

- Add optional `SceneDoc.Lighting2D *Lighting2DDoc` (`mode: overlay | multiply`, `bufferScale` in `(0, 2]`, `lightComposite: lighter | screen | sourceOver`), wired through `Validate`, `Clone`, `Resolve`, `Merge`, `ApplyConflictField`, `PartitionScene`, `BuildLights2D`, `ensureLights2D` (resetting recycled `lights2DSpare` structs cleanly), and `SyncLights2D`.
- Track `BuiltScene.appliedLighting2D` so `SyncLights2D` preserves runtime Go overrides when `Doc.Lighting2D` is unchanged (as established by [Explicit SourceOver Light Composite on lights2d.Scene](2026-11-25-lights2d-set-light-composite.md)) while applying edits when `Doc.Lighting2D` itself changes.
- Extend `occluder2d` (version 2) with `shape: "polyline"`, `closed` (default `true`, rejecting `polyline` with `closed: true` and `rect`/`tilemap` with `closed: false`), and `cullMode` (flipping `CullClockwise <-> CullCounterClockwise` when building world occluders under mirrored `det < 0` transforms on `rect`/`polygon`/`polyline` so the authored lit face is preserved); extend `light2d` (version 2) with `textureOffsetX`, `textureOffsetY`, `rangeLayerMin`, `rangeLayerMax`, `rangeZMin`, and `rangeZMax` (checking presence on the raw YAML map so omitted fields stay `nil`, and validating `min <= max` when both are set).

## Alternatives considered

### Sentinel integers (e.g. `math.MinInt` / `0`) instead of `*int` for range bounds

Using plain `int` fields would either treat `0` as "unset" (breaking layer order `0` and `Z == 0`) or require callers to initialize every `Light` with `math.MinInt`/`math.MaxInt` sentinels (breaking zero-value `Light{}` literals). Separate `HasLayerRange bool` flags cannot express one-sided bounds cleanly without four booleans. Pointer fields `*int` keep zero-value literals unbounded, treat `0` and negatives uniformly, and support independent lower/upper bounds cleanly.

### Changing `scene.Scene.DrawLit` or importing `pkg/lights2d` from `pkg/scene`

Modifying `DrawLit`'s callback signature or importing `pkg/lights2d` into `pkg/scene` would violate the Stable package contract (`TestStabilityTable` and `apidiff`). Adding `Scene.DrawLitRange` with a package-local `LitRange` struct preserves full backward compatibility and package isolation.

### Overwriting Go `Lights2D` overrides unconditionally in `SyncLights2D`

Always resetting `Mode`/`BufferScale`/`LightComposite` from `Doc.Lighting2D` in `SyncLights2D` would break existing callers and tests (`TestSyncLights2DPreservesLightComposite`) that opt into `Multiply` or `SetLightComposite` in Go on scenes without a `lighting2d` YAML block. Diffing `Doc.Lighting2D` against `appliedLighting2D` satisfies both runtime Go overrides and live YAML edits.

## Consequences

- **Benefits**: Top-down and platformer games can light wall faces without self-shadowing, author thin open polylines, offset flashlight cookie beams independently of shadow emitters, isolate lights by layer/Z without spending `ItemMask` bits, and declare `Multiply` lightmaps and buffer scaling directly in `.scene.yaml`.
- **Costs**: Z-sliced lighting (`splitZ: true`) issues one isolated offscreen pass per distinct Z value within a lit world layer when Z bounds are active; scenes without range bounds take the original zero-overhead path.
- **Verification**: Covered by unit and windowless pixel-readback tests across `pkg/lights2d/cull_polyline_offset_range_test.go`, `pkg/scene/lightmask_test.go`, and `pkg/sceneformat/lights2d_test.go`, plus `tools/gameschema`, `tools/changelog`, `staticcheck`, wasm build, `internal/repocheck`, and agent-note verification scripts.
