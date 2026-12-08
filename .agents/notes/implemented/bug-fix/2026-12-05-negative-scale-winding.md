# Agent Note: Negative-scale objects use clockwise-front-face pipelines

Status: implemented

## Problem

The scene format documents mirroring by negative scale (`ScaleX`, `ScaleY` and `ScaleZ` in `pkg/sceneformat/format.go`), but `scenemodel.Renderer` created every mesh and lightmap pipeline with `gpu.FrontCCW` and keyed them only on the material's double-sided and blend bits, and `render3d`'s directional, spot and point shadow maps had one culling depth pipeline each. A world matrix with a negative determinant reverses the screen-space winding of every triangle, so a primitive, CSG root or glTF model at `scaleX: -1` culled its near faces and drew its far ones inside-out, a double-sided material flipped its normals the wrong way (the fragment stage trusts `front_facing`), a lightmapped mirrored plane vanished, and a mirrored caster wrote its far faces into the shadow map (#3202). CSG children inside a combiner were already right because `csg.Solid.Transform` reverses winding itself.

## Decision

The winding follows the sign of each draw's world-matrix determinant, computed every `Prepare` so a scale changed at run time or by a cutscene takes effect on the next frame.

- `scenemodel.Renderer` sets `mirroredPipeline` (8) in a part's `render3d.DrawItem.PipelineID`, on top of its `DrawPipeline` ID (0 to 3 lit, 4 to 7 unlit; see [per-material unlit rendering](../feature/2026-12-06-scenemodel-unlit-materials-3216.md)), when `world.Mat3().Det() < 0`. `pipes` holds sixteen entries (entries 8 to 15 are the `gpu.FrontCW` variants of 0 to 7), while `lmPipes` holds eight entries for lit PBR lightmaps (`lmMirroredPipeline` = 4, entries 4 to 7 are `gpu.FrontCW`). Because the variant also flips `front_facing`, the shader's double-sided normal flip is correct with no shader change.
- The variants are made by `ensureMirroredPipelines` the first time a prepared plan holds a mirrored part, for the current shading and, when lightmap pipelines exist, for the lightmap ones (`render3d.PBRLightmapPipelineOptions.Mirrored`). `SetShading` makes them for the new shading when the other shading already has them, because `Draw` may record the last plan before the next `Prepare`. A scene with no mirrored part never makes them.
- `render3d.DirectionalShadowMap`, `SpotShadowMap` and `PointShadowMap` test the determinant of the caster's model matrix in `DrawCasterWithMode` themselves and draw a mirrored caster with a `gpu.FrontCW` copy of the culling depth pipeline (`mirroredCasterPipeline`, `casterPipeline` in `pkg/render3d/shadow.go`), made on the first mirrored caster under the scope the map was created with. A map created with `gpu.CullNone` and a `ShadowDoubleSided` caster need no copy. Every caller of the shadow maps gets the fix, not only `scenemodel`.

`DrawPipeline` and `Built.AppendDrawItems` return 0 to 7 without the mirrored bit: the mirrored bit is the `Renderer`'s own pipeline selection, and a game's own renderer reading `AppendDrawItems` chooses its pipelines itself.

## Alternatives considered

- Flip the cull mode instead of the front face (`CullFront` for a mirrored part): equivalent for culling, but `front_facing` stays inverted, so the double-sided normal flip in `fs_main` and the lightmap shader would still light the wrong side; switching the front face fixes both.
- Reverse the index order of mirrored meshes on upload, as `csg.Solid.Transform` does: meshes are shared between objects, so a mirrored and an unmirrored instance of the same model would need two uploads, and a run-time scale change would mean re-uploading; selecting a pipeline per draw costs nothing.
- Create the mirrored pipelines eagerly in `NewRenderer` and in each shadow map's constructor, as the double-sided shadow pipeline is: simpler, but every scene would pay four more PBR pipeline compilations per shading for a feature most scenes do not use.
- Add an explicit mirrored flag to `DrawCasterWithMode` for the caller to pass: every caller would have to repeat the determinant test, and existing callers would stay wrong; the shadow map already receives the model matrix.

## Consequences

Mirrored primitives, CSG objects, models and model nodes draw, light, take baked lightmaps and cast directional, spot and point shadows like their unmirrored counterparts, and mirroring on two axes (positive determinant) draws through the ordinary pipelines. The first frame with a mirrored part compiles four more pipelines (and four lightmap ones when lightmaps exist), a small hitch that `RendererOptions.PrecompileUnlit`-style warm-up does not cover. `render3d.CascadedShadowMap`, terrain and foliage instancing are not covered: terrain is not scaled per object, and the others are drawn outside these paths. Skinned parts also count their joints' mirror ([skinned mirror winding](2026-12-08-skinned-mirror-winding.md)).

## Testing

`pkg/scenemodel/mirror_test.go` renders a box mirrored in X and in X and Z, as a primitive, a CSG root and a double-sided primitive, under a shadow-casting directional, spot and point light, and compares each with the unmirrored box (a unit box is symmetric, so the images must match); renders the test crate model and its `Lid` node at `scaleX: -1` against the left-right flip of the unmirrored render; renders a lightmapped floor at `scaleX: -4` against `scaleX: 4`; and keeps the #3202 scene as the golden `testdata/golden/mirror_winding.png`. Before the fix every single-axis case differs by hundreds to thousands of pixels. `TestMirroredPartsSelectTheClockwisePipelines` in `internal_test.go` checks the pipeline selection, that no variant is made without a mirrored part, the switch on a run-time scale change and the unlit variants made by `SetShading`.
