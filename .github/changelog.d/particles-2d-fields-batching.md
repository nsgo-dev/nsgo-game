### Added

- `pkg/particles`: add 2D force fields (`Attractor2D`, `VectorField2D`), deterministic 2D curl-noise turbulence (`Turbulence2D`), animated flipbooks (`Flipbook2D`), velocity-aligned stretch (`AlignToVelocity`, `VelocityStretch`, `StretchMin`, `StretchMax`), blend modes (`Blend`), and `Line` / `Annulus` (`InnerRadius`) emission shapes with YAML/JSON serialization and `Effect` parameter bindings (#4351).

### Changed

- `pkg/particles`: render live 2D particles via a reusable `[]core.CanvasVertex` buffer in a single `Drawing.DrawVertices` call per emitter (keeping tinted, additive, and velocity-stretched particles batched with zero steady-state allocations), and render `DrawVertices` ops in `softraster.Rasterize` (#4351).
