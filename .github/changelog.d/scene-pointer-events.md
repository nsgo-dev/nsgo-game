### Added

- `game/scene`: add stateful `PointerDispatcher` and `PointerEvent` (`PointerDown`, `PointerUp`, `PointerMove`, `PointerEnter`, `PointerLeave`, `PointerCancel`, `PointerWheel`), `EventMode` (`EventAuto`, `EventPassive`, `EventNone`), pointer capture, propagation control, hover/drag `Cursor()` resolution, and `AlphaHit` / `AlphaHitAffine` / `SpriteAlphaContains` pixel-alpha picking (#4328).
- `game/sceneformat`: extend `BuiltScene.HitTest` / `HitTestAll` for `polygon2d`, `line2d`, `Sprite.Frame.Shapes`, optional alpha-threshold picking, flipped sprites around non-centered origins, and `RepeatX`/`RepeatY` layers, and add `BuiltScene.PointerDispatcher()` with hierarchical capture/target/bubble propagation along `BuiltObject.Parent` chains (#4328).
