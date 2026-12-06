### Added

- `pkg/postfx`: `ChromaticAberrationEffect` and deterministic float32-exact `FilmGrainEffect` with matching CPU `Reference` functions, pre-parsed built-in Kage templates, and fused WGSL support in `Over` and `OverScreen` (#3243).
- `pkg/sceneformat`, `pkg/scenemodel`: `environment.lens` (`distortion`, `chromaticAberration`, `vignette`, `grain`) in `version: 4` scenes with validation, schema definitions, merge/clone support, resolved `Environment.Lens`, and `(Environment).LensChain(frame)` returning a cached `*postfx.Chain` and uniforms (#3243).
