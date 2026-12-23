# Agent Note: NodeMaterial in material files, scenemodel, and lightbake.RenderCamera

Status: implemented

## Problem

After [declarative ShaderGraph and NodeMaterial](./2026-12-22-render3d-shader-graph-4305.md) landed in `pkg/render3d` (#4305), `*.material.yaml` files and `scenemodel` could only bind hand-written `.wgsl`/`.kage` shaders via `CustomMaterial`, and `lightbake.RenderCamera` rendered node materials as their PBR fallback. DCC converters (such as Blender node graph readers) also needed object-space and normalized bounding-box coordinates (`objectPosition`, `generatedUV`), named per-vertex attributes (`vertexAttribute`), and a deterministic per-object random seed (`objectRandom`) that evaluate identically in both the GPU rasterizer and the CPU path tracer (#4790).

## Decision

Wire declarative `*.shadergraph.yaml` materials end-to-end across `resource`, `sceneformat`, `scenemodel`, `render3d`, `lightbake`, and `tooling`:

- **Material file and per-object parameter schema**: `resource.Material` adds `shaderGraph` (mutually exclusive with `shader` and built-in PBR surface fields) and `params.bool` (`shaderGraph` only), and `sceneformat.ShaderParamsDoc` adds `bool` for per-object overrides and `Built.SetShaderParam`. `pkg/tooling/assetcheck` and `pkg/tooling/refs` validate and scan `shaderGraph` file references alongside textures.
- **DCC input nodes in `ShaderGraph` IR**: `NodeObjectPosition`, `NodeGeneratedUV` (normalized against the mesh's local AABB via `sg_object_info`/`sg_object_size` in `@group(1)`), `NodeObjectRandom` (deterministic 24-bit FNV-1a hash of object ID in `[0, 1)` via `ShaderGraphObjectRandom`), and `NodeVertexAttribute` (up to `MaxShaderGraphVertexAttrs = 4` named per-vertex attributes packed into secondary vertex buffer slot 1 at `@location(4..7)` via `PackMeshVertexAttributes`, recognizing `COLOR_0`, `COLOR_<k>`, `TEXCOORD_0..k`, `TANGENT`, and `Mesh.Custom[name]`).
- **`scenemodel` loading and `NodeMaterial` rendering**: `Assets.ShaderGraph` (`ShaderGraphResolver`) caches strictly parsed graphs; `scenemodel.Build` validates material `params` against declared graph params and compile-checks the graph; `scenemodel.Renderer` compiles per-variant `render3d.NodeMaterial` instances (format, MSAA, vertex colors, mirrored front face, lit/clustered/shadow/CSM, linear output), updates per-part dynamic uniform slots and secondary vertex attribute buffers in `PrepareScene`, and dispatches them in `drawResolved` without touching auxiliary depth/normal/pick passes.
- **Shared-IR CPU evaluation in `lightbake.RenderCamera`**: `render3d.ShaderGraphEvaluator` executes the topologically sorted fragment subgraph on the CPU using identical math, safe-div/mod/pow/smoothstep, noise/FBM, Fresnel, UV transform, triplanar, and texture sampling semantics as the WGSL compiler. `lightbake.RenderCamera` builds a read-only `ShaderGraphEvaluator` per node-material mesh (including KTX2 texture decoding and per-object `ShaderParams`), records local positions and named vertex attributes per triangle, disables hardware direct-shading when a scene uses node materials, and evaluates the graph at each hit and alpha-test intersection.

## Alternatives considered

- **Baking every `ShaderGraph` to textures during `scenemodel.Build` for `RenderCamera`**: Works for static UV-only graphs, but breaks view-dependent (`NodeFresnel`, `NodeViewDirection`, `NodeFrontFacing`), world/object-space (`NodeWorldPosition`, `NodeObjectPosition`, `NodeGeneratedUV`), per-object (`NodeObjectRandom`), and time-animated (`NodeTime`) graphs. Evaluating the validated IR directly on the CPU keeps rasterizer and path tracer aligned without baking loss.
- **Extending `CustomMaterial` with a shader-graph adapter inside `scenemodel`**: Would duplicate uniform packing, bind-group management, and vertex-attribute layout logic already solved by `render3d.NodeMaterial` (see [declarative ShaderGraph and NodeMaterial](./2026-12-22-render3d-shader-graph-4305.md)). Using `NodeMaterial` directly in `scenemodel.Renderer` keeps one GPU backend.

## Consequences

- **Benefits**: Scenes can author node materials in `*.material.yaml` (and per-object `localMaterial` copies with `shaderParams`), override parameters including `bool` at build time or runtime, and render consistently across `scenemodel.Renderer` and `lightbake.RenderCamera`.
- **Costs and constraints**: `ShaderGraphEvaluator` must stay in lockstep with `shader_graph_compile.go` whenever new node kinds or math helpers are added. Scenes with `ShaderGraph` materials take the CPU shading path in `RenderCamera` rather than the hardware ray-query direct-shading shader.
- **Verification**: Covered by `pkg/render3d/shader_graph_eval_test.go` (DCC nodes, validation limits, CPU evaluator concurrency, GPU `NodeMaterial` vs CPU `ShaderGraphEvaluator` parity), `pkg/resource/material_shadergraph_test.go`, `pkg/sceneformat/shadergraph_test.go`, `pkg/scenemodel/node_shader_test.go`, and `pkg/render3d/lightbake/shader_graph_test.go` (rasterizer vs `RenderCamera` parity for PBR + Unlit graphs and `AlphaMask` + per-object overrides).
