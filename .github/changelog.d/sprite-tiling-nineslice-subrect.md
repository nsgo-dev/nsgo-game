### Added

- `game/sprite`: add `TilingSprite` for bounded scrolling, scaling, and rotating textures or packed/trimmed atlas frames without neighbor bleed, `StretchMode` (`StretchModeStretch`, `StretchModeTile`, `StretchModeTileFit`), `HideCenter`, and `Alpha`/`Tint`/`Blend` on `NineSlice`, and `Frame.SubRect` for trimmed-aware sub-frame cropping (#4325).
- `game/sceneformat`: add schema-validated `tiling_sprite` and `nineslice` (inline insets or `Atlas.Slices`) built-in components with `BuiltLayer` Z-order rendering, `Sync`, runtime `Instantiate`/`Free`, and dependency tracking (#4325).
