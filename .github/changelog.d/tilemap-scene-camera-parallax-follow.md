### Added

- `game/tilemap`: `Camera.ZoomAt`, `Camera.ZoomBy`, `Camera.InterpolatedZoom`, `Camera.PixelSnap`, and `Camera.SubpixelOffset` for cursor-anchored zoom, smooth fixed-step zoom interpolation, and pixel-aligned camera transforms (#4330).
- `game/scene`, `game/sceneformat`: `IgnoreCameraZoom`, `IgnoreCameraRotation`, optional parallax scroll limits (`LimitBeginX`/`LimitBeginY`, `LimitEndX`/`LimitEndY`), and `FollowViewport` / `FollowViewportScale` on `SpaceScreen` layers across draw, hit-testing, YAML round-trip, inheritance, merge, and partitioning (#4330).
