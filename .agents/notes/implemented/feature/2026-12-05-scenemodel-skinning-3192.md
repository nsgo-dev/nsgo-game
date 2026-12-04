# Agent Note: scenemodel skins glTF models through their joint nodes

Status: implemented

## Problem

`scenemodel.Build` turned every glTF node into a `scene3d.Node`, joints included, but drew skinned meshes rigidly at their own node, so moving a joint node changed nothing on screen and every rigged character in a scene file rendered in its bind pose (#3192). Scene files are rendered headless on NSGo's software GPU (kiln), so the fix has to hold there, in shadows, and for objects added with `Renderer.Add`.

## Decision

Build keeps the skin data and the scene graph stays the pose's only source:

- A glTF node with a skin builds its triangle primitives with `Part.Skin` (`*PartSkin`: `JOINTS_0` and normalized `WEIGHTS_0` per mesh vertex, expanded per corner when the primitive is flat-shaded). Its drawable gets `Drawable.Skin` (`*Skin`: the joint nodes in skin order, their glTF node indices and inverse bind matrices), shared by every drawable of the model that names the same glTF skin. Skins are bound after the whole model is built (`gltfObject.bindSkins`), because joints can be built after the meshes they deform. A skin with a joint the object did not build (a `modelNode` subtree) is dropped and the mesh draws rigidly, as before; Build does not fail.
- The data lives on `Part`/`Drawable`, not in the renderer, so skinning text-authored objects (#3258) only has to fill `Part.Skin` and `Drawable.Skin`; nothing about the source is glTF-specific except the builder.
- Posing is setting `Local` on joint nodes. `Skin.ApplyPose` writes an `anim3d.Pose` (indexed by glTF node, as `anim3d.Player.Pose` and `anim3d.NewRig` are) to the joints; `Skin.JointMatrices(dst, at)` gives inverse(at world) * joint world * inverse bind, which places the mesh by its joints alone (glTF 2.0 §3.7.3.3) while it is still drawn at its own node.
- `Renderer` skins on the CPU (`renderer_skin.go`). Each skinned part owns its mesh slot (`meshResKey.skinned`), and `prepare` re-skins it with `render3d.SkinVertex` only when the joint matrices changed and rewrites that mesh's vertex buffer. Every pass that draws the mesh (lit, unlit, linear, fogged, the directional, spot and point shadow passes, frame capture) therefore draws the same pose with the pipelines it already uses, and the draw item's bounds are the posed vertices' exact box, so a moved limb is not culled.

## Alternatives considered

- GPU skinning as the issue proposed (`UploadSkinnedMesh`, one `GPUSkinPalette` per drawable, pipeline variants built with a skin layout). Its strength is per-frame cost for many high-vertex characters. It was not taken for this change because: render3d's directional, spot and point shadow maps only draw `GPUMesh` casters, so skinned shadows would need three new skinned caster pipelines in render3d; the scene shader already uses all four bind groups WebGL 2 guarantees, so the palette would need its own binding in the per-draw group and six more shader variants (lit, linear, unlit, each with a uniform-buffer fallback); and render3d's `SkinLayout` cannot be combined with fog. On the software GPU kiln uses, the vertex stage runs on the CPU anyway, so GPU skinning saves nothing there. The data model above does not change if a later change moves the main pass to GPU skinning; that change also has to bring skinned shadow casters.
- Writing posed bounds back into the node's `LocalBounds` every frame. The renderer does not write to the scene graph; `LocalBounds` keep the skinned bind pose computed at build, which picking uses.

## Consequences

Skinned models draw in their bind pose (equal to the old rigid draw for well-formed models) and follow their joint nodes; unskinned parts keep their shared meshes, pipelines and goldens. Skinning costs one pass over a part's vertices on frames where its joints moved, plus one vertex buffer write; parts whose joints did not move cost one joint-matrix comparison. A skinned part has no LODs and its mesh is not shared between instances. `Built.AppendDrawItems` and `LocalBounds` describe the bind pose. Driving joints from glTF clips in a scene file or a cutscene track is #3193.

Tests in `pkg/scenemodel/skin_test.go` use the Khronos RiggedSimple sample: bind pose equals the rigid draw, a rotated joint and a sampled clip match goldens, the shadow follows the pose, culling uses the posed bounds, a runtime-added object is skinned, and the NoGPUCompute profile matches the full one.
