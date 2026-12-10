### Fixed

- `game/render3d/lightbake`: `RenderCamera` honors fur's `castShadow`, so `off` fur casts no shadow and `only` fur casts its shadow without being seen, and shades fur only through each strand's root normal as the rasterizer does, so strands whose root faces away from the camera are no longer lit through their camera-facing ribbon (#3816).
