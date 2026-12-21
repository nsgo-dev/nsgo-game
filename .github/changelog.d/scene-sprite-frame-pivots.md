### Fixed

- `game/sceneformat`, `game/animclip`: a scene sprite draws about its atlas frame's pivot when the object leaves `originX` and `originY` unset, and a frame change from an animation, `Sync` or the new `BuiltObject.SetSpriteFrame` applies the new frame's pivot (#4237).

### Added

- `game/sceneformat`: version 4 scenes accept `sprite.ignorePivot` to keep a zero `originX`/`originY` over a pivoted frame, and `ObjectDoc.SpriteOrigin` reports the origin a sprite draws about (#4237).
