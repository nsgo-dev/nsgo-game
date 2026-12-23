### Added

- `pkg/render3d`, `pkg/sceneformat`, `pkg/scenemodel`: add per-object `ReceiveShadow` opt-out (`VisibilityNoReceiveShadowBit`, `NoReceiveShadow`, v4 YAML `receiveShadow`), transparent `ShadowCatcherMaterial`/`ShadowCatcherPipeline`/`ShadowCatcherWGSL` receiving directional/CSM, spot, and point shadows, and orthographic ground `ContactShadowPass` with separable Gaussian blur and static bake/dynamic update modes (#4269).
