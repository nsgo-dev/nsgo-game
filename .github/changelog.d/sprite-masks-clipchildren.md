### Added

- `game/sprite`: `RoundRectMask`, `PathMask`, `AlphaMask`, `Mask.Inverse` / `InvertMask`, and `Blend` / `Mask` support on `Line` and `Polygon` (#4322).
- `game/scene`: `Layer.Mask` clipping for rendering and `HitTest`, and direct `Layer.Blend` compositing (#4322).
- `game/sceneformat`: Godot-style `clipChildren` (`disabled`, `only`, `andDraw`) on objects with strict schema/YAML validation, inheritance overrides, hit-testing, and `blend` / `Material.Blend` wiring across 2D drawables (#4322).
- `game/softraster`: all 26 W3C `core.CompositeOp` blend modes and `DrawClip` / `Drawing.ClipPath` (`NonZero` and `EvenOdd`) with Bezier curve flattening in `RenderOps` (#4322).
