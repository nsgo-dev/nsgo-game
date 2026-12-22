# Agent Note: EXT_mesh_gpu_instancing through gltf, scenemodel and ExportGLB

Status: implemented

## Problem

A glTF node carrying `EXT_mesh_gpu_instancing` drew its mesh once at the node transform, the loader refused files listing the extension in `extensionsRequired`, and `ExportGLB` dropped the instances, so scattered rocks, trees or crowds authored in Blender lost every copy but one (#4078).

## Decision

- **Loader**: `gltf.Node.Instances` (`*NodeInstances`) holds the decoded TRANSLATION, ROTATION and SCALE (nil slices when absent, `Transform(i)` fills defaults) and `_`-prefixed attributes as `CustomAttribute`, like custom vertex attributes. Every attribute must name a valid accessor of one shared count; TRANSLATION and SCALE are VEC3 and finite, ROTATION is VEC4 FLOAT or normalized BYTE/SHORT. A node without a mesh ignores the extension (the spec leaves it undefined), and unknown names without `_` are kept in `Attributes` only. Decoded bytes are charged to the document budget. The extension is in the handled `extensionsRequired` list.
- **Model**: `scenemodel.Drawable.Instances` holds one local transform per instance and the custom attributes. The drawable's node bounds (also after `GeometryChanged`), `WorldBounds` and mesh collider cover every instance, and `AppendDrawItems` skips instanced drawables because one `DrawItem` is one transform. A skinned instanced node is a `Build` error.
- **Renderer**: each instanced drawable becomes a `gpuInstanced` per handle that reuses the foliage instanced pipelines and `render3d.InstanceBuffer`, uploading `world * instance` matrices only when the world transform changes. Instances whose matrix has a negative determinant go into a second buffer drawn with the clockwise-front pipeline variant, so a scene costs at most two draw calls per primitive. `_COLOR` fills the buffer's RGBA8 color (sRGB RGB, linear alpha); the foliage shader now decodes it and multiplies base color by it, and foliage packs white, so foliage renders as before. Each part binds the foliage draw layout with an all-zero animation uniform and every instance uploads the custom value (1, 0, 0, 0), so foliage wind, interactors and distance fade leave instanced drawables whole and still. Instanced parts join the opaque, transparent and SSAO depth passes, frustum and layer culling, visibility ranges, stats and frame capture.
- **Export**: `ExportGLB` (and the deprecated `EncodeGLB`, which exports through it) writes the extension on the node holding the drawable (and its LOD nodes) in both hierarchical and flattened layouts, lists it in `extensionsUsed` and adds it to `extensionsRequired` beside any other required extension, and writes FLOAT TRANSLATION, ROTATION and SCALE accessors only where the source had them or a value differs from identity, plus tightly packed custom attributes without a buffer view target. `ExportUSDZ` has no instancing counterpart it can rely on in AR Quick Look, so it writes one copy of the parts per instance under an Xform holding the instance's transform, and reports instance attributes such as `_COLOR` as skipped `custom_attribute` entries.

## Alternatives considered

- **Expand instances into one drawable per copy at build time**: every existing pass, shadow and export would work unchanged, but 1000 copies would be 1000 draw calls and 1000 meshes' worth of uniforms, which defeats the extension's purpose and fails the one-draw-per-primitive acceptance.
- **A dedicated instanced pipeline family covering the full feature shader**: normal maps, vertex colors, lightmaps and every lobe would work, but it doubles the pipeline matrix for a first version; the foliage path already draws lit, alpha-tested instanced meshes through `InstanceBuffer`.
- **Reject mesh-less instanced nodes**: strict, but the spec calls the case undefined rather than invalid, and exporters emit it on empty transforms.

## Consequences

- **Benefits**: a node instanced 1000 times draws in one call, `_COLOR` tints each instance, and load followed by `ExportGLB` keeps the extension and its accessors.
- **Costs and known limits**: instanced parts cast no shadows (render3d shadow casters take one model matrix per call); they ignore vertex colors, normal maps, lightmaps, coarser LODs, custom shaders and the toon, rim, backlight, anisotropy and transmission lobes; transparent instances are not sorted against each other; morph weights are not applied. Instanced drawables make no `occluder: {mode: model}` occluders (one mesh at the node would hide what stands behind empty space) and take no part in lightmap baking (no per-instance lightmaps), while `lightbake.RenderCamera` traces every instance with its color. `BakeSceneHLOD` treats an instanced object as ineligible, because a proxy holds one copy at the node and would replace the whole set at distance. glTF line and point primitives of an instanced mesh draw once. Under a morph rig the pick collider and node bounds stay at the rest pose of every instance. Physics colliders built straight from glTF and navmesh baking ignore instancing.

## Verification

- `go tool nsgo test ./pkg/gltf/ -- -run MeshGPUInstancing`: decoding of every attribute kind, defaults, mesh-less nodes, and errors for count mismatch, wrong types, empty attributes and bad accessors.
- `go tool nsgo test ./pkg/scenemodel/ -- -run Instanc`: 1000 instances draw in one call with 1000 times the triangles, bounds and collider cover them, per-instance colors and a mirrored instance land at their pixels in two calls, `WorldBounds` covers them, a model occluder skips them, `GeometryChanged` keeps their bounds, and `ExportGLB` round-trips the extension in both layouts and through `EncodeGLB`, `ExportUSDZ` writes every instance in both layouts, and `BakeSceneHLOD` skips the instanced object. Replacing the shader's instance color with white fails the color test.
- `go tool nsgo test ./pkg/render3d/lightbake/ -- -run DrawsEveryInstance`: `RenderCamera` shows both instances in their colors and nothing at the node.
