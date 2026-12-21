### Added

- `game/screen`: `Viewport.PixelRatio`, set from `Env.PixelRatio`, makes `IntegerScale` pick a whole number of device pixels per virtual pixel and `PixelSnap` round offsets to whole device pixels, so pixel art stays even at ratios such as 1.25, 1.5 and 2.625 (#4371).
