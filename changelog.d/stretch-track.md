### Added

- `pkg/cutscene`, `pkg/tooling`: add the built-in 3D `stretch` timeline track (`TrackStretch`) that aims a scene object's local axis (`x`, `y`, `z`, `-x`, `-y`, `-z`) at a target object or world point and scales it to span the distance with configurable volume preservation (`xz`, `x`, `z`, `none`), `restLength`, `bulge`, and `easeIn`/`easeOut` blending, validated in `cutscene.Parse`, `cutscene.NewTimelinePlayer`, `assetcheck` (`game check`), `tooling/refs`, and `cutscene.v2.json` (#3256).
