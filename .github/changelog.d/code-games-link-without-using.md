### Fixed

- `sprite`, `scene`, `lights2d`, `gameui`: load built-in shaders from precompiled IR, so a game that draws a sprite no longer links the Kage compiler (#5322).
- `game release`: add `build.release_tags` of `nsgo.yaml` for every channel, so tags such as `nsgo_noopus` take effect outside store builds (#5322).
