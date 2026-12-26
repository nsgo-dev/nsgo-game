### Added

- `game/sound`: the build tags `nsgo_noflac` and `nsgo_noopus` leave the FLAC and Ogg Opus decoders out of an app that ships neither format, about 450 KB of a Brotli-compressed web build, and hand such a source to the platform decoder (#5188).
