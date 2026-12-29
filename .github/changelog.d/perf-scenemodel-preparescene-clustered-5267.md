### Changed

- `game/pkg/scenemodel`, `game/pkg/render3d`: eliminated O(N^2) `HasLightmaps` scans during skinned-part registration, cached per-handle lightmap/skinned/morph indices and per-frame drawable transforms across `PrepareScene`, removed redundant `Material` struct value copies in per-frame pipeline/blend classification, and cached stationary camera/light state in `ClusteredLightSystem.Update` to skip redundant cluster rebuilds and GPU buffer uploads (#5267).
