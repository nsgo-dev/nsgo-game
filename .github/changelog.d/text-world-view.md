### Added

- `game/pkg/render3d`: `TextView` builds the `text.WorldView` that world-space text is projected through from a `scene3d.Camera` (#4193).

### Changed

- **Breaking**: `game/pkg/text` takes a `text.WorldView` in place of `*scene3d.Camera` in `SDFFont.LayoutWorld`, `DrawWorld` and `AppendWorldQuads`, so importing `text` no longer links `scene3d`, `save`, `sound`, `nsgo/gpu` or `nsgo/audio`; wrap a camera with `render3d.TextView(cam)` (#4193).
