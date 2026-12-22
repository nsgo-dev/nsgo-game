### Added

- `game/anim3d`: evaluate and crossfade glTF `KHR_animation_pointer` channels without mutating `*gltf.Document`, add `LoopMode` (`LoopOnce`, `LoopRepeat`, `LoopPingPong`) with reversal-safe event firing, add `Subclip` and `MakeClipAdditive` clip utilities, and drive `ClipFromGLTF` joints and morphs from node pointers as `Player` does (#4291).
- `game/animclip`: register `visible`, `material.uvOffsetX/Y`, `material.uvScaleX/Y`, `material.uvRotation`, `light.*`, and `camera.*` properties with `IsLight`, `IsCamera`, and `IsMorph` helpers, keeping the fields of registered `light` and `camera` components that share their names (#4291).
- `game/scenemodel`: add `Model.ApplyPointers` / `Built.ApplyPointers` for live `KHR_animation_pointer` material, UV, light, camera, and node animation and export `BindAnimClip` for standalone 3D `animclip.Player` playback (#4291).
- `game/cutscene`: wire glTF `KHR_animation_pointer` tracks and `material.uv*` animation properties into `TimelinePlayer` (#4291).
