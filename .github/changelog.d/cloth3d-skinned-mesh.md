### Added

- `scenemodel`: simulate a skinned or rigid mesh with `cloth3d.mesh`, keeping each vertex within a per-vertex max distance of its skinned position and in front of a backstop read from vertex attributes (`maxDistanceAttribute`, `backstopAttribute`) (#4099).
- `physics3d`: `SoftWorld.AddAnchor` ties particles to animated anchors with a max distance and a backstop, moving them smoothly across substeps (#4099).

