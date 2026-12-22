### Added

- `game/scene`: add stateful `PointerDispatcher` and `PointerEvent` (`PointerDown`, `PointerUp`, `PointerMove`, `PointerEnter`, `PointerLeave`, `PointerCancel`, `PointerWheel`), `EventMode` (`EventAuto`, `EventPassive`, `EventNone`), pointer capture, propagation control, hover/drag `Cursor()` resolution, and `AlphaHit` / `AlphaHitAffine` / `SpriteAlphaContains` pixel-alpha picking (#4328).
- `game/sceneformat`: extend `BuiltScene.HitTest` / `HitTestAll` for `polygon2d`, `line2d`, `Sprite.Frame.Shapes`, optional alpha-threshold picking, flipped sprites around non-centered origins, and `RepeatX`/`RepeatY` layers, and add `BuiltScene.PointerDispatcher()` with hierarchical capture/target/bubble propagation along `BuiltObject.Parent` chains (#4328).

### Changed

- `game/sceneformat`: `BuiltScene.HitTest` / `HitTestAll` now test sprite objects against their frame's `Shapes` when the frame defines them (instead of the untrimmed frame bounds), honor sprite and frame flips around the origin, no longer hit sprites whose `Alpha` is 0, now hit `polygon2d` and `line2d` objects, and skip objects set to `scene.EventNone` or `scene.EventPassive`; set `BuiltObject.HitMode` to `HitBounds` to keep frame-bounds picking (#4328).
