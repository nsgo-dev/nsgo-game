# Agent Note: MatCap material, portable wireframe mode, and per-material Normal/Depth shading

Status: implemented

## Problem

`pkg/render3d` and `pkg/scenemodel` lacked three lightweight utility rendering modes commonly used for stylized shading, CAD/sculpting asset previews, and selective scene inspection (#4267):

1. Spherical view-space normal MatCap rendering (`MeshMatcapMaterial`) without scene lights or IBL.
2. A portable wireframe draw mode on materials that works across every `nsgo/gpu` backend (WebGPU, Metal, Vulkan, D3D12, GLES3, and `gpu.NewSoftwareRenderer`) without relying on hardware `PolygonModeLine` (which `nsgo/gpu` v0.7.0 does not expose).
3. Per-material `Matcap`, `Wireframe`, `Normal`, and `Depth` shading overrides in `scenemodel.Material` so individual objects in a lit scene can render in those modes independently of surrounding PBR objects, while remaining compatible with HDR bloom (`PostTarget`), `SetShading`, MSAA, and automatic opaque batch instancing.

## Decision

### Spherical MatCap (`pkg/render3d/matcap.go`)

`MatcapMaterial` and `MatcapPipeline` compute perspective-accurate view-space spherical MatCap UVs matching Three.js `MeshMatcapMaterial`:

- An orthonormal view-ray basis `(x, y)` is derived from the view-space vector toward the camera (`viewDir = normalize(-viewPos)` for perspective, `(0, 0, 1)` for orthographic) with an explicit `if/else` pole guard (`|viewDir.y| > 0.999` -> `x = (1, 0, 0)`, never `select` over a potentially zero `normalize`).
- `uv = clamp(vec2(dot(x, nView), -dot(y, nView)) * 0.495 + 0.5, 0, 1)` insets by 0.5% to prevent bilinear border bleed at grazing angles. Normal-map UVs apply `UVTransform` and counter-clockwise `UVRotation` in glTF `KHR_texture_transform` order matching `scenemodel`'s `sm_transform_uv`.
- Optional tangent-space normal maps perturb the world normal using glTF MikkTSpace vertex tangents (`DrawWithTangents` / `UploadMatcapTangents`) and flip `N`, `T`, `B` when `DoubleSided && !front_facing`. Plain `Draw` without a tangent buffer falls back to a deterministic orthonormal geometric tangent basis (never `dpdx`/`dpdy`, which are zero on `SoftwareRenderer`). `DrawColored` forwards and multiplies linear `COLOR_0` vertex colors in both tangent and non-tangent variants.
- Exported CPU helpers (`EvaluateMatcapUV`, `PerturbMatcapNormal`, `ShadeMatcapCPU`) mirror the WGSL math for unit test verification.
- Dynamic-offset uniform ring buffers (`@group(1)`, aligned to `max(256, MinUniformBufferAlignment)`) are decoupled from the bounded texture bind-group cache (`@group(2)`, max 64 entries) so per-draw uniform writes incur zero bind-group churn and zero heap allocations; ring growth and cache evictions defer GPU resource closure (and resource byte untracking) until `BeginFrame()` or `Close()`.
- Front-face winding parity XORs `MatcapPipelineOptions.Mirrored` (and `WireframePipelineOptions.Mirrored`) with `(det(model) < 0)` so nested reflections cancel cleanly. All GPU objects and `trackGPUResource` / `trackGPUPipeline` calls run inside `runInScope` / `ownedChildScope`, thread `Retained`, expose `SetDevice` for device-loss recovery, and select `fs_linear` automatically when `LinearOutput || colorFmt.IsSRGB()` to prevent double-gamma encoding.

### Portable Barycentric Wireframe (`pkg/render3d/wireframe.go`)

`BuildWireframeMesh` expands any indexed or non-indexed `render3d.Mesh` into non-indexed triangles with per-corner barycentric attributes `(1, 0, 0)`, `(0, 1, 0)`, `(0, 0, 1)` (`WireframeVertexLayout`, 36 bytes/vertex), uploaded via `UploadWireframeMesh` (`GPUWireframeMesh`).

- `WireframePipeline` evaluates `fw = fwidth(bary)` in the fragment stage to compute screen-space pixel distance to the nearest triangle edge with strictly ordered `smoothstep(e0, e1, dist)` anti-aliasing (`e1 - e0 >= 0.5`).
- When `fw.x + fw.y + fw.z <= 1e-6` (such as `gpu.NewSoftwareRenderer`, where fragment derivatives are always zero), the shader automatically falls back to a line-width-scaled barycentric threshold (`clamp(0.035 * w, 0.02, 0.16)`), rendering crisp edges with transparent interiors on both hardware GPUs and the software rasterizer.
- `FillOpacity <= 0` discards interior fragments (`out_a < 0.01`) so background geometry remains visible through the wireframe while front edges still respect depth testing (both standard-Z and `ReversedZ`); `FillOpacity > 0` composites wireframe edges over the solid or translucent interior fill.

### Per-Material Overrides in `scenemodel` (`pkg/scenemodel/matcap_wireframe.go`)

`scenemodel.Material` adds `MaterialShadingMatcap`, `MaterialShadingNormal`, `MaterialShadingDepth` (plus alias `MaterialShadingDefault = MaterialPBR` to preserve existing `MaterialPBR` / `MaterialToon` enum values and `String()` output), `Matcap`, `MatcapImage`, `Wireframe`, `WireframeColor`, and `WireframeWidth`.

- When `!r.shading.auxiliary()` (active in `ShadingLit` and `ShadingUnlit`; bypassed during scene-wide auxiliary AOV passes like `ShadingObjectID` picking and when `SetOverrideMaterial` is active), `drawResolved` routes parts with `hasPerMaterialShading` to `drawPerMaterialShading`. Transmissive parts with per-material overrides bypass `r.transmissive` so the override is never hijacked.
- `batchCompatKeyFor` in `pkg/scenemodel/batch_instancing.go` excludes parts with per-material shading overrides from automatic multi-instance PBR batching, and `canGPUSkinPart` in `pkg/scenemodel/renderer_skin.go` routes skinned per-material parts through CPU skinning so posed vertices flow into `Matcap`, `Wireframe`, `Normal`, and `Depth` draws (and `wireframeMeshFor` keys on `(part, lodIndex)` while refreshing deformed skinned, morphed, or cloth meshes). Secondary `rd.InvertDither` LOD cross-fade draws are skipped for `Wireframe` and `Matcap` while `Normal`/`Depth` keep `pd.group`'s dither discard.
- Cached `MatcapPipeline` and `WireframePipeline` instances are lazily keyed only on constructor-immutable state (`{colorFmt, depthFmt, sampleCount, linearOutput, blend (only when alphaBlend with non-normal blend), cullFront, extraMirror, reversedZ}`) using `r.colorFormatFor(r.shading)` and `r.sampleCountFor(r.shading)`, while per-draw variants stay inside each pipeline's own sub-cache; per-material Normal/Depth `*gpu.Pipeline` instances key on full render state.
- `MatcapImage` uploads guard `reflect.TypeOf(img).Comparable()` before any map lookup or equality check (sharing refcounted textures for comparable images and owning per-part textures for non-comparable `image.Image` implementations). `releasePart` in `pkg/scenemodel/dynamic.go` calls `releasePerMaterialPart` so `Renderer.Remove(h)` frees wireframe meshes and decrements/closes `MatcapImage` textures immediately. `Renderer.BeginFrame()` forwards `BeginFrame()` to all cached MatCap/wireframe pipelines and flushes retired meshes/textures (with an unframed retirement cap when `BeginFrame()` is not called); newly created pipelines receive `BeginFrame()` immediately if `frameStarted` is already true, and `Renderer.Close()` releases all GPU resources.

## Alternatives considered

- **Deduplicated edge-index `TopologyLineList` wireframe overlay**: Avoids tripling vertex count on indexed meshes, but cannot support solid-fill + wireframe in a single draw pass, suffers from Z-fighting against coplanar filled surfaces without platform-dependent depth bias, and cannot control pixel line width (WebGPU/Metal/D3D12 hardware line width is fixed at 1 px). Rejected in favor of barycentric triangle expansion with fragment `fwidth` anti-aliasing.
- **Screen-space `dpdx`/`dpdy` cotangent frame for MatCap normal maps**: Avoids an optional tangent vertex buffer, but produces zero derivatives on `gpu.NewSoftwareRenderer`. Rejected as the primary path; `DrawWithTangents` uses explicit MikkTSpace vertex tangents matching `scenemodel/normalmap.go`, with a derivative-free geometric tangent fallback for tangent-less `Draw`.
- **Folding per-material MatCap/Wireframe/Normal/Depth into `scenemodel`'s monolithic PBR uber-shader**: Would bloat every PBR shader permutation and pipeline array (`pipes[shadingCount][pipelineIDs]`) even when a scene never uses these modes. Rejected in favor of isolated, lazily cached pipelines in `pkg/scenemodel/matcap_wireframe.go`.

## Consequences

### Benefits

- Zero overhead for scenes that do not use MatCap, wireframe, or per-material Normal/Depth overrides (all pipelines, fallback textures, and expanded wireframe meshes are created lazily).
- Identical portable wireframe rendering across WebGPU, Metal, Vulkan, D3D12, GLES3, and `gpu.NewSoftwareRenderer` with configurable pixel thickness and optional solid fill.
- Clean lifecycle and zero `render3d.ResourceSummary()` leaks across `Close()`, `*core.Scope` disposal, HDR bloom + `SetShading` switches, and `Retained` device-loss recovery.

### Costs

- Barycentric wireframe expansion creates a separate non-indexed vertex buffer (3 vertices per triangle, 36 bytes/vertex) per wireframe-enabled mesh.
- In `SoftwareRenderer` (where `fwidth == 0`), wireframe edge thickness is approximated in barycentric space rather than exact screen-space pixels, so very large and very small triangles vary slightly in pixel width on the software backend only.
