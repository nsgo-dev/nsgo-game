# Agent Note: Render vertex colors on skinned parts in scenemodel

Status: implemented

## Problem

`scenemodel.Build` kept glTF `COLOR_0` linear RGBA vertex colors on `Part.VertexColors` for skinned primitives, and `envelope_skin.go` copied and winding-flipped `Part.VertexColors` when baking envelope-skinned objects, but `drawsVertexColors` in `pkg/scenemodel/normalmap.go` required `p.Skin == nil`. Because `Renderer.poseSkinnedPart` only rewrote the 32-byte `sharedMesh.gpu` vertex buffer, skinned glTF characters and envelope-skinned objects with vertex colors rendered using only their material base color (#3600).

## Decision

Skinned parts with `Part.VertexColors` reuse `scenemodel.Renderer`'s existing CPU-skinning path and 48-byte `render3d.ColoredVertexLayout` pipelines rather than introducing a colored GPU-skinned vertex layout:

- `drawsVertexColors(p)` drops the `p.Skin == nil` exclusion, returning `true` for any rigid or skinned part with non-empty `VertexColors` that is neither transmissive nor using a custom shader.
- `registerBuilt` already passes `p.VertexColors` and `partColored` to `acquireMesh` under the skinned part's private `meshResKey{skinned: p}`, which uploads `sm.colored` (`*render3d.GPUColoredMesh`) and, only when shadows or SSR are active (`needsUncoloredGeometry`), also uploads `sm.gpu` (`*render3d.GPUMesh`).
- `partSkinState` tracks `coloredWritten *render3d.GPUColoredMesh` and `coloredDirty bool` independently from `written`/`dirty` for `sm.gpu`. Whenever joints or morph weights change (or a newly uploaded GPU buffer appears from `render3d.Uploader`), `poseSkinnedPart` encodes the deformed positions and normals with `p.Mesh.UVs` and `p.VertexColors` via `render3d.ColoredMesh.AppendVertexData` into the reused scratch slice `s.verts` and writes `sm.colored.VertexBuffer()`. When `sm.gpu` is also present (for shadow maps or SSR), `poseSkinnedPart` updates `sm.gpu.VertexBuffer()` in the same pass so shadows and SSR follow the pose.
- Uncolored skinned parts keep `drawsVertexColors == false`, compile zero colored pipelines, and upload only the 32-byte `sm.gpu` buffer.

This extends [scenemodel glTF vertex colors](2026-12-06-scenemodel-gltf-vertex-colors-3195.md) on top of [scenemodel CPU skinning](2026-12-05-scenemodel-skinning-3192.md) and [scene envelope skinning](2026-12-06-scene-envelope-skinning.md).

## Alternatives considered

### Adding a colored GPU-skinned vertex layout and shaders in `pkg/render3d`

Adding a `ColoredSkinnedVertexLayout` (80-byte stride with joints, weights, and color) or a second color vertex buffer stream to `render3d`'s GPU skinning shaders would let `render3d`'s standalone GPU skinning pipelines draw vertex colors. It was not chosen for #3600 because `scenemodel.Renderer` skins both glTF and envelope skins on the CPU so every scene pass (lit, normal-mapped, toon, feature, HDR, `NoGPUCompute`, shadow maps, SSR, outlines, and SSAO) shares the same deformed mesh without new bind-group or shader permutations; adding GPU-skinned vertex color shaders in `render3d` would not be used by `scenemodel.Renderer` and would leave the `scenemodel` bug unfixed.

### Uploading a separate vertex-color-only buffer at a new vertex slot for skinned meshes

Keeping skinned geometry in the 32-byte `sm.gpu` buffer and binding a static 16-byte color stream at a separate vertex buffer slot would avoid rewriting unchanged color bytes when joints move. It was rejected because `scenemodel.Renderer`'s colored pipelines (lit, linear HDR, unlit, auxiliary cutouts, toon, normal-mapped, feature, SSAO, and uniform-buffer fallbacks) all expect `render3d.ColoredVertexLayout` at slot 0 (with slot 1 reserved for normal-map tangents), so a second slot would require duplicating the entire colored pipeline matrix and colliding with tangent slot 1.

## Consequences

- **Benefits**:
  - Skinned glTF models with `COLOR_0` and envelope-skinned scene objects with `Part.VertexColors` draw their linear RGBA vertex colors in bind pose and posed frames across `ShadingLit` (including shadows, HDR `LinearOutput`, normal maps, toon, features, `Material.Unlit`, and `NoGPUCompute`), `ShadingUnlit`, `alphaMode: MASK`/`BLEND`, `material:` overrides, SSR, and async `Renderer.Add` + `Uploader` streaming.
  - Zero new WGSL shaders, vertex layouts, or bind groups; zero overhead on uncolored skinned parts.
- **Costs**:
  - On frames where a colored skinned part's joints move, `poseSkinnedPart` writes 48 bytes per vertex to `sm.colored` (plus 32 bytes per vertex to `sm.gpu` when shadow maps or SSR are active).

## Testing

- `pkg/scenemodel/vertex_color_test.go`: `TestSkinnedGLTFVertexColorsBindPoseAndPosed` tests a 2-joint `.glb` with `COLOR_0` + `JOINTS_0`/`WEIGHTS_0` in bind pose and posed frames across `ShadingLit` (with floor shadow following the posed mesh), `ShadingUnlit`, Full vs `nsgotest.NoGPUCompute` parity, `MASK`/`BLEND`, flat-shaded per-corner expansion, `material:` override, SSR, and async `Uploader`; `TestEnvelopeSkinnedVertexColorsBindPoseAndPosed` tests envelope-skinned capsules (normal and mirrored scale) with `VertexColors` in bind pose and posed frames; `TestSceneVertexColorMirroredShadowHDRAndSkinned` asserts skinned `COLOR_0` renders red.
- `pkg/scenemodel/skin_internal_test.go`: `TestSkinnedVertexColorPipelineAndBufferBookkeeping` verifies zero colored overhead for uncolored skinned models, colored-only buffer upload without shadows/SSR, and synchronized `sm.gpu` + `sm.colored` updates with shadows active.
