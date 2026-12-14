### Fixed

- `game/scenemodel`: `ExportGLB` writes a glTF texture's own image name (and leaves unnamed images unnamed) instead of nesting `image N (...)` debug labels across load and export round trips (#3919).
