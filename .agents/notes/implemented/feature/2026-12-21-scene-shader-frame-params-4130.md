# Agent Note: Frame time and per-object parameters for scene shader materials

Status: implemented

## Problem

A scene material's `.wgsl` or `.kage` shader could read the camera and its own `params`, nothing else. It had no clock, so a hologram, a water surface or a pulsing marker could not animate, and its parameters lived on the material, so two objects sharing a material drew identically and game code had no way to change a value at runtime without building a second material (#4130, a follow-up to #1386).

## Decision

`render3d` adds a frame uniform: `FrameUniform` (`time` and `delta` in seconds, a `frame` counter, padded to 16 bytes) is declared by `FrameWGSL` at `@group(0) @binding(1)`, next to the camera at binding 0. `FrameBuffer` owns the buffer and a bind group that binds an existing `CameraBuffer`'s buffer at 0 and the frame buffer at 1, so a custom pipeline binds one group 0 and every other pipeline keeps the camera-only layout it had. `CustomShaderDesc.Frame` adds binding 1 to the material's group-0 layout and, when the WGSL or Kage source reads a field of `frame` (comments stripped), prepends `FrameWGSL` after `CameraWGSL`; a source that never reads a field of `frame` compiles exactly as before, while one that declares its own module-scope `frame` and reads a field of it collides with `FrameWGSL` and must rename it.

`CustomMaterial.NewInstance` returns a `CustomMaterialInstance`: its own uniform bytes and buffer, starting from the material's values, with the material's typed setters and an `ApplyMap` that refuses textures and storage buffers. It shares the material's pipeline, textures and samplers, rebuilding its bind group only when the material's textures change, and `Sync` uploads only when the bytes differ, so an unchanged instance costs nothing per frame. The setters were split into writers over a byte slice so the material and its instances validate and pack values through one code path.

`sceneformat` adds the version 4 object field `shaderParams` (`ShaderParamsDoc`, maps by kind: `float`, `vec2`, `vec3`, `vec4`, `color`), validated for finite values, parseable colors and a name used under one kind only. `ObjectOverride.ShaderParams` replaces the whole value, an empty one clearing it, and merge treats it as one value, as `morphWeights` does.

`scenemodel` builds every custom material with `Frame: true` and the renderer's `FrameBuffer` layout. `Prepare` (once per frame, in the view-independent preparation the stereo `PrepareFrame` path shares) writes `frame.time` from the time `Built.SeekTime` last set (which `RenderImage` sets from `RenderImageOptions.Time`), `frame.delta` as its change since the previous `Prepare`, and the frame counter. For each part, `Prepare` reads the owning object's `ShaderParams` as it reads its tint and, when set, keeps a `CustomMaterialInstance` per material variant on the part, resets it to the material's values and applies the object's, so the draw path binds the instance in place of the material. A custom part binds the camera and frame group at group 0, and every draw path (draw lists, blended parts, batched and unbatched opaque parts, including the instanced batches that skip `drawResolved`) binds the camera group back before the next built-in pipeline draws and when it ends, since WebGPU rejects a group whose layout the pipeline does not declare. `Built.SetShaderParam(object, name, value)` edits the object's document, checking the value's kind against what the object's materials declare, and the next `Prepare` uses it. `Build` reports a name no custom material of the object declares under that kind as a field error at `shaderParams.<kind>.<name>`.

## Alternatives considered

- **A third binding in the shared camera group for every pipeline**: one layout everywhere, but every built-in pipeline, cache key and golden image would change for a value only custom shaders read.
- **Wall-clock time in the renderer**: simpler to wire, but renders would no longer be reproducible; scene time from `SeekTime` gives the same image for the same time, which `RenderImage` goldens and replays rely on.
- **One `CustomMaterial` per object with parameters**: no new type, but each object would compile and cache its own pipeline variant; an instance only adds a uniform buffer and a bind group.
- **Project-level global parameters**: the issue lists them as optional; `frame` and per-object values cover the acceptance, and a global block can follow if a project needs one.

## Consequences

- **Benefits**: scene shaders can animate deterministically, objects sharing one material draw with their own values, and games change those values at runtime through `Built.SetShaderParam` without rebuilding the scene.
- **Costs**: each part of an object with `shaderParams` holds a small uniform buffer per material variant it draws with, counted in the renderer's resident buffer bytes. Textures cannot be set per object. The editor carries the field through overrides and its 3D look key but has no inspector for it.
- **Testing**: `pkg/render3d/frame_test.go` checks the encoded layout against `FrameWGSL`, the preamble rules and a rendered read of the frame buffer; `pkg/render3d/custom_material_instance_test.go` renders two instances of one material with different values. `pkg/sceneformat/shader_params_test.go` covers validation paths, the round trip, override replace and clear, and merge. `pkg/scenemodel/shader_params_test.go` renders two objects sharing a WGSL and a Kage material with different values, changes one through `SetShaderParam`, renders `frame.time` at two `RenderImage` times and two `SeekTime` values, and checks the build errors; `pkg/scenemodel/shader_params_internal_test.go` reads the recorded commands to check that an instanced opaque batch drawn after a custom part has the camera group at group 0.
