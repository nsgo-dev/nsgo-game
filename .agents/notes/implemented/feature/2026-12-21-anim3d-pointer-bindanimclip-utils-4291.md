# Agent Note: Runtime KHR_animation_pointer, Standalone 3D animclip Binder, and Clip Utilities (#4291)

Status: implemented

## Problem

Three gaps existed across the 3D animation stack (`pkg/anim3d`, `pkg/animclip`, `pkg/scenemodel`, and `pkg/cutscene`):

1. `pkg/gltf` parsed `KHR_animation_pointer` channels into `gltf.Animation.Pointers`, but neither `anim3d.Player` nor `anim3d.Clip` / `Pose` evaluated, crossfaded, or forwarded them to live `scenemodel` materials, UV transforms, lights, or cameras (or `cutscene.TimelinePlayer`).
2. `pkg/animclip` lacked built-in registrations for `visible`, `material.uv*`, `light.*`, and `camera.*`, and `pkg/scenemodel` had no standalone `animclip.Binder` to drive 3D scenes outside `cutscene.TimelinePlayer`.
3. `pkg/anim3d` lacked clip slicing (`Subclip`), additive clip baking (`MakeClipAdditive`), and ping-pong playback (`LoopPingPong`) with reversal-accurate event firing.

## Decision

### 1. Exchange `KHR_animation_pointer` samples as `[]gltf.PointerSample` without mutating `*gltf.Document`

`anim3d.Player` pre-indexes every unique JSON pointer across all animations in a `*gltf.Document` and reads rest values from the document at construction time without mutating it. `Player.PointerPose()` returns the current `[]gltf.PointerSample` values, crossfading channels missing on one side against their document rest values and restoring rest values on `Stop`. `ClipFromGLTF` preserves `gltf.Animation.Pointers` on `Clip.Pointers` along with rest snapshots, and also feeds node `translation`, `rotation`, `scale`, and `weights` pointers into the clip's joint and morph tracks after the ordinary channels, as `Player` applies them, so skinning from a `StateMachine` pose matches `Player`; and `Pose.Pointers` (`Pose.PointerSamples()`) flows through `StateMachine`, `BlendSpace1D`/`2D`, `LayerStack`, `BlendPoses*`, `ModifierStack`, and `SpringBones`.

In `pkg/scenemodel`, `(*Model).ApplyPointers` and `(*Built).ApplyPointers` apply `[]gltf.PointerSample` directly to live `Material`, `Light`, `Camera`, and node instances, tracking per-material emissive factor/strength and per-light/camera live components so partial updates compose accurately without touching `*gltf.Document`. All texture slots on a material share one `Material.UVTransform` and `Material.UVRotation` (packed into `PBRDrawUniform.emissive.w` alongside the alpha-blend flag to keep `PBRDrawUniformSize` at 224 bytes, and applied in `Renderer` shaders in glTF `T * R * S` order). When a glTF material has animated `KHR_texture_transform` pointers, `scenemodel.Build` skips baking static `KHR_texture_transform` into vertex UVs and initializes `Material.UVTransform` / `UVRotation` from the animated slot instead, preventing double UV transforms; the untransformed UVs keep the transform's `texCoord` override. `pkg/cutscene/timeline_gltf.go` routes node-targeting pointers through its unified node/morph blending paths and applies material/light/camera pointers through `ApplyPointers`.

### 2. Align `animclip` 3D property names with `cutscene` and bind directly in `scenemodel.BindAnimClip`

`pkg/animclip` registers `visible`, `material.uvOffsetX`, `material.uvOffsetY`, `material.uvScaleX`, `material.uvScaleY`, `material.uvRotation`, `light.color`, `light.intensity`, `light.range`, `light.innerCone`, `light.outerCone`, `camera.fov`, `camera.orthoHeight`, `camera.near`, and `camera.far` (matching existing `sceneformat` and `cutscene` property conventions, including negative `camera.near` on orthographic cameras and leaving non-built-in `camera.*` names such as custom `camera.zoom` to fall through to component fields). `Lookup` resolves a built-in `light.*` or `camera.*` name to the field of a registered `light` or `camera` component that has it, since such tracks animated component fields before these properties existed. `BindScene` (2D) refuses `light.*` and `camera.*` alongside `material.*`.

