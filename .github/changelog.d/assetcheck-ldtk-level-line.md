### Fixed

- `game/pkg/tooling/assetcheck`: `game check` reports an LDtk project that fails to load on the tilemap's `source` line, and keeps the `level` line for a level the project lacks (`tilemap.ErrLevelNotFound`) (#3743).
