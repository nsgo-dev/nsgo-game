### Fixed

- `game assets` and `game audio`: AAC at low sample rates, such as mono at 22050 Hz, no longer fails at the default bitrate on macOS without `ffmpeg` (#5155).
