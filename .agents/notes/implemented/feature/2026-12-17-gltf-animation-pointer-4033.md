# Agent Note: Load, sample and export KHR_animation_pointer channels

Status: implemented

## Problem

`gltf.Load` accepted only `translation`, `rotation`, `scale` and `weights` as animation target paths and failed the whole file on any other, so a GLB whose clips animate material, light or camera properties through `KHR_animation_pointer` (Blender 4 and later, and Kiln's `matanim`) could not be loaded at all, and `scenemodel.ExportGLB` had no way to write such channels (#4033).

## Decision

- **`pkg/gltf`**: a channel whose path is `pointer` is read from `target.extensions.KHR_animation_pointer.pointer` into `Animation.Pointers` (`PointerChannel`), never into `Animation.Channels`, so every consumer that walks node channels (`anim3d`, `cutscene`, `samplegltf`) sees the same channels it saw for the file without pointers. A pointer channel shares the sampler decoding of node channels (`loadAnimationSampler`); its output accessor must be SCALAR to VEC4, a SCALAR output holds every value of the property per key (the whole array for `/nodes/<i>/weights`, as core morph weights do), and its pointer an RFC 6901 pointer below the root, and a pointer target that also names a node fails the load. `Animation.Duration` includes pointer key times, because the clip lasts until its last key. `ExtAnimationPointer` is accepted in `extensionsRequired`.
- A channel with any other path is left out and listed in `Animation.Skipped`, because a path from an unread extension animates nothing the document holds.
- `PointerChannel.Sample` reuses `AnimationChannel.Sample` with the weights path for component-wise interpolation, and with the rotation path (slerp) for `/nodes/<i>/rotation`. `Document.SetPointer` writes the properties a scene commonly animates (material factors, `KHR_materials_emissive_strength`, `KHR_texture_transform` offset, scale and rotation of the core texture slots, punctual light color, intensity, range and cone angles, camera projection values, node TRS and weights) and returns false without changing anything for other pointers, indices out of range or value counts that do not match. `Animation.Apply` calls it for each pointer channel after the node channels.
- **`pkg/scenemodel`**: `GLBAnimation.Pointers` (`GLBPointerChannel`) carries pointer tracks sampled at the clip's `Times` or their own ([per-channel times and interpolation](2026-12-23-glb-channel-times-interpolation-4969.md)). `ExportGLB` writes each as a `KHR_animation_pointer` channel, LINEAR unless the track sets its interpolation (a weights array as a SCALAR output of any length, other properties as SCALAR to VEC4) whose pointer indexes the exported GLB, and records a pointer whose node, material, camera or (with `ExportOptions.Lights`) `KHR_lights_punctual` light index the GLB does not hold, or which targets anything else, as `animation_channel` in `ExportReport.Skipped`. `EncodeGLB` leaves pointer tracks out, as it leaves out weights.

## Alternatives considered

- **Keeping pointer channels in `Animation.Channels` with `Path: "pointer"` and `TargetNode: -1`**: one list is simpler to walk, but `cutscene`, `anim3d` and other callers switch on `Path` and some do not check `TargetNode`, so each would have to learn to skip the new path; a separate list keeps node playback unchanged by construction.
- **Only skipping pointer channels with a warning**: the issue's minimum, but it would leave Kiln's material animations unreadable and drop data on every load-export round trip.
- **Remapping pointer indices from scene entities in `ExportGLB`** (a `MaterialID` or camera node instead of a raw index): it would let `cutscene.SampleGLTFAnimation` carry a source model's pointer channels into an export, but needs a mapping from source glTF materials to built parts that `Part` does not keep; the exported index is what the caller who writes pointer tracks already knows.

## Consequences

- **Benefits**: Blender and Kiln GLBs with material, light and camera animation load, their node and skin clips play as before, and the pointer values can be sampled or applied to the document and exported again.
- **Costs and known limits**: a built scene (`scenemodel.Renderer`, `Built.Lights`, `Built.Cameras`) does not play pointer channels yet, and `cutscene.SampleGLTFAnimation` does not carry them into `GLBAnimation`, so a load, build and export round trip drops them unless the caller fills `GLBAnimation.Pointers`. Pointers to `KHR_materials_*` lobes other than emissive strength are kept and sampled but `SetPointer` ignores them.
- **Verification**: `pkg/gltf/pointer_test.go` (`TestLoadAnimationPointer`, `TestAnimationPointerSampleAndApply`, `TestAnimationPointerNodeRotation`, `TestAnimationPointerNodeWeights`, `TestSetPointerNullEmissiveStrength`, `TestSetPointerRejects`, `TestLoadAnimationPointerErrors`, `TestLoadRequiredAnimationPointer`) and `ExampleAnimation_SamplePointers`; `pkg/scenemodel/export_glb_pointer_test.go` (`TestExportGLBAnimationPointers`, `TestExportGLBAnimationPointerWeights`, `TestExportGLBAnimationPointerErrors`).
