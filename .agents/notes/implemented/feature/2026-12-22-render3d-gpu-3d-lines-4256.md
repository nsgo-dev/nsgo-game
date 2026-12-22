# Agent Note: GPU 3D lines, edge extraction, and glTF line primitives (#4256)

Status: implemented

## Problem

`pkg/render3d` had only a CPU-projected 2D debug overlay (`DebugDraw.Flush`) and camera-facing ribbon trails (`Trail`), with no depth-tested retained GPU line buffers, no dashed line support, no portable screen-space fat lines (`Line2`), and no `ExtractEdges`/`ExtractWireframe` extractors. At the same time, `pkg/scenemodel/build.go` skipped every non-triangle glTF primitive mode, silently dropping valid glTF `ModeLines`, `ModeLineStrip`, and `ModeLineLoop` assets.

## Decision

`pkg/render3d` introduces `LineMesh`, `GPULineMesh`, `LinePipeline`, `FatLinePipeline`, `ExtractEdges`, and `ExtractWireframe`, and `pkg/scenemodel` ingests and renders glTF line primitives through `Built.Lines` and `Renderer`:

- **Dual-representation `GPULineMesh`**: `UploadLineMesh` uploads both a compact 1 px interleaved vertex/index buffer (`LineVertexStride = 32` bytes: `pos`, `dist`, linear RGBA `color`) and a 64-byte-per-segment instance buffer (`FatLineInstanceStride`). Loops and indexed meshes with reused vertices without explicit `Distances` are unrolled for 1 px draws so cumulative arc-length distances stay strictly monotonic across closing and shared segments. All GPU allocations bind inside `runInScope`/`ownedChildScope`, propagate `Retained`, and track bytes under owner `"lines"` in `render3d.Resources()`.
- **Portable screen-space `FatLinePipeline` (`Line2`)**: expands each segment instance from a shared 4-vertex/6-index unit quad in the vertex shader, avoiding hardware `glLineWidth` (>1 px is unsupported across Metal, WebGPU, Vulkan, and D3D12). Segments are clipped against the camera near plane in homogeneous clip space (`c.z >= 0` for standard-Z, `c.w - c.z >= 0` for reversed-Z, plus `c.w >= 1e-5`) before perspective division so endpoints behind the camera never invert or explode across the screen. Screen-linear local pixel coordinates `(u, v)` are reconstructed via perspective un-weighting (`(u*w, v*w, w)` divided by `w` in the fragment shader) without `@interpolate(flat)`, `@interpolate(linear)`, or `@builtin(position).xy`, keeping SDF anti-aliasing, round/butt/square caps, world-unit perspective tapering, and perspective-correct 3D arc-length dashes invariant to sub-viewports, scissors, and backend Y-axis conventions.
- **Software GPU 1 px line fallback**: `LinePipeline` builds and validates real `gpu.TopologyLineList` and `gpu.TopologyLineStrip` pipelines on every backend. On `gpu.APISoftware`, because NSGo's software rasterizer currently treats line topologies as triangles (`nsgo-dev/nsgo#5324`), `LinePipeline.Draw` routes through an internal 1.15 px butt-capped `FatLinePipeline` fallback with identical depth, blend, color, and dash semantics; hardware backends execute the native line pipelines directly.
- **Scale-aware welded edge extraction**: `ExtractEdges` and `ExtractWireframe` quantize vertex positions on a scale-aware integer grid (`tol = max(extent * 1e-5, 1e-6)`) before matching undirected edges so hard-edge normal splits (such as a 24-vertex split-face cube) weld cleanly across faces, yielding 12 crease/boundary edges for a cube at 15 degrees and 18 unique wireframe edges with deterministic ordering.
- **glTF line ingestion in `scenemodel`**: `appendMeshLines` converts `gltf.ModeLines`, `gltf.ModeLineStrip`, and `gltf.ModeLineLoop` primitives (`POSITION`, optional `COLOR_0`, material base/emissive color, `AlphaMode`, `AlphaCutoff`, `NoDepthTest`, `DepthWrite`, and indices) into `Built.Lines`, expanding the owning node's `LocalBounds`. `Renderer` uploads them during setup and lazily creates only the `LinePipeline` depth/blend variants the scene uses, honoring node transforms, visibility, layer masks, frustum culling, viewport/scissor rectangles, and back-to-front sorting for `AlphaBlend` lines.

## Alternatives considered

- **Hardware `glLineWidth` / wide-line extensions**: rejected because Metal, WebGPU, D3D12, and most OpenGL ES / WebGL 2 implementations clamp hardware line width to 1 px; instanced screen-space quad expansion is universally portable.
- **Geometry-shader or compute-shader line expansion**: rejected because WebGL 2 / GLES 3.0 (`nsgotest.NoGPUCompute`) lacks compute and geometry shaders; vertex-shader instanced quad expansion runs on every backend profile without fallbacks.
- **Using `@builtin(position).xy` and `@interpolate(flat)` for fat-line SDF**: rejected because `@builtin(position).xy` shifts under `SetViewportRect` sub-viewports and varies in Y-origin across backends; perspective un-weighting of `(u*w, v*w, w)` yields exact screen-linear coordinates even on tapered perspective trapezoids without special interpolation qualifiers.
- **Keying `ExtractEdges` by raw vertex index**: rejected because split-normal meshes (such as `mesh3d.BoxMesh` with 24 vertices) assign distinct indices to coincident corner positions across adjacent faces, causing every face border to appear as a disconnected boundary edge instead of a shared crease edge.

## Consequences

- **Benefits**: 1 px hardware lines, constant-pixel and world-unit anti-aliased fat lines, dashed lines, near-plane-safe clipping, cube edge/wireframe extraction, and glTF line primitives work identically across hardware and software GPU profiles with bounded dynamic-offset uniform rings and zero resource leaks on `Close()` or scope disposal.
- **Costs**: `GPULineMesh` uploads both a 1 px vertex buffer and a 64-byte-per-segment instance buffer at upload time so any uploaded line mesh can be drawn by either pipeline without mid-pass allocations. `LinePipeline` carries an internal `gpu.APISoftware` fallback until `nsgo-dev/nsgo#5324` lands upstream.
