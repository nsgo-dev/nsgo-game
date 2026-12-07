# Agent Note: Render glTF COLOR_0 vertex colors in scenemodel

Status: implemented

## Problem

`pkg/gltf` decoded `COLOR_0` vertex colors (VEC3 or VEC4, float or normalized unsigned integer) into `gltf.Primitive.Colors0`, `pkg/render3d` already had `ColoredVertexLayout` (stride 48, `@location(3)` linear RGBA) and `MaterialColoredWGSL` (see [render3d PBR vertex colors](2026-11-25-render3d-pbr-vertex-colors.md)), and `scenemodel.Build` preserved them on `Part.VertexColors` (see [preserve glTF COLOR_0](2026-12-05-scenemodel-color0.md)), but `scenemodel.Renderer` only had 32-byte uncolored scene and 40-byte uncolored lightmap pipelines. Models whose color lives only in `COLOR_0` still rendered in a uniform white shade with no warning (#3195).

## Decision

Linear RGBA vertex colors preserved on `Part.VertexColors` and `PartLOD.VertexColors` are validated in `scenemodel.Build` and drawn lazily through colored pipeline variants in `scenemodel.Renderer`:

- `Part.VertexColors` and `PartLOD.VertexColors` store `[]math3d.Vec4` (linear RGBA, matching `gltf.Primitive.Colors0` and `render3d.ColoredMesh.Colors`), validated for length and finiteness in `primitiveMesh`. Whenever `Build` rebuilds a mesh per corner (`flatShaded` for primitives without normals, or `expandMeshWithCornerUV2` for lightmap sidecars with `PerCorner: true`), `cornerColors` expands `VertexColors` through the same corner indices and clears `part.meshKey` when an indexed mesh is expanded so `len(VertexColors) == len(Mesh.Positions)` always holds and expanded meshes do not alias unexpanded GPU meshes.
- When an object specifies a `material:` file override, `Part.VertexColors` is kept and multiplied onto the overriding material's base color and alpha, matching glTF 2.0 §3.7.2.1. Skinned parts (`Part.Skin != nil`) were initially kept uncolored in `Renderer` and now also draw `Part.VertexColors` via CPU-skinned `GPUColoredMesh` updates (see [skinned vertex colors in scenemodel](2026-12-07-scenemodel-skinned-vertex-colors-3600.md)).
- `scenemodel.Renderer` adds `coloredPipelineBit` (bit 8, `256`) above `DrawPipeline` (bits 0–2, 4–6), `mirroredPipeline` (bit 3, `8`; see [negative-scale winding](../../implemented/bug-fix/2026-12-05-negative-scale-winding.md)), and `normalMapPipelineBit` (bit 7, `128`; see [normal maps](2026-12-05-scenemodel-normal-maps-3213.md)). Colored scene shaders (lit, linear HDR, `Material.Unlit`, `ShadingUnlit`, auxiliary cutout passes `ShadingDepth`/`ShadingNormal`/`ShadingObjectID`, and their uniform-buffer fallback variants for `NoGPUCompute`/WebGL2/GLES3) take `render3d.ColoredVertexLayout` and compute `base = pbr_draw.base_color * texel * in.color` before `alphaMode: MASK` discard, `BLEND` output alpha, and shading. Colored normal-mapped pipelines (`normalColoredPipes`) place the second vertex buffer's tangent attribute at `@location(4)` so it does not collide with `@location(3)` color. Colored pipelines live in `coloredPipes`, `normalColoredPipes`, and `lmColoredPipes` and are compiled lazily per pipeline group only when a colored part in that group is prepared, leaving scenes without `COLOR_0` with zero extra pipeline compilations and unchanged 32-byte vertex strides.
- `sharedMesh` uploads colored parts as `*render3d.GPUColoredMesh` (streaming via `render3d.Uploader.QueueColoredMesh` when an uploader is configured). When the renderer needs uncolored 32-byte geometry (`needsUncoloredGeometry`: shadow maps or SSR), a colored `sharedMesh` also uploads its 32-byte `*render3d.GPUMesh` so shadow and SSR normal passes keep using their existing pipelines unchanged; scenes without shadow maps or SSR upload only `GPUColoredMesh`.
- For lightmapped vertex-colored parts, `pkg/render3d` adds optional `LightmapMesh.Colors`, `ColoredLightmapVertexLayout` (56-byte stride with linear RGBA at `@location(4)`), `UploadColoredLightmapMesh`, and `PBRLightmapPipelineOptions.VertexColors` (`PBRLightmapColoredWGSL` / `PBRLightmapColoredLinearWGSL`), multiplying `base_color` by `in.color` before alpha cutoff and shading.

## Alternatives considered

- Storing `COLOR_0` in `render3d.Mesh.Colors` (`[]core.Color`): `core.Color` is 8-bit packed RGBA (conventionally sRGB across NSGo), which quantizes linear float32 and 16-bit normalized `COLOR_0` values and obscures color space; storing linear `[]math3d.Vec4` on `Part.VertexColors` matches `gltf.Primitive.Colors0` and `render3d.ColoredMesh.Colors` losslessly.
- Switching all `scenemodel` meshes to 48-byte `ColoredVertexLayout` with white fallback colors: avoids extra pipeline variants, but grows every uncolored scene's vertex buffers by 50% and violates #3195's requirement that parts without `COLOR_0` keep their current pipeline and vertex stride.
- Adding colored shadow depth pipelines to `DirectionalShadowMap`, `SpotShadowMap`, and `PointShadowMap`: would add nine stride-48 shadow pipelines across three shadow map types for depth-only rendering; keeping shadow and SSR normal passes on 32-byte `GPUMesh` (uploaded only when shadow maps or SSR are active) avoids shader and pipeline bloat.

## Consequences

- Models using VEC3/VEC4 float or normalized `UNSIGNED_BYTE`/`UNSIGNED_SHORT` `COLOR_0` render with their vertex colors across lit, normal-mapped, `Material.Unlit`, `ShadingUnlit`, auxiliary cutout, HDR `LinearOutput`, lightmapped, mirrored, shadow-casting, SSR, dynamically spawned (`Renderer.Add` + `Uploader`), and `NoGPUCompute` paths, including `alphaMode: MASK`, `BLEND`, and `material:` overrides.
- Scenes without `COLOR_0` compile no colored pipelines, upload no extra buffers, and produce identical goldens.
- Scenes with shadow maps or SSR and vertex-colored models upload a second 32-byte vertex buffer on colored meshes; scenes without them upload only the 48-byte buffer.
- Skinned primitives with `COLOR_0` originally drew without vertex colors in `Renderer`; that limit was lifted in [skinned vertex colors in scenemodel](2026-12-07-scenemodel-skinned-vertex-colors-3600.md).

## Testing

- `pkg/scenemodel/vertex_color_test.go` verifies `Build` preservation (VEC3 float, VEC4 normalized `UNSIGNED_BYTE`/`UNSIGNED_SHORT`, flat-shaded triangle strips, skinned preservation, invalid count/NaN/Inf rejection), renders the golden `testdata/golden/vertex_colors.png` on software GPU and `nsgotest` Full + `NoGPUCompute` profiles, tests `MASK`/`BLEND`/`OPAQUE` alpha in lit and unlit shading, `material:` overrides, negative-scale mirroring + shadow casting + HDR `LinearOutput`, skinned fallback, baked lightmaps with `PerCorner` UV2 expansion, Khronos `VertexColorTest`, `Renderer.Add` with `render3d.Uploader`, and combined normal maps, `KHR_materials_unlit`, `ShadingObjectID` cutouts, and SSR.
- `pkg/scenemodel/internal_test.go` verifies lazy colored, colored normal-mapped, and mirrored-colored pipeline creation and `SetShading` mirroring across all shading modes.
- `pkg/render3d/pbr_lightmap_vertex_color_test.go` tests `ColoredLightmapVertexLayout`, `LightmapMesh.AppendColoredVertexData`, `UploadColoredLightmapMesh`, `NewPBRLightmapPipeline` with `VertexColors: true`, and `Uploader.QueueColoredMesh`.
