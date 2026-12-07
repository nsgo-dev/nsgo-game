### Added

- `postfx.Over` and `postfx.OverScreen` now run custom Kage effects and textured chains (`PaletteSwap`, `PaletteRamp`) directly over `core.Canvas` subtrees and the whole surface using NSGo's Kage `ShaderEffect` / `ScreenEffect` bridge, with `Textures`, `TexturesFunc`, and `OnError` fields (#1701).
