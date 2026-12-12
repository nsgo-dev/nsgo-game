### Fixed

- `game/scenemodel`: toon materials compile on the Metal hardware device again; the toon shader called a function before declaring it, which NSGo's Metal translation rejects (#3940).
