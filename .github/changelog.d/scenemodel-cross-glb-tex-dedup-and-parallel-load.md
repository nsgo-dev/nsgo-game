### Changed

- `game/scenemodel`: deduplicate byte-identical embedded glTF textures across distinct models by SHA-256 content digest and sampler configuration in `Assets` and per-build fallbacks, and parallelize unique model loading via per-path singleflight in `Assets.Model` and concurrent pre-warming in `Build`/`BuildObject` (#5227).
