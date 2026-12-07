# Agent Note: Envelope skinning on glTF models and skinned COLOR_0 rendering

Status: implemented

## Problem

Scene automatic envelope skinning ([scene envelope skinning](2026-12-06-scene-envelope-skinning.md)) refused `skin` on objects declaring `model` (`pkg/sceneformat/format.go`), leaving CSG `shape: mesh` as the only path for organic GLB assets — which dropped all primitive materials and `COLOR_0` vertex colors and pushed meshes through CSG solid conversion. In addition, `scenemodel.Renderer` skipped `COLOR_0` vertex colors on skinned parts (`drawsVertexColors` required `p.Skin == nil`, see [glTF COLOR_0 rendering](2026-12-06-scenemodel-gltf-vertex-colors-3195.md)), so vertex-colored sculpted GLBs would render white once skinned (#3599).

## Decision

1. **Format & static checks (`pkg/sceneformat`, `pkg/tooling/assetcheck`)**: Version 4 scenes allow `ObjectDoc.Skin` on `model` objects (including `modelMesh` and `modelNode` selections) in addition to `mesh` and root `csg`, keeping `gridMap`, `terrain`, and CSG-combiner child rejections unchanged. Both `scenemodel.Build` and `assetcheck` refuse a `model`, `modelMesh`, or `modelNode` subtree that already defines a glTF skin or `JOINTS_0`/`WEIGHTS_0` attributes with an explicit error at the object's `skin` field (while allowing an unskinned `modelMesh` or `modelNode` picked from a file that also contains a separate skinned mesh).
2. **Per-copy drawable consolidation and hierarchical rest baking (`pkg/scenemodel/envelope_skin.go`, `pkg/scenemodel/build.go`)**: When an object with `ObjectDoc.Skin` builds drawables from a glTF model (possibly across multiple child glTF nodes), `queueEnvelopeSkins` consolidates each object (or each `array` copy) into a single `Drawable` on its root node, clears stale `AttachmentKey` and `LocalBounds` on the child glTF nodes, and records each part's source `*scene3d.Node` in `pendingEnvelopeSkin.partNodes`. `buildEnvelopeSkin` then bakes each part using its own glTF node's world matrix (handling per-part inverse-transpose normals, negative-determinant mirrored winding and authored `TANGENT` handedness, and optional `MorphMesh` targets), computes a single `autoEnvelopeRadius` over the union rest bounds, preserves every part's `Material`, textures, and `VertexColors`, and calls `Skin.SyncNodeBounds(nil)` once finalized.
3. **Skinned `COLOR_0` rendering (`pkg/scenemodel/normalmap.go`, `pkg/scenemodel/renderer_skin.go`)**: `drawsVertexColors` drops the `p.Skin == nil` exclusion so skinned parts with `Part.VertexColors` upload through `GPUColoredMesh` (plus `GPUMesh` when shadow maps or SSR need 32-byte geometry). `poseSkinnedPart` rewrites `sm.colored.VertexBuffer()` with `render3d.ColoredMesh.AppendVertexData` whenever the pose changes, alongside `sm.gpu` and `sm.outlineGPU`.

## Alternatives considered

- **Silently replacing an existing glTF skin with envelope weights**: could let authors re-skin rigged GLBs without an intermediate export, but hides accidental double-skinning and discards authored glTF weight maps silently. Refusing glTF-skinned models (or skinned `modelMesh`/`modelNode` selections) with a located error makes the conflict explicit and still allows selecting unskinned meshes/nodes from mixed files.
- **Emitting one `Skin` per child glTF node instead of consolidating onto the object node**: avoids merging drawables, but fragments one scene object into multiple `Built.Skins` entries with separate auto-radii and leaves picking bounds split across child nodes instead of `Built.Objects[id]`. Consolidating per copy keeps one `Skin` and one `Drawable` per skinned object while still baking each glTF node's exact rest world transform.
- **Enabling `COLOR_0` only for `WorldSpace` envelope skins and leaving glTF skins uncolored**: would keep the old #3195 test unchanged, but `poseSkinnedPart` already owns the exact CPU-skinned vertex positions and normals for both glTF and envelope skins, so updating `sm.colored` uniformly fixes vertex-colored glTF characters at the same time with zero extra branching.

## Consequences

- Sculpted or multi-material GLBs with textures and `COLOR_0` vertex colors can be rigged directly from YAML scenes with `model` (or `modelMesh`/`modelNode`) + `skin`, render pixel-identically to the unskinned model at rest pose, and deform with shadows, culling, and picking intact.
- Both envelope-skinned and glTF-skinned primitives with `COLOR_0` now render their vertex colors in `scenemodel.Renderer`; scenes without `COLOR_0` keep their unchanged 32-byte pipelines and vertex buffers.
- Skinned models carrying a glTF skin fail fast at `Build` and `game check` instead of silently mixing or dropping glTF weights.
