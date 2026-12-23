### Fixed

- `game/scenemodel`: removing the content that `Renderer` drew through automatic batch instancing releases the instancing buffer at the next `Prepare` instead of keeping it until `Close` (#4972).
