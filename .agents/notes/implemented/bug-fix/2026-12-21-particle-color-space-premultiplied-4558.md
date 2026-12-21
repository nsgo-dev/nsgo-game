# Agent Note: Color-manage 3D billboard particles like sprites and premultiply straight input in the shader

Status: implemented

## Problem

The 3D particle shaders in `pkg/particles/gpu3d.go` returned the packed instance color, an sRGB-encoded `core.Color`, unchanged, and multiplied it into a texture sample that an sRGB texture had already decoded to linear (#4558). `scenemodel.Renderer` drew them with one pipeline per blend, texture and format, with no linear flag. Under a glow or auto-exposure scene, which forces `LinearOutput` and an HDR target, the sRGB color was taken as linear and came out washed out; on a plain `BGRA8Unorm` or `RGBA8Unorm` target a textured particle wrote the decoded linear texel without re-encoding and came out dark. Sprites in the same renderer (`render3d/billboard_batch.go`) linearize the tint and encode the output unless the pass is linear or the target is sRGB, so particles and sprites of one color disagreed.

`BlendPremultiplied` mapped to `gpu.BlendPremultipliedAlpha()` (source factor 1), while every packer and shader passed straight RGB, so a particle whose `AlphaCurve` reached 0 still added its full color.

## Decision

- Each billboard module (`ParticleWGSL`, `ParticleSoftCircleWGSL`, `ParticleTexturedWGSL`, `ParticleFlipbookTexturedWGSL`) defines `particle_shade`, which returns linear RGB with straight alpha: the tint goes through `particle_srgb_to_linear`, and textures are taken as linear samples. The shared `particleColorWGSL` adds `particle_output(c, encode_srgb, premultiply)`, and four fragment entry points per module (`fs_main`, `fs_main_linear`, `fs_main_premul`, `fs_main_premul_linear`, and the `fs_textured*` equivalents) call it with constant flags.
- `ParticlePipelineOptions.LinearOutput` is new. `NewParticlePipeline` appends `_premul` for `BlendPremultiplied` and `_linear` when `LinearOutput` is set or `ColorFormat.IsSRGB()`, the rule `render3d.NewBillboardPipeline` uses.
- The premultiply happens after the sRGB encode, so on an encoded target a premultiplied particle blends in the same space as `BlendAlpha` (straight red at 0.5 over blue gives 128, 0, 128), and on an sRGB or linear target it blends in linear.
- `NewMeshParticlePipeline` and `NewTrail3DPipeline` get `_premul` entry points as well, so the `BlendPremultiplied` contract (straight `Color`, `ColorCurve` and `AlphaCurve`; the shader premultiplies) holds for every pipeline that takes the enum. Their color space is unchanged: `scenemodel` does not draw them.
- `scenemodel`'s `particlePipeKey` gains `linear`, set to `opts.LinearOutput && shading == ShadingLit` as `billboardPipeKey` is, so the linear lit pass and the encoding unlit pass of a `LinearOutput` renderer, which share format and sample count, never share a pipeline.
- `examples/showcase3d` sets `LinearOutput` on its own particle pipeline, which draws into the scene's linear HDR post target.

## Testing

- `pkg/particles/gpu3d_color_test.go` renders into offscreen `RGBA8Unorm`, `BGRA8Unorm` and `RGBA8UnormSRGB` targets: a 0x808080 tint, and a white tint over an sRGB 0x808080 texture, give 0x808080 for the solid, soft-circle, textured and flipbook modules under both alpha and premultiplied blends, and the linear value 55 under `LinearOutput`. Straight half red over blue gives (128, 0, 128) on an encoded target and (188, 0, 188) on an sRGB target, an `AlphaCurve` ending at 0 fades to the clear color, and the mesh and trail pipelines render premultiplied exactly as alpha-blended.
- `pkg/scenemodel/renderer_particles_srgb_test.go` compares a particle with a `sprite3d` of the same tint through `RecordScene` in a glow scene, on `BGRA8Unorm` and on `RGBA8UnormSRGB`, checks the textured particle's output pixel, checks that a `LinearOutput` renderer holds distinct linear and encoded pipelines after switching shading, and fades a `blend: premultiplied` emitter loaded from YAML. `particles3d_renderer_test.go` now feeds the premultiplied case straight color.

## Alternatives considered

- **Premultiply on the CPU packer and in the GPU pack shader**: the packed bytes are 8-bit, so premultiplying there loses precision at low alpha, and the encode would then run on premultiplied values, which does not match straight-alpha blending on encoded targets.
- **Generate the WGSL per variant in Go**: the modules are exported constants that callers may compile themselves; entry points keep them constants and let one compiled module serve every variant.
- **Map `BlendPremultiplied` to straight alpha blending**: it would hide the mode rather than fix it, and lose its use for additive-to-alpha blends authored with straight colors and partial alpha.

## Consequences

- Particles and sprites of one sRGB color draw the same pixel on encoded, sRGB and linear HDR targets, and editor previews match runtime.
- Callers of `NewParticlePipeline` that draw into a linear HDR target must set `LinearOutput`; a texture passed to the textured modules is read as linear, so color textures should use an sRGB format. Untextured particles on encoded targets are unchanged apart from rounding.
- `BlendPremultiplied` emitters that baked premultiplied RGB into `Color` by hand now darken twice and should switch to straight colors.
