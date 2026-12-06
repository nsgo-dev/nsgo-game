### Added

- `gltf`: `Animation.ValidateForExport` checks a sampled animation against glTF 2.0's rules before it is encoded: at least one channel and keyframe, supported paths, strides and interpolations, finite, strictly increasing times, finite values, value counts matching the interpolation, and unit quaternions for rotations (#3274).
