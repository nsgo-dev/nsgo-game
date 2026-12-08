### Changed

- `game/cmd`, `game/editor`, `game/scenemodel`, `game/ktx2`, `game/l10n`: defer embedded template validation, editor locale catalog loading, internal WGSL shader assembly, and KTX2 lookup table initialization to first use, reducing `nsgo-dev/game` package startup time by up to 161× and startup memory by >100×.
- `game/statedump`, `game/render3d`, `game/world3d`, `game/save`, `game/pathfind3d/navbake3d`, `game/gltf`: reduce peak memory and allocation overhead across state-dump YAML encoding, texture/mipmap/mesh uploads, terrain LOD cold builds, save envelope encoding/parsing, navmesh baking, and Draco decoding.
