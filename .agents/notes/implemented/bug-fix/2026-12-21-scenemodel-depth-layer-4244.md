# Agent Note: Carry material depth layers through scenes

Status: implemented

## Problem

`gltf.Material.DepthLayer` and render3d's built-in pipelines already resolve coplanar overlays ([2026-12-10-render3d-coplanar-depth-layer](../feature/2026-12-10-render3d-coplanar-depth-layer.md)), but a model loaded through a scene file lost the tag (#4244). `scenemodel.Material` had no depth layer, `gltfObject.gltfMaterial` never read `extras.depthLayer`, material files had no key for it, and `scenemodel.Renderer` draws parts with its own WGSL, not render3d's lit pipelines. Its per-part draw uniform is `render3d.PBRDrawUniform`, whose `visibility.w` (where render3d keeps the layer) scenemodel already reuses for the occlusion strength and the toon parameters, and whose spare normal-matrix words carry the toon specular and face shadow.

## Decision

- `scenemodel.Material.DepthLayer` is filled from a glTF material's `extras.depthLayer` (or `depth_layer`, clamped with `render3d.ClampDepthLayer`; a malformed value fails `Build` as it fails render3d's glTF path) and from a material file's new `depthLayer` key (`resource.Material.DepthLayer`, validated to `[-16, 16]`, refused next to `shader` because custom shaders never apply it, and cleared by the editor's `clearBuiltinShading`).
- Every part draw buffer starts with `sceneDrawUniformSize` (`render3d.PBRDrawUniformSize + 16`) bytes: render3d's block followed by `draw_ext` at `drawExtOffset`, whose `x` is the clamped depth layer and `yzw` zero. A transmissive part's `trans_params` and `volume_attenuation` follow it (`sceneTransDrawUniformSize`), so the layer sits at the same offset in every buffer and the shared prepasses read it from transmissive and opaque parts alike. `encodeDrawUniform` writes it, fur writes zero, and the main, transmissive, skinned and foliage bind groups bind at least `sceneDrawUniformSize`. The lit, unlit, toon, linear, auxiliary, normal-mapped and vertex-colored variants, their GPU-skinned and instanced-batch forms, the transmissive shader, the SSAO depth prepasses and the SSR normal prepass declare `draw_ext` and call render3d's `apply_depth_layer` with `camera.proj`. `TestDrawUniformWGSLPlacesDrawExtAtDrawExtOffset` and `TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform` pin the offsets.
- Clip-plane draw buffers copy the whole encoded draw uniform, `draw_ext` included, and put `clip_global` and `clip_local` after it, and `withSceneClipPlanesWGSL` adds `draw_ext` to shaders whose block stops before it (outlines), so clipped and unclipped parts read the layer and the planes at the same offsets. The surface-map pipeline has its own full 768-byte `SceneSurfaceUniform`, so it carries the layer's f32 bits in the spare `layer_meta.y`. Tint-mask colors (`tintDrawUniformSize`) and a toon part's `toon_rim` and `toon_ext` (`sceneToonDrawUniformSize`, after the clip planes in a clipped toon shader) follow `draw_ext` too, and `EXT_mesh_gpu_instancing` drawables size their draw buffers to `sceneDrawUniformSize`.
- Automatic instanced batches share one draw uniform per batch, so `batchInstCompatKey` includes the clamped layer and parts with different layers never merge.
- The prepasses apply the layer because the SSR normal pass tests against the main depth buffer with `CompareLessEqual`; an unbiased overlay there would fail against its own biased depth and leave the base's normal under it.
- Lightmapped parts draw through render3d's `PBRLightmap*` pipelines, which already read `Material.DepthLayer`, so `setupHandleLightmaps` and `syncLightmapMaterial` copy it into the part's `render3d.Material`.
- `ExportGLB` writes a non-zero layer as the material's `extras.depthLayer`, so an exported model reads back the same layer.

## Alternatives considered

- **Pack the layer into an existing word** (`visibility.y`'s high bits, `pbr_params.w`, `emissive.w`): `visibility.y` bits 18-31 already hold the lit decal owner tag, and the flag words are read as `> 0.5` by many shaders; packing would touch every reader and make the encoding fragile.
- **Hardware `DepthBias` per pipeline**: fixed per `gpu.Pipeline`, so each distinct layer would need its own pipeline variant on top of scenemodel's culling, blend, mirror, toon and normal-map bits.
- **Draw order only**: does not help a coplanar overlay drawn first or one sitting a hair behind its base, which is what exported geometry usually has.
- **Automatic coplanar resolution for a scene's static geometry** (`ResolveStaticCoplanarConflicts`): the issue lists it as optional; scenemodel does not build static mega batches, so it would need its own coplanarity detection, and authored layers cover the decal, sign and marking cases the issue is about.

## Consequences

- Overlays tagged in Kiln or Blender keep their layer in scenes, and scenes without layers encode a zero `draw_ext.x`, which `apply_depth_layer` returns unchanged.
- Every part's draw buffer grows by 16 bytes; shaders that still declare the 224-byte block (outline, terrain foliage, render3d's shadow passes) bind a prefix of it.
- Custom shader parts, terrain foliage, fur and outlines ignore the layer.
