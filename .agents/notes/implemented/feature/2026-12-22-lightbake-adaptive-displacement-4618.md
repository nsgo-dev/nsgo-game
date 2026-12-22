# Agent Note: True displacement with adaptive dicing in lightbake.RenderCamera

Status: implemented

## Problem

A material could only fake relief: normal maps bend the shading normal and `heightMap` shifts texture lookups in the rasterizer, so silhouettes stayed flat and nothing cast a shadow on itself. The path tracer, the renderer that should be right rather than fast, had no way to move the surface (#4618).

## Decision

- **Displacement is a material property of its own**, a `displacement` block beside `heightMap` in material files and `DisplacementTexture` plus `render3d.DisplacementFeature` in `scenemodel` and `lightbake`. The two maps differ in units (object-space length against texture repeats), in their zero level and in who draws them, so one field could not serve both. The value moves the surface by `(value - midlevel) * scale` along the smooth normal, or along tangent, bitangent and normal for a vector map.
- **Geometry is made before the BVH is built** (`displaceScene`, called once by `renderSceneCamera`), on one goroutine and without random numbers. Every other option (GPU tracing, shadows and shading, adaptive sampling, sample plans, caustics, random-walk subsurface, depth of field) therefore works on ordinary triangles and needs no case for displacement, workers and seed cannot change the diced mesh, and a scene without a displaced material passes through as the same pointer, so its output is byte-identical.
- **Dicing splits edges, not patches.** An edge longer than its target is halved, a decision that depends on the edge's two endpoints only, so neighboring triangles always agree and no stitching is needed. Vertices are kept apart from points: vertices that differ in normal or UV share a point, and a point moves once, along the angle-weighted normal and by the average of what its vertices sample, so hard edges and UV seams do not tear. The exception is a point where two sheets lie back to back: it has no average normal, and each sheet moves along its own.
- **The pixel target ignores foreshortening.** Edges are measured as if seen face on, because relief on a surface at a grazing angle is what makes its silhouette.
- **The triangle budget covers the whole render** (`MaxTriangles`, 2,097,152 by default, the largest power of two that the GPU tree's exact float indices hold however the BVH splits). Each pass splits only edges more than half as far above their target as the furthest, and the pass that would exceed the budget keeps its longest edges, so running out leaves the scene evenly coarser instead of failing the render. `CameraImage.Displacement` says that it happened.
- **Maps that cannot be applied are errors** naming the object: no UVs without a triplanar material, a vector map without tangents or with triplanar projection, non-finite scales. Lightmap bakes and the rasterizer leave the surface undisplaced, which their documentation says.
- **glTF uses the draft `KHR_materials_displacement`** (KhronosGroup/glTF#948) as NVIDIA's sample renderers read it: red times factor plus offset. It is read and never exported, since no ratified specification exists; `ExportGLB` reports `displacement` as a dropped property.

## Alternatives considered

- **Displacing at intersection time** (micro-meshes or ray marching in the height field): needs far less memory, but touches the traversal on the CPU and in WGSL, and every later option would have to support it again.
- **Uniform subdivision per mesh to the finest level needed**: simple and crack-free, but a floor reaching the horizon needs hundreds of times the triangles that its near edge justifies.
- **Reusing `heightMap`**: existing scenes would change their path-traced look, and a depth in texture repeats has no length in object space on a mesh with an arbitrary UV scale.
- **Failing when the budget is exceeded**: a camera move would turn a working render into an error; the reported flag leaves that choice to the caller.
- **Catmull-Clark subdivision of the control mesh**: imported meshes are triangles, on which it makes poor surfaces; the existing Loop subdivision of `mesh3d` does the job.

## Consequences

- Loop subdivision is followed by new MikkTSpace tangents, because the ones `mesh3d` leaves have the opposite handedness of the glTF ones maps are read with.
- Edges shorter than a few rounding steps of their coordinates stay unsplit, so a scene far from the origin does not spend the budget on splits that change nothing.
- Memory and BVH build time grow with the diced triangles, and dicing runs on one core.
- A map finer than the diced edges is undersampled, since it is read once per vertex without prefiltering.
- Fur grows from the undisplaced mesh, and foliage instances are diced one by one.
- `displacement_internal_test.go` and `displacement_test.go` cover the acceptance items: height agreement, silhouettes, self-shadowing, screen-space edge length, cracks, budget, determinism with every option above, parity with the GPU, and byte identity when nothing is displaced.
