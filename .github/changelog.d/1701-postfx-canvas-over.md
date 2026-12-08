### Added

- `game/postfx`: `Over` and `OverScreen` now run any compiled Kage chain directly over `core.Canvas` subtrees and the whole surface — built-in effects, textured effects (`PaletteSwap`, `PaletteRamp`), custom Kage effects, and multi-pass combinations — with auxiliary texture binding (`Textures`, `TexturesFunc`, `Chain.EffectImages`) and `OnError` forwarding (#1701).
- `game/postfx`: `Effect.MaxSampleOffset` and `Chain.MaxSampleOffset` compute and validate the capture margin needed by multi-sample passes such as `ShakeEffect` and `Bloom`, wired automatically into `Over` and `OverScreen` (#1701).
- `examples/starburst`: adopts `postfx.Over` with `ShakeEffect` and `FlashEffect` around the arena canvas while keeping the HUD outside the effect and touch controls responsive (#1701).

### Changed

- The game layer, the tools module, every project template and the sample games now build against NSGo main at `00d727866701` (`v0.5.1-nightly.20261207.0.20261207135028-00d727866701`) for native Kage `ShaderEffect`/`ScreenEffect` and auxiliary `Images` support (nsgo-dev/nsgo#2686), and migrate TSX imports from `github.com/nsgo-dev/nsgo/tsx` to `github.com/nsgo-dev/nsgo-tsx` (nsgo-dev/nsgo#3157).
