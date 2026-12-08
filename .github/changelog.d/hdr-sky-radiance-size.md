### Added

- `scenemodel`: `hdr` skies honor `environment.sky.radianceSize` for the visible cubemap face size (default: panorama width / 4, clamped to [16, 1024]) while IBL keeps a fixed 32 px source (#3226).
