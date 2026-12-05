# Agent Note: glTF animation export validation lands before the GLB encoder

Status: implemented

## Problem

#3274 asks for a scene-to-GLB exporter: `scenemodel.EncodeGLB` with `GLBExportOptions`, `cutscene.SampleGLTFAnimation` to bake timelines into sampled channels, and `game export glb`. All three write `gltf.Animation` values, and each would otherwise grow its own checks for what glTF 2.0 accepts in an animation. `pkg/gltf` only reads files today: `AnimationChannel.Sample` silently returns an empty sample for a channel with no keyframes or too few values, so nothing in the package says which animations are writable.

## Decision

`gltf.Animation.ValidateForExport` is the one place that decides whether an animation can be encoded. It returns an error for a nil animation, an empty name, no channels, and, per channel, a negative target node, an unknown path or interpolation, a stride that does not fit the path (3 for translation and scale, 4 for rotation, positive for weights), no keyframes, a NaN, Inf, negative or non-increasing time, a value count other than keyframes times stride (times 3 for CUBICSPLINE), or a NaN or Inf value. Errors name the channel and index, like the package's decode errors. It does not mutate or reorder channels.

This change lands only the validator. The encoder, its options type, the timeline sampler and the CLI stay in #3274, which this change does not close; the options type is added together with `EncodeGLB` so its fields are the ones the encoder reads.

## Alternatives considered

- Validating inside the future `EncodeGLB` only: keeps the API smaller, but the sampler and any other writer would repeat the rules, and the rules could not be tested before the encoder exists.
- Adding `scenemodel.ExportOptions` now as a placeholder for the encoder's options: an earlier revision did, but no code read its fields and they differed from the issue's `GLBExportOptions`, so it would have become public API the encoder had to keep or break.
- Checking that rotation outputs are unit quaternions: glTF readers normalize after interpolation, and a sampler that slerps already produces unit values, so the check would reject files that load correctly for little benefit.
- Checking a weights stride against the mesh's morph target count: the animation alone does not know the target mesh, so that check belongs in the encoder, which has the scene.

## Consequences

Writers get one function to call before encoding, and malformed sampled data (an empty channel, a NaN from a broken curve) is refused with a path to the bad element instead of being written into a file other tools reject. The cost is one more exported method on `gltf.Animation` whose rules must track the encoder once it exists; the weights stride stays unchecked until then. `pkg/gltf/animation_export_test.go` covers every error branch and valid LINEAR, STEP, CUBICSPLINE and weights channels.
