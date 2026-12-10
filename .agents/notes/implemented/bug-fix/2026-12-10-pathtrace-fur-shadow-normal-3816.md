# Agent Note: Path-traced fur follows castShadow and its strands' root normals

Status: implemented

## Problem

`lightbake.RenderCamera` traced fur (#3816) as ordinary double-sided triangles. Two things differed from `scenemodel.Renderer`, which draws fur in `pkg/scenemodel/renderer_fur.go`:

- `castShadow` was ignored. Fur with `castShadow: off` still blocked shadow rays, and fur with `castShadow: only`, which the rasterizer draws into its shadow passes and not its main pass, was drawn as visible fur.
- The shading normal was the tracer's generic one: `Intersect` flips the interpolated normal of a double-sided triangle hit from behind, and `cameraRadiance` falls back to the face normal when the shading normal faces away from the view. A ribbon's interpolated normal is its strand's root normal, and the rasterizer shades fur with `PBRParams.W = 0`, which never flips or replaces it. A strand whose root faces away from the camera was therefore lit through its camera-facing ribbon: on a furry ball lit from the camera, the fur past the silhouette reflected 334 in the trace against 182 rasterized.

## Decision

- `Material` carries two unexported fields set only by `furRibbons`: `strand`, which marks fur ribbons, and `shadow`, the fur's `render3d.ShadowMode`. Its zero value is `ShadowOn`, so every other mesh keeps casting shadows as before.
- `renderSceneCamera` turns `shadow` into two `bvhTriangle` flags: `noShadow` (`!CastsShadow()`), which `Occluded` passes through, and `shadowOnly` (`!DrawsMain()`), which `Intersect` passes through. Shadow-only fur stays in the BVH, so its shadow is traced exactly, while camera, reflected and bounced rays never hit it.
- In `cameraRadiance`, a hit on a `strand` material undoes `Intersect`'s back-face flip and uses the root normal as both the shading and the face normal. A strand whose root faces away from the view or a light gets no light from it, and lights are gated by the root normal rather than by the ribbon's face, as in the rasterizer.

## Alternatives considered

- Leave shadow-only fur out of the scene: simpler, but its shadow then disappears, while the rasterizer draws it.
- Skip shadow-only hits in `cameraRadiance` by continuing the ray, as effect layers do: no BVH flag, but every camera, reflected and bounced ray through the fur would pay a second traversal, and probe and bake code that calls `Intersect` would still see the triangles.
- Add a `strand` flag to `bvhTriangle` and skip the flip inside `Intersect`: keeps the hit's normal right for every caller, but only `cameraRadiance` shades fur, and the material flag already reaches it through `hit.MatIdx`, so undoing the flip there keeps `Intersect` generic.

## Consequences

- `castShadow: off` and `only` fur match the rasterizer in the trace; `on` and `double_sided` are unchanged.
- Strands whose root faces away from the camera are darker than before and match the rasterizer: in `TestRenderCameraFurLitThroughRootNormal` the fur past a ball's silhouette reflects 189 traced against 182 rasterized.
- Fur on the far side of a root normal gathers no bounced light either, since BSDF sampling needs `n·v > 0`; the rasterizer's image-based lighting still reaches it, so fur in a scene lit mostly by the sky can be darker in the trace.
- Other meshes still ignore their own `castShadow` in `RenderCamera`; `Material.shadow` is the hook for that if it is ever needed.
- Testing: `TestRenderCameraFurCastShadow` checks, for `on`, `off` and `only`, whether the floor beside a box's shadow is shaded by the fur and whether camera rays see the strands; `TestRenderCameraFurLitThroughRootNormal` compares the light the fur past a ball's silhouette reflects with the rasterizer's. Both fail without the change.
