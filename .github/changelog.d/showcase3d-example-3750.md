### Added

- `examples/showcase3d`: a town square in Kenney's CC0 art at sunset, with skinned glTF characters, a physical sky that follows a time of day, cascaded shadows, fog, bloom, lanterns that light at dusk, GPU-simulated fireflies and embers, keyboard, game controller and touch input, and a deterministic attract mode for recording videos (#3750).

### Fixed

- `scenemodel`: a `Renderer` follows changes to `Built.Environment.Fog` made after it was created, instead of drawing the fog it uploaded at setup (#3750).
