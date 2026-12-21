### Added

- `pkg/importsettings`, `pkg/tooling/assetbuild`, `internal/releaseplan`, `cmd/game`: apply per-platform `image.targets` overrides and aspect-preserving `image.maxSize` downscaling via `importsettings.Image.ForPlatform`, `assetbuild.Builder.Platform`, `game assets -platform`/`-preset`, and `releaseplan.PreparePresetBuild` (#4416).
- `pkg/tooling/assetbuild`: apply `model.skipNodes` (subtree pruning with safe scene, skin, and animation index remapping), `model.clips` (renaming, loop extras, and frame slicing), and `model.fps` (animation keyframe resampling) when packing GLBs (#4416).
- `pkg/tooling/assetbuild`, `cmd/game`: parallelize independent asset targets via `assetbuild.Builder.Jobs` and `game assets -jobs` with deterministic report ordering, cache output, and error aggregation (#4416).
- `cmd/game`, `internal/releaseplan`: expose unreferenced asset reporting in `game check -unused` and opt-in release pruning in `game release -prune-unused`, both supporting `-keep` glob patterns backed by `refs.Project.UnreferencedAssets` (#4416).
