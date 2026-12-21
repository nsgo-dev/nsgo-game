// Package lightbake is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package lightbake is an offline, pure-Go 3D lightmap and light probe baker
// invoked by `game bake lightmaps <scene.yaml>`.
//
// It unwraps non-overlapping UV2 charts for static meshes lacking TEXCOORD_1,
// packs charts into lightmap atlases with texel padding, path-traces direct
// lighting from `bake: static` lights plus multi-bounce indirect lighting,
// sky light, emissive surfaces, ambient occlusion, and optional directional
// (L1 SH) lightmaps over a static BVH, applies edge-stopping denoising and
// texel dilation, bakes a LightProbeGrid for dynamic objects, and emits a
// versioned YAML sidecar (*.lightmaps.yaml) alongside RGBM PNG or Radiance
// .hdr atlases and optional glTF-style .bin UV2 buffers.
//
// The same tracer also renders a camera's view of a scene as an offline reference image beside the rasterizer ([RenderCamera], [RenderCameraImage], and `game render -renderer pathtrace`), and exposes its binned-SAH [BVH] directly for plain triangle soups ([NewBVH]) and batched CPU/GPU closest-hit and any-hit queries ([BVH.TraceBatch]).
//
// Game runtimes never import this package; runtime scenes load the baked
// outputs directly through pkg/render3d and pkg/scenemodel.
package lightbake
