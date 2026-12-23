### Fixed

- `game/editor`: choosing Theirs for a tilemap, layer or connection merge conflict takes theirs' value for every field Merge reports, such as `offsetX`, a layer's `limitBeginX` or `ySortOrigin`, instead of silently keeping Mine (#4977).
- `game/sceneformat`: `Merge` names the layer or object on `visibilityLayers` and `dataLayers` conflicts, so the editor can resolve them (#4977).
