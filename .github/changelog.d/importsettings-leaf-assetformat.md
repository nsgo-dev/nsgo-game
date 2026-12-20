### Changed

- `importsettings` no longer imports `project`, so a program that uses `importsettings` or `scenemodel`, such as a headless scene renderer, no longer links the `game.yaml` model, Epic Online Services or `net`; a test checks this with `go list -deps` (#4180).
