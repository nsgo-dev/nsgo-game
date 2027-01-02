### Changed

- `game/pkg/render3d/lightbake`: path-traced cameras take one of six or more point and spot lights where a path goes on from a rough surface, so scenes with many lamps render in about a quarter less time at the same noise (#5373).
