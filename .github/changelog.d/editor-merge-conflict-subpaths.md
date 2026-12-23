### Fixed

- `game/editor`: resolving a scene merge conflict below a nested override field (such as `canvasGroup.alpha`, `limits.x.min`, `light.color` or a layer override's `tilemap.offsetX`) copies only that value from the chosen side, keeping the other side's edits to the field's siblings, and `sceneformat.ApplyConflictPath` exposes the same path-exact copy (#4973).
