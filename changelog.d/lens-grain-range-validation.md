### Changed

- `sceneformat`: `environment.lens.grain.seed` is refused above 16777215 (2^24 - 1) and `environment.lens.distortion.scale` outside `[0.0625, 16]`, so `game check` refuses values `postfx` would otherwise silently draw as seed 0's grain or as the clamped zoom (#3243). A version 4 scene that set either outside the range used to load and now fails.