`scenemodel.BindAnimClip(built, self)` lives in `pkg/scenemodel` (which already imports `pkg/anim3d` and `pkg/gltf`, avoiding any import cycle with `pkg/animclip`) and registers live getters and baseline snapshots via `animclip.Property.SetBindReader` so `capture: true`, `CaptureBaseline`, and `RestoreBaseline` work identically to 2D scenes.

### 3. Match `MakeClipAdditive` rotation order to `MakeAdditivePose` and track ping-pong phase explicitly

`MakeClipAdditive(clip, refTime, refClip...)` computes `deltaRot = q(t) * q_ref^-1` (matching `MakeAdditivePose` and `ApplyAdditivePose` in `pkg/anim3d/layers.go`), subtracts translation/morph/pointer reference values, and divides scale by reference scale so composing the reference pose with the additive clip reproduces the original pose even for non-commuting rotations.

`Subclip(clip, name, startSec, endSec)` slices TRS, morph, pointer, and event tracks into `[0, endSec - startSec]` with interpolated boundary keyframes. Because glTF `CUBICSPLINE` tangents are stored as time derivatives (`dp/dt`), interior tangents are invariant under sub-interval reparameterization, boundary splits evaluate `dp/dt` directly, and original endpoint tangents exposed when `startSec < times[0]` or `endSec > times[n-1]` are zeroed so constant hold regions stay flat.

`LoopMode` (`LoopOnce`, `LoopRepeat`, `LoopPingPong`) preserves backward compatibility with `Clip.Loop` and `Player.SetLoop`: `EffectiveLoopMode` prefers explicit `LoopMode` and falls back to `Loop`. `Player` and `CollectClipEventsWithMode` track ping-pong cycle phase in `[0, 2*Duration)` so forward/reverse direction and boundary reversals at `0` and `Duration` fire events deterministically without double-firing.

## Alternatives considered

- **Mutating `*gltf.Document` in place for `KHR_animation_pointer`**: Rejected because multiple `anim3d.Player` instances and `scenemodel.Built` scenes share one cached `*gltf.Document` from `scenemodel.Assets`; mutating the document causes cross-instance corruption and data races under `-race`.
- **Putting `BindAnimClip` in `pkg/animclip` or defining a new `anim3d.PointerSample` type**: Putting `BindAnimClip` in `pkg/animclip` would introduce an import cycle with `pkg/scenemodel` (or require a large mirror interface). Reusing `gltf.PointerSample` avoids conversion allocations between `pkg/gltf`, `pkg/anim3d`, `pkg/scenemodel`, and `pkg/cutscene`.
- **Using right-multiplied rotation deltas (`q_ref^-1 * q(t)`) in `MakeClipAdditive`**: Rejected because `anim3d.ApplyAdditivePose` applies additive rotations on the left (`Slerp(I, delta, w) * base`); mismatching the convention breaks non-commuting multi-axis rotations.

## Consequences

- Callers animating glTF materials, UVs, lights, or cameras via `KHR_animation_pointer` get race-free per-instance playback in both `anim3d.Player` + `scenemodel.ApplyPointers` and `cutscene.TimelinePlayer` without duplicating `*gltf.Document`.
- Standalone 3D `animclip.Player` usage via `scenemodel.BindAnimClip` stays consistent with `cutscene.TimelinePlayer` across transforms, materials, UVs, morphs, lights, cameras, and component fields.
- Existing code setting `Clip.Loop = true` or `Player.SetLoop(true)` continues to behave identically while callers opting into `LoopPingPong` get deterministic oscillation and event dispatch.
