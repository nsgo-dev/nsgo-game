# Agent Note: Path-traced fur follows castShadow and its strands' root normals

Status: implemented

## Problem

`lightbake.RenderCamera` traced fur (#3816) as ordinary double-sided triangles. Two things differed from `scenemodel.Renderer`, which draws fur in `pkg/scenemodel/renderer_fur.go`:

- `castShadow` was ignored. Fur with `castShadow: off` still blocked shadow rays, and fur with `castShadow: only`, which the rasterizer draws into its shadow passes and not its main pass, was drawn as visible fur.
- The shading normal was the tracer's generic one: `Intersect` flips the interpolated normal of a double-sided triangle hit from behind, and `cameraRadiance` falls back to the face normal when the shading normal faces away from the view. A ribbon's interpolated normal is its strand's root normal, and the rasterizer shades fur with `PBRParams.W = 0`, which never flips or replaces it. A strand whose root faces away from the camera was therefore lit through its camera-facing ribbon: on a furry ball lit from the camera, the fur past the silhouette reflected 334 in the trace against 182 rasterized.

## Decision

- `Material` carries two unexported fields set only by `furRibbons`: `strand`, which marks fur ribbons, and `shadow`, the fur's `render3d.ShadowMode`. Its zero value is `ShadowOn`, so every other mesh keeps casting shadows as before.
- `renderSceneCamera` turns `shadow` into two `bvhTriangle` flags: `noShadow` (`!CastsShadow()`), which `Occluded` passes through, and `shadowOnly` (`!DrawsMain()`), which `Intersect` passes through. Shadow-only fur stays in the BVH, so its shadow is traced exactly, while camera, reflected and bounced rays never hit it.
- With bounces, area lights and emissive surfaces reach a surface twice, by `directLight`'s light sampling through `Occluded` and by the directions its BSDF samples, and `cameraRadiance` weights the two by the power heuristic. Both estimates must see the same occluders, or the sum is biased: with the emitters a sampled ray reaches found through `Intersect`, a floor under an area light kept about a third of the shadow-only fur's shadow, and fur that casts no shadow still shaded it. So when the BVH holds any `noShadow` or `shadowOnly` triangle (`BVH.shadowFlagged`), a ray sampled from a lobe finds its emitters through `BVH.intersectShadow`, the closest hit `Occluded` would see (`emittersAlong`), and the path goes on to the `Intersect` hit without counting its emission again. Scenes without such fur keep the single traversal.
- In `cameraRadiance`, a hit on a `strand` material undoes `Intersect`'s back-face flip and uses the root normal as both the shading and the face normal. A strand whose root faces away from the view or a light gets no light from it, and lights are gated by the root normal rather than by the ribbon's face, as in the rasterizer.

## Alternatives considered

- Leave shadow-only fur out of the scene: simpler, but its shadow then disappears, while the rasterizer draws it.
- Skip shadow-only hits in `cameraRadiance` by continuing the ray, as effect layers do: no BVH flag, but every camera, reflected and bounced ray through the fur would pay a second traversal, and probe and bake code that calls `Intersect` would still see the triangles.
- Add a `strand` flag to `bvhTriangle` and skip the flip inside `Intersect`: keeps the hit's normal right for every caller, but only `cameraRadiance` shades fur, and the material flag already reaches it through `hit.MatIdx`, so undoing the flip there keeps `Intersect` generic.

- Make every ray after the first vertex see the scene as shadow rays do: one traversal, but fur that casts no shadow would vanish from mirrors and refractions, and shadow-only fur would show in them.
- Drop MIS for paths that cross flagged triangles: unbiased, but needs the crossing known before weighting, which is the same second traversal, and loses MIS's noise reduction there.

## Consequences

- `castShadow: off` and `only` fur match the rasterizer in the trace; `on` and `double_sided` are unchanged.
- Strands whose root faces away from the camera are darker than before and match the rasterizer: in `TestRenderCameraFurLitThroughRootNormal` the fur past a ball's silhouette reflects 189 traced against 182 rasterized. Since the rasterizer [clamps N·V](2026-12-21-raster-shading-normal-facing-away-4121.md), a strand whose root faces away from the camera but toward a light is lit there and not in the trace.
- Fur on the far side of a root normal gathers no bounced light either, since BSDF sampling needs `n·v > 0`; the rasterizer's image-based lighting still reaches it, so fur in a scene lit mostly by the sky can be darker in the trace.
- Light bounced off other surfaces is not light sampled, so the path's own visibility carries it: fur that casts no shadow still reflects and blocks it as visible geometry, and shadow-only fur does neither. Emitters a sampled ray reaches through an effect surface are no longer composited through it in scenes with such fur, matching `Occluded`, which passes effects.
- Other meshes still ignore their own `castShadow` in `RenderCamera`; `Material.shadow` is the hook for that if it is ever needed.
- Testing: `TestRenderCameraFurCastShadow` checks, for `on`, `off` and `only`, whether the floor beside a box's shadow is shaded by the fur and whether camera rays see the strands; `TestRenderCameraFurLitThroughRootNormal` compares the light the fur past a ball's silhouette reflects with the rasterizer's. `TestRenderCameraFurCastShadowAreaLightBounces` renders the floor beside a furry box under an area light with one bounce: shadow-only fur must shade it as much as fur casting shadows (3.064 against 3.069; 3.376 before), and fur casting none about as much as no fur (3.806 against 3.717; 3.493 before). All fail without the change.
