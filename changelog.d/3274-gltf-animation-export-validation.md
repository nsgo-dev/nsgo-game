### Added

- `gltf`: `Animation.ValidateForExport` checks a sampled animation against glTF 2.0's rules before it is encoded: at least one channel and keyframe, supported paths, strides and interpolations, finite, strictly increasing times, finite values, and value counts matching the interpolation (#3274).
