### Added

- `pkg/resource`, `pkg/proctex`, `pkg/scenemodel`: a material file's `procedural` field generates its base color texture from a checker, gradient or tileable noise spec instead of an image, byte-identical on every platform and shared between materials with the same spec (#3219).
