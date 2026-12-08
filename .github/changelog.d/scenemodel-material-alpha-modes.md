### Fixed

- `game/scenemodel`: map a material file's `alpha.mode` (`opaque`, `cutout`, `hash`, `blend`) and `alpha.cutoff` onto `scenemodel.Material` and `Renderer` (lit, unlit, lightmapped, foliage, and model material overrides), adding deterministic screen-space alpha hashing on the opaque depth-writing pipeline (#3215).
